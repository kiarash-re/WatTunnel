package mgr

import (
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// A source pool may replace a companion's single address. Its endpoints
// still have to dial the port in the current token for that leg.
func companionPeersMatch(unit string, peers map[string]string) bool {
	for car, want := range peers {
		got := Cfg(unit, "peer-"+car)
		if got == want {
			continue
		}
		if !strings.Contains(got, ",") {
			return false
		}
		for ep := range strings.SplitSeq(got, ",") {
			if portOf(ep) != portOf(want) {
				return false
			}
		}
	}
	return true
}

// prepareCarrierReverse is for reports only. Use its token (including
// the key and path) for matching reverse rows. Only the original labels
// and measurements survive cleanup. Never apply temporary endpoints.
//
// A fixed test already owns an exit and its caller closes it. Otherwise
// this scope owns both the new exit and the entry's temporary firewall rules.
func prepareCarrierReverse(name string, tok Token, ft *fixedTest) (Token, func(), error) {
	noop := func() {}
	if testCancelled() {
		return Token{}, noop, errTestCancelled
	}
	if want, _ := atWants("r"); !want || ft == nil && !IsPaired(name) {
		return tok, noop, nil
	}
	testProgress("Preparing isolated reverse probes")
	probe, live := tok, Token{}
	closeExit := noop
	if ft == nil {
		var err error
		ft, err = openTestExit(name)
		if err != nil {
			return Token{}, noop, err
		}
		closeExit = ft.close
		probe, live = ft.tok, tok
	}
	if ft.name != name || ft.newTwin == "" || ft.newTwin == strings.TrimSuffix(ft.oldTwin, "-r") ||
		probe.Key == "" || probe.Key == live.Key {
		closeExit()
		return Token{}, noop, fmt.Errorf("the exit server did not provide an isolated test tunnel")
	}
	specs, err := reverseProbePorts(probe, live)
	if err != nil {
		closeExit()
		return Token{}, noop, err
	}
	restore := ft.targetReverse()
	closePorts, err := openReverseProbePorts(specs)
	cleanup := sync.OnceFunc(func() {
		restore()
		closePorts()
		closeExit()
	})
	if err == nil {
		err = atKickReverse(probe, false)
	}
	if testCancelled() {
		err = errTestCancelled
	}
	if err != nil {
		cleanup()
		return Token{}, noop, err
	}
	return probe, cleanup, nil
}

// The exit allocates the ports. Never rewrite just the local plan, which
// would leave the companion dialing the wrong listeners.
func reverseProbePorts(probe, live Token) ([]string, error) {
	_, plan := planSplitShaped(planPart(probe.Auto, "d"), planPart(probe.Auto, "r"))
	if plan == "" {
		return nil, fmt.Errorf("the temporary exit has no reverse test plan")
	}
	used := map[string]bool{}
	original := planPart(live.Auto, "r")
	for entry := range strings.SplitSeq(original, ",") {
		used[planEntryPort(entry)] = true
	}
	var specs []string
	for entry := range strings.SplitSeq(plan, ",") {
		if testCancelled() {
			return nil, errTestCancelled
		}
		if entry == "icmp" {
			continue
		}
		car, port, _ := strings.Cut(entry, ":")
		if !isRpool(car) || strings.HasSuffix(car, "-rev") ||
			!intIn(port, 1024, 65535) || strconv.Itoa(atoi(port)) != port {
			return nil, fmt.Errorf("invalid reverse test listener %q", entry)
		}
		if used[port] || tunnelUsingListen(port, "") != "" || tunnelUsingMisc(port, "") != "" {
			return nil, fmt.Errorf("reverse test port %s is already assigned", port)
		}
		used[port] = true
		if live.Auto != "" && !planHas(original, car) || atPreset == "custom" && !slices.Contains(atOnly, car+"/r") {
			continue
		}
		proto := rprotoOf(car)
		if p2PortBusy(atoi(port), proto) || tunnelUsingPublic(port, proto, "") != "" {
			return nil, fmt.Errorf("reverse test port %s/%s is in use", port, proto)
		}
		specs = append(specs, port+"/"+proto)
	}
	return specs, nil
}

// A free socket need not mean a new firewall rule. Leave existing rules
// alone. Use runtime-only firewalld rules so no reload disturbs other routes.
func openReverseProbePorts(specs []string) (func(), error) {
	noop := func() {}
	if len(specs) == 0 || testCancelled() {
		return noop, nil
	}
	switch fwKind() {
	case "firewalld":
		var opened []string
		closePorts := func() {
			for _, spec := range opened {
				if err := exec.Command("firewall-cmd", "--remove-port="+spec).Run(); err != nil {
					Warn("Could not remove temporary firewall rule for " + spec)
				}
			}
		}
		for _, spec := range specs {
			if testCancelled() {
				return closePorts, errTestCancelled
			}
			if err := exec.Command("firewall-cmd", "--query-port="+spec).Run(); err == nil {
				continue
			} else if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 1 {
				return closePorts, fmt.Errorf("check firewall for %s: %w", spec, err)
			}
			if err := exec.Command("firewall-cmd", "--add-port="+spec, "--timeout=30m").Run(); err != nil {
				return closePorts, fmt.Errorf("open firewall for %s: %w", spec, err)
			}
			opened = append(opened, spec)
		}
		return closePorts, nil
	case "ufw":
		return openProbeUFW(orStr(atRevVia, atTunnel), specs)
	}
	if len(specs) == 0 || testCancelled() {
		return noop, nil
	}
	envFWOpen(specs...)
	return func() { envFWClose(specs...) }, nil
}
