package engine

import "testing"

func TestOpenVPNProbeBatchLimits(t *testing.T) {
	ids := make([]string, 100)
	for i := range ids {
		ids[i] = string(rune('a'+i%26)) + string(rune('A'+i/26))
	}
	if got := len(limitOpenVPNProbeIDs(ids, false)); got != maxHandshakeProbeBatch {
		t.Fatalf("handshake batch size = %d, want %d", got, maxHandshakeProbeBatch)
	}
	if got := len(limitOpenVPNProbeIDs(ids, true)); got != maxDownloadProbeBatch {
		t.Fatalf("download batch size = %d, want %d", got, maxDownloadProbeBatch)
	}
	short := ids[:2]
	if got := limitOpenVPNProbeIDs(short, true); len(got) != len(short) {
		t.Fatalf("short batch was unexpectedly changed: got %d IDs, want %d", len(got), len(short))
	}
}

func TestOpenVPNDownloadBatchIsCappedAtThreeNodes(t *testing.T) {
	if maxDownloadProbeBatch != 3 {
		t.Fatalf("download batch cap = %d, want 3 nodes", maxDownloadProbeBatch)
	}
}
