package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Snapshots contain only one Entry's state. A peer that has peers of its
// own cannot cause recursive polling or duplicate the primary's counters.
type entrySnapshot struct {
	Host     Host           `json:"host"`
	Tunnels  []Tunnel       `json:"tunnels"`
	Kharej   []Kharej       `json:"kharej"`
	Watchdog []wdTunnel     `json:"watchdog"`
	Alerts   []alert        `json:"alerts"`
	Geo      map[string]Geo `json:"geo"`
	Latest   string         `json:"latest"`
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
	return entrySnapshot{Host: s.be.Host(), Tunnels: tun, Kharej: kh, Watchdog: s.wd.summary(tunnelNames(tun), time.Now()), Alerts: s.al.list(), Latest: s.latestVersion(), Geo: s.geoAll()}
}

type panelOverview struct {
	entrySnapshot
	TwoFA   bool         `json:"twofa"`
	Seq     int64        `json:"seq"`
	Entries []entryView  `json:"entries,omitempty"`
	Exits   []sharedExit `json:"exits,omitempty"`
}

func (s *Server) apiOverview(w http.ResponseWriter) {
	o := panelOverview{entrySnapshot: s.localOverview(), TwoFA: s.conf().TOTP != "", Seq: s.ovSeq.Load()}
	e := &s.entries
	e.mu.Lock()
	if len(e.config.Peers) > 0 {
		o.Entries = []entryView{{ID: "", Label: "Primary", Online: true, entrySnapshot: o.entrySnapshot}}
		for _, p := range e.config.Peers {
			x := e.cache[p.ID]
			v := entryView{ID: p.ID, Label: p.Label, Online: x.online, entrySnapshot: x.snapshot}
			if !x.seen.IsZero() {
				v.Seen = x.seen.Unix()
			}
			o.Entries = append(o.Entries, v)
		}
	}
	e.mu.Unlock()
	o.Exits = mergeExits(o.Entries)
	writeJSON(w, 200, o)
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

// At most one outstanding poll per peer. A slow or offline Entry can
// never stall the primary's own sampler, SSE stream or overview request.
func (s *Server) refreshEntry(p entryPeer, force bool) {
	e := &s.entries
	e.mu.Lock()
	x := e.cache[p.ID]
	full := force || !x.online || time.Since(x.full) >= 10*time.Second
	if x.busy || !slices.Contains(e.config.Peers, p) || (!force && s.hub.count() == 0 && time.Since(x.full) < 30*time.Second) {
		e.mu.Unlock()
		return
	}
	x.busy = true
	e.cache[p.ID] = x
	e.mu.Unlock()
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
	changed := good != x.online
	x.online, x.busy, x.live = good, false, rows
	if good {
		x.seen = time.Now()
	}
	e.mu.Lock()
	if slices.Contains(e.config.Peers, p) {
		e.cache[p.ID] = x
	}
	e.mu.Unlock()
	if changed || full && good {
		s.notifyOverview()
	}
}

type exitRoute struct {
	Entry   string   `json:"entry"`
	Host    string   `json:"host"`
	Online  bool     `json:"online"`
	Tunnels []string `json:"tunnels"`
}
type sharedExit struct {
	Host   string      `json:"host"`
	Online bool        `json:"online"`
	Res    *Host       `json:"res,omitempty"`
	Seen   int64       `json:"seen,omitempty"`
	Routes []exitRoute `json:"routes"`
}

// A pairing UUID can differ per tunnel. Prefer the Exit's machine
// fingerprint. Older Exits fall back to the reported public IP, then
// to a dial address. A reverse tunnel's placeholder name is not a host.
func exitAddress(host string) string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if ap, err := netip.ParseAddrPort(host); err == nil {
		host = ap.Addr().String()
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

func mergeExits(entries []entryView) []sharedExit {
	// Only bridge an older/offline report to a fingerprint when that
	// address identifies exactly one machine (two hosts may share a NAT).
	ids := map[string]string{}
	for _, v := range entries {
		for _, k := range v.Kharej {
			if k.Identity == "" {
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
	for _, v := range entries {
		for _, k := range v.Kharej {
			aliases := exitAliases(k)
			id := k.Identity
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
			key := "id:" + id
			if id == "" {
				if len(aliases) > 0 {
					key = "address:" + aliases[0]
				} else {
					key = "local:" + v.ID + "/" + k.Host
				}
			}
			i, ok := byID[key]
			if !ok {
				i = len(out)
				byID[key] = i
				out = append(out, sharedExit{Host: k.Host})
			}
			x := &out[i]
			online := v.Online && k.Online
			// These are gauges of the same machine. Use the freshest reachable
			// reading once, never sum its RAM, CPU or interface counters.
			if online && k.Res != nil && (x.Res == nil || k.Seen > x.Seen) {
				x.Host, x.Res, x.Seen = k.Host, k.Res, k.Seen
			}
			x.Online = x.Online || online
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
	return out
}
