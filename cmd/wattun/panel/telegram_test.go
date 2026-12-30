package panel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testTGToken = "123456789:ABCdefGHIjklMNOpqrSTUvwxYZ0123456789"
const testTGToken2 = "987654321:ZYXwvuTSRqpoNMLkjiHGFedcBA9876543210"

func TestTelegramConfigPersistenceAndMasking(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "panel.conf")
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Port:       24443,
		Path:       testPath,
		Title:      "box",
		User:       "owner",
		PassHash:   hash,
		TGEnabled:  true,
		TGBotToken: testTGToken,
		TGChatID:   "-1001234567890",
		TGExit:     "198.51.100.10",
	}
	if err := cfg.SaveAs(conf); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(conf)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("panel.conf mode = %o, want 0600", fi.Mode().Perm())
	}
	reloaded, err := LoadConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.TGEnabled || reloaded.TGBotToken != testTGToken || reloaded.TGChatID != "-1001234567890" || reloaded.TGExit != "198.51.100.10" {
		t.Fatalf("reloaded telegram config mismatch: %+v", reloaded)
	}

	// GET settings must NEVER return the full bot token.
	s := New(reloaded, fakeBE{}, dir)
	ck := signIn(t, s, "")
	w := do(s, "GET", api+"settings", "", nil, ck)
	if w.Code != 200 {
		t.Fatalf("GET settings: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if strings.Contains(body, testTGToken) {
		t.Fatalf("GET settings leaked raw bot token: %s", body)
	}
	var resp struct {
		Telegram struct {
			Enabled     bool   `json:"enabled"`
			HasToken    bool   `json:"has_token"`
			TokenMasked string `json:"token_masked"`
			ChatID      string `json:"chat_id"`
			Exit        string `json:"exit"`
		} `json:"telegram"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Telegram.Enabled || !resp.Telegram.HasToken || resp.Telegram.TokenMasked != "123456789:****6789" ||
		resp.Telegram.ChatID != "-1001234567890" || resp.Telegram.Exit != "198.51.100.10" {
		t.Fatalf("unexpected telegram settings response: %+v", resp.Telegram)
	}
}

func TestTelegramSettingsAPIAndClear(t *testing.T) {
	s, conf := newTestServer(t, "")
	ck := signIn(t, s, "")

	// Cannot enable without token and chat_id.
	w := do(s, "PUT", api+"settings/telegram", `{"enabled":true}`, xr, ck)
	if w.Code != 400 {
		t.Fatalf("enable without creds: %d %s", w.Code, w.Body)
	}

	// Invalid token rejected.
	w = do(s, "PUT", api+"settings/telegram", `{"enabled":true,"bot_token":"bad/token","chat_id":"12345"}`, xr, ck)
	if w.Code != 400 {
		t.Fatalf("bad token: %d %s", w.Code, w.Body)
	}

	// Invalid chat ID rejected.
	w = do(s, "PUT", api+"settings/telegram", `{"enabled":true,"bot_token":"`+testTGToken+`","chat_id":"not valid"}`, xr, ck)
	if w.Code != 400 {
		t.Fatalf("bad chat_id: %d %s", w.Code, w.Body)
	}

	// Valid save succeeds and masks token in response.
	w = do(s, "PUT", api+"settings/telegram", `{"enabled":true,"bot_token":"`+testTGToken+`","chat_id":"-10012345","exit":"auto"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("valid save: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), testTGToken) {
		t.Fatalf("PUT settings/telegram leaked raw token: %s", w.Body.String())
	}

	// Update chat_id without sending bot_token preserves the existing token.
	w = do(s, "PUT", api+"settings/telegram", `{"enabled":true,"chat_id":"@my_ops_channel","exit":"direct"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("update chat_id: %d %s", w.Code, w.Body)
	}
	loaded, err := LoadConfig(conf.file)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.TGBotToken != testTGToken || loaded.TGChatID != "@my_ops_channel" || loaded.TGExit != "direct" || !loaded.TGEnabled {
		t.Fatalf("unexpected saved config: %+v", loaded)
	}

	// Clear token removes it and disables alerts.
	w = do(s, "PUT", api+"settings/telegram", `{"enabled":true,"clear_token":true,"chat_id":"@my_ops_channel"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("clear token: %d %s", w.Code, w.Body)
	}
	loaded, err = LoadConfig(conf.file)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.TGBotToken != "" || loaded.TGEnabled {
		t.Fatalf("expected cleared token and disabled alerts: %+v", loaded)
	}
}

func TestTelegramDeliveryScepterAndFallback(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")

	oldKharejCall := fakeKharejCall
	oldDirect := tgDirectSend
	defer func() {
		fakeKharejCall = oldKharejCall
		tgDirectSend = oldDirect
		setFakeKharej(nil)
	}()

	// Seed two online paired exit servers.
	s.khMu.Lock()
	s.kh = []Kharej{
		{Host: "198.51.100.10", Via: []string{"link-1"}, Online: true},
		{Host: "198.51.100.20", Via: []string{"link-2"}, Online: true},
	}
	s.khMu.Unlock()

	// 1. Auto mode uses first online paired exit via Scepter.
	var calledVias []string
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		calledVias = append(calledVias, via+":"+cmd)
		return map[string]any{"sent": true}, "", nil
	}
	directCalled := false
	tgDirectSend = func(ctx context.Context, token, chatID, text string) error {
		directCalled = true
		return nil
	}

	via, err := s.deliverTelegram(context.Background(), testTGToken, "12345", "", "hello")
	if err != nil || via != "exit:198.51.100.10" {
		t.Fatalf("auto delivery: via=%q err=%v", via, err)
	}
	if directCalled || len(calledVias) != 1 || calledVias[0] != "link-1:telegram.send" {
		t.Fatalf("unexpected calls: direct=%v vias=%v", directCalled, calledVias)
	}

	// 2. Preferred exit server is tried first.
	calledVias = nil
	via, err = s.deliverTelegram(context.Background(), testTGToken, "12345", "198.51.100.20", "hello")
	if err != nil || via != "exit:198.51.100.20" {
		t.Fatalf("preferred exit: via=%q err=%v", via, err)
	}
	if len(calledVias) != 1 || calledVias[0] != "link-2:telegram.send" {
		t.Fatalf("expected link-2 first, got %v", calledVias)
	}

	// 3. Failover across multiple Via routes on the same Exit, then to second Exit.
	s.khMu.Lock()
	s.kh[0].Via = []string{"link-1a", "link-1b"}
	s.khMu.Unlock()
	calledVias = nil
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		calledVias = append(calledVias, via)
		if via == "link-1a" {
			return nil, "", errors.New("link-1a down")
		}
		return map[string]any{"sent": true}, "", nil
	}
	via, err = s.deliverTelegram(context.Background(), testTGToken, "12345", "", "hello")
	if err != nil || via != "exit:198.51.100.10" {
		t.Fatalf("multi-via failover on same exit: via=%q err=%v", via, err)
	}
	if len(calledVias) != 2 || calledVias[0] != "link-1a" || calledVias[1] != "link-1b" {
		t.Fatalf("expected [link-1a link-1b], got %v", calledVias)
	}

	// 3b. Failover when a hung Exit exceeds tgAttemptTimeout.
	// Use a dedicated mutex-safe backend for the hung-goroutine test so concurrent
	// calls do not race on panel_test.go's unguarded global fakeCalls slice.
	sHung, _ := newTestServer(t, "")
	defer sHung.tg.stop()
	block := make(chan struct{})
	defer close(block)
	sHung.be = &syncKharejBE{
		fakeBE: fakeBE{},
		fn: func(via, cmd string, args map[string]any) (map[string]any, string, error) {
			if via == "link-1" {
				<-block
				return nil, "", errors.New("late")
			}
			return map[string]any{"sent": true}, "", nil
		},
	}
	sHung.khMu.Lock()
	sHung.kh = []Kharej{
		{Host: "198.51.100.10", Via: []string{"link-1"}, Online: true},
		{Host: "198.51.100.20", Via: []string{"link-2"}, Online: true},
	}
	sHung.khMu.Unlock()
	oldAttemptTimeout := tgAttemptTimeout
	tgAttemptTimeout = 40 * time.Millisecond
	defer func() { tgAttemptTimeout = oldAttemptTimeout }()
	via, err = sHung.deliverTelegram(context.Background(), testTGToken, "12345", "", "hello")
	if err != nil || via != "exit:198.51.100.20" {
		t.Fatalf("hung exit failover: via=%q err=%v", via, err)
	}
	s.khMu.Lock()
	s.kh[0].Via = []string{"link-1"}
	s.khMu.Unlock()

	// 4. Fallback to direct HTTPS POST when all exits fail.
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		return nil, "This exit server does not support Telegram relay yet.", nil
	}
	directCalled = false
	via, err = s.deliverTelegram(context.Background(), testTGToken, "12345", "", "hello")
	if err != nil || via != "direct" || !directCalled {
		t.Fatalf("direct fallback: via=%q err=%v direct=%v", via, err, directCalled)
	}

	// 5. Explicit "direct" skips exits completely.
	calledVias = nil
	directCalled = false
	via, err = s.deliverTelegram(context.Background(), testTGToken, "12345", "direct", "hello")
	if err != nil || via != "direct" || !directCalled || len(calledVias) != 0 {
		t.Fatalf("direct mode: via=%q err=%v direct=%v exits=%v", via, err, directCalled, calledVias)
	}

	// 6. Test endpoint reports delivery path and redacts token on failure.
	w := do(s, "PUT", api+"settings/telegram", `{"enabled":true,"bot_token":"`+testTGToken2+`","chat_id":"12345"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("save settings: %d %s", w.Code, w.Body)
	}
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		return map[string]any{"sent": true}, "", nil
	}
	w = do(s, "POST", api+"settings/telegram/test", `{}`, xr, ck)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"via":"exit:198.51.100.10"`) {
		t.Fatalf("test endpoint success: %d %s", w.Code, w.Body)
	}

	// Failure path must return 502 and never leak the bot token.
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		return nil, "", errors.New("failed with " + testTGToken2)
	}
	tgDirectSend = func(ctx context.Context, token, chatID, text string) error {
		return errors.New("direct dial failed " + testTGToken2)
	}
	w = do(s, "POST", api+"settings/telegram/test", `{}`, xr, ck)
	if w.Code != 502 {
		t.Fatalf("test endpoint failure: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), testTGToken2) {
		t.Fatalf("test endpoint leaked bot token in error: %s", w.Body.String())
	}
}

func TestTelegramAlertFormattingDedupAndCooldown(t *testing.T) {
	n := newTelegramNotifier(func(ctx context.Context, text string) (string, error) {
		return "direct", nil
	})
	t0 := time.Unix(1700000000, 0)

	// Clearing an alert that never raised produces nothing.
	if _, ok := n.prepare("iran-1", alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Unix(), Cleared: t0.Unix() + 60},
		Raised: false,
		Now:    t0,
	}); ok {
		t.Fatalf("clear without prior raise must be suppressed")
	}

	// First raise: if delivery fails (finish(..., false)), state must NOT be committed:
	// recovery stays suppressed and a retry is still allowed.
	evRaise := alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Unix()},
		Raised: true,
		Now:    t0,
	}
	msg, ok := n.prepare("iran-1", evRaise)
	if !ok || !strings.Contains(msg, "iran-1") || !strings.Contains(msg, "t1 is down") {
		t.Fatalf("first raise: ok=%v msg=%q", ok, msg)
	}
	n.finish(evRaise, false)
	if _, ok := n.prepare("iran-1", alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Unix(), Cleared: t0.Unix() + 30},
		Raised: false,
		Now:    t0.Add(30 * time.Second),
	}); ok {
		t.Fatalf("recovery after failed raise must be suppressed")
	}

	// Retry raise succeeds -> state is committed.
	msg, ok = n.prepare("iran-1", evRaise)
	if !ok {
		t.Fatalf("retry raise after failed delivery should be allowed")
	}
	n.finish(evRaise, true)

	// Immediate recovery fires with duration.
	evClear := alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Unix(), Cleared: t0.Unix() + 125},
		Raised: false,
		Now:    t0.Add(125 * time.Second),
	}
	msg, ok = n.prepare("iran-1", evClear)
	if !ok || !strings.Contains(msg, "t1 is back up") || !strings.Contains(msg, "2m 5s") {
		t.Fatalf("recovery: ok=%v msg=%q", ok, msg)
	}
	n.finish(evClear, true)

	// Flapping: another down + up within 15m cooldown must be suppressed.
	if _, ok := n.prepare("iran-1", alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Add(3 * time.Minute).Unix()},
		Raised: true,
		Now:    t0.Add(3 * time.Minute),
	}); ok {
		t.Fatalf("flapping raise within cooldown must be suppressed")
	}
	if _, ok := n.prepare("iran-1", alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Add(3 * time.Minute).Unix(), Cleared: t0.Add(4 * time.Minute).Unix()},
		Raised: false,
		Now:    t0.Add(4 * time.Minute),
	}); ok {
		t.Fatalf("flapping recovery after suppressed raise must be suppressed")
	}

	// After cooldown expires, raising again succeeds.
	if _, ok := n.prepare("iran-1", alertEvent{
		Alert:  alert{Key: "down:t1", Kind: "down", Text: "t1 is down", Since: t0.Add(16 * time.Minute).Unix()},
		Raised: true,
		Now:    t0.Add(16 * time.Minute),
	}); !ok {
		t.Fatalf("raise after cooldown expired should fire")
	}

	// ValidTelegramExit rejects control chars, newlines, spaces, and slashes.
	for _, bad := range []string{"1.2.3.4\ntg-enabled: off", "1.2.3.4\r\n", "bad host", "1.2.3.4/path", "1.2.3.4\x00"} {
		if ValidTelegramExit(bad) {
			t.Errorf("ValidTelegramExit(%q) = true, want false", bad)
		}
	}
	for _, good := range []string{"", "auto", "direct", "198.51.100.10", "exit-1.example.com"} {
		if !ValidTelegramExit(good) {
			t.Errorf("ValidTelegramExit(%q) = false, want true", good)
		}
	}
}

func TestTelegramWiredToAlertsPipeline(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.cfgMu.Lock()
	s.cfg.TGEnabled = true
	s.cfg.TGBotToken = testTGToken
	s.cfg.TGChatID = "12345"
	s.cfgMu.Unlock()

	var mu sync.Mutex
	var sent []string
	done := make(chan struct{}, 4)
	s.tg = newTelegramNotifier(func(ctx context.Context, text string) (string, error) {
		mu.Lock()
		sent = append(sent, text)
		mu.Unlock()
		done <- struct{}{}
		return "direct", nil
	})
	defer s.tg.stop()

	t0 := time.Unix(1700000000, 0)
	// Tunnel down for 30s triggers alert -> Telegram.
	tunDown := []Tunnel{{Name: "t1", Role: "Iran", Active: false, Enabled: true}}
	s.checkAlerts(tunDown, map[string]*liveRow{}, t0)
	s.checkAlerts(tunDown, map[string]*liveRow{}, t0.Add(31*time.Second))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tunnel-down Telegram alert")
	}

	// Tunnel recovers -> Telegram recovery.
	tunUp := []Tunnel{{Name: "t1", Role: "Iran", Active: true, Enabled: true}}
	s.checkAlerts(tunUp, map[string]*liveRow{"t1": {Name: "t1", Alive: true, Metrics: true}}, t0.Add(90*time.Second))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tunnel-recovered Telegram alert")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 {
		t.Fatalf("got %d telegram alerts, want 2: %v", len(sent), sent)
	}
	if !strings.Contains(sent[0], "t1 is down") {
		t.Errorf("first alert = %q, want t1 is down", sent[0])
	}
	if !strings.Contains(sent[1], "t1 is back up") {
		t.Errorf("second alert = %q, want t1 is back up", sent[1])
	}
}

func TestTelegramConfigConcurrentRace(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	defer s.tg.stop()

	s.tg = newTelegramNotifier(func(ctx context.Context, text string) (string, error) {
		return "direct", nil
	})
	defer s.tg.stop()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			do(s, "PUT", api+"settings/telegram", `{"enabled":true,"bot_token":"`+testTGToken+`","chat_id":"12345","exit":"direct"}`, xr, ck)
			do(s, "PUT", api+"settings/telegram", `{"enabled":false,"chat_id":"12345","exit":"auto"}`, xr, ck)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			do(s, "GET", api+"settings", "", nil, ck)
		}
	}()
	go func() {
		defer wg.Done()
		now := time.Unix(1700000000, 0)
		for i := 0; i < 30; i++ {
			s.onAlertChange(alertEvent{
				Alert:  alert{Key: "disk", Kind: "disk", Text: "Disk 95%", Since: now.Unix()},
				Raised: true,
				Now:    now.Add(time.Duration(i) * time.Second),
			})
		}
	}()
	wg.Wait()
}

type syncKharejBE struct {
	fakeBE
	fn func(via, cmd string, args map[string]any) (map[string]any, string, error)
}

func (b *syncKharejBE) KharejCall(via, cmd string, args map[string]any) (map[string]any, string, error) {
	return b.fn(via, cmd, args)
}
