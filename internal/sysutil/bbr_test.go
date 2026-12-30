package sysutil

import (
	"os"
	"testing"
	"time"
)

func withBBRProbes(t *testing.T, p bbrProbes) {
	t.Helper()
	bbrMu.Lock()
	origP := bbrP
	bbrP = p
	bbrAt = time.Time{}
	bbrCached = ""
	bbrHasVal = false
	bbrVerDone = false
	bbrVer = 0
	bbrMu.Unlock()
	t.Cleanup(func() {
		bbrMu.Lock()
		bbrP = origP
		bbrAt = time.Time{}
		bbrCached = ""
		bbrHasVal = false
		bbrVerDone = false
		bbrVer = 0
		bbrMu.Unlock()
	})
}

func TestParseBBRVersion(t *testing.T) {
	cases := []struct {
		name    string
		modinfo string
		sysVer  string
		kernRel string
		want    int
	}{
		{"modinfo v3", "filename: /lib/modules/tcp_bbr.ko\nversion: 3\n", "", "", 3},
		{"modinfo v1", "filename: /lib/modules/tcp_bbr.ko\nversion: 1\n", "", "", 1},
		{"sysfs v3", "", "3\n", "", 3},
		{"xanmod 6.x built-in", "", "", "6.12.20-x64v3-xanmod1\n", 3},
		{"xanmod 5.x", "", "", "5.15.0-xanmod1\n", 0},
		{"stock 6.x with modinfo no version", "filename: /lib/modules/tcp_bbr.ko\n", "", "6.8.0-generic\n", 1},
		{"unknown", "", "", "6.8.0-generic\n", 0},
	}
	for _, tc := range cases {
		if got := ParseBBRVersion(tc.modinfo, tc.sysVer, tc.kernRel); got != tc.want {
			t.Errorf("%s: ParseBBRVersion() = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestBBRStatusCachingAndReset(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cc := "cubic\n"
	reads := 0
	modinfoCalls := 0
	withBBRProbes(t, bbrProbes{
		now: func() time.Time { return now },
		readFile: func(path string) ([]byte, error) {
			reads++
			switch path {
			case "/proc/sys/net/ipv4/tcp_congestion_control":
				return []byte(cc), nil
			case "/proc/sys/kernel/osrelease":
				return []byte("6.8.0-generic\n"), nil
			default:
				return nil, os.ErrNotExist
			}
		},
		modinfo: func() ([]byte, error) {
			modinfoCalls++
			return []byte("filename: tcp_bbr.ko\nversion: 3\n"), nil
		},
	})

	// Non-BBR returns "" and never runs modinfo.
	if got := BBRStatus(); got != "" {
		t.Fatalf("cubic: got %q, want empty", got)
	}
	if modinfoCalls != 0 {
		t.Fatalf("modinfo called %d times for cubic, want 0", modinfoCalls)
	}
	readsAfterFirst := reads
	// Cached within TTL: zero additional reads.
	if got := BBRStatus(); got != "" {
		t.Fatalf("cached cubic: got %q, want empty", got)
	}
	if reads != readsAfterFirst {
		t.Fatalf("expected cached hit without reads: before=%d after=%d", readsAfterFirst, reads)
	}

	// Switch to BBR and reset cache (simulating boostApply).
	cc = "bbr\n"
	ResetBBRCache()
	if got := BBRStatus(); got != "bbrv3" {
		t.Fatalf("after boost: got %q, want bbrv3", got)
	}
	if modinfoCalls != 1 {
		t.Fatalf("modinfo called %d times, want 1", modinfoCalls)
	}

	// Advance past TTL: re-reads sysctl, but modinfo must NOT run again.
	now = now.Add(bbrCacheTTL + time.Second)
	if got := BBRStatus(); got != "bbrv3" {
		t.Fatalf("after TTL: got %q, want bbrv3", got)
	}
	if modinfoCalls != 1 {
		t.Fatalf("modinfo ran again after TTL: %d, want 1", modinfoCalls)
	}
}

func TestBBRStatusXanModSkipsModinfo(t *testing.T) {
	modinfoCalls := 0
	withBBRProbes(t, bbrProbes{
		now: time.Now,
		readFile: func(path string) ([]byte, error) {
			switch path {
			case "/proc/sys/net/ipv4/tcp_congestion_control":
				return []byte("bbr\n"), nil
			case "/proc/sys/kernel/osrelease":
				return []byte("6.12.20-x64v3-xanmod1\n"), nil
			default:
				return nil, os.ErrNotExist
			}
		},
		modinfo: func() ([]byte, error) {
			modinfoCalls++
			return nil, os.ErrNotExist
		},
	})
	if got := BBRStatus(); got != "bbrv3" {
		t.Fatalf("got %q, want bbrv3", got)
	}
	if modinfoCalls != 0 {
		t.Fatalf("expected XanMod osrelease to skip modinfo, got %d calls", modinfoCalls)
	}
}

func TestBBRStatusStandardBBR(t *testing.T) {
	withBBRProbes(t, bbrProbes{
		now: time.Now,
		readFile: func(path string) ([]byte, error) {
			switch path {
			case "/proc/sys/net/ipv4/tcp_congestion_control":
				return []byte("bbr\n"), nil
			case "/proc/sys/kernel/osrelease":
				return []byte("6.8.0-generic\n"), nil
			default:
				return nil, os.ErrNotExist
			}
		},
		modinfo: func() ([]byte, error) {
			return []byte("filename: tcp_bbr.ko\n"), nil
		},
	})
	if got := BBRStatus(); got != "bbr" {
		t.Fatalf("got %q, want bbr", got)
	}
}
