package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Imported OpenVPN profiles (L fork). A user can import any number of .ovpn
// files; each becomes a relay with the same role as a VPN Gate node (the final
// OpenVPN exit carried over the WARP first hop). They live in their own file
// because a profile embeds private keys: they never enter settings.json and
// never go into the VPN Gate cache that a refresh rewrites.
const ovpnImportName = "ovpn-imports.json"

var ovpnImportMu sync.Mutex

func ovpnImportPath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, ovpnImportName), nil
}

// loadImportedOVPN returns the imported relays (nil when there are none).
func loadImportedOVPN() []vpnGateNode {
	ovpnImportMu.Lock()
	defer ovpnImportMu.Unlock()
	p, err := ovpnImportPath()
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var nodes []vpnGateNode
	if json.Unmarshal(raw, &nodes) != nil {
		return nil
	}
	for i := range nodes {
		nodes[i].Imported = true
	}
	return nodes
}

func saveImportedOVPN(nodes []vpnGateNode) error {
	ovpnImportMu.Lock()
	defer ovpnImportMu.Unlock()
	p, err := ovpnImportPath()
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	b, err := json.MarshalIndent(nodes, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// withImportedOVPN appends the imported relays to a pool, replacing any pool
// entry with the same address so an import is never shadowed.
func withImportedOVPN(pool []vpnGateNode) []vpnGateNode {
	imp := loadImportedOVPN()
	if len(imp) == 0 {
		return pool
	}
	seen := make(map[string]bool, len(imp))
	for _, n := range imp {
		seen[n.dedupeKey()] = true
	}
	out := make([]vpnGateNode, 0, len(pool)+len(imp))
	for _, n := range pool {
		if !seen[n.dedupeKey()] {
			out = append(out, n)
		}
	}
	return append(out, imp...)
}

// parseImportedOVPN turns one .ovpn file into a relay. name is the file name
// shown in the picker; lookupCC resolves the country of the remote (it may
// return "" when unknown).
func parseImportedOVPN(name, raw string, lookupCC func(ip string) (cc, country string)) (vpnGateNode, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	prof, err := parseOVPNProfile(raw)
	if err != nil {
		return vpnGateNode{}, err
	}
	if prof.Remote == "" || prof.Port <= 0 {
		return vpnGateNode{}, fmt.Errorf("配置里没有 remote 地址/端口")
	}
	if prof.CA == "" {
		return vpnGateNode{}, fmt.Errorf("配置缺少内联 <ca> 证书（只支持把证书写在 .ovpn 里的配置）")
	}
	ip := prof.Remote
	if net.ParseIP(ip) == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		addrs, lerr := net.DefaultResolver.LookupHost(ctx, prof.Remote)
		cancel()
		ip = ""
		for _, a := range addrs {
			if p := net.ParseIP(a); p != nil && p.To4() != nil {
				ip = a
				break
			}
		}
		if ip == "" {
			if lerr == nil {
				lerr = fmt.Errorf("没有 IPv4 地址")
			}
			return vpnGateNode{}, fmt.Errorf("解析 %s 失败: %v", prof.Remote, lerr)
		}
	}
	cc, country := "", ""
	if lookupCC != nil {
		cc, country = lookupCC(ip)
	}
	if len(cc) != 2 {
		cc, country = "XX", "导入（未知国家）"
	}
	proto := "tcp"
	if strings.EqualFold(prof.Proto, "udp") {
		proto = "udp"
	}
	now := time.Now()
	host := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	return vpnGateNode{
		HostName:     "import-" + host,
		IP:           ip,
		Port:         prof.Port,
		Proto:        proto,
		CountryShort: strings.ToUpper(cc),
		CountryLong:  country,
		Operator:     host,
		Class:        classSuspect,
		Imported:     true,
		Profile:      raw,
		SeenAt:       &now,
	}, nil
}

// lookupCountryIPAPI is the best-effort country lookup used at import time.
func lookupCountryIPAPI(ip string) (string, string) {
	c := &http.Client{Timeout: 4 * time.Second}
	resp, err := c.Get("http://ip-api.com/json/" + ip + "?fields=status,countryCode,country")
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	var r struct {
		Status      string `json:"status"`
		CountryCode string `json:"countryCode"`
		Country     string `json:"country"`
	}
	if json.NewDecoder(resp.Body).Decode(&r) != nil || r.Status != "success" {
		return "", ""
	}
	return r.CountryCode, r.Country
}
