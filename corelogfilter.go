package main

// L：内核（mihomo）日志降噪。
//
// mihomo 每条连接、每次 DNS、每次规则匹配都写一行；节点不通时每条连接还会
// 写一行 `[TCP] dial ... error: ...`，一分钟就是几千行，把引擎自己的关键行
// （[engine] / [subout] / [tunnel] …）全部挤出界面环形缓冲。
//
// 默认（verbose=false）：
//   - DEBUG/INFO 的逐连接闲聊（[DNS] / [Rule] / [TCP]/[UDP] 成功行 …）丢掉；
//     DEBUG 只留握手 / TUN / 监听 / 启停 / 错误类的行；
//   - 逐连接拨号失败（含它的续行，如裸的 `dial tcp a->b: connection refused`）
//     不逐行写，按原因合并，有失败时每 interval 最多出一行汇总；
//   - 其余 WARNING（不针对单条连接的）与全部 ERROR/FATAL 照常放行。
//
// verbose=true：全部原样放行（旧行为）。
//
// Windows：过滤只作用于日志面板这一路（parseCoreLine 之后）。coreTap（TUN 失败检测）、
// core.log 与 xehn.log 的 [core] 错误镜像都在过滤之前拿到完整原始行。
// 与安卓版 engine/subout/logfilter.go 同一份逻辑。

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// coreLogFilter 决定一行内核日志是否转发，并汇总逐连接失败。并发安全。
type coreLogFilter struct {
	verbose  atomic.Bool
	interval time.Duration
	// emit 收汇总行；在定时器 goroutine 里调用。
	emit func(string)

	mu       sync.Mutex
	total    int
	reasons  map[string]int
	example  string
	armed    bool
	lastFail bool // 上一行是被汇总的失败行：紧跟的无级别续行归入它
}

func newCoreLogFilter(interval time.Duration, emit func(string)) *coreLogFilter {
	return &coreLogFilter{interval: interval, emit: emit, reasons: map[string]int{}}
}

func (f *coreLogFilter) SetVerbose(on bool) { f.verbose.Store(on) }
func (f *coreLogFilter) Verbose() bool      { return f.verbose.Load() }

var (
	// `[TCP] dial 代理 src --> dst error: ...`（tunnel.go handleTCPConn/handleUDPConn）
	clReConnDialFail = regexp.MustCompile(`^\[(TCP|UDP)\] dial .* error: `)
	// 裸续行：`dial tcp 1.2.3.4:5->6.7.8.9:443: connection refused`
	clReBareDial = regexp.MustCompile(`^dial (tcp|udp)[46]? `)
	clReDest     = regexp.MustCompile(`--> (\S+)`)
	clReNumbers  = regexp.MustCompile(`[0-9a-fA-F:.\[\]]*[0-9][0-9a-fA-F:.\[\]]*`)
)

// 只针对单条连接 / 单个包的 WARNING：并入失败汇总。
var clPerConnWarnPrefixes = []string{
	"[UDP] DoSniff error",
	"[UDP] Parse metadata failed",
	"[UDP] Resolve Ip error",
	"[UDP] Destination ip not valid",
	"[ICMP] failed to connect",
	"[Metadata] not valid",
	"[Metadata] parse failed",
}

// DEBUG/INFO 的逐连接闲聊：一律丢。
var clChatterPrefixes = []string{
	"[TCP]", "[UDP]", "[ICMP]", "[DNS]", "[DNS Server]", "[Rule]", "[Process]",
	"[Metadata", "[Sniffer]", "[ShadowTLS]", "XTLS Vision", "REALITY ", "TProxy ",
	"[TUN] Auto detect interface",
}

var clChatterContains = []string{
	" match Pass rule", " match Rematch rule", " UDP is not supported",
	"SystemDialer", "SystemPacketListener", "LookupHook", "handshake failed from",
}

// DEBUG 行只留这些（小写匹配）：握手、TUN、监听、启停、错误。
var clDebugKeep = []string{"handshake", "[tun]", "tun adapter", "listening", "shutdown", "stop", "error", "fail"}

func clHasAnyPrefix(s string, ps []string) bool {
	for _, p := range ps {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func clContainsAny(s string, xs []string) bool {
	for _, x := range xs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

// Allow 判断一行是否转发。level 是 mihomo 的级别字符串
// （debug/info/warning/error/fatal）；"" = 未知（例如 stdout 里的无级别续行）。
func (f *coreLogFilter) Allow(level, msg string) bool {
	if f.verbose.Load() {
		return true
	}
	m := strings.TrimSpace(msg)
	// 多行 payload：首行决定分类。
	first := m
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = strings.TrimSpace(first[:i])
	}
	level = strings.ToLower(level)

	if clReConnDialFail.MatchString(first) || ((level == "warning" || level == "warn") && clHasAnyPrefix(first, clPerConnWarnPrefixes)) {
		f.record(m)
		return false
	}
	if clReBareDial.MatchString(first) {
		f.mu.Lock()
		cont := f.lastFail
		f.mu.Unlock()
		if !cont {
			f.record(m) // 没有前导行的裸失败：本身就算一次
		}
		return false
	}
	if level == "" {
		f.mu.Lock()
		cont := f.lastFail
		f.mu.Unlock()
		if cont {
			return false // 失败行的续行
		}
		return true
	}
	f.mu.Lock()
	f.lastFail = false
	f.mu.Unlock()

	switch level {
	case "error", "fatal", "panic":
		return true
	case "warning", "warn":
		return true
	case "info":
		return !(clHasAnyPrefix(first, clChatterPrefixes) || clContainsAny(first, clChatterContains))
	case "debug":
		if clHasAnyPrefix(first, clChatterPrefixes) || clContainsAny(first, clChatterContains) {
			return false
		}
		return clContainsAny(strings.ToLower(first), clDebugKeep)
	}
	return true
}

func (f *coreLogFilter) record(msg string) {
	reason := clFailReason(msg)
	dest := ""
	if mm := clReDest.FindStringSubmatch(msg); mm != nil {
		dest = mm[1]
	}
	f.mu.Lock()
	f.total++
	f.reasons[reason]++
	if f.example == "" && dest != "" {
		f.example = dest
	}
	f.lastFail = true
	arm := !f.armed
	f.armed = true
	f.mu.Unlock()
	if arm {
		time.AfterFunc(f.interval, f.Flush)
	}
}

// Flush 立即输出并清空当前窗口的汇总（没有失败就什么也不出）。
func (f *coreLogFilter) Flush() {
	f.mu.Lock()
	line := f.summaryLocked()
	f.total = 0
	f.reasons = map[string]int{}
	f.example = ""
	f.armed = false
	f.mu.Unlock()
	if line != "" && f.emit != nil {
		f.emit(line)
	}
}

func (f *coreLogFilter) summaryLocked() string {
	if f.total == 0 {
		return ""
	}
	type kv struct {
		k string
		n int
	}
	var list []kv
	for k, n := range f.reasons {
		list = append(list, kv{k, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].k < list[j].k
	})
	if len(list) > 4 {
		rest := 0
		for _, x := range list[4:] {
			rest += x.n
		}
		list = append(list[:4], kv{"其他", rest})
	}
	parts := make([]string, len(list))
	for i, x := range list {
		parts[i] = fmt.Sprintf("%s ×%d", x.k, x.n)
	}
	secs := int(f.interval.Round(time.Second) / time.Second)
	if secs < 1 {
		secs = 1
	}
	s := fmt.Sprintf("[内核] %d 秒内 %d 个连接失败：%s", secs, f.total, strings.Join(parts, "、"))
	if f.example != "" {
		s += "（例：" + f.example + "）"
	}
	return s
}

// clFailReason 把一条失败归成一个短原因。
func clFailReason(msg string) string {
	l := strings.ToLower(msg)
	switch {
	case strings.Contains(l, "connection refused"):
		return "connection refused"
	case strings.Contains(l, "timeout"), strings.Contains(l, "deadline exceeded"), strings.Contains(l, "timed out"):
		return "timeout"
	case strings.Contains(l, "connection reset"):
		return "connection reset"
	case strings.Contains(l, "no such host"), strings.Contains(l, "dns resolve failed"), strings.Contains(l, "resolve ip error"):
		return "dns failed"
	case strings.Contains(l, "network is unreachable"), strings.Contains(l, "no route to host"), strings.Contains(l, "host is unreachable"):
		return "unreachable"
	case strings.Contains(l, "ws closed"):
		return "ws closed"
	case strings.Contains(l, "eof"):
		return "EOF"
	case strings.Contains(l, "certificate"), strings.Contains(l, "tls:"), strings.Contains(l, "x509"):
		return "tls error"
	case strings.Contains(l, "dosniff"):
		return "sniff error"
	case strings.Contains(l, "metadata"), strings.Contains(l, "destination ip not valid"):
		return "bad metadata"
	}
	// 其他：取最后一个 ": " 之后的部分，数字/IP 抹平，截短。
	s := strings.TrimSpace(msg)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	s = strings.TrimSpace(clReNumbers.ReplaceAllString(s, "#"))
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40]) + "…"
	}
	if s == "" {
		s = "error"
	}
	return s
}
