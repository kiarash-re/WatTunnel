package panel

import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Snapshots contain only one Entry's state. A peer that has peers of its
// own cannot cause recursive polling or duplicate the primary's counters.
type entrySnapshot struct {
	IPRoles  map[string]string `json:"ip_roles,omitempty"`
	Host     Host              `json:"host"`
	Tunnels  []Tunnel          `json:"tunnels"`
	Kharej   []Kharej          `json:"kharej"`
	Watchdog []wdTunnel        `json:"watchdog"`
	Alerts   []alert           `json:"alerts"`
	Geo      map[string]Geo    `json:"geo"`
	Latest   string            `json:"latest"`
}
type entryView struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Online bool   `json:"online"`
	Seen   int64  `json:"seen,omitempty"`
	entrySnapshot
}
type entryCache struct {
	snapshot     entrySnapshot
	live         []*liveRow
	seen, full   time.Time
	busy, online bool
	wantFull     bool // a mutation requested a full refresh during this poll
}

func (s *Server) localOverview() entrySnapshot {
	tun := s.be.Tunnels()
	if tun == nil {
		tun = []Tunnel{}
	}
	kh := s.kharejSnap()
	if kh == nil {
		kh = []Kharej{}
	}
	return entrySnapshot{IPRoles: s.ipRoles(), Host: s.be.Host(), Tunnels: tun, Kharej: kh, Watchdog: s.wd.summary(tunnelNames(tun), time.Now()), Alerts: s.al.list(), Latest: s.latestVersion(), Geo: s.geoAll()}
}

type panelOverview struct {
	entrySnapshot
	Label      string            `json:"label,omitempty"`
	ExitLabels map[string]string `json:"exit_labels,omitempty"`
	TwoFA      bool              `json:"twofa"`
	TGOn       bool              `json:"tg_on,omitempty"`
	Seq        int64             `json:"seq"`
	Entries    []entryView       `json:"entries,omitempty"`
	Exits      []sharedExit      `json:"exits,omitempty"`
}

func (s *Server) apiOverview(w http.ResponseWriter) {
	tg := s.snapshotTGConfig()
	o := panelOverview{
		entrySnapshot: s.localOverview(),
		TwoFA:         s.conf().TOTP != "",
		TGOn:          tg.Enabled && tg.Token != "" && tg.ChatID != "",
		Seq:           s.ovSeq.Load(),
	}
	e := &s.entries
	e.mu.Lock()
	o.Label = e.config.Label
	o.ExitLabels = maps.Clone(e.config.ExitLabels)
	o.Entries = e.viewsLocked(o.entrySnapshot)
	e.mu.Unlock()
	if len(o.Entries) > 0 || len(o.ExitLabels) > 0 {
		exits := exitsForLabels(o.Entries, o.entrySnapshot)
		for i := range exits {
			exits[i].applyLabel(o.ExitLabels)
		}
		if len(o.Entries) > 0 {
			o.Exits = exits
		}
	}
	writeJSON(w, 200, o)
}

func (e *entries) views(local entrySnapshot) []entryView {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.viewsLocked(local)
}

func (e *entries) viewsLocked(local entrySnapshot) []entryView {
	if len(e.config.Peers) == 0 {
		return nil
	}
	views := []entryView{{Label: e.primaryLabel(), Online: true, entrySnapshot: local}}
	for _, p := range e.config.Peers {
		x := e.cache[p.ID]
		v := entryView{ID: p.ID, Label: p.Label, Online: x.online, entrySnapshot: x.snapshot}
		if !x.seen.IsZero() {
			v.Seen = x.seen.Unix()
		}
		views = append(views, v)
	}
	return views
}

func (e *entries) live() map[string][]*liveRow {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.config.Peers) == 0 {
		return nil
	}
	rows := make(map[string][]*liveRow)
	for _, p := range e.config.Peers {
		if x := e.cache[p.ID]; x.online {
			rows[p.ID] = x.live
		}
	}
	return rows
}

func (s *Server) pollEntries(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		e := &s.entries
		e.mu.Lock()
		peers := slices.Clone(e.config.Peers)
		e.mu.Unlock()
		for _, p := range peers {
			go s.refreshEntry(p, false)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// A rename during a poll must still let the result clear the busy flag.
// Replacing or removing the pairing invalidates the result.
func (e *entries) paired(p entryPeer) bool {
	return slices.ContainsFunc(e.config.Peers, func(q entryPeer) bool {
		return q.entryAddress == p.entryAddress && q.Claim == p.Claim
	})
}

// At most one outstanding poll per peer. A slow or offline Entry can
// never stall the primary's own sampler, SSE stream or overview request.
func (s *Server) refreshEntry(p entryPeer, force bool) {
	e := &s.entries
	e.mu.Lock()
	x := e.cache[p.ID]
	if !e.paired(p) {
		e.mu.Unlock()
		return
	}
	if x.busy {
		if force {
			x.wantFull = true
			e.cache[p.ID] = x
		}
		e.mu.Unlock()
		return
	}
	if !force && ((!x.online && time.Since(x.full) < 10*time.Second) || (s.hub.count() == 0 && time.Since(x.full) < 30*time.Second)) {
		e.mu.Unlock()
		return
	}
	full := force || !x.online || time.Since(x.full) >= 10*time.Second
	x.busy = true
	e.cache[p.ID] = x
	e.mu.Unlock()

	for {
		wasOnline := x.online
		s.pollEntry(p, full, &x)
		e.mu.Lock()
		if !e.paired(p) {
			e.mu.Unlock()
			return
		}
		// Consume all pending requests together, retaining ownership of the
		// poll until the follow-up finishes. Only the cached copy was updated.
		again := e.cache[p.ID].wantFull
		x.busy, x.wantFull = again, false
		e.cache[p.ID] = x
		e.mu.Unlock()
		if wasOnline != x.online || full && x.online {
			s.notifyOverview()
		}
		if !again {
			return
		}
		full = true
	}
}

func (s *Server) pollEntry(p entryPeer, full bool, x *entryCache) {
	e := &s.entries
	ctx, cancel := contextWithEntryTimeout(context.Background())
	defer cancel()
	read := func(cmd, key string, v any) bool {
		out, err := e.rpc(ctx, p, cmd, nil)
		if err != nil || out[key] == nil {
			return false
		}
		b, err := json.Marshal(out[key])
		return err == nil && json.Unmarshal(b, v) == nil
	}
	var rows []*liveRow
	var next entrySnapshot
	good := read("entry.live", "tunnels", &rows)
	if full {
		x.full = time.Now()
		good = good && read("entry.overview", "snapshot", &next)
		if good {
			x.snapshot = next
		}
	}
	x.online, x.live = good, rows
	if good {
		x.seen = time.Now()
	}
}

type exitRoute struct {
	Entry   string   `json:"entry"`
	Host    string   `json:"host"`
	Online  bool     `json:"online"`
	Tunnels []string `json:"tunnels"`
}
type sharedExit struct {
	Label        string      `json:"label,omitempty"`
	Host         string      `json:"host"`
	Online       bool        `json:"online"`
	Res          *Host       `json:"res,omitempty"`
	Seen         int64       `json:"seen,omitempty"`
	Routes       []exitRoute `json:"routes"`
	Version      string      `json:"version,omitempty"`
	CanUpdate    bool        `json:"can_update"`
	updateRoutes []exitUpdateRoute
	keys, hosts  []string
}

func (x *sharedExit) applyLabel(labels map[string]string) {
	x.Label = labels[x.Host]
	for _, key := range x.keys {
		if x.Label != "" {
			break
		}
		x.Label = labels[key]
	}
	// Per-entry pages use the dial host, which may differ from the
	// freshest host selected for the shared card.
	if x.Label != "" {
		for _, host := range x.hosts {
			labels[host] = x.Label
		}
	}
}

// A pairing UUID can differ per tunnel. Prefer the Exit's machine
// fingerprint. Older Exits fall back to the reported public IP, then
// to a dial address. A reverse tunnel's placeholder name is not a host.
func exitAddress(host string) string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if ap, err := netip.ParseAddrPort(host); err == nil {
		host = ap.Addr().String()
	} else if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.TrimSuffix(h, ".")
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		ip = ip.Unmap()
		if ip.IsGlobalUnicast() && !ip.IsPrivate() {
			return ip.String()
		}
		return ""
	}
	if domainRe.MatchString(host) {
		return host
	}
	return ""
}

func exitPublicIPv4(raw string) string {
	if ip, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(raw), "[]")); err == nil {
		ip = ip.Unmap()
		if ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() {
			return ip.String()
		}
	}
	return ""
}

// Public addresses from the hello also identify aliases (including a
// connection via IPv6 on one Entry and IPv4 on another).
func exitAliases(k Kharej) []string {
	var addrs []string
	add := func(raw string) {
		if a := exitAddress(raw); a != "" && !slices.Contains(addrs, a) {
			addrs = append(addrs, a)
		}
	}
	if k.Res != nil {
		add(k.Res.IP)
		add(k.Res.IP6)
	}
	add(k.Host)
	return addrs
}

// Single-entry panels omit the fleet views but use the same alias matching.
func exitsForLabels(views []entryView, local entrySnapshot) []sharedExit {
	if len(views) == 0 {
		views = []entryView{{Online: true, entrySnapshot: local}}
	}
	return mergeExits(views)
}

func mergeExits(entries []entryView) []sharedExit {
	// Cloned VPS images can share /etc/machine-id. If the same Identity
	// reports two different public IPv4 addresses, treat it as ambiguous
	// and fall back to address/alias matching instead of merging distinct hosts.
	idIPv4 := map[string]string{}
	ambiguousID := map[string]bool{}
	for _, v := range entries {
		for _, k := range v.Kharej {
			if k.Identity == "" || k.Res == nil {
				continue
			}
			v4 := exitPublicIPv4(k.Res.IP)
			if v4 == "" {
				continue
			}
			if prev, ok := idIPv4[k.Identity]; ok && prev != v4 {
				ambiguousID[k.Identity] = true
			} else {
				idIPv4[k.Identity] = v4
			}
		}
	}
	// Only bridge an older/offline report to a fingerprint when that
	// address identifies exactly one machine (two hosts may share a NAT).
	ids := map[string]string{}
	for _, v := range entries {
		for _, k := range v.Kharej {
			if k.Identity == "" || ambiguousID[k.Identity] {
				continue
			}
			for _, a := range exitAliases(k) {
				if prev, ok := ids[a]; ok && prev != k.Identity {
					ids[a] = ""
				} else {
					ids[a] = k.Identity
				}
			}
		}
	}
	var out []sharedExit
	byID := map[string]int{}
	byAlias := map[string]int{}
	for _, v := range entries {
		for _, k := range v.Kharej {
			aliases := exitAliases(k)
			id := k.Identity
			if ambiguousID[id] {
				id = ""
			}
			if id == "" {
				for _, a := range aliases {
					if ids[a] == "" {
						continue
					}
					if id != "" && id != ids[a] {
						id = ""
						break
					}
					id = ids[a]
				}
			}
			i, ok := -1, false
			if id != "" {
				i, ok = byID["id:"+id]
			} else if len(aliases) > 0 {
				for _, a := range aliases {
					if idx, hit := byAlias[a]; hit {
						i, ok = idx, true
						break
					}
				}
			} else {
				i, ok = byID["local:"+v.ID+"/"+k.Host]
			}
			if !ok {
				i = len(out)
				if id != "" {
					byID["id:"+id] = i
				} else if len(aliases) == 0 {
					byID["local:"+v.ID+"/"+k.Host] = i
				}
				out = append(out, sharedExit{Host: k.Host})
			}
			for _, a := range aliases {
				if _, exists := byAlias[a]; !exists {
					byAlias[a] = i
				}
			}
			x := &out[i]
			// Retain all dial hosts, including aliases folded into one route.
			x.hosts = append(x.hosts, k.Host)
			x.keys = append(x.keys, k.Host)
			if id != "" {
				x.keys = append(x.keys, id)
			}
			for _, a := range aliases {
				if owner, known := ids[a]; !known || owner != "" && owner == id {
					x.keys = append(x.keys, a)
				}
			}
			online := v.Online && k.Online
			// These are gauges of the same machine. Use the freshest reachable
			// reading once, never sum its RAM, CPU or interface counters.
			if online && k.Res != nil && (x.Res == nil || k.Seen > x.Seen) {
				x.Host, x.Res, x.Seen = k.Host, k.Res, k.Seen
			}
			x.Online = x.Online || online
			if online {
				// A stale route must not trigger a second install on an updated Exit.
				x.Version = newestVersion(x.Version, k.Version)
				// Prefer a known full pairing over a legacy, unadvertised capability.
				if k.Caps == "full" || k.Caps == "" {
					r := exitUpdateRoute{entry: v.ID, host: k.Host, full: k.Caps == "full"}
					if !slices.Contains(x.updateRoutes, r) {
						x.updateRoutes = append(x.updateRoutes, r)
					}
					x.CanUpdate = true
				}
			}
			// An Entry may see the same machine under more than one dial
			// address. List each tunnel once and retain a working route.
			j := slices.IndexFunc(x.Routes, func(r exitRoute) bool { return r.Entry == v.ID })
			if j < 0 {
				j = len(x.Routes)
				x.Routes = append(x.Routes, exitRoute{Entry: v.ID, Host: k.Host, Tunnels: []string{}})
			}
			r := &x.Routes[j]
			if online && !r.Online {
				r.Host, r.Online = k.Host, true
			}
			for _, name := range k.Via {
				if name != k.Link && !slices.Contains(r.Tunnels, name) {
					r.Tunnels = append(r.Tunnels, name)
				}
			}
		}
	}
	for i := range out {
		slices.SortStableFunc(out[i].updateRoutes, func(a, b exitUpdateRoute) int {
			if a.full == b.full {
				return 0
			}
			if a.full {
				return -1
			}
			return 1
		})
	}
	return out
}
