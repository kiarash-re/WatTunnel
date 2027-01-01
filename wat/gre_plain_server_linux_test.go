package wat

import (
	"errors"
	"net"
	"syscall"
	"testing"
	"time"
)

func TestGREPlainServerOpen(t *testing.T) {
	for _, src := range []string{"127.0.0.1", "::", ""} {
		var calls []string
		r := &RawIPIO{}
		got, err := openGREPlainServer(src, func(ip string) (*RawIPIO, error) {
			calls = append(calls, ip)
			if len(calls) == 1 {
				return r, nil
			}
			return nil, &net.OpError{Op: "listen", Err: syscall.EAFNOSUPPORT}
		})
		if err != nil || got != r || calls[0] != src || (src != "" && len(calls) != 1) || (src == "" && (len(calls) != 2 || calls[1] != "::")) {
			t.Fatalf("src=%q calls=%v err=%v", src, calls, err)
		}
	}
	for _, fail := range []string{"", "::"} {
		got, err := openGREPlainServer("", func(ip string) (*RawIPIO, error) {
			if ip == fail {
				return nil, syscall.EPERM
			}
			return &RawIPIO{c: &net.IPConn{}}, nil
		})
		if got != nil || !errors.Is(err, syscall.EPERM) {
			t.Fatalf("failure on %q: %v %v", fail, got, err)
		}
	}
}

func TestGREPlainServerDestination(t *testing.T) {
	s := &grePlainServer{v4: &RawIPIO{}, v6: &RawIPIO{}}
	for _, a := range []net.Addr{nil, (*net.IPAddr)(nil), &net.IPAddr{}, &net.UDPAddr{}} {
		if s.SendTo(nil, 0, a) == nil || s.SendBatchTo(nil, nil, a) == nil {
			t.Fatalf("accepted %v", a)
		}
	}
	for ip, want := range map[string]*RawIPIO{"::ffff:127.0.0.1": s.v4, "::1": s.v6} {
		if got, err := s.socket(&net.IPAddr{IP: net.ParseIP(ip)}); err != nil || got != want {
			t.Fatalf("routing %s: %v", ip, err)
		}
	}
}

func TestGREPlainServerDualLoopback(t *testing.T) {
	key := []byte(t.Name())
	raw, err := NewGREPlainServer("", key)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skip("requires CAP_NET_RAW")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s, ok := raw.(*grePlainServer)
	if !ok {
		t.Skip("IPv6 unavailable")
	}
	if !s.CopiesOnSend() || !s.OwnsRecv() || s.Profile().MTU != 1348 {
		t.Fatal("unexpected dual carrier capabilities")
	}
	timer := time.AfterFunc(5*time.Second, func() { s.Close() })
	defer timer.Stop()
	clients := map[string]*RawIPIO{}
	sends := make(chan error, 2)
	for _, ip := range []string{"127.0.0.1", "::1"} {
		c, err := NewRawIPIOPlain(false, ip, "", key)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		clients[ip] = c
		go func() { sends <- c.Send([]byte(ip), 0) }()
	}
	for range 2 {
		if err := <-sends; err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string][]byte{}
	for range 2 {
		p, lane, src, err := raw.Recv()
		if err != nil {
			t.Fatal(err)
		}
		ip := src.String()
		if string(p) != ip || clients[ip] == nil || seen[ip] != nil {
			t.Fatalf("unexpected %q from %v", p, src)
		}
		seen[ip] = p
		if err := raw.SendTo(p, lane, src); err != nil {
			t.Fatal(err)
		}
		if err := s.SendBatchTo([][]byte{p, p}, nil, src); err != nil {
			t.Fatal(err)
		}
	}
	for ip, c := range clients {
		c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
		for range 3 {
			p, _, _, err := c.Recv()
			if err != nil || string(p) != ip {
				t.Fatalf("%s received %q: %v", ip, p, err)
			}
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Recv(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("closed receive: %v", err)
	}
}
