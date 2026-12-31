package panel

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// watchdog records outages from the 1 s live samples (features §3.9b): a tunnel that should run (its unit is
// enabled or active) but is not up starts an outage; it ends when the tunnel is up again. Closed outages are
// appended to outages.jsonl and kept 90 days; the open ones live in memory (a panel restart closes nothing:
// the next sample reopens it at the restart time). shortcut: the cause is not recorded yet; phase 3 adds it
// from the unit's exit status and the heal log.
type watchdog struct {
	mu       sync.Mutex
	file     string
	seenFile string
	open     map[string]int64 // tunnel -> outage start (unix)
	past     []outage
	since    map[string]int64 // first time this panel saw the tunnel: persisted across restarts
}

type outage struct {
	Tunnel string `json:"tunnel"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Open   bool   `json:"open,omitempty"` // still going; End is the time of the answer
}

const (
	keepOutages   = 90 * 24 * 3600
	maxOutages    = 5000    // memory + disk cap on flapping routes
	outageMaxByte = 1 << 20 // rewrite outages.jsonl when it grows past 1 MB
)

func newWatchdog(file string) *watchdog {
	seenFile := ""
	if file != "" {
		seenFile = filepath.Join(filepath.Dir(file), "watchdog-seen.json")
	}
	w := &watchdog{file: file, seenFile: seenFile, open: map[string]int64{}, since: map[string]int64{}}
	if seenFile != "" {
		if b, err := os.ReadFile(seenFile); err == nil {
			var saved map[string]int64
			if json.Unmarshal(b, &saved) == nil {
				for k, v := range saved {
					if k != "" && v > 0 {
						w.since[k] = v
					}
				}
			}
		}
	}
	dropped := false
	if f, err := os.Open(file); err == nil {
		cut := time.Now().Unix() - keepOutages
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var o outage
			if json.Unmarshal(sc.Bytes(), &o) == nil {
				if o.End >= cut {
					w.past = append(w.past, o)
				} else {
					dropped = true
				}
			}
		}
		f.Close()
	}
	if len(w.past) > maxOutages {
		w.past = w.past[len(w.past)-maxOutages:]
		dropped = true
	}
	if dropped && file != "" {
		w.rewriteLocked()
	}
	return w
}

func (w *watchdog) rewriteLocked() {
	if w.file == "" {
		return
	}
	var sb strings.Builder
	for _, o := range w.past {
		b, _ := json.Marshal(o)
		sb.Write(b)
		sb.WriteByte('\n')
	}
	tmp := w.file + ".tmp"
	if os.WriteFile(tmp, []byte(sb.String()), 0o600) == nil {
		atomicReplace(tmp, w.file)
	}
}

// prune drops outages older than keepOutages (or above maxOutages) from both memory and disk.
func (w *watchdog) prune(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	cut := now.Unix() - keepOutages
	keep := w.past[:0]
	changed := false
	for _, o := range w.past {
		if o.End >= cut {
			keep = append(keep, o)
		} else {
			changed = true
		}
	}
	if len(keep) > maxOutages {
		keep = keep[len(keep)-maxOutages:]
		changed = true
	}
	w.past = keep
	if changed {
		w.rewriteLocked()
	} else if w.file != "" {
		if fi, err := os.Stat(w.file); err == nil && fi.Size() > outageMaxByte {
			w.rewriteLocked()
		}
	}
}

func (w *watchdog) saveSeenLocked() {
	if w.seenFile == "" {
		return
	}
	b, err := json.Marshal(w.since)
	if err != nil {
		return
	}
	tmp := w.seenFile + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		atomicReplace(tmp, w.seenFile)
	}
}

func (w *watchdog) observe(name string, want, up bool, now time.Time) {
	t := now.Unix()
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.since[name]; !ok {
		w.since[name] = t
		w.saveSeenLocked()
	}
	start, isOpen := w.open[name]
	switch {
	case want && !up && !isOpen:
		w.open[name] = t
	case isOpen && (up || !want):
		delete(w.open, name)
		o := outage{Tunnel: name, Start: start, End: t}
		w.past = append(w.past, o)
		if len(w.past) > maxOutages {
			w.past = w.past[len(w.past)-maxOutages:]
		}
		if w.file != "" {
			if f, err := os.OpenFile(w.file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
				b, _ := json.Marshal(o)
				f.Write(append(b, '\n'))
				f.Close()
			}
			if fi, err := os.Stat(w.file); err == nil && fi.Size() > outageMaxByte {
				w.rewriteLocked()
			}
		}
	}
}

// wdTunnel is one row of the overview's watchdog card: 24 hourly cells (0 = no data, 1 = up, 2 = some downtime,
// 3 = down most of the hour), uptime over the window, and the outage numbers.
type wdTunnel struct {
	Name      string  `json:"name"`
	Hours     []int   `json:"hours"`
	UptimePc  float64 `json:"uptime_pct"`
	Outages   int     `json:"outages"`
	UpPct7d   float64 `json:"up_pct_7d,omitempty"`
	Outages7d int     `json:"outages_7d,omitempty"`
	Longest   int64   `json:"longest_s"`
	Ongoing   int64   `json:"ongoing_since,omitempty"`
	// From is the window's start: cell h covers From+h*3600 to From+(h+1)*3600. Spans are the outages inside the
	// window as [start, end] (an ongoing one ends now) and Seen the first watched second, so the page can say per
	// cell when and why it is not green (owner report 2026-12-05).
	From  int64      `json:"from"`
	Seen  int64      `json:"seen,omitempty"`
	Spans [][2]int64 `json:"spans,omitempty"`
}

func (w *watchdog) summary(names []string, now time.Time) []wdTunnel {
	w.mu.Lock()
	defer w.mu.Unlock()
	end := now.Unix()
	from := end - 24*3600
	from7 := end - 7*24*3600
	out := []wdTunnel{}
	for _, n := range names {
		row := wdTunnel{Name: n, Hours: make([]int, 24), From: from}
		seen := w.since[n]
		for _, o := range w.past { // data older than this process counts as seen
			if o.Tunnel == n && o.Start < seen {
				seen = o.Start
			}
		}
		var spans []outage
		obsStart7 := max(from7, seen)
		var down7 int64
		record := func(o outage) {
			if o.End > from {
				spans = append(spans, o)
			}
			if o.End > from7 && o.Start <= end {
				row.Outages7d++
				down7 += max(0, min(end, o.End)-max(obsStart7, o.Start))
			}
		}
		for _, o := range w.past {
			if o.Tunnel == n {
				record(o)
			}
		}
		if s, ok := w.open[n]; ok {
			record(outage{Tunnel: n, Start: s, End: end})
			row.Ongoing = s
		}
		if seen > 0 && seen < end {
			obs7 := end - obsStart7
			down7 = min(obs7, down7)
			row.UpPct7d = math.Round(float64(obs7-down7)/float64(obs7)*1000) / 10
		}
		var down, observed int64
		for h := 0; h < 24; h++ {
			hs, he := from+int64(h)*3600, from+int64(h+1)*3600
			if seen == 0 || he <= seen {
				continue
			}
			obsStart := max(hs, seen)
			var d int64
			for _, o := range spans {
				d += max(0, min(he, o.End)-max(obsStart, o.Start))
			}
			span := he - obsStart
			observed += span
			down += d
			switch {
			case d == 0:
				row.Hours[h] = 1
			case d*2 < span:
				row.Hours[h] = 2
			default:
				row.Hours[h] = 3
			}
		}
		row.Seen = seen
		for _, o := range spans {
			row.Spans = append(row.Spans, [2]int64{o.Start, o.End})
			row.Outages++
			row.Longest = max(row.Longest, o.End-o.Start)
		}
		row.UptimePc = 100
		if observed > 0 {
			row.UptimePc = float64(observed-down) * 100 / float64(observed)
		}
		out = append(out, row)
	}
	return out
}

// list is every outage that ended after FROM, newest first, the ongoing ones included (they end now).
func (w *watchdog) list(from int64, now time.Time) []outage {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []outage{}
	for _, o := range w.past {
		if o.End > from {
			out = append(out, o)
		}
	}
	for n, s := range w.open {
		out = append(out, outage{Tunnel: n, Start: s, End: now.Unix(), Open: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start > out[j].Start })
	return out
}

// apiUptime is the outages of the last ?days= days (1-90) for the month view.
func (s *Server) apiUptime(c *call) {
	days := 30
	fmt.Sscan(c.r.URL.Query().Get("days"), &days)
	if days < 1 || days > 90 {
		days = 30
	}
	now := time.Now()
	c.ok(map[string]any{"days": days, "outages": s.wd.list(now.AddDate(0, 0, -days).Unix(), now)})
}
