package panel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

// One release check covers the fleet. Include versions already reported by
// reachable Entries and Exits when the release service lags or is unreachable.
func newestVersion(versions ...string) string {
	best := ""
	for _, v := range versions {
		if !wat.ValidScepterTag(v) {
			continue
		}
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if best == "" || newer(v, best) {
			best = v
		}
	}
	return best
}

func fleetLatest(views []entryView, exits []sharedExit) string {
	latest := ""
	for _, v := range views {
		if v.Online {
			latest = newestVersion(latest, v.Latest, v.Host.Version)
		}
	}
	for _, x := range exits {
		latest = newestVersion(latest, x.Version)
	}
	return latest
}

func behindFleet(latest, version string) bool {
	return wat.ValidScepterTag(version) && newer(latest, strings.TrimPrefix(strings.TrimSpace(version), "v"))
}

func (s *Server) apiFleetCheck(c *call) {
	s.refreshLatest(time.Now())
	views := s.entries.views(s.localOverview())
	latest := fleetLatest(views, mergeExits(views))
	if latest == "" {
		c.fail(http.StatusBadGateway, "No fleet version is available. Try again in a minute.")
		return
	}
	c.ok(map[string]string{"latest": latest})
}

func (s *Server) apiFleetUpdate(c *call) {
	s.entries.update.Lock()
	defer s.entries.update.Unlock()
	if s.jobs.busy("update") || s.jobs.busy("update-all") {
		c.fail(http.StatusConflict, "An update is already running.")
		return
	}
	views := s.entries.views(s.localOverview())
	if len(views) == 0 {
		c.fail(http.StatusConflict, "No peer entries are paired. Refresh the Servers page.")
		return
	}
	user := c.sess.User
	id, err := s.jobs.do("update", "Update the fleet", user, func(say func(string, ...any)) error {
		views[0].Latest = s.refreshLatest(time.Now())
		return s.updateFleet(views, user, say)
	})
	s.jobReply(c, "update fleet", "all entries and exits", id, err)
}

// Resolve the pairing again before every call so removal stops queued work.
// No browser body or credentials are ever sent to the peer.
func (e *entries) updateCall(id, method, path string) (map[string]any, error) {
	p, ok := e.peer(id)
	if !ok {
		return nil, errEntry
	}
	// A write can queue behind a slow Exit operation. Leave the normal
	// client timeout in place for writes, and bound each status poll.
	ctx := context.Background()
	if method == "GET" {
		var cancel context.CancelFunc
		ctx, cancel = contextWithEntryTimeout(ctx)
		defer cancel()
	}
	out, err := e.rpc(ctx, p, "entry.call", map[string]any{"method": method, "path": path})
	if err != nil {
		return nil, err
	}
	status, _ := out["status"].(float64)
	body, _ := out["body"].(string)
	raw, err := base64.StdEncoding.DecodeString(body)
	var result map[string]any
	if err != nil || json.Unmarshal(raw, &result) != nil || result == nil {
		return nil, errEntry
	}
	if status != http.StatusOK {
		if errMsg, _ := result["error"].(string); errMsg != "" {
			return nil, fmt.Errorf("%s refused the request (HTTP %.0f: %s)", p.Label, status, errMsg)
		}
		return nil, fmt.Errorf("%s refused the request (HTTP %.0f)", p.Label, status)
	}
	return result, nil
}

type exitUpdateRoute struct {
	entry, host string
	full        bool
}

func (s *Server) callExitUpdate(r exitUpdateRoute, check bool) (map[string]any, error) {
	if r.entry != "" {
		if r.host == "" || strings.Contains(r.host, "/") {
			return nil, fmt.Errorf("invalid exit host")
		}
		path := "kharej/" + r.host
		if check {
			return s.entries.updateCall(r.entry, "GET", path+"/status")
		}
		return s.entries.updateCall(r.entry, "POST", path+"/update")
	}
	via, _, msg := s.viaOf(r.host)
	if via == "" {
		return nil, fmt.Errorf("%s", msg)
	}
	cmd := "update.run"
	if check {
		cmd = "update.status"
	}
	out, refused, err := s.be.KharejCall(via, cmd, nil)
	if refused != "" {
		return nil, fmt.Errorf("%s", refused)
	}
	return out, err
}

// Status reads can safely fail over both before and after the install.
func (s *Server) exitStatusVia(routes []exitUpdateRoute) (int, map[string]any) {
	for i, r := range routes {
		if p, err := s.callExitUpdate(r, true); err == nil && p != nil {
			return i, p
		}
	}
	return -1, nil
}

var fleetRetryWait = time.Sleep
var transientUpdateRefusal = regexp.MustCompile(`\b(code 4|too many commands too fast|HTTP 409)\b`)

func isTransientUpdateRefusal(err error) bool {
	return err != nil && transientUpdateRefusal.MatchString(err.Error())
}

func (s *Server) updateFleet(views []entryView, user string, say func(string, ...any)) error {
	exits := mergeExits(views)
	latest := fleetLatest(views, exits)
	if latest == "" {
		return fmt.Errorf("no fleet version is available")
	}
	say("Newest version: %s.", latest)
	// Never retry a write through another route. A lost reply can mean
	// the shared Exit is already restarting.
	retry := func(name string, call func() (map[string]any, error)) (map[string]any, error) {
		p, err := call()
		for _, delay := range []time.Duration{8 * time.Second, 16 * time.Second} {
			if !isTransientUpdateRefusal(err) {
				break
			}
			say("%s: busy or rate-limited (%v), retrying in %s...", name, err, delay)
			fleetRetryWait(delay)
			p, err = call()
		}
		return p, err
	}
	failed := 0
	waiting := map[string]updateWaitTarget{}
	routes := map[string][]exitUpdateRoute{}
	labels := map[string]string{}
	for _, v := range views {
		labels[v.ID] = v.Label
	}
	for _, x := range exits {
		if !behindFleet(latest, x.Version) {
			continue
		}
		if !x.CanUpdate {
			say("%s: no full pairing available. Update from its own console.", x.Host)
			continue
		}
		candidates := x.updateRoutes
		// Probe shared routes before the first write. Never replay update.run
		// on a different Entry if the original acknowledgement is lost.
		if len(candidates) > 1 {
			i, status := s.exitStatusVia(candidates)
			if i < 0 {
				say("%s: no reachable update route across %d entries.", x.Host, len(candidates))
				failed++
				continue
			}
			if ver, _ := status["ver"].(string); wat.ValidScepterTag(ver) && !behindFleet(latest, ver) {
				say("%s: already on %s.", x.Host, ver)
				continue
			}
			if i > 0 {
				say("%s: switching update route from %s to %s.", x.Host, labels[candidates[0].entry], labels[candidates[i].entry])
				candidates[0], candidates[i] = candidates[i], candidates[0]
			}
		}
		r := candidates[0]
		name := r.host + " via " + labels[r.entry]
		p, err := retry(name, func() (map[string]any, error) {
			return s.callExitUpdate(r, false)
		})
		if err != nil {
			say("%s: %v.", name, err)
			failed++
			continue
		}
		to, _ := p["to"].(string)
		run, _ := p["run"].(string)
		target := newestVersion(to)
		if target == "" {
			target = latest
		}
		say("%s: updating to %s.", name, target)
		waiting[name] = updateWaitTarget{to: target, run: run}
		routes[name] = candidates
	}
	if len(waiting) > 0 && updateWaitMax > 0 {
		failed += waitExitUpdates(waiting, say, func(name string) map[string]any {
			_, p := s.exitStatusVia(routes[name])
			return p
		})
		s.refreshKharej()
	}
	for _, v := range views[1:] {
		if !v.Online || !behindFleet(latest, v.Host.Version) {
			continue
		}
		p, err := retry(v.Label, func() (map[string]any, error) {
			return s.entries.updateCall(v.ID, "POST", "update")
		})
		job, _ := p["job"].(string)
		if err != nil || !validJobID(job) {
			say("%s: update was not confirmed. Check its panel.", v.Label)
			failed++
			continue
		}
		say("%s: update job %s started.", v.Label, job)
	}
	if behindFleet(latest, views[0].Host.Version) {
		say("Updating Primary last. This page reconnects automatically.")
		if _, err := s.jobs.run("update", "Update this server", user, s.be.ManagerArgv("update")); err != nil {
			return err
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d fleet updates failed or could not be confirmed", failed)
	}
	return nil
}
