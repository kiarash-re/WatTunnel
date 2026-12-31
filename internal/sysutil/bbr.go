package sysutil

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const bbrCacheTTL = 30 * time.Second

// ParseBBRVersion returns 3 when BBRv3 is detected, 1 for BBRv1, or 0 if unknown.
func ParseBBRVersion(modinfoOut, sysModuleVer, kernelRelease string) int {
	if v := parseMajorVersion(extractModinfoField(modinfoOut, "version")); v > 0 {
		if v >= 3 {
			return 3
		}
		return v
	}
	if v := parseMajorVersion(sysModuleVer); v > 0 {
		if v >= 3 {
			return 3
		}
		return v
	}
	// XanMod 6.x+ kernels compile BBRv3 in (CONFIG_TCP_CONG_BBR=y) even when
	// modinfo has no separate .ko module version line.
	rel := strings.ToLower(strings.TrimSpace(kernelRelease))
	if strings.Contains(rel, "xanmod") && parseMajorVersion(rel) >= 6 {
		return 3
	}
	if strings.TrimSpace(modinfoOut) != "" {
		return 1
	}
	return 0
}

func extractModinfoField(out, field string) string {
	prefix := strings.ToLower(field) + ":"
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(l), prefix) {
			return strings.TrimSpace(l[len(prefix):])
		}
	}
	return ""
}

func parseMajorVersion(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	v, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0
	}
	return v
}

type bbrProbes struct {
	now      func() time.Time
	readFile func(string) ([]byte, error)
	modinfo  func() ([]byte, error)
}

func liveBBRProbes() bbrProbes {
	return bbrProbes{
		now:      time.Now,
		readFile: os.ReadFile,
		modinfo: func() ([]byte, error) {
			return exec.Command("modinfo", "tcp_bbr").CombinedOutput()
		},
	}
}

var (
	bbrMu      sync.Mutex
	bbrP       = liveBBRProbes()
	bbrAt      time.Time
	bbrCached  string
	bbrHasVal  bool
	bbrVerDone bool
	bbrVer     int
)

// ResetBBRCache clears the cached BBR congestion-control status so the next
// BBRStatus call re-reads /proc/sys/net/ipv4/tcp_congestion_control immediately.
func ResetBBRCache() {
	bbrMu.Lock()
	bbrAt = time.Time{}
	bbrHasVal = false
	bbrVerDone = false
	bbrMu.Unlock()
}

// BBRStatus returns "bbrv3" when BBRv3 is active, "bbr" when standard BBR is
// active, or "" otherwise. Results are cached so frequent host-metric polls
// never run subprocesses; kernel/module version detection runs at most once per
// process.
func BBRStatus() string {
	bbrMu.Lock()
	defer bbrMu.Unlock()
	now := bbrP.now()
	if bbrHasVal && now.Sub(bbrAt) < bbrCacheTTL {
		return bbrCached
	}
	ccBytes, err := bbrP.readFile("/proc/sys/net/ipv4/tcp_congestion_control")
	if err != nil || strings.TrimSpace(string(ccBytes)) != "bbr" {
		bbrCached, bbrAt, bbrHasVal = "", now, true
		return ""
	}
	if !bbrVerDone {
		bbrVer = detectBBRVersionLocked()
		bbrVerDone = true
	}
	if bbrVer >= 3 {
		bbrCached = "bbrv3"
	} else {
		bbrCached = "bbr"
	}
	bbrAt, bbrHasVal = now, true
	return bbrCached
}

func detectBBRVersionLocked() int {
	var sysVer, kernRel, modinfoOut string
	if b, err := bbrP.readFile("/sys/module/tcp_bbr/version"); err == nil {
		sysVer = string(b)
	}
	if b, err := bbrP.readFile("/proc/sys/kernel/osrelease"); err == nil {
		kernRel = string(b)
	}
	// Avoid spawning modinfo when sysfs or kernel release already proves BBRv3.
	if v := ParseBBRVersion("", sysVer, kernRel); v >= 3 {
		return v
	}
	if out, err := bbrP.modinfo(); err == nil {
		modinfoOut = string(out)
	}
	return ParseBBRVersion(modinfoOut, sysVer, kernRel)
}
