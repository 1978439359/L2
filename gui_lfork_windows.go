//go:build windows

package main

// L fork additions to the Windows GUI: the node picker's extra actions
// (test all / test selected / next batch / single-node download / .ovpn
// import), the two-stage fast test's first stage, the exit-IP check, the
// 高级 settings card, log on/off + export, and the WARP account reset.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lxn/walk"
	"github.com/lxn/win"

	"github.com/xhwarp/warp-client/internal/ipcheck"
)

// ---------------------------------------------------------------------------
// Action router
// ---------------------------------------------------------------------------

// actionLFork handles every id this file paints. It returns false for ids it
// does not own so the upstream router keeps working unchanged.
func (u *natUI) actionLFork(id string) bool {
	switch {
	case id == "vpnprobeall":
		nodes := append([]vpnGateNode(nil), u.m.vpnNodes...)
		sortVPNGateNodesByLatency(nodes)
		u.startVPNProbe(nodes, trf("全部节点 · 共 %d 个", len(nodes)), false)
	case id == "vpnbatch":
		u.runVPNBatch()
	case id == "vpndl":
		u.runVPNDownloadTest()
	case id == "ovpnimport":
		u.m.dropOpen = ""
		u.importOVPNFiles()
	case id == "ovpnclear":
		u.clearImportedOVPN()
	case id == "ipcheck":
		u.runIPCheck()
	case id == "vpnquality":
		u.showVPNGateQuality()
	case id == "vpnquality:filter":
		u.editVPNGateQualityFilter()
	case id == "vpnquality:export":
		u.exportVPNGateQuality()
	case id == "vpnquality:trend":
		u.showVPNGateQualityTrend()
	case id == "vpnquality:copy":
		u.copyVPNGateQualityNode()
	case id == "vpnquality:favorite":
		u.toggleVPNGateQualityFlag("favorite")
	case id == "vpnquality:blacklist":
		u.toggleVPNGateQualityFlag("blacklist")
	case id == "vpnquality:scope":
		u.m.vpnQualityGlobal = !u.m.vpnQualityGlobal
		if u.m.vpnQualityGlobal {
			u.addLog(tr("排行榜范围：全球"), false)
		} else {
			u.addLog(trf("排行榜范围：国家 %s", u.vpnQualityCountry()), false)
		}
	case id == "logtoggle":
		u.mutateSettings(func(s *clientSettings) { s.LogOff = !s.LogOff })
		if u.m.set.LogOff {
			u.appendLog(tr("日志记录已关闭（错误仍会显示）"), 2, false, false)
		} else {
			u.addLog(tr("日志记录已开启"), false)
		}
	case id == "logverbose":
		u.m.set.VerboseCoreLog = !u.m.set.VerboseCoreLog
		// Applies live (no reconnect), so no setDirty as mutateSettings would set.
		if err := saveSettings(u.m.set); err != nil {
			u.addLog(tr("设置保存失败: ")+err.Error(), true)
		}
		if u.m.set.VerboseCoreLog {
			coreLogFilterUI.Flush()
		}
		coreLogFilterUI.SetVerbose(u.m.set.VerboseCoreLog)
		if u.m.set.VerboseCoreLog {
			u.addLog(tr("内核详细日志已开启"), false)
		} else {
			u.addLog(tr("内核详细日志已关闭（连接失败按 10 秒汇总）"), false)
		}
	case id == "logsave":
		u.saveLogFile()
	case id == "logdir":
		u.openDataDir()
	case id == "set:vpnqualityauto":
		u.mutateSettings(func(s *clientSettings) { s.AutoVPNQuality = !s.AutoVPNQuality })
	case id == "set:vpnrefreshauto":
		u.mutateSettings(func(s *clientSettings) { s.AutoVPNRefresh = !s.AutoVPNRefresh })
	case id == "set:resetacct":
		u.resetWarpAccount()
	case id == "set:refreshthreads", id == "set:qualitythreads", id == "set:vpngatetimeout", id == "set:vpnqualityinterval", id == "set:vpnrefreshinterval", strings.HasPrefix(id, "set:key:"):
		u.editAdvancedField(id)
	default:
		return false
	}
	u.invalidate()
	return true
}

// ---------------------------------------------------------------------------
// Node picker header
// ---------------------------------------------------------------------------

// vpnPickerWidth is the exit-region popup's width: six header actions need it.
const vpnPickerWidth = 600.0

// vpnPickerHeader is the popup's title line: the label plus six actions.
// 测全部 tests the whole pool, 测选中 the pinned node or the chosen country,
// 翻批 the next batch of the current scope, 测下载 the single pinned node's
// download speed, 导入 adds .ovpn files, 刷新 refetches the VPN Gate list.
func (u *natUI) vpnPickerHeader(c *walk.Canvas, x, y, w, h float64) {
	const (
		bw  = 36.0
		bh  = 26.0
		gap = 2.0
	)
	type act struct {
		id, label string
		enabled   bool
	}
	busy := u.m.vpnProbeBusy
	acts := []act{
		{"vpnprobeall", tr("测全部"), !busy},
		{"vpnprobe", tr("测选中"), true},
		{"vpnbatch", tr("翻批"), !busy},
		{"vpndl", tr("测下载"), !busy && u.m.set.OpenVPNNode != ""},
		{"ovpnimport", tr("导入"), true},
		{"vpnrefresh", tr("刷新"), !u.m.vpnPoolBusy},
		{"vpnquality", tr("TOP"), true},
		{"vpnquality:filter", tr("筛选"), true},
		{"vpnquality:export", tr("导出"), true},
		{"vpnquality:trend", tr("趋势"), true},
		{"vpnquality:copy", tr("复制"), true},
		{"vpnquality:favorite", tr("收藏"), true},
		{"vpnquality:blacklist", tr("黑名单"), true},
		{"vpnquality:scope", tr("范围"), true},
	}
	if busy {
		// The 测选中 slot doubles as the stop button while any test runs.
		acts[1].label = tr("停止")
	}
	if u.m.vpnPoolBusy {
		acts[5].label = tr("刷新中…")
	}
	total := float64(len(acts))*bw + float64(len(acts)-1)*gap
	u.txt(c, x+16, y+(h-20)/2, w-32-total-8, 20, tr("出口"), u.f.f10b, th.text)
	bx := x + w - 16 - total
	by := y + (h-bh)/2
	for _, a := range acts {
		r := u.r(bx, by, bw, bh)
		bg, fg := th.accentSoft, th.accent
		if !a.enabled {
			bg, fg = th.chip, th.faint
		} else if u.m.hover == a.id {
			bg = mix(th.accentSoft, th.accent, 0.12)
		}
		u.fillRound(c, bg, r, ctrlRadius)
		u.textC(c, a.label, u.f.f9, fg, r)
		if a.enabled {
			u.addSpot(a.id, r, true)
		}
		bx += bw + gap
	}
}

// vpnPickerSpot reports whether an id belongs to the picker popup, so a click
// on it is handled instead of closing the popup.
func vpnPickerSpot(id string) bool {
	switch id {
	case "vpnprobeall", "vpnbatch", "vpndl", "ovpnimport", "vpnquality":
		return true
	}
	if strings.HasPrefix(id, "vpnquality:") {
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Batches and single-node download
// ---------------------------------------------------------------------------

var vpnBatchIdx int

// runVPNBatch tests the next batch of the current scope (the chosen country,
// or the whole pool). The batch size follows the refresh worker count, so one
// batch is one round of stage one.
func (u *natUI) runVPNBatch() {
	cc := u.m.set.OpenVPNRegion
	if cc == "" {
		cc = u.m.vpnExpanded
	}
	var pool []vpnGateNode
	if cc != "" {
		pool = u.vpnNodesIn(cc)
	}
	if len(pool) == 0 {
		cc = ""
		pool = append([]vpnGateNode(nil), u.m.vpnNodes...)
		sortVPNGateNodesByLatency(pool)
	}
	if len(pool) == 0 {
		u.addLog(tr("暂无可测速节点，请先点「刷新」获取节点"), true)
		return
	}
	size := vpnGateBatchDownloadNodeCap
	batches := (len(pool) + size - 1) / size
	if vpnBatchIdx >= batches {
		vpnBatchIdx = 0
	}
	from := vpnBatchIdx * size
	to := min(from+size, len(pool))
	vpnBatchIdx++
	where := tr("全部")
	if cc != "" {
		where = strings.ToUpper(cc)
	}
	u.startVPNProbe(pool[from:to], trf("%s 第 %d/%d 批（%d-%d / %d；最多 128 KiB/节点、384 KiB/批）", where, vpnBatchIdx, batches, from+1, to, len(pool)), true)
}

// runVPNDownloadTest measures the download speed of the single pinned node.
// Download tests never run in bulk: one click, one node.
func (u *natUI) runVPNDownloadTest() {
	id := u.m.set.OpenVPNNode
	n, ok := u.vpnNodeByID(id)
	if id == "" || !ok {
		u.addLog(tr("测下载只测单个节点：请先在列表里点选一个节点"), true)
		return
	}
	u.startVPNProbe([]vpnGateNode{n}, trf("下载测速 · %s", u.vpnNodeSlot(n)), true)
}

// probeStageOne is the fast first stage: a TCP connect to every relay's port
// through a throw-away WARP netstack (the same path a session uses), with
// refreshThreads() workers and a 3 s budget each. UDP relays are reported
// straight away: this core's openvpn outbound can only dial TCP.
//
// When no WARP carrier can be built the stage is skipped and every node goes
// to stage two: a failed carrier says nothing about the relays.
func (u *natUI) probeStageOne(ctx context.Context, nodes []ProbeNode) ([]ProbeNode, []ProbeOutcome) {
	u.sync(func() {
		u.m.vpnProbeCurrent = tr("①TCP 预筛")
		u.invalidate()
	})
	c := u.probeCarrier
	if c == nil || outer != nil {
		u.sync(func() {
			u.addLog(tr("预筛：没有可用的 WARP 底座，跳过第一段，全部进入握手测试"), false)
		})
		return nodes, nil
	}
	t, err := newTunnel(c.run)
	if err != nil {
		u.sync(func() { u.addLog(tr("预筛：WARP 底座创建失败，跳过第一段")+": "+err.Error(), false) })
		return nodes, nil
	}
	defer t.Close()
	hctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	ok := t.handshake(hctx, c.ce.Endpoint, 8*time.Second)
	cancel()
	st := t.stack()
	if !ok || st == nil || st.tnet == nil {
		u.sync(func() { u.addLog(tr("预筛：WARP 底座握手失败，跳过第一段"), false) })
		return nodes, nil
	}

	reach := make([]bool, len(nodes))
	var done atomic.Int64
	sem := make(chan struct{}, refreshThreads())
	var wg sync.WaitGroup
	for i, n := range nodes {
		if !strings.EqualFold(n.Proto, "tcp") && n.Proto != "" {
			continue
		}
		wg.Add(1)
		go func(i int, n ProbeNode) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			dctx, dcancel := context.WithTimeout(ctx, vpnGateProbeTimeout)
			defer dcancel()
			conn, derr := st.tnet.DialContext(dctx, "tcp", net.JoinHostPort(n.Server, fmt.Sprint(n.Port)))
			if derr == nil {
				_ = conn.Close()
				reach[i] = true
			}
			d := done.Add(1)
			u.sync(func() {
				u.m.vpnProbeCurrent = trf("①TCP 预筛 %d/%d", d, len(nodes))
				u.invalidate()
			})
		}(i, n)
	}
	wg.Wait()

	var keep []ProbeNode
	var pre []ProbeOutcome
	for i, n := range nodes {
		switch {
		case reach[i]:
			keep = append(keep, n)
		case ctx.Err() != nil:
			pre = append(pre, ProbeOutcome{NodeID: n.ID, Stage: "start", Err: ctx.Err()})
		case strings.EqualFold(n.Proto, "udp"):
			pre = append(pre, ProbeOutcome{NodeID: n.ID, Stage: "reach", Err: fmt.Errorf("%s", tr("UDP 节点（内核仅支持 TCP）"))})
		default:
			pre = append(pre, ProbeOutcome{NodeID: n.ID, Stage: "reach", Err: fmt.Errorf("%s", tr("预筛不可达"))})
		}
	}
	if len(keep) == 0 && ctx.Err() == nil {
		// Nothing answered at all: more likely the carrier than every relay.
		u.sync(func() {
			u.addLog(tr("预筛：没有节点应答，可能是底座问题；全部进入握手测试"), true)
		})
		return nodes, nil
	}
	kept, total := len(keep), len(nodes)
	u.sync(func() {
		u.addLog(trf("①TCP 预筛完成：%d/%d 个节点端口可达，进入②握手测试", kept, total), false)
		u.m.vpnProbeCurrent = tr("②握手测试")
		u.invalidate()
	})
	return keep, pre
}

// ---------------------------------------------------------------------------
// .ovpn import
// ---------------------------------------------------------------------------

func (u *natUI) importOVPNFiles() {
	dlg := walk.FileDialog{
		Title:  tr("导入 OpenVPN 配置（可多选）"),
		Filter: "OpenVPN (*.ovpn;*.conf)|*.ovpn;*.conf|" + tr("所有文件") + " (*.*)|*.*",
	}
	accepted, err := dlg.ShowOpenMultiple(u.mw)
	if err != nil {
		u.addLog(tr("导入失败")+": "+err.Error(), true)
		return
	}
	if !accepted || len(dlg.FilePaths) == 0 {
		return
	}
	paths := append([]string(nil), dlg.FilePaths...)
	u.addLog(trf("正在导入 %d 个 .ovpn 配置…", len(paths)), false)
	go func() {
		existing := loadImportedOVPN()
		byKey := map[string]int{}
		for i, n := range existing {
			byKey[n.dedupeKey()] = i
		}
		var okN int
		var fails []string
		for _, p := range paths {
			raw, rerr := os.ReadFile(p)
			if rerr != nil {
				fails = append(fails, filepath.Base(p)+": "+rerr.Error())
				continue
			}
			n, perr := parseImportedOVPN(filepath.Base(p), string(raw), lookupCountryIPAPI)
			if perr != nil {
				fails = append(fails, filepath.Base(p)+": "+perr.Error())
				continue
			}
			if i, dup := byKey[n.dedupeKey()]; dup {
				existing[i] = n
			} else {
				byKey[n.dedupeKey()] = len(existing)
				existing = append(existing, n)
			}
			okN++
		}
		serr := saveImportedOVPN(existing)
		u.sync(func() {
			if serr != nil {
				u.addLog(tr("导入保存失败")+": "+serr.Error(), true)
			}
			u.m.vpnNodes = withImportedOVPN(u.m.vpnNodes)
			u.m.vpnCountries = vpnGateCountries(u.m.vpnNodes)
			u.addLog(trf("已导入 %d 个 .ovpn 配置（共 %d 个导入节点），作为 OpenVPN 出口使用", okN, len(existing)), false)
			lines := []string{tr("导入的节点和 VPN Gate 节点同列，按国家归组；点选即可作为 OpenVPN 出口。")}
			for _, f := range fails {
				u.addLog(tr("导入失败")+": "+f, true)
				lines = append(lines, f)
			}
			u.invalidate()
			u.infoDialog(tr("导入 .ovpn"), trf("成功 %d 个，失败 %d 个", okN, len(fails)), lines)
		})
	}()
}

func (u *natUI) clearImportedOVPN() {
	imp := loadImportedOVPN()
	if len(imp) == 0 {
		u.addLog(tr("没有导入的 .ovpn 节点"), false)
		return
	}
	if !u.confirm(tr("清除导入的 .ovpn"), trf("删除全部 %d 个导入节点？", len(imp))) {
		return
	}
	if err := saveImportedOVPN(nil); err != nil {
		u.addLog(tr("清除失败")+": "+err.Error(), true)
		return
	}
	keep := u.m.vpnNodes[:0]
	for _, n := range u.m.vpnNodes {
		if !n.Imported {
			keep = append(keep, n)
		}
	}
	u.m.vpnNodes = keep
	u.m.vpnCountries = vpnGateCountries(keep)
	u.addLog(trf("已清除 %d 个导入节点", len(imp)), false)
}

// ---------------------------------------------------------------------------
// Exit IP check
// ---------------------------------------------------------------------------

var ipCheckBusy atomic.Bool

// runIPCheck cross-validates the address the home card shows (the final exit
// when connected) against the free sources in internal/ipcheck, routed through
// the local proxy while connected so the lookups do not reveal the real line.
func (u *natUI) runIPCheck() {
	ip := u.displayIP()
	if ip == "" || net.ParseIP(ip) == nil {
		u.addLog(tr("IP 检测：还没有可检测的 IP"), true)
		return
	}
	if !ipCheckBusy.CompareAndSwap(false, true) {
		return
	}
	connected := u.m.connected
	port := u.m.set.MixedPort
	keys := ipcheck.Keys{
		ProxyCheck: u.m.set.KeyProxyCheck, IPAPIis: u.m.set.KeyIPAPIis, AbuseIPDB: u.m.set.KeyAbuseIPDB,
		IPQS: u.m.set.KeyIPQS, IPinfo: u.m.set.KeyIPinfo,
	}
	pre := u.nodePrecheckLines()
	u.addLog(trf("IP 检测：%s（多源交叉验证）…", ip), false)
	go func() {
		defer ipCheckBusy.Store(false)
		tr0 := &http.Transport{}
		if connected && port > 0 {
			pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
			tr0.Proxy = http.ProxyURL(pu)
		}
		client := &http.Client{Transport: tr0, Timeout: 12 * time.Second}
		ctx, cancel := context.WithTimeout(u.ctx, 20*time.Second)
		rep := ipcheck.Check(ctx, client, ip, keys, ipcheck.DefaultEndpoints(), 10*time.Second)
		cancel()
		tr0.CloseIdleConnections()
		u.sync(func() {
			head := tr("【最终出口】") + " " + ip
			if !connected {
				head = tr("【本机 IP（未连接）】") + " " + ip
			}
			lines := append([]string{}, rep.Summary()...)
			lines = append(lines, "", tr("各来源："))
			lines = append(lines, rep.SourceLines()...)
			lines = append(lines, "", tr("【节点预检】（独立于出口检测）"))
			lines = append(lines, pre...)
			for _, l := range rep.Summary() {
				u.addLog("IP 检测: "+l, false)
			}
			u.infoDialog(tr("IP 检测"), head, lines)
		})
	}()
}

// nodePrecheckLines describes the relay the session uses (or the pinned one),
// from the pool classification — a pre-connect guess, shown apart from the
// live exit verdict.
func (u *natUI) nodePrecheckLines() []string {
	var n *vpnGateNode
	if u.m.connected && u.m.status.OpenVPNNode != nil {
		x := *u.m.status.OpenVPNNode
		if pool, ok := u.vpnNodeByID(x.id()); ok {
			x = pool
		}
		n = &x
	} else if id := u.m.set.OpenVPNNode; id != "" {
		if x, ok := u.vpnNodeByID(id); ok {
			n = &x
		}
	}
	if n == nil {
		return []string{tr("当前出口不是 OpenVPN 节点，没有节点预检")}
	}
	src := "VPN Gate"
	if n.Imported {
		src = tr("导入的 .ovpn")
	}
	lines := []string{
		trf("节点 %s（%s，%s:%d %s）", u.vpnNodeSlot(*n), src, n.IP, n.Port, strings.ToUpper(n.transport())),
		trf("分类：%s", n.classTag()),
	}
	if n.IPQualityStatus != "" {
		lines = append(lines, trf("IP 类型双源状态：%s（corroborated 才可作确定结论）", n.IPQualityStatus))
	}
	if n.IPSourceEvidence != "" {
		lines = append(lines, trf("来源与证据：%s", n.IPSourceEvidence))
	}
	if n.Operator != "" {
		lines = append(lines, trf("运营方：%s", n.Operator))
	}
	if n.ProxyFlag {
		lines = append(lines, tr("查询源标记为代理，因此不会判为确认家宽"))
	}
	return lines
}

// ---------------------------------------------------------------------------
// Logs
// ---------------------------------------------------------------------------

func (u *natUI) saveLogFile() {
	if len(u.m.logs) == 0 {
		return
	}
	dlg := walk.FileDialog{
		Title:    tr("保存日志"),
		Filter:   "Text (*.txt)|*.txt",
		FilePath: "L-log-" + time.Now().Format("20060102-150405") + ".txt",
	}
	ok, err := dlg.ShowSave(u.mw)
	if err != nil || !ok {
		if err != nil {
			u.addLog(tr("保存失败")+": "+err.Error(), true)
		}
		return
	}
	p := dlg.FilePath
	if filepath.Ext(p) == "" {
		p += ".txt"
	}
	text := strings.ReplaceAll(u.logText(), "\n", "\r\n")
	if err := os.WriteFile(p, []byte("\xef\xbb\xbf"+text), 0o644); err != nil {
		u.addLog(tr("保存失败")+": "+err.Error(), true)
		return
	}
	u.addLog(tr("日志已保存：")+p, false)
	openDir(p)
}

// ---------------------------------------------------------------------------
// WARP account reset
// ---------------------------------------------------------------------------

func (u *natUI) resetWarpAccount() {
	if u.m.connecting || u.m.working {
		u.addLog(tr("连接进行中，稍后再重置账号"), true)
		return
	}
	if !u.confirm(tr("重置 WARP 账号"), tr("旧账号会备份为 .bak，下次连接时重新注册一个新账号。继续？")) {
		return
	}
	if u.m.connected {
		u.doDisconnect()
	}
	p, err := accountPath()
	if err != nil {
		u.addLog(tr("重置失败")+": "+err.Error(), true)
		return
	}
	if _, serr := os.Stat(p); serr != nil {
		u.addLog(tr("当前没有 WARP 账号文件，下次连接会自动注册"), false)
		return
	}
	bak := p + "." + time.Now().Format("20060102-150405") + ".bak"
	if err := os.Rename(p, bak); err != nil {
		u.addLog(tr("重置失败")+": "+err.Error(), true)
		return
	}
	u.addLog(tr("WARP 账号已重置（旧账号已备份），下次连接会重新注册"), false)
}

// ---------------------------------------------------------------------------
// 高级 settings card
// ---------------------------------------------------------------------------

const setAdvancedH = 40 + 52*15 + 16

func maskKey(k string) string {
	if k == "" {
		return ""
	}
	if len(k) <= 6 {
		return "••••"
	}
	return k[:3] + "••••" + k[len(k)-3:]
}

func (u *natUI) paintSetAdvanced(c *walk.Canvas, x, y, w float64) {
	cy := u.card(c, x, y, w, setAdvancedH, tr("高级（L）"))
	s := u.m.set
	u.rowEdit(c, x, cy, w, "set:refreshthreads", tr("刷新/预筛并发线程"), itoa(int64(s.RefreshThreads)), itoa(defaultRefreshThreads))
	u.rowEdit(c, x, cy+52, w, "set:qualitythreads", tr("连接质量检测并发"), itoa(int64(s.QualityThreads)), itoa(defaultQualityThreads))
	u.rowEdit(c, x, cy+104, w, "set:vpngatetimeout", tr("OpenVPN 单节点超时（秒）"), itoa(int64(s.VPNProbeTimeoutSec)), itoa(defaultVPNProbeTimeoutSec))
	u.rowEdit(c, x, cy+156, w, "set:vpngateicmp", tr("ICMP Echo 单包超时（毫秒）"), itoa(int64(s.VPNICMPTimeoutMS)), itoa(defaultVPNICMPTimeoutMS))
	u.rowToggle(c, x, cy+208, w, "set:vpnqualityauto", tr("自动质量测速"), tr("每轮最多 3 个节点；下载总额最多 384 KiB"), s.AutoVPNQuality, true)
	u.rowEdit(c, x, cy+260, w, "set:vpnqualityinterval", tr("自动测速间隔（分钟）"), itoa(int64(s.AutoVPNQualityIntervalMin)), itoa(defaultAutoVPNQualityIntervalMin))
	u.rowToggle(c, x, cy+312, w, "set:vpnrefreshauto", tr("自动刷新 VPN Gate 节点池"), tr("默认关闭；至少间隔 6 小时"), s.AutoVPNRefresh, true)
	u.rowEdit(c, x, cy+364, w, "set:vpnrefreshinterval", tr("自动刷新间隔（小时）"), itoa(int64(s.AutoVPNRefreshIntervalHours)), itoa(defaultAutoVPNRefreshIntervalHours))
	u.rowEdit(c, x, cy+416, w, "set:key:proxycheck", tr("proxycheck.io Key（可选）"), maskKey(s.KeyProxyCheck), tr("留空用免费额度"))
	u.rowEdit(c, x, cy+468, w, "set:key:ipapiis", tr("ipapi.is Key（可选）"), maskKey(s.KeyIPAPIis), tr("留空用免费额度"))
	u.rowEdit(c, x, cy+520, w, "set:key:abuseipdb", tr("AbuseIPDB Key（可选）"), maskKey(s.KeyAbuseIPDB), tr("留空不查滥用史"))
	u.rowEdit(c, x, cy+572, w, "set:key:ipqs", tr("IPQualityScore Key（可选）"), maskKey(s.KeyIPQS), tr("留空不使用"))
	u.rowEdit(c, x, cy+624, w, "set:key:ipinfo", tr("IPinfo Token（可选）"), maskKey(s.KeyIPinfo), tr("留空不使用"))
	// Action row: account reset and imported-profile management.
	by := cy + 676
	u.txt(c, x+16, by+4, w-420, 20, tr("WARP 账号自动复用；需要换号时手动重置"), u.f.f9, th.dim)
	u.button(c, x+w-16-130, by, 130, 30, "set:resetacct", tr("重置 WARP 账号"), false, !u.m.connecting && !u.m.working)
	by += 52
	u.txt(c, x+16, by+4, w-420, 20, trf("导入的 .ovpn 节点：%d 个", len(loadImportedOVPNCached())), u.f.f9, th.dim)
	u.button(c, x+w-16-130, by, 130, 30, "ovpnclear", tr("清除导入"), false, true)
	u.button(c, x+w-16-130-8-130, by, 130, 30, "ovpnimport", tr("导入 .ovpn"), true, true)
}

// loadImportedOVPNCached avoids a disk read per frame.
var (
	ovpnCountMu  sync.Mutex
	ovpnCountAt  time.Time
	ovpnCountVal []vpnGateNode
)

func loadImportedOVPNCached() []vpnGateNode {
	ovpnCountMu.Lock()
	defer ovpnCountMu.Unlock()
	if time.Since(ovpnCountAt) > 2*time.Second {
		ovpnCountVal = loadImportedOVPN()
		ovpnCountAt = time.Now()
	}
	return ovpnCountVal
}

func (u *natUI) editAdvancedField(id string) {
	type field struct {
		title, hint, value string
		secret             bool
		set                func(*clientSettings, string) error
	}
	intField := func(lo, hi int, dst func(*clientSettings) *int) func(*clientSettings, string) error {
		return func(s *clientSettings, v string) error {
			var n int
			if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &n); err != nil || n < lo || n > hi {
				return fmt.Errorf("%s", trf("请输入 %d-%d 之间的整数", lo, hi))
			}
			*dst(s) = n
			return nil
		}
	}
	keyField := func(dst func(*clientSettings) *string) func(*clientSettings, string) error {
		return func(s *clientSettings, v string) error {
			*dst(s) = strings.TrimSpace(v)
			return nil
		}
	}
	s := u.m.set
	fields := map[string]field{
		"set:refreshthreads": {tr("刷新/预筛并发线程"), tr("1-8，默认 2"), itoa(int64(s.RefreshThreads)), false,
			intField(1, 8, func(c *clientSettings) *int { return &c.RefreshThreads })},
		"set:qualitythreads": {tr("连接质量检测并发"), tr("1-4，默认 1（每个并发会启动一个隔离探测内核）"), itoa(int64(s.QualityThreads)), false,
			intField(1, 4, func(c *clientSettings) *int { return &c.QualityThreads })},
		"set:vpngatetimeout": {tr("OpenVPN 单节点超时（秒）"), tr("20-120 秒，默认 45"), itoa(int64(s.VPNProbeTimeoutSec)), false,
			intField(20, 120, func(c *clientSettings) *int { return &c.VPNProbeTimeoutSec })},
		"set:vpngateicmp": {tr("ICMP Echo 单包超时（毫秒）"), tr("250-2000 毫秒，默认 1000"), itoa(int64(s.VPNICMPTimeoutMS)), false,
			intField(250, 2000, func(c *clientSettings) *int { return &c.VPNICMPTimeoutMS })},
		"set:vpnqualityinterval": {tr("自动测速间隔（分钟）"), tr("30-1440 分钟；默认 60；自动测速默认关闭"), itoa(int64(s.AutoVPNQualityIntervalMin)), false,
			intField(30, 1440, func(c *clientSettings) *int { return &c.AutoVPNQualityIntervalMin })},
		"set:vpnrefreshinterval": {tr("自动刷新间隔（小时）"), tr("6-168 小时；默认 24；自动刷新默认关闭"), itoa(int64(s.AutoVPNRefreshIntervalHours)), false,
			intField(6, 168, func(c *clientSettings) *int { return &c.AutoVPNRefreshIntervalHours })},
		"set:key:proxycheck": {"proxycheck.io Key", tr("可选；留空使用免费额度"), s.KeyProxyCheck, true,
			keyField(func(c *clientSettings) *string { return &c.KeyProxyCheck })},
		"set:key:ipapiis": {"ipapi.is Key", tr("可选；留空使用免费额度"), s.KeyIPAPIis, true,
			keyField(func(c *clientSettings) *string { return &c.KeyIPAPIis })},
		"set:key:abuseipdb": {"AbuseIPDB Key", tr("可选；用于查询滥用历史"), s.KeyAbuseIPDB, true,
			keyField(func(c *clientSettings) *string { return &c.KeyAbuseIPDB })},
		"set:key:ipqs": {"IPQualityScore Key", tr("可选；仅作额外证据"), s.KeyIPQS, true,
			keyField(func(c *clientSettings) *string { return &c.KeyIPQS })},
		"set:key:ipinfo": {"IPinfo Token", tr("可选；仅作额外证据"), s.KeyIPinfo, true,
			keyField(func(c *clientSettings) *string { return &c.KeyIPinfo })},
	}
	f, ok := fields[id]
	if !ok {
		return
	}
	v, ok := u.promptTextCheck(f.title, f.hint, f.value, func(raw string) error {
		tmp := u.m.set
		return f.set(&tmp, raw)
	})
	if !ok {
		return
	}
	if err := f.set(&u.m.set, v); err != nil {
		u.addLog(err.Error(), true)
		return
	}
	if err := saveSettings(u.m.set); err != nil {
		u.addLog(tr("设置保存失败: ")+err.Error(), true)
		return
	}
	shown := strings.TrimSpace(v)
	if f.secret {
		shown = maskKey(shown)
	}
	u.addLog(tr("已保存：")+f.title+" = "+shown, false)
}

// ---------------------------------------------------------------------------
// Core log noise filter wiring (filter logic: corelogfilter.go)
// ---------------------------------------------------------------------------

// coreLogEmit receives the aggregated "[内核] …" summary lines; the connect
// path points it at the log panel.
var coreLogEmit atomic.Value // func(string)

var coreLogFilterUI = newCoreLogFilter(10*time.Second, func(s string) {
	if f, _ := coreLogEmit.Load().(func(string)); f != nil {
		f(s)
	}
})

// ---------------------------------------------------------------------------
// VPN Gate quality dashboard actions
// ---------------------------------------------------------------------------

func (u *natUI) vpnQualityCountry() string {
	if u.m.set.OpenVPNRegion != "" {
		return strings.ToUpper(u.m.set.OpenVPNRegion)
	}
	return strings.ToUpper(u.m.vpnExpanded)
}

func (u *natUI) vpnQualityTarget() (vpnGateNode, bool) {
	if n, ok := u.vpnNodeByID(u.m.set.OpenVPNNode); ok {
		return n, true
	}
	cc := u.vpnQualityCountry()
	if cc != "" {
		nodes := u.vpnNodesIn(cc)
		if len(nodes) > 0 {
			return nodes[0], true
		}
	}
	nodes := append([]vpnGateNode(nil), u.m.vpnNodes...)
	sortVPNGateNodesByLatency(nodes)
	if len(nodes) > 0 {
		return nodes[0], true
	}
	return vpnGateNode{}, false
}

func (u *natUI) showVPNGateQuality() {
	country := ""
	if !u.m.vpnQualityGlobal {
		country = u.vpnQualityCountry()
		if country == "" {
			u.addLog(tr("国家范围尚未选定：先展开或选择一个国家"), true)
			return
		}
	}
	history := vpnGateQualitySnapshot()
	filter := u.m.vpnQualityFilter
	if country != "" {
		filter.Country = country
	}
	rows := buildVPNGateQualityRows(u.m.vpnNodes, history, filter)
	visible := make([]vpnGateNode, 0, len(rows))
	for _, r := range rows {
		visible = append(visible, r.Node)
	}
	text := vpnGateQualitySummary(visible, history, country)
	if len(rows) == 0 {
		text += "\n当前本地筛选条件下无节点。筛选仅作用于此排行榜与导出。"
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	u.infoDialog(tr("VPN Gate 国家 / 全球排行榜"), tr("官方数据与本地真实历史分列；成功率、稳定性和综合评分样本不足时不排名"), lines)
}

func (u *natUI) editVPNGateQualityFilter() {
	current := fmt.Sprintf("country=%s;transport=%s;ip_type=%s;ip_status=%s;min_download=%d;min_measured_download=%d;max_latency=%d;max_users=%d;min_success=%.0f;min_stability=%.0f", u.m.vpnQualityFilter.Country, u.m.vpnQualityFilter.Transport, u.m.vpnQualityFilter.IPType, u.m.vpnQualityFilter.IPStatus, u.m.vpnQualityFilter.MinOfficialDownloadBps, u.m.vpnQualityFilter.MinMeasuredDownloadBps, u.m.vpnQualityFilter.MaxOfficialLatencyMS, u.m.vpnQualityFilter.MaxOnlineUsers, u.m.vpnQualityFilter.MinSuccessRate, u.m.vpnQualityFilter.MinStability)
	value, ok := u.promptText(tr("VPN Gate 本地筛选"), tr("分号分隔；country、transport=tcp/udp、ip_type=confirmed-residential/suspected-residential/datacenter/proxy-flagged/conflict/single-source/unknown、ip_status=corroborated/conflict/single-source/unknown、min_download=官方 B/s、min_measured_download=本地实测 B/s、max_latency=官方 ms、max_users=官方人、min_success/min_stability=本地 %；空值或 0 不限制"), current)
	if !ok {
		return
	}
	f, err := parseVPNGateQualityFilter(value)
	if err != nil {
		u.infoDialog(tr("筛选条件无效"), err.Error(), nil)
		return
	}
	f.ExcludeBlacklisted = u.m.vpnQualityFilter.ExcludeBlacklisted
	u.m.vpnQualityFilter = f
	u.addLog(tr("排行榜本地筛选已更新"), false)
}

func (u *natUI) exportVPNGateQuality() {
	country := ""
	if !u.m.vpnQualityGlobal {
		country = u.vpnQualityCountry()
	}
	rows := vpnQualityExportRows(u.m.vpnNodes, vpnGateQualitySnapshot(), u.m.vpnQualityFilter, country, qualityByMeasuredDownload)
	if len(rows) == 0 {
		u.addLog(tr("筛选后没有可导出的节点"), true)
		return
	}
	dlg := walk.FileDialog{Title: tr("导出 VPN Gate 质量数据"), Filter: "CSV (*.csv)|*.csv|Text (*.txt)|*.txt|JSON (*.json)|*.json", FilePath: "vpngate-quality-" + time.Now().Format("20060102-150405") + ".csv", DefaultExt: "csv", Flags: win.OFN_OVERWRITEPROMPT}
	ok, err := dlg.ShowSave(u.mw)
	if err != nil {
		u.addLog(tr("导出失败")+": "+err.Error(), true)
		return
	}
	if !ok {
		return
	}
	path := dlg.FilePath
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		ext = ".csv"
		path += ext
	}
	format := strings.TrimPrefix(ext, ".")
	data, err := exportVPNGateQuality(rows, format)
	if err == nil {
		err = os.WriteFile(path, data, 0o644)
	}
	if err != nil {
		u.addLog(tr("导出失败")+": "+err.Error(), true)
		return
	}
	u.addLog(tr("VPN Gate 质量数据已导出：")+path, false)
}

func (u *natUI) showVPNGateQualityTrend() {
	n, ok := u.vpnQualityTarget()
	if !ok {
		u.addLog(tr("暂无 VPN Gate 节点历史可浏览"), true)
		return
	}
	text := vpnGateQualityTrend(n.id(), vpnGateQualitySnapshot())
	u.infoDialog(tr("VPN Gate 历史趋势"), n.CountryLong+" · "+n.IP, strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
}

func (u *natUI) copyVPNGateQualityNode() {
	n, ok := u.vpnQualityTarget()
	if !ok {
		u.addLog(tr("暂无可复制的 VPN Gate 节点"), true)
		return
	}
	text := fmt.Sprintf("%s\t%s\t%s:%d\t%s", n.CountryLong, n.CountryShort, n.IP, n.Port, strings.ToUpper(n.transport()))
	if err := setClipboardText(text); err != nil {
		u.addLog(tr("复制失败")+": "+err.Error(), true)
		return
	}
	u.addLog(tr("节点国家、IP、端口和类型已复制"), false)
}

func (u *natUI) toggleVPNGateQualityFlag(flag string) {
	n, ok := u.vpnQualityTarget()
	if !ok {
		u.addLog(tr("暂无可标记的 VPN Gate 节点"), true)
		return
	}
	e := vpnGateQualitySnapshot()[n.id()]
	value := true
	label := tr("收藏")
	if flag == "favorite" {
		value = !e.Favorite
	} else {
		value = !e.Blacklisted
		label = tr("黑名单")
	}
	if err := setVPNGateQualityFlag(n.id(), flag, value); err != nil {
		u.addLog(tr("保存节点标记失败")+": "+err.Error(), true)
		return
	}
	state := tr("已加入")
	if !value {
		state = tr("已移除")
	}
	u.addLog(label+state+"："+n.id(), false)
}
