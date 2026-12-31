package panel

// Entry pairing is independent of the Exit pairings. Only the peer can open
// its invitation. A single scepter.hello trades it for a private watp1 claim
// over the peer's pinned panel TLS connection. No panel login is exchanged.
import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/JohnWatsoon/WatTunnel/wat"
	"golang.org/x/crypto/chacha20poly1305"
)

const maxEntries = 32

type entryAddress struct {
	ID      string
	Address string
	Pin     string
}
type entryInvite struct {
	entryAddress
	Ticket string
}
type entryPeer struct {
	entryAddress
	Label string
	Claim string
}
type entryConfig struct {
	Label      string            `json:",omitempty"`
	ExitLabels map[string]string `json:",omitempty"`
	ID         string
	Incoming   string
	Invite     []byte
	Until      int64
	Peers      []entryPeer
}
type entries struct {
	mu       sync.Mutex
	pairing  sync.Mutex
	update   sync.Mutex // serialize fleet job admission
	file     string
	modTime  time.Time
	identity *tls.Certificate
	config   entryConfig
	err      error
	seen     map[string]int64
	cache    map[string]entryCache
	clients  map[entryAddress]*http.Client
}

func (e *entries) load(dir string) {
	e.cache = make(map[string]entryCache)
	e.clients = make(map[entryAddress]*http.Client)
	e.seen = make(map[string]int64)
	if dir == "" {
		return
	}
	e.file = filepath.Join(dir, "entries.json")
	fi, err := os.Stat(e.file)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		e.modTime = fi.ModTime()
	}
	b, err := os.ReadFile(e.file)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &e.config)
	}
	if err != nil {
		e.config = entryConfig{}
		e.err = err
	} else if e.config.ID != "" {
		// Losing this key requires another invitation. The browser panel
		// must still be usable so its owner can issue one.
		_ = e.loadIdentity(false)
	}
}

// reloadIfChanged refreshes entries.json when the CLI (wattun panel entry-token)
// writes a fresh invitation while the panel daemon is already running.
// Caller holds mu.
func (e *entries) reloadIfChanged() {
	if e.file == "" {
		return
	}
	fi, err := os.Stat(e.file)
	if err != nil || (!e.modTime.IsZero() && !fi.ModTime().After(e.modTime)) {
		return
	}
	b, err := os.ReadFile(e.file)
	if err != nil {
		return
	}
	var cfg entryConfig
	if json.Unmarshal(b, &cfg) != nil {
		return
	}
	e.config = cfg
	e.err = nil
	e.modTime = fi.ModTime()
	if e.config.ID != "" && e.identity == nil {
		_ = e.loadIdentity(false)
	}
}

// The public panel certificate can change its key automatically every
// few days (IP ACME). The pinned Entry certificate has a separate
// lifetime and shares the HTTPS listener through a private SNI name.
func entrySNI(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16]) + ".invalid"
}

func (e *entries) loadIdentity(create bool) error {
	if e.file == "" || e.err != nil {
		return errors.New("entry storage unavailable")
	}
	dir := filepath.Dir(e.file)
	cert, key := filepath.Join(dir, "entry.crt"), filepath.Join(dir, "entry.key")
	if create {
		if err := EnsureCert(cert, key, nil); err != nil {
			return err
		}
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return err
	}
	e.identity = &pair
	return nil
}

func (s *Server) panelCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if hello.ServerName != "" {
		e := &s.entries
		e.mu.Lock()
		e.reloadIfChanged()
		id, cert := e.config.ID, e.identity
		e.mu.Unlock()
		if cert != nil && id != "" && hello.ServerName == entrySNI(id) {
			return cert, nil
		}
	}
	return s.certs.get(hello)
}

// Caller holds mu. Publish changes only after the rename succeeds.
func (e *entries) save(cfg entryConfig) error {
	if e.err != nil || e.file == "" {
		return errors.New("entry storage unavailable")
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(e.file), ".entries-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), e.file); err != nil {
		return err
	}
	if fi, err := os.Stat(e.file); err == nil {
		e.modTime = fi.ModTime()
	}
	e.config = cfg
	return nil
}

func (e *entries) peer(id string) (entryPeer, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.config.Peers {
		if p.ID == id {
			return p, true
		}
	}
	return entryPeer{}, false
}

func entryPin(cert *x509.Certificate) string {
	hash := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(hash[:])
}

func (e *entries) client(a entryAddress) *http.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c := e.clients[a]; c != nil {
		return c
	}
	c := &http.Client{
		Timeout:       5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 5 * time.Second, TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, ServerName: entrySNI(a.ID),
			// The peer has a self-signed Entry certificate. Authenticate the
			// exact public key from the invitation before sending any bytes.
			InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || entryPin(cs.PeerCertificates[0]) != a.Pin {
					return errors.New("entry public key changed")
				}
				return nil
			},
		}},
	}
	// Unclaimed invitations must not grow the persistent connection pool.
	for _, p := range e.config.Peers {
		if p.entryAddress == a {
			e.clients[a] = c
			break
		}
	}
	return c
}

func parseInvite(token string) (entryInvite, bool) {
	var v entryInvite
	raw, ok := strings.CutPrefix(strings.TrimSpace(token), "wate1:")
	if !ok || len(raw) > 2048 {
		return v, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(b, &v) != nil {
		return v, false
	}
	addr, err := netip.ParseAddrPort(v.Address)
	pin, perr := hex.DecodeString(v.Pin)
	id, ierr := base64.RawURLEncoding.DecodeString(v.ID)
	return v, err == nil && addr.Port() != 0 && addr.Addr().Zone() == "" && !addr.Addr().IsUnspecified() && !addr.Addr().IsMulticast() &&
		perr == nil && len(pin) == 32 && ierr == nil && len(id) == 24 && v.Ticket != ""
}

func (e *entries) makeTokenLocked(address string) (string, int, error) {
	addr, err := netip.ParseAddrPort(strings.TrimSpace(address))
	if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || addr.Addr().IsUnspecified() || addr.Addr().IsMulticast() {
		return "", 400, errors.New("Give the IP and panel port reachable from the primary entry.")
	}
	if err := e.loadIdentity(true); err != nil {
		return "", 500, errors.New("Could not load the entry certificate.")
	}
	leaf, err := x509.ParseCertificate(e.identity.Certificate[0])
	if err != nil {
		return "", 500, errors.New("Cannot read the entry certificate.")
	}
	cfg := e.config
	if cfg.ID == "" {
		cfg.ID = RandToken(24)
	}
	cfg.Invite = make([]byte, 32)
	rand.Read(cfg.Invite)
	cfg.Until = time.Now().Add(10 * time.Minute).Unix()
	p := wat.PairingConfig{Ver: 1}
	p.Caps, _ = wat.CapFromName("full")
	rand.Read(p.UUID[:])
	rand.Read(p.Key[:])
	a, _ := chacha20poly1305.NewX(cfg.Invite)
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	v := entryInvite{entryAddress: entryAddress{cfg.ID, addr.String(), entryPin(leaf)}}
	ticket := a.Seal(nonce, nonce, []byte(p.Line()), []byte(cfg.ID))
	v.Ticket = base64.RawURLEncoding.EncodeToString(ticket)
	if e.save(cfg) != nil {
		return "", 500, errors.New("Could not save the invitation.")
	}
	raw, _ := json.Marshal(v)
	return "wate1:" + base64.RawURLEncoding.EncodeToString(raw), 200, nil
}

// MakeEntryToken creates a single-use 10-minute wate1: entry pairing token on
// disk (for CLI `wattun panel entry-token`). The running panel reloads it
// automatically on the next pairing handshake without needing a restart.
func MakeEntryToken(dataDir, address string) (string, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	var e entries
	e.load(dataDir)
	if e.err != nil {
		return "", e.err
	}
	tok, _, err := e.makeTokenLocked(address)
	return tok, err
}

func (s *Server) apiEntryToken(c *call) {
	var in struct{ Address string }
	if c.json(&in) != nil || s.be.Host().Role == "kharej" {
		c.fail(400, "Make an entry token on an entry server.")
		return
	}
	e := &s.entries
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reloadIfChanged()
	tok, code, err := e.makeTokenLocked(in.Address)
	if err != nil {
		c.fail(code, err.Error())
		return
	}
	s.audit(c, "entry token", "", "ok")
	c.ok(map[string]string{"token": tok})
}

func (e *entries) claim(ticket string) (string, bool) {
	// Caller holds mu, so even concurrent hello requests can claim only once.
	cfg := e.config
	if len(cfg.Invite) != 32 || time.Now().Unix() >= cfg.Until {
		return "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(ticket)
	a, _ := chacha20poly1305.NewX(cfg.Invite)
	n := a.NonceSize()
	if err != nil || len(b) < n {
		return "", false
	}
	plain, err := a.Open(nil, b[:n], b[n:], []byte(cfg.ID))
	if err != nil {
		return "", false
	}
	cfg.Invite, cfg.Until, cfg.Incoming = nil, 0, string(plain)
	if e.save(cfg) != nil {
		return "", false
	}
	return cfg.Incoming, true
}

func (s *Server) apiEntryRevoke(c *call) {
	e := &s.entries
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reloadIfChanged()
	cfg := e.config
	cfg.Invite, cfg.Until, cfg.Incoming = nil, 0, ""
	if e.save(cfg) != nil {
		c.fail(500, "Cannot revoke entry access.")
		return
	}
	s.audit(c, "entry access revoked", "", "ok")
	c.ok(map[string]bool{"ok": true})
}

// Caller holds mu. The primary has the empty ID in the panel, regardless
// of whether it has ever issued a pairing token of its own.
func (e *entries) primaryLabel() string {
	if e.config.Label != "" {
		return e.config.Label
	}
	return "Primary"
}

func (e *entries) labelTaken(id, label string) bool {
	// Keep the default available so the primary can always reset its name.
	if id != "" && (strings.EqualFold(label, "Primary") || strings.EqualFold(label, e.primaryLabel())) {
		return true
	}
	return slices.ContainsFunc(e.config.Peers, func(p entryPeer) bool {
		return p.ID != id && strings.EqualFold(p.Label, label)
	})
}

// Caller holds mu. The freshest route (and thus the card's host) can
// change between edits. Remove the old name even when editing via an alias.
func (e *entries) renamedExits(local entrySnapshot, id, label string) map[string]string {
	labels := maps.Clone(e.config.ExitLabels)
	if len(labels) > 0 {
		for _, x := range exitsForLabels(e.viewsLocked(local), local) {
			if !slices.Contains(x.keys, id) {
				continue
			}
			for _, key := range x.keys {
				delete(labels, key)
			}
		}
	}
	delete(labels, id)
	if label != "" {
		if labels == nil {
			labels = make(map[string]string)
		}
		labels[id] = label
	}
	return labels
}

func (s *Server) apiEntryRename(c *call) {
	var in struct {
		Kind      string
		ID, Label *string
	}
	if c.json(&in) != nil || in.ID == nil || in.Label == nil || (in.Kind != "entry" && in.Kind != "exit") {
		c.fail(400, "Give the server kind, ID and name.")
		return
	}
	id, label := *in.ID, strings.TrimSpace(*in.Label)
	if strings.IndexFunc(*in.Label, unicode.IsControl) >= 0 || utf8.RuneCountInString(label) > 48 {
		c.fail(400, "Use up to 48 characters without control characters.")
		return
	}
	e := &s.entries
	if in.Kind == "entry" {
		// Pairing checks uniqueness before making a network call.
		e.pairing.Lock()
		defer e.pairing.Unlock()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reloadIfChanged()
	cfg := e.config
	switch in.Kind {
	case "entry":
		if id != "" && label == "" {
			c.fail(400, "Give this entry a name.")
			return
		}
		if e.labelTaken(id, label) {
			c.fail(409, "That entry name is taken.")
			return
		}
		if id == "" {
			cfg.Label = label
		} else {
			i := slices.IndexFunc(cfg.Peers, func(p entryPeer) bool { return p.ID == id })
			if i < 0 {
				c.fail(404, "No such entry.")
				return
			}
			cfg.Peers = slices.Clone(cfg.Peers)
			cfg.Peers[i].Label = label
		}
	case "exit":
		if id == "" || id != strings.TrimSpace(id) || len(id) > 512 || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			c.fail(400, "Give the exit host or identity.")
			return
		}
		cfg.ExitLabels = e.renamedExits(entrySnapshot{Kharej: s.kharejSnap()}, id, label)
	}
	if e.save(cfg) != nil {
		c.fail(500, "Could not save the server name.")
		return
	}
	s.audit(c, in.Kind+" renamed", id, "ok")
	s.notifyOverview()
	c.ok(map[string]bool{"ok": true})
}

func (s *Server) apiEntryAdd(c *call) {
	s.entries.pairing.Lock()
	defer s.entries.pairing.Unlock()
	var in struct{ Token, Label string }
	if c.json(&in) != nil || !nameRe.MatchString(in.Label) || strings.EqualFold(in.Label, "primary") || s.be.Host().Role == "kharej" {
		c.fail(400, "Use a unique entry name with letters, digits, - or _ (up to 32).")
		return
	}
	v, ok := parseInvite(in.Token)
	if !ok {
		c.fail(400, "Paste an entry pairing token beginning with wate1:.")
		return
	}
	e := &s.entries
	// Caller holds mu. Check both before using the single-use invitation and
	// after the RPC, when the CLI may have replaced or reordered the peers.
	check := func() (int, string) {
		e.reloadIfChanged()
		cfg := e.config
		if cfg.ID == v.ID || e.err != nil || e.file == "" {
			return -1, "Cannot add this entry here."
		}
		i := slices.IndexFunc(cfg.Peers, func(p entryPeer) bool { return p.ID == v.ID })
		if i < 0 && len(cfg.Peers) >= maxEntries {
			return -1, "Too many entries."
		}
		if e.labelTaken(v.ID, in.Label) {
			return -1, "That entry name is taken."
		}
		return i, ""
	}
	e.mu.Lock()
	_, reason := check()
	e.mu.Unlock()
	if reason != "" {
		c.fail(409, reason)
		return
	}
	ctx, cancel := contextWithEntryTimeout(c.r.Context())
	defer cancel()
	p := entryPeer{entryAddress: v.entryAddress, Label: in.Label}
	out, err := e.rpc(ctx, p, "scepter.hello", map[string]any{"ticket": v.Ticket})
	if err != nil {
		c.fail(502, "Could not pair. Check the address, allowlist and token expiry.")
		return
	}
	p.Claim, _ = out["claim"].(string)
	if pair, err := wat.ParsePairingLine(p.Claim); err != nil || pair.Caps&wat.CapFull == 0 {
		c.fail(502, "Invalid claim.")
		return
	}
	// Another route can change the configuration during the network call.
	e.mu.Lock()
	defer e.mu.Unlock()
	i, reason := check()
	if reason != "" {
		c.fail(409, reason)
		return
	}
	cfg := e.config
	cfg.Peers = slices.Clone(cfg.Peers)
	if i >= 0 {
		old := cfg.Peers[i]
		defer e.drop(old)
		cfg.Peers[i] = p
	} else {
		cfg.Peers = append(cfg.Peers, p)
	}
	if e.save(cfg) != nil {
		c.fail(500, "Could not save the entry. Make another token to retry.")
		return
	}
	s.audit(c, "entry paired", p.Label, "ok")
	c.ok(map[string]string{"id": p.ID})
	go s.refreshEntry(p, true)
}

func (e *entries) drop(p entryPeer) {
	if cl := e.clients[p.entryAddress]; cl != nil {
		cl.CloseIdleConnections()
		delete(e.clients, p.entryAddress)
	}
	delete(e.cache, p.ID)
}

func (s *Server) apiEntryRemove(c *call) {
	s.entries.pairing.Lock()
	defer s.entries.pairing.Unlock()
	e := &s.entries
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reloadIfChanged()
	cfg := e.config
	for i, p := range cfg.Peers {
		if p.ID != c.arg[0] {
			continue
		}
		cfg.Peers = slices.Delete(slices.Clone(cfg.Peers), i, i+1)
		if e.save(cfg) != nil {
			c.fail(500, "Could not remove this entry.")
			return
		}
		e.drop(p)
		s.audit(c, "entry removed", p.Label, "ok")
		s.notifyOverview()
		c.ok(map[string]bool{"ok": true})
		return
	}
	c.fail(404, "No such entry.")
}
