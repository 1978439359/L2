#!/usr/bin/env python3
"""Applies the L engine changes to engine/ (idempotent). Kept for reproducibility."""
import os, re, sys
R = os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'engine')
def edit(rel, old, new, count=1):
    p = os.path.join(R, rel); s = open(p).read()
    if new in s: return
    if old not in s: sys.exit(f"patch anchor not found in {rel}: {old[:70]!r}")
    s = s.replace(old, new, count); open(p, 'w').write(s)

# 1) inline <auth-user-pass> block + remote's 3rd field proto
edit('warp/openvpn.go', '''			case "ca", "cert", "key", "tls-auth", "tls-crypt":
				block, buf = name, nil''', '''			case "ca", "cert", "key", "tls-auth", "tls-crypt", "auth-user-pass":
				block, buf = name, nil''')
edit('warp/openvpn.go', '''		case "tls-crypt":
			c.TLSCrypt = body
		}
		block, buf = "", nil''', '''		case "tls-crypt":
			c.TLSCrypt = body
		case "auth-user-pass":
			// L：导入的 .ovpn 可内联账号（第一行用户名，第二行密码）。
			var cred []string
			for _, l := range buf {
				if t := strings.TrimSpace(l); t != "" {
					cred = append(cred, t)
				}
			}
			if len(cred) >= 2 {
				c.Username, c.Password = cred[0], cred[1]
			}
		}
		block, buf = "", nil''')
edit('warp/openvpn.go', '''			// VPN Gate 用证书认证；这里只记录，凭据由调用方另给。
			c.Username = "vpn"
			c.Password = "vpn"''', '''			// VPN Gate 用证书认证；这里只记录，凭据由调用方另给。
			// L：导入配置可能带内联 <auth-user-pass> 块，已解析出的账号不覆盖。
			if c.Username == "" {
				c.Username = "vpn"
				c.Password = "vpn"
			}''')
edit('warp/openvpn.go', '''				if p, err := strconv.Atoi(arg(2)); err == nil && p > 0 {
					c.RemotePort = p
				}''', '''				if p, err := strconv.Atoi(arg(2)); err == nil && p > 0 {
					c.RemotePort = p
				}
				if pr := strings.ToLower(arg(3)); strings.HasPrefix(pr, "udp") || strings.HasPrefix(pr, "tcp") {
					c.Proto = NormalizeOpenVPNProto(pr)
				}''')
# exported handshake-only probe via SOCKS
edit('warp/openvpn.go', '''// ProbeOpenVPNSpeed 在握手之后''', '''// ProbeOpenVPNHandshakeViaSOCKS 只握手（订阅前置）。L：两段式测速的第二段只做握手。
func ProbeOpenVPNHandshakeViaSOCKS(ctx context.Context, socksAddr, configText string, timeout time.Duration) (time.Duration, error) {
	client, _, elapsed, err := probeOpenVPNHandshakeViaSOCKS(ctx, socksAddr, configText, timeout)
	if client != nil {
		_ = client.Close()
	}
	return elapsed, err
}

// ProbeOpenVPNSpeed 在握手之后''')

# 2) refresh latency concurrency (stage 1), default 24
edit('warp/vpngate.go', '''	probeLatency(ctx, dialFn, nodes, 16)''', '''	probeLatency(ctx, dialFn, nodes, int(LatencyConcurrency.Load()))''')
edit('warp/vpngate.go', '''// probeLatency 实测每个节点端口的 TCP 握手耗时。''', '''// LatencyConcurrency 是节点刷新时 TCP 延迟阶段的并发数（L：默认 24，可在设置里改）。
var LatencyConcurrency = func() *atomic.Int32 { v := new(atomic.Int32); v.Store(24); return v }()

// probeLatency 实测每个节点端口的 TCP 握手耗时。''')
p = os.path.join(R, 'warp/vpngate.go'); s = open(p).read()
if '"sync/atomic"' not in s:
    s = s.replace('import (\n', 'import (\n\t"sync/atomic"\n', 1); open(p, 'w').write(s)

# 3) imported .ovpn lookup
edit('warpbackend.go', '''func (b *warpBackend) VPNGateNodeConfig(id string) string {
	b.mu.Lock()''', '''func (b *warpBackend) VPNGateNodeConfig(id string) string {
	// L：导入的 .ovpn（ID 以 imp- 开头）优先。
	if cfg := lImportedConfig(id); cfg != "" {
		return cfg
	}
	b.mu.Lock()''')

# 4) quality-test: workers configurable, handshake-only unless withSpeed
edit('warpbackend.go', '''func (b *warpBackend) TestOpenVPNNodes(
	ctx context.Context, ids []string, proto string,
	handshake time.Duration, subMode bool, report func(string),
) ([]OpenVPNProbe, error) {''', '''func (b *warpBackend) TestOpenVPNNodes(
	ctx context.Context, ids []string, proto string,
	handshake time.Duration, subMode bool, report func(string),
) ([]OpenVPNProbe, error) {
	return b.testOpenVPNNodesL(ctx, ids, proto, handshake, subMode, true, report)
}

// testOpenVPNNodesL：L 版测速。withSpeed=false 只做真握手（批量、快）；
// withSpeed=true 握手后再测下载（用户点按单个节点时）。并发 = lQualityWorkers（默认 16）。
func (b *warpBackend) testOpenVPNNodesL(
	ctx context.Context, ids []string, proto string,
	handshake time.Duration, subMode, withSpeed bool, report func(string),
) ([]OpenVPNProbe, error) {''')
edit('warpbackend.go', '''	const workers = 8
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	results := make(map[string]OpenVPNProbe, len(order))''', '''	workers := int(lQualityWorkers.Load())
	if workers <= 0 {
		workers = 16
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	results := make(map[string]OpenVPNProbe, len(order))''')
edit('warpbackend.go', '''			if frontSocks != "" {
				d, bps, stage, perr = warp.ProbeOpenVPNSpeedViaSOCKS(ctx, frontSocks, cfg, probeTimeout, 12*time.Second)
			} else {
				d, bps, stage, perr = warp.ProbeOpenVPNSpeed(ctx, under, cfg, probeTimeout, 12*time.Second)
			}''', '''			switch {
			case !withSpeed && frontSocks != "":
				d, perr = warp.ProbeOpenVPNHandshakeViaSOCKS(ctx, frontSocks, cfg, probeTimeout)
			case !withSpeed:
				d, perr = warp.ProbeOpenVPNHandshake(ctx, under, cfg, probeTimeout)
			case frontSocks != "":
				d, bps, stage, perr = warp.ProbeOpenVPNSpeedViaSOCKS(ctx, frontSocks, cfg, probeTimeout, 12*time.Second)
			default:
				d, bps, stage, perr = warp.ProbeOpenVPNSpeed(ctx, under, cfg, probeTimeout, 12*time.Second)
			}''')
edit('warpbackend.go', '''			if perr == nil && bps <= 0 {''', '''			if perr == nil && bps <= 0 && withSpeed {''')

# 5) engine.go: TestOpenVPNNodes -> Ex
edit('engine.go', '''func (e *Engine) TestOpenVPNNodes(idsCSV string, subMode bool) string {
	wb := e.warpBackendOf()''', '''func (e *Engine) TestOpenVPNNodes(idsCSV string, subMode bool) string {
	return e.TestOpenVPNNodesEx(idsCSV, subMode, true)
}

// TestOpenVPNNodesEx（L）：withSpeed=false 只握手（批量测速），true 握手 + 下载（单节点点按）。
func (e *Engine) TestOpenVPNNodesEx(idsCSV string, subMode, withSpeed bool) string {
	wb := e.warpBackendOf()''')
edit('engine.go', '''	probes, err := wb.TestOpenVPNNodes(ctx, ids, "", 0, subMode, func(s string) {''', '''	probes, err := wb.testOpenVPNNodesL(ctx, ids, "", 0, subMode, withSpeed, func(s string) {''')

# 6) native egress: 1 + 4 alternates raced in parallel
edit('egress_native_openvpn_connect.go', '''const nativeEgressAltCount = 2''', '''// L：改为 4 个备选 —— 首选 + 4 备选共 5 个中继并行竞速预热（见 raceNativeOpenVPNEgress）。
const nativeEgressAltCount = 4''')
edit('egress_native_openvpn_connect.go', '''func (b *warpBackend) verifyNativeOpenVPNEgress(
	ctx context.Context, apiPort, mixedPort int, cands *nativeEgressCandidates,
	report func(string),
) error {
	if cands == nil || len(cands.NodeIDs) == 0 {
		return fmt.Errorf("没有可用的 OpenVPN 节点")
	}''', '''func (b *warpBackend) verifyNativeOpenVPNEgress(
	ctx context.Context, apiPort, mixedPort int, cands *nativeEgressCandidates,
	report func(string),
) error {
	if cands == nil || len(cands.NodeIDs) == 0 {
		return fmt.Errorf("没有可用的 OpenVPN 节点")
	}
	// L：先并行竞速（同国 ≤5 个中继同时预热，谁先通就用谁）；控制器 API 不可用时回落到逐个尝试。
	if done, err := b.raceNativeOpenVPNEgress(ctx, apiPort, cands, report); done {
		return err
	}''')
