package main

import (
	"context"
	"fmt"
	"time"
)

type vpnGateICMPResult struct {
	Attempts  int
	Replies   int
	LatencyMS int64
	LossPct   float64
	Known     bool
	Status    string
}

// measureVPNGateICMP uses the platform echo API. A timeout is a real unanswered
// ICMP request; API/system errors make the whole result unknown, never a TCP proxy.
func measureVPNGateICMP(ctx context.Context, host string, attempts int, timeout time.Duration) vpnGateICMPResult {
	if attempts <= 0 || timeout <= 0 {
		return vpnGateICMPResult{Status: "unknown: invalid probe settings"}
	}
	result := vpnGateICMPResult{Known: true}
	var latencyTotal int64
	for i := 0; i < attempts; i++ {
		if err := ctx.Err(); err != nil {
			return vpnGateICMPResult{Attempts: result.Attempts, Replies: result.Replies, Status: "unknown: canceled"}
		}
		rtt, replied, err := icmpEcho(host, timeout)
		if err != nil {
			return vpnGateICMPResult{Attempts: result.Attempts, Replies: result.Replies, Status: "unknown: " + err.Error()}
		}
		result.Attempts++
		if replied {
			result.Replies++
			latencyTotal += rtt.Milliseconds()
		}
	}
	if result.Replies > 0 {
		result.LatencyMS = latencyTotal / int64(result.Replies)
	}
	result.LossPct = float64(result.Attempts-result.Replies) * 100 / float64(result.Attempts)
	result.Status = "measured"
	return result
}

func vpnGateICMPLoss(attempts, replies int) (float64, bool) {
	if attempts <= 0 || replies < 0 || replies > attempts {
		return 0, false
	}
	return float64(attempts-replies) * 100 / float64(attempts), true
}

func validateVPNGateICMPResult(r vpnGateICMPResult) error {
	if !r.Known {
		return fmt.Errorf("%s", r.Status)
	}
	if _, ok := vpnGateICMPLoss(r.Attempts, r.Replies); !ok {
		return fmt.Errorf("invalid ICMP counters")
	}
	return nil
}
