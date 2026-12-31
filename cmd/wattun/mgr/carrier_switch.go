package mgr

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

func init() {
	Register("switch_carrier", func(a ...string) int {
		return errRC(SwitchCarrier(arg(a, 0), arg(a, 1), nil))
	})
}

var switchCarrierWait = 20

var validSwitchCarriers = func() map[string]bool {
	m := map[string]bool{
		"icmp": true, "udp": true, "tcp": true, "tls": true, "ws": true, "wss": true,
		"h2": true, "h2c": true, "grpc": true, "gre": true, "gre-plain": true, "ipip": true,
		"gre-tcp": true, "gre-tcp-plain": true, "ipip-tcp": true, "ptcp": true, "spray": true,
	}
	for _, n := range wat.RawShapedCarrierNames() {
		m[n] = true
	}
	for _, n := range wat.UDPShapedCarrierNames() {
		m[n] = true
	}
	return m
}()

// IsValidSwitchCarrier reports whether carrier is a valid non-auto single carrier for atomic switching.
func IsValidSwitchCarrier(carrier string) bool {
	return validSwitchCarriers[carrier]
}

// switchCarrierVias returns candidate Scepter channels to reach name's exit server, preferring
// dedicated pairing links / sibling tunnels first so Exit's self-edit guard does not refuse.
func switchCarrierVias(name string) []string {
	vias := ipv6FallbackVias(name)
	if IsPaired(name) {
		vias = append(vias, name)
	}
	return vias
}

// SwitchCarrier atomically changes an entry tunnel's carrier on both Exit (via Scepter carrier.change)
// and Entry, restarts Entry, and waits up to 20s for link up. If the new carrier fails to come up,
// both Exit and Entry are rolled back to the previous carrier and settings.
func SwitchCarrier(name, carrier string, say func(string, ...any)) error {
	logf := func(format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		if say != nil {
			say("%s", msg)
		} else {
			Hint(msg)
		}
	}
	if name == "" || !fileExists(filepath.Join(P.Conf, name+".yml")) {
		return fmt.Errorf("no tunnel named '%s'", name)
	}
	if Role(name) != "Iran" || IsLink(name) {
		return fmt.Errorf("'%s' is not an entry tunnel", name)
	}
	if IsReverse(name) {
		return fmt.Errorf("'%s' is a reverse tunnel; atomic carrier switch is not supported on reverse tunnels", name)
	}
	prevCarrier := Cfg(name, "carrier")
	if strings.Contains(prevCarrier, "+") {
		return fmt.Errorf("'%s' is a bonded tunnel (%s); atomic carrier switch is not supported on bonded tunnels", name, prevCarrier)
	}
	if !IsValidSwitchCarrier(carrier) {
		return fmt.Errorf("invalid carrier '%s': pick a valid non-auto carrier", carrier)
	}
	if prevCarrier == carrier {
		logf("%s already uses %s.", name, carrier)
		return nil
	}
	unlock, ok := lockTest(name)
	if !ok {
		return fmt.Errorf("another operation is already running on %s", name)
	}
	defer unlock()

	vias := switchCarrierVias(name)
	if len(vias) == 0 {
		return fmt.Errorf("'%s' has no live pairing to its exit server; cannot switch carrier on both ends", name)
	}

	prevPeer := Cfg(name, "peer")
	_, prevPort := SplitHP(prevPeer)
	prevPath := Cfg(name, "path")
	prevSNI := Cfg(name, "sni")
	saved := scepterSaveLocal(name, scepterLocalKeys...)

	// Resolve the twin's name on the exit server.
	twin := KharejTwin(name, nil)
	if twin == "" {
		for _, via := range vias {
			if p, code, err := kharejCall(via, "tunnels.list", nil, false); err == nil && code == scepterCodeOK {
				var names []string
				if list, _ := p["tunnels"].([]any); len(list) > 0 {
					for _, x := range list {
						if m, _ := x.(map[string]any); m != nil {
							if tn, _ := m["name"].(string); tn != "" {
								names = append(names, tn)
							}
						}
					}
				}
				if t := KharejTwin(name, names); t != "" {
					twin = t
					break
				}
			}
		}
	}
	if twin == "" {
		twin = name
	}

	// Prepare parameters for the new carrier so Entry and Exit stay in sync.
	params := map[string]string{}
	switch carrier {
	case "ws", "wss", "h2", "h2c", "grpc":
		params["path"] = orStr(prevPath, p2RandPath())
	}
	switch carrier {
	case "tls", "wss", "h2", "grpc":
		if prevSNI != "" {
			params["sni"] = prevSNI
		}
	}

	callChange := func(viaList []string, targetCarrier string, targetParams map[string]string) (string, map[string]any, int, error) {
		args := map[string]any{"name": twin, "carrier": targetCarrier}
		if len(targetParams) > 0 {
			args["params"] = targetParams
		}
		var (
			lastVia  string
			lastP    map[string]any
			lastCode int
			lastErr  error
		)
		for _, via := range viaList {
			p, code, err := kharejCall(via, "carrier.change", args, true)
			if err != nil {
				lastErr = err
				continue
			}
			return via, p, code, nil
		}
		return lastVia, lastP, lastCode, lastErr
	}

	logf("Switching exit tunnel %s from %s to %s ...", twin, orStr(prevCarrier, "?"), carrier)
	activeVia, resParams, code, err := callChange(vias, carrier, params)
	if err != nil {
		return fmt.Errorf("exit server did not answer (nothing changed): %v", err)
	}
	if code != scepterCodeOK {
		return fmt.Errorf("%s", KharejRefusal(code, resParams))
	}

	newCarrier, _ := resParams["carrier"].(string)
	if newCarrier == "" {
		newCarrier = carrier
	}
	listenPort := int(scepterU64(resParams["listen"]))
	if pth, _ := resParams["path"].(string); pth != "" {
		params["path"] = pth
	}

	rollback := func(reason string) error {
		logf("Switch to %s failed (%s) — rolling back both ends to %s ...", newCarrier, reason, prevCarrier)
		// 1. Roll back Exit via the active channel (falling back across all vias).
		rbParams := map[string]string{}
		if carrierWriteListen(prevCarrier) && prevPort != "" {
			rbParams["listen"] = ":" + prevPort
		}
		if prevPath != "" {
			rbParams["path"] = prevPath
		}
		if prevSNI != "" {
			rbParams["sni"] = prevSNI
		}
		rbVias := make([]string, 0, len(vias)+1)
		seenVia := map[string]bool{}
		if activeVia != "" {
			rbVias = append(rbVias, activeVia)
			seenVia[activeVia] = true
		}
		for _, v := range vias {
			if v != "" && !seenVia[v] {
				seenVia[v] = true
				rbVias = append(rbVias, v)
			}
		}
		_, rbP, rbCode, rbErr := callChange(rbVias, prevCarrier, rbParams)
		var rbNotes []string
		if rbErr != nil {
			rbNotes = append(rbNotes, "exit rollback failed: "+rbErr.Error())
		} else if rbCode != scepterCodeOK {
			rbNotes = append(rbNotes, "exit rollback refused: "+KharejRefusal(rbCode, rbP))
		}
		// 2. Roll back Entry config and restart.
		if err := scepterRestoreLocal(name, saved); err != nil {
			rbNotes = append(rbNotes, "entry config restore failed: "+err.Error())
		} else if err := scepterRestartTunnel(name); err != nil {
			rbNotes = append(rbNotes, "entry restart failed: "+err.Error())
		} else if !scepterWaitAlive(name, 15) {
			rbNotes = append(rbNotes, "restored link is still reconnecting")
		}
		if len(rbNotes) > 0 {
			return fmt.Errorf("carrier switch to %s failed (%s); rollback notes: %s", newCarrier, reason, strings.Join(rbNotes, "; "))
		}
		return fmt.Errorf("carrier switch to %s failed (%s); rolled back both ends to %s", newCarrier, reason, prevCarrier)
	}

	logf("Exit switched to %s. Updating entry tunnel %s and restarting ...", newCarrier, name)
	if err := scepterApplyLocalCarrier(name, newCarrier, params, listenPort); err != nil {
		return rollback("entry config update failed: " + err.Error())
	}
	if err := scepterRestartTunnel(name); err != nil {
		return rollback("entry restart failed: " + err.Error())
	}
	logf("Waiting up to %ds for link up on %s ...", switchCarrierWait, newCarrier)
	if !scepterWaitAlive(name, switchCarrierWait) {
		return rollback(fmt.Sprintf("no link within %ds", switchCarrierWait))
	}
	ip6Tidy(name)
	logf("Switched %s to %s — link is up.", name, newCarrier)
	return nil
}
