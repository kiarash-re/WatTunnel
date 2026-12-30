package wat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// TelegramMaxText is the maximum message length accepted by Telegram's sendMessage API.
const TelegramMaxText = 4096

// telegramAPIBase is the fixed origin for Telegram Bot API calls. Never configurable from untrusted input;
// overridden only in unit tests.
var telegramAPIBase = "https://api.telegram.org"

// telegramHTTPClient is used for Bot API requests. Redirects are disabled so a compromised/MITM response can
// never redirect the request to an internal address.
var telegramHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ValidTelegramToken checks the canonical BotFather token format: "<bot_id>:<secret>".
// Strict character validation guarantees the token can never inject path segments, query parameters,
// or URL authority components into https://api.telegram.org/bot<token>/sendMessage.
func ValidTelegramToken(token string) bool {
	id, secret, ok := strings.Cut(token, ":")
	if !ok || len(id) < 5 || len(id) > 20 || len(secret) < 20 || len(secret) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	for i := 0; i < len(secret); i++ {
		c := secret[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ValidTelegramChatID validates a numeric chat/channel/group ID (e.g. "123456789", "-1001234567890")
// or a public channel handle ("@channel_name").
func ValidTelegramChatID(chatID string) bool {
	if chatID == "" || len(chatID) > 65 {
		return false
	}
	if chatID[0] == '@' {
		u := chatID[1:]
		if len(u) < 5 || len(u) > 64 {
			return false
		}
		for i := 0; i < len(u); i++ {
			c := u[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
				return false
			}
		}
		return true
	}
	digits := chatID
	if digits[0] == '-' {
		digits = digits[1:]
	}
	if len(digits) == 0 || len(digits) > 20 {
		return false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	return true
}

// MaskTelegramToken hides the secret half of a bot token for display in API responses and CLI output.
func MaskTelegramToken(token string) string {
	if token == "" {
		return ""
	}
	id, secret, ok := strings.Cut(token, ":")
	if !ok {
		return "****"
	}
	if len(secret) > 4 {
		return id + ":****" + secret[len(secret)-4:]
	}
	return id + ":****"
}

// SendTelegramDirect sends a single Telegram Bot API sendMessage request directly to api.telegram.org.
// Both the Exit server's Scepter relay (telegram.send) and the Entry server's direct fallback use this function.
func SendTelegramDirect(ctx context.Context, token, chatID, text string) error {
	if !ValidTelegramToken(token) {
		return errors.New("invalid Telegram bot token format")
	}
	if !ValidTelegramChatID(chatID) {
		return errors.New("invalid Telegram chat ID")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("empty Telegram message")
	}
	if len(text) > TelegramMaxText || utf8.RuneCountInString(text) > TelegramMaxText {
		return fmt.Errorf("Telegram message exceeds %d characters", TelegramMaxText)
	}
	payload, err := json.Marshal(struct {
		ChatID                string `json:"chat_id"`
		Text                  string `json:"text"`
		DisableWebPagePreview bool   `json:"disable_web_page_preview"`
	}{
		ChatID:                chatID,
		Text:                  text,
		DisableWebPagePreview: true,
	})
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(telegramAPIBase, "/") + "/bot" + token + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return sanitizeTelegramErr(err, token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := telegramHTTPClient.Do(req)
	if err != nil {
		return sanitizeTelegramErr(err, token)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var tgResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(body, &tgResp)
	if resp.StatusCode != http.StatusOK || !tgResp.OK {
		desc := strings.TrimSpace(tgResp.Description)
		if desc == "" {
			desc = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return errors.New("Telegram API error: " + strings.ReplaceAll(desc, token, "[redacted]"))
	}
	return nil
}

func sanitizeTelegramErr(err error, token string) error {
	if err == nil || token == "" {
		return err
	}
	s := err.Error()
	if strings.Contains(s, token) {
		return errors.New(strings.ReplaceAll(s, token, "[redacted]"))
	}
	return err
}

// cmdTelegramSend relays a strictly validated Telegram sendMessage call from an Iran Entry server
// through a paired Exit server (Kharej) over Scepter. Never acts as a general HTTP proxy.
func cmdTelegramSend(ss *ScepterState, req ScepterRequest) (map[string]any, int) {
	token, ok := argString(req.Args, "token")
	if !ok || !ValidTelegramToken(token) {
		return map[string]any{"detail": "invalid Telegram bot token"}, CodeBadRequest
	}
	chatID, ok := argString(req.Args, "chat_id")
	if !ok || !ValidTelegramChatID(chatID) {
		return map[string]any{"detail": "invalid Telegram chat ID"}, CodeBadRequest
	}
	text, ok := argString(req.Args, "text")
	if !ok || strings.TrimSpace(text) == "" || len(text) > TelegramMaxText || utf8.RuneCountInString(text) > TelegramMaxText {
		return map[string]any{"detail": "invalid Telegram message text"}, CodeBadRequest
	}
	if !ss.tgRate.allow(ss.nowf()) {
		return map[string]any{"detail": "telegram relay rate limit exceeded"}, CodeRateLimited
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := SendTelegramDirect(ctx, token, chatID, text); err != nil {
		return map[string]any{"detail": err.Error()}, CodeInternal
	}
	return map[string]any{"sent": true}, CodeOK
}
