package subout

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestFilter() (*coreLogFilter, *[]string, *sync.Mutex) {
	var mu sync.Mutex
	var out []string
	f := newCoreLogFilter(time.Hour, func(s string) { mu.Lock(); out = append(out, s); mu.Unlock() })
	return f, &out, &mu
}

func TestCoreLogFilterDropsChatter(t *testing.T) {
	f, _, _ := newTestFilter()
	drop := []struct{ lv, msg string }{
		{"debug", "[DNS] cache hit for dig.bdurl.net, expire at 2026-12-20"},
		{"debug", "[Rule] use default rules"},
		{"info", "[TCP] 198.18.0.1:4567 --> www.google.com:443 match RuleSet(proxy) using 订阅出口[日本01]"},
		{"info", "[UDP] 198.18.0.1:4567 --> 8.8.8.8:53 using DIRECT"},
		{"debug", "[DNS Server] Exchange ;app.market.xiaomi.com. IN A failed: ws closed: 1005"},
		{"debug", "[DNS] resolve x.com error: timeout"},
		{"debug", "[ShadowTLS] handshake finished"},
		{"debug", "[TUN] Auto detect interface for 1.1.1.1 --> wlan0"},
		{"debug", "some random debug noise"},
	}
	for _, d := range drop {
		if f.Allow(d.lv, d.msg) {
			t.Errorf("should drop %s %q", d.lv, d.msg)
		}
	}
	keep := []struct{ lv, msg string }{
		{"info", "[TUN] Tun adapter listening at: xehn-sub(fd=198)"},
		{"info", "RESTful API listening at: 127.0.0.1:9090"},
		{"info", "Start initial configuration in progress"},
		{"info", "Initial configuration complete, total time: 12ms"},
		{"debug", "[OpenVPN](egress) handshake complete: prefixes=[] routes=[]"},
		{"error", "Start TUN listening error: configure tun interface: permission denied"},
		{"error", "[TCP] something fatal"},
		{"warning", "[Provider] sub pull error: 403"},
		{"fatal", "Parse config error: yaml: line 3"},
	}
	for _, k := range keep {
		if !f.Allow(k.lv, k.msg) {
			t.Errorf("should keep %s %q", k.lv, k.msg)
		}
	}
}

func TestCoreLogFilterAggregatesDialFailures(t *testing.T) {
	f, out, mu := newTestFilter()
	for i := 0; i < 18; i++ {
		if f.Allow("warning", "[TCP] dial 订阅出口 198.18.0.1:49560 --> dig.bdurl.net:443 error: dial tcp 1.2.3.4:5->6.7.8.9:443: connect: connection refused") {
			t.Fatal("dial failure must not pass")
		}
		// continuation line without level (Windows stdout) is folded in
		if f.Allow("", "dial tcp 1.2.3.4:5->6.7.8.9:443: connection refused") {
			t.Fatal("continuation must not pass")
		}
	}
	for i := 0; i < 5; i++ {
		f.Allow("warning", "[UDP] dial 订阅出口 (match Match/) 198.18.0.1:1 --> 8.8.8.8:53 error: 104.21.7.133:443 connect error: i/o timeout")
	}
	// an unrelated line after the failures still passes
	if !f.Allow("warning", "[Provider] health check failed") {
		t.Fatal("non-connection warning must pass")
	}
	// unknown-level line not following a failure passes
	if !f.Allow("", "plain stdout line") {
		t.Fatal("plain line must pass")
	}
	f.Flush()
	mu.Lock()
	defer mu.Unlock()
	if len(*out) != 1 {
		t.Fatalf("want 1 summary, got %v", *out)
	}
	want := "[内核] 3600 秒内 23 个连接失败：connection refused ×18、timeout ×5（例：dig.bdurl.net:443）"
	if (*out)[0] != want {
		t.Fatalf("summary\n got %s\nwant %s", (*out)[0], want)
	}
	f.Flush() // nothing pending → nothing emitted
	if len(*out) != 1 {
		t.Fatalf("empty window emitted: %v", *out)
	}
}

func TestCoreLogFilterTimerAndVerbose(t *testing.T) {
	var mu sync.Mutex
	var out []string
	f := newCoreLogFilter(50*time.Millisecond, func(s string) { mu.Lock(); out = append(out, s); mu.Unlock() })
	for i := 0; i < 3; i++ {
		f.Allow("warning", "[TCP] dial p a --> h:443 error: x: connection reset by peer")
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	if len(out) != 1 || !strings.Contains(out[0], "1 秒内 3 个连接失败：connection reset ×3") {
		t.Fatalf("timer summary: %v", out)
	}
	mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	if len(out) != 1 {
		t.Fatalf("idle window emitted: %v", out)
	}
	mu.Unlock()

	f.SetVerbose(true)
	for _, m := range []string{"[DNS] cache hit", "[TCP] dial p a --> h:443 error: refused", "[Rule] use default rules"} {
		if !f.Allow("debug", m) {
			t.Fatalf("verbose must pass %q", m)
		}
	}
}
