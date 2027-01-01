package panel

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const api = "/" + testPath + "/api/"

func signIn(t *testing.T, s *Server, code string) *http.Cookie {
	t.Helper()
	w := do(s, "POST", api+"login", `{"user":"owner","pass":"correct horse battery"}`, xr)
	if w.Code != 200 {
		t.Fatalf("login %d %s", w.Code, w.Body)
	}
	var j struct {
		Need2FA bool `json:"need2fa"`
		Ticket  string
	}
	json.Unmarshal(w.Body.Bytes(), &j)
	if j.Need2FA {
		w = do(s, "POST", api+"2fa", fmt.Sprintf(`{"ticket":%q,"code":%q}`, j.Ticket, code), xr)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			return c
		}
	}
	t.Fatalf("no cookie: %d %s", w.Code, w.Body)
	return nil
}

// Every route is reachable only through the table; full routes refuse without 2FA, and a wrong code counts as a
// failed sign-in (features §9: a full-cap action without a fresh password + 2FA is refused even with a session).
func TestFullTierNeedsFreshPasswordAndCode(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	// 2FA off: the password alone, asked again
	if w := do(s, "POST", api+"tunnels/t1/delete", `{}`, xr, ck); w.Code != 403 || !strings.Contains(w.Body.String(), "reauth") {
		t.Fatalf("no 2FA, no password: %d %s", w.Code, w.Body)
	}
	if w := do(s, "POST", api+"tunnels/t1/delete", `{"password":"correct horse battery"}`, xr, ck); w.Code == 403 {
		t.Fatalf("no 2FA, password: %d %s", w.Code, w.Body)
	}
	sec := NewTOTPSecret()
	s2, _ := newTestServer(t, sec)
	ck = signIn(t, s2, codeAt(sec, time.Now()))
	if w := do(s2, "POST", api+"tunnels/t1/delete", `{"password":"correct horse battery","code":"000000"}`, xr, ck); w.Code != 403 || !strings.Contains(w.Body.String(), "reauth") {
		t.Fatalf("wrong code: %d %s", w.Code, w.Body)
	}
	if n := s2.g.recentFails(time.Now(), time.Minute); n != 1 {
		t.Fatalf("a failed re-auth must count toward the ban, got %d", n)
	}
	body := fmt.Sprintf(`{"password":"correct horse battery","code":%q}`, codeAt(sec, time.Now().Add(30*time.Second)))
	if w := do(s2, "POST", api+"tunnels/t1/delete", body, xr, ck); w.Code == 403 {
		t.Fatalf("good re-auth: %d %s", w.Code, w.Body)
	}
	// the same code again is a replay
	if w := do(s2, "POST", api+"tunnels/t1/delete", body, xr, ck); w.Code != 403 {
		t.Fatalf("replayed code: %d", w.Code)
	}
}

func codeAt(sec string, at time.Time) string { c, _ := totpAt(sec, at.Unix()/30); return c }

func TestRouteTable(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range routes {
		k := r.method + " " + r.pattern
		if seen[k] || r.h == nil {
			t.Fatalf("duplicate or empty route %s", k)
		}
		seen[k] = true
		if r.method != "GET" && r.method != "POST" && r.method != "PUT" {
			t.Fatalf("method %s", k)
		}
		if r.tier == tierFull && r.method == "GET" {
			t.Fatalf("%s: a full route needs a body for the password and code", k)
		}
	}
	// Sensitive routes require fresh credentials. Check both additions and removals.
	full := map[string]bool{
		"POST entries/update-all": true, "POST entries/add": true, "POST entries/token": true,
		"POST entries/*/remove": true, "POST entries/revoke": true,
		"POST tunnels/*/delete": true, "POST tunnels/*/token": true,
		"POST kharej/*/delete": true, "POST kharej/*/remove": true, "POST kharej/*/token": true,
		"POST kharej/*/update": true, "POST kharej/*/daemon": true, "POST kharej/*/backup": true,
		"POST update": true, "POST update-all": true, "POST rollback": true,
		"POST backups/*/download": true, "POST restore": true, "POST pairing": true,
		"PUT settings/panel": true, "POST settings/username": true, "POST settings/password": true,
		"POST settings/2fa/setup": true, "POST settings/2fa/enable": true, "POST settings/2fa/disable": true,
	}
	for _, r := range routes {
		k := r.method + " " + r.pattern
		if (r.tier == tierFull) != full[k] {
			t.Errorf("%s: expected full tier = %v", k, full[k])
		}
		delete(full, k)
	}
	for k := range full {
		t.Errorf("missing full-tier route %s", k)
	}
}

// Update all: the behind Kharej first, through its link, waiting for it to settle (v-prefixed target, real
// wat.UpdatePhaseApplied mailbox, ignoring an older run's failed mailbox) before starting this server's update.
func TestUpdateAll(t *testing.T) {
	fakeCalls = nil
	oldInit, oldPoll, oldMax := updateWaitInitial, updateWaitPoll, updateWaitMax
	updateWaitInitial, updateWaitPoll, updateWaitMax = 0, 5*time.Millisecond, 500*time.Millisecond
	polls := 0
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		if cmd == "update.status" {
			polls++
			switch polls {
			case 1:
				// Stale failure from an earlier run ID must NOT stop the wait
				return map[string]any{"ver": "1.0.0", "update": map[string]any{"phase": "failed", "run": "old-run", "detail": "old"}}, "", nil
			case 2:
				return map[string]any{"ver": "1.0.0", "update": map[string]any{"phase": "started", "run": "upd-7"}}, "", nil
			default:
				return map[string]any{"ver": "9.9.9", "update": map[string]any{"phase": "applied", "run": "upd-7"}}, "", nil
			}
		}
		return map[string]any{"to": "v9.9.9", "run": "upd-7", "phase": "started"}, "", nil
	}
	defer func() {
		updateWaitInitial, updateWaitPoll, updateWaitMax = oldInit, oldPoll, oldMax
		fakeKharejCall = nil
	}()
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true, Version: "1.0.0"},
		{Host: "5.6.7.8", Via: []string{"t1"}, Online: true, Version: "9.9.9"}, {Host: "9.9.9.9", Via: []string{"t1"}}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	s.ver.latest = "9.9.9"
	ck := signIn(t, s, "")
	w := do(s, "POST", api+"update-all", `{"password":"correct horse battery"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("update-all: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if got := strings.Join(fakeCalls, ","); got != "kharej update.run,kharej update.status,kharej update.status,kharej update.status,mgr update" {
		t.Fatalf("calls: %s", got)
	}
}

// A stale cached release must not hide a newer one: the check-now route asks GitHub and takes a newer Kharej.
func TestUpdateCheckFresh(t *testing.T) {
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true, Version: "10.0.1"}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	s.ver.latest = "4.0.7"
	w := do(s, "POST", api+"update-check", `{}`, xr, signIn(t, s, ""))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"latest":"10.0.1"`) {
		t.Fatalf("update-check: %d %s", w.Code, w.Body)
	}
}

func TestLastLinkGuard(t *testing.T) {
	fakePaired, fakeCalls = true, nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer func() { fakePaired = false; setFakeKharej(nil) }()
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")
	w := do(s, "POST", api+"tunnels/t1/stop", `{}`, xr, ck)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "last link") || len(fakeCalls) != 0 {
		t.Fatalf("stop without the name: %d %s %v", w.Code, w.Body, fakeCalls)
	}
	if w := do(s, "POST", api+"bulk", `{"action":"stop"}`, xr, ck); w.Code != 409 {
		t.Fatalf("bulk stop: %d", w.Code)
	}
	if w := do(s, "POST", api+"tunnels/t1/stop", `{"confirm":"t1"}`, xr, ck); w.Code != 200 || fakeCalls[0] != "stop t1" {
		t.Fatalf("stop with the name: %d %v", w.Code, fakeCalls)
	}
	if w := do(s, "POST", api+"tunnels/t1/restart", `{}`, xr, ck); w.Code != 200 {
		t.Fatalf("restart is not guarded: %d", w.Code)
	}
}

// A job started before a panel restart shows its end state after it (features §9).
func TestJobSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	j := newJobs(dir)
	id, err := j.do("x", "test", "u", func(say func(string, ...any)) error { say("TUNNEL=a1"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if v, _ := j.get(id); v.State != "running" {
			break
		}
	}
	v, ok := newJobs(dir).get(id) // a fresh panel process
	if !ok || v.State != "done" || v.Result["TUNNEL"] != "a1" {
		t.Fatalf("%+v", v)
	}
	if _, ok := j.get("../../etc/passwd"); ok {
		t.Fatal("job id path trick")
	}
}

func TestSessionsSurviveRestart(t *testing.T) {
	s, c := newTestServer(t, "")
	ck := signIn(t, s, "")
	s2 := New(c, fakeBE{}, s.dataDir)
	if w := do(s2, "GET", api+"me", "", nil, ck); w.Code != 200 {
		t.Fatalf("after restart: %d", w.Code)
	}
	b, _ := os.ReadFile(filepath.Join(s.dataDir, "sessions"))
	if strings.Contains(string(b), ck.Value) {
		t.Fatal("the session file holds a raw cookie")
	}
}

func TestAllowlist(t *testing.T) {
	s, c := newTestServer(t, "")
	c.Allow = []string{"198.51.100.0/24"}
	if w := do(s, "GET", "/"+testPath+"/", "", nil); w.Code != 404 {
		t.Fatalf("outside the list: %d", w.Code)
	}
	c.Allow = []string{"203.0.113.0/24"}
	if w := do(s, "GET", "/"+testPath+"/", "", nil); w.Code != 200 {
		t.Fatalf("inside the list: %d", w.Code)
	}
}

func tgz(t *testing.T, names ...string) []byte {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	tw := tar.NewWriter(zw)
	for _, n := range names {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: 1, Typeflag: tar.TypeReg})
		tw.Write([]byte("x"))
	}
	tw.Close()
	zw.Close()
	return b.Bytes()
}

func TestRestoreArchiveChecks(t *testing.T) {
	if _, top, err := tarList(tgz(t, "wattun/a.yml", "wattun/a.key")); err != nil || top != "wattun" {
		t.Fatalf("good archive: %v %q", err, top)
	}
	for _, bad := range [][]string{{"../x"}, {"/etc/x"}, {"wattun/a", "systemd/b"}, {"wattun/../../x"}} {
		if _, _, err := tarList(tgz(t, bad...)); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}

func TestTrafficRollup(t *testing.T) {
	tr := newTraffic(t.TempDir())
	h := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	tr.add("a", 100, 10, 1, h.Add(time.Minute))
	tr.add("a", 50, 5, 1, h.Add(2*time.Minute))
	tr.add("a", 7, 1, 1, h.Add(time.Hour+time.Second)) // closes 10:00
	rows := tr.rows(0)
	var d float64
	for _, r := range rows {
		d += r.D
	}
	if len(rows) != 2 || d != 157 {
		t.Fatalf("%+v", rows)
	}
}

// The private CA may only vouch for this server's IPs (plan D5 tier 4).
func TestPrivateCANameConstraint(t *testing.T) {
	dir := t.TempDir()
	c := &Config{Title: "box", file: filepath.Join(dir, "panel.conf")}
	ip := net.ParseIP("203.0.113.7")
	if err := usePrivateCA(c, []net.IP{ip}); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	cab, _ := os.ReadFile(caFile(c))
	pool.AppendCertsFromPEM(cab)
	lb, _ := os.ReadFile(c.CertFile)
	blk, _ := pem.Decode(lb)
	leaf, _ := x509.ParseCertificate(blk.Bytes)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool}); err != nil {
		t.Fatalf("own leaf: %v", err)
	}
	// a leaf for another address, signed by the same CA, must not verify
	cb, _ := pem.Decode(cab)
	ca, _ := x509.ParseCertificate(cb.Bytes)
	kb, _ := os.ReadFile(filepath.Join(dir, ".panel-ca.key"))
	kblk, _ := pem.Decode(kb)
	caKey, _ := x509.ParseECPrivateKey(kblk.Bytes)
	k, _, _ := newKey()
	tpl := &x509.Certificate{SerialNumber: serial(), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP("8.8.8.8")}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, ca, &k.PublicKey, caKey)
	other, _ := x509.ParseCertificate(der)
	if _, err := other.Verify(x509.VerifyOptions{Roots: pool}); err == nil {
		t.Fatal("the CA vouched for another address")
	}
	if strings.Contains(strings.ToLower(ca.Subject.CommonName), "wattun") {
		t.Fatal("product name in the CA")
	}
}

func TestOwnerCertRejectsMismatch(t *testing.T) {
	dir := t.TempDir()
	c := &Config{Title: "box", file: filepath.Join(dir, "panel.conf")}
	if err := useOwnerCert(c, []byte("junk"), []byte("junk")); err == nil {
		t.Fatal("junk accepted")
	}
	if c.CertKind == "owner" {
		t.Fatal("config changed on failure")
	}
}

func TestSpeedMBTakesStringOrNumber(t *testing.T) {
	for body, want := range map[string]int{`{"mb":"100"}`: 100, `{"mb":250}`: 250, `{"mb":"x"}`: 10, `{}`: 10, `{"mb":9000}`: 10} {
		if got := speedMB([]byte(body)); got != want {
			t.Errorf("%s: got %d, want %d", body, got, want)
		}
	}
}

// a stopped tunnel fails the speed test at once with the reason, without calling the backend's test
func TestSpeedTestStoppedTunnel(t *testing.T) {
	s, _ := newTestServer(t, "")
	err := s.runSpeedTest(Tunnel{Name: "t1", Role: "Iran"}, 10, false, func(string, ...any) {})
	if err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("got %v", err)
	}
	var lines []string
	if err := s.runSpeedTest(Tunnel{Name: "t1", Role: "Iran", Active: true}, 10, false, func(f string, a ...any) {
		lines = append(lines, fmt.Sprintf(f, a...))
	}); err != nil {
		t.Fatalf("live tunnel: %v", err)
	}
	if !strings.HasPrefix(lines[len(lines)-1], "RESULT=") {
		t.Fatalf("last line %q, want RESULT= (no PROG line after the result)", lines[len(lines)-1])
	}
}

// TestUsernameChange: the sign-in name changes with the password, and only with it (field report 2026-12-04).
func TestUsernameChange(t *testing.T) {
	s, c := newTestServer(t, "")
	ck := signIn(t, s, "")
	if w := do(s, "POST", api+"settings/username", `{"user":"boss","password":"wrong"}`, xr, ck); w.Code != 403 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	if w := do(s, "POST", api+"settings/username", `{"user":"bad name","password":"correct horse battery"}`, xr, ck); w.Code != 400 {
		t.Fatalf("bad name: %d", w.Code)
	}
	if w := do(s, "POST", api+"settings/username", `{"user":"boss","password":"correct horse battery"}`, xr, ck); w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	c2, err := LoadConfig(c.file)
	if err != nil || c2.User != "boss" {
		t.Fatalf("saved user %q %v", c2.User, err)
	}
	if w := do(s, "POST", api+"login", `{"user":"boss","pass":"correct horse battery"}`, xr); w.Code != 200 {
		t.Fatalf("login with the new name: %d", w.Code)
	}
}

// TestApiNewDedupTargetPorts: two entry ports pointing at one exit target must send each target once to KharejCreate.
func TestApiNewDedupTargetPorts(t *testing.T) {
	fakeCalls = nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")
	w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"auto","map":"8443:443,9443:443,443/tcp,8053:53/udp,53/udp"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("new: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Contains(fakeCalls, "create auto 443,53/udp") {
		t.Fatalf("KharejCreate ports not deduplicated: calls=%v", fakeCalls)
	}
}

// TestApiNewUDPHop: picking udp-hop creates plain udp on the exit server and passes --udp-hop 12 on this side.
func TestApiNewUDPHop(t *testing.T) {
	fakeCalls = nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")
	w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"udp-hop","map":"443","ipv6":true}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("new udp-hop: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Contains(fakeCalls, "create udp 443") {
		t.Fatalf("udp-hop must create udp on exit server: calls=%v", fakeCalls)
	}
	if !slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, "--ipv6 --udp-hop 12") }) {
		t.Fatalf("udp-hop must pass --udp-hop 12 (and the IPv6 switch) to iran manager: calls=%v", fakeCalls)
	}
	// "Tested just now" takes another way through the arguments and must keep the switch too
	if w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"auto","use":["tls/d"],"map":"443","ipv6":true}`, xr, ck); w.Code != 200 {
		t.Fatalf("new from a test: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, "--ipv6 --use tls/d --yes") }) {
		t.Fatalf("the IPv6 switch got lost with tested carriers: calls=%v", fakeCalls)
	}
	if w := do(s, "POST", api+"tunnels/none/ipv6", `{"on":true}`, xr, ck); w.Code != 400 {
		t.Fatalf("ipv6 on an unknown tunnel: %d %s", w.Code, w.Body)
	}
	for _, on := range []string{"true", "false"} {
		if w := do(s, "POST", api+"tunnels/t1/ipv6", `{"on":`+on+`}`, xr, ck); w.Code != 200 || !strings.Contains(w.Body.String(), `"job"`) {
			t.Fatalf("ipv6 on=%s: %d %s", on, w.Code, w.Body)
		}
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	for _, want := range []string{"ipv6 t1 on --yes", "ipv6 t1 off --yes"} {
		if !slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, want) }) {
			t.Fatalf("the IPv6 switch did not run %q: calls=%v", want, fakeCalls)
		}
	}
}

// TestApiNewDirectCDNDomain: direct CDN carriers (wss/grpc/ws/h2c/h2) accept a Cloudflare domain and forward it
// to KharejCreate, whereas non-CDN carriers (tcp) reject it (4.6.1).
func TestApiNewDirectCDNDomain(t *testing.T) {
	fakeCalls = nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")

	for _, bad := range []string{"tcp", "h2", "h2c"} {
		if w := do(s, "POST", api+"new", fmt.Sprintf(`{"where":"both","via":"1.2.3.4","carrier":%q,"map":"443","domain":"cdn.example.com"}`, bad), xr, ck); w.Code != 400 {
			t.Fatalf("%s + domain should fail 400, got %d %s", bad, w.Code, w.Body)
		}
	}
	w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"wss","map":"443","domain":"CDN.Example.com"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("wss + domain: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Contains(fakeCalls, "create wss 443 cdn.example.com") {
		t.Fatalf("wss + domain did not pass domain to KharejCreate: calls=%v", fakeCalls)
	}
}

// 5.0.2: New tunnel with the name of a tunnel that runs here was refused only at its end, and its cleanup then
// deleted the running one. With no name given, a failed create left its tunnel on the exit server.
func TestApiNewCleansUpOnlyItsOwn(t *testing.T) {
	fakeCalls = nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")
	for _, where := range []string{"both", "here"} {
		w := do(s, "POST", api+"new", `{"where":"`+where+`","token":"wat1:abc","via":"1.2.3.4","carrier":"auto","map":"443","name":"t1"}`, xr, ck)
		if w.Code != 409 || len(fakeCalls) != 0 {
			t.Fatalf("%s: a taken name gave %d %s, calls %v", where, w.Code, w.Body, fakeCalls)
		}
	}

	fakeCreateName, fakeArgvFail = "auto-7", true
	defer func() { fakeCreateName, fakeArgvFail, fakeKharejCall = "", false, nil }()
	var gone any
	fakeKharejCall = func(_, cmd string, args map[string]any) (map[string]any, string, error) {
		if cmd == "tunnel.delete" {
			gone = args["name"]
		}
		return map[string]any{}, "", nil
	}
	if w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"auto","map":"443"}`, xr, ck); w.Code != 200 {
		t.Fatalf("new: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if gone != "auto-7" {
		t.Fatalf("a failed create without a name deleted %v on the exit server, want auto-7", gone)
	}
}

func TestApiLocalIPs(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")

	fakeLocalIPs = nil
	w := do(s, "GET", api+"local-ips", "", nil, ck)
	if w.Code != 200 {
		t.Fatalf("empty local-ips: %d %s", w.Code, w.Body)
	}
	var res struct {
		IPs []LocalIP `json:"ips"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.IPs == nil || len(res.IPs) != 0 {
		t.Fatalf("want non-nil empty slice, got %+v (err=%v, body=%s)", res.IPs, err, w.Body)
	}

	fakeLocalIPs = []LocalIP{
		{IP: "203.0.113.10", Iface: "eth0", Family: "ipv4"},
		{IP: "2001:db8::1", Iface: "eth0", Family: "ipv6"},
	}
	defer func() { fakeLocalIPs = nil }()
	w = do(s, "GET", api+"local-ips", "", nil, ck)
	if w.Code != 200 {
		t.Fatalf("local-ips: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.IPs) != 2 || res.IPs[0].IP != "203.0.113.10" || res.IPs[1].Family != "ipv6" {
		t.Fatalf("unexpected local-ips response: %+v (err=%v)", res.IPs, err)
	}
}

func TestApiNewSrcIP(t *testing.T) {
	fakeCalls = nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")

	waitJobs := func() {
		for i := 0; i < 100 && slices.ContainsFunc(s.jobs.list(), func(j JobView) bool { return j.State == "running" }); i++ {
			time.Sleep(25 * time.Millisecond)
		}
	}

	// Invalid src_ip is rejected with 400 before running anything.
	if w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"tls","map":"443","src_ip":"not-an-ip"}`, xr, ck); w.Code != 400 || len(fakeCalls) != 0 {
		t.Fatalf("invalid src_ip: %d %s calls=%v", w.Code, w.Body, fakeCalls)
	}

	// Valid IPv4 src_ip passes --src-ip to wattun iran.
	w := do(s, "POST", api+"new", `{"where":"both","via":"1.2.3.4","carrier":"tls","map":"443","src_ip":"203.0.113.10"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("new with ipv4 src_ip: %d %s", w.Code, w.Body)
	}
	waitJobs()
	if !slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, "--src-ip 203.0.113.10") }) {
		t.Fatalf("expected --src-ip 203.0.113.10 in calls=%v", fakeCalls)
	}

	// Valid bracketed IPv6 src_ip is normalized and passed to wattun iran (token flow too).
	fakeCalls = nil
	w = do(s, "POST", api+"new", `{"where":"here","token":"wat1:abc","map":"443","src_ip":"[2001:db8::1]"}`, xr, ck)
	if w.Code != 200 {
		t.Fatalf("new with ipv6 src_ip: %d %s", w.Code, w.Body)
	}
	waitJobs()
	if !slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, "--src-ip 2001:db8::1") }) {
		t.Fatalf("expected --src-ip 2001:db8::1 in calls=%v", fakeCalls)
	}

	// Empty / "off" / "auto" src_ip omits --src-ip (backward compatible default).
	for _, v := range []string{"", "off", "auto", "0"} {
		fakeCalls = nil
		body := fmt.Sprintf(`{"where":"here","token":"wat1:abc","map":"443","src_ip":%q}`, v)
		if w := do(s, "POST", api+"new", body, xr, ck); w.Code != 200 {
			t.Fatalf("new with src_ip=%q: %d %s", v, w.Code, w.Body)
		}
		waitJobs()
		if slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, "--src-ip") }) {
			t.Fatalf("src_ip=%q must omit --src-ip, got calls=%v", v, fakeCalls)
		}
	}
}

func TestApiTunnelSettingsSrcIP(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")

	// Invalid src-ip rejected with 400.
	fakeLastSettings = nil
	if w := do(s, "PUT", api+"tunnels/t1/settings", `{"set":{"src-ip":"999.0.0.1"}}`, xr, ck); w.Code != 400 || fakeLastSettings != nil {
		t.Fatalf("invalid src-ip: %d %s applied=%v", w.Code, w.Body, fakeLastSettings)
	}

	// Valid IPv4 accepted.
	if w := do(s, "PUT", api+"tunnels/t1/settings", `{"set":{"src-ip":"203.0.113.10"}}`, xr, ck); w.Code != 200 || fakeLastSettings["src-ip"] != "203.0.113.10" {
		t.Fatalf("valid ipv4 src-ip: %d %s applied=%v", w.Code, w.Body, fakeLastSettings)
	}

	// Bracketed IPv6 normalized before applying.
	if w := do(s, "PUT", api+"tunnels/t1/settings", `{"set":{"src-ip":"[2001:db8::5]"}}`, xr, ck); w.Code != 200 || fakeLastSettings["src-ip"] != "2001:db8::5" {
		t.Fatalf("valid ipv6 src-ip: %d %s applied=%v", w.Code, w.Body, fakeLastSettings)
	}

	// Clearing via "", "off", "auto" normalizes to "".
	for _, clear := range []string{"", "off", "auto", "0"} {
		body := fmt.Sprintf(`{"set":{"src-ip":%q}}`, clear)
		if w := do(s, "PUT", api+"tunnels/t1/settings", body, xr, ck); w.Code != 200 || fakeLastSettings["src-ip"] != "" {
			t.Fatalf("clear src-ip=%q: %d %s applied=%v", clear, w.Code, w.Body, fakeLastSettings)
		}
	}
}

const testSharedClaim = "watp1:1|00112233-4455-6677-8899-aabbccddeeff|AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=|full"

func TestAPIKharejAddClaims(t *testing.T) {
	s, cfg := newTestServer(t, "")
	s.jobs.useUnit = false
	ck := signIn(t, s, "")
	dir := t.TempDir()
	t.Setenv("WAT_CONF", dir)
	path := filepath.Join(dir, ".pairing.claims")
	previous := strings.Replace(testSharedClaim, "00112233", "11223344", 1)
	if err := os.WriteFile(path, []byte(previous), 0o644); err != nil {
		t.Fatal(err)
	}
	add := func(claim string, code int) {
		t.Helper()
		w := do(s, "POST", api+"kharej-add", fmt.Sprintf(`{"token":"wat1:test","claim":%q}`, claim), xr, ck)
		if w.Code != code {
			t.Fatalf("add exit: %d %s, expected %d", w.Code, w.Body, code)
		}
	}
	add(testSharedClaim, 200)
	add(testSharedClaim, 200)
	b, err := os.ReadFile(path)
	if err != nil || string(b) != previous+"\n"+testSharedClaim+"\n" {
		t.Fatalf("claims not preserved and deduplicated: %q, %v", b, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("claims file permissions: %v, %v", fi, err)
	}
	fallback := filepath.Join(filepath.Dir(cfg.file), ".pairing.claims")
	if _, err := os.Stat(fallback); !os.IsNotExist(err) {
		t.Fatal("ignored WAT_CONF")
	}
	t.Setenv("WAT_CONF", "")
	add(testSharedClaim, 200)
	if b, err := os.ReadFile(fallback); err != nil || string(b) != testSharedClaim+"\n" {
		t.Fatalf("config fallback: %q, %v", b, err)
	}
	before := len(s.jobs.ids())
	add("invalid", 400)
	t.Setenv("WAT_CONF", filepath.Join(dir, "missing"))
	add(testSharedClaim, 500)
	t.Setenv("WAT_CONF", t.TempDir())
	if err := os.Mkdir(filepath.Join(os.Getenv("WAT_CONF"), ".pairing.claims"), 0o700); err != nil {
		t.Fatal(err)
	}
	add(testSharedClaim, 500)
	if got := len(s.jobs.ids()); got != before {
		t.Fatalf("failed persistence started a job: %d -> %d", before, got)
	}
}

func TestAPIKharejToken(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.kh = []Kharej{{Host: "192.0.2.1", Via: []string{"t1"}, Online: true}}
	ck := signIn(t, s, "")
	path := api + "kharej/192.0.2.1/token"
	if w := do(s, "POST", path, `{}`, xr, ck); w.Code != 403 {
		t.Fatalf("token without reauthentication: %d", w.Code)
	}
	defer func() { fakeKharejCall = nil }()
	for _, tc := range []struct {
		token, claim string
		code         int
	}{
		{"wat1:test", testSharedClaim, 200},
		{"wat1:test", "", 200},
		{"", testSharedClaim, 502},
	} {
		fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
			if via != "t1" || cmd != "pairing.token" || args != nil {
				t.Fatalf("unexpected call: %s %s %v", via, cmd, args)
			}
			return map[string]any{"token": tc.token, "claim": tc.claim}, "", nil
		}
		w := do(s, "POST", path, `{"password":"correct horse battery"}`, xr, ck)
		var res map[string]string
		if w.Code != tc.code || json.Unmarshal(w.Body.Bytes(), &res) != nil {
			t.Fatalf("token: %d %s", w.Code, w.Body)
		}
		_, hasClaim := res["claim"]
		if res["token"] != tc.token || hasClaim != (tc.code == 200 && tc.claim != "") || hasClaim && res["claim"] != tc.claim {
			t.Errorf("unexpected response: %s", w.Body)
		}
	}
}

type actionTestBackend struct{ fakeBE }

func (actionTestBackend) ManagerArgv(args ...string) []string {
	fakeCalls = append(fakeCalls, "mgr "+strings.Join(args, " "))
	return []string{"/bin/sh", "-c", "echo TUNNEL=created"}
}

func (actionTestBackend) ApplySettingsNote(string, map[string]string) (string, error) {
	return "Saved MTU.", nil
}

func TestNewRollsBackOnIPFailure(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.be = actionTestBackend{}
	ck := signIn(t, s, "")
	defer RegisterTunnelIPConfig(readTunnelIPs, saveTunnelIPs)
	RegisterTunnelIPConfig(nil, func(name string, v TunnelIPConfig) error {
		return fmt.Errorf("cannot save IPs for %s", name)
	})
	for _, where := range []string{"here", "both"} {
		s.kh = []Kharej{{Host: "192.0.2.1", Via: []string{"t1"}, Online: true}}
		fakeCalls = nil
		body := fmt.Sprintf(`{"where":%q,"token":"wat1:test","via":"192.0.2.1","carrier":"auto","map":"443","bind":"192.0.2.10"}`, where)
		w := do(s, "POST", api+"new", body, xr, ck)
		var res struct{ Job string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil {
			t.Fatalf("%s: %d %s", where, w.Code, w.Body)
		}
		v := waitJobView(t, s.jobs, res.Job, func(v JobView) bool { return v.State != "running" })
		if v.State != "failed" || !slices.Contains(fakeCalls, "mgr delete created --yes") ||
			slices.Contains(fakeCalls, "kharej tunnel.delete") != (where == "both") {
			t.Fatalf("%s: %+v, calls=%v", where, v, fakeCalls)
		}
	}
}

func TestSettingsCombinesNotes(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.be = actionTestBackend{}
	defer RegisterTunnelIPConfig(readTunnelIPs, saveTunnelIPs)
	RegisterTunnelIPConfig(nil, func(string, TunnelIPConfig) error { return nil })
	w := do(s, "PUT", api+"tunnels/t1/settings", `{"set":{"mtu":"1200"},"bind":"192.0.2.1"}`, xr, signIn(t, s, ""))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Saved MTU. Tunnel IP settings saved and tunnel restarted.") {
		t.Fatalf("notes: %d %s", w.Code, w.Body)
	}
}

func TestRunIntoLongOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var lines []int
	say := func(f string, a ...any) { lines = append(lines, len(fmt.Sprintf(f, a...))) }
	if err := runInto(ctx, []string{"/bin/sh", "-c", "head -c 131072 /dev/zero; echo; echo done"}, say); err != nil || !slices.Equal(lines, []int{131072, 4}) {
		t.Fatalf("long output: %v, %v", lines, err)
	}
	if err := runInto(ctx, []string{"/bin/sh", "-c", "head -c 4194304 /dev/zero"}, say); err == nil || ctx.Err() != nil {
		t.Fatalf("oversized line was not drained: %v, %v", err, ctx.Err())
	}
}

func TestUpdateEndpointsRejectUpdateAll(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	id, err := s.jobs.doCtx("update-all", "test", "owner", func(ctx context.Context, say func(string, ...any)) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.jobs.ctl(id, "cancel")
	for _, path := range []string{"update", "update-all", "rollback"} {
		if w := do(s, "POST", api+path, `{"password":"correct horse battery"}`, xr, ck); w.Code != 409 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

type cancellingActionBackend struct {
	fakeBE
	download, release chan struct{}
	directions        []string
}

func (b *cancellingActionBackend) SpeedTest(name, dir string, mb int) (Speed, error) {
	b.directions = append(b.directions, dir)
	if dir == "down" {
		close(b.download)
		<-b.release
	}
	return b.fakeBE.SpeedTest(name, dir, mb)
}

func (b *cancellingActionBackend) SwitchCarrierContext(ctx context.Context, name, carrier string, say func(string, ...any)) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestCancelPanelActions(t *testing.T) {
	s, _ := newTestServer(t, "")
	b := &cancellingActionBackend{download: make(chan struct{}), release: make(chan struct{})}
	s.be = b
	ck := signIn(t, s, "")
	start := func(path, body string) string {
		t.Helper()
		w := do(s, "POST", api+path, body, xr, ck)
		var res struct{ Job string }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return res.Job
	}
	id := start("tunnels/t1/carrier", `{"carrier":"tcp"}`)
	if err := s.jobs.ctl(id, "cancel"); err != nil {
		t.Fatal(err)
	}
	checkJobCancelled(t, s.jobs, id)
	id = start("tunnels/t1/speedtest", `{"mb":10}`)
	select {
	case <-b.download:
	case <-time.After(3 * time.Second):
		close(b.release)
		t.Fatal("download did not start")
	}
	err := s.jobs.ctl(id, "cancel")
	close(b.release)
	if err != nil {
		t.Fatal(err)
	}
	checkJobCancelled(t, s.jobs, id)
	if !slices.Equal(b.directions, []string{"down"}) {
		t.Fatalf("ran upload after cancellation: %v", b.directions)
	}
}

func TestCancelUpdateAllBeforeLocalUpdate(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.kh = []Kharej{{Host: "192.0.2.1", Via: []string{"t1"}, Version: "1.0.0", Online: true}}
	ck := signIn(t, s, "")
	fakeCalls = nil
	defer func() { fakeKharejCall = nil }()
	fakeKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		return map[string]any{"to": "9.9.9"}, "", nil
	}
	w := do(s, "POST", api+"update-all", `{"password":"correct horse battery"}`, xr, ck)
	var res struct{ Job string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil {
		t.Fatalf("update-all: %d %s", w.Code, w.Body)
	}
	waitJobView(t, s.jobs, res.Job, func(v JobView) bool {
		return strings.Contains(strings.Join(v.Log, "\n"), "waiting for it to come back")
	})
	if err := s.jobs.ctl(res.Job, "cancel"); err != nil {
		t.Fatal(err)
	}
	checkJobCancelled(t, s.jobs, res.Job)
	if !slices.Equal(fakeCalls, []string{"kharej update.run"}) {
		t.Fatalf("unexpected actions after cancellation: %v", fakeCalls)
	}
}

type toolReverseBE struct{ actionTestBackend }

func (toolReverseBE) Tunnels() []Tunnel {
	return []Tunnel{
		{Name: "r1", Role: "Iran", Carrier: "grpc", Reverse: true, Active: true, Paired: true},
		{Name: "r2", Role: "Iran", Carrier: "grpc+tls", Reverse: true, Active: true, Paired: true},
		{Name: "d1", Role: "Iran", Carrier: "grpc+tls-rev", Reverse: false, Active: true, Paired: true},
	}
}

func TestToolFullReverseAddDelRev(t *testing.T) {
	s, _ := newTestServer(t, "")
	s.be = toolReverseBE{}
	ck := signIn(t, s, "")

	runTool := func(tunnel, body string) (int, string, JobView) {
		t.Helper()
		fakeCalls = nil
		w := do(s, "POST", api+"tunnels/"+tunnel+"/tool", body, xr, ck)
		if w.Code != 200 {
			return w.Code, w.Body.String(), JobView{}
		}
		var res struct{ Job string }
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Job == "" {
			t.Fatalf("%s %s: bad response %s", tunnel, body, w.Body)
		}
		v := waitJobView(t, s.jobs, res.Job, func(v JobView) bool { return v.State != "running" })
		return w.Code, w.Body.String(), v
	}

	code, body, v := runTool("r1", `{"op":"addrev","carrier":"tls"}`)
	if code != 200 {
		t.Fatalf("full-reverse addrev = %d %s, want 200", code, body)
	}
	if !slices.Contains(fakeCalls, "mgr bond-add-rev r1 tls --yes") {
		t.Fatalf("full-reverse addrev calls = %v, want bond-add-rev r1 tls --yes", fakeCalls)
	}
	if v.Title != "Add the leg tls to r1" {
		t.Fatalf("full-reverse addrev title = %q, want %q", v.Title, "Add the leg tls to r1")
	}

	code, body, v = runTool("r2", `{"op":"delrev","carrier":"tls"}`)
	if code != 200 {
		t.Fatalf("full-reverse delrev = %d %s, want 200", code, body)
	}
	if !slices.Contains(fakeCalls, "mgr bond-del-rev r2 tls --yes") {
		t.Fatalf("full-reverse delrev calls = %v, want bond-del-rev r2 tls --yes", fakeCalls)
	}
	if v.Title != "Remove the leg tls from r2" {
		t.Fatalf("full-reverse delrev title = %q, want %q", v.Title, "Remove the leg tls from r2")
	}

	code, body, v = runTool("d1", `{"op":"delrev","carrier":"tls"}`)
	if code != 200 {
		t.Fatalf("direct delrev = %d %s, want 200", code, body)
	}
	if !slices.Contains(fakeCalls, "mgr bond-del-rev d1 tls-rev --yes") {
		t.Fatalf("direct delrev calls = %v, want bond-del-rev d1 tls-rev --yes", fakeCalls)
	}
	if v.Title != "Remove the reverse leg tls-rev from d1" {
		t.Fatalf("direct delrev title = %q, want %q", v.Title, "Remove the reverse leg tls-rev from d1")
	}
}

func TestGREPlainIPv6Panel(t *testing.T) {
	fakeCalls = nil
	setFakeKharej([]Kharej{{Host: "1.2.3.4", Via: []string{"t1"}, Online: true}})
	defer setFakeKharej(nil)
	s, _ := newTestServer(t, "")
	s.kh = fakeBE{}.Kharej()
	ck := signIn(t, s, "")
	for _, tc := range []struct{ path, body, want string }{
		{"new", `{"where":"both","via":"1.2.3.4","carrier":"gre-plain","map":"443","ipv6":true,"src_ip":"[2001:db8::1]"}`, "--ipv6 --src-ip 2001:db8::1 --yes"},
		{"tunnels/t1/ipv6", `{"on":true,"src_ip":"2001:db8::2"}`, "ipv6 t1 on --yes --src-ip 2001:db8::2"},
	} {
		w := do(s, "POST", api+tc.path, tc.body, xr, ck)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
		var res struct{ Job string }
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		v := waitJobView(t, s.jobs, res.Job, func(v JobView) bool { return v.State != "running" })
		if v.State != "done" {
			t.Fatalf("%s: %+v", tc.path, v)
		}
		if !slices.ContainsFunc(fakeCalls, func(c string) bool { return strings.Contains(c, tc.want) }) {
			t.Fatalf("want %q in %v", tc.want, fakeCalls)
		}
	}
	if !slices.Contains(fakeCalls, "create gre-plain 443") {
		t.Fatalf("wrong exit carrier: %v", fakeCalls)
	}
}
