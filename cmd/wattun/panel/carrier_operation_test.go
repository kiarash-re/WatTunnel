package panel

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

type operationBE struct {
	*entryBE
	owner string
}

func (b operationBE) CarrierOperation(name string) map[string]any {
	return map[string]any{"locked": true, "id": b.owner, "kind": "auto-heal", "progress": "Testing TLS", "elapsed_s": 12, "cancellable": true, "cooldown_s": 900}
}
func (b operationBE) CancelCarrierOperation(name, id string) error {
	if id != b.owner {
		return fmt.Errorf("operation changed")
	}
	b.record("cancel " + name + " " + id)
	return nil
}
func (b operationBE) SetCarrierCooldown(name string, s int) error {
	b.record(fmt.Sprintf("cooldown %s %d", name, s))
	return nil
}

func TestCarrierOperationScope(t *testing.T) {
	primary, _ := newTestServer(t, "")
	peer, _ := newTestServer(t, "")
	here, there := operationBE{&entryBE{}, "primary-owner"}, operationBE{&entryBE{}, "peer-owner"}
	primary.be, peer.be = here, there
	claim := wat.PairingConfig{Ver: 1}
	claim.Caps, _ = wat.CapFromName("full")
	peer.entries.config = entryConfig{ID: RandToken(24), Incoming: claim.Line()}
	ts := httptest.NewTLSServer(peer)
	defer ts.Close()
	p := entryPeer{entryAddress: entryAddress{ID: peer.entries.config.ID, Address: strings.TrimPrefix(ts.URL, "https://"), Pin: entryPin(ts.Certificate())}, Label: "North", Claim: claim.Line()}
	primary.entries.config.Peers = []entryPeer{p}
	ck := signIn(t, primary, "")
	const path = api + "tunnels/t1/carrier-"
	if w := do(primary, "GET", path+"operation", "", xr); w.Code == 200 {
		t.Fatal("unauthenticated status")
	}
	if w := do(primary, "POST", path+"cancel", `{"id":"primary-owner"}`, nil, ck); w.Code == 200 {
		t.Fatal("missing CSRF header")
	}
	for _, tc := range []struct {
		id string
		be operationBE
	}{{"", here}, {p.ID, there}} {
		hdr := map[string]string{"X-Requested-With": "panel", "X-Entry": tc.id}
		w := do(primary, "GET", path+"operation", "", hdr, ck)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.be.owner) || !strings.Contains(w.Body.String(), "Testing TLS") {
			t.Fatal(w.Code, w.Body)
		}
		for _, a := range []struct {
			method, op, body string
			status           int
		}{
			{"POST", "cancel", `{}`, 400},
			{"POST", "cancel", `{"id":"old"}`, 409},
			{"POST", "cancel", fmt.Sprintf(`{"id":%q}`, tc.be.owner), 200},
			{"PUT", "cooldown", `{}`, 400},
			{"PUT", "cooldown", `{"seconds":-1}`, 400},
			{"PUT", "cooldown", `{"seconds":86401}`, 400},
			{"PUT", "cooldown", `{"seconds":0}`, 200},
			{"PUT", "cooldown", `{"seconds":86400}`, 200},
		} {
			if w := do(primary, a.method, path+a.op, a.body, hdr, ck); w.Code != a.status {
				t.Errorf("%s %s: %d %s", a.op, a.body, w.Code, w.Body)
			}
		}
	}
	for _, b := range []operationBE{here, there} {
		b.mu.Lock()
		got := strings.Join(b.calls, ",")
		b.mu.Unlock()
		if got != "cancel t1 "+b.owner+",cooldown t1 0,cooldown t1 86400" {
			t.Errorf("%s calls = %s", b.owner, got)
		}
	}
}
