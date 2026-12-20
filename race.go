package main

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// firstHopRaceN is how many first-hop endpoints are raced in parallel before
// the sequential connect loop starts (L fork spec: 5).
const firstHopRaceN = 5

// firstHopRaceTimeout bounds one racer's handshake.
const firstHopRaceTimeout = 4 * time.Second

// raceFirstHop handshakes up to n candidates at the same time, each in its own
// in-process WireGuard/AmneziaWG tunnel, and reorders the list so the
// endpoints that answered come first, fastest first; the rest keep their
// order behind them. Nothing is dropped: a racer that lost may still be the
// right endpoint for the full verify, which runs exactly as before. The
// connect loop's own "next endpoint on failure" is the automatic switch when
// the first hop fails.
//
// Only plain UDP first hops are raced (WG/AWG, no outer tunnel). MASQUE and
// the chained modes are left alone: their in-process handshake shares global
// state with the outer hop.
func raceFirstHop(ctx context.Context, run protoRun, cands []cachedEndpoint, n int) []cachedEndpoint {
	if len(cands) < 2 || run.isMASQUE() || outer != nil {
		return cands
	}
	if n > len(cands) {
		n = len(cands)
	}
	type result struct {
		idx int
		ok  bool
		d   time.Duration
	}
	res := make([]result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { _ = recover() }()
			res[i] = result{idx: i}
			t, err := newTunnel(run)
			if err != nil {
				return
			}
			defer t.Close()
			hctx, cancel := context.WithTimeout(ctx, firstHopRaceTimeout)
			defer cancel()
			start := time.Now()
			if t.handshake(hctx, cands[i].Endpoint, firstHopRaceTimeout) {
				res[i] = result{idx: i, ok: true, d: time.Since(start)}
			}
		}(i)
	}
	wg.Wait()
	var won []result
	for _, r := range res {
		if r.ok {
			won = append(won, r)
		}
	}
	if len(won) == 0 {
		stageMsg(fmt.Sprintf("[%s] 首跳并行竞速：%d 个端点都未在 %s 内握手，按原顺序逐个验证", protoLabel(run.name), n, firstHopRaceTimeout))
		return cands
	}
	sort.SliceStable(won, func(a, b int) bool { return won[a].d < won[b].d })
	out := make([]cachedEndpoint, 0, len(cands))
	used := make(map[int]bool, len(won))
	for _, r := range won {
		out = append(out, cands[r.idx])
		used[r.idx] = true
	}
	for i, ce := range cands {
		if !used[i] {
			out = append(out, ce)
		}
	}
	stageMsg(fmt.Sprintf("[%s] 首跳并行竞速：%d/%d 个端点握手成功，最快 %s（%d ms）", protoLabel(run.name),
		len(won), n, out[0].Endpoint, won[0].d.Milliseconds()))
	return out
}
