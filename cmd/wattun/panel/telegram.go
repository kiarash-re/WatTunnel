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
	tgSendTimeout     = 12 * time.Second
)

// tgDirectSend is the direct Telegram Bot API sender; overridden in unit tests.
var tgDirectSend = wat.SendTelegramDirect

type alertEvent struct {
	Alert  alert
	Raised bool
	Now    time.Time
}

// telegramNotifier handles deduplication, cooldown rate-limiting, and non-blocking async delivery
// of panel alerts to Telegram.
type telegramNotifier struct {
	mu        sync.Mutex
	cooldown  time.Duration
	lastRaise map[string]time.Time
	lastClear map[string]time.Time
	notified  map[string]bool
	ch        chan string
	started   bool
	sendFn    func(ctx context.Context, text string) (string, error)
}

func newTelegramNotifier(sendFn func(ctx context.Context, text string) (string, error)) *telegramNotifier {
	return &telegramNotifier{
		cooldown:  tgDefaultCooldown,
		lastRaise: map[string]time.Time{},
		lastClear: map[string]time.Time{},
		notified:  map[string]bool{},
		ch:        make(chan string, tgQueueSize),
		sendFn:    sendFn,
	}
}

func (n *telegramNotifier) startLocked() {
	if n.started {
		return
	}
	n.started = true
	go func() {
		for msg := range n.ch {
			ctx, cancel := context.WithTimeout(context.Background(), tgSendTimeout)
			via, err := n.sendFn(ctx, msg)
			cancel()
			if err != nil {
				log.Printf("panel: telegram alert failed: %v", err)
			} else {
				log.Printf("panel: telegram alert sent (%s)", via)
			}
		}
	}()
}

// handle evaluates an alert transition against deduplication/cooldown state and enqueues a
// formatted Telegram message without blocking the caller. Returns true if a message was enqueued.
func (n *telegramNotifier) handle(host string, ev alertEvent) bool {
	msg, ok := n.prepare(host, ev)
	if !ok {
		return false
	}
	n.mu.Lock()
	n.startLocked()
	n.mu.Unlock()
	select {
	case n.ch <- msg:
		return true
	default:
		// Queue full: drop rather than stall the 1 s / 5 s panel sampler.
		return false
	}
}

// prepare applies per-key deduplication and cooldown rules and formats the message.
func (n *telegramNotifier) prepare(host string, ev alertEvent) (string, bool) {
	now := ev.Now
	if now.IsZero() {
		now = time.Now()
	}
	key := ev.Alert.Key
	n.mu.Lock()
	defer n.mu.Unlock()

	if ev.Raised {
		if last, ok := n.lastRaise[key]; ok && now.Sub(last) < n.cooldown {
			return "", false
		}
		n.lastRaise[key] = now
		n.notified[key] = true
		return formatTelegramAlert(host, ev), true
	}

	// Recovery notification: only for operational alerts that previously fired a raise notification.
	if !n.notified[key] {
		return "", false
	}
	n.notified[key] = false
	if !notifyRecoveryKind(ev.Alert.Kind) {
		return "", false
	}
	if last, ok := n.lastClear[key]; ok && now.Sub(last) < n.cooldown {
		return "", false
	}
	n.lastClear[key] = now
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

// onAlertChange is wired into alerts.onChange so every panel alert transition triggers Telegram
// notifications when enabled.
func (s *Server) onAlertChange(ev alertEvent) {
	cfg := s.conf()
	if !cfg.TGEnabled || cfg.TGBotToken == "" || cfg.TGChatID == "" || s.tg == nil {
		return
	}
	host := s.hostCached(ev.Now).Name
	if host == "" {
		host = cfg.Title
	}
	s.tg.handle(host, ev)
}

// sendTelegramWithSavedConfig delivers TEXT using the current saved panel.conf Telegram settings.
func (s *Server) sendTelegramWithSavedConfig(ctx context.Context, text string) (string, error) {
	cfg := s.conf()
	if !cfg.TGEnabled || cfg.TGBotToken == "" || cfg.TGChatID == "" {
		return "", errors.New("Telegram notifications are not configured")
	}
	return s.deliverTelegram(ctx, cfg.TGBotToken, cfg.TGChatID, cfg.TGExit, text)
}

// deliverTelegram implements Iran-aware delivery:
// 1. Unless exitPref == "direct", tries relaying over Scepter through a live paired Exit server
//    (preferring exitPref if set, then any other online paired Exit server).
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
		exits := s.orderedTelegramExits(exitPref)
		for _, k := range exits {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			via := k.Via[0]
			_, refused, err := s.be.KharejCall(via, "telegram.send", map[string]any{
				"token":   token,
				"chat_id": chatID,
				"text":    text,
			})
			if err == nil && refused == "" {
				return "exit:" + k.Host, nil
			}
			if err != nil {
				relayErrs = append(relayErrs, k.Host+": "+redactToken(err.Error(), token))
			} else {
				relayErrs = append(relayErrs, k.Host+": "+redactToken(refused, token))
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

func (s *Server) telegramSettingsView(cfg *Config) map[string]any {
	exits := []string{}
	for _, k := range s.kharejSnap() {
		if k.Host != "" {
			exits = append(exits, k.Host)
		}
	}
	return map[string]any{
		"enabled":      cfg.TGEnabled,
		"has_token":    cfg.TGBotToken != "",
		"token_masked": wat.MaskTelegramToken(cfg.TGBotToken),
		"chat_id":      cfg.TGChatID,
		"exit":         cfg.TGExit,
		"exits":        exits,
	}
}

func validTelegramExit(exit string) bool {
	if exit == "" || exit == "auto" || exit == "direct" {
		return true
	}
	return len(exit) <= 128 && !strings.ContainsAny(exit, " \t\r\n/\\")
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
	if !validTelegramExit(in.Exit) {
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
	oldEnabled, oldToken, oldChat, oldExit := s.cfg.TGEnabled, s.cfg.TGBotToken, s.cfg.TGChatID, s.cfg.TGExit
	s.cfg.TGEnabled = nextEnabled
	s.cfg.TGBotToken = nextToken
	s.cfg.TGChatID = in.ChatID
	s.cfg.TGExit = in.Exit
	err := s.cfg.Save()
	if err != nil {
		s.cfg.TGEnabled, s.cfg.TGBotToken, s.cfg.TGChatID, s.cfg.TGExit = oldEnabled, oldToken, oldChat, oldExit
	}
	view := s.telegramSettingsView(s.cfg)
	s.cfgMu.Unlock()

	s.audit(c, "telegram settings", "", errText(err))
	if err != nil {
		c.fail(http.StatusInternalServerError, err.Error())
		return
	}
	c.ok(map[string]any{"ok": true, "telegram": view})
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
	cfg := s.conf()
	token := strings.TrimSpace(in.BotToken)
	if token == "" {
		token = cfg.TGBotToken
	}
	chatID := strings.TrimSpace(in.ChatID)
	if chatID == "" {
		chatID = cfg.TGChatID
	}
	exitPref := strings.TrimSpace(in.Exit)
	if exitPref == "" {
		exitPref = cfg.TGExit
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
		host = cfg.Title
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
