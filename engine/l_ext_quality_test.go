package engine

import (
	"testing"

	"github.com/xhwarp/android-engine/warp"
)

func TestProbeTuningSettingsAreBounded(t *testing.T) {
	oldRefresh := warp.LatencyConcurrency.Load()
	oldWorkers := lQualityWorkers.Load()
	oldTimeout := lQualityTimeout.Load()
	defer func() {
		warp.LatencyConcurrency.Store(oldRefresh)
		lQualityWorkers.Store(oldWorkers)
		lQualityTimeout.Store(oldTimeout)
	}()

	e := &Engine{}
	e.SetProbeTuning(0, 0)
	if got := warp.LatencyConcurrency.Load(); got != 4 {
		t.Fatalf("default refresh concurrency = %d, want 4", got)
	}
	if got := lQualityWorkers.Load(); got != 2 {
		t.Fatalf("default quality concurrency = %d, want 2", got)
	}
	e.SetProbeTuning(100, 100)
	if got := warp.LatencyConcurrency.Load(); got != 16 {
		t.Fatalf("refresh concurrency upper bound = %d, want 16", got)
	}
	if got := lQualityWorkers.Load(); got != 8 {
		t.Fatalf("quality concurrency upper bound = %d, want 8", got)
	}
	e.SetProbeTuning(3, 5)
	if got := lQualityWorkers.Load(); got != 5 {
		t.Fatalf("quality concurrency setting = %d, want 5", got)
	}

	for _, tc := range []struct {
		input int
		want  int32
	}{
		{0, 20}, {1, 5}, {20, 20}, {45, 45}, {100, 60},
	} {
		e.SetQualityProbeTimeout(tc.input)
		if got := lQualityTimeout.Load(); got != tc.want {
			t.Errorf("timeout(%d) = %d, want %d", tc.input, got, tc.want)
		}
	}
}
