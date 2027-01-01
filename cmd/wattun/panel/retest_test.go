package panel

import (
	"slices"
	"testing"
)

func TestRetestReportArgs(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	for _, tc := range []struct{ body, flags string }{
		{`{}`, "--report-mode full --rank-policy balanced"},
		{`{"mode":"quick","test":"fast","pick":"best"}`, "--report-mode quick --rank-policy balanced --test fast"},
		{`{"mode":"matrix","policy":"gaming","carriers":["udp/d","udp/d/hop"]}`, "--report-mode matrix --rank-policy gaming --carriers udp/d,udp/d/hop"},
		{`{"policy":"download"}`, "--report-mode full --rank-policy download"},
		{`{"policy":"upload"}`, "--report-mode full --rank-policy upload"},
		{`{"policy":"stability"}`, "--report-mode full --rank-policy stability"},
		{`{"mode":"full","policy":"bond"}`, "--report-mode full --rank-policy bond"},
		{`{"pick":"bond","test":"fast"}`, "--yes --test fast --pick bond"},
		{`{"mode":"fast"}`, ""},
		{`{"policy":"speed"}`, ""},
	} {
		fakeCalls = nil
		w := do(s, "POST", api+"tunnels/t1/retest", tc.body, xr, ck)
		if tc.flags == "" {
			if w.Code != 400 || len(fakeCalls) != 0 {
				t.Errorf("%s: status=%d calls=%v", tc.body, w.Code, fakeCalls)
			}
		} else if w.Code != 200 || !slices.Equal(fakeCalls, []string{"mgr auto-test t1 " + tc.flags}) {
			t.Errorf("%s: status=%d calls=%v body=%s", tc.body, w.Code, fakeCalls, w.Body)
		}
	}
}

func TestBondRowLimits(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	for _, rows := range []string{`["udp","udp hop"]`, `["udp/d","udp/d/hop"]`, `["tls","tls"]`, `["wss","wss via CDN"]`, `["tcp","tls","udp","icmp","grpc","ws","wss","h2","h2c"]`} {
		for path, body := range map[string]string{
			"tunnels/t1/use": `{"labels":` + rows + `}`,
			"new":            `{"where":"both","via":"1.2.3.4","carrier":"auto","map":"443","use":` + rows + `}`,
		} {
			fakeCalls = nil
			if w := do(s, "POST", api+path, body, xr, ck); w.Code != 400 || len(fakeCalls) != 0 {
				t.Errorf("%s %s: status=%d calls=%v", path, rows, w.Code, fakeCalls)
			}
		}
	}
	if !validTestedRows([]string{"udp hop", "tcp", "tcp reverse", "tls", "grpc", "ws", "wss", "h2"}) {
		t.Fatal("rejected eight distinct legs")
	}
	s.be = toolReverseBE{}
	for _, name := range []string{"r2", "d1"} {
		if w := do(s, "POST", api+"tunnels/"+name+"/tool", `{"op":"addrev","carrier":"tls"}`, xr, ck); w.Code != 400 {
			t.Errorf("duplicate reverse leg on %s: status=%d", name, w.Code)
		}
	}
}
