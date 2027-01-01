package panel

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

func TestEntrySingleCompatibility(t *testing.T) {
	s, _ := newTestServer(t, "")
	w := httptest.NewRecorder()
	s.apiOverview(w)
	var got map[string]json.RawMessage
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 9 {
		t.Fatal(w.Body.String())
	}
	for _, k := range []string{"host", "tunnels", "kharej", "twofa", "watchdog", "alerts", "latest", "geo", "seq"} {
		if got[k] == nil {
			t.Fatal("missing", k)
		}
	}
	if s.entries.live() != nil {
		t.Fatal("unexpected peer stream")
	}
	if _, err := os.Stat(s.entries.file); !os.IsNotExist(err) {
		t.Fatal("entry file created before pairing")
	}
	ck := signIn(t, s, "")
	for _, path := range []string{"entries/add", "entries/token", "entries/revoke", "entries/missing/remove"} {
		if v := do(s, "POST", api+path, "{}", xr, ck); v.Code != 403 {
			t.Fatal(path, v.Code)
		}
	}
	if w := do(s, "POST", api+"entries/update-all", `{"password":"correct horse battery"}`, xr, ck); w.Code != 409 {
		t.Fatalf("fleet update without peers: %d", w.Code)
	}
	if w := do(s, "POST", api+"update-all", `{"password":"correct horse battery"}`, xr, ck); w.Code != 200 || !strings.Contains(w.Body.String(), `"job"`) {
		t.Fatalf("legacy update with reauthentication: %d %s", w.Code, w.Body)
	}
	if w := do(s, "GET", api+"tunnels/t1/logs", "", map[string]string{"X-Entry": "missing"}, ck); w.Code != 404 {
		t.Fatal("fell back to local tunnel")
	}
}

func TestEntryMergeExits(t *testing.T) {
	ips := []string{"203.0.113.1", "203.0.113.2"}
	exit := func(id, host string, seen int64, value float64) Kharej {
		return Kharej{Identity: id, Host: host, Online: true, Via: []string{"hidden", "same"}, Link: "hidden", Res: &Host{CPUPct: value}, Seen: seen}
	}
	a := exit("one", "alias.example.org", 10, 10)
	a.Res.IP = ips[0]
	b := exit("one", "other.example.org", 20, 70)
	c := exit("", ips[0], 30, 80)
	d := exit("two", ips[1], 11, 9)
	views := []entryView{
		{ID: "", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{a, d}}},
		{ID: "b", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{b}}},
		{ID: "c", Online: false, entrySnapshot: entrySnapshot{Kharej: []Kharej{c}}}}
	got := mergeExits(views)
	if len(got) != 2 || len(got[0].Routes) != 3 || len(got[1].Routes) != 1 || got[0].Res.CPUPct != 70 || got[1].Host != ips[1] {
		t.Fatalf("%+v", got)
	}
	for i, r := range got[0].Routes {
		if r.Entry != views[i].ID || !slices.Equal(r.Tunnels, []string{"same"}) || r.Online != views[i].Online {
			t.Fatalf("%+v", r)
		}
	}
	alias := exit("one", "second.example.org", 1, 3)
	alias.Via = append(alias.Via, "other")
	views[0].Kharej = append(views[0].Kharej, alias)
	views[2].Kharej[0].Host = "alias.example.org"
	if merged := mergeExits(views); len(merged) != 2 || len(merged[0].Routes) != 3 || !slices.Equal(merged[0].Routes[0].Tunnels, []string{"same", "other"}) {
		t.Fatalf("alias handling: %+v", merged)
	}
	for _, tc := range []struct {
		hostA, hostB, idA, idB string
		want                   int
	}{
		{"[2001:db8::1]:123", "2001:db8:0::1", "", "", 1},
		{"A.Example.org.", "a.example.org", "", "", 1},
		{ips[0], ips[0], "one", "two", 2},
		{ips[0], ips[1], "", "", 2},
		{"same", "same", "", "", 2},
		{"10.0.0.1", "10.0.0.1", "", "", 2},
	} {
		views[0].Kharej = []Kharej{exit(tc.idA, tc.hostA, 1, 1)}
		views[1].Kharej = []Kharej{exit(tc.idB, tc.hostB, 2, 2)}
		if n := len(mergeExits(views[:2])); n != tc.want {
			t.Errorf("%+v got %d", tc, n)
		}
	}
}

type entryBE struct {
	fakeBE
	mu    sync.Mutex
	calls []string
}

func (b *entryBE) record(v string)        { b.mu.Lock(); defer b.mu.Unlock(); b.calls = append(b.calls, v) }
func (b *entryBE) Unit(n, a string) error { b.record(a + " " + n); return nil }
func (b *entryBE) SetPorts(n string, p []string) error {
	b.record(n + " " + strings.Join(p, ","))
	return nil
}
func (b *entryBE) Logs(n string, count int) []string {
	return []string{fmt.Sprintf("peer %s %d", n, count)}
}
func (b *entryBE) ManagerArgv(args ...string) []string {
	b.record(args[0])
	return []string{os.Args[0], "-test.run=TestHelperNothing"}
}

func TestEntryTLSAndTunnelProxy(t *testing.T) {
	primary, config := newTestServer(t, "")
	peer, _ := newTestServer(t, "")
	be := &entryBE{}
	peer.be = be
	peer.kh = []Kharej{{Host: "203.0.113.77", Via: []string{"t1"}, Online: true}}
	primary.kh = peer.kh
	peer.sample(time.Now())
	peer.al.set("disk", "disk", "disk full", true, 0, time.Now())
	var mu sync.Mutex
	var last string
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "correct horse") || strings.Contains(string(b), "otp-secret") || r.Header.Get("Cookie") != "" {
			t.Error("forwarded local credentials")
		}
		mu.Lock()
		last = string(b)
		mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		peer.ServeHTTP(w, r)
	}))
	ts.TLS = &tls.Config{GetCertificate: peer.panelCertificate}
	ts.StartTLS()
	defer ts.Close()
	peer.certs.cert = &ts.TLS.Certificates[0]
	pc, sc := signIn(t, primary, ""), signIn(t, peer, "")
	const pass = `"password":"correct horse battery"`
	address := strings.TrimPrefix(ts.URL, "https://")
	v := do(peer, "POST", api+"entries/token", fmt.Sprintf(`{%s,"address":%q}`, pass, address), xr, sc)
	var token struct{ Token string }
	if json.Unmarshal(v.Body.Bytes(), &token) != nil || v.Code != 200 {
		t.Fatal(v.Code, v.Body)
	}
	inv, ok := parseInvite(token.Token)
	if !ok {
		t.Fatal("invalid invitation")
	}
	data, _ := base64.RawURLEncoding.DecodeString(inv.Ticket)
	if strings.Contains(string(data), "watp1:") {
		t.Fatal("cleartext credential")
	}
	bad := entryPeer{entryAddress: inv.entryAddress}
	bad.Pin = strings.Repeat("0", 64)
	if _, err := primary.entries.rpc(context.Background(), bad, "scepter.hello", map[string]any{"ticket": inv.Ticket}); err == nil {
		t.Fatal("accepted wrong TLS key")
	}
	add := fmt.Sprintf(`{%s,"label":"north","token":%q}`, pass, token.Token)
	if w := do(primary, "POST", api+"entries/add", add, xr, pc); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := do(primary, "POST", api+"entries/add", add, xr, pc); w.Code != 502 {
		t.Fatal("reused invitation", w.Code)
	}
	p, ok := primary.entries.peer(inv.ID)
	if !ok || p.Label != "north" {
		t.Fatal("not paired")
	}
	for _, s := range []*Server{primary, peer} {
		fi, err := os.Stat(s.entries.file)
		if err != nil || fi.Mode().Perm() != 0600 {
			t.Fatal("storage permissions", err)
		}
	}
	restored := New(config, fakeBE{}, primary.dataDir)
	restored.kh = primary.kh
	if got, ok := restored.entries.peer(p.ID); !ok || got != p {
		t.Fatal("pair lost on restart")
	}
	var reload entries
	reload.load(peer.dataDir)
	if reload.identity == nil || !slices.Equal(reload.identity.Certificate[0], peer.entries.identity.Certificate[0]) {
		t.Fatal("entry key lost on restart")
	}
	if reload.config.Incoming != p.Claim || reload.config.Invite != nil {
		t.Fatal("claim not persisted")
	}
	restored.refreshEntry(p, true)
	w := do(restored, "GET", api+"overview", "", nil, pc)
	var o panelOverview
	if json.Unmarshal(w.Body.Bytes(), &o) != nil || len(o.Entries) != 2 || !o.Entries[1].Online || len(o.Entries[1].Watchdog) != 1 || len(o.Entries[1].Alerts) != 1 || len(o.Exits) != 1 || len(o.Exits[0].Routes) != 2 {
		t.Fatal(w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "watp1:") || strings.Contains(w.Body.String(), inv.Ticket) {
		t.Fatal("leaked secret in overview")
	}
	rows := restored.entries.live()[p.ID]
	if len(rows) != 1 || rows[0].Name != "t1" || !rows[0].Alive {
		t.Fatalf("bad live rows %+v", rows)
	}
	ch := restored.hub.sub()
	defer restored.hub.unsub(ch)
	restored.publishLive(time.Now(), []*liveRow{{Name: "t1", Down: 99}})
	var frame struct {
		Tunnels []liveRow
		Entries map[string][]liveRow
	}
	if json.Unmarshal(<-ch, &frame) != nil || len(frame.Tunnels) != 1 || frame.Tunnels[0].Down != 99 || len(frame.Entries[p.ID]) != 1 {
		t.Fatal("bad SSE", frame)
	}
	hdr := map[string]string{"X-Requested-With": "panel", "X-Entry": p.ID}
	call := func(method, path, body string, status int) string {
		t.Helper()
		w := do(restored, method, api+path, body, hdr, pc)
		if w.Code != status {
			t.Fatalf("%s got %d want %d %s", path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	if got := call("GET", "tunnels/t1/logs?n=12", "", 200); !strings.Contains(got, "peer t1 12") {
		t.Fatal(got)
	}
	if got := call("POST", "ipv6/test", `{"target":"2001:db8::f"}`, 200); !strings.Contains(got, `"best":"2001:db8::2"`) {
		t.Fatal(got)
	}
	call("GET", "tunnels/unknown/logs", "", 404)
	call("GET", "settings", "", 404)
	call("POST", "entries/revoke", `{`+pass+`}`, 404)
	call("POST", "tunnels/t1/delete", "{}", 403)
	call("GET", "tunnels/t1/settings", "", 200)
	call("PUT", "tunnels/t1/ports", `{"ports":["8443"],"password":"correct horse battery"}`, 200)
	for _, verb := range []string{"start", "stop", "restart"} {
		call("POST", "tunnels/t1/"+verb, `{"confirm":"t1"}`, 200)
	}
	for _, item := range [][2]string{
		{"new", `{"where":"here","name":"new1","token":"wat1:abc","map":"443"}`},
		{"tunnels/t1/speedtest", `{}`},
		{"tunnels/t1/delete", `{` + pass + `,"Code":"otp-secret","confirm":"t1"}`},
	} {
		var j struct{ Job string }
		result := call("POST", item[0], item[1], 200)
		if json.Unmarshal([]byte(result), &j) != nil || j.Job == "" {
			t.Fatal(result)
		}
		call("GET", "jobs/"+j.Job, "", 200)
	}
	be.mu.Lock()
	calls := slices.Clone(be.calls)
	be.mu.Unlock()
	if !slices.Equal(calls, []string{"t1 8443", "start t1", "stop t1", "restart t1", "iran", "delete"}) {
		t.Fatal(calls)
	}
	mu.Lock()
	raw := []byte(last)
	mu.Unlock()
	var req wat.ScepterRequest
	if json.Unmarshal(raw, &req) != nil {
		t.Fatal("bad envelope")
	}
	pair, _ := wat.ParsePairingLine(p.Claim)
	replay := httptest.NewRequest("POST", "https://"+p.Address+"/"+p.ID+"/", strings.NewReader(string(raw)))
	replay.Header.Set("Authorization", "Bearer "+entryProof(pair, raw))
	rec := httptest.NewRecorder()
	peer.ServeHTTP(rec, replay)
	if rec.Code != 404 {
		t.Fatal("accepted replay")
	}
	if _, err := restored.entries.rpc(context.Background(), p, "entry.call", map[string]any{"method": "GET", "path": "settings"}); err == nil {
		t.Fatal("peer accepted forbidden command")
	}
	if v := do(peer, "POST", api+"entries/revoke", `{`+pass+`}`, xr, sc); v.Code != 200 {
		t.Fatal(v.Body)
	}
	call("GET", "tunnels/t1/logs", "", 502)
	restored.refreshEntry(p, true)
	if len(restored.entries.live()) != 0 {
		t.Fatal("stale live rates")
	}
	if v := do(restored, "POST", api+"entries/"+p.ID+"/remove", `{`+pass+`}`, xr, pc); v.Code != 200 {
		t.Fatal(v.Body)
	}
	call("POST", "tunnels/t1/restart", "{}", 404)
	again := New(config, fakeBE{}, primary.dataDir)
	if _, ok := again.entries.peer(p.ID); ok {
		t.Fatal("removed pairing revived")
	}
	audit, _ := os.ReadFile(filepath.Join(primary.dataDir, "audit.jsonl"))
	if strings.Contains(string(audit), "wate1:") || strings.Contains(string(audit), "watp1:") {
		t.Fatal("credential in audit")
	}
}

func TestEntryInvitationValidation(t *testing.T) {
	for _, tok := range []string{"", "wat1:token", "wate1:", "wate1:" + strings.Repeat("A", 2049)} {
		if _, ok := parseInvite(tok); ok {
			t.Fatal("invalid invitation accepted")
		}
	}
	s, _ := newTestServer(t, "")
	ts := httptest.NewTLSServer(s)
	defer ts.Close()
	s.certs.cert = &ts.TLS.Certificates[0]
	ck := signIn(t, s, "")
	w := do(s, "POST", api+"entries/token", `{"address":"[2001:db8::1]:8443","password":"correct horse battery"}`, xr, ck)
	var j struct{ Token string }
	if json.Unmarshal(w.Body.Bytes(), &j) != nil {
		t.Fatal(w.Body)
	}
	inv, ok := parseInvite(j.Token)
	if !ok {
		t.Fatal(w.Body)
	}
	if r := do(s, "POST", api+"entries/add", fmt.Sprintf(`{"password":"correct horse battery","label":"self","token":%q}`, j.Token), xr, ck); r.Code != 409 {
		t.Fatal("self pairing", r.Code)
	}
	for _, addr := range []string{"127.0.0.1:0", "127.0.0.1:8443/other", "[fe80::1%eth0]:443", "invalid.example:443", "0.0.0.0:443"} {
		bad := inv
		bad.Address = addr
		raw, _ := json.Marshal(bad)
		if _, ok := parseInvite("wate1:" + base64.RawURLEncoding.EncodeToString(raw)); ok {
			t.Error("accepted address", addr)
		}
	}
	e := &s.entries
	e.mu.Lock()
	defer e.mu.Unlock()
	b, _ := base64.RawURLEncoding.DecodeString(inv.Ticket)
	b[len(b)-1] ^= 1
	if _, ok := e.claim(base64.RawURLEncoding.EncodeToString(b)); ok {
		t.Fatal("modified ticket accepted")
	}
	e.config.Until = time.Now().Add(-time.Minute).Unix()
	if _, ok := e.claim(inv.Ticket); ok {
		t.Fatal("expired ticket accepted")
	}
}

func TestEntryRequestAuthentication(t *testing.T) {
	p := &wat.PairingConfig{Ver: 1}
	p.Caps, _ = wat.CapFromName("full")
	var e entries
	e.load(t.TempDir())
	e.config = entryConfig{ID: "test", Incoming: p.Line()}
	r := httptest.NewRequest("POST", "https://example.org/test/", nil)
	q := wat.ScepterRequest{V: 1, ID: RandToken(18), TS: time.Now().Unix(), TTL: 60, Cmd: "entry.live"}
	raw, _ := json.Marshal(q)
	if _, ok := e.authorize(r, raw, q); ok {
		t.Fatal("missing proof accepted")
	}
	r.Header.Set("Authorization", "Bearer "+entryProof(p, raw))
	if _, ok := e.authorize(r, append(raw, ' '), q); ok {
		t.Fatal("changed payload accepted")
	}
	if _, ok := e.authorize(r, raw, q); !ok {
		t.Fatal("fresh proof refused")
	}
	if _, ok := e.authorize(r, raw, q); ok {
		t.Fatal("replay accepted")
	}
	q.ID = RandToken(18)
	q.TS -= 121
	raw, _ = json.Marshal(q)
	r.Header.Set("Authorization", "Bearer "+entryProof(p, raw))
	if _, ok := e.authorize(r, raw, q); ok {
		t.Fatal("expired proof accepted")
	}
}

func TestMergeExitsEdgeCases(t *testing.T) {
	if got := exitAddress("exit.example.com:8443"); got != "exit.example.com" {
		t.Fatalf("exitAddress domain:port = %q, want exit.example.com", got)
	}
	if !entryRoute("schedule") || !entryRoute("audit") {
		t.Fatal("schedule and audit must be allowed in entryRoute")
	}
	// 1. Same domain without Identity: primary online (has Res.IP) + peer offline (domain only) -> 1 card
	exits := mergeExits([]entryView{
		{ID: "local", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{
			{Host: "exit.example.com", Online: true, Seen: 100, Via: []string{"t1"}, Res: &Host{IP: "203.0.113.10"}},
		}}},
		{ID: "peer-1", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{
			{Host: "exit.example.com", Online: false, Via: []string{"t2"}},
		}}},
	})
	if len(exits) != 1 || len(exits[0].Routes) != 2 {
		t.Fatalf("domain online+offline split: got %d exits (%+v)", len(exits), exits)
	}
	// 2. Dual-stack IPv4+IPv6 without Identity -> 1 card
	exits = mergeExits([]entryView{
		{ID: "local", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{
			{Host: "203.0.113.10", Online: true, Seen: 100, Via: []string{"t1"}, Res: &Host{IP: "203.0.113.10", IP6: "2001:db8::10"}},
		}}},
		{ID: "peer-1", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{
			{Host: "2001:db8::10", Online: false, Via: []string{"t2"}},
		}}},
	})
	if len(exits) != 1 || len(exits[0].Routes) != 2 {
		t.Fatalf("dual-stack v4+v6 split: got %d exits (%+v)", len(exits), exits)
	}
	// 3. Cloned VPS images sharing identical /etc/machine-id but different public IPv4 -> 2 separate cards
	exits = mergeExits([]entryView{
		{ID: "local", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{
			{Identity: "cloned-id", Host: "198.51.100.1", Online: true, Seen: 100, Via: []string{"t1"}, Res: &Host{IP: "198.51.100.1"}},
		}}},
		{ID: "peer-1", Online: true, entrySnapshot: entrySnapshot{Kharej: []Kharej{
			{Identity: "cloned-id", Host: "203.0.113.2", Online: true, Seen: 100, Via: []string{"t2"}, Res: &Host{IP: "203.0.113.2"}},
		}}},
	})
	if len(exits) != 2 {
		t.Fatalf("cloned machine-id merged distinct exits: got %d exits (%+v)", len(exits), exits)
	}
}

func TestMakeEntryTokenAndHotReload(t *testing.T) {
	dir := t.TempDir()
	var e entries
	e.load(dir)
	tok, err := MakeEntryToken(dir, "203.0.113.55:8443")
	if err != nil {
		t.Fatalf("MakeEntryToken: %v", err)
	}
	inv, ok := parseInvite(tok)
	if !ok || inv.Address != "203.0.113.55:8443" {
		t.Fatalf("invalid CLI token %q", tok)
	}
	// Running panel reloads entries.json & entry.crt on disk without restart
	e.mu.Lock()
	e.reloadIfChanged()
	id, hasCert := e.config.ID, e.identity != nil
	claim, claimed := e.claim(inv.Ticket)
	e.mu.Unlock()
	if id != inv.ID || !hasCert || !claimed || claim == "" {
		t.Fatalf("hot reload failed: id=%q want=%q cert=%v claimed=%v", id, inv.ID, hasCert, claimed)
	}
}

func TestEntryUpdateRoutes(t *testing.T) {
	for _, path := range []string{"update", "update-check", "server-tool", "backups", "backups/*/download", "backups/*/delete"} {
		if !entryRoute(path) {
			t.Errorf("missing delegated %s", path)
		}
	}
	for _, path := range []string{"update-all", "entries/update-all", "entries/update-check", "rollback", "restore", "restore/preview"} {
		if entryRoute(path) {
			t.Errorf("unexpected delegation of %s", path)
		}
	}
}

type fleetBE struct {
	fakeBE
	name, version string
	downVia       string
	log           *entryBE
}

func (b fleetBE) Host() Host { return Host{Name: b.name, Version: b.version} }
func (b fleetBE) ManagerArgv(args ...string) []string {
	b.log.record(b.name + " " + strings.Join(args, " "))
	return []string{os.Args[0], "-test.run=TestHelperNothing"}
}
func (b fleetBE) KharejCall(via, cmd string, _ map[string]any) (map[string]any, string, error) {
	b.log.record(b.name + " " + via + " " + cmd)
	if via == b.downVia {
		return nil, "", wat.ErrScepterNoHello
	}
	if cmd == "update.status" {
		b.log.mu.Lock()
		started := slices.Contains(b.log.calls, b.name+" "+via+" update.run")
		b.log.mu.Unlock()
		if !started {
			return map[string]any{"ver": "9.0.1"}, "", nil
		}
		return map[string]any{"ver": "10.0.0", "update": map[string]any{"phase": "applied", "run": "new"}}, "", nil
	}
	return map[string]any{"to": "latest", "run": "new"}, "", nil
}

func TestFleetUpdateOrder(t *testing.T) {
	t.Run("preferred route", func(t *testing.T) { testFleetUpdateOrder(t, "") })
	t.Run("pairing hello failed", func(t *testing.T) { testFleetUpdateOrder(t, "a") })
}
func testFleetUpdateOrder(t *testing.T, down string) {
	oldInit, oldPoll, oldMax := updateWaitInitial, updateWaitPoll, updateWaitMax
	updateWaitInitial, updateWaitPoll, updateWaitMax = 0, time.Millisecond, time.Second
	defer func() { updateWaitInitial, updateWaitPoll, updateWaitMax = oldInit, oldPoll, oldMax }()
	log := &entryBE{}
	s, _ := newTestServer(t, "")
	peer, _ := newTestServer(t, "")
	s.be = fleetBE{name: "primary", version: "v9.9.9", log: log, downVia: down}
	peer.be = fleetBE{name: "peer", version: "9.9.8", log: log}
	exit := func(host, id, link, version, caps string) Kharej {
		return Kharej{Host: host, Identity: id, Online: true, Link: link, Via: []string{link}, Version: version, Caps: caps}
	}
	s.kh = []Kharej{
		exit("a.example.org", "shared", "a", "9.0.1", "full"),
		exit("b.example.org", "other", "b", "9.9.1", "manage"),
		exit("c.example.org", "current", "c", "10.0.0", "full"),
		exit("d.example.org", "limited", "d", "9.9.1", "manage"),
	}
	peer.kh = []Kharej{
		exit("alias.example.org", "shared", "alias", "9.0.1", "full"),
		exit("other.example.org", "other", "remote", "9.9.1", "full"),
		exit("stale.example.org", "current", "stale", "8.0.0", "full"),
	}
	// Real pinned HTTPS and Scepter proof, mocked update commands.
	claim := wat.PairingConfig{Ver: 1}
	claim.Caps, _ = wat.CapFromName("full")
	peer.entries.config = entryConfig{ID: RandToken(24), Incoming: claim.Line()}
	ts := httptest.NewTLSServer(peer)
	defer ts.Close()
	p := entryPeer{entryAddress: entryAddress{ID: peer.entries.config.ID, Address: strings.TrimPrefix(ts.URL, "https://"), Pin: entryPin(ts.Certificate())}, Label: "North", Claim: claim.Line()}
	s.entries.config.Peers = []entryPeer{p, {entryAddress: entryAddress{ID: "offline"}, Label: "Offline"}}
	s.entries.cache["offline"] = entryCache{snapshot: entrySnapshot{Host: Host{Version: "1.0.0"}, Latest: "11.0.0"}}
	s.refreshEntry(p, true)
	if !s.entries.cache[p.ID].online {
		t.Fatal("could not read peer snapshot")
	}
	ck := signIn(t, s, "")
	if w := do(s, "POST", api+"entries/update-check", "{}", xr, ck); w.Code != 200 || !strings.Contains(w.Body.String(), `"latest":"10.0.0"`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := do(s, "POST", api+"entries/update-all", "{}", xr, ck); w.Code != 403 {
		t.Fatal("fleet update without reauthentication", w.Code)
	}
	w := do(s, "POST", api+"entries/update-all", `{"password":"correct horse battery"}`, xr, ck)
	var res struct{ Job string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Job == "" {
		t.Fatal(w.Code, w.Body)
	}
	for end := time.Now().Add(5 * time.Second); s.jobs.isRunning(res.Job) && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	job, _ := s.jobs.get(res.Job)
	log.mu.Lock()
	defer log.mu.Unlock()
	want := []string{"primary a update.status", "primary a update.run", "peer remote update.run", "primary a update.status", "peer remote update.status", "peer update", "primary update"}
	if down != "" {
		want = []string{"primary a update.status", "peer alias update.status", "peer alias update.run", "peer remote update.run", "peer alias update.status", "peer remote update.status", "peer update", "primary update"}
	}
	if job.State != "done" || !slices.Equal(log.calls, want) || strings.Contains(strings.Join(job.Log, " "), "Offline") {
		t.Fatalf("got %v, want %v, job %+v", log.calls, want, job)
	}
}

func TestFleetSkipsCurrentEntries(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.be = fleetBE{name: "primary", version: "10.0.0", log: &entryBE{}}
	views := []entryView{
		{Label: "Primary", Online: true, entrySnapshot: entrySnapshot{Host: Host{Version: "10.0.0"}}},
		{ID: "peer", Label: "Peer", Online: true, entrySnapshot: entrySnapshot{Host: Host{Version: "v10.0.0"}}},
		{ID: "away", Label: "Away", entrySnapshot: entrySnapshot{Host: Host{Version: "9.0.0"}}},
	}
	var lines []string
	err := s.updateFleet(views, "owner", func(f string, args ...any) { lines = append(lines, fmt.Sprintf(f, args...)) })
	if err != nil || len(s.jobs.list()) != 0 {
		t.Fatalf("unexpected update: %v %v", err, lines)
	}
	// A pairing removed during the Exit phase must not become a silent success.
	views[1].Host.Version = "9.0.0"
	if err := s.updateFleet(views, "owner", func(string, ...any) {}); err == nil {
		t.Fatal("missing peer reported a successful update")
	}
}

func TestEntryRename(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	rename := func(kind, id, label string, want int) {
		t.Helper()
		before := s.ovSeq.Load()
		body, err := json.Marshal(map[string]string{"kind": kind, "id": id, "label": label})
		if err != nil {
			t.Fatal(err)
		}
		w := do(s, "POST", api+"entries/rename", string(body), xr, ck)
		if w.Code != want {
			t.Fatalf("rename %s %q to %q: got %d %s, want %d", kind, id, label, w.Code, w.Body, want)
		}
		if (s.ovSeq.Load() > before) != (want == 200) {
			t.Fatal("overview should refresh only on success")
		}
	}
	overview := func() panelOverview {
		t.Helper()
		w := do(s, "GET", api+"overview", "", nil, ck)
		var o panelOverview
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &o) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return o
	}
	const host = "exit.example.org"
	s.kh = []Kharej{{Host: host, Identity: "machine", Online: true, Seen: 1, Res: &Host{IP: "203.0.113.4"}}}
	rename("other", host, "Paris", 400)
	rename("exit", "", "Paris", 400)
	rename("entry", "unknown", "Paris", 404)
	rename("entry", "", strings.Repeat("ب", 49), 400)
	rename("exit", host, "line\nbreak", 400)
	rename("entry", "", "tab\t", 400)
	rename("exit", host, "bad\u0085name", 400)
	for _, body := range []string{`{"kind":"entry","label":"A"}`, `{"kind":"entry","id":""}`, `{"kind":"exit","id":"a","label":null}`} {
		if w := do(s, "POST", api+"entries/rename", body, xr, ck); w.Code != 400 {
			t.Fatalf("invalid body %s: %d", body, w.Code)
		}
	}
	if _, err := os.Stat(s.entries.file); !os.IsNotExist(err) {
		t.Fatal("invalid rename created entries.json")
	}

	rename("exit", host, "  Paris  ", 200)
	if o := overview(); o.ExitLabels[host] != "Paris" || o.Exits != nil || o.Entries != nil {
		t.Fatalf("single entry: %+v", o)
	}
	if fi, err := os.Stat(s.entries.file); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("label storage permissions", err)
	}
	rename("exit", host, " ", 200)
	if o := overview(); o.ExitLabels != nil {
		t.Fatal("exit label not cleared", o.ExitLabels)
	}
	rename("entry", "", "  Central  ", 200)
	if o := overview(); o.Label != "Central" || o.Entries != nil {
		t.Fatal("single primary label", o.Label)
	}

	p := entryPeer{entryAddress: entryAddress{ID: "north"}, Label: "North", Claim: "pairing"}
	s.entries.config.Peers = []entryPeer{p, {entryAddress: entryAddress{ID: "south"}, Label: "South"}}
	const alias = "other.example.org"
	s.entries.cache[p.ID] = entryCache{online: true, snapshot: entrySnapshot{Kharej: []Kharej{
		{Host: alias, Identity: "machine", Online: true, Seen: 2, Res: &Host{IP6: "2001:db8::4"}},
	}}}
	rename("entry", p.ID, " ", 400)
	for _, label := range []string{"south", "CENTRAL", "Primary"} {
		rename("entry", p.ID, label, 409)
	}
	rename("entry", "", "nOrth", 409)
	long := strings.Repeat("ب", 48)
	rename("entry", p.ID, long, 200)
	if !s.entries.paired(p) {
		t.Fatal("rename invalidated an in-progress peer poll")
	}
	if o := overview(); len(o.Entries) != 3 || o.Entries[0].Label != "Central" || o.Entries[1].Label != long || !o.Entries[1].Online {
		t.Fatalf("entry names or status: %+v", o.Entries)
	}
	rename("exit", host, "West coast", 200)
	var restored entries
	restored.load(s.dataDir)
	if restored.err != nil || restored.primaryLabel() != "Central" || restored.config.ExitLabels[host] != "West coast" {
		t.Fatal("names lost on restart", restored.err)
	}
	if got, ok := restored.peer(p.ID); !ok || got.Label != long || got.Claim != p.Claim {
		t.Fatal("peer rename did not preserve pairing")
	}
	for _, key := range []string{host, "machine", "203.0.113.4", "2001:db8::4"} {
		rename("exit", key, "West", 200)
		o := overview()
		if len(o.Exits) != 1 || o.Exits[0].Host != alias || o.Exits[0].Label != "West" || o.ExitLabels[alias] != "West" || o.ExitLabels[host] != "West" {
			t.Fatalf("shared name via %s: %+v %+v", key, o.Exits, o.ExitLabels)
		}
		rename("exit", alias, "", 200)
		if o := overview(); o.ExitLabels != nil || len(o.Exits) != 1 || o.Exits[0].Label != "" {
			t.Fatalf("reset via freshest host: %+v %+v", o.Exits, o.ExitLabels)
		}
	}
	rename("entry", "", "", 200)
	if o := overview(); o.Label != "" || o.Entries[0].Label != "Primary" {
		t.Fatal("primary reset failed")
	}

	rename("exit", host, "Existing", 200)
	s.entries.file = filepath.Join(s.dataDir, "missing", "entries.json")
	rename("exit", host, "Lost", 500)
	rename("entry", p.ID, "Lost", 500)
	if o := overview(); o.ExitLabels[host] != "Existing" || o.Entries[1].Label != long {
		t.Fatal("failed save changed the live names")
	}
}

// Exercise the real RPC envelope with a deterministic change during a request.
type entryTransport func(string) map[string]any

func (f entryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	var q wat.ScepterRequest
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		return nil, err
	}
	w := httptest.NewRecorder()
	writeJSON(w, 200, wat.ScepterResponse{ID: q.ID, Code: wat.CodeOK, Params: f(q.Cmd)})
	return w.Result(), nil
}

func TestEntryReloadDuringAdd(t *testing.T) {
	s := New(&Config{}, fakeBE{}, t.TempDir())
	e := &s.entries
	inv := entryInvite{entryAddress: entryAddress{ID: RandToken(24), Address: "203.0.113.1:443", Pin: strings.Repeat("a", 64)}, Ticket: "test"}
	raw, _ := json.Marshal(inv)
	body, _ := json.Marshal(map[string]string{"label": "north", "token": "wate1:" + base64.RawURLEncoding.EncodeToString(raw)})
	add := func() int {
		w := httptest.NewRecorder()
		s.apiEntryAdd(&call{w: w, r: httptest.NewRequest("POST", "/", nil), body: body})
		return w.Code
	}
	other := entryPeer{entryAddress: entryAddress{ID: "other"}, Label: "south"}
	old := entryPeer{entryAddress: entryAddress{ID: inv.ID}, Label: "old"}
	// A disk edit before admission must be seen before spending the ticket.
	writeEntryConfig(t, e.file, entryConfig{Label: "north"}, 1)
	if code := add(); code != 409 {
		t.Fatalf("missed name collision on disk: %d", code)
	}
	writeEntryConfig(t, e.file, entryConfig{Peers: []entryPeer{other, old}}, 2)
	pair := wat.PairingConfig{Ver: 1, Caps: wat.CapFull}
	e.clients[inv.entryAddress] = &http.Client{Transport: entryTransport(func(cmd string) map[string]any {
		if cmd == "scepter.hello" {
			// The invited peer moved to index zero while mu was released.
			writeEntryConfig(t, e.file, entryConfig{Label: "edited", Peers: []entryPeer{old, other}}, 3)
			return map[string]any{"claim": pair.Line()}
		}
		return nil
	})}
	if code := add(); code != 200 {
		t.Fatalf("pairing: %d", code)
	}
	var saved entries
	saved.load(s.dataDir)
	peers := saved.config.Peers
	if saved.config.Label != "edited" || len(peers) != 2 || peers[0].ID != inv.ID || peers[0].Claim != pair.Line() || peers[1] != other {
		t.Fatal("pairing overwrote a concurrent edit or updated the wrong peer")
	}
}

// Advance the timestamp explicitly even on filesystems with coarse mtimes.
func writeEntryConfig(t *testing.T, path string, cfg entryConfig, revision int) {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(time.Duration(revision) * time.Hour)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestEntryReloadBeforeRemoveAndRevoke(t *testing.T) {
	s := New(&Config{}, fakeBE{}, t.TempDir())
	e := &s.entries
	peer := entryPeer{entryAddress: entryAddress{ID: "other"}}
	writeEntryConfig(t, e.file, entryConfig{Label: "first", Incoming: "claim", Peers: []entryPeer{peer}}, 1)
	w := httptest.NewRecorder()
	s.apiEntryRemove(&call{w: w, arg: []string{peer.ID}})
	if w.Code != 200 || len(e.config.Peers) != 0 || e.config.Incoming != "claim" || e.config.Label != "first" {
		t.Fatalf("remove missed the new peer or lost another edit: %d", w.Code)
	}
	writeEntryConfig(t, e.file, entryConfig{Label: "second", Incoming: "claim", Invite: []byte("invite"), Until: 123, Peers: []entryPeer{peer}}, 2)
	w = httptest.NewRecorder()
	s.apiEntryRevoke(&call{w: w})
	if w.Code != 200 || e.config.Label != "second" || len(e.config.Peers) != 1 || e.config.Incoming != "" || e.config.Invite != nil || e.config.Until != 0 {
		t.Fatalf("revoke lost a concurrent edit or retained access: %d", w.Code)
	}
}

func TestEntryWantFullDuringPoll(t *testing.T) {
	s := New(&Config{}, fakeBE{}, "")
	pair := wat.PairingConfig{Ver: 1, Caps: wat.CapFull}
	p := entryPeer{entryAddress: entryAddress{ID: "north", Address: "203.0.113.1:443"}, Claim: pair.Line()}
	e := &s.entries
	e.config.Peers = []entryPeer{p}
	e.cache[p.ID] = entryCache{online: true, full: time.Now()}
	ch := s.hub.sub()
	defer s.hub.unsub(ch)
	var calls []string
	e.clients[p.entryAddress] = &http.Client{Transport: entryTransport(func(cmd string) map[string]any {
		calls = append(calls, cmd)
		if len(calls) == 1 {
			// Both requests arrive while the first live RPC is still pending.
			s.refreshEntry(p, true)
			s.refreshEntry(p, true)
		}
		if cmd == "entry.overview" {
			return map[string]any{"snapshot": entrySnapshot{Latest: "updated"}}
		}
		return map[string]any{"tunnels": []liveRow{}}
	})}
	s.refreshEntry(p, false)
	x := e.cache[p.ID]
	if !slices.Equal(calls, []string{"entry.live", "entry.live", "entry.overview"}) || x.busy || x.wantFull || x.snapshot.Latest != "updated" {
		t.Fatalf("expected one full follow-up, got %v, busy=%v pending=%v latest=%q", calls, x.busy, x.wantFull, x.snapshot.Latest)
	}
}
