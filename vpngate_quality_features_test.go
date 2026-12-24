package main

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func TestVPNGateICMPLossRequiresRealAttempts(t *testing.T) {
	if _, known := vpnGateICMPLoss(0, 0); known {
		t.Fatal("no ICMP attempts must be unknown, not 0% loss")
	}
	loss, known := vpnGateICMPLoss(3, 0)
	if !known || loss != 100 {
		t.Fatalf("three real timeouts should be known 100%% loss, got %v known=%v", loss, known)
	}
	loss, known = vpnGateICMPLoss(3, 2)
	if !known || loss < 33.3 || loss > 33.4 {
		t.Fatalf("2/3 replies should be about 33.3%% loss, got %v known=%v", loss, known)
	}
	stats := calculateVPNGateQuality([]vpnGateQualitySample{
		{ICMPStatus: "measured", ICMPAttempts: 3, ICMPReplies: 0},
		{ICMPStatus: "unknown: system restriction", ICMPAttempts: 3, ICMPReplies: 0},
	})
	if !stats.ICMPKnown || stats.ICMPAttempts != 3 || stats.ICMPReplies != 0 || stats.ICMPLossPct != 100 {
		t.Fatalf("unknown API failures must not inflate measured loss: %+v", stats)
	}
	unknown := calculateVPNGateQuality([]vpnGateQualitySample{{ICMPStatus: "unknown: API unavailable"}})
	if unknown.ICMPKnown {
		t.Fatalf("unsupported system must remain unknown: %+v", unknown)
	}
}

func TestVPNGateQualityExportOnlyCurrentScopeAndFilters(t *testing.T) {
	jp1 := qualityTestNode("JP", "192.0.2.11", 1000, 40, 5, 90)
	jp2 := qualityTestNode("JP", "192.0.2.12", 1000, 40, 5, 80)
	us := qualityTestNode("US", "192.0.2.13", 1000, 40, 5, 100)
	history := map[string]vpnGateQualityEntry{
		jp1.id(): {Samples: []vpnGateQualitySample{{OK: true, LatencyMS: 50, DownloadBps: 1000, ICMPStatus: "measured", ICMPAttempts: 3, ICMPReplies: 2}}, Blacklisted: false},
		jp2.id(): {Samples: []vpnGateQualitySample{{OK: true, LatencyMS: 60, DownloadBps: 900, ICMPStatus: "measured", ICMPAttempts: 3, ICMPReplies: 1}}, Blacklisted: true},
		us.id():  {Samples: []vpnGateQualitySample{{OK: true, LatencyMS: 20, DownloadBps: 5000}}, Blacklisted: false},
	}
	f := vpnGateQualityFilter{Country: "JP", ExcludeBlacklisted: false, MinMeasuredDownloadBps: 800}
	rows := vpnQualityExportRows([]vpnGateNode{jp1, jp2, us}, history, f, "JP", qualityByMeasuredDownload)
	if len(rows) != 1 || rows[0].Node.id() != jp1.id() || rows[0].Rank != 1 {
		t.Fatalf("export must retain filters, force blacklist exclusion, and rank scoped rows: %+v", rows)
	}
	conflict := vpnQualityExportRows([]vpnGateNode{jp1, us}, history, f, "US", qualityByMeasuredDownload)
	if len(conflict) != 0 {
		t.Fatalf("country scope must intersect with explicit country filter: %+v", conflict)
	}
	data, err := exportVPNGateQuality(rows, "csv")
	if err != nil {
		t.Fatal(err)
	}
	csvRows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))).ReadAll()
	if err != nil || len(csvRows) != 2 || len(csvRows[0]) != len(csvRows[1]) {
		t.Fatalf("ranked ICMP export has inconsistent columns: %v %#v", err, csvRows)
	}
	joined := strings.Join(csvRows[0], ",") + strings.Join(csvRows[1], ",")
	for _, field := range []string{"rank", "icmp_attempts", "icmp_replies", "icmp_echo_unanswered_pct"} {
		if !strings.Contains(joined, field) {
			t.Errorf("missing export field %q", field)
		}
	}
}

func TestVPNGateQualityTrendShowsKnownAndUnknownMeasurements(t *testing.T) {
	id := "JP:192.0.2.9:443:tcp"
	history := map[string]vpnGateQualityEntry{id: {Samples: []vpnGateQualitySample{
		{At: time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC), ICMPStatus: "measured", ICMPAttempts: 3, ICMPReplies: 2, LatencyMS: 120, DownloadBps: 1024},
		{At: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC), ICMPStatus: "unknown: permission", LatencyMS: 130},
	}}}
	trend := vpnGateQualityTrend(id, history)
	if !strings.Contains(trend, "ICMP Echo 未响应 33%") || !strings.Contains(trend, "ICMP unknown") || !strings.Contains(trend, "1 KB/s") {
		t.Fatalf("trend should show both measured and unknown history: %s", trend)
	}
}

func TestVPNGateBatchDownloadIsStrictlyBounded(t *testing.T) {
	if vpnGateBatchDownloadNodeCap != 3 || vpnGateBatchDownloadBytesPerNode > 128<<10 || vpnGateBatchDownloadTotalBytes > 384<<10 {
		t.Fatalf("batch download safety budget expanded: nodes=%d perNode=%d total=%d", vpnGateBatchDownloadNodeCap, vpnGateBatchDownloadBytesPerNode, vpnGateBatchDownloadTotalBytes)
	}
	if vpnGateManualProbeNodeCap > 5 || vpnGateAutoProbeNodeCap > 3 {
		t.Fatalf("node probe cap expanded: manual=%d auto=%d", vpnGateManualProbeNodeCap, vpnGateAutoProbeNodeCap)
	}
}
