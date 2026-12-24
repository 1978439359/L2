//go:build windows

package main

import "time"

// autoVPNGateScheduler stays idle unless explicitly enabled. It checks settings
// on the GUI thread once a minute; u.ctx cancellation stops both schedules on
// application exit. Auto tests are capped to three VPN Gate relays and share
// the strict 384 KiB total download budget enforced by the batch probe.
func (u *natUI) autoVPNGateScheduler() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	started := time.Now()
	lastQuality, lastRefresh := started, started
	for {
		select {
		case <-u.ctx.Done():
			return
		case <-ticker.C:
		}
		settingsCh := make(chan clientSettings, 1)
		u.sync(func() { settingsCh <- u.m.set })
		var s clientSettings
		select {
		case <-u.ctx.Done():
			return
		case s = <-settingsCh:
		}
		now := time.Now()
		if s.AutoVPNRefresh && (lastRefresh.IsZero() || now.Sub(lastRefresh) >= time.Duration(s.AutoVPNRefreshIntervalHours)*time.Hour) {
			lastRefresh = now
			u.sync(func() {
				if u.ctx.Err() == nil && !u.m.vpnPoolBusy {
					u.addLog(tr("自动计划：刷新 VPN Gate 节点列表"), false)
					u.refreshVPNGatePool(true)
				}
			})
		}
		if s.AutoVPNQuality && (lastQuality.IsZero() || now.Sub(lastQuality) >= time.Duration(s.AutoVPNQualityIntervalMin)*time.Minute) {
			lastQuality = now
			u.sync(func() {
				if u.ctx.Err() != nil || u.m.vpnProbeBusy || u.m.vpnPoolBusy {
					return
				}
				nodes := make([]vpnGateNode, 0, vpnGateAutoProbeNodeCap)
				for _, n := range u.m.vpnNodes {
					if !n.Imported {
						nodes = append(nodes, n)
					}
				}
				sortVPNGateNodesByLatency(nodes)
				if len(nodes) > vpnGateAutoProbeNodeCap {
					nodes = nodes[:vpnGateAutoProbeNodeCap]
				}
				if len(nodes) > 0 {
					u.startVPNProbe(nodes, tr("自动测速（至多 3 个节点；下载总额最多 384 KiB）"), true)
				}
			})
		}
	}
}
