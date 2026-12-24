package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func qualityTestNode(cc, ip string, speed int64, ping, users, score int) vpnGateNode {
	return vpnGateNode{CountryShort: cc, CountryLong: cc, IP: ip, Port: 443, Proto: "tcp", Speed: speed, PingMS: ping, Sessions: users, TotalUsers: 100, Score: score}
}

func TestVPNGateQualityScoreSampleGate(t *testing.T) {
	one := []vpnGateQualitySample{{At: time.Now(), OK: true, LatencyMS: 100, DownloadBps: 1 << 20}}
	if got := calculateVPNGateQuality(one); got.ScoreKnown || got.SuccessKnown || got.StabilityKnown {
		t.Fatalf("one test must not produce success/stability/score rank: %+v", got)
	}
	three := []vpnGateQualitySample{
		{OK: true, LatencyMS: 100, DownloadBps: 1 << 20},
		{OK: true, LatencyMS: 100, DownloadBps: 2 << 20},
		{OK: true, LatencyMS: 100, DownloadBps: 1 << 20},
	}
	got := calculateVPNGateQualityWithScoreScale(three, []vpnGateNode{qualityTestNode("JP", "1.1.1.1", 0, 100, 25, 80)}, 100)
	if !got.SuccessKnown || got.SuccessRate != 100 {
		t.Fatalf("success stats: %+v", got)
	}
	if !got.StabilityKnown || got.Stability != 100 {
		t.Fatalf("stability stats should be perfect for equal successful latencies: %+v", got)
	}
	if got.ScoreKnown || got.OnlineLoadKnown || got.OnlineLoadPct != 0 {
		t.Fatalf("historical TotalUsers must not produce online load or a partial composite score: %+v", got)
	}
	if calculateVPNGateQualityWithScoreScale(three[:2], []vpnGateNode{qualityTestNode("JP", "1.1.1.1", 0, 100, 25, 80)}, 100).ScoreKnown {
		t.Fatal("score should require at least three repeated tests")
	}
}

func TestVPNGateQualityHistoryMedianAndStability(t *testing.T) {
	samples := []vpnGateQualitySample{
		{OK: true, LatencyMS: 100, DownloadBps: 1000},
		{OK: true, LatencyMS: 200, DownloadBps: 3000},
		{OK: true, LatencyMS: 150, DownloadBps: 2000},
		{OK: false, LatencyMS: 9999, DownloadBps: 9999},
	}
	got := calculateVPNGateQuality(samples)
	if got.LatencyMS != 150 || got.DownloadBps != 2000 {
		t.Fatalf("median expected 150ms/2000bps, got %+v", got)
	}
	if got.SuccessRate != 75 {
		t.Fatalf("failures must be included in success-rate denominator: %+v", got)
	}
	if got.Stability >= 100 {
		t.Fatalf("latency dispersion should reduce stability: %+v", got)
	}
}

func TestVPNGateQualityRankingAndInsufficientSamples(t *testing.T) {
	a, b := qualityTestNode("JP", "1.1.1.1", 10, 10, 3, 10), qualityTestNode("US", "2.2.2.2", 20, 20, 5, 20)
	h := map[string]vpnGateQualityEntry{}
	for _, n := range []vpnGateNode{a, b} {
		bps := int64(1 << 20)
		if n.IP == b.IP {
			bps = 2 << 20
		}
		h[n.id()] = vpnGateQualityEntry{Samples: []vpnGateQualitySample{{OK: true, LatencyMS: 100, DownloadBps: bps}, {OK: true, LatencyMS: 100, DownloadBps: bps}, {OK: true, LatencyMS: 100, DownloadBps: bps}}}
	}
	rows := buildVPNGateQualityRows([]vpnGateNode{a, b}, h, vpnGateQualityFilter{})
	got := rankVPNGateQuality(rows, qualityByMeasuredDownload)
	if len(got) != 2 || got[0].Node.id() != b.id() {
		t.Fatalf("official speed ordering wrong: %+v", got)
	}
	if top := topVPNGateQuality([]vpnGateNode{a, b}, map[string]vpnGateQualityEntry{}, "", qualityBySuccess, 10); len(top) != 0 {
		t.Fatalf("unmeasured success rate must not be ranked: %+v", top)
	}
	if top := topVPNGateQuality([]vpnGateNode{a, b}, h, "JP", qualityByComposite, 10); len(top) != 0 {
		t.Fatalf("composite score must not rank without an online-load measurement: %+v", top)
	}
}

func TestVPNGateQualityFilteringAndParser(t *testing.T) {
	a := qualityTestNode("JP", "1.1.1.1", 3_000_000, 100, 20, 0)
	b := qualityTestNode("US", "2.2.2.2", 500_000, 500, 80, 0)
	good := []vpnGateQualitySample{{OK: true, LatencyMS: 100, DownloadBps: 1 << 20}, {OK: true, LatencyMS: 110, DownloadBps: 1 << 20}, {OK: true, LatencyMS: 90, DownloadBps: 1 << 20}}
	h := map[string]vpnGateQualityEntry{a.id(): {Samples: good}, b.id(): {Samples: good}}
	f, err := parseVPNGateQualityFilter("country=jp;transport=TCP;ip_type=confirmed-residential;ip_status=corroborated;min_download=1000000;min_measured_download=1000000;max_latency=200;max_users=30;min_success=90;min_stability=90")
	if err != nil {
		t.Fatal(err)
	}
	if f.Country != "JP" || f.Transport != "tcp" || f.IPType != "confirmed-residential" || f.IPStatus != "corroborated" || f.MinMeasuredDownloadBps != 1_000_000 {
		t.Fatalf("parser normalization: %+v", f)
	}
	a.Class, a.ClassV, a.IPQualityStatus = classResidential, classifierGen, "corroborated"
	b.Class, b.ClassV, b.IPQualityStatus = classDatacenter, classifierGen, "corroborated"
	rows := buildVPNGateQualityRows([]vpnGateNode{a, b}, h, f)
	if len(rows) != 1 || rows[0].Node.id() != a.id() {
		t.Fatalf("filter mismatch: %+v", rows)
	}
	f.MinMeasuredDownloadBps = 1_100_000
	if rows := buildVPNGateQualityRows([]vpnGateNode{a, b}, h, f); len(rows) != 0 {
		t.Fatalf("measured download threshold should exclude slower local samples: %+v", rows)
	}
	if _, err := parseVPNGateQualityFilter("ip_type=bogus"); err == nil {
		t.Fatal("unknown IP category accepted")
	}
	if _, err := parseVPNGateQualityFilter("min_success=101"); err == nil {
		t.Fatal("out-of-range quality threshold accepted")
	}
	if _, err := parseVPNGateQualityFilter("unknown=1"); err == nil {
		t.Fatal("unknown filter key accepted")
	}
}

func TestVPNGateQualityExports(t *testing.T) {
	n := qualityTestNode("JP", "203.0.113.8", 4_000_000, 120, 12, 40)
	n.UptimeSeconds = 86400 * 3
	n.Profile = "<ca>PRIVATE_CERT_SENTINEL</ca><key>PRIVATE_KEY_SENTINEL</key>"
	row := vpnGateQualityRow{Node: n, Stats: calculateVPNGateQuality(nil), Source: "官方数据；实测 unknown"}
	for _, format := range []string{"csv", "txt", "json"} {
		data, err := exportVPNGateQuality([]vpnGateQualityRow{row}, format)
		if err != nil {
			t.Fatalf("%s export: %v", format, err)
		}
		if len(data) == 0 {
			t.Fatalf("%s export empty", format)
		}
		if strings.Contains(string(data), "PRIVATE_CERT_SENTINEL") || strings.Contains(string(data), "PRIVATE_KEY_SENTINEL") || strings.Contains(string(data), "<key>") {
			t.Fatalf("%s export leaked sensitive profile material", format)
		}
		switch format {
		case "csv":
			r, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))).ReadAll()
			if err != nil || len(r) != 2 || len(r[0]) != len(r[1]) {
				t.Fatalf("invalid CSV: %v %#v", err, r)
			}
			loadColumn := -1
			for i, name := range r[0] {
				if name == "official_online_load_pct" {
					loadColumn = i
				}
			}
			if loadColumn < 0 || r[1][loadColumn] != "unknown" {
				t.Fatalf("missing online load must export as unknown, not a percentage: %#v", r)
			}
		case "txt":
			if !strings.Contains(string(data), "unknown/数据不足") || !strings.Contains(string(data), "在线负载 unknown") || !strings.Contains(string(data), "综合分 unknown（数据不足：在线负载10%不可得）") || !strings.Contains(string(data), n.IP) {
				t.Fatalf("TXT should make missing local fields explicit: %s", data)
			}
		case "json":
			var got []vpnGateQualityRow
			if err = json.Unmarshal(data, &got); err != nil || len(got) != 1 || got[0].Node.IP != n.IP {
				t.Fatalf("invalid JSON: %v %+v", err, got)
			}
			if got[0].Stats.OnlineLoadKnown || got[0].Stats.OnlineLoadPct != 0 || got[0].Stats.ScoreKnown {
				t.Fatalf("JSON must preserve missing load and score as unknown: %+v", got[0].Stats)
			}
		}
	}
	if _, err := exportVPNGateQuality(nil, "xml"); err == nil {
		t.Fatal("unsupported format accepted")
	}
}

func TestVPNGateQualityNineRankingsAndInsufficientComposite(t *testing.T) {
	n := qualityTestNode("JP", "192.0.2.1", 0, 25, 10, 70)
	n.TotalUsers = 100
	n.UptimeSeconds = 900
	hist := map[string]vpnGateQualityEntry{n.id(): {Samples: []vpnGateQualitySample{{OK: true, LatencyMS: 25, DownloadBps: 1 << 20}, {OK: true, LatencyMS: 25, DownloadBps: 1 << 20}, {OK: true, LatencyMS: 25, DownloadBps: 1 << 20}}}}
	metrics := []vpnGateQualityMetric{qualityByMeasuredDownload, qualityByOfficialUptime, qualityByOfficialScore, qualityBySessions, qualityByLatency, qualityBySuccess, qualityByStability, qualityByOnlineLoad, qualityByComposite}
	for _, m := range metrics {
		got := topVPNGateQuality([]vpnGateNode{n}, hist, "", m, 5)
		if m == qualityByOnlineLoad || m == qualityByComposite {
			if len(got) != 0 {
				t.Errorf("unknown online load/composite must not be ranked for %s: %+v", m, got)
			}
			continue
		}
		if len(got) != 1 {
			t.Errorf("metric %s missing ranking: %d", m, len(got))
		}
	}
	summary := vpnGateQualitySummary([]vpnGateNode{n}, hist, "")
	for _, label := range []string{"本地实测下载速度", "官方在线时长最长", "官方 Score", "在线人数最少", "Ping/延迟最低", "连接成功率", "稳定性", "在线负载最低", "在线负载10%不可得"} {
		if !strings.Contains(summary, label) {
			t.Errorf("missing UI ranking %q", label)
		}
	}
	if !strings.Contains(summary, "综合分 unknown（在线负载10%不可得）") || !strings.Contains(summary, "本地样本 3") || !strings.Contains(summary, "实测下载") {
		t.Fatalf("missing composite score should preserve and show measured sample details: %s", summary)
	}
	n.TotalUsers = 0
	rows := buildVPNGateQualityRows([]vpnGateNode{n}, hist, vpnGateQualityFilter{})
	if rows[0].Stats.ScoreKnown || rows[0].Stats.OnlineLoadKnown || len(topVPNGateQuality([]vpnGateNode{n}, hist, "", qualityByComposite, 5)) != 0 {
		t.Fatal("missing/invalid online load must not earn a composite score")
	}
}

func TestVPNGateQualitySummaryShowsTenRowsPerRanking(t *testing.T) {
	metrics := []vpnGateQualityMetric{qualityByMeasuredDownload, qualityByOfficialUptime, qualityByOfficialScore, qualityBySessions, qualityByLatency, qualityBySuccess, qualityByStability, qualityByOnlineLoad, qualityByComposite}
	nodes := make([]vpnGateNode, 12)
	history := make(map[string]vpnGateQualityEntry, len(nodes))
	for i := range nodes {
		n := qualityTestNode("JP", fmt.Sprintf("192.0.2.%d", i+1), int64(i+1), i+1, i+1, i+1)
		n.UptimeSeconds = int64(i + 1)
		nodes[i] = n
		history[n.id()] = vpnGateQualityEntry{Samples: []vpnGateQualitySample{
			{OK: true, LatencyMS: int64(i + 1), DownloadBps: int64(i+1) * 1024},
			{OK: true, LatencyMS: int64(i + 1), DownloadBps: int64(i+1) * 1024},
			{OK: true, LatencyMS: int64(i + 1), DownloadBps: int64(i+1) * 1024},
		}}
	}
	for _, metric := range metrics {
		got := topVPNGateQuality(nodes, history, "", metric, 10)
		if metric == qualityByOnlineLoad || metric == qualityByComposite {
			if len(got) != 0 {
				t.Fatalf("metric %s must not fabricate a ranking, got %d", metric, len(got))
			}
		} else if len(got) != 10 {
			t.Fatalf("metric %s should return ten ranked rows, got %d", metric, len(got))
		}
	}
	summary := vpnGateQualitySummary(nodes, history, "")
	if got := strings.Count(summary, "  10."); got != len(metrics)-2 {
		t.Fatalf("only rankable metrics should render ranked row 10 (%d), got %d", len(metrics)-2, got)
	}
	if strings.Contains(summary, "  11.") {
		t.Fatal("summary should cap each ranking at TOP10")
	}
	if got := strings.Count(summary, "数据不足（未排名）"); got != 10 {
		t.Fatalf("composite section should show ten measured nodes as insufficient without ranking, got %d", got)
	}
}

func TestVPNGateOnlineLoadIsUnknownAndLatencyDisplayMatchesRanking(t *testing.T) {
	n := qualityTestNode("JP", "192.0.2.21", 0, 250, 10, 50)
	if _, known := vpnGateOnlineLoad(n); known {
		t.Fatal("VPN Gate historical TotalUsers cannot establish simultaneous online capacity")
	}
	withICMP := vpnGateQualityRow{Node: qualityTestNode("JP", "192.0.2.22", 0, 5, 1, 10), Stats: vpnGateQualityStats{LatencyMS: 5, ICMPLatencyMS: 80}}
	icmpFaster := vpnGateQualityRow{Node: qualityTestNode("JP", "192.0.2.23", 0, 100, 1, 10), Stats: vpnGateQualityStats{LatencyMS: 100, ICMPLatencyMS: 40}}
	rows := rankVPNGateQuality([]vpnGateQualityRow{withICMP, icmpFaster}, qualityByLatency)
	if rows[0].Node.id() != icmpFaster.Node.id() {
		t.Fatalf("latency ranking should prioritize the ICMP measurement, got %+v", rows)
	}
	latency, source, known := vpnGateLatency(rows[1])
	if !known || latency != 80 || source != "本地 ICMP" {
		t.Fatalf("display must use the same ICMP source as ranking: %d %q %v", latency, source, known)
	}
	node := withICMP.Node
	history := map[string]vpnGateQualityEntry{node.id(): {Samples: []vpnGateQualitySample{{OK: true, LatencyMS: 5, DownloadBps: 1024, ICMPStatus: "measured", ICMPAttempts: 1, ICMPReplies: 1, ICMPLatencyMS: 80}}}}
	summary := vpnGateQualitySummary([]vpnGateNode{node}, history, "")
	if !strings.Contains(summary, "80 ms（本地 ICMP）") {
		t.Fatalf("latency summary should display sorted ICMP latency and source: %s", summary)
	}
}

type qualityRoundTripper func(*http.Request) (*http.Response, error)

func (f qualityRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestVPNGateIPCrossCheckRequiresTwoPositiveSources(t *testing.T) {
	response := func(body string) *http.Response {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
	}
	client := func(body string) *http.Client {
		return &http.Client{Transport: qualityRoundTripper(func(*http.Request) (*http.Response, error) { return response(body), nil })}
	}
	residentialJSON := `{"success":true,"connection":{"asn":0,"org":"Korea Telecom","isp":"Korea Telecom"},"security":{"anonymous":false,"proxy":false,"vpn":false,"tor":false,"hosting":false}}`
	first := vpnGateNode{IP: "192.0.2.44", HostName: "relay", Class: classSuspect, ClassV: classifierGen}
	enrichClassify(&first, ipAPIResult{Status: "success", ISP: "Korea Telecom", Org: "Korea Telecom", Query: first.IP, Proxy: false})
	if first.Class != classResidential {
		t.Fatalf("fixture first-source classification: %+v", first)
	}
	agreedRows := []vpnGateNode{first}
	crossCheckClasses(context.Background(), client(residentialJSON), agreedRows)
	agreed := agreedRows[0]
	if agreed.IPQualityStatus != "corroborated" || agreed.Class != classResidential || !strings.Contains(agreed.IPSourceEvidence, "ipwho.is") {
		t.Fatalf("agreed independent sources not recorded: %+v", agreed)
	}
	conflictJSON := `{"success":true,"connection":{"asn":0,"org":"Hosting","isp":"Hosting"},"security":{"anonymous":false,"proxy":false,"vpn":false,"tor":false,"hosting":true}}`
	conflictRows := []vpnGateNode{first}
	crossCheckClasses(context.Background(), client(conflictJSON), conflictRows)
	conflict := conflictRows[0]
	if conflict.IPQualityStatus != "conflict" || conflict.Class != classSuspect {
		t.Fatalf("contradictory sources should be a conflict, not a confirmed class: %+v", conflict)
	}
	onlyFalse := vpnGateNode{IP: "192.0.2.45", Class: classSuspect, ClassV: classifierGen, IPSourceEvidence: "ip-api status=success proxy=false; generic ISP"}
	blankJSON := `{"success":true,"connection":{"asn":0,"org":"Generic","isp":"Generic"},"security":{"anonymous":false,"proxy":false,"vpn":false,"tor":false,"hosting":false}}`
	onlyFalseRows := []vpnGateNode{onlyFalse}
	crossCheckClasses(context.Background(), client(blankJSON), onlyFalseRows)
	onlyFalse = onlyFalseRows[0]
	if onlyFalse.IPQualityStatus == "corroborated" || onlyFalse.Class == classResidential || !strings.Contains(onlyFalse.IPSourceEvidence, "proxy=false") || !strings.Contains(onlyFalse.IPSourceEvidence, "ipwho.is") {
		t.Fatalf("a proxy=false flag was wrongly treated as second-source confirmation: %+v", onlyFalse)
	}
}
