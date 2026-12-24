package engine

import "testing"

func TestAllowKernelWARPBaseHandoff(t *testing.T) {
	if allowKernelWARPBaseHandoff("android") {
		t.Fatal("Android must keep the verified WARP session and use the SOCKS bridge")
	}
	for _, goos := range []string{"windows", "linux", "darwin"} {
		if !allowKernelWARPBaseHandoff(goos) {
			t.Fatalf("desktop handoff behavior unexpectedly disabled for %s", goos)
		}
	}
}
