package sysutil

import (
	"context"
	"net"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestProbeLocalIPv6(t *testing.T) {
	ips := []LocalIP{{"192.0.2.1", "eth0", "ipv4"}}
	for _, suffix := range []string{"5", "4", "3", "2", "1"} {
		ips = append(ips, LocalIP{"2001:db8::" + suffix, "eth1", "ipv6"})
	}
	// All sources must enter the first attempt before any can finish it.
	started := make(chan struct{}, 5)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		for range 5 {
			select {
			case <-started:
			case <-ctx.Done():
				return
			}
		}
		close(release)
	}()
	got := probeLocalIPv6(ctx, "2001:db8::f", ips, func(ctx context.Context, d *net.Dialer, addr string) (time.Duration, error) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second || d.Timeout != 3*time.Second {
			t.Error("missing three-second bound")
		}
		if addr == "[2001:db8::f]:443" {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				t.Error("source probes did not run in parallel")
			}
		} else if addr != "[2001:db8::f]:80" {
			t.Errorf("unexpected destination %q", addr)
		}
		switch ip := d.LocalAddr.(*net.TCPAddr).IP.String(); ip {
		case "2001:db8::1":
			return 0, syscall.ENETUNREACH
		case "2001:db8::2":
			return 0, context.DeadlineExceeded
		case "2001:db8::3":
			if addr != "[2001:db8::f]:443" {
				t.Error("refusal should not trigger a retry")
			}
			return 38 * time.Millisecond, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		case "2001:db8::4":
			return 12 * time.Millisecond, nil
		case "2001:db8::5":
			if addr == "[2001:db8::f]:443" {
				return time.Second, context.DeadlineExceeded
			}
			return 12 * time.Millisecond, nil
		default:
			t.Errorf("unexpected source %q", ip)
			return 0, syscall.EINVAL
		}
	})
	want := []IPv6ProbeResult{
		{"2001:db8::4", "eth1", true, 12, ""},
		{"2001:db8::5", "eth1", true, 12, ""},
		{"2001:db8::3", "eth1", true, 38, ""},
		{"2001:db8::1", "eth1", false, 0, syscall.ENETUNREACH.Error()},
		{"2001:db8::2", "eth1", false, 0, context.DeadlineExceeded.Error()},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestIPv6ProbeTargets(t *testing.T) {
	ips := []LocalIP{{"2001:db8::1", "eth0", "ipv6"}}
	var called []string
	dial := func(_ context.Context, _ *net.Dialer, addr string) (time.Duration, error) {
		called = append(called, addr)
		return 0, syscall.EHOSTUNREACH
	}
	for _, bad := range []string{"example.org", "192.0.2.1", "::ffff:192.0.2.1", "[2001:db8::1]:22", "::", "::1", "ff02::1", "fe80::1"} {
		if r := probeLocalIPv6(t.Context(), bad, ips, dial); len(r) != 0 || len(called) != 0 {
			t.Fatalf("accepted invalid target %q", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r := probeLocalIPv6(ctx, "", ips, dial); len(called) != 0 || len(r) != 1 || r[0].Err != context.Canceled.Error() {
		t.Fatalf("canceled probe: %+v, calls %v", r, called)
	}
	probeLocalIPv6(t.Context(), "", ips, dial)
	if !slices.Equal(called, []string{"[2606:4700:4700::1111]:443", "[2001:4860:4860::8888]:443"}) {
		t.Fatalf("unexpected public destinations %v", called)
	}
}
