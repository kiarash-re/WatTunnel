package mgr

import (
	"slices"
	"strings"
	"testing"
)

func TestPanelCmdOnFlags(t *testing.T) {
	const addr = "192.0.2.10:8443"
	const domain = "panel.example.com"
	for _, tc := range []struct {
		flags, domain string
		token         bool
		addr          string
	}{
		{"", "", false, ""},
		{"--domain Panel.Example.com", domain, false, ""},
		{"--entry-token", "", true, ""},
		{"--entry-token --domain " + domain + " --addr " + addr, domain, true, addr},
		{"--addr " + addr + " --entry-token --domain " + domain, domain, true, addr},
		{"--domain " + domain + " --addr=" + addr + " --entry-token", domain, true, addr},
	} {
		got, ok := parsePanelOn(strings.Fields(tc.flags))
		var wantArgs []string
		if tc.addr != "" {
			wantArgs = []string{"--addr", tc.addr}
		}
		if !ok || got.domain != tc.domain || got.entryToken != tc.token || !slices.Equal(got.tokenArgs, wantArgs) {
			t.Errorf("panel on %s: got %+v, ok=%t", tc.flags, got, ok)
		}
	}
}

func TestPanelCmdOnInvalidFlags(t *testing.T) {
	for _, flags := range []string{"--domain", "--domain --entry-token", "--entry-token --addr", "--addr 192.0.2.10:8443", "--entry-token --addr=", "--unknown"} {
		if rc := panelCmd(strings.Fields("on " + flags)); rc != 2 {
			t.Errorf("panel on %s: exit %d, want 2", flags, rc)
		}
	}
}
