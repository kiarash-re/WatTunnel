package mgr

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// A report has no apply step. Creating a temporary test endpoint, if needed,
// must always be paired with its cleanup, including early cancellation.
func carrierReport(name string, tok Token, ft *fixedTest) error {
	mode, policy := NI.ReportMode, orStr(NI.RankPolicy, "balanced")
	fmt.Fprintf(Stdout, "ATMODE=%s\nATPOLICY=%s\nATPRESET=%s\n", mode, policy, atPreset)
	if testCancelled() {
		return errTestCancelled
	}
	if tok.Key == "" || tok.Peer == "" {
		return fmt.Errorf("incomplete test token")
	}
	kd, err := atPrep(tok.Key)
	if err != nil {
		return fmt.Errorf("prepare probe credentials: %w", err)
	}
	defer kd.cleanup()
	key, prev := atKeyFile, atTok
	atKeyFile, atTok = kd.dir+"/key", tok
	defer func() { atKeyFile, atTok = key, prev }()
	csLast, ctSNI, ctFull = cdnScanRes{}, tok.SNI, false
	if cdn, _ := atWants("c"); cdn && !testCancelled() {
		atScanEdges(tok)
	}
	autoVariants(tok)
	baseRows := av
	av = carrierRoutes(name, av, mode == "matrix")
	// Direct and CDN rows still use their real listeners. Only reverse rows
	// use the isolated token, and only if supported by the original plan.
	var plan reportPlan
	if mode != "matrix" && (len(carrierSources(name)) > 1 || Cfg(name, "peer-pool") != "") {
		plan.alternatives = reportAlternatives(name, baseRows, av)
	}
	if slices.ContainsFunc(av, func(v variant) bool { return v.Kind == "r" }) {
		reverse, cleanup, setupErr := prepareCarrierReverse(name, tok, ft)
		if testCancelled() {
			cleanup()
			return errTestCancelled
		}
		if setupErr != nil {
			plan.reverseErr = setupErr
		} else {
			defer cleanup()
			if reverse.Key != tok.Key {
				rk, err := atPrep(reverse.Key)
				if err != nil {
					plan.reverseErr = fmt.Errorf("prepare reverse credentials: %w", err)
				} else {
					defer rk.cleanup()
					plan.reverseKey = rk.dir + "/key"
					plan.reverseToken = reverse
					// Keep the original plan intact. The exit owns only the
					// new reverse ports and its authentication material.
					_, rplan := planSplitShaped(planPart(reverse.Auto, "d"), planPart(reverse.Auto, "r"))
					plan.listeners = map[string]variant{}
					for _, v := range av {
						if v.Kind != "r" {
							continue
						}
						v.Port = planPort(rplan, v.Car)
						if v.Car != "icmp" && v.Port == "" {
							continue
						}
						v.Peer = JoinHP(hostOf(reverse.Peer), v.Port)
						plan.listeners[v.Label] = v
					}
				}
			}
		}
	}
	if plan.reverseErr == nil && atRevVia == name && atRevName != "" && (ft != nil || plan.reverseKey != "") {
		av = reportReverseRoutes(av, carrierSources(name), mode == "matrix")
		plan.target = &reportTarget{via: atRevVia, remote: atRevName}
	}
	ar = make([]result, len(av))
	atMissingNote()
	if atScreenSkipped != "" {
		Warn("Requires newer engine: " + atScreenSkipped)
	}
	fmt.Fprintf(Stdout, "ATPLAN=%d\n", len(av))
	if len(av) == 0 {
		return fmt.Errorf("no compatible routes in this test plan")
	}
	for i := 0; i < len(av) && !atStop && !testCancelled(); {
		batch := []int{i}
		if parallelReport(av[i]) {
			for j := i + 1; j < len(av) && len(batch) < 4 && parallelReport(av[j]); j++ {
				batch = append(batch, j)
			}
		}
		testProgress(fmt.Sprintf("Checking connectivity %d/%d", i+1, len(av)))
		plan.batch(batch, 0)
		for retry := 0; retry < 2 && !atStop && !testCancelled(); retry++ {
			var failed []int
			for _, j := range batch {
				routes := plan.alternatives[j]
				if len(routes) == 0 || ar[j].OK || ar[j].State == "skipped" {
					continue
				}
				av[j] = routes[retry%len(routes)]
				failed = append(failed, j)
			}
			if len(failed) == 0 {
				break
			}
			plan.batch(failed, 0)
		}
		i += len(batch)
	}
	rank := reportRank(av, ar, policy)
	if mode != "quick" && !atStop && !testCancelled() {
		measure := rank
		if mode == "matrix" {
			// Limit bulk traffic to the best responding endpoint per transport.
			seen := map[string]bool{}
			measure = nil
			for _, i := range rank {
				k := avKey(av[i])
				if !seen[k] {
					measure = append(measure, i)
					seen[k] = true
				} else {
					ar[i].Why = joinNonEmpty(ar[i].Why, ", ", "64 KiB estimate only")
					if ar[i].State == "working" {
						ar[i].State = "connected"
					}
					reportEmit(i)
				}
			}
		}
		plan.phase(measure, "Measuring", false)
		rank = reportRank(av, ar, policy)
		var top []int
		for _, i := range rank {
			if !slices.Contains(measure, i) {
				continue
			}
			if ar[i].Down > 0 && ar[i].Up > 0 {
				top = append(top, i)
				if len(top) == 3 {
					break
				}
			}
		}
		plan.phase(top, "Confirming", true)
		rank = reportRank(av, ar, policy)
	}
	if testCancelled() {
		return errTestCancelled
	}
	labels := make([]string, 0, len(rank))
	var rows []string
	for _, i := range rank {
		labels = append(labels, av[i].Label)
		rows = append(rows, reportRow(av[i], ar[i]))
	}
	for i, r := range ar {
		if !r.OK && r.State != "" {
			rows = append(rows, reportRow(av[i], r))
		}
	}
	order, _ := json.Marshal(labels)
	fmt.Fprintf(Stdout, "ATRANK=%s\n", order)
	if len(rows) > 0 {
		data := fmt.Sprintf("t=%d preset=%s mode=%s policy=%s\n%s\n", time.Now().Unix(), atPreset, mode, policy, strings.Join(rows, "\n"))
		if err := atomicWrite(filepath.Join(P.Conf, name+".atres"), []byte(data), 0600); err != nil {
			return err
		}
	}
	if len(rank) == 0 && !atStop {
		return fmt.Errorf("no connected carrier, see individual probe results")
	}
	return nil
}

func (plan reportPlan) phase(indices []int, stage string, confirm bool) {
	if len(indices) == 0 || atStop || testCancelled() {
		return
	}
	labels := make([]string, len(indices))
	for j, i := range indices {
		labels[j] = av[i].Label
	}
	fmt.Fprintln(Stdout, "ATREFINE="+strings.Join(labels, "|"))
	for j, i := range indices {
		if atStop || testCancelled() {
			return
		}
		testProgress(fmt.Sprintf("%s %s (%d/%d)", stage, av[i].Label, j+1, len(indices)))
		mb := 2
		if confirm {
			mb = max(4, min(32, int(math.Ceil(max(ar[i].Down, ar[i].Up)*1.5))))
		}
		plan.batch([]int{i}, mb)
	}
}

func reportMerge(old, next result) result {
	if !old.OK {
		return next
	}
	if next.State == "skipped" {
		return old
	}
	if !next.OK || (old.Down > 0 && old.Up > 0 && (next.Down <= 0 || next.Up <= 0)) {
		old.State = "unstable"
		old.Why = "Earlier result retained. Recheck: " + orStr(next.Why, next.State)
		return old
	}
	if old.Down > 0 && old.Up > 0 && (next.Down < old.Down/2 || next.Up < old.Up/2) {
		next.State = "unstable"
		next.Why = joinNonEmpty(next.Why, ", ", "throughput fell by more than half")
	}
	return next
}

func reportRow(v variant, r result) string {
	clean := strings.NewReplacer("|", "/", "\r", " ", "\n", " ")
	label, why := clean.Replace(v.Label), clean.Replace(r.Why)
	if !r.OK {
		return fmt.Sprintf("fail|%s|%s|%s", label, why, r.State)
	}
	return fmt.Sprintf("ok|%s|%.3f|%.3f|%.1f|%s|%s|%.2f|%.1f", label, r.Down, r.Up, r.RTT, r.State, why, r.Loss, r.Jitter)
}
func reportEmit(i int) { fmt.Fprintln(Stdout, "ATROW="+reportRow(av[i], ar[i])) }

// Keep incomplete measurements selectable, below verified bidirectional paths.
func reportRank(vs []variant, rs []result, policy string) []int {
	var order []int
	for i, r := range rs {
		if r.OK {
			order = append(order, i)
		}
	}
	score := func(i int) (int, float64) {
		r := rs[i]
		tier := 2
		if r.State == "partial" || r.State == "unstable" {
			tier = 1
		}
		if r.State == "connected" {
			tier = 0
		}
		if policy == "bond" && !CanBond(vs[i].Car) {
			tier -= 3
		}
		latency := r.RTT
		if latency <= 0 {
			latency = 10000
		}
		penalty := 1 + r.Loss/5 + r.Jitter/50
		switch policy {
		case "gaming":
			return tier, -(latency + 2*r.Jitter + 20*r.Loss)
		case "stability":
			return tier, -(r.Loss*100 + r.Jitter + latency/100)
		case "download":
			if r.Down > 0 {
				return tier, r.Down
			}
		case "upload":
			if r.Up > 0 {
				return tier, r.Up
			}
		case "bond":
			if r.Down+r.Up > 0 {
				return tier, (r.Down + r.Up) / penalty
			}
		}
		return tier, (1 + r.Down + r.Up) / (penalty * (1 + latency/250))
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, x := score(order[i])
		b, y := score(order[j])
		return a > b || a == b && x > y
	})
	return order
}

// Spend retries on distinct configured routes before repeating an endpoint.
// A successful fallback remains selected for all later phases of this report.
func reportAlternatives(name string, base, selected []variant) map[int][]variant {
	byLabel := map[string]variant{}
	for _, v := range base {
		byLabel[v.Label] = v
	}
	out := map[int][]variant{}
	for i, v := range selected {
		if v.Kind != "d" {
			continue
		}
		routes := carrierRoutes(name, []variant{byLabel[v.Label]}, true)
		if len(routes) < 2 {
			continue
		}
		for _, route := range routes[1:] {
			route.Label = v.Label
			out[i] = append(out[i], route)
			if len(out[i]) == 2 {
				break
			}
		}
		if len(out[i]) == 1 {
			out[i] = append(out[i], v)
		}
	}
	return out
}
