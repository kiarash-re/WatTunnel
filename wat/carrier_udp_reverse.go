package wat

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	mrand "math/rand/v2"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Reverse udp (3.0.0): the Iran client binds a UDP port and never sends first; the Kharej server sends it small
// "punch" datagrams from its own socket, and the client answers to whatever address the latest valid punch came from.
// A flow from Iran's point of view is then started by the foreign host, like an inbound TCP connection (the model of
// Backhaul-style reverse tunnels), so a filter that restricts what an Iran VPS may START towards foreign addresses
// never sees a new outbound flow. A punch is nonce(8) + HMAC(12) + 0-40 random bytes: no constant byte, and no
// session packet (33+ bytes, its first 20 bytes random) is mistaken for one except by a 2^-96 chance.

const (
	punchCore  = 20
	punchEvery = time.Second
)

func punchKey(psk []byte) []byte {
	h := sha256.Sum256(append([]byte("wattun punch v1\x00"), psk...))
	return h[:]
}

func makePunch(key []byte) []byte {
	b := make([]byte, punchCore+mrand.IntN(41))
	rand.Read(b)
	m := hmac.New(sha256.New, key)
	m.Write(b[:8])
	copy(b[8:punchCore], m.Sum(nil))
	return b
}

func isPunch(key, p []byte) bool {
	if len(p) < punchCore || len(p) > punchCore+40 {
		return false
	}
	m := hmac.New(sha256.New, key)
	m.Write(p[:8])
	return hmac.Equal(p[8:punchCore], m.Sum(nil)[:punchCore-8])
}

const punchSeenMax = 1024

// UDPReverseListener is the client PacketIO of a reverse udp tunnel.
type UDPReverseListener struct {
	c       *net.UDPConn
	key     []byte
	peer    atomic.Pointer[net.UDPAddr] // where the last valid punch came from (nil: none yet, so Send drops)
	authAt  atomic.Int64                // unix ns of the newest authenticated session packet from peer
	rbuf    []byte
	bx      *udpBatch
	dns     bool // DNS-shaped datagrams (dnsshape.go)
	dnsEdns bool // 3.3.8 opt-in: structurally complete DNS (EDNS0 OPT on the queries)
	seen    map[[8]byte]struct{}
	seenQ   [][8]byte
	addrs   addrCache // Recv goroutine only
}

// PeerAuthenticated records that a session packet authenticated from the current peer, locking out punch-replay
// address hijacks while the peer remains active.
func (u *UDPReverseListener) PeerAuthenticated(a net.Addr) {
	ua, ok := a.(*net.UDPAddr)
	if !ok {
		return
	}
	if cur := u.peer.Load(); cur != nil && cur.IP.Equal(ua.IP) && cur.Port == ua.Port {
		u.authAt.Store(time.Now().UnixNano())
	}
}

func (u *UDPReverseListener) seenPunch(nonce []byte) bool {
	if len(nonce) < 8 {
		return true
	}
	var k [8]byte
	copy(k[:], nonce[:8])
	if u.seen == nil {
		u.seen = make(map[[8]byte]struct{}, 64)
	}
	if _, dup := u.seen[k]; dup {
		return true
	}
	if len(u.seenQ) >= punchSeenMax {
		delete(u.seen, u.seenQ[0])
		u.seenQ = u.seenQ[1:]
	}
	u.seen[k] = struct{}{}
	u.seenQ = append(u.seenQ, k)
	return false
}

// SetDNS turns the DNS framing on or off; call it before the first Recv. Both ends must agree.
func (u *UDPReverseListener) SetDNS(on bool) { u.dns = on }

// SetDNSEdns turns the 3.3.8 EDNS0 framing on or off; call it before the first Recv. Both ends must agree.
func (u *UDPReverseListener) SetDNSEdns(on bool) { u.dnsEdns = on }

// NewUDPReverseListener binds addr (":4443") and waits for the server's punches.
func NewUDPReverseListener(addr string, psk []byte) (*UDPReverseListener, error) {
	la, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	c, err := net.ListenUDP("udp", la)
	if err != nil {
		return nil, err
	}
	c.SetReadBuffer(udpSockBuf)
	c.SetWriteBuffer(udpSockBuf)
	u := &UDPReverseListener{c: c, key: punchKey(psk), bx: newUDPBatch(c)}
	if u.bx == nil {
		u.rbuf = make([]byte, 65536)
	}
	return u, nil
}

func (u *UDPReverseListener) Send(p []byte, path int) error {
	dst := u.peer.Load()
	if dst == nil {
		return nil // nobody has punched yet: loss the session repairs once the server shows up
	}
	if u.dns {
		fs, done := dnsFramesOpt([][]byte{p}, false, nil, u.dnsEdns)
		defer done()
		p = fs[0]
	}
	_, err := u.c.WriteToUDPAddrPort(p, dst.AddrPort())
	return err
}

// SendBatch sends a burst to the punching server in one system call where the platform has sendmmsg (WAT_BATCH=1 or
// -batch on). Before 3.0.0 the upload of a reverse udp tunnel was one write per datagram whatever the setting, the one
// udp direction that could not batch.
func (u *UDPReverseListener) SendBatch(ps [][]byte, lanes []int) error {
	dst := u.peer.Load()
	if dst == nil {
		return nil // nobody has punched yet, as in Send
	}
	if u.dns {
		fs, done := dnsFramesOpt(ps, false, nil, u.dnsEdns)
		defer done()
		ps = fs
	}
	if u.bx != nil {
		return u.bx.send(ps, dst)
	}
	ap := dst.AddrPort()
	var first error
	for _, p := range ps {
		if _, err := u.c.WriteToUDPAddrPort(p, ap); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (u *UDPReverseListener) Recv() ([]byte, int, net.Addr, error) {
	var it [1]rxItem
	for {
		if n, err := u.recvBatch(it[:]); err != nil || n > 0 {
			return it[0].p, 0, it[0].src, err
		}
	}
}

// recvBatch hands the session every datagram one recvmmsg brought (UDPClient.recvBatch).
func (u *UDPReverseListener) recvBatch(dst []rxItem) (int, error) {
	if u.bx != nil {
		return u.bx.recvBatch(dst, u.unwrap)
	}
	n, a, err := u.c.ReadFromUDPAddrPort(u.rbuf)
	if err != nil {
		return 0, err
	}
	p, _, src := u.unwrap(u.rbuf[:n], u.addrs.get(a, false))
	if p == nil {
		return 0, nil
	}
	dst[0] = rxItem{p: p, src: src}
	return 1, nil
}

// unwrap handles punches itself and returns nil for them and for anything that is not from the punching server.
func (u *UDPReverseListener) unwrap(p []byte, src net.Addr) ([]byte, int, net.Addr) {
	ua, ok := src.(*net.UDPAddr)
	if !ok {
		return nil, 0, nil
	}
	if u.dns {
		if p = dnsStrip(p); p == nil {
			return nil, 0, nil
		}
	}
	cur := u.peer.Load()
	same := cur != nil && cur.IP.Equal(ua.IP) && cur.Port == ua.Port
	if isPunch(u.key, p) {
		if u.seenPunch(p[:8]) || same {
			return nil, 0, nil
		}
		// While the pinned peer is actively delivering authenticated session packets, ignore punches from other
		// addresses (blocks stale punch-replay hijacks while preserving re-homing once silent).
		if cur != nil {
			if at := u.authAt.Load(); at != 0 && time.Since(time.Unix(0, at)) < 10*time.Second {
				return nil, 0, nil
			}
		}
		u.peer.Store(ua)
		return nil, 0, nil
	}
	if !same {
		return nil, 0, nil // not from the punching server: the session would reject it anyway
	}
	return p, 0, src
}

func (u *UDPReverseListener) CopiesOnSend() bool { return true }
func (u *UDPReverseListener) SetPeer(net.Addr)   {}
func (u *UDPReverseListener) Profile() Profile   { return udpProfile }
func (u *UDPReverseListener) Close() error       { return u.c.Close() }

// Addr is the bound address (useful with port 0).
func (u *UDPReverseListener) Addr() net.Addr { return u.c.LocalAddr() }

// UDPReverseServer is the server RawIO of a reverse udp tunnel: a normal UDPServer that also punches towards the
// client's address until the tunnel is closed.
type UDPReverseServer struct {
	*UDPServer
	peers        *peerSet
	targets      []punchTarget
	cur, punches int // owned by the punch loop
	stop         chan struct{}
	cancel       context.CancelFunc
	once         sync.Once
}

// SetDNS frames the punches too, so call it right after NewUDPReverseServer (a punch sent before it is unframed and
// the listener ignores it; the next one, about a second later, is framed).
func (r *UDPReverseServer) SetDNS(on bool) { r.UDPServer.SetDNS(on) }

func resolvePeerUDP(ctx context.Context, peer string) (*net.UDPAddr, bool) {
	host, portStr, err := net.SplitHostPort(peer)
	if err != nil {
		return nil, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, false
	}
	if ip := net.ParseIP(host); ip != nil {
		return &net.UDPAddr{IP: ip, Port: port}, true
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(rctx, host)
	if err != nil || len(ips) == 0 {
		return nil, false
	}
	return &net.UDPAddr{IP: ips[0].IP, Port: port, Zone: ips[0].Zone}, false
}

type punchTarget struct {
	addr       atomic.Pointer[net.UDPAddr]
	rxAt       atomic.Int64
	staticIP   bool // DNS cache, owned by the punch loop
	resolvedAt time.Time
}

// SetPeerMode selects round-robin punches or ordered failover.
func (r *UDPReverseServer) SetPeerMode(mode string) { r.peers.SetMode(mode) }

// Recv tracks replies independently so traffic on a live backup cannot mask
// an unanswered primary probe. Prefer an exact match when peers share an IP,
// while still accepting a NAT port change as the single-peer server does.
func (r *UDPReverseServer) Recv() ([]byte, int, net.Addr, error) {
	p, lane, src, err := r.UDPServer.Recv()
	if ua, ok := src.(*net.UDPAddr); ok && len(r.targets) > 1 {
		match := -1
		for i := range r.targets {
			a := r.targets[i].addr.Load()
			if a != nil && a.IP.Equal(ua.IP) {
				match = i
				if a.Port == ua.Port {
					break
				}
			}
		}
		if match >= 0 {
			r.targets[match].rxAt.Store(time.Now().UnixNano())
		}
	}
	return p, lane, src, err
}

// nextPunch returns -1 while the current peer is talking. Give the last
// punch a full interval to elicit a reply before deciding that a peer failed.
func (r *UDPReverseServer) nextPunch(now time.Time) int {
	recent := func(at int64) bool {
		return at != 0 && now.Sub(time.Unix(0, at)) <= 2*punchEvery
	}
	if len(r.targets) == 1 {
		if recent(r.rxAt.Load()) {
			return -1
		}
		return 0
	}
	if !r.peers.ordered() {
		for i := range r.targets {
			if recent(r.targets[i].rxAt.Load()) {
				r.cur, r.punches = i, 0
				return -1
			}
		}
		if r.punches > 0 {
			r.cur = (r.cur + 1) % len(r.targets)
		}
		r.punches = 1
		return r.cur
	}
	active := recent(r.targets[r.cur].rxAt.Load())
	if active {
		r.peers.mark(r.cur, true)
		r.punches = 0
	}
	if r.punches >= 5 {
		r.peers.mark(r.cur, false)
		r.cur, r.punches = r.peers.order(0)[0], 0
	} else if r.peers.primaryReady(r.cur) {
		r.cur, r.punches = 0, 0
	} else if active {
		return -1
	}
	r.punches++
	return r.cur
}

// NewUDPReverseServer binds listen (the source port of punches and replies)
// and punches the comma-separated client addresses in peer.
func NewUDPReverseServer(listen, peer string, psk []byte) (*UDPReverseServer, error) {
	us, err := NewUDPServer(listen)
	if err != nil {
		return nil, err
	}
	addrs, err := SplitPeers(peer)
	if err != nil {
		addrs = []string{peer}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &UDPReverseServer{UDPServer: us, peers: newPeerSet(addrs), targets: make([]punchTarget, len(addrs)),
		stop: make(chan struct{}), cancel: cancel}
	key := punchKey(psk)
	go func() {
		for {
			if i := r.nextPunch(time.Now()); i >= 0 {
				t := &r.targets[i]
				ra := t.addr.Load()
				if !t.staticIP && (ra == nil || time.Since(t.resolvedAt) >= 30*time.Second) {
					if addr, isLiteral := resolvePeerUDP(ctx, addrs[i]); addr != nil {
						ra, t.staticIP, t.resolvedAt = addr, isLiteral, time.Now()
						t.addr.Store(ra)
						if len(addrs) == 1 {
							us.watch.Store(ra)
						}
					}
				}
				if ra != nil {
					pk := makePunch(key)
					if us.dns.Load() {
						pk = dnsFrame(nil, pk, true)
					}
					us.c.WriteToUDP(pk, ra)
				}
			}
			select {
			case <-r.stop:
				return
			case <-time.After(time.Duration(float64(punchEvery) * (0.6 + 0.8*mrand.Float64()))):
			}
		}
	}()
	return r, nil
}

func (r *UDPReverseServer) Close() error {
	r.once.Do(func() {
		r.cancel()
		close(r.stop)
	})
	return r.UDPServer.Close()
}
