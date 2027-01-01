package panel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeBE struct{}

func (fakeBE) Host() Host            { return Host{Name: "box", Version: "x", IP: "203.0.113.9"} }
func (fakeBE) LocalIPs() []LocalIP   { return fakeLocalIPs }
func (fakeBE) Procs() map[string]any { return map[string]any{"procs": []any{}, "total": 0} }
func (fakeBE) ProbeIPv6(_ context.Context, target string) []IPv6Probe {
	switch target {
	case "2001:db8::f":
		return []IPv6Probe{
			{IP: "2001:db8::2", Iface: "eth0", OK: true, RTTMs: 12},
			{IP: "2001:db8::1", Iface: "eth1", OK: true, RTTMs: 38},
			{IP: "2001:db8::3", Iface: "eth1", Err: "no route"},
		}
	case "":
		return []IPv6Probe{{IP: "2001:db8::3", Iface: "eth1", Err: "timeout"}}
	}
	return nil
}

func (fakeBE) Paths(n string) (string, []Path) {
	return "balanced", []Path{{Name: "tcp", Alive: true}, {Name: "udp", Alive: true, Muted: true}}
}

func (fakeBE) Geo(a string) (Geo, error) {
	if a == "203.0.113.9" {
		return Geo{Lat: 35.7, Lon: 51.4, CC: "IR", City: "Tehran"}, nil
	}
	return Geo{}, fmt.Errorf("no answer")
}
func (fakeBE) Tunnels() []Tunnel {
	return []Tunnel{{Name: "t1", Role: "Iran", Active: true, Enabled: true, Paired: fakePaired, Ports: []string{"443"}}}
}
func (fakeBE) Stats(string) (Counters, bool) { return Counters{Alive: true, BytesIn: 1000}, true }
func (fakeBE) History(string) []byte         { return []byte(`[]`) }
func (fakeBE) Logs(string, int) []string     { return []string{"a"} }
func (fakeBE) Kharej() []Kharej {
	fakeKhMu.Lock()
	defer fakeKhMu.Unlock()
	return fakeKharej
}

// setFakeKharej guards fakeKharej: refreshKharej reads it from a goroutine that can outlive the test that set it.
func setFakeKharej(k []Kharej) {
	fakeKhMu.Lock()
	fakeKharej = k
	fakeKhMu.Unlock()
}
func (fakeBE) Pairing() (string, string) { return "", "" }
func (fakeBE) Settings(string) any       { return map[string]any{"options": []any{}} }
func (fakeBE) ApplySettings(n string, set map[string]string) error {
	if set["mtu"] == "1" {
		return fmt.Errorf("Packet size (MTU): enter a whole number from 256 to 1500 B")
	}
	fakeLastSettings = map[string]string{}
	for k, v := range set {
		fakeLastSettings[k] = v
	}
	fakeCalls = append(fakeCalls, "settings "+n)
	return nil
}
func (fakeBE) SetBoot(string, bool) error               { return nil }
func (fakeBE) MovePorts(string, string, []string) error { return nil }
func (fakeBE) Carriers(string) (int64, string, []string, []string, string, string) {
	return 0, "", nil, nil, "", ""
}
func (fakeBE) ACPreset(n, p string) ([]string, error) {
	return []string{"preset", n, p}, nil
}

// fake action state: what the actions called (the panel must only ever call these)
var (
	fakeKharej       []Kharej
	fakeKhMu         sync.Mutex
	fakePaired       bool
	fakeCalls        []string
	fakeLocalIPs     []LocalIP
	fakeLastSettings map[string]string

	fakeCreateName string // the name the exit server picks for a create without one
	fakeArgvFail   bool   // the manager command fails
)

func (fakeBE) Unit(n, a string) error { fakeCalls = append(fakeCalls, a+" "+n); return nil }
func (fakeBE) SetPorts(n string, p []string) error {
	fakeCalls = append(fakeCalls, "ports "+n)
	return nil
}
func (fakeBE) AllowPorts(n string) error {
	fakeCalls = append(fakeCalls, "allow-ports "+n)
	return nil
}
func (fakeBE) SetLimit(n, p, r, q, pd string) error {
	fakeCalls = append(fakeCalls, "limit "+n)
	return nil
}
func (fakeBE) SpeedTest(n, d string, mb int) (Speed, error) {
	return Speed{Dir: d, OK: true, MBps: 12.5, Seconds: 1}, nil
}
func (fakeBE) Token(string) string { return "wat1:abc" }
func (fakeBE) ManagerArgv(a ...string) []string {
	fakeCalls = append(fakeCalls, "mgr "+strings.Join(a, " "))
	if fakeArgvFail {
		return []string{os.Args[0], "-no-such-flag"}
	}
	return append([]string{os.Args[0], "-test.run=TestHelperNothing", "--"}, a...)
}

var fakeKharejCall func(via, cmd string, args map[string]any) (map[string]any, string, error)

func (fakeBE) KharejCall(via, cmd string, args map[string]any) (map[string]any, string, error) {
	fakeCalls = append(fakeCalls, "kharej "+cmd)
	if fakeKharejCall != nil {
		return fakeKharejCall(via, cmd, args)
	}
	return map[string]any{}, "", nil
}
func (fakeBE) KharejCreate(via, n, c, p, d string) (string, string, error) {
	if d != "" {
		fakeCalls = append(fakeCalls, "create "+c+" "+p+" "+d)
	} else {
		fakeCalls = append(fakeCalls, "create "+c+" "+p)
	}
	if n == "" {
		n = fakeCreateName
	}
	return n, "wat1:new", nil
}
func (fakeBE) KharejKeyRotate(via, n string) (string, string, error) {
	fakeCalls = append(fakeCalls, "keyrotate "+n)
	return n, "wat1:rot", nil
}
func (fakeBE) KharejBackup(map[string]any) ([]byte, error) { return []byte("tar"), nil }
func (fakeBE) RestartSelf()                                {}
func (fakeBE) Ports(string) []PortUse {
	return []PortUse{{Port: "443", Down: 9e9, QuotaLimit: 10e9, QuotaUsed: 9.5e9, Period: "month"}}
}
func (fakeBE) QuotaReset(n string, p int) error {
	fakeCalls = append(fakeCalls, "quotareset "+n)
	return nil
}
func (fakeBE) LatestVersion() string { return "9.9.9" }
func (fakeBE) PairRotate(v []string) error {
	fakeCalls = append(fakeCalls, "pairrotate "+strings.Join(v, ","))
	return nil
}
func (fakeBE) PairForget(n string) error { fakeCalls = append(fakeCalls, "pairforget "+n); return nil }
func (fakeBE) PanelFirewall(o, c int)    { fakeCalls = append(fakeCalls, fmt.Sprintf("fw %d %d", o, c)) }

const testPath = "s3cretpathXYZabc"

func newTestServer(t *testing.T, totp string) (*Server, *Config) {
	t.Helper()
	dir := t.TempDir()
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	c := &Config{Port: 1234, Path: testPath, Title: "box", User: "owner", PassHash: h, TOTP: totp}
	if err := c.SaveAs(filepath.Join(dir, "panel.conf")); err != nil {
		t.Fatal(err)
	}
	c, err = LoadConfig(filepath.Join(dir, "panel.conf"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(c, fakeBE{}, dir)
	t.Cleanup(func() { // a job writes its rc file after the test body: let it end before TempDir is removed
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			s.jobs.mu.Lock()
			n := len(s.jobs.running)
			s.jobs.mu.Unlock()
			if n == 0 {
				return
			}
		}
		t.Error("a panel job is still running after 10 s")
	})
	return s, c
}

func do(s *Server, method, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "203.0.113.9:5555"
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

var xr = map[string]string{"X-Requested-With": "panel"}

func TestTOTPRFC6238(t *testing.T) {
	sec := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" // "12345678901234567890"
	for ts, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"} {
		got, _ := totpAt(sec, ts/30)
		if got != want {
			t.Errorf("t=%d: got %s want %s", ts, got, want)
		}
	}
	now := time.Unix(1234567890, 0)
	step, ok := VerifyTOTP(sec, "005924", now, 0)
	if !ok {
		t.Fatal("current code refused")
	}
	if _, ok := VerifyTOTP(sec, "005924", now, step); ok {
		t.Fatal("replayed code accepted")
	}
	prev, _ := totpAt(sec, now.Unix()/30-1)
	if _, ok := VerifyTOTP(sec, prev, now, 0); !ok {
		t.Fatal("-1 step refused")
	}
	old, _ := totpAt(sec, now.Unix()/30-2)
	if _, ok := VerifyTOTP(sec, old, now, 0); ok {
		t.Fatal("-2 steps accepted")
	}
}

func TestOutsideSecretIsNginx404(t *testing.T) {
	s, _ := newTestServer(t, "")
	var ref []byte
	for _, m := range []string{"GET", "POST", "PUT"} {
		for _, p := range []string{"/", "/favicon.ico", "/login", "/robots.txt", "/" + testPath + "x/", "/api/me"} {
			w := do(s, m, p, "", nil)
			if w.Code != 404 || w.Header().Get("Server") != "nginx/1.18.0 (Ubuntu)" || w.Body.String() != nginx404 {
				t.Fatalf("%s %s: %d %q", m, p, w.Code, w.Header())
			}
			if len(w.Header()) != 3 {
				t.Fatalf("%s %s: extra headers %v", m, p, w.Header())
			}
			if ref == nil {
				ref = w.Body.Bytes()
			}
		}
	}
	if w := do(s, "HEAD", "/", "", nil); w.Code != 404 || w.Body.Len() != 0 {
		t.Fatal("HEAD")
	}
}

func TestIPv6Test(t *testing.T) {
	if !entryRoute("ipv6/test") {
		t.Fatal("paired entries must support the IPv6 test")
	}
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	for _, tc := range []struct {
		body, best string
		n          int
	}{
		{`{"target":"2001:db8::f"}`, "2001:db8::2", 3},
		{`{}`, "", 1},
		{`{"target":"2001:db8::a"}`, "", 0},
	} {
		w := do(s, "POST", api+"ipv6/test", tc.body, xr, ck)
		var got struct {
			Results []IPv6Probe
			Best    *string
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Best == nil || *got.Best != tc.best || got.Results == nil || len(got.Results) != tc.n {
			t.Fatalf("probe %s: %d %s", tc.body, w.Code, w.Body)
		}
		if tc.best != "" && (!got.Results[0].OK || got.Results[0].RTTMs != 12 || got.Results[2].Err != "no route") {
			t.Fatalf("probe details: %+v", got.Results)
		}
	}
	for _, body := range []string{`{`, `{"target":"example.com"}`, `{"target":"192.0.2.1"}`} {
		if w := do(s, "POST", api+"ipv6/test", body, xr, ck); w.Code != 400 {
			t.Fatalf("invalid target %s: %d %s", body, w.Code, w.Body)
		}
	}
}

func TestNoFingerprintBeforeLogin(t *testing.T) {
	s, _ := newTestServer(t, "")
	re := regexp.MustCompile(`(?i)wat ?tun`)
	pages := []string{"/", "/" + testPath + "/", "/" + testPath + "/app.css", "/" + testPath + "/api/me"}
	mods, _ := fs.Glob(webFS, "web/*.js")
	for _, m := range mods {
		pages = append(pages, "/"+testPath+"/"+path.Base(m))
	}
	for _, p := range pages {
		w := do(s, "GET", p, "", nil)
		hdr, _ := json.Marshal(w.Header())
		if re.Match(w.Body.Bytes()) || re.Match(hdr) {
			t.Errorf("%s names the product", p)
		}
		if strings.HasPrefix(p, "/"+testPath) && w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: no CSP", p)
		}
	}
}

func TestEmbeddedAssetsAreSelfContained(t *testing.T) {
	ext := regexp.MustCompile(`https?://`)
	inline := regexp.MustCompile(`<script>|<script [^>]*>[^<]|\sstyle="|<style`)
	fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if d.IsDir() {
			return nil
		}
		b, _ := fs.ReadFile(webFS, p)
		for _, m := range ext.FindAllIndex(b, -1) {
			// the only URL allowed is the SVG namespace in strings the page builds
			if !bytes.HasPrefix(b[m[0]:], []byte("http://www.w3.org/2000/svg")) {
				t.Errorf("%s: external URL at %d: %q", p, m[0], b[m[0]:min(len(b), m[0]+60)])
			}
		}
		if strings.HasSuffix(p, ".html") && inline.Match(b) {
			t.Errorf("%s: inline script or style breaks the CSP", p)
		}
		return nil
	})
}

func TestLoginBanAndSession(t *testing.T) {
	s, _ := newTestServer(t, "")
	api := "/" + testPath + "/api/"
	if w := do(s, "POST", api+"login", `{"user":"owner","pass":"x"}`, nil); w.Code != 403 {
		t.Fatalf("no X-Requested-With: %d", w.Code)
	}
	if w := do(s, "GET", api+"overview", "", nil); w.Code != 401 {
		t.Fatalf("overview without session: %d", w.Code)
	}
	w := do(s, "POST", api+"login", `{"user":"owner","pass":"correct horse battery"}`, xr)
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	ck := w.Result().Cookies()
	if len(ck) != 1 || !ck[0].HttpOnly || !ck[0].Secure || ck[0].SameSite != http.SameSiteStrictMode || ck[0].Path != "/"+testPath+"/" {
		t.Fatalf("cookie %+v", ck)
	}
	if w := do(s, "GET", api+"overview", "", nil, ck[0]); w.Code != 200 {
		t.Fatalf("overview: %d", w.Code)
	}
	if w := do(s, "POST", api+"logout", "", nil, ck[0]); w.Code != 403 {
		t.Fatalf("state change without header: %d", w.Code)
	}
	for i := 0; i < maxFails; i++ {
		do(s, "POST", api+"login", `{"user":"owner","pass":"wrong"}`, xr)
	}
	w = do(s, "POST", api+"login", `{"user":"owner","pass":"correct horse battery"}`, xr)
	if w.Code != 404 || w.Body.String() != nginx404 {
		t.Fatalf("banned address got %d", w.Code)
	}
	s.g.now = func() time.Time { return time.Now().Add(banFor + time.Minute) }
	if w := do(s, "POST", api+"login", `{"user":"owner","pass":"correct horse battery"}`, xr); w.Code != 200 {
		t.Fatalf("after the ban: %d", w.Code)
	}
}

func TestLoginWith2FAAndRecovery(t *testing.T) {
	sec := NewTOTPSecret()
	s, c := newTestServer(t, sec)
	plain, hashed := NewRecoveryCodes()
	c.Recovery = hashed
	api := "/" + testPath + "/api/"
	step1 := func() string {
		w := do(s, "POST", api+"login", `{"user":"owner","pass":"correct horse battery"}`, xr)
		var r struct {
			Need2FA bool `json:"need2fa"`
			Ticket  string
		}
		json.Unmarshal(w.Body.Bytes(), &r)
		if !r.Need2FA || r.Ticket == "" || len(w.Result().Cookies()) != 0 {
			t.Fatalf("password alone must not sign in: %s", w.Body)
		}
		return r.Ticket
	}
	code, _ := totpAt(sec, time.Now().Unix()/30)
	tk := step1()
	if w := do(s, "POST", api+"2fa", `{"ticket":"`+tk+`","code":"`+code+`"}`, xr); w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("2fa: %d %s", w.Code, w.Body)
	}
	if w := do(s, "POST", api+"2fa", `{"ticket":"`+tk+`","code":"`+code+`"}`, xr); w.Code != 401 {
		t.Fatal("ticket reused")
	}
	if w := do(s, "POST", api+"2fa", `{"ticket":"`+step1()+`","code":"`+code+`"}`, xr); w.Code != 401 {
		t.Fatal("code replayed")
	}
	if w := do(s, "POST", api+"2fa", `{"ticket":"`+step1()+`","code":"`+plain[0]+`"}`, xr); w.Code != 200 {
		t.Fatalf("recovery code: %d", w.Code)
	}
	if w := do(s, "POST", api+"2fa", `{"ticket":"`+step1()+`","code":"`+plain[0]+`"}`, xr); w.Code != 401 {
		t.Fatal("recovery code worked twice")
	}
	saved, err := LoadConfig(c.file)
	if err != nil || len(saved.Recovery) != recoveryKeep-1 || saved.TOTPLast == 0 {
		t.Fatalf("not persisted: %v %d %d", err, len(saved.Recovery), saved.TOTPLast)
	}
}

func TestQRShape(t *testing.T) {
	for n, want := range map[int]int{2: 21, 50: 33, 130: 49, 300: 69, 400: 77} {
		q, err := EncodeQR(strings.Repeat("a", n))
		if err != nil || len(q) != want {
			t.Fatalf("%d bytes: size %d err %v", n, len(q), err)
		}
		// finder pattern corners and the always-dark module
		if !q[0][0] || !q[0][6] || q[1][1] || !q[3][3] || !q[want-8][8] {
			t.Fatalf("%d bytes: finder/dark module wrong", n)
		}
	}
	if _, err := EncodeQR(strings.Repeat("a", 500)); err == nil {
		t.Fatal("too long accepted")
	}
}

func TestWatchdog(t *testing.T) {
	w := newWatchdog(filepath.Join(t.TempDir(), "o.jsonl"))
	t0 := time.Unix(1_700_000_000, 0)
	w.observe("a", true, true, t0.Add(-3*time.Hour))
	w.observe("a", true, false, t0.Add(-2*time.Hour))
	w.observe("a", true, true, t0.Add(-2*time.Hour+30*time.Minute))
	w.observe("a", false, false, t0.Add(-time.Hour)) // stopped by hand: not an outage
	w.observe("a", true, false, t0.Add(-10*time.Minute))
	s := w.summary([]string{"a"}, t0)[0]
	if s.Outages != 2 || s.Longest != 1800 || s.Ongoing == 0 || len(s.Spans) != 2 || s.From != t0.Unix()-24*3600 ||
		s.Spans[1] != [2]int64{t0.Unix() - 600, t0.Unix()} {
		t.Fatalf("%+v", s)
	}
	if s.Hours[20] != 0 || s.Hours[21] != 1 || s.Hours[22] != 3 || s.Hours[23] != 2 {
		t.Fatalf("hours %v", s.Hours)
	}
	b, _ := io.ReadAll(must(t, w.file))
	if strings.Count(string(b), "\n") != 1 {
		t.Fatalf("closed outages on disk: %q", b)
	}
}

func must(t *testing.T, f string) io.Reader {
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(b)
}

// The pages are ES modules: one import of a name its file does not export stops the whole panel from starting, and
// a module that is not preloaded costs a round trip to the far server.
func TestModulesImportOnlyExportedNames(t *testing.T) {
	files, _ := fs.Glob(webFS, "web/*.js")
	index, _ := fs.ReadFile(webFS, "web/index.html")
	src := map[string][]byte{}
	for _, f := range files {
		src[path.Base(f)], _ = fs.ReadFile(webFS, f)
		if !bytes.Contains(index, []byte(`<link rel="modulepreload" href="`+path.Base(f)+`">`)) {
			t.Errorf("%s is not preloaded in index.html", f)
		}
	}
	n := 0
	for f, b := range src {
		for _, m := range regexp.MustCompile(`(?m)^import \{([^}]*)\} from '\./([^']+)'`).FindAllSubmatch(b, -1) {
			from, ok := src[string(m[2])]
			if !ok {
				t.Errorf("%s imports the missing file %s", f, m[2])
				continue
			}
			for _, name := range strings.Split(string(m[1]), ",") {
				name, _, _ = strings.Cut(strings.TrimSpace(name), " as ")
				n++
				if q := regexp.QuoteMeta(name); !regexp.MustCompile(`(?m)\bexport (?:async )?(?:function|const|let) (?:.*,)?`+q+`(?:[^\w$]|$)`).Match(from) &&
					!regexp.MustCompile(`\bexport \{(?:[^}]*[^\w$])?`+q+`[^\w$]`).Match(from) {
					t.Errorf("%s imports %s, which %s does not export", f, name, m[2])
				}
			}
		}
	}
	if n < 100 {
		t.Fatalf("only %d imports found: the pattern no longer matches", n)
	}
}

// A repeat visit gets 304 for an unchanged file, and a first one the text gzipped (the cold-open fix).
func TestStaticRevalidatesAndGzips(t *testing.T) {
	s, _ := newTestServer(t, "")
	w := do(s, "GET", "/"+testPath+"/app.js", "", map[string]string{"Accept-Encoding": "gzip"})
	tag := w.Header().Get("ETag")
	if w.Code != 200 || tag == "" || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("first: %d etag=%q enc=%q", w.Code, tag, w.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); !bytes.Contains(b, []byte("from './ui.js'")) {
		t.Fatal("gzip body is not app.js")
	}
	if w := do(s, "GET", "/"+testPath+"/app.js", "", map[string]string{"If-None-Match": tag}); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("repeat: %d len=%d", w.Code, w.Body.Len())
	}
}

func Test2FARejectsOverwrite(t *testing.T) {
	s, cfg := newTestServer(t, "")
	ck := signIn(t, s, "")
	sec := NewTOTPSecret()
	cfg.TOTP = sec
	for i, action := range []string{"setup", "enable"} {
		code := codeAt(sec, time.Now().Add(time.Duration(i)*30*time.Second))
		body := fmt.Sprintf(`{"password":"correct horse battery","code":%q}`, code)
		w := do(s, "POST", api+"settings/2fa/"+action, body, xr, ck)
		if w.Code != http.StatusConflict || cfg.TOTP != sec || s.pendingTOTP != "" {
			t.Fatalf("%s allowed replacing an active factor: %d", action, w.Code)
		}
	}
}

func Test2FADisableWithOneCode(t *testing.T) {
	for _, factor := range []string{"totp", "recovery"} {
		t.Run(factor, func(t *testing.T) {
			s, cfg := newTestServer(t, "")
			ck := signIn(t, s, "")
			cfg.TOTP = NewTOTPSecret()
			code := codeAt(cfg.TOTP, time.Now())
			if factor == "recovery" {
				plain, hashed := NewRecoveryCodes()
				cfg.Recovery, code = hashed, plain[0]
			}
			body := fmt.Sprintf(`{"password":"correct horse battery","code":%q}`, code)
			w := do(s, "POST", api+"settings/2fa/disable", body, xr, ck)
			if w.Code != 200 || cfg.TOTP != "" || cfg.TOTPLast != 0 || len(cfg.Recovery) != 0 {
				t.Fatalf("disable with %s: %d %s", factor, w.Code, w.Body)
			}
		})
	}
}

func TestAuthAccountFailuresCountTowardBan(t *testing.T) {
	s, cfg := newTestServer(t, "")
	ck := signIn(t, s, "")
	// A correct tier password must not let failed handler checks bypass the ban.
	for i := 0; i < maxFails; i++ {
		path, fields := "username", `"user":"owner","pass":"wrong"`
		switch i {
		case 0:
			path, fields = "password", `"old":"wrong","new":"a long enough password"`
		case maxFails - 1:
			cfg.TOTP = NewTOTPSecret()
			path, fields = "2fa/disable", `"pass":"correct horse battery","code":"invalid"`
		}
		w := do(s, "POST", api+"settings/"+path, `{"password":"correct horse battery",`+fields+`}`, xr, ck)
		if w.Code != 401 || s.g.recentFails(time.Now(), time.Minute) != i+1 {
			t.Fatalf("%s failure %d: %d %s", path, i+1, w.Code, w.Body)
		}
	}
	if w := do(s, "GET", api+"overview", "", nil, ck); w.Code != 404 {
		t.Fatalf("banned client still reached the panel: %d", w.Code)
	}
}

func TestAuthPasswordDropsOtherSessions(t *testing.T) {
	s, cfg := newTestServer(t, "")
	caller, other := signIn(t, s, ""), signIn(t, s, "")
	ticket := s.g.newTicket("203.0.113.9")
	w := do(s, "POST", api+"settings/password", `{"password":"correct horse battery","old":"correct horse battery","new":"replacement passphrase"}`, xr, caller)
	if w.Code != 200 || !checkPassword(cfg, cfg.User, "replacement passphrase") || s.g.takeTicket(ticket, "203.0.113.9") {
		t.Fatalf("password change: %d %s", w.Code, w.Body)
	}
	for _, srv := range []*Server{s, New(cfg, fakeBE{}, s.dataDir)} {
		if do(srv, "GET", api+"overview", "", nil, other).Code != 401 || do(srv, "GET", api+"overview", "", nil, caller).Code != 200 {
			t.Fatal("only the caller should stay signed in, including after a restart")
		}
	}
}

func TestAuthFailedSaveKeepsAccount(t *testing.T) {
	s, cfg := newTestServer(t, "")
	ck, other := signIn(t, s, ""), signIn(t, s, "")
	cfg.file = filepath.Join(s.dataDir, "missing", "panel.conf")
	post := func(path, fields string) {
		t.Helper()
		w := do(s, "POST", api+"settings/"+path, `{"password":"correct horse battery",`+fields+`}`, xr, ck)
		if w.Code != 500 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	hash := cfg.PassHash
	post("username", `"user":"newowner"`)
	post("password", `"new":"replacement passphrase"`)
	if cfg.User != "owner" || cfg.PassHash != hash || do(s, "GET", api+"overview", "", nil, other).Code != 200 {
		t.Fatal("failed save changed the account or dropped a session")
	}
	sec := NewTOTPSecret()
	s.pendingTOTP = sec
	post("2fa/enable", fmt.Sprintf(`"code":%q`, codeAt(sec, time.Now())))
	if cfg.TOTP != "" || cfg.TOTPLast != 0 || len(cfg.Recovery) != 0 || s.pendingTOTP != sec {
		t.Fatal("failed enable changed the active or pending factor")
	}
	plain, hashed := NewRecoveryCodes()
	cfg.TOTP, cfg.Recovery = sec, hashed
	post("2fa/disable", fmt.Sprintf(`"code":%q`, plain[0]))
	if cfg.TOTP != sec || len(cfg.Recovery) != len(hashed) || cfg.Recovery[0] != hashed[0] {
		t.Fatal("failed disable removed the factor or spent a recovery code")
	}
}
