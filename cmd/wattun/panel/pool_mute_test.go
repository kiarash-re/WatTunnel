package panel

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPoolMuteEndpoint(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	post := func(path string, mute bool) int {
		body, _ := json.Marshal(map[string]any{"path": path, "mute": mute})
		return do(s, "POST", api+"tunnels/t1/mute", string(body), xr, ck).Code
	}
	for _, path := range []string{"tls@192.0.2.1", "udp@2001:db8::1:down", "r:tcp@198.51.100.2:443", "tcp@192.0.2.1->198.51.100.2:8443", "tcp@2001:db8:1234:5678:9abc:def0:1234:5678->[2001:db8:1234:5678:9abc:def0:1234:5679]:443:up"} {
		for _, verb := range []string{"mute", "unmute"} {
			before := len(fakeCalls)
			if code := post(path, verb == "mute"); code != 200 || len(fakeCalls) != before+1 || fakeCalls[before] != "mgr "+verb+" t1 "+path {
				t.Errorf("%s %q returned %d, calls %v", verb, path, code, fakeCalls[before:])
			}
		}
	}
	before := len(fakeCalls)
	for _, path := range []string{"tcp@edge.example:443", "tcp@", "@host", "-flag@host", "tcp@host@host", "tcp@host;id", "tcp@host\n", "tcp@host --flag", "tcp@host,udp", "tcp@host:000001", "tcp@host:65536", "tcp@host:0", "tcp@[::1", "tcp@host:side", "tcp@x->host", "tcp@192.0.2.1->", "tcp@192.0.2.1->host->other", "tcp@" + strings.Repeat("x", 255), strings.Repeat("a", 65)} {
		if code := post(path, true); code != 400 {
			t.Errorf("%q returned %d", path, code)
		}
	}
	if w := do(s, "POST", api+"tunnels/t1/use", `{"labels":["tcp@192.0.2.1"]}`, xr, ck); w.Code != 400 {
		t.Errorf("use returned %d", w.Code)
	}
	if len(fakeCalls) != before {
		t.Errorf("invalid requests reached manager: %v", fakeCalls[before:])
	}
}
