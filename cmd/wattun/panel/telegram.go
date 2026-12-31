package panel

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

const (
	tgDefaultCooldown = 15 * time.Minute
	tgQueueSize       = 64
	tgSendTimeout     = 15 * time.Second
)

// tgAttemptTimeout bounds each individual Scepter Exit relay attempt so a hung Exit
// never stalls subsequent Exits or the direct HTTPS fallback. Overridable in tests.
var tgAttemptTimeout = 10 * time.Second

// tgDirectSend is the direct Telegram Bot API sender; overridden in unit tests.
var tgDirectSend = wat.SendTelegramDirect

type alertEvent struct {
	Alert  alert
	Raised bool
	Now    time.Time
}

type tgJob struct {
	ev   alertEvent
	text string
}

type tgConfigSnap struct {
	Enabled    bool
	Token      string
	ChatID     string
	Exit       string
	Title      string
	DigestHour int
}

// telegramNotifier handles deduplication, cooldown rate-limiting, and non-blocking async delivery
// of panel alerts to Telegram. Delivery state (notified / cooldown timestamps) is committed ONLY
// after a send succeeds, so dropped or failed raises never produce orphan recovery messages.
type telegramNotifier struct {
	mu        sync.Mutex
	cooldown  time.Duration
	lastRaise map[string]time.Time
	lastClear map[string]time.Time
	notified  map[string]bool
	inFlight  map[string]bool
	ch        chan tgJob
	stopCh    chan struct{}
	stopOnce  sync.Once
	started   bool
	stopped   bool
	sendFn    func(ctx context.Context, text string) (string, error)
}

func newTelegramNotifier(sendFn func(ctx context.Context, text string) (string, error)) *telegramNotifier {
	return &telegramNotifier{
		cooldown:  tgDefaultCooldown,
		lastRaise: map[string]time.Time{},
		lastClear: map[string]time.Time{},
		notified:  map[string]bool{},
		inFlight:  map[string]bool{},
		ch:        make(chan tgJob, tgQueueSize),
		stopCh:    make(chan struct{}),
		sendFn:    sendFn,
	}
}

func (n *telegramNotifier) stop() {
	if n == nil {
		return
	}
	n.stopOnce.Do(func() {
		n.mu.Lock()
		n.stopped = true
		n.mu.Unlock()
		close(n.stopCh)
	})
}

func (n *telegramNotifier) startLocked() {
	if n.started || n.stopped {
		return
	}
	n.started = true
	go func() {
		baseCtx, cancelBase := context.WithCancel(context.Background())
		defer cancelBase()
		go func() {
			<-n.stopCh
			cancelBase()
		}()
		for {
			select {
			case <-n.stopCh:
				return
			case job := <-n.ch:
				ctx, cancel := context.WithTimeout(baseCtx, tgSendTimeout)
				via, err := n.sendFn(ctx, job.text)
				cancel()
				n.finish(job.ev, err == nil)
				if err != nil {
					if !errors.Is(err, context.Canceled) {
						log.Printf("panel: telegram alert failed: %v", err)
					}
				} else {
					log.Printf("panel: telegram alert sent (%s)", via)
				}
			}
		}
	}()
}

// handle evaluates an alert transition against deduplication/cooldown state and enqueues a
// formatted Telegram message without blocking the caller. Returns true if a message was enqueued.
func (n *telegramNotifier) handle(host string, ev alertEvent) bool {
	n.mu.Lock()
	if n.stopped {
		n.mu.Unlock()
		return false
	}
	msg, ok := n.canSendLocked(host, ev)
	if !ok {
		n.mu.Unlock()
		return false
	}
	key := ev.Alert.Key
	n.inFlight[key] = true
	n.startLocked()
	n.mu.Unlock()

	select {
	case n.ch <- tgJob{ev: ev, text: msg}:
		return true
	case <-n.stopCh:
		n.mu.Lock()
		delete(n.inFlight, key)
		n.mu.Unlock()
		return false
	default:
		// Queue full: drop without committing notified/cooldown state so the sampler never stalls.
		n.mu.Lock()
		delete(n.inFlight, key)
		n.mu.Unlock()
		return false
	}
}

// finish clears inFlight and commits notified/cooldown state ONLY when delivery succeeded.
func (n *telegramNotifier) finish(ev alertEvent, ok bool) {
	now := ev.Now
	if now.IsZero() {
		now = time.Now()
	}
	key := ev.Alert.Key
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.inFlight, key)
	if !ok {
		return
	}
	if ev.Raised {
		n.lastRaise[key] = now
		n.notified[key] = true
	} else {
		n.lastClear[key] = now
		n.notified[key] = false
	}
}

// prepare checks cooldown/notified rules and returns the formatted message without committing state.
// State is committed via finish(ev, true) only after delivery succeeds.
func (n *telegramNotifier) prepare(host string, ev alertEvent) (string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.canSendLocked(host, ev)
}

func (n *telegramNotifier) canSendLocked(host string, ev alertEvent) (string, bool) {
	now := ev.Now
	if now.IsZero() {
		now = time.Now()
	}
	key := ev.Alert.Key
	if n.inFlight[key] {
		return "", false
	}
	if ev.Raised {
		if last, ok := n.lastRaise[key]; ok && now.Sub(last) < n.cooldown {
			return "", false
		}
		return formatTelegramAlert(host, ev), true
	}

	// Recovery notification: only for operational alerts that previously delivered a raise notification.
	if !n.notified[key] || !notifyRecoveryKind(ev.Alert.Kind) {
		return "", false
	}
	if last, ok := n.lastClear[key]; ok && now.Sub(last) < n.cooldown {
		return "", false
	}
	return formatTelegramAlert(host, ev), true
}

func notifyRecoveryKind(kind string) bool {
	switch kind {
	case "down", "loss", "crash", "kharej", "disk", "ram", "cert", "quota", "speed":
		return true
	}
	return false
}

func formatTelegramAlert(host string, ev alertEvent) string {
	if host == "" {
		host = "server"
	}
	now := ev.Now
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.UTC().Format("2006-01-02 15:04:05 UTC")
	var msg string
	if ev.Raised {
		msg = fmt.Sprintf("🚨 Alert — %s\n%s\nType: %s · %s", host, ev.Alert.Text, ev.Alert.Kind, ts)
	} else {
		detail := recoveryText(ev.Alert)
		if ev.Alert.Since > 0 && ev.Alert.Cleared > ev.Alert.Since {
			detail += fmt.Sprintf(" (duration: %s)", formatShortDur(time.Duration(ev.Alert.Cleared-ev.Alert.Since)*time.Second))
		}
		msg = fmt.Sprintf("✅ Recovered — %s\n%s\nType: %s · %s", host, detail, ev.Alert.Kind, ts)
	}
	if len(msg) > wat.TelegramMaxText {
		msg = msg[:wat.TelegramMaxText-3] + "..."
	}
	return msg
}

func recoveryText(a alert) string {
	if a.Kind == "down" {
		if name, ok := strings.CutPrefix(a.Key, "down:"); ok && name != "" {
			return name + " is back up"
		}
	}
	if a.Kind == "kharej" {
		if host, ok := strings.CutPrefix(a.Key, "kharej:"); ok && host != "" {
			return host + " is reachable again"
		}
	}
	if a.Text != "" {
		return "Resolved: " + a.Text
	}
	return "Alert cleared (" + a.Key + ")"
}

func formatShortDur(d time.Duration) string {
	s := int64(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	if s < 3600 {
		m, r := s/60, s%60
		if r == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm %ds", m, r)
	}
	h, m := s/3600, (s%3600)/60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func (s *Server) snapshotTGConfig() tgConfigSnap {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return tgConfigSnap{
		Enabled: s.cfg.TGEnabled,
		Token:   s.cfg.TGBotToken,
		ChatID:  s.cfg.TGChatID,
		Exit:    s.cfg.TGExit,
		Title:   s.cfg.Title,
	}
}

// onAlertChange is wired into alerts.onChange so every panel alert transition triggers Telegram
// notifications when enabled.
func (s *Server) onAlertChange(ev alertEvent) {
	snap := s.snapshotTGConfig()
	if !snap.Enabled || snap.Token == "" || snap.ChatID == "" || s.tg == nil {
		return
	}
	host := s.hostCached(ev.Now).Name
	if host == "" {
		host = snap.Title
	}
	s.tg.handle(host, ev)
}

// sendTelegramWithSavedConfig delivers TEXT using a lock-safe snapshot of the saved panel.conf Telegram settings.
func (s *Server) sendTelegramWithSavedConfig(ctx context.Context, text string) (string, error) {
	snap := s.snapshotTGConfig()
	if !snap.Enabled || snap.Token == "" || snap.ChatID == "" {
		return "", errors.New("Telegram notifications are not configured")
	}
	return s.deliverTelegram(ctx, snap.Token, snap.ChatID, snap.Exit, text)
}

// callTelegramExit runs a single Scepter telegram.send attempt with a bounded per-attempt timeout so a
// hung Exit never blocks subsequent routes, Exits, or the direct HTTPS fallback.
func (s *Server) callTelegramExit(ctx context.Context, via, token, chatID, text string) (string, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, tgAttemptTimeout)
	defer cancel()
	type res struct {
		refused string
		err     error
	}
	ch := make(chan res, 1)
	go func() {
		_, refused, err := s.be.KharejCall(via, "telegram.send", map[string]any{
			"token":   token,
			"chat_id": chatID,
			"text":    text,
		})
		ch <- res{refused: refused, err: err}
	}()
	select {
	case r := <-ch:
		return r.refused, r.err
	case <-attemptCtx.Done():
		return "", attemptCtx.Err()
	}
}

// deliverTelegram implements Iran-aware delivery:
// 1. Unless exitPref == "direct", tries relaying over Scepter through live paired Exit servers
//    (preferring exitPref if set, iterating all routes in k.Via with active tunnels first).
// 2. Falls back to direct HTTPS POST to api.telegram.org if no paired Exit succeeds or none is available.
func (s *Server) deliverTelegram(ctx context.Context, token, chatID, exitPref, text string) (string, error) {
	if !wat.ValidTelegramToken(token) {
		return "", errors.New("invalid Telegram bot token format")
	}
	if !wat.ValidTelegramChatID(chatID) {
		return "", errors.New("invalid Telegram chat ID")
	}
	exitPref = strings.TrimSpace(exitPref)
	var relayErrs []string

	if exitPref != "direct" {
		activeTun := map[string]bool{}
		for _, t := range s.be.Tunnels() {
			if t.Active {
				activeTun[t.Name] = true
			}
		}
		exits := s.orderedTelegramExits(exitPref)
		for _, k := range exits {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			for _, via := range orderViaRoutes(k.Via, activeTun) {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				refused, err := s.callTelegramExit(ctx, via, token, chatID, text)
				if err == nil && refused == "" {
					return "exit:" + k.Host, nil
				}
				if err != nil {
					relayErrs = append(relayErrs, k.Host+"/"+via+": "+redactToken(err.Error(), token))
				} else {
					relayErrs = append(relayErrs, k.Host+"/"+via+": "+redactToken(refused, token))
				}
			}
		}
	}

	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err := tgDirectSend(ctx, token, chatID, text); err == nil {
		return "direct", nil
	} else {
		directErr := redactToken(err.Error(), token)
		if len(relayErrs) > 0 {
			return "", fmt.Errorf("exit relay failed (%s); direct fallback failed (%s)", strings.Join(relayErrs, "; "), directErr)
		}
		return "", errors.New(directErr)
	}
}

func orderViaRoutes(vias []string, active map[string]bool) []string {
	if len(vias) <= 1 || len(active) == 0 {
		return vias
	}
	var up, other []string
	for _, v := range vias {
		if active[v] {
			up = append(up, v)
		} else {
			other = append(other, v)
		}
	}
	return append(up, other...)
}

func (s *Server) orderedTelegramExits(preferred string) []Kharej {
	snap := s.kharejSnap()
	var pref, rest []Kharej
	for _, k := range snap {
		if !k.Online || len(k.Via) == 0 {
			continue
		}
		if preferred != "" && preferred != "auto" && k.Host == preferred {
			pref = append(pref, k)
		} else {
			rest = append(rest, k)
		}
	}
	return append(pref, rest...)
}

func redactToken(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "[redacted]")
}

func (s *Server) telegramSettingsView(snap tgConfigSnap) map[string]any {
	exits := []string{}
	for _, k := range s.kharejSnap() {
		if k.Host != "" {
			exits = append(exits, k.Host)
		}
	}
	return map[string]any{
		"enabled":      snap.Enabled,
		"has_token":    snap.Token != "",
		"token_masked": wat.MaskTelegramToken(snap.Token),
		"chat_id":      snap.ChatID,
		"exit":         snap.Exit,
		"exits":        exits,
		"digest_hour":  snap.DigestHour,
	}
}

// ValidTelegramExit validates the optional preferred Exit host or routing mode ("", "auto", "direct").
// Rejects control characters, whitespace, and path separators so panel.conf lines can never be injected.
func ValidTelegramExit(exit string) bool {
	if exit == "" || exit == "auto" || exit == "direct" {
		return true
	}
	if len(exit) > 128 {
		return false
	}
	for i := 0; i < len(exit); i++ {
		c := exit[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '\\' {
			return false
		}
	}
	return true
}

// apiSettingsTelegram updates Telegram notification settings in panel.conf (0600).
// Never returns the raw bot token.
func (s *Server) apiSettingsTelegram(c *call) {
	var in struct {
		Enabled    bool   `json:"enabled"`
		BotToken   string `json:"bot_token"`
		ClearToken bool   `json:"clear_token"`
		ChatID     string `json:"chat_id"`
		Exit       string `json:"exit"`
		DigestHour *int   `json:"digest_hour"`
	}
	if c.json(&in) != nil {
		c.fail(http.StatusBadRequest, "bad request")
		return
	}
	in.BotToken = strings.TrimSpace(in.BotToken)
	in.ChatID = strings.TrimSpace(in.ChatID)
	in.Exit = strings.TrimSpace(in.Exit)
	if in.Exit == "auto" {
		in.Exit = ""
	}
	if !ValidTelegramExit(in.Exit) {
		c.fail(http.StatusBadRequest, "Invalid exit server selection.")
		return
	}
	if in.BotToken != "" && !wat.ValidTelegramToken(in.BotToken) {
		c.fail(http.StatusBadRequest, "Bot token format is invalid. Copy the token from @BotFather (e.g. 123456789:ABCdef...).")
		return
	}
	if in.ChatID != "" && !wat.ValidTelegramChatID(in.ChatID) {
		c.fail(http.StatusBadRequest, "Chat ID must be a number (e.g. 123456789 or -1001234567890) or @channel.")
		return
	}
	if in.DigestHour != nil && (*in.DigestHour < -1 || *in.DigestHour > 23) {
		c.fail(http.StatusBadRequest, "Digest hour must be -1 (off) or 0 to 23.")
		return
	}

	s.cfgMu.Lock()
	nextToken := s.cfg.TGBotToken
	if in.ClearToken {
		nextToken = ""
	} else if in.BotToken != "" {
		nextToken = in.BotToken
	}
	nextEnabled := in.Enabled && !in.ClearToken
	if nextEnabled && (nextToken == "" || in.ChatID == "") {
		s.cfgMu.Unlock()
		c.fail(http.StatusBadRequest, "Enter both a bot token and a chat ID before turning Telegram notifications on.")
		return
	}
	oldEnabled, oldToken, oldChat, oldExit, oldDigest := s.cfg.TGEnabled, s.cfg.TGBotToken, s.cfg.TGChatID, s.cfg.TGExit, s.cfg.TGDigestHour
	s.cfg.TGEnabled = nextEnabled
	s.cfg.TGBotToken = nextToken
	s.cfg.TGChatID = in.ChatID
	s.cfg.TGExit = in.Exit
	if in.DigestHour != nil {
		s.cfg.TGDigestHour = *in.DigestHour
	}
	err := s.cfg.Save()
	if err != nil {
		s.cfg.TGEnabled, s.cfg.TGBotToken, s.cfg.TGChatID, s.cfg.TGExit, s.cfg.TGDigestHour = oldEnabled, oldToken, oldChat, oldExit, oldDigest
	}
	snap := tgConfigSnap{
		Enabled:    s.cfg.TGEnabled,
		Token:      s.cfg.TGBotToken,
		ChatID:     s.cfg.TGChatID,
		Exit:       s.cfg.TGExit,
		Title:      s.cfg.Title,
		DigestHour: s.cfg.TGDigestHour,
	}
	s.cfgMu.Unlock()

	s.audit(c, "telegram settings", "", errText(err))
	if err != nil {
		c.fail(http.StatusInternalServerError, err.Error())
		return
	}
	s.notifyOverview()
	c.ok(map[string]any{"ok": true, "telegram": s.telegramSettingsView(snap)})
}

// apiSettingsTelegramTest sends a test Telegram message and reports whether it succeeded and via which path.
func (s *Server) apiSettingsTelegramTest(c *call) {
	var in struct {
		BotToken string `json:"bot_token"`
		ChatID   string `json:"chat_id"`
		Exit     string `json:"exit"`
	}
	if c.json(&in) != nil {
		c.fail(http.StatusBadRequest, "bad request")
		return
	}
	snap := s.snapshotTGConfig()
	token := strings.TrimSpace(in.BotToken)
	if token == "" {
		token = snap.Token
	}
	chatID := strings.TrimSpace(in.ChatID)
	if chatID == "" {
		chatID = snap.ChatID
	}
	exitPref := strings.TrimSpace(in.Exit)
	if exitPref == "" {
		exitPref = snap.Exit
	}
	if !ValidTelegramExit(exitPref) {
		c.fail(http.StatusBadRequest, "Invalid exit server selection.")
		return
	}
	if token == "" || chatID == "" {
		c.fail(http.StatusBadRequest, "Configure a bot token and chat ID first.")
		return
	}
	if !wat.ValidTelegramToken(token) {
		c.fail(http.StatusBadRequest, "Bot token format is invalid.")
		return
	}
	if !wat.ValidTelegramChatID(chatID) {
		c.fail(http.StatusBadRequest, "Chat ID is invalid.")
		return
	}
	host := s.be.Host().Name
	if host == "" {
		host = snap.Title
	}
	text := fmt.Sprintf("🔔 Test alert — %s\nTelegram notifications are configured and working.\n%s",
		host, time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	ctx, cancel := context.WithTimeout(c.r.Context(), tgSendTimeout)
	defer cancel()
	via, err := s.deliverTelegram(ctx, token, chatID, exitPref, text)
	s.audit(c, "telegram test", via, errText(err))
	if err != nil {
		c.fail(http.StatusBadGateway, err.Error())
		return
	}
	c.ok(map[string]any{"ok": true, "via": via})
}
