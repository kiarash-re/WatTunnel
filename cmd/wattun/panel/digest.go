package panel

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

func (s *Server) checkPathHealth(now time.Time) {
	seen := map[string]bool{}
	for _, t := range s.be.Tunnels() {
		if !t.Active || t.Role != "Iran" {
			continue
		}
		_, paths := s.be.Paths(t.Name)
		if len(paths) < 2 {
			continue
		}
		activeLabel := ""
		for _, p := range paths {
			if p.Alive && !p.Muted {
				activeLabel = p.SrcIP
				if activeLabel == "" {
					activeLabel = p.Name
				}
				break
			}
		}
		if activeLabel == "" {
			continue
		}
		for _, p := range paths {
			if p.Alive || p.Muted {
				continue
			}
			key := "path:" + t.Name + ":" + p.Name
			seen[key] = true
			label := p.Name
			if p.SrcIP != "" && !strings.Contains(label, p.SrcIP) {
				label += " (" + p.SrcIP + ")"
			}
			text := fmt.Sprintf("%s: path %s is down/quarantined (traffic running on %s)", t.Name, label, activeLabel)
			s.al.set(key, "path", text, true, 3*time.Minute, now)
		}
	}
	s.al.keep("path:", seen, now)
}

func (s *Server) formatDailyDigest(now time.Time) string {
	local := s.localOverview()
	views := s.entries.views(local)
	if len(views) == 0 {
		views = []entryView{{Online: true, entrySnapshot: local}}
	}
	exits := mergeExits(views)
	var online, reachable, up, total int
	for _, v := range views {
		if v.Online {
			online++
		}
		total += len(v.Tunnels)
		for _, t := range v.Tunnels {
			if v.Online && t.Active {
				up++
			}
		}
	}
	for _, x := range exits {
		if x.Online {
			reachable++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Daily Fleet Digest (%s)\nEntries online %d/%d | Exits online %d/%d | Tunnels up %d/%d\n", now.Format("2006-01-02"), online, len(views), reachable, len(exits), up, total)
	var bytes float64
	for m, v := range s.tr.minutes(now.Add(-24 * time.Hour).Truncate(time.Minute).Unix()) {
		if m <= now.Unix() {
			bytes += v[0] + v[1]
		}
	}
	if bytes >= 1e9 {
		fmt.Fprintf(&b, "Local traffic (24h) %.2f GB\n", bytes/1e9)
	} else {
		fmt.Fprintf(&b, "Local traffic (24h) %.1f MB\n", bytes/1e6)
	}
	down := map[string]bool{}
	for _, t := range local.Tunnels {
		down[t.Name] = !t.Active
	}
	var uptime float64
	var issues strings.Builder
	for _, w := range local.Watchdog {
		uptime += w.UptimePc
		if w.Outages > 0 || w.Ongoing != 0 || down[w.Name] {
			fmt.Fprintf(&issues, "\n- %s %.2f%%, outages %d", w.Name, w.UptimePc, w.Outages)
			if w.Ongoing != 0 || down[w.Name] {
				issues.WriteString(" (down)")
			}
		}
	}
	b.WriteString("Local uptime (24h average) ")
	if len(local.Watchdog) > 0 {
		fmt.Fprintf(&b, "%.2f%%", uptime/float64(len(local.Watchdog)))
	} else {
		b.WriteString("n/a")
	}
	b.WriteString(issues.String())
	b.WriteString("\nQuota watch")
	warnings := 0
	for _, t := range local.Tunnels {
		if !t.Active || t.Role != "Iran" {
			continue
		}
		for _, p := range s.be.Ports(t.Name) {
			if p.QuotaLimit > 0 && p.QuotaUsed*100/p.QuotaLimit >= 80 {
				fmt.Fprintf(&b, "\n- %s port %s %.1f%%", t.Name, p.Port, p.QuotaUsed*100/p.QuotaLimit)
				warnings++
			}
		}
	}
	if warnings == 0 {
		b.WriteString(" — none at or above 80%")
	}
	msg := b.String()
	if len(msg) > wat.TelegramMaxText {
		n := wat.TelegramMaxText - 3
		for !utf8.RuneStart(msg[n]) {
			n--
		}
		return msg[:n] + "..."
	}
	return msg
}

// Called serially by the panel's periodic health loop.
func (s *Server) maybeSendDailyDigest(ctx context.Context, now time.Time) {
	s.cfgMu.Lock()
	enabled, hour := s.cfg.TGEnabled, s.cfg.TGDigestHour
	s.cfgMu.Unlock()
	if !enabled || hour < 0 || hour > 23 || now.Hour() < hour {
		return
	}
	file := filepath.Join(s.dataDir, "digest.state")
	date := now.Format("2006-01-02")
	last, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		log.Printf("read daily digest state: %v", err)
		return
	}
	if strings.TrimSpace(string(last)) == date {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, tgSendTimeout)
	defer cancel()
	if _, err := s.sendTelegramWithSavedConfig(ctx, s.formatDailyDigest(now)); err != nil {
		return
	}
	f, err := os.CreateTemp(s.dataDir, ".digest-*")
	if err == nil {
		defer os.Remove(f.Name())
		_, err = f.WriteString(date + "\n")
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = atomicReplace(f.Name(), file)
		}
	}
	if err != nil {
		log.Printf("save daily digest state: %v", err)
	}
}

func (s *Server) apiSettingsTelegramDigest(c *call) {
	msg := s.formatDailyDigest(time.Now())
	via, err := s.sendTelegramWithSavedConfig(c.r.Context(), msg)
	s.audit(c, "telegram digest", via, errText(err))
	if err != nil {
		c.fail(http.StatusBadGateway, err.Error())
		return
	}
	c.ok(map[string]any{"ok": true, "via": via})
}
