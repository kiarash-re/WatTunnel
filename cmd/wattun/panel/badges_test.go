package panel

import (
	"encoding/json"
	"strings"
	"testing"
)

type bbrFakeBE struct {
	fakeBE
	bbr string
}

func (b bbrFakeBE) Host() Host {
	h := b.fakeBE.Host()
	h.BBR = b.bbr
	return h
}

func TestOverviewBBRAndTelegramStatusNoLeak(t *testing.T) {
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
	}
	setFakeKharej([]Kharej{{
		Host:   "198.51.100.10",
		Online: true,
		Via:    []string{"t1"},
		Res:    &Host{IP: "198.51.100.10", BBR: "bbrv3"},
	}})
	t.Cleanup(func() { setFakeKharej(nil) })

	s := New(cfg, bbrFakeBE{bbr: "bbrv3"}, t.TempDir())
	s.khMu.Lock()
	s.kh = s.be.Kharej()
	s.khMu.Unlock()
	ck := signIn(t, s, "")

	w := do(s, "GET", api+"overview", "", nil, ck)
	if w.Code != 200 {
		t.Fatalf("GET overview: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if strings.Contains(body, testTGToken) || strings.Contains(body, "-1001234567890") {
		t.Fatalf("GET overview leaked Telegram credentials: %s", body)
	}
	var ov struct {
		Host struct {
			BBR string `json:"bbr"`
		} `json:"host"`
		Kharej []struct {
			Res *struct {
				BBR string `json:"bbr"`
			} `json:"res"`
		} `json:"kharej"`
		TGOn bool `json:"tg_on"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Host.BBR != "bbrv3" {
		t.Fatalf("host.bbr = %q, want bbrv3", ov.Host.BBR)
	}
	if len(ov.Kharej) != 1 || ov.Kharej[0].Res == nil || ov.Kharej[0].Res.BBR != "bbrv3" {
		t.Fatalf("kharej[0].res.bbr mismatch: %+v", ov.Kharej)
	}
	if !ov.TGOn {
		t.Fatalf("tg_on = false, want true when Telegram is enabled and configured")
	}

	// When disabled (or missing credentials), tg_on must be omitted and bbr omitted when empty.
	s.cfgMu.Lock()
	s.cfg.TGEnabled = false
	s.cfgMu.Unlock()
	s.be = bbrFakeBE{bbr: ""}

	w2 := do(s, "GET", api+"overview", "", nil, ck)
	if w2.Code != 200 {
		t.Fatalf("GET overview (off): %d %s", w2.Code, w2.Body)
	}
	raw := map[string]any{}
	if err := json.Unmarshal(w2.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw["tg_on"]; exists {
		t.Fatalf("tg_on should be omitted when Telegram is off: %v", raw["tg_on"])
	}
	if hostMap, ok := raw["host"].(map[string]any); ok {
		if _, exists := hostMap["bbr"]; exists {
			t.Fatalf("host.bbr should be omitted when empty: %v", hostMap["bbr"])
		}
	}
}
