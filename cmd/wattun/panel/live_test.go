package panel

import (
	"path/filepath"
	"testing"
	"time"
)

type countBE struct {
	fakeBE
	in *float64
}

func (b countBE) Stats(string) (Counters, bool) {
	*b.in += 1e6
	return Counters{Alive: true, BytesIn: *b.in}, true
}

// A browser that joins just after a sample must not turn the rate into 0.
func TestQuickSecondSampleKeepsTheRate(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.be = countBE{in: new(float64)}
	names := s.be.Tunnels()
	if len(names) == 0 {
		t.Fatal("the fake backend has no tunnel")
	}
	now := time.Now().Add(time.Hour)
	s.sample(now)
	s.sample(now.Add(time.Second))
	rate := func() float64 { r := s.live[names[0].Name]; return r.Down + r.Up }
	want := rate()
	if want <= 0 {
		t.Fatalf("rate after two samples = %v", want)
	}
	s.sample(now.Add(time.Second + 50*time.Millisecond))
	if got := rate(); got != want {
		t.Fatalf("rate after a quick third sample = %v, want %v", got, want)
	}
}

func TestWatchdogSincePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	outages := filepath.Join(dir, "outages.jsonl")
	start := time.Now().Add(-12 * time.Hour).Truncate(time.Second)

	w1 := newWatchdog(outages)
	w1.observe("nginx-to-hz", true, true, start)

	// Simulate panel restart 12 hours later with zero outages.
	w2 := newWatchdog(outages)
	now := start.Add(12 * time.Hour)
	w2.observe("nginx-to-hz", true, true, now)

	rows := w2.summary([]string{"nginx-to-hz"}, now)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if rows[0].Seen != start.Unix() {
		t.Fatalf("seen = %d, want %d (persisted across restart)", rows[0].Seen, start.Unix())
	}
	green := 0
	for _, h := range rows[0].Hours {
		if h == 1 {
			green++
		}
	}
	if green < 12 {
		t.Fatalf("expected >=12 green hours after restart, got %d (%v)", green, rows[0].Hours)
	}
}

func TestNetworkHistoryRecorded(t *testing.T) {
	s, _ := newTestServer(t, "")
	base := time.Now().Truncate(time.Second)
	s.publishLive(base, []*liveRow{{Name: "a", Alive: true, Metrics: true, Down: 1000, Up: 200, Conns: 5}})
	s.publishLive(base.Add(time.Second), []*liveRow{{Name: "a", Alive: true, Metrics: true, Down: 2000, Up: 400, Conns: 8}})

	hist := s.networkHistory()
	if len(hist) != 2 {
		t.Fatalf("got %d history samples, want 2", len(hist))
	}
	if hist[0].Down != 1000 || hist[1].Down != 2000 || hist[1].Conns != 8 || hist[1].UpCount != 1 {
		t.Fatalf("unexpected history: %+v", hist)
	}
}
