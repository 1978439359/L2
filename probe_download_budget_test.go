package main

import "testing"

func TestRemainingProbeBytesSharesOneBudget(t *testing.T) {
	const budget = 128 << 10
	for _, tc := range []struct {
		used int64
		want int
	}{{0, budget}, {64 << 10, 64 << 10}, {budget, 0}, {budget + 1, 0}, {-1, budget}} {
		if got := remainingProbeBytes(budget, tc.used); got != tc.want {
			t.Errorf("remainingProbeBytes(%d,%d)=%d want %d", budget, tc.used, got, tc.want)
		}
	}
}

func TestVPNProbeSettingsNormalizeSafely(t *testing.T) {
	s := clientSettings{
		RefreshThreads: 99, QualityThreads: 99, VPNProbeTimeoutSec: 999, VPNICMPTimeoutMS: 9999,
		AutoVPNQualityIntervalMin: 1, AutoVPNRefreshIntervalHours: 1,
	}
	defer setProbeThreads(defaultRefreshThreads, defaultQualityThreads)
	s.normalize()
	if s.RefreshThreads != 8 || s.QualityThreads != 4 || s.VPNProbeTimeoutSec != 120 || s.VPNICMPTimeoutMS != 2000 {
		t.Fatalf("concurrency/timeout bounds were not applied: %+v", s)
	}
	if got := defaultSettings().VPNICMPTimeoutMS; got != defaultVPNICMPTimeoutMS {
		t.Fatalf("default ICMP Echo timeout = %d ms, want %d", got, defaultVPNICMPTimeoutMS)
	}
	if s.AutoVPNQualityIntervalMin != defaultAutoVPNQualityIntervalMin || s.AutoVPNRefreshIntervalHours != defaultAutoVPNRefreshIntervalHours {
		t.Fatalf("too-frequent automation interval should use conservative default: %+v", s)
	}
	if s.AutoVPNQuality || s.AutoVPNRefresh {
		t.Fatal("automatic testing and refresh must default to disabled")
	}
}
