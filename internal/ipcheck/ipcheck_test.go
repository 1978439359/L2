package ipcheck

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestUnknownNeverCountsAsUnclean(t *testing.T) {
	rep := Fold("1.2.3.4", []Source{unknown("超时"), unknown("限流")})
	if rep.Answered != 0 || rep.Purity != -1 {
		t.Fatalf("unknown sources must not produce a score: %+v", rep)
	}
	for _, k := range RiskOrder {
		if rep.Risks[k] != RiskUnknown {
			t.Fatalf("%s = %s, want 未知", k, rep.Risks[k])
		}
	}
}

func TestSingleSourceDoesNotDecide(t *testing.T) {
	yes, no := true, false
	rep := Fold("1.2.3.4", []Source{
		{OK: true, Type: TypeResidential, VPN: &yes, Abuse: -1, Purity: -1},
		{OK: true, Type: TypeResidential, VPN: &no, Abuse: -1, Purity: -1},
		unknown("超时"),
	})
	if rep.Risks["VPN"] != RiskSuspect {
		t.Fatalf("one positive vote must be 疑似, got %s", rep.Risks["VPN"])
	}
	rep = Fold("1.2.3.4", []Source{
		{OK: true, VPN: &yes, Abuse: -1, Purity: -1},
		{OK: true, VPN: &yes, Abuse: -1, Purity: -1},
	})
	if rep.Risks["VPN"] != RiskYes {
		t.Fatalf("two positive votes must be 有, got %s", rep.Risks["VPN"])
	}
}

func TestResidentialCredibility(t *testing.T) {
	no := false
	clean := func(tp string) Source { return Source{OK: true, Type: tp, Proxy: &no, VPN: &no, Abuse: -1, Purity: -1} }
	rep := Fold("x", []Source{clean(TypeResidential), clean(TypeResidential), clean(TypeMobile), unknown("限流")})
	if rep.Type != TypeResidential || rep.ResidentialCred != "高" {
		t.Fatalf("got type %s cred %s", rep.Type, rep.ResidentialCred)
	}
	if rep.Purity != 100 {
		t.Fatalf("clean residential with no evidence against it should be 100, got %d", rep.Purity)
	}
	rep = Fold("x", []Source{clean(TypeDatacenter), clean(TypeDatacenter), clean(TypeResidential)})
	if rep.Type != TypeDatacenter || rep.ResidentialCred != "低" {
		t.Fatalf("got type %s cred %s", rep.Type, rep.ResidentialCred)
	}
}

func TestResidentialProxyDerived(t *testing.T) {
	yes := true
	rep := Fold("x", []Source{
		{OK: true, Type: TypeResidential, Proxy: &yes, Abuse: -1, Purity: -1},
		{OK: true, Type: TypeResidential, Proxy: &yes, Abuse: -1, Purity: -1},
	})
	if rep.Risks["住宅代理"] != RiskYes {
		t.Fatalf("residential line flagged proxy twice should be 住宅代理 有, got %s", rep.Risks["住宅代理"])
	}
	if rep.ResidentialCred == "高" {
		t.Fatal("a residential proxy must not get 高 credibility")
	}
}

// TestParsersAgainstCannedResponses feeds every parser the response shape the
// real endpoints returned on 2026-12-20.
func TestParsersAgainstCannedResponses(t *testing.T) {
	ip := "126.75.10.1"
	mux := http.NewServeMux()
	mux.HandleFunc("/iplogs/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"score":0,"verdict":"clean","is_vpn":false,"is_proxy":false,"is_tor":false,"is_relay":false,"is_hosting":false,"ip_info":{"asn":"AS17676","org":"SoftBank Corp.","isp":"SoftBank Corp.","country_code":"JP","type":""}}`)
	})
	mux.HandleFunc("/coffee/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ip":"126.75.10.1","location":{"country_code":"JP"},"network":{"asn":"AS17676","isp":"SoftBank Corp."},"type":"residential","flags":{"proxy":false,"vpn":false,"tor":false,"datacenter":false,"mobile":false},"blacklist":{"listed":0,"checked":6},"score":98}`)
	})
	mux.HandleFunc("/ipto/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ip":"126.75.10.1","asn":17676,"asn_org":"SoftBank Corp.","asn_type":"isp","country_code":"JP","is_datacenter":false,"is_mobile":false,"is_residential":false,"is_proxy":false,"is_vpn":false,"is_tor":false,"is_abuser":false,"abuse_score":null,"flags":{"blacklisted":false}}`)
	})
	mux.HandleFunc("/i2l/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ip":"126.75.10.1","country_code":"JP","asn":"17676","as":"SoftBank Corp.","is_proxy":false}`)
	})
	mux.HandleFunc("/ipapi/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"status":"success","countryCode":"JP","isp":"SoftBank Corp.","org":"","as":"AS17676 SoftBank Corp.","mobile":false,"proxy":false,"hosting":false,"query":"126.75.10.1"}`)
	})
	mux.HandleFunc("/ipwho/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"success":true,"country_code":"JP","connection":{"asn":17676,"org":"SoftBank Corp.","isp":"SoftBank Corp."}}`)
	})
	mux.HandleFunc("/pc/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"status":"denied","message":"100 queries exhausted"}`)
	})
	mux.HandleFunc("/ipapiis/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ep := Endpoints{
		IPLogs: srv.URL + "/iplogs/%s", IPNetCoffee: srv.URL + "/coffee/%s", IPTo: srv.URL + "/ipto/%s",
		IP2Location: srv.URL + "/i2l/?ip=%s", IPAPI: srv.URL + "/ipapi/%s", IPWho: srv.URL + "/ipwho/%s",
		ProxyCheck: srv.URL + "/pc/%s?vpn=1", IPAPIis: srv.URL + "/ipapiis/?q=%s",
	}
	rep := Check(context.Background(), srv.Client(), ip, Keys{}, ep, 3*time.Second)
	if rep.Answered != 6 {
		for _, s := range rep.Sources {
			t.Logf("%s ok=%v note=%s", s.Name, s.OK, s.Note)
		}
		t.Fatalf("answered %d, want 6 (proxycheck denied + ipapi.is 429 are unknown)", rep.Answered)
	}
	if rep.Type != TypeResidential {
		t.Fatalf("type %q", rep.Type)
	}
	for _, k := range []string{"VPN", "代理", "Tor"} {
		if rep.Risks[k] != RiskNo {
			t.Fatalf("%s = %s", k, rep.Risks[k])
		}
	}
	if rep.Purity < 95 {
		t.Fatalf("purity %d", rep.Purity)
	}
	if !strings.Contains(strings.Join(rep.SourceLines(), "\n"), "proxycheck.io：未知") {
		t.Fatal("denied proxycheck must show as unknown")
	}
}

// TestLive runs against the real services when L_IPCHECK_LIVE=1.
func TestLive(t *testing.T) {
	if os.Getenv("L_IPCHECK_LIVE") == "" {
		t.Skip("set L_IPCHECK_LIVE=1")
	}
	for _, ip := range []string{"126.75.10.1", "8.8.8.8"} {
		rep := Check(context.Background(), nil, ip, Keys{}, DefaultEndpoints(), 10*time.Second)
		t.Logf("== %s", ip)
		for _, l := range append(rep.Summary(), rep.SourceLines()...) {
			t.Log(l)
		}
	}
}
