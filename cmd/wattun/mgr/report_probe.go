package mgr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Build on the manager goroutine. Only independent socket clients run in
// parallel. In particular raw sockets, firewall rules and listeners are serial.
type reportProbe struct {
	args     []string
	mp       int
	log      string
	wait     time.Duration
	attempts int
}

func reportWait(reverse bool) time.Duration {
	name, seconds := "WAT_TEST_DIRECT_SECONDS", 12
	if reverse {
		name, seconds = "WAT_TEST_REVERSE_SECONDS", 36
	}
	if n := atoi(os.Getenv(name)); n >= 1 && n <= 120 {
		seconds = n
	}
	return time.Duration(seconds) * time.Second
}

func makeReportProbe(v variant, used map[int]bool) (reportProbe, error) {
	var p reportProbe
	p.attempts = 3
	p.wait = reportWait(false)
	p.args = carrierProbeArgs(v)
	if v.Kind == "r" {
		p.wait = reportWait(true)
		p.args = append(p.args, "-reverse")
		if isRpool(v.Car) && v.Port != "" {
			pn := atoi(v.Port)
			if pn < 1 || pn > 65535 || p2PortBusy(pn, p2Rproto(v.Car)) {
				return p, fmt.Errorf("reverse port %s unavailable", v.Port)
			}
			used[pn] = true
			listen := ":" + v.Port
			if v.Src != "" {
				listen = JoinHP(v.Src, v.Port)
			}
			p.args = append(p.args, "-listen", listen)
		}
	}
	mp := envFreeMetricsPort()
	if mp <= 0 {
		return p, fmt.Errorf("no free metrics port")
	}
	if used[mp] {
		var ok bool
		mp, ok = atFreePort(20400, used)
		if !ok {
			return p, fmt.Errorf("no free metrics port")
		}
	}
	p.mp = mp
	used[mp] = true
	dm, ok := atFreePort(20500, used)
	if !ok {
		return p, fmt.Errorf("no free loopback map port")
	}
	used[dm] = true
	p.args = append(p.args, "-metrics", "127.0.0.1:"+strconv.Itoa(mp), "-map", fmt.Sprintf("%d:1@127.0.0.1", dm))
	p.log = filepath.Join(filepath.Dir(atKeyFile), fmt.Sprintf("probe-%d.log", mp))
	if isDynamicECH(v.ECH) && csLast.ECH != "" && v.SNI != "" && binVerOK("2.2.3") {
		if cache := cdnTempECHCache(v.SNI, csLast.ECH); cache != "" {
			p.args = append(p.args, "-ech-cache", cache)
		}
	}
	return p, nil
}

func (p reportProbe) run(ctx context.Context, mb int) result {
	defer os.Remove(p.log)
	for i, a := range p.args {
		if a == "-ech-cache" && i+1 < len(p.args) {
			defer os.Remove(p.args[i+1])
		}
	}
	var r result
	for attempt := 0; attempt < max(1, p.attempts); attempt++ {
		if ctx.Err() != nil {
			return result{State: "skipped", Why: "cancelled"}
		}
		r = p.attempt(ctx, mb)
		if r.State != "unreachable" {
			break
		}
	}
	return r
}

func (p reportProbe) attempt(ctx context.Context, mb int) result {
	proc, err := envSpawnClient(p.args, p.log)
	if err != nil {
		return result{State: "error", Why: "probe start: " + err.Error()}
	}
	defer proc.Kill()
	deadline := time.NewTimer(p.wait)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	metrics := false
	for {
		select {
		case <-ctx.Done():
			return result{State: "skipped", Why: "cancelled"}
		case <-deadline.C:
			if !metrics {
				return result{State: "error", Why: "probe metrics unavailable"}
			}
			return result{State: "unreachable", Why: fmt.Sprintf("no link in %s", p.wait)}
		case <-tick.C:
			if pe, ok := proc.(procExited); ok && pe.Exited() {
				return result{State: "error", Why: orStr(probeExitReason(p.log), "probe exited early")}
			}
			var stat struct{ Alive *bool }
			if json.Unmarshal([]byte(p1FetchStats("127.0.0.1:"+strconv.Itoa(p.mp))), &stat) == nil && stat.Alive != nil {
				metrics = true
				if *stat.Alive {
					return reportMeasure(ctx, p.mp, mb)
				}
			}
		}
	}
}

func parallelReport(v variant) bool {
	if v.Kind != "d" || v.FS != "" || v.X != "" {
		return false
	}
	switch v.Car {
	case "tcp", "udp", "tls", "ws", "wss", "grpc", "h2", "h2c":
		return true
	}
	return false
}

type reportTarget struct{ via, remote, current string }

// Called serially before launch. Never accept a generic restart as proof
// that the remote dialer picked up this exact destination.
func (target *reportTarget) pointAt(ip string) error {
	if target.current == ip {
		return nil
	}
	target.current = ""
	if testCancelled() {
		return errTestCancelled
	}
	params, code, err := kharejCall(target.via, "auto.reverse", map[string]any{"name": target.remote, "iranip": ip}, false)
	if err != nil {
		return fmt.Errorf("reverse destination: %w", err)
	}
	if code != scepterCodeOK {
		return fmt.Errorf("reverse destination: %s", KharejRefusal(code, params))
	}
	if got, _ := params["iranip"].(string); got != ip {
		return fmt.Errorf("exit did not confirm entry address %s", ip)
	}
	target.current = ip
	return nil
}

type reportPlan struct {
	target       *reportTarget
	alternatives map[int][]variant
	reverseErr   error
	reverseKey   string
	reverseToken Token
	listeners    map[string]variant
}

func (plan reportPlan) probe(v variant, used map[int]bool) (reportProbe, error) {
	if v.Kind == "r" {
		if plan.reverseErr != nil {
			return reportProbe{}, fmt.Errorf("reverse setup: %w", plan.reverseErr)
		}
		if plan.listeners != nil {
			label, _, _ := strings.Cut(v.Label, " · entry ")
			listener, ok := plan.listeners[label]
			if !ok {
				return reportProbe{}, fmt.Errorf("no matching temporary reverse listener")
			}
			listener.Src = v.Src
			v = listener
			key, tok := atKeyFile, atTok
			atKeyFile, atTok = plan.reverseKey, plan.reverseToken
			defer func() { atKeyFile, atTok = key, tok }()
		}
		if v.Src != "" {
			if plan.target == nil {
				return reportProbe{}, fmt.Errorf("no isolated reverse target")
			}
			if err := plan.target.pointAt(v.Src); err != nil {
				return reportProbe{}, err
			}
		}
	}
	return makeReportProbe(v, used)
}

// One control reader owns the cursor. A skip targets only the labelled row.
func (plan reportPlan) batch(indices []int, mb int) {
	type finished struct {
		i int
		r result
	}
	done := make(chan finished, len(indices))
	used := map[int]bool{}
	pending := map[int]context.CancelFunc{}
	skipped := map[int]bool{}
	for _, i := range indices {
		v := av[i]
		atNowEmit(i)
		p, err := plan.probe(v, used)
		if err != nil {
			ar[i] = reportMerge(ar[i], result{State: "error", Why: err.Error()})
			reportEmit(i)
			continue
		}
		if mb == 0 && len(plan.alternatives[i]) > 0 {
			p.attempts = 1
		}
		ctx, cancel := context.WithCancel(atContext)
		pending[i] = cancel
		go func() { done <- finished{i, p.run(ctx, mb)} }()
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for len(pending) > 0 {
		select {
		case f := <-done:
			pending[f.i]()
			delete(pending, f.i)
			if skipped[f.i] {
				f.r = result{State: "skipped", Why: "skipped"}
			}
			ar[f.i] = reportMerge(ar[f.i], f.r)
			reportEmit(f.i)
		case <-tick.C:
			if atCtlPath == "" {
				continue
			}
			b, _ := os.ReadFile(atCtlPath)
			lines := strings.Split(string(b), "\n")
			for ; atCtlSeen < len(lines)-1; atCtlSeen++ {
				line := strings.TrimSpace(lines[atCtlSeen])
				if line == "stop" {
					atStop = true
				}
				for i, cancel := range pending {
					if atStop || line == "skip "+av[i].Label {
						skipped[i] = true
						cancel()
					}
				}
			}
		}
	}
}
