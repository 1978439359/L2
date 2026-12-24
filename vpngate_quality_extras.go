package main

import (
	"fmt"
	"strings"
)

const (
	vpnGateManualProbeNodeCap        = 5
	vpnGateAutoProbeNodeCap          = 3
	vpnGateBatchDownloadNodeCap      = 3
	vpnGateBatchDownloadBytesPerNode = 128 << 10
	vpnGateBatchDownloadTotalBytes   = vpnGateBatchDownloadNodeCap * vpnGateBatchDownloadBytesPerNode
)

// vpnQualityExportRows applies current filters and the active country scope;
// blacklisted relays are always excluded from exports. Unknown values remain
// last in rankVPNGateQuality and keep their explicit unknown markers.
func vpnQualityExportRows(nodes []vpnGateNode, history map[string]vpnGateQualityEntry, f vpnGateQualityFilter, country string, metric vpnGateQualityMetric) []vpnGateQualityRow {
	if country != "" {
		if f.Country != "" && !strings.EqualFold(f.Country, country) {
			return nil
		}
		f.Country = strings.ToUpper(country)
	}
	f.ExcludeBlacklisted = true
	rows := buildVPNGateQualityRows(nodes, history, f)
	rows = rankVPNGateQuality(rows, metric)
	for i := range rows {
		rows[i].Rank = i + 1
	}
	return rows
}

func vpnGateQualityTrend(id string, history map[string]vpnGateQualityEntry) string {
	e := history[id]
	if len(e.Samples) == 0 {
		return "暂无本地历史样本。"
	}
	samples := e.Samples
	if len(samples) > 12 {
		samples = samples[len(samples)-12:]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s · 最近 %d 次质量探测（保存上限 %d 条）\n", id, len(samples), vpnGateQualityHistoryLimit)
	for _, s := range samples {
		icmp := "ICMP unknown"
		if s.ICMPStatus == "measured" && s.ICMPAttempts > 0 && s.ICMPReplies >= 0 && s.ICMPReplies <= s.ICMPAttempts {
			loss := float64(s.ICMPAttempts-s.ICMPReplies) * 100 / float64(s.ICMPAttempts)
			icmp = fmt.Sprintf("ICMP Echo 未响应 %.0f%% (%d/%d replies；可能含节点过滤)", loss, s.ICMPReplies, s.ICMPAttempts)
		}
		dl := "下载 unknown"
		if s.DownloadBps > 0 {
			dl = formatProbeBps(s.DownloadBps)
		}
		lat := "OpenVPN 握手 unknown"
		if s.LatencyMS > 0 {
			lat = fmt.Sprintf("OpenVPN 握手 %d ms", s.LatencyMS)
		}
		fmt.Fprintf(&b, "%s | %s | %s | %s\n", s.At.Local().Format("2006-01-02 15:04"), icmp, lat, dl)
	}
	return b.String()
}
