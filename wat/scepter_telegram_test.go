package wat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testBotToken = "123456789:ABCdefGHIjklMNOpqrSTUvwxYZ0123456789"

func TestTelegramValidation(t *testing.T) {
	goodTokens := []string{
		testBotToken,
		"12345:abcdefghijklmnopqrst",
		"987654321012345:A-B_C-d_1234567890abcdef",
	}
	for _, tok := range goodTokens {
		if !ValidTelegramToken(tok) {
			t.Errorf("ValidTelegramToken(%q) = false, want true", tok)
		}
	}
	badTokens := []string{
		"",
		"not-a-token",
		"1234:abcdefghijklmnopqrst", // id too short
		"123456:short",              // secret too short
		"123456:abc/../../etc/passwd1234567890",
		"123456:abcdefghijklmnopqrst?foo=bar",
		"123456:abcdefghijklmnopqrst#frag",
		"123456:abcdefghijklmnopqrst@evil.com",
		"123456:abcdefghijklmnopqrst\r\nHost: evil",
		"abc12345:abcdefghijklmnopqrst",
	}
	for _, tok := range badTokens {
		if ValidTelegramToken(tok) {
			t.Errorf("ValidTelegramToken(%q) = true, want false", tok)
		}
	}

	goodChats := []string{"123456789", "-1001234567890", "@my_alerts_chan"}
	for _, c := range goodChats {
		if !ValidTelegramChatID(c) {
			t.Errorf("ValidTelegramChatID(%q) = false, want true", c)
		}
	}
	badChats := []string{"", "@abc", "@bad-chan", "123abc", "--123", "@bad/path", " 123"}
	for _, c := range badChats {
		if ValidTelegramChatID(c) {
			t.Errorf("ValidTelegramChatID(%q) = true, want false", c)
		}
	}

	if got := MaskTelegramToken(testBotToken); got != "123456789:****6789" {
		t.Errorf("MaskTelegramToken = %q, want 123456789:****6789", got)
	}
	if got := MaskTelegramToken(""); got != "" {
		t.Errorf("MaskTelegramToken(\"\") = %q, want empty", got)
	}
}

func TestScepterTelegramSend(t *testing.T) {
	var hits atomic.Int32
	var gotPath, gotChat, gotText string
	var gotNoPreview bool
	mode := "ok"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if mode == "redirect" {
			http.Redirect(w, r, "http://127.0.0.1:1/ssrf", http.StatusFound)
			return
		}
		gotPath = r.URL.Path
		var body struct {
			ChatID                string `json:"chat_id"`
			Text                  string `json:"text"`
			DisableWebPagePreview bool   `json:"disable_web_page_preview"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotChat, gotText, gotNoPreview = body.ChatID, body.Text, body.DisableWebPagePreview
		w.Header().Set("Content-Type", "application/json")
		if mode == "error" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Unauthorized: bad token ` + testBotToken + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer srv.Close()

	oldBase := telegramAPIBase
	telegramAPIBase = srv.URL
	defer func() { telegramAPIBase = oldBase }()

	ss, err := NewScepterState(&PairingConfig{Caps: CapManage}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000000, 0)
	ss.nowf = func() time.Time { return now }

	// 1. Capability check: CapTunnel and CapCreate must be denied.
	resp := ss.Handle(ScepterRequest{
		ID: "tg-cap", V: 1, Cmd: "telegram.send", TS: now.Unix(),
		Args: map[string]any{"token": testBotToken, "chat_id": "12345", "text": "hello"},
	}, CapTunnel|CapCreate)
	if resp.Code != CodeDenied {
		t.Fatalf("CapCreate code = %d, want CodeDenied", resp.Code)
	}
	if hits.Load() != 0 {
		t.Fatalf("denied request must not hit HTTP server")
	}

	// 2. Validation rejections must not hit HTTP server.
	badCases := []map[string]any{
		{"token": "bad/token", "chat_id": "12345", "text": "hi"},
		{"token": testBotToken, "chat_id": "bad chat", "text": "hi"},
		{"token": testBotToken, "chat_id": "12345", "text": "   "},
		{"token": testBotToken, "chat_id": "12345", "text": strings.Repeat("a", TelegramMaxText+1)},
	}
	for i, args := range badCases {
		r := ss.Handle(ScepterRequest{ID: "tg-bad-" + string(rune('a'+i)), V: 1, Cmd: "telegram.send", TS: now.Unix(), Args: args}, CapManage)
		if r.Code != CodeBadRequest {
			t.Errorf("bad case %d: code = %d, want CodeBadRequest", i, r.Code)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("bad requests hit HTTP server %d times", hits.Load())
	}

	// 3. Valid send succeeds and posts to /bot<token>/sendMessage.
	resp = ss.Handle(ScepterRequest{
		ID: "tg-ok", V: 1, Cmd: "telegram.send", TS: now.Unix(),
		Args: map[string]any{"token": testBotToken, "chat_id": "-1001234567890", "text": "Tunnel t1 is down"},
	}, CapManage)
	if resp.Code != CodeOK || resp.Params["sent"] != true {
		t.Fatalf("valid send: code=%d params=%v", resp.Code, resp.Params)
	}
	if gotPath != "/bot"+testBotToken+"/sendMessage" || gotChat != "-1001234567890" || gotText != "Tunnel t1 is down" || !gotNoPreview {
		t.Fatalf("unexpected HTTP payload: path=%q chat=%q text=%q noPreview=%v", gotPath, gotChat, gotText, gotNoPreview)
	}

	// 4. API error returns CodeInternal and redacts the bot token from error detail.
	mode = "error"
	resp = ss.Handle(ScepterRequest{
		ID: "tg-err", V: 1, Cmd: "telegram.send", TS: now.Unix(),
		Args: map[string]any{"token": testBotToken, "chat_id": "12345", "text": "hi"},
	}, CapManage)
	if resp.Code != CodeInternal {
		t.Fatalf("api error: code=%d, want CodeInternal", resp.Code)
	}
	detail, _ := resp.Params["detail"].(string)
	if strings.Contains(detail, testBotToken) {
		t.Fatalf("bot token leaked in error detail: %q", detail)
	}

	// 5. Redirects must never be followed (no SSRF via 302).
	mode = "redirect"
	resp = ss.Handle(ScepterRequest{
		ID: "tg-redir", V: 1, Cmd: "telegram.send", TS: now.Unix(),
		Args: map[string]any{"token": testBotToken, "chat_id": "12345", "text": "hi"},
	}, CapManage)
	if resp.Code != CodeInternal {
		t.Fatalf("redirect: code=%d, want CodeInternal", resp.Code)
	}

	// 6. Rate limiting kicks in after burst.
	mode = "ok"
	var limited bool
	for i := 0; i < 10; i++ {
		r := ss.Handle(ScepterRequest{
			ID: "tg-rl-" + string(rune('0'+i)), V: 1, Cmd: "telegram.send", TS: now.Unix(),
			Args: map[string]any{"token": testBotToken, "chat_id": "12345", "text": "burst"},
		}, CapManage)
		if r.Code == CodeRateLimited {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatalf("expected CodeRateLimited after burst")
	}
}
