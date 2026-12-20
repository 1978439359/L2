// Package ipcheck cross-validates one IP address against several free IP
// intelligence sources and folds their answers into a single report:
// residential credibility, purity, line type and risk flags.
//
// Rules (L fork spec):
//   - every source is optional evidence; a source that times out, is rate
//     limited, refuses, or simply has no data is "unknown" and skipped;
//   - unknown never counts as unclean;
//   - no single source decides: a risk is only "有" when two or more sources
//     agree, one positive vote is "疑似";
//   - keyed sources (proxycheck.io, ipapi.is, AbuseIPDB, IPQualityScore,
//     IPinfo) are extra evidence only and are queried only when a key is set
//     (proxycheck.io and ipapi.is also answer a small keyless quota).
//
// Endpoints were verified with curl on 2026-12-20 (see NOTES.md); ipapi.is
// could not be reached from the build sandbox and is coded from its docs.
package ipcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Line types.
const (
	TypeResidential = "residential"
	TypeMobile      = "mobile"
	TypeBusiness    = "business"
	TypeDatacenter  = "datacenter"
)

// Verdicts for a single risk.
const (
	RiskYes     = "有"
	RiskSuspect = "疑似"
	RiskLow     = "低"
	RiskNo      = "无"
	RiskUnknown = "未知"
)

// Keys holds the optional API keys. Empty means "not configured".
type Keys struct {
	ProxyCheck string
	IPAPIis    string
	AbuseIPDB  string
	IPQS       string
	IPinfo     string
}

// Endpoints lets tests point the sources at a local server.
type Endpoints struct {
	IPLogs, IPNetCoffee, IPTo, IP2Location, IPAPI, IPWho string
	ProxyCheck, IPAPIis, AbuseIPDB, IPQS, IPinfo         string
}

// DefaultEndpoints are the real free endpoints (format strings take the IP).
func DefaultEndpoints() Endpoints {
	return Endpoints{
		IPLogs:      "https://iplogs.com/v1/check/%s",
		IPNetCoffee: "https://ipnet.coffee/api/v1/ip/%s",
		IPTo:        "https://ipto.to/v1/ip/%s",
		IP2Location: "https://api.ip2location.io/?ip=%s",
		// ip-api's free tier is HTTP only.
		IPAPI:      "http://ip-api.com/json/%s?fields=status,message,countryCode,isp,org,as,mobile,proxy,hosting,query",
		IPWho:      "https://ipwho.is/%s",
		ProxyCheck: "https://proxycheck.io/v2/%s?vpn=1&asn=1&risk=1",
		IPAPIis:    "https://api.ipapi.is/?q=%s",
		AbuseIPDB:  "https://api.abuseipdb.com/api/v2/check?maxAgeInDays=90&ipAddress=%s",
		IPQS:       "https://ipqualityscore.com/api/json/ip/%s/%s?strictness=0",
		IPinfo:     "https://ipinfo.io/%s/json",
	}
}

// Source is one source's normalised answer. A nil flag means the source did
// not say.
type Source struct {
	Name    string
	OK      bool   // answered with usable data
	Note    string // why it is unknown, or a short summary
	Type    string // one of the Type* constants, or ""
	ASN     string
	Org     string
	CC      string
	VPN     *bool
	Proxy   *bool
	Tor     *bool
	Hosting *bool
	// ResProxy is a source's explicit residential-proxy claim.
	ResProxy  *bool
	Blacklist *bool
	// Abuse is a 0-100 abuse/fraud score, -1 when not given.
	Abuse int
	// Purity is the source's own 0-100 cleanliness score, -1 when not given.
	Purity int
}

// Report is the folded verdict.
type Report struct {
	IP       string
	Sources  []Source
	Answered int
	// Type is the consensus line type ("" = unknown).
	Type string
	// ResidentialCred is 高 / 中 / 低 / 未知.
	ResidentialCred string
	// Purity is 0-100, -1 when nothing answered.
	Purity int
	// Risks: VPN, 代理, Tor, 住宅代理, 黑名单 → 有/疑似/低/无/未知.
	Risks map[string]string
	Org   string
	ASN   string
	CC    string
}

// RiskOrder is the display order of Report.Risks.
var RiskOrder = []string{"VPN", "代理", "Tor", "住宅代理", "黑名单"}

type checker struct {
	client *http.Client
	ep     Endpoints
	keys   Keys
}

// Check queries every applicable source concurrently and folds the answers.
// client should route through the tunnel when one is up, so the lookups do
// not reveal the user's own address; perSource bounds each request.
func Check(ctx context.Context, client *http.Client, ip string, keys Keys, ep Endpoints, perSource time.Duration) Report {
	if client == nil {
		client = &http.Client{}
	}
	if perSource <= 0 {
		perSource = 8 * time.Second
	}
	ch := checker{client: client, ep: ep, keys: keys}
	type job struct {
		name string
		run  func(context.Context, string) Source
	}
	jobs := []job{
		{"IPLogs", ch.ipLogs},
		{"ipnet.coffee", ch.ipNetCoffee},
		{"ipto", ch.ipTo},
		{"IP2Location", ch.ip2Location},
		{"ip-api", ch.ipAPI},
		{"ipwho", ch.ipWho},
		{"proxycheck.io", ch.proxyCheck},
		{"ipapi.is", ch.ipAPIis},
	}
	if keys.AbuseIPDB != "" {
		jobs = append(jobs, job{"AbuseIPDB", ch.abuseIPDB})
	}
	if keys.IPQS != "" {
		jobs = append(jobs, job{"IPQualityScore", ch.ipqs})
	}
	if keys.IPinfo != "" {
		jobs = append(jobs, job{"IPinfo", ch.ipinfo})
	}
	out := make([]Source, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, perSource)
			defer cancel()
			s := j.run(c, ip)
			s.Name = j.name
			out[i] = s
		}(i, j)
	}
	wg.Wait()
	return Fold(ip, out)
}

func bp(b bool) *bool { return &b }

func unknown(note string) Source { return Source{Note: note, Abuse: -1, Purity: -1} }

// getJSON fetches url into v. Any transport error, non-2xx status or bad body
// is returned as an error, which the caller turns into "unknown".
func (c checker) getJSON(ctx context.Context, rawURL string, hdr map[string]string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	for k, val := range hdr {
		req.Header.Set(k, val)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("超时")
		}
		return fmt.Errorf("不可达")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("限流")
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return fmt.Errorf("读取失败")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("无数据")
	}
	return nil
}

func esc(ip string) string { return url.PathEscape(ip) }

// ---- sources ----

func (c checker) ipLogs(ctx context.Context, ip string) Source {
	var r struct {
		Verdict   string   `json:"verdict"`
		IsVPN     *bool    `json:"is_vpn"`
		IsProxy   *bool    `json:"is_proxy"`
		IsTor     *bool    `json:"is_tor"`
		IsRelay   *bool    `json:"is_relay"`
		IsHosting *bool    `json:"is_hosting"`
		Score     *float64 `json:"score"`
		IPInfo    struct {
			ASN  string `json:"asn"`
			Org  string `json:"org"`
			ISP  string `json:"isp"`
			CC   string `json:"country_code"`
			Type string `json:"type"`
		} `json:"ip_info"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IPLogs, esc(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.Verdict == "" && r.IsVPN == nil && r.IPInfo.ASN == "" {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, ASN: r.IPInfo.ASN, Org: firstNonEmpty(r.IPInfo.ISP, r.IPInfo.Org), CC: r.IPInfo.CC,
		VPN: r.IsVPN, Proxy: r.IsProxy, Tor: r.IsTor, Hosting: r.IsHosting}
	if r.IsRelay != nil && *r.IsRelay {
		s.Proxy = bp(true)
	}
	if r.IsHosting != nil && *r.IsHosting {
		s.Type = TypeDatacenter
	} else {
		s.Type = typeFromWord(r.IPInfo.Type)
	}
	s.Note = r.Verdict
	return s
}

func (c checker) ipNetCoffee(ctx context.Context, ip string) Source {
	var r struct {
		Type    string `json:"type"`
		Network struct {
			ASN string `json:"asn"`
			ISP string `json:"isp"`
			Org string `json:"org"`
		} `json:"network"`
		Location struct {
			CC string `json:"country_code"`
		} `json:"location"`
		Flags struct {
			Proxy      *bool `json:"proxy"`
			VPN        *bool `json:"vpn"`
			Tor        *bool `json:"tor"`
			Datacenter *bool `json:"datacenter"`
			Mobile     *bool `json:"mobile"`
		} `json:"flags"`
		Blacklist *struct {
			Listed  int `json:"listed"`
			Checked int `json:"checked"`
		} `json:"blacklist"`
		Score *float64 `json:"score"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IPNetCoffee, esc(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.Type == "" && r.Network.ASN == "" && r.Score == nil {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, ASN: r.Network.ASN, Org: firstNonEmpty(r.Network.ISP, r.Network.Org), CC: r.Location.CC,
		VPN: r.Flags.VPN, Proxy: r.Flags.Proxy, Tor: r.Flags.Tor, Hosting: r.Flags.Datacenter}
	s.Type = typeFromWord(r.Type)
	if s.Type == "" && r.Flags.Mobile != nil && *r.Flags.Mobile {
		s.Type = TypeMobile
	}
	if s.Type == "" && r.Flags.Datacenter != nil && *r.Flags.Datacenter {
		s.Type = TypeDatacenter
	}
	if r.Blacklist != nil && r.Blacklist.Checked > 0 {
		s.Blacklist = bp(r.Blacklist.Listed > 0)
	}
	if r.Score != nil {
		s.Purity = clamp100(int(math.Round(*r.Score)))
	}
	return s
}

func (c checker) ipTo(ctx context.Context, ip string) Source {
	var r struct {
		ASN        *int     `json:"asn"`
		ASNOrg     string   `json:"asn_org"`
		ASNType    string   `json:"asn_type"`
		CC         string   `json:"country_code"`
		IsDC       *bool    `json:"is_datacenter"`
		IsMobile   *bool    `json:"is_mobile"`
		IsRes      *bool    `json:"is_residential"`
		IsProxy    *bool    `json:"is_proxy"`
		IsVPN      *bool    `json:"is_vpn"`
		IsTor      *bool    `json:"is_tor"`
		IsAbuser   *bool    `json:"is_abuser"`
		AbuseScore *float64 `json:"abuse_score"`
		Flags      struct {
			Blacklisted *bool `json:"blacklisted"`
		} `json:"flags"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IPTo, esc(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.ASN == nil && r.ASNType == "" {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: r.ASNOrg, CC: r.CC,
		VPN: r.IsVPN, Proxy: r.IsProxy, Tor: r.IsTor, Hosting: r.IsDC}
	if r.ASN != nil {
		s.ASN = "AS" + strconv.Itoa(*r.ASN)
	}
	switch {
	case r.IsDC != nil && *r.IsDC:
		s.Type = TypeDatacenter
	case r.IsMobile != nil && *r.IsMobile:
		s.Type = TypeMobile
	case r.IsRes != nil && *r.IsRes:
		s.Type = TypeResidential
	default:
		s.Type = typeFromWord(r.ASNType)
	}
	bl := r.Flags.Blacklisted
	if r.IsAbuser != nil && *r.IsAbuser {
		bl = bp(true)
	}
	s.Blacklist = bl
	if r.AbuseScore != nil {
		s.Abuse = clamp100(int(math.Round(*r.AbuseScore)))
	}
	return s
}

func (c checker) ip2Location(ctx context.Context, ip string) Source {
	var r struct {
		IP      string `json:"ip"`
		CC      string `json:"country_code"`
		ASN     string `json:"asn"`
		AS      string `json:"as"`
		IsProxy *bool  `json:"is_proxy"`
		Error   *struct {
			Message string `json:"error_message"`
		} `json:"error"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IP2Location, url.QueryEscape(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.Error != nil || r.IP == "" {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: r.AS, CC: r.CC, Proxy: r.IsProxy}
	if r.ASN != "" {
		s.ASN = "AS" + r.ASN
	}
	s.Type = typeFromOrg(r.AS)
	return s
}

func (c checker) ipAPI(ctx context.Context, ip string) Source {
	var r struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		CC      string `json:"countryCode"`
		ISP     string `json:"isp"`
		Org     string `json:"org"`
		AS      string `json:"as"`
		Mobile  *bool  `json:"mobile"`
		Proxy   *bool  `json:"proxy"`
		Hosting *bool  `json:"hosting"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IPAPI, esc(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.Status != "success" {
		return unknown(firstNonEmpty(r.Message, "无数据"))
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: firstNonEmpty(r.ISP, r.Org), CC: r.CC, Hosting: r.Hosting}
	if f := strings.Fields(r.AS); len(f) > 0 {
		s.ASN = f[0]
	}
	// ip-api's "proxy" covers VPN, proxy and Tor together: it is one proxy vote.
	s.Proxy = r.Proxy
	switch {
	case r.Hosting != nil && *r.Hosting:
		s.Type = TypeDatacenter
	case r.Mobile != nil && *r.Mobile:
		s.Type = TypeMobile
	default:
		s.Type = typeFromOrg(r.ISP + " " + r.Org + " " + r.AS)
	}
	return s
}

func (c checker) ipWho(ctx context.Context, ip string) Source {
	var r struct {
		Success    bool   `json:"success"`
		Message    string `json:"message"`
		CC         string `json:"country_code"`
		Connection struct {
			ASN int    `json:"asn"`
			Org string `json:"org"`
			ISP string `json:"isp"`
		} `json:"connection"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IPWho, esc(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if !r.Success {
		return unknown(firstNonEmpty(r.Message, "无数据"))
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: firstNonEmpty(r.Connection.ISP, r.Connection.Org), CC: r.CC}
	if r.Connection.ASN > 0 {
		s.ASN = "AS" + strconv.Itoa(r.Connection.ASN)
	}
	// ipwho's security block is paid: it only contributes type evidence.
	s.Type = typeFromOrg(r.Connection.ISP + " " + r.Connection.Org)
	return s
}

func (c checker) proxyCheck(ctx context.Context, ip string) Source {
	u := fmt.Sprintf(c.ep.ProxyCheck, esc(ip))
	if c.keys.ProxyCheck != "" {
		u += "&key=" + url.QueryEscape(c.keys.ProxyCheck)
	}
	var raw map[string]json.RawMessage
	if err := c.getJSON(ctx, u, nil, &raw); err != nil {
		return unknown(err.Error())
	}
	var status, message string
	_ = json.Unmarshal(raw["status"], &status)
	_ = json.Unmarshal(raw["message"], &message)
	body, ok := raw[ip]
	if !ok || (status != "ok" && status != "warning") {
		return unknown(firstNonEmpty(shortMsg(message), "无数据"))
	}
	var r struct {
		ASN   string `json:"asn"`
		Org   string `json:"provider"`
		CC    string `json:"isocode"`
		Proxy string `json:"proxy"`
		Type  string `json:"type"`
		Risk  *int   `json:"risk"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, ASN: r.ASN, Org: r.Org, CC: r.CC}
	isProxy := strings.EqualFold(r.Proxy, "yes")
	if r.Proxy != "" {
		s.Proxy = bp(isProxy)
	}
	t := strings.ToLower(r.Type)
	switch t {
	case "vpn":
		s.VPN = bp(true)
	case "tor":
		s.Tor = bp(true)
	case "residential":
		s.Type = TypeResidential
	case "wireless":
		s.Type = TypeMobile
	case "business":
		s.Type = TypeBusiness
	case "hosting":
		s.Type = TypeDatacenter
		s.Hosting = bp(true)
	}
	if isProxy && s.Type == TypeResidential {
		s.ResProxy = bp(true)
	}
	if r.Risk != nil {
		s.Abuse = clamp100(*r.Risk)
	}
	return s
}

func (c checker) ipAPIis(ctx context.Context, ip string) Source {
	u := fmt.Sprintf(c.ep.IPAPIis, url.QueryEscape(ip))
	if c.keys.IPAPIis != "" {
		u += "&key=" + url.QueryEscape(c.keys.IPAPIis)
	}
	var r struct {
		IP       string `json:"ip"`
		Error    string `json:"error"`
		IsDC     *bool  `json:"is_datacenter"`
		IsVPN    *bool  `json:"is_vpn"`
		IsProxy  *bool  `json:"is_proxy"`
		IsTor    *bool  `json:"is_tor"`
		IsAbuser *bool  `json:"is_abuser"`
		IsMobile *bool  `json:"is_mobile"`
		Company  struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"company"`
		ASN struct {
			ASN  int    `json:"asn"`
			Org  string `json:"org"`
			Type string `json:"type"`
		} `json:"asn"`
		Location struct {
			CC string `json:"country_code"`
		} `json:"location"`
	}
	if err := c.getJSON(ctx, u, nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.Error != "" || r.IP == "" {
		return unknown(firstNonEmpty(shortMsg(r.Error), "无数据"))
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: firstNonEmpty(r.Company.Name, r.ASN.Org), CC: r.Location.CC,
		VPN: r.IsVPN, Proxy: r.IsProxy, Tor: r.IsTor, Hosting: r.IsDC, Blacklist: r.IsAbuser}
	if r.ASN.ASN > 0 {
		s.ASN = "AS" + strconv.Itoa(r.ASN.ASN)
	}
	switch {
	case r.IsDC != nil && *r.IsDC:
		s.Type = TypeDatacenter
	case r.IsMobile != nil && *r.IsMobile:
		s.Type = TypeMobile
	default:
		s.Type = typeFromWord(firstNonEmpty(r.Company.Type, r.ASN.Type))
	}
	return s
}

func (c checker) abuseIPDB(ctx context.Context, ip string) Source {
	var r struct {
		Data *struct {
			Score     *int   `json:"abuseConfidenceScore"`
			UsageType string `json:"usageType"`
			ISP       string `json:"isp"`
			CC        string `json:"countryCode"`
			IsTor     *bool  `json:"isTor"`
			Reports   int    `json:"totalReports"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.AbuseIPDB, url.QueryEscape(ip)), map[string]string{"Key": c.keys.AbuseIPDB}, &r); err != nil {
		return unknown(err.Error())
	}
	if r.Data == nil || r.Data.Score == nil {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: clamp100(*r.Data.Score), Purity: -1, Org: r.Data.ISP, CC: r.Data.CC, Tor: r.Data.IsTor}
	switch {
	case *r.Data.Score >= 50:
		s.Blacklist = bp(true)
	case *r.Data.Score < 10:
		s.Blacklist = bp(false)
	}
	s.Type = typeFromUsage(r.Data.UsageType)
	s.Note = fmt.Sprintf("滥用分 %d · %d 条举报", *r.Data.Score, r.Data.Reports)
	return s
}

func (c checker) ipqs(ctx context.Context, ip string) Source {
	var r struct {
		Success     bool   `json:"success"`
		Message     string `json:"message"`
		Proxy       *bool  `json:"proxy"`
		VPN         *bool  `json:"vpn"`
		Tor         *bool  `json:"tor"`
		RecentAbuse *bool  `json:"recent_abuse"`
		FraudScore  *int   `json:"fraud_score"`
		ConnType    string `json:"connection_type"`
		ISP         string `json:"ISP"`
		CC          string `json:"country_code"`
		ASN         int    `json:"ASN"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf(c.ep.IPQS, url.PathEscape(c.keys.IPQS), esc(ip)), nil, &r); err != nil {
		return unknown(err.Error())
	}
	if !r.Success {
		return unknown(firstNonEmpty(shortMsg(r.Message), "无数据"))
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: r.ISP, CC: r.CC, VPN: r.VPN, Proxy: r.Proxy, Tor: r.Tor, Blacklist: r.RecentAbuse}
	if r.ASN > 0 {
		s.ASN = "AS" + strconv.Itoa(r.ASN)
	}
	if r.FraudScore != nil {
		s.Abuse = clamp100(*r.FraudScore)
	}
	s.Type = typeFromUsage(r.ConnType)
	if s.Type == TypeResidential && r.Proxy != nil && *r.Proxy {
		s.ResProxy = bp(true)
	}
	return s
}

func (c checker) ipinfo(ctx context.Context, ip string) Source {
	u := fmt.Sprintf(c.ep.IPinfo, esc(ip)) + "?token=" + url.QueryEscape(c.keys.IPinfo)
	var r struct {
		IP      string `json:"ip"`
		Org     string `json:"org"`
		Country string `json:"country"`
		Privacy *struct {
			VPN     *bool `json:"vpn"`
			Proxy   *bool `json:"proxy"`
			Tor     *bool `json:"tor"`
			Relay   *bool `json:"relay"`
			Hosting *bool `json:"hosting"`
		} `json:"privacy"`
	}
	if err := c.getJSON(ctx, u, nil, &r); err != nil {
		return unknown(err.Error())
	}
	if r.IP == "" {
		return unknown("无数据")
	}
	s := Source{OK: true, Abuse: -1, Purity: -1, Org: r.Org, CC: r.Country}
	if f := strings.Fields(r.Org); len(f) > 0 && strings.HasPrefix(f[0], "AS") {
		s.ASN = f[0]
	}
	s.Type = typeFromOrg(r.Org)
	if p := r.Privacy; p != nil {
		s.VPN, s.Proxy, s.Tor, s.Hosting = p.VPN, p.Proxy, p.Tor, p.Hosting
		if p.Hosting != nil && *p.Hosting {
			s.Type = TypeDatacenter
		}
	}
	return s
}

// ---- folding ----

// Fold turns the per-source answers into the report. Exported for tests.
func Fold(ip string, srcs []Source) Report {
	rep := Report{IP: ip, Sources: srcs, Purity: -1, Risks: map[string]string{}}
	typeVotes := map[string]int{}
	type tally struct{ yes, no int }
	t := map[string]*tally{}
	for _, k := range RiskOrder {
		t[k] = &tally{}
	}
	vote := func(k string, b *bool) {
		if b == nil {
			return
		}
		if *b {
			t[k].yes++
		} else {
			t[k].no++
		}
	}
	var ext []int
	abuseSum, abuseN := 0, 0
	orgVotes := map[string]int{}
	for _, s := range srcs {
		if !s.OK {
			continue
		}
		rep.Answered++
		if s.Type != "" {
			typeVotes[s.Type]++
		}
		vote("VPN", s.VPN)
		vote("代理", s.Proxy)
		vote("Tor", s.Tor)
		vote("住宅代理", s.ResProxy)
		vote("黑名单", s.Blacklist)
		if s.Purity >= 0 {
			ext = append(ext, s.Purity)
		}
		if s.Abuse >= 0 {
			abuseSum += s.Abuse
			abuseN++
		}
		if s.Org != "" {
			orgVotes[s.Org]++
		}
		if rep.ASN == "" && s.ASN != "" {
			rep.ASN = s.ASN
		}
		if rep.CC == "" && s.CC != "" {
			rep.CC = strings.ToUpper(s.CC)
		}
	}
	rep.Org = topKey(orgVotes)
	// Line type: plurality; a tie between different classes is left unknown
	// rather than picked arbitrarily.
	rep.Type = plurality(typeVotes)

	for _, k := range RiskOrder {
		v := t[k]
		switch {
		case v.yes >= 2:
			rep.Risks[k] = RiskYes
		case v.yes == 1 && v.no >= 3:
			rep.Risks[k] = RiskLow
		case v.yes == 1:
			rep.Risks[k] = RiskSuspect
		case v.no >= 1:
			rep.Risks[k] = RiskNo
		default:
			rep.Risks[k] = RiskUnknown
		}
	}
	// A residential line that two or more sources flag as proxy/VPN is a
	// residential proxy even when no source said so explicitly.
	if rep.Risks["住宅代理"] != RiskYes && (rep.Type == TypeResidential || rep.Type == TypeMobile) &&
		(rep.Risks["代理"] == RiskYes || rep.Risks["VPN"] == RiskYes) {
		rep.Risks["住宅代理"] = RiskYes
	}

	// Residential credibility.
	res := typeVotes[TypeResidential] + typeVotes[TypeMobile]
	total := 0
	for _, n := range typeVotes {
		total += n
	}
	switch {
	case total == 0:
		rep.ResidentialCred = RiskUnknown
	case res >= 2 && float64(res)/float64(total) >= 0.75 && rep.Risks["住宅代理"] != RiskYes:
		rep.ResidentialCred = "高"
	case float64(res)/float64(total) >= 0.5:
		rep.ResidentialCred = "中"
	default:
		rep.ResidentialCred = "低"
	}

	// Purity: deductions only for evidence, never for unknown.
	if rep.Answered > 0 {
		score := 100.0
		weights := map[string]float64{"VPN": 25, "代理": 25, "Tor": 40, "住宅代理": 20, "黑名单": 20}
		for k, w := range weights {
			switch rep.Risks[k] {
			case RiskYes:
				score -= w
			case RiskSuspect:
				score -= w / 3
			}
		}
		switch rep.Type {
		case TypeDatacenter:
			score -= 20
		case TypeBusiness:
			score -= 5
		}
		if abuseN > 0 {
			score -= 0.4 * float64(abuseSum) / float64(abuseN)
		}
		if len(ext) > 0 {
			sum := 0
			for _, e := range ext {
				sum += e
			}
			score = 0.6*score + 0.4*float64(sum)/float64(len(ext))
		}
		rep.Purity = clamp100(int(math.Round(score)))
	}
	return rep
}

// TypeLabel is the Chinese name of a line type.
func TypeLabel(t string) string {
	switch t {
	case TypeResidential:
		return "住宅"
	case TypeMobile:
		return "移动"
	case TypeBusiness:
		return "商业"
	case TypeDatacenter:
		return "机房"
	}
	return "未知"
}

// Summary is a multi-line plain-text rendering of the report.
func (r Report) Summary() []string {
	var out []string
	if r.Answered == 0 {
		return []string{"所有来源都未答复（超时/限流/无数据），结果未知"}
	}
	pur := "未知"
	if r.Purity >= 0 {
		pur = strconv.Itoa(r.Purity) + "/100"
	}
	out = append(out, fmt.Sprintf("类型：%s · 家宽可信度：%s · 纯净度：%s", TypeLabel(r.Type), r.ResidentialCred, pur))
	var risks []string
	for _, k := range RiskOrder {
		risks = append(risks, k+" "+r.Risks[k])
	}
	out = append(out, "风险："+strings.Join(risks, " · "))
	if r.Org != "" || r.ASN != "" {
		out = append(out, strings.TrimSpace(fmt.Sprintf("网络：%s %s %s", r.ASN, r.Org, r.CC)))
	}
	out = append(out, fmt.Sprintf("来源：%d 个答复（未知的来源不计入，单一来源不定论）", r.Answered))
	return out
}

// SourceLines renders one line per source.
func (r Report) SourceLines() []string {
	var out []string
	for _, s := range r.Sources {
		if !s.OK {
			out = append(out, fmt.Sprintf("  %s：未知（%s）", s.Name, firstNonEmpty(s.Note, "无数据")))
			continue
		}
		var flags []string
		add := func(n string, b *bool) {
			if b != nil && *b {
				flags = append(flags, n)
			}
		}
		add("VPN", s.VPN)
		add("代理", s.Proxy)
		add("Tor", s.Tor)
		add("住宅代理", s.ResProxy)
		add("黑名单", s.Blacklist)
		f := "无风险标记"
		if len(flags) > 0 {
			f = strings.Join(flags, "/")
		}
		extra := ""
		if s.Purity >= 0 {
			extra += fmt.Sprintf(" · 纯净 %d", s.Purity)
		}
		if s.Abuse >= 0 {
			extra += fmt.Sprintf(" · 风险分 %d", s.Abuse)
		}
		out = append(out, fmt.Sprintf("  %s：%s · %s%s", s.Name, TypeLabel(s.Type), f, extra))
	}
	return out
}

// ---- helpers ----

var dcWords = []string{"hosting", "cloud", "server", "datacenter", "data center", "colocation", " vps", "dedicated",
	"amazon", "google llc", "microsoft", "oracle", "digitalocean", "linode", "vultr", "hetzner", "ovh", "contabo",
	"alibaba", "tencent", "cloudflare", "choopa", "leaseweb", "m247", "psychz", "quadranet", "colocrossing"}

var mobileWords = []string{"mobile", "wireless", "cellular", "lte", "docomo", "t-mobile", "vodafone", "verizon wireless"}

var resWords = []string{"broadband", "cable", "dsl", "fiber", "fibre", "telecom", "softbank", "kddi", "comcast",
	"charter", "spectrum", "korea telecom", "sk broadband", "lg u+", "rostelecom", "ocn", "biglobe", "plala", "so-net", "jcom"}

func typeFromOrg(s string) string {
	l := " " + strings.ToLower(s) + " "
	for _, w := range dcWords {
		if strings.Contains(l, w) {
			return TypeDatacenter
		}
	}
	for _, w := range mobileWords {
		if strings.Contains(l, w) {
			return TypeMobile
		}
	}
	for _, w := range resWords {
		if strings.Contains(l, w) {
			return TypeResidential
		}
	}
	return ""
}

func typeFromWord(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "residential", "isp", "home", "consumer":
		return TypeResidential
	case "mobile", "cellular", "wireless":
		return TypeMobile
	case "business", "education", "government", "corporate", "commercial", "org":
		return TypeBusiness
	case "hosting", "datacenter", "data center", "dc", "cdn":
		return TypeDatacenter
	}
	return ""
}

func typeFromUsage(s string) string {
	l := strings.ToLower(s)
	switch {
	case l == "":
		return ""
	case strings.Contains(l, "data center") || strings.Contains(l, "hosting") || strings.Contains(l, "content delivery"):
		return TypeDatacenter
	case strings.Contains(l, "mobile"):
		return TypeMobile
	case strings.Contains(l, "fixed line") || strings.Contains(l, "residential"):
		return TypeResidential
	case strings.Contains(l, "commercial") || strings.Contains(l, "corporate") || strings.Contains(l, "education") ||
		strings.Contains(l, "government") || strings.Contains(l, "organization") || strings.Contains(l, "university"):
		return TypeBusiness
	}
	return ""
}

func plurality(votes map[string]int) string {
	best, bestN, tie := "", 0, false
	keys := make([]string, 0, len(votes))
	for k := range votes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		n := votes[k]
		switch {
		case n > bestN:
			best, bestN, tie = k, n, false
		case n == bestN && n > 0:
			// Residential and mobile are both access lines: a tie between them
			// is still an access line, reported as residential.
			if (best == TypeResidential && k == TypeMobile) || (best == TypeMobile && k == TypeResidential) {
				best = TypeResidential
				continue
			}
			tie = true
		}
	}
	if tie {
		return ""
	}
	return best
}

func topKey(m map[string]int) string {
	best, n := "", 0
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if m[k] > n {
			best, n = k, m[k]
		}
	}
	return best
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func shortMsg(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}

func clamp100(n int) int {
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}
