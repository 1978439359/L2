//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const ipReqTimedOut = 11010

var (
	icmpDLL            = windows.NewLazySystemDLL("iphlpapi.dll")
	icmpCreateFileProc = icmpDLL.NewProc("IcmpCreateFile")
	icmpSendEchoProc   = icmpDLL.NewProc("IcmpSendEcho")
	icmpCloseProc      = icmpDLL.NewProc("IcmpCloseHandle")
)

func icmpEcho(host string, timeout time.Duration) (time.Duration, bool, error) {
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return 0, false, fmt.Errorf("ICMP Echo API requires an IPv4 address")
	}
	if timeout < time.Millisecond {
		timeout = time.Millisecond
	}
	if timeout > 10*time.Second {
		timeout = 10 * time.Second
	}
	if err := icmpDLL.Load(); err != nil {
		return 0, false, fmt.Errorf("Windows IP Helper unavailable: %w", err)
	}
	handle, _, callErr := icmpCreateFileProc.Call()
	if handle == 0 || handle == ^uintptr(0) {
		return 0, false, fmt.Errorf("IcmpCreateFile failed: %v", callErr)
	}
	defer icmpCloseProc.Call(handle)

	payload := []byte("L-VPNGate-ICMP")
	reply := make([]byte, 256)
	ms := uintptr(timeout.Milliseconds())
	count, _, sendErr := icmpSendEchoProc.Call(
		handle,
		uintptr(binary.LittleEndian.Uint32(ip)),
		uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)),
		0,
		uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), ms,
	)
	runtime.KeepAlive(payload)
	runtime.KeepAlive(reply)
	if count == 0 {
		if errno, ok := sendErr.(windows.Errno); ok && uint32(errno) == ipReqTimedOut {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("IcmpSendEcho failed (Windows error %v)", sendErr)
	}
	// ICMP_ECHO_REPLY begins with Address, Status and RoundTripTime (DWORDs).
	status := binary.LittleEndian.Uint32(reply[4:8])
	rtt := binary.LittleEndian.Uint32(reply[8:12])
	if status == 0 {
		return time.Duration(rtt) * time.Millisecond, true, nil
	}
	if status == ipReqTimedOut {
		return 0, false, nil
	}
	return 0, false, fmt.Errorf("ICMP reply status %d (not a packet timeout)", status)
}
