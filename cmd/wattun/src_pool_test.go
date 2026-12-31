package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

func TestBindList(t *testing.T) {
	for input, want := range map[string][]string{
		"": {"0.0.0.0"}, "0.0.0.0": {"0.0.0.0"}, "127.0.0.1": {"127.0.0.1"},
		" 192.0.2.1, [2001:db8::1], [::1]:,192.0.2.1 ": {"192.0.2.1", "2001:db8::1", "::1"},
	} {
		if got := parseBindList(input); !slices.Equal(got, want) {
			t.Errorf("%q got %v want %v", input, got, want)
		}
	}
}

func TestSrcPoolRoutes(t *testing.T) {
	sources, err := parseSrcPool("[2001:db8::1], 192.0.2.2,2001:db8:0::1,192.0.2.1")
	if err != nil || !slices.Equal(sources, []string{"2001:db8::1", "192.0.2.2", "192.0.2.1"}) {
		t.Fatalf("%v %v", sources, err)
	}
	if _, err := parseSrcPool("192.0.2.2,bad"); err == nil {
		t.Fatal("accepted invalid IP")
	}
	const v4 = "192.0.2.10:443"
	const v6 = "[2001:db8::10]:443"
	want := []sourceRoute{{sources[0], v6}, {sources[1], v4}, {sources[2], v4}}
	for _, tc := range []struct {
		fallback, four, six string
		expected            []sourceRoute
	}{
		{"192.0.2.11:443", v4, v6, want}, {v4, "", v6, want}, {v6, v4, "", want}, {v4, "", "2001:db8::10", want}, {v6, "192.0.2.10", "", want}, {v4, "", "", want[1:]}, {v6, "", "", want[:1]}, {"", v6, v4, nil},
	} {
		if got := sourceRoutes(sources, tc.fallback, tc.four, tc.six, true); !slices.Equal(got, tc.expected) {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}

func TestSrcPoolMode(t *testing.T) {
	for _, mode := range []string{"active-backup", "adaptive", "balanced"} {
		if err := validateSrcPoolMode(mode); err != nil {
			t.Error(err)
		}
	}
	for _, mode := range []string{"", "replicate", "unknown"} {
		if validateSrcPoolMode(mode) == nil {
			t.Errorf("accepted %q", mode)
		}
	}
}

func TestMatchSourceForCarrier(t *testing.T) {
	pool := []string{"2a14:ec00:4:3::a8d:f3c7", "193.228.168.149", "193.228.168.150"}
	if got := matchSourceForCarrier("2a14:ec00:4:3::a8d:f3c7", pool, "152.53.171.40", true); got != "193.228.168.149" {
		t.Fatalf("v4Only with v6 src got %q want 193.228.168.149", got)
	}
	if got := matchSourceForCarrier("", pool, "152.53.171.40", true); got != "193.228.168.149" {
		t.Fatalf("v4Only with empty src got %q want 193.228.168.149", got)
	}
	if got := matchSourceForCarrier("2a14:ec00:4:3::a8d:f3c7", []string{"2a14:ec00:4:3::a8d:f3c7"}, "152.53.171.40", true); got != "" {
		t.Fatalf("v4Only with v6-only pool got %q want empty auto", got)
	}
	if got := matchSourceForCarrier("193.228.168.149", pool, "[2a0a:4cc0:2000:a29f::1]:15564", false); got != "2a14:ec00:4:3::a8d:f3c7" {
		t.Fatalf("v6 peer with v4 src got %q want 2a14:ec00:4:3::a8d:f3c7", got)
	}
}

func TestSrcPoolHostname(t *testing.T) {
	pool := []string{"127.0.0.1"}
	if got := matchSourceForCarrier("", pool, "localhost:443", false); got != pool[0] {
		t.Fatalf("hostname source = %q, want %q", got, pool[0])
	}
	if got := matchSourceForCarrier("127.0.0.2", pool, "localhost", false); got != "127.0.0.2" {
		t.Fatalf("explicit hostname source overridden: %q", got)
	}
	for _, udp := range []bool{false, true} {
		want := "localhost:443"
		if udp {
			want = "127.0.0.1:443"
		}
		got := sourceRoutes(pool, "[::1]:443", "localhost", "", udp)
		if !slices.Equal(got, []sourceRoute{{pool[0], want}}) {
			t.Errorf("udp=%t: routes %v, want peer %q", udp, got, want)
		}
	}
}

func TestBindDualStack(t *testing.T) {
	for _, binds := range []string{"0.0.0.0,::", "::,127.0.0.1"} {
		t.Run(binds, func(t *testing.T) {
			tcpPort, udpPort := "0", "0"
			for _, host := range parseBindList(binds) {
				ln, err := listenFwdTCP(t.Context(), net.JoinHostPort(host, tcpPort), true)
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				tcpPort = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
				ul, err := listenFwdUDP(t.Context(), net.JoinHostPort(host, udpPort), true)
				if err != nil {
					t.Fatal(err)
				}
				defer ul.Close()
				udpPort = strconv.Itoa(ul.LocalAddr().(*net.UDPAddr).Port)
				for _, addr := range []net.Addr{ln.Addr(), ul.LocalAddr()} {
					got, _, err := net.SplitHostPort(addr.String())
					if err != nil || got != host {
						t.Fatalf("bound %v, want host %s", addr, host)
					}
				}
			}
		})
	}
}

func TestBindReleasedOnStartupFailure(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		args       []string
	}{
		{"partial client bond", "udp socket", []string{"-mode", "client", "-reverse", "-carrier", "tcp+udp", "-listen-udp", "bad"}},
		{"partial server bond", "udp socket", []string{"-mode", "server", "-carrier", "tcp+udp", "-listen-udp", "bad"}},
		{"carrier", "pairing:", []string{"-mode", "server", "-carrier", "tcp", "-pairing", "watp1:bad"}},
		{"server", "bad -kernel-forward", []string{"-mode", "server", "-carrier", "tcp", "-kernel-forward", "bad"}},
		{"client", "bad -map", []string{"-mode", "client", "-carrier", "tcp", "-reverse", "-map", "bad"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
			args := append([]string{"-key", "retry-test", "-listen", addr, "-pairing", "false"}, tc.args...)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := runTunnel(ctx, args, tunnelRunOpts{daemonMode: true, logf: func(string, ...any) {}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("startup error = %v, want %q", err, tc.want)
			}
			ln, err := net.Listen("tcp4", addr)
			if err != nil {
				t.Fatalf("retry while daemon context is still live: %v", err)
			}
			ln.Close()
		})
	}
}

func TestSrcPoolSessionSetup(t *testing.T) {
	for _, tc := range []struct {
		src, pool, peer string
		sessions, conns int
	}{
		{"auto", "127.0.0.1", "127.0.0.1", 2, wat.HostProfile().ConnsFor(2)},
		{"[::1]", "", "::1", 2, wat.HostProfile().ConnsFor(2)},
		{"::1", "127.0.0.1", "127.0.0.1", 2, wat.HostProfile().ConnsFor(2)},
		{"", "127.0.0.1,::1", "127.0.0.1", 1, wat.HostProfile().DefaultPoolConns / 2},
	} {
		t.Run(tc.src+"-"+tc.pool, func(t *testing.T) {
			peer, err := net.ListenPacket("udp", net.JoinHostPort(tc.peer, "0"))
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			args := []string{"-mode", "client", "-carrier", "udp", "-key", "test-key", "-peer", peer.LocalAddr().String(),
				"-sessions", "2", "-src-ip", tc.src, "-src-pool", tc.pool, "-pairing", "false", "-map", "bad"}
			var startup string
			err = runTunnel(t.Context(), args, tunnelRunOpts{daemonMode: true, logf: func(f string, a ...any) {
				if strings.HasPrefix(f, "wattun %s up") {
					startup = fmt.Sprintf(f, a...)
				}
			}})
			want := fmt.Sprintf("conns %d, sessions %d)", tc.conns, tc.sessions)
			if err == nil || !strings.Contains(err.Error(), "bad -map") || !strings.Contains(startup, want) {
				t.Fatalf("startup = %q, err = %v, want %q before map validation", startup, err, want)
			}
		})
	}
}

func TestPairingClaimLatestOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claims")
	first, rotated := testPairingLine("full"), testPairingLine("manage")
	for _, line := range []string{first, first, rotated, rotated, first} {
		if err := addClaim(path, line); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != strings.Join([]string{first, rotated, first, ""}, "\n") {
		t.Fatalf("expected just the three credential changes, read error %v", err)
	}
}

func TestSrcPoolPeerMode(t *testing.T) {
	for _, tc := range []struct {
		mode, pool string
		server     bool
		want       string
	}{
		{"", "active-backup", true, "active-backup"},
		{"", "adaptive", true, "adaptive"},
		{"", "active-backup", false, ""},
		{"balanced", "active-backup", true, "balanced"},
		{"adaptive", "balanced", true, "adaptive"},
		{"active-backup", "balanced", true, "active-backup"},
	} {
		got, err := effectivePeerMode(tc.mode, tc.pool, tc.server)
		if err != nil || got != tc.want {
			t.Errorf("%+v: mode %q, err %v", tc, got, err)
		}
	}
	path := filepath.Join(t.TempDir(), "peer.yml")
	args := []string{"-config", path, "-mode", "server", "-carrier", "udp", "-reverse", "-key", "test",
		"-listen", "127.0.0.1:0", "-peer", "127.0.0.1:1,127.0.0.1:2", "-pairing", "false", "-kernel-forward", "bad"}
	for _, tc := range []struct{ yaml, flag, want string }{
		{"adaptive", "", "bad -kernel-forward"},
		{"replicate", "", "invalid -peer-mode"},
		{"replicate", "balanced", "bad -kernel-forward"},
		{"balanced", "unknown", "invalid -peer-mode"},
	} {
		if err := os.WriteFile(path, []byte("peer-mode: "+tc.yaml+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		argv := args
		if tc.flag != "" {
			argv = append(argv, "-peer-mode", tc.flag)
		}
		err := runTunnel(t.Context(), argv, tunnelRunOpts{daemonMode: true, logf: func(string, ...any) {}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%+v: got %v", tc, err)
		}
	}
}

func TestSrcPoolBondSourceRoutes(t *testing.T) {
	bases := []string{"udp", "h2c-rev", "tcp", "tls-rev", "gre-tcp"}
	sources := []string{"192.0.2.1", "192.0.2.2", "2001:db8::1"}
	peers := map[string]string{"udp": "192.0.2.10:44,[2001:db8::10]:44", "tcp": "192.0.2.11:45"}
	peerFor := func(leg string) string {
		if _, ok := peers[leg]; !ok {
			t.Fatalf("unexpected expansion of %q", leg)
		}
		return peers[leg]
	}
	got := bondSourceRoutes(bases, sources, false, false, peerFor, "", "")
	if len(got) != 2 || !slices.Equal(got["udp"], []sourceRoute{
		{sources[0], "192.0.2.10:44"}, {sources[1], "192.0.2.10:44"}, {sources[2], "[2001:db8::10]:44"},
	}) || !slices.Equal(got["tcp"], []sourceRoute{{sources[0], peers["tcp"]}, {sources[1], peers["tcp"]}}) {
		t.Fatalf("routes %+v", got)
	}
	for _, tc := range []struct {
		server, reverse bool
		pool            []string
	}{
		{true, false, sources}, {false, true, sources}, {false, false, sources[:1]},
	} {
		if routes := bondSourceRoutes(bases, tc.pool, tc.server, tc.reverse, peerFor, "", ""); len(routes) > 0 {
			t.Errorf("%+v: unexpected expansion %v", tc, routes)
		}
	}
}

func TestSrcPoolMixedBond(t *testing.T) {
	budget := wat.HostProfile().DefaultPoolConns
	for _, tc := range []struct {
		carriers, pool, peerV6, labels string
		conns                          int
	}{
		{"udp+h2c-rev+tls-rev", "127.0.0.1,::1", "[::1]:4443", "udp@127.0.0.1 + udp@::1 + h2c-rev + tls-rev", budget},
		{"udp+h2c-rev+tls-rev", "::1,2001:db8::1", "", "udp + h2c-rev + tls-rev", budget},
		{"tcp:up+h2c-rev", "127.0.0.1,::1", "[::1]:4443", "tcp@127.0.0.1:up + tcp@::1:up + h2c-rev", max(1, budget/2)},
	} {
		args := []string{"-mode", "client", "-carrier", tc.carriers, "-key", "test",
			"-listen", "127.0.0.1:0", "-peer", "127.0.0.1:4443", "-peer-v6", tc.peerV6,
			"-src-ip", "127.0.0.1", "-src-pool", tc.pool, "-sessions", "3", "-pairing", "false", "-map", "bad"}
		var startup, labels string
		err := runTunnel(t.Context(), args, tunnelRunOpts{daemonMode: true, logf: func(f string, a ...any) {
			switch {
			case strings.HasPrefix(f, "wattun %s up"):
				startup = fmt.Sprintf(f, a...)
			case strings.HasPrefix(f, "bonded carriers:"):
				labels = fmt.Sprintf(f, a...)
			}
		}})
		want := fmt.Sprintf("conns %d, sessions 1)", tc.conns)
		if err == nil || !strings.Contains(err.Error(), "bad -map") || !strings.Contains(startup, want) || labels != "bonded carriers: "+tc.labels {
			t.Fatalf("pool %q: startup %q labels %q err %v", tc.pool, startup, labels, err)
		}
	}
}
