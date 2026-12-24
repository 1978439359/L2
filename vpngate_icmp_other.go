//go:build !windows

package main

import (
	"fmt"
	"time"
)

func icmpEcho(string, time.Duration) (time.Duration, bool, error) {
	return 0, false, fmt.Errorf("native Windows ICMP Echo API is unavailable on this platform")
}
