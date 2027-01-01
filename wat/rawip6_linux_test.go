//go:build linux

package wat

import (
	"bytes"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/bpf"
)

func TestRawIP6Filter(t *testing.T) {
	r := &RawIPIO{gre: true, noKey: true, ipv6: true, hdrBytes: 32}
	r.key, r.in, r.sport = rawIPIdent([]byte("filter"))
	frame := r.frame(nil, []byte("hello"))
	v4 := &RawIPIO{gre: true, noKey: true, in: r.in, sport: r.sport}
	if !bytes.Equal(frame, v4.frame(nil, []byte("hello"))) || r.Profile().MTU != 1348 {
		t.Fatal("unexpected frame or MTU")
	}
	vm, err := bpf.NewVM(rawIP6Filter(r.in[1]))
	if err != nil {
		t.Fatal(err)
	}
	check := func(p []byte, want bool) {
		t.Helper()
		n, err := vm.Run(p)
		if err != nil || (n != 0) != want {
			t.Fatalf("filter %x: %d %v", p, n, err)
		}
	}
	check(frame, true)
	for i := 0; i <= 32; i++ {
		if i < 24 {
			check(frame[:i], false)
		}
		if r.unframe(frame[:i]) != nil {
			t.Fatalf("accepted short frame %d", i)
		}
	}
	for _, i := range []int{0, 1, 2, 3, 20, 23} {
		bad := bytes.Clone(frame)
		bad[i] ^= 1
		check(bad, false)
	}
	check(append(make([]byte, 40), frame...), false)
	r.server = true
	check(r.frame(nil, []byte("reply")), false)
}

func TestRawIP6InvalidAddresses(t *testing.T) {
	for _, tc := range []struct {
		server    bool
		peer, src string
	}{
		{false, "::1", "127.0.0.1"}, {false, "127.0.0.1", "::"}, {false, "::1", "bad"},
		{false, "bad", "::"}, {false, "", ""}, {false, "::", ""}, {true, "", "bad"},
	} {
		if r, err := NewRawIPIOPlain(tc.server, tc.peer, tc.src, nil); err == nil {
			r.Close()
			t.Fatalf("accepted %+v", tc)
		} else if _, ok := err.(*net.OpError); ok {
			t.Fatalf("reached socket for %+v: %v", tc, err)
		}
	}
	if r, err := NewRawIPIOUnkeyed(false, "::1", "", nil); err == nil {
		r.Close()
		t.Fatal("kernel tunnel accepted IPv6")
	}
}

func TestRawIP6PlainLoopback(t *testing.T) {
	for _, batch := range []string{"0", "1"} {
		for _, tc := range []struct {
			peer, bind string
			v6         bool
		}{
			{"127.0.0.1", "", false}, {"::1", "::", true}, {"::1", "::1", true},
		} {
			t.Run(batch+"/"+tc.peer+"/"+tc.bind, func(t *testing.T) {
				t.Setenv("WAT_BATCH", batch)
				key := []byte(t.Name())
				srv, err := NewRawIPIOPlain(true, "", tc.bind, key)
				if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
					t.Skip("requires CAP_NET_RAW")
				}
				if tc.v6 && (errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EPROTONOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL)) {
					t.Skip("IPv6 unavailable")
				}
				if err != nil {
					t.Fatal(err)
				}
				defer srv.Close()
				srcIP := ""
				if tc.bind == "::1" {
					srcIP = tc.bind
				}
				cli, err := NewRawIPIOPlain(false, tc.peer, srcIP, key)
				if err != nil {
					t.Fatal(err)
				}
				defer cli.Close()
				if got := cli.ActiveLocalIP(); got != srcIP {
					t.Fatalf("bound source %q, want %q", got, srcIP)
				}
				for _, r := range []*RawIPIO{srv, cli} {
					wantBatch := batch == "1"
					if r.ipv6 != tc.v6 || (r.rx != nil) != wantBatch || (r.tx != nil) != wantBatch {
						t.Fatal("wrong family or batch mode")
					}
					if err := r.c.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
						t.Fatal(err)
					}
				}
				if err := cli.SendBatch([][]byte{[]byte("ping")}, nil); err != nil {
					t.Fatal(err)
				}
				var items [2]rxItem
				n, err := srv.recvBatch(items[:])
				if err != nil || n != 1 || string(items[0].p) != "ping" {
					t.Fatalf("ping: %d %v %v", n, items, err)
				}
				if err := srv.SendBatchTo([][]byte{[]byte("pong")}, nil, items[0].src); err != nil {
					t.Fatal(err)
				}
				p, _, src, err := cli.Recv()
				if err != nil || string(p) != "pong" || !src.(*net.IPAddr).IP.Equal(net.ParseIP(tc.peer)) {
					t.Fatalf("pong: %q %v %v", p, src, err)
				}
			})
		}
	}
}
