package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Quality values are based only on locally completed probe outcomes. Official
// VPN Gate fields remain separately labelled and are never substituted for them.
const vpnGateQualityMinSamples = 3
const vpnGateQualityHistoryLimit = 40
const vpnGateQualityFileName = "vpngate-quality-history.json"

type vpnGateQualitySample struct {
	At            time.Time `json:"at"`
	OK            bool      `json:"ok"`
	LatencyMS     int64     `json:"latency_ms,omitempty"`
	DownloadBps   int64     `json:"download_bps,omitempty"`
	ICMPAttempts  int       `json:"icmp_attempts,omitempty"`
	ICMPReplies   int       `json:"icmp_replies,omitempty"`
	ICMPLatencyMS int64     `json:"icmp_latency_ms,omitempty"`
	ICMPStatus    string    `json:"icmp_status,omitempty"`
}

type vpnGateQualityEntry struct {
	Samples     []vpnGateQualitySample `json:"samples,omitempty"`
	Favorite    bool                   `json:"favorite,omitempty"`
	Blacklisted bool                   `json:"blacklisted,omitempty"`
}

type vpnGateQualityFile struct {
	Nodes map[string]vpnGateQualityEntry `json:"nodes"`
}

var vpnGateQualityMu sync.Mutex

func vpnGateQualityPath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, vpnGateQualityFileName), nil
}

func loadVPNGateQualityLocked() map[string]vpnGateQualityEntry {
	p, err := vpnGateQualityPath()
	if err != nil {
		return map[string]vpnGateQualityEntry{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return map[string]vpnGateQualityEntry{}
	}
	var f vpnGateQualityFile
	if json.Unmarshal(raw, &f) != nil || f.Nodes == nil {
		return map[string]vpnGateQualityEntry{}
	}
	return f.Nodes
}

func saveVPNGateQualityLocked(entries map[string]vpnGateQualityEntry) error {
	p, err := vpnGateQualityPath()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(vpnGateQualityFile{Nodes: entries}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err = os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err = os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func vpnGateQualitySnapshot() map[string]vpnGateQualityEntry {
	vpnGateQualityMu.Lock()
	defer vpnGateQualityMu.Unlock()
	in := loadVPNGateQualityLocked()
	out := make(map[string]vpnGateQualityEntry, len(in))
	for k, v := range in {
		v.Samples = append([]vpnGateQualitySample(nil), v.Samples...)
		out[k] = v
	}
	return out
}

func recordVPNGateQuality(id string, ok bool, latencyMS, downloadBps int64) error {
	return recordVPNGateQualityBatch(map[string]vpnGateQualitySample{id: {At: time.Now(), OK: ok, LatencyMS: latencyMS, DownloadBps: downloadBps}})
}

func recordVPNGateQualityBatch(samples map[string]vpnGateQualitySample) error {
	if len(samples) == 0 {
		return nil
	}
	vpnGateQualityMu.Lock()
	defer vpnGateQualityMu.Unlock()
	m := loadVPNGateQualityLocked()
	now := time.Now()
	for id, sample := range samples {
		if id == "" {
			continue
		}
		if sample.At.IsZero() {
			sample.At = now
		}
		e := m[id]
		e.Samples = append(e.Samples, sample)
		if len(e.Samples) > vpnGateQualityHistoryLimit {
			e.Samples = append([]vpnGateQualitySample(nil), e.Samples[len(e.Samples)-vpnGateQualityHistoryLimit:]...)
		}
		m[id] = e
	}
	return saveVPNGateQualityLocked(m)
}

func setVPNGateQualityFlag(id, flag string, value bool) error {
	if id == "" {
		return fmt.Errorf("empty node id")
	}
	vpnGateQualityMu.Lock()
	defer vpnGateQualityMu.Unlock()
	m := loadVPNGateQualityLocked()
	e := m[id]
	switch flag {
	case "favorite":
		e.Favorite = value
	case "blacklist":
		e.Blacklisted = value
	default:
		return fmt.Errorf("unknown quality flag")
	}
	m[id] = e
	return saveVPNGateQualityLocked(m)
}

type vpnGateQualityStats struct {
	Samples         int     `json:"samples"`
	SuccessRate     float64 `json:"success_rate,omitempty"`
	Stability       float64 `json:"stability,omitempty"` // 0..100, based on latency dispersion
	LatencyMS       int64   `json:"measured_latency_ms,omitempty"`
	DownloadBps     int64   `json:"measured_download_bps,omitempty"`
	OnlineLoadPct   float64 `json:"official_online_load_pct,omitempty"`
	OnlineLoadKnown bool    `json:"official_online_load_known"`
	Score           float64 `json:"score,omitempty"`
	ScoreKnown      bool    `json:"score_known"`
	SuccessKnown    bool    `json:"success_known"`
	StabilityKnown  bool    `json:"stability_known"`
	ICMPAttempts    int     `json:"icmp_attempts,omitempty"`
	ICMPReplies     int     `json:"icmp_replies,omitempty"`
	ICMPLossPct     float64 `json:"icmp_loss_pct,omitempty"`
	ICMPLatencyMS   int64   `json:"icmp_latency_ms,omitempty"`
	ICMPKnown       bool    `json:"icmp_known"`
}

func calculateVPNGateQuality(samples []vpnGateQualitySample, node ...vpnGateNode) vpnGateQualityStats {
	maxScore := 0
	if len(node) > 0 {
		maxScore = node[0].Score
	}
	return calculateVPNGateQualityWithScoreScale(samples, node, maxScore)
}

func calculateVPNGateQualityWithScoreScale(samples []vpnGateQualitySample, node []vpnGateNode, officialScoreMax int) vpnGateQualityStats {
	s := vpnGateQualityStats{Samples: len(samples)}
	if len(samples) == 0 {
		return s
	}
	okN := 0
	var lats, speeds []int64
	var icmpLatencyTotal int64
	icmpLatencySamples := 0
	for _, x := range samples {
		if x.OK {
			okN++
		}
		if x.OK && x.LatencyMS > 0 {
			lats = append(lats, x.LatencyMS)
		}
		if x.OK && x.DownloadBps > 0 {
			speeds = append(speeds, x.DownloadBps)
		}
		if x.ICMPStatus == "measured" && x.ICMPAttempts > 0 && x.ICMPReplies >= 0 && x.ICMPReplies <= x.ICMPAttempts {
			s.ICMPAttempts += x.ICMPAttempts
			s.ICMPReplies += x.ICMPReplies
			if x.ICMPReplies > 0 {
				icmpLatencyTotal += x.ICMPLatencyMS
				icmpLatencySamples++
			}
		}
	}
	if s.ICMPAttempts > 0 {
		s.ICMPLossPct = float64(s.ICMPAttempts-s.ICMPReplies) * 100 / float64(s.ICMPAttempts)
		s.ICMPKnown = true
	}
	if icmpLatencySamples > 0 {
		s.ICMPLatencyMS = icmpLatencyTotal / int64(icmpLatencySamples)
	}
	if len(lats) > 0 {
		sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
		s.LatencyMS = lats[len(lats)/2]
	}
	if len(speeds) > 0 {
		sort.Slice(speeds, func(i, j int) bool { return speeds[i] < speeds[j] })
		s.DownloadBps = speeds[len(speeds)/2]
	}
	if len(samples) >= vpnGateQualityMinSamples {
		s.SuccessKnown = true
		s.SuccessRate = float64(okN) * 100 / float64(len(samples))
		if len(lats) >= vpnGateQualityMinSamples {
			mean := 0.0
			for _, v := range lats {
				mean += float64(v)
			}
			mean /= float64(len(lats))
			variance := 0.0
			for _, v := range lats {
				d := float64(v) - mean
				variance += d * d
			}
			variance /= float64(len(lats))
			cv := 0.0
			if mean > 0 {
				cv = 100 * (sqrtFloat(variance) / mean)
			}
			s.Stability = clampQuality(100-cv, 0, 100)
			s.StabilityKnown = true
		}
	}
	// Scoring requires at least three successful local latency and download
	// observations plus both official inputs; missing evidence is never guessed.
	if s.SuccessKnown && s.StabilityKnown && len(lats) >= vpnGateQualityMinSamples && len(speeds) >= vpnGateQualityMinSamples && len(node) > 0 {
		n := node[0]
		load, loadKnown := vpnGateOnlineLoad(n)
		if n.Score > 0 && officialScoreMax > 0 && loadKnown {
			s.OnlineLoadPct = load
			s.OnlineLoadKnown = true
			speed := clampQuality(float64(s.DownloadBps)/(20*1024*1024)*100, 0, 100)
			latency := clampQuality(100-float64(s.LatencyMS)/10, 0, 100)
			loadScore := 100 - clampQuality(load, 0, 100)
			officialScore := clampQuality(float64(n.Score)*100/float64(officialScoreMax), 0, 100)
			s.Score = s.SuccessRate*.25 + latency*.20 + speed*.20 + s.Stability*.20 + loadScore*.10 + officialScore*.05
			s.ScoreKnown = true
		}
	}
	return s
}

// VPN Gate TotalUsers is a historical cumulative user count, not simultaneous
// node capacity. It cannot be used to infer an online-load percentage.
func vpnGateOnlineLoad(n vpnGateNode) (float64, bool) {
	return 0, false
}

func sqrtFloat(v float64) float64 {
	// Newton iteration avoids adding a dependency to the pure-Go quality layer.
	if v <= 0 {
		return 0
	}
	x := v
	for i := 0; i < 32; i++ {
		n := (x + v/x) / 2
		if n == x {
			break
		}
		x = n
	}
	return x
}
func clampQuality(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type vpnGateQualityRow struct {
	Node        vpnGateNode         `json:"node"`
	Stats       vpnGateQualityStats `json:"local_history"`
	Rank        int                 `json:"rank,omitempty"`
	Favorite    bool                `json:"favorite"`
	Blacklisted bool                `json:"blacklisted"`
	Source      string              `json:"source"`
}

type vpnGateQualityFilter struct {
	MinOfficialDownloadBps int64
	MinMeasuredDownloadBps int64
	MaxOfficialLatencyMS   int64
	MaxOnlineUsers         int
	MinSuccessRate         float64
	MinStability           float64
	Country                string
	Transport              string
	IPType                 string
	IPStatus               string
	ExcludeBlacklisted     bool
}

// parseVPNGateQualityFilter accepts semicolon-separated key=value clauses;
// zero/empty fields mean no constraint. Example: country=JP;type=tcp;min_download=1000000;max_latency=300;max_users=50;min_success=80;min_stability=60
func parseVPNGateQualityFilter(input string) (vpnGateQualityFilter, error) {
	var f vpnGateQualityFilter
	for _, clause := range strings.Split(input, ";") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		k, v, ok := strings.Cut(clause, "=")
		if !ok {
			return f, fmt.Errorf("过滤条件应为 key=value: %s", clause)
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		parseInt := func() (int64, error) { return strconv.ParseInt(v, 10, 64) }
		parseFloat := func() (float64, error) { return strconv.ParseFloat(v, 64) }
		switch k {
		case "country":
			f.Country = strings.ToUpper(v)
		case "type", "transport":
			if v != "" && !strings.EqualFold(v, "tcp") && !strings.EqualFold(v, "udp") {
				return f, fmt.Errorf("type/transport 仅支持 tcp 或 udp；IP 分类请用 ip_type")
			}
			f.Transport = strings.ToLower(v)
		case "ip_type":
			switch strings.ToLower(v) {
			case "", "confirmed-residential", "suspected-residential", "datacenter", "proxy-flagged", "conflict", "single-source", "unknown":
				f.IPType = strings.ToLower(v)
			default:
				return f, fmt.Errorf("unsupported ip_type %q", v)
			}
		case "ip_status":
			switch strings.ToLower(v) {
			case "", "corroborated", "conflict", "single-source", "unknown":
				f.IPStatus = strings.ToLower(v)
			default:
				return f, fmt.Errorf("unsupported ip_status %q", v)
			}
		case "min_download":
			n, e := parseInt()
			if e != nil || n < 0 {
				return f, fmt.Errorf("min_download 必须为非负字节/秒")
			}
			f.MinOfficialDownloadBps = n
		case "min_measured_download":
			n, e := parseInt()
			if e != nil || n < 0 {
				return f, fmt.Errorf("min_measured_download 必须为非负字节/秒")
			}
			f.MinMeasuredDownloadBps = n
		case "max_latency":
			n, e := parseInt()
			if e != nil || n < 0 {
				return f, fmt.Errorf("max_latency 必须为非负毫秒")
			}
			f.MaxOfficialLatencyMS = n
		case "max_users":
			n, e := parseInt()
			if e != nil || n < 0 || n > int64(^uint(0)>>1) {
				return f, fmt.Errorf("max_users 必须为非负整数")
			}
			f.MaxOnlineUsers = int(n)
		case "min_success":
			n, e := parseFloat()
			if e != nil || n < 0 || n > 100 {
				return f, fmt.Errorf("min_success 必须在 0-100")
			}
			f.MinSuccessRate = n
		case "min_stability":
			n, e := parseFloat()
			if e != nil || n < 0 || n > 100 {
				return f, fmt.Errorf("min_stability 必须在 0-100")
			}
			f.MinStability = n
		default:
			return f, fmt.Errorf("未知过滤字段: %s", k)
		}
	}
	return f, nil
}

type vpnGateQualityMetric string

const (
	qualityByMeasuredDownload vpnGateQualityMetric = "measured_download"
	qualityByOfficialUptime   vpnGateQualityMetric = "official_uptime"
	qualityByOfficialScore    vpnGateQualityMetric = "official_score"
	qualityByLatency          vpnGateQualityMetric = "latency"
	qualityBySessions         vpnGateQualityMetric = "sessions"
	qualityBySuccess          vpnGateQualityMetric = "success"
	qualityByStability        vpnGateQualityMetric = "stability"
	qualityByOnlineLoad       vpnGateQualityMetric = "online_load"
	qualityByComposite        vpnGateQualityMetric = "composite"
)

func buildVPNGateQualityRows(nodes []vpnGateNode, history map[string]vpnGateQualityEntry, f vpnGateQualityFilter) []vpnGateQualityRow {
	out := make([]vpnGateQualityRow, 0, len(nodes))
	maxOfficialScore := 0
	for _, n := range nodes {
		if n.Score > maxOfficialScore {
			maxOfficialScore = n.Score
		}
	}
	for _, n := range nodes {
		e := history[n.id()]
		s := calculateVPNGateQualityWithScoreScale(e.Samples, []vpnGateNode{n}, maxOfficialScore)
		if load, ok := vpnGateOnlineLoad(n); ok {
			s.OnlineLoadPct = load
			s.OnlineLoadKnown = true
		}
		if f.ExcludeBlacklisted && e.Blacklisted {
			continue
		}
		if f.Country != "" && !strings.EqualFold(f.Country, n.CountryShort) {
			continue
		}
		if f.Transport != "" && !strings.EqualFold(f.Transport, n.transport()) {
			continue
		}

		if f.IPType != "" && vpnGateIPType(n) != f.IPType {
			continue
		}
		if f.IPStatus != "" && normalizedIPStatus(n) != f.IPStatus {
			continue
		}
		if f.MinOfficialDownloadBps > 0 && n.Speed < f.MinOfficialDownloadBps {
			continue
		}
		if f.MinMeasuredDownloadBps > 0 && s.DownloadBps < f.MinMeasuredDownloadBps {
			continue
		}
		if f.MaxOfficialLatencyMS > 0 && (n.PingMS <= 0 || int64(n.PingMS) > f.MaxOfficialLatencyMS) {
			continue
		}
		if f.MaxOnlineUsers > 0 && (n.Sessions < 0 || n.Sessions > f.MaxOnlineUsers) {
			continue
		}
		if f.MinSuccessRate > 0 && (!s.SuccessKnown || s.SuccessRate < f.MinSuccessRate) {
			continue
		}
		if f.MinStability > 0 && (!s.StabilityKnown || s.Stability < f.MinStability) {
			continue
		}
		src := "VPN Gate 官方字段 + 本地历史"
		if s.Samples == 0 {
			src = "VPN Gate 官方字段；本地实测 unknown"
		}
		out = append(out, vpnGateQualityRow{Node: n, Stats: s, Favorite: e.Favorite, Blacklisted: e.Blacklisted, Source: src})
	}
	return out
}

func normalizedIPStatus(n vpnGateNode) string {
	switch n.IPQualityStatus {
	case "corroborated", "conflict", "single-source":
		return n.IPQualityStatus
	default:
		return "unknown"
	}
}

func vpnGateLatency(r vpnGateQualityRow) (int64, string, bool) {
	if r.Stats.ICMPLatencyMS > 0 {
		return r.Stats.ICMPLatencyMS, "本地 ICMP", true
	}
	if r.Stats.LatencyMS > 0 {
		return r.Stats.LatencyMS, "本地 OpenVPN", true
	}
	if r.Node.PingMS > 0 {
		return int64(r.Node.PingMS), "VPN Gate 官方 Ping", true
	}
	return 0, "", false
}

func vpnGateIPType(n vpnGateNode) string {
	if n.ProxyFlag {
		return "proxy-flagged"
	}
	switch normalizedIPStatus(n) {
	case "conflict":
		return "conflict"
	case "single-source":
		return "single-source"
	case "corroborated":
		switch n.Class {
		case classResidential:
			return "confirmed-residential"
		case classDatacenter:
			return "datacenter"
		}
	}
	if n.ClassV >= classifierGen && n.Class == classDatacenter {
		return "datacenter"
	}
	if n.ClassV >= classifierGen && n.Class == classSuspect {
		return "suspected-residential"
	}
	return "unknown"
}

func rankVPNGateQuality(rows []vpnGateQualityRow, metric vpnGateQualityMetric) []vpnGateQualityRow {
	out := append([]vpnGateQualityRow(nil), rows...)
	value := func(r vpnGateQualityRow) (float64, bool) {
		s := r.Stats
		switch metric {
		case qualityByMeasuredDownload:
			return float64(s.DownloadBps), s.DownloadBps > 0
		case qualityByOfficialUptime:
			return float64(r.Node.UptimeSeconds), r.Node.UptimeSeconds > 0
		case qualityByOfficialScore:
			return float64(r.Node.Score), r.Node.Score > 0
		case qualityByLatency:
			latency, _, known := vpnGateLatency(r)
			return float64(latency), known
		case qualityBySessions:
			return float64(r.Node.Sessions), r.Node.Sessions >= 0
		case qualityByOnlineLoad:
			load, ok := vpnGateOnlineLoad(r.Node)
			return load, ok
		case qualityBySuccess:
			return s.SuccessRate, s.SuccessKnown
		case qualityByStability:
			return s.Stability, s.StabilityKnown
		case qualityByComposite:
			return s.Score, s.ScoreKnown
		default:
			return 0, false
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, ak := value(out[i])
		b, bk := value(out[j])
		if ak != bk {
			return ak
		}
		if !ak {
			return out[i].Node.id() < out[j].Node.id()
		}
		if metric == qualityByLatency || metric == qualityBySessions || metric == qualityByOnlineLoad {
			return a < b
		}
		if a != b {
			return a > b
		}
		return out[i].Node.id() < out[j].Node.id()
	})
	return out
}

func topVPNGateQuality(nodes []vpnGateNode, history map[string]vpnGateQualityEntry, country string, metric vpnGateQualityMetric, limit int) []vpnGateQualityRow {
	rows := buildVPNGateQualityRows(nodes, history, vpnGateQualityFilter{Country: country, ExcludeBlacklisted: true})
	known := rows[:0]
	for _, r := range rows {
		s := r.Stats
		valid := false
		switch metric {
		case qualityByMeasuredDownload:
			valid = r.Stats.DownloadBps > 0
		case qualityByOfficialUptime:
			valid = r.Node.UptimeSeconds > 0
		case qualityByOfficialScore:
			valid = r.Node.Score > 0
		case qualityByLatency:
			_, _, valid = vpnGateLatency(r)
		case qualityBySessions:
			valid = r.Node.Sessions >= 0
		case qualityByOnlineLoad:
			_, valid = vpnGateOnlineLoad(r.Node)
		case qualityBySuccess:
			valid = s.SuccessKnown
		case qualityByStability:
			valid = s.StabilityKnown
		case qualityByComposite:
			valid = s.ScoreKnown
		}
		if valid {
			known = append(known, r)
		}
	}
	rows = known
	rows = rankVPNGateQuality(rows, metric)
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

func exportVPNGateQuality(rows []vpnGateQualityRow, format string) ([]byte, error) {
	switch strings.ToLower(format) {
	case "json":
		safe := append([]vpnGateQualityRow(nil), rows...)
		for i := range safe {
			safe[i].Node.Profile = ""
		}
		return json.MarshalIndent(safe, "", "  ")
	case "csv":
		var b strings.Builder
		w := csv.NewWriter(&b)
		_ = w.Write([]string{"rank", "id", "country", "country_code", "ip", "port", "type", "official_speed_bps", "official_ping_ms", "official_sessions", "official_uptime_seconds", "official_total_users", "official_online_load_pct", "official_score", "ip_type", "ip_status", "measured_samples", "measured_success_rate_pct", "measured_stability_pct", "measured_latency_ms", "measured_download_bps", "icmp_attempts", "icmp_replies", "icmp_echo_unanswered_pct", "icmp_latency_ms", "icmp_status", "icmp_note", "composite_score", "score_status", "favorite", "blacklisted", "source", "ip_quality_status", "ip_source_evidence"})
		for _, r := range rows {
			s := r.Stats
			score, status := "", "insufficient data: online load unknown"
			if s.ScoreKnown {
				score = fmt.Sprintf("%.1f", s.Score)
				status = "measured"
			}
			sr, st := "", ""
			if s.SuccessKnown {
				sr = fmt.Sprintf("%.1f", s.SuccessRate)
			}
			if s.StabilityKnown {
				st = fmt.Sprintf("%.1f", s.Stability)
			}
			icmpLoss := "unknown"
			if s.ICMPKnown {
				icmpLoss = fmt.Sprintf("%.1f", s.ICMPLossPct)
			}
			icmpStatus, icmpNote := "unknown", "ICMP Echo 未响应比例；可能包含节点/防火墙过滤，不代表所有协议丢包"
			if s.ICMPKnown {
				icmpStatus = "measured"
			}
			load := "unknown"
			if s.OnlineLoadKnown {
				load = fmt.Sprintf("%.2f", s.OnlineLoadPct)
			}
			_ = w.Write([]string{fmt.Sprint(r.Rank), r.Node.id(), r.Node.CountryLong, r.Node.CountryShort, r.Node.IP, fmt.Sprint(r.Node.Port), r.Node.transport(), fmt.Sprint(r.Node.Speed), fmt.Sprint(r.Node.PingMS), fmt.Sprint(r.Node.Sessions), fmt.Sprint(r.Node.UptimeSeconds), fmt.Sprint(r.Node.TotalUsers), load, fmt.Sprint(r.Node.Score), vpnGateIPType(r.Node), normalizedIPStatus(r.Node), fmt.Sprint(s.Samples), sr, st, fmt.Sprint(s.LatencyMS), fmt.Sprint(s.DownloadBps), fmt.Sprint(s.ICMPAttempts), fmt.Sprint(s.ICMPReplies), icmpLoss, fmt.Sprint(s.ICMPLatencyMS), icmpStatus, icmpNote, score, status, fmt.Sprint(r.Favorite), fmt.Sprint(r.Blacklisted), r.Source, r.Node.IPQualityStatus, r.Node.IPSourceEvidence})
		}
		w.Flush()
		return []byte("\xef\xbb\xbf" + b.String()), w.Error()
	case "txt":
		var b strings.Builder
		for i, r := range rows {
			s := r.Stats
			score := "unknown（数据不足：在线负载10%不可得）"
			if s.ScoreKnown {
				score = fmt.Sprintf("%.1f/100", s.Score)
			}
			load := "unknown"
			if s.OnlineLoadKnown {
				load = fmt.Sprintf("%.2f%%", s.OnlineLoadPct)
			}
			icmp := "unknown"
			if s.ICMPKnown {
				icmp = fmt.Sprintf("Echo 未响应 %.1f%% (%d/%d replies；可能含过滤)", s.ICMPLossPct, s.ICMPReplies, s.ICMPAttempts)
			}
			fmt.Fprintf(&b, "%d. rank %d · %s %s %s:%d %s | 官方速度 %d bps / 官方 Ping %d ms / 本地 ICMP Echo 未响应比例 %s / ICMP 延迟 %d ms | 在线负载 %s / 在线人数 %d / 官方 Score %d / uptime %d 秒 / total users %d | IP 类型 %s (%s) | 本地样本 %d，成功率 %s，稳定性 %s | 综合分 %s | 来源：%s | IP 双源状态：%s | 证据：%s\n", i+1, r.Rank, r.Node.CountryLong, r.Node.CountryShort, r.Node.IP, r.Node.Port, r.Node.transport(), r.Node.Speed, r.Node.PingMS, icmp, s.ICMPLatencyMS, load, r.Node.Sessions, r.Node.Score, r.Node.UptimeSeconds, r.Node.TotalUsers, vpnGateIPType(r.Node), normalizedIPStatus(r.Node), s.Samples, unknownPct(s.SuccessRate, s.SuccessKnown), unknownPct(s.Stability, s.StabilityKnown), score, r.Source, r.Node.IPQualityStatus, r.Node.IPSourceEvidence)
		}
		return []byte(b.String()), nil
	default:
		return nil, fmt.Errorf("unsupported export format %q", format)
	}
}
func unknownPct(v float64, ok bool) string {
	if !ok {
		return "unknown/数据不足"
	}
	return fmt.Sprintf("%.1f%%", v)
}

func vpnGateQualitySummary(nodes []vpnGateNode, history map[string]vpnGateQualityEntry, country string) string {
	metrics := []struct {
		key   vpnGateQualityMetric
		title string
	}{
		{qualityByMeasuredDownload, "本地实测下载速度 TOP（B/s；非官方 Speed）"},
		{qualityByOfficialUptime, "VPN Gate 官方在线时长最长 TOP（秒）"},
		{qualityByOfficialScore, "VPN Gate 官方 Score TOP（原始分）"},
		{qualityBySessions, "VPN Gate 官方在线人数最少 TOP（人）"},
		{qualityByLatency, "Ping/延迟最低 TOP（优先本地 ICMP Echo；其次本地 OpenVPN 握手；最后 VPN Gate 官方 Ping，ms）"},
		{qualityBySuccess, "本地实测连接成功率 TOP（%）"},
		{qualityByStability, "本地实测稳定性 TOP（%：延迟离散度反向指标）"},
		{qualityByOnlineLoad, "VPN Gate 在线负载最低 TOP（unknown：官方 TotalUsers 为历史累计数，非同时在线容量）"},
		{qualityByComposite, "综合质量 TOP（/100；成功25% + 实测延迟20% + 实测下载20% + 稳定性20% + 在线负载10% + 官方 Score 相对池内最高值归一化后5%；在线负载不可得时综合分数据不足）"},
	}
	var b strings.Builder
	scope := "全球"
	if country != "" {
		scope = "国家 " + strings.ToUpper(country)
	}
	fmt.Fprintf(&b, "VPN Gate %s排行榜 · 官方字段与本地实测分开标记\n", scope)
	for _, m := range metrics {
		fmt.Fprintf(&b, "\n%s\n", m.title)
		rows := topVPNGateQuality(nodes, history, country, m.key, 10)
		if len(rows) == 0 {
			if m.key == qualityByOnlineLoad {
				b.WriteString("  unknown；TotalUsers 是 VPN Gate 历史累计总用户数，不代表节点同时在线容量，因此不生成在线负载排名。\n")
				continue
			}
			if m.key == qualityByComposite {
				candidates := buildVPNGateQualityRows(nodes, history, vpnGateQualityFilter{Country: country, ExcludeBlacklisted: true})
				withSamples := candidates[:0]
				for _, candidate := range candidates {
					if candidate.Stats.Samples > 0 {
						withSamples = append(withSamples, candidate)
					}
				}
				sort.Slice(withSamples, func(i, j int) bool { return withSamples[i].Node.id() < withSamples[j].Node.id() })
				if len(withSamples) > 10 {
					withSamples = withSamples[:10]
				}
				if len(withSamples) == 0 {
					b.WriteString("  综合分数据不足（在线负载10%不可得）；暂无本地实测样本可展示。\n")
					continue
				}
				for _, candidate := range withSamples {
					s := candidate.Stats
					latency := "unknown"
					if s.LatencyMS > 0 {
						latency = fmt.Sprintf("%d ms", s.LatencyMS)
					}
					download := "unknown"
					if s.DownloadBps > 0 {
						download = fmt.Sprintf("%d B/s", s.DownloadBps)
					}
					fmt.Fprintf(&b, "  数据不足（未排名）· %s %s %s:%d %s · 综合分 unknown（在线负载10%%不可得）· 本地样本 %d · 成功率 %s · 稳定性 %s · 实测 OpenVPN 延迟 %s · 实测下载 %s\n", candidate.Node.CountryLong, candidate.Node.CountryShort, candidate.Node.IP, candidate.Node.Port, candidate.Node.transport(), s.Samples, unknownPct(s.SuccessRate, s.SuccessKnown), unknownPct(s.Stability, s.StabilityKnown), latency, download)
				}
				continue
			}
			b.WriteString("  暂无可排名数据\n")
			continue
		}
		for i, r := range rows {
			s := r.Stats
			v := ""
			switch m.key {
			case qualityByMeasuredDownload:
				v = fmt.Sprintf("%d B/s（本地实测）", s.DownloadBps)
			case qualityByOfficialUptime:
				v = fmt.Sprintf("%d 秒（VPN Gate 官方）", r.Node.UptimeSeconds)
			case qualityByOfficialScore:
				v = fmt.Sprintf("%d（VPN Gate 官方 Score）", r.Node.Score)
			case qualityBySessions:
				v = fmt.Sprintf("%d 人（VPN Gate 官方）", r.Node.Sessions)
			case qualityByLatency:
				latency, source, _ := vpnGateLatency(r)
				v = fmt.Sprintf("%d ms（%s）", latency, source)
			case qualityBySuccess:
				v = unknownPct(s.SuccessRate, s.SuccessKnown)
			case qualityByStability:
				v = unknownPct(s.Stability, s.StabilityKnown)
			case qualityByOnlineLoad:
				v = "unknown（无法据官方 TotalUsers 推断在线负载）"
			case qualityByComposite:
				if s.ScoreKnown {
					v = fmt.Sprintf("%.1f/100", s.Score)
				} else {
					v = "unknown（在线负载10%不可得，综合分数据不足）"
				}
			}
			icmp := "ICMP Echo 未响应率 unknown"
			if s.ICMPKnown {
				icmp = fmt.Sprintf("ICMP Echo 未响应率 %.1f%%（可能含节点过滤）", s.ICMPLossPct)
			}
			fmt.Fprintf(&b, "  %d. %s [%s] %s:%d %s · %s · %s · 本地样本 %d · IP 类型 %s / 双源状态 %s\n", i+1, r.Node.CountryLong, r.Node.CountryShort, r.Node.IP, r.Node.Port, r.Node.transport(), v, icmp, s.Samples, vpnGateIPType(r.Node), normalizedIPStatus(r.Node))
		}
	}
	return b.String()
}
