package panel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

func TestTGDigestHour(t *testing.T) {
	file := filepath.Join(t.TempDir(), "panel.conf")
	cfg := &Config{User: "owner", Path: testPath, Port: 1234, PassHash: "hash", TGDigestHour: -1}
	for _, hour := range []int{-1, 23, 0, -1} {
		cfg.TGDigestHour = hour
		if err := cfg.SaveAs(file); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadConfig(file)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.TGDigestHour != hour {
			t.Fatalf("want %d got %d", hour, loaded.TGDigestHour)
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(raw), "tg-digest-hour") {
		t.Fatalf("disabled config: %q %v", raw, err)
	}
	for _, bad := range []string{"24", "-2", "oops"} {
		if err := os.WriteFile(file, append(raw, "tg-digest-hour: "+bad+"\n"...), 0600); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadConfig(file)
		if err != nil || loaded.TGDigestHour != -1 {
			t.Fatalf("invalid hour %q: %#v %v", bad, loaded, err)
		}
	}
}

type digestBE struct {
	fakeBE
	paths []Path
	ports []PortUse
}

func (b *digestBE) Tunnels() []Tunnel             { return []Tunnel{{Name: "link", Role: "Iran", Active: true}} }
func (b *digestBE) Paths(string) (string, []Path) { return "", b.paths }
func (b *digestBE) Ports(string) []PortUse        { return b.ports }

func TestPathHealth(t *testing.T) {
	be := &digestBE{paths: []Path{{Name: "primary", SrcIP: "192.0.2.1"}, {Name: "backup", Alive: true}}}
	s := New(&Config{}, be, t.TempDir())
	now := time.Now()
	check := func(d time.Duration, want int) {
		t.Helper()
		s.checkPathHealth(now.Add(d))
		if got := s.al.list(); len(got) != want {
			t.Fatalf("at %v got %+v want %d", d, got, want)
		}
	}
	check(0, 0)
	check(179*time.Second, 0)
	check(3*time.Minute, 1)
	a := s.al.list()[0]
	if a.Key != "path:link:primary" || a.Kind != "path" || !strings.Contains(a.Text, "primary (192.0.2.1)") || !strings.Contains(a.Text, "running on backup") {
		t.Fatal(a)
	}
	be.paths[0].Alive = true
	check(4*time.Minute, 0)
	be.paths[0].Alive = false
	be.paths[1].Alive = false
	check(5*time.Minute, 0)
	check(9*time.Minute, 0)
	be.paths[1].Alive = true
	be.paths[0].Muted = true
	check(10*time.Minute, 0)
	check(14*time.Minute, 0)
}

func TestDigestFormat(t *testing.T) {
	be := &digestBE{ports: []PortUse{{Port: "443", QuotaUsed: 80, QuotaLimit: 100}, {Port: "999", QuotaUsed: 79, QuotaLimit: 100}}}
	s := New(&Config{}, be, t.TempDir())
	now := time.Now()
	s.tr.add("link", 1e6, 2e6, 1, now)
	msg := s.formatDailyDigest(now)
	for _, part := range []string{"Daily Fleet Digest", "Entries online 1/1", "Exits online 0/0", "Tunnels up 1/1", "Local traffic (24h) 3.0 MB", "Local uptime", "link port 443 80.0%"} {
		if !strings.Contains(msg, part) {
			t.Errorf("missing %q in %q", part, msg)
		}
	}
	if strings.Contains(msg, "port 999") {
		t.Fatal(msg)
	}
	be.ports[0].Port = strings.Repeat("界", wat.TelegramMaxText)
	if msg := s.formatDailyDigest(now); len(msg) > wat.TelegramMaxText || !utf8.ValidString(msg) || !strings.HasSuffix(msg, "...") {
		t.Fatalf("invalid truncation, length %d", len(msg))
	}
}

func TestDigestSchedule(t *testing.T) {
	old := tgDirectSend
	defer func() { tgDirectSend = old }()
	sends := 0
	tgDirectSend = func(_ context.Context, token, chat, msg string) error { sends++; return nil }
	cfg := &Config{TGEnabled: true, TGDigestHour: 9, TGBotToken: testTGToken, TGChatID: "12345", TGExit: "direct"}
	dir := t.TempDir()
	s := New(cfg, &digestBE{}, dir)
	now := time.Date(2026, 1, 2, 9, 0, 0, 0, time.Local)
	send := func(at time.Time, want int) {
		t.Helper()
		s.maybeSendDailyDigest(context.Background(), at)
		if sends != want {
			t.Fatalf("%v: got %d sends want %d", at, sends, want)
		}
	}
	send(now.Add(-time.Minute), 0)
	send(now, 1)
	send(now.Add(time.Minute), 1)
	file := filepath.Join(dir, "digest.state")
	if b, err := os.ReadFile(file); err != nil || string(b) != "2026-01-02\n" {
		t.Fatalf("state %q %v", b, err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("state permissions %v %v", info, err)
	}
	s = New(cfg, &digestBE{}, dir)
	send(now.Add(time.Hour), 1)
	send(now.Add(25*time.Hour), 2)
}
