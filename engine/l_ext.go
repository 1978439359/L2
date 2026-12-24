package engine

// L 扩展：导入的 .ovpn、测速并发、并行竞速出口。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/xhwarp/android-engine/subout"
	"github.com/xhwarp/android-engine/warp"
)

var (
	lImportedMu sync.RWMutex
	lImported   = map[string]string{}
	// 质量测速并发与超时使用原子值：UI 可在长任务之间调整，读取时不需全局锁。
	lQualityWorkers = func() *atomic.Int32 { v := new(atomic.Int32); v.Store(2); return v }()
	lQualityTimeout = func() *atomic.Int32 { v := new(atomic.Int32); v.Store(20); return v }()
)

func lImportedConfig(id string) string {
	if !strings.HasPrefix(id, "imp-") {
		return ""
	}
	lImportedMu.RLock()
	defer lImportedMu.RUnlock()
	return lImported[id]
}

// SetImportedOVPN 载入用户导入的 .ovpn：JSON 数组 [{"id":"imp-…","name":"…","config":"…"}]。
// 整体替换；返回 "ok:N" 或错误文本。配置只留在内存，原文件在 App 私有目录。
func (e *Engine) SetImportedOVPN(jsonText string) string {
	var items []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Config string `json:"config"`
	}
	if strings.TrimSpace(jsonText) != "" {
		if err := json.Unmarshal([]byte(jsonText), &items); err != nil {
			return "error:" + err.Error()
		}
	}
	m := make(map[string]string, len(items))
	bad := 0
	for _, it := range items {
		if !strings.HasPrefix(it.ID, "imp-") || strings.TrimSpace(it.Config) == "" {
			bad++
			continue
		}
		if _, err := warp.ParseOpenVPNConfig(it.Config); err != nil {
			e.sess.logf("[engine] 导入的 .ovpn「%s」无法解析：%v", it.Name, err)
			bad++
			continue
		}
		m[it.ID] = it.Config
	}
	lImportedMu.Lock()
	lImported = m
	lImportedMu.Unlock()
	if len(items) > 0 {
		e.sess.logf("[engine] 已载入导入的 .ovpn：%d 个可用，%d 个跳过", len(m), bad)
	}
	return fmt.Sprintf("ok:%d", len(m))
}

// SetProbeTuning 设置两段式测速的并发：refresh = 节点刷新时 TCP 拨号阶段（默认 4，范围 1–16），
// quality = OpenVPN 握手/质量测速阶段（默认 2，范围 1–8）。
func (e *Engine) SetProbeTuning(refresh, quality int) {
	clamp := func(v, def, max int) int32 {
		if v <= 0 {
			return int32(def)
		}
		if v > max {
			return int32(max)
		}
		return int32(v)
	}
	warp.LatencyConcurrency.Store(clamp(refresh, 4, 16))
	lQualityWorkers.Store(clamp(quality, 2, 8))
}

// SetQualityProbeTimeout 设置每节点 OpenVPN 握手/下载测试超时，范围 5–60 秒。
// 测速下载本身还受同一时限与流量上限约束；超时不表示节点丢包。
func (e *Engine) SetQualityProbeTimeout(seconds int) {
	if seconds <= 0 {
		seconds = 20
	}
	if seconds < 5 {
		seconds = 5
	}
	if seconds > 60 {
		seconds = 60
	}
	lQualityTimeout.Store(int32(seconds))
}

// raceNativeOpenVPNEgress 让首选 + 备选中继**同时**预热（每个出口独立调用控制器的
// /proxies/{name}/delay），第一个开始转发的中继胜出并被切成当前出口。
//
// done=false 表示控制器 API 不可用，调用方应回落到逐个尝试。
// 输掉的中继在本次会话内保持已握手的热备状态，断开连接时随内核一起关闭。
func (b *warpBackend) raceNativeOpenVPNEgress(
	ctx context.Context, apiPort int, cands *nativeEgressCandidates, report func(string),
) (done bool, err error) {
	n := len(cands.NodeIDs)
	if apiPort <= 0 || n <= 1 {
		return false, nil
	}
	report(fmt.Sprintf("OpenVPN 出口：%d 个中继并行竞速（同一国家内），谁先通用谁", n))
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type res struct {
		i           int
		err         error
		unavailable bool
	}
	ch := make(chan res, n)
	started := 0
	for i := 0; i < n; i++ {
		name, ok := cands.AltName(i)
		if !ok {
			break
		}
		started++
		go func(i int, name, id string) {
			werr, un := b.warmupNativeViaAPI(rctx, apiPort, name, id, report)
			ch <- res{i: i, err: werr, unavailable: un}
		}(i, name, cands.NodeIDs[i])
	}
	var lastErr error
	unavailable := 0
	for k := 0; k < started; k++ {
		var r res
		select {
		case r = <-ch:
		case <-ctx.Done():
			return true, ctx.Err()
		}
		id := cands.NodeIDs[r.i]
		if r.err == nil {
			cancel()
			if r.i > 0 {
				name, _ := cands.AltName(r.i)
				if serr := b.switchNativeEgressExit(apiPort, name); serr != nil {
					report(fmt.Sprintf("OpenVPN 出口：切到胜出中继「%s」失败（%v），回落逐个尝试", id, serr))
					return false, nil
				}
				subout.CloseAllConnections(apiPort)
			}
			report(fmt.Sprintf("OpenVPN 出口：竞速胜出 %s（第 %d 个候选）", id, r.i+1))
			b.markNativeEgressReady(id)
			return true, nil
		}
		if r.unavailable {
			unavailable++
			continue
		}
		if ctx.Err() == nil {
			lastErr = r.err
			report(fmt.Sprintf("OpenVPN 出口：中继 %s 未能起来（%v）", id, r.err))
			b.markOpenVPNFailed(id)
		}
	}
	if unavailable == started {
		return false, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("没有中继完成预热")
	}
	return true, fmt.Errorf("并行试了 %d 个 OpenVPN 中继都没能开始转发（最后一个错误：%w）", started, lastErr)
}

// SetVerboseCoreLog toggles verbose mihomo core logging in the UI log.
// false (default): per-connection chatter dropped, dial failures summarised every 10 s.
// true: every core line forwarded as before.
func (e *Engine) SetVerboseCoreLog(on bool) {
	subout.SetVerboseLog(on)
}
