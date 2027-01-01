package mgr

import (
	"slices"
	"strings"
	"testing"
)

func routeTestConfig(t *testing.T, body string) {
	t.Helper()
	oldSrc, oldTunnel := NI.SrcIP, atTunnel
	t.Cleanup(func() { NI.SrcIP, atTunnel = oldSrc, oldTunnel })
	NI.SrcIP, atTunnel = "", "entry"
	writeTestYml(t, scepterCarrierTestConf(t), atTunnel, "mode: client\n"+body)
}

func TestCarrierRoutesMatrix(t *testing.T) {
	routeTestConfig(t, `src-ip: 192.0.2.1
src-pool: 2001:db8::1,192.0.2.2,192.0.2.1,invalid
peer-pool: 198.51.100.1:443,198.51.100.2,[2001:db8::2]:444,198.51.100.1,2001:db8:0::2,198.51.100.3:65536
`)
	v := variant{Kind: "d", Label: "tls", Car: "tls", Peer: "203.0.113.1:8443", FP: "chrome"}
	rows := []variant{
		v,
		{Kind: "c", Label: "wss via CDN", Car: "wss", Peer: "cdn.example.com:443", SNI: "cdn.example.com"},
		{Kind: "r", Label: "tcp reverse", Car: "tcp", Peer: "203.0.113.1:9001", Port: "9001"},
	}
	orig := slices.Clone(rows)
	got := carrierRoutes(atTunnel, rows, true)
	want := [][2]string{
		{"192.0.2.1", "198.51.100.1:8443"},
		{"192.0.2.1", "198.51.100.2:8443"},
		{"2001:db8::1", "[2001:db8::2]:8443"},
		{"192.0.2.2", "198.51.100.1:8443"},
		{"192.0.2.2", "198.51.100.2:8443"},
	}
	if len(got) != len(want)+2 || !slices.Equal(got[len(want):], orig[1:]) || !slices.Equal(rows, orig) {
		t.Fatalf("unexpected expansion: %+v", got)
	}
	seen := map[string]bool{}
	for i, route := range want {
		r := got[i]
		if r.Src != route[0] || r.Peer != route[1] || !strings.Contains(r.Label, r.Src) ||
			!strings.Contains(r.Label, r.Peer) || strings.ContainsAny(r.Label, "|,") || seen[r.Label] {
			t.Errorf("matrix row %d: %+v", i, r)
		}
		seen[r.Label] = true
		if args := probeArgs(r); !slices.Equal(args, []string{"-src-ip", route[0], "-fp", "chrome"}) {
			t.Errorf("matrix row %d flags: %v", i, args)
		}
	}
	for _, r := range rows[1:] {
		if slices.Contains(probeArgs(r), "-src-ip") {
			t.Errorf("unexpected source for %s", r.Label)
		}
	}
	normal := carrierRoutes(atTunnel, rows, false)
	v.Src, v.Peer = want[0][0], want[0][1]
	if len(normal) != len(rows) || normal[0] != v || !slices.Equal(normal[1:], rows[1:]) {
		t.Fatalf("normal rows: %+v", normal)
	}
}

func TestCarrierRoutesFamilies(t *testing.T) {
	routeTestConfig(t, `src-pool: 2001:db8::1,192.0.2.2
peer-v6: [2001:db8::2]:9443
peer-v4: 198.51.100.2:9999
`)
	for _, tc := range []struct {
		car, token, want string
	}{
		{"gre-plain", "203.0.113.9", "2001:db8::2"},
		{"gre", "203.0.113.9", "198.51.100.2"},
		{"icmp", "203.0.113.9", "198.51.100.2"},
		{"ptcp", "203.0.113.9:8080", "198.51.100.2:8080"},
		{"spray", "203.0.113.9:8081", "198.51.100.2:8081"},
		{"udp", "203.0.113.9:8888", "[2001:db8::2]:8888"},
	} {
		rows := []variant{{Kind: "d", Car: tc.car, Label: tc.car, Peer: tc.token}}
		got := carrierRoutes(atTunnel, rows, false)
		if len(got) != 1 || got[0].Peer != tc.want || isIPv6(got[0].Src) != isIPv6(hostOf(tc.want)) {
			t.Errorf("%s normal: %+v", tc.car, got)
		}
		if matrix := carrierRoutes(atTunnel, rows, true); !carrierIPv6(tc.car) && len(matrix) != 1 {
			t.Errorf("%s matrix: %+v", tc.car, matrix)
		}
	}
}

func TestCarrierRoutesTokenFallback(t *testing.T) {
	routeTestConfig(t, `src-ip: 192.0.2.1
src-pool: 2001:db8::1,192.0.2.2
peer-v6: 192.0.2.4
peer-v4: 2001:db8::4
`)
	for _, tc := range []struct{ peer, src string }{
		{"[2001:db8::a]:8080", "2001:db8::1"},
		{"198.51.100.1:443", "192.0.2.1"},
		{"exit.example.com:443", "192.0.2.1"},
	} {
		v := variant{Car: "tcp", Kind: "d", Label: "tcp", Peer: tc.peer}
		got := carrierRoutes(atTunnel, []variant{v}, false)
		if len(got) != 1 || got[0].Peer != tc.peer || got[0].Src != tc.src {
			t.Errorf("%s: %+v", tc.peer, got)
		}
		if a := probeArgs(v); !slices.Equal(a, []string{"-src-ip", tc.src}) {
			t.Errorf("%s regular test source: %v", tc.peer, a)
		}
	}
}

func TestCarrierRoutesPeerOnly(t *testing.T) {
	routeTestConfig(t, "peer-pool: 198.51.100.1,2001:db8::9\n")
	v := variant{Kind: "d", Label: "udp", Car: "udp", Peer: "198.51.100.1:8080"}
	got := carrierRoutes(atTunnel, []variant{v}, true)
	if len(got) != 2 || got[0].Peer != v.Peer || got[1].Peer != "[2001:db8::9]:8080" ||
		len(probeArgs(got[0])) != 0 || len(probeArgs(got[1])) != 0 {
		t.Fatalf("kernel-selected source: %+v", got)
	}
	NI.SrcIP = "[2001:db8::a]"
	got = carrierRoutes(atTunnel, []variant{v}, true)
	if len(got) != 1 || got[0].Src != "2001:db8::a" || got[0].Peer != "[2001:db8::9]:8080" {
		t.Fatalf("explicit IPv6 source: %+v", got)
	}
	if a := probeArgs(v); len(a) != 0 {
		t.Fatalf("IPv6 source leaked to IPv4 peer: %v", a)
	}
}

func TestCarrierRoutesLongIPv6Labels(t *testing.T) {
	const src = "2001:abcd:1111:2222:3333:4444:5555:6666"
	const peer = "2001:abcd:1111:2222:3333:4444:5555:7777"
	routeTestConfig(t, "src-ip: "+src+"\npeer-pool: "+peer+"\n")
	v := variant{Kind: "d", Label: "wss tls-frag mid-SNI", Car: "wss", Peer: "203.0.113.1:8443", Frag: "-1"}
	other := v
	other.Label, other.Frag = "wss tls-frag 40", "40"
	got := carrierRoutes(atTunnel, []variant{v, other}, true)
	if len(got) != 2 || got[0].Label == got[1].Label {
		t.Fatalf("ambiguous routes: %+v", got)
	}
	for _, row := range got {
		if len(row.Label) > 96 || !strings.Contains(row.Label, src) || !strings.Contains(row.Label, peer) {
			t.Errorf("long IPv6 label %q", row.Label)
		}
	}
}

func TestCarrierRoutesRejectIncompatibleRoutes(t *testing.T) {
	routeTestConfig(t, "src-ip: 2001:db8::1\npeer-pool: 198.51.100.1,2001:db8::2\n")
	rows := []variant{
		{Kind: "d", Car: "gre", Peer: "198.51.100.1"},
		{Kind: "d", Car: "ptcp", Peer: "198.51.100.1:8080"},
		{Kind: "d", Car: "tcp", Peer: "198.51.100.1:0"},
		{Kind: "d", Car: "udp", Peer: "198.51.100.1:65536"},
		{Kind: "d", Car: "tls", Peer: "198.51.100.1"},
	}
	for _, matrix := range []bool{false, true} {
		if got := carrierRoutes(atTunnel, rows, matrix); len(got) != 0 {
			t.Errorf("invalid ports or families in matrix=%v: %+v", matrix, got)
		}
	}
}
