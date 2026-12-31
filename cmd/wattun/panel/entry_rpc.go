package panel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

const entryLimit = 16 << 20

func contextWithEntryTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 8*time.Second)
}

// Use a fresh proof for each HTTPS request. The panel TLS connection
// replaces the data tunnel's session, so derive the proof input from the
// request (including its random id). The pairing key never goes on the wire.
func entryProof(pair *wat.PairingConfig, raw []byte) string {
	sum := sha256.Sum256(raw)
	// The 64-bit session id selects a Scepter proof. Bind the full payload
	// too, so authentication never relies on a truncated message digest.
	proof := wat.ScepterProof(pair, binary.BigEndian.Uint64(sum[:8]))
	mac := hmac.New(sha256.New, []byte(proof))
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

var errEntry = errors.New("entry did not answer")

func (e *entries) rpc(ctx context.Context, p entryPeer, cmd string, args map[string]any) (map[string]any, error) {
	q := wat.ScepterRequest{V: 1, ID: RandToken(18), TS: time.Now().Unix(), TTL: 60, Cmd: cmd, Args: args}
	raw, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+p.Address+"/"+p.ID+"/", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cmd != "scepter.hello" {
		pair, err := wat.ParsePairingLine(p.Claim)
		if err != nil {
			return nil, errEntry
		}
		req.Header.Set("Authorization", "Bearer "+entryProof(pair, raw))
	}
	res, err := e.client(p.entryAddress).Do(req)
	if err != nil {
		return nil, errEntry
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errEntry
	}
	var reply wat.ScepterResponse
	if json.NewDecoder(io.LimitReader(res.Body, entryLimit*2)).Decode(&reply) != nil || reply.ID != q.ID || reply.Code != wat.CodeOK {
		return nil, errEntry
	}
	return reply.Params, nil
}

func (e *entries) authorize(r *http.Request, raw []byte, q wat.ScepterRequest) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reloadIfChanged()
	if e.config.ID == "" || r.URL.Path != "/"+e.config.ID+"/" {
		return "", false
	}
	if q.Cmd == "scepter.hello" {
		ticket, _ := q.Args["ticket"].(string)
		return e.claim(ticket)
	}
	pair, err := wat.ParsePairingLine(e.config.Incoming)
	if err != nil || pair.Caps&wat.CapFull == 0 || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+entryProof(pair, raw))) {
		return "", false
	}
	now := time.Now().Unix()
	if q.TTL != 60 || q.TS < now-60 || q.TS > now+60 {
		return "", false
	}
	for id, until := range e.seen {
		if until < now {
			delete(e.seen, id)
		}
	}
	if _, seen := e.seen[q.ID]; seen || len(e.seen) >= 8192 {
		return "", false
	}
	e.seen[q.ID] = q.TS + 60
	return "", true
}

// The endpoint has its own unguessable prefix. It shares the allowlist
// and disguise, but neither accepts nor issues browser session cookies.
func (s *Server) entryRPC(w http.ResponseWriter, r *http.Request, ip string) {
	e := &s.entries
	e.mu.Lock()
	e.reloadIfChanged()
	id := e.config.ID
	e.mu.Unlock()
	if id == "" || r.TLS == nil || r.URL.Path != "/"+id+"/" || r.Method != "POST" {
		notFound(w, r)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512<<10))
	var q wat.ScepterRequest
	if err != nil || json.Unmarshal(raw, &q) != nil || q.V != 1 || len(q.ID) != 24 {
		notFound(w, r)
		return
	}
	claim, ok := e.authorize(r, raw, q)
	if !ok {
		notFound(w, r)
		return
	}
	reply := wat.ScepterResponse{ID: q.ID, Seq: uint64(s.ovSeq.Load())}
	switch q.Cmd {
	case "scepter.hello":
		s.audit(&call{ip: ip}, "entry claimed", "", "ok")
		reply.Params = map[string]any{"claim": claim, "ver": wat.Version, "caps": "full"}
	case "entry.live":
		s.entryActive.Store(time.Now().Unix())
		s.liveMu.Lock()
		rows := make([]*liveRow, 0, len(s.live))
		for _, row := range s.live {
			rows = append(rows, row)
		}
		s.liveMu.Unlock()
		reply.Params = map[string]any{"tunnels": rows}
	case "entry.overview":
		reply.Params = map[string]any{"snapshot": s.localOverview()}
	case "entry.call":
		reply.Params, reply.Code = s.entryCall(r, ip, q.Args)
	default:
		reply.Code = wat.CodeUnknownCmd
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, reply)
}

// Only the listed operations are delegated, including a single Entry
// update, server tools and backups. Both ends check the table. Account
// changes, restore, enrollment and recursive forwarding are never
// available over this link.
func entryRoute(pattern string) bool {
	switch pattern {
	case "update", "update-check", "new", "bulk", "kharej-add", "local-ips", "ip-roles", "ipv6/test", "jobs", "jobs/*", "jobs/*/ctl", "traffic", "traffic.csv", "throughput", "uptime", "speedtests", "hosts", "procs", "alerts", "schedule", "audit", "server-tool", "backups", "backups/*/download", "backups/*/delete":
		return true
	}
	return strings.HasPrefix(pattern, "tunnels/*/") || strings.HasPrefix(pattern, "kharej/*/")
}

type entryResult struct {
	header http.Header
	status int
	bytes.Buffer
}

func (v *entryResult) Header() http.Header  { return v.header }
func (v *entryResult) WriteHeader(code int) { v.status = code }

func (s *Server) entryCall(r *http.Request, ip string, args map[string]any) (map[string]any, int) {
	method, _ := args["method"].(string)
	path, _ := args["path"].(string)
	body, _ := args["body"].(string)
	query, _ := args["query"].(string)
	if len(body) > 64<<10 || len(query) > 8192 {
		return nil, wat.CodeTooLarge
	}
	for _, rt := range routes {
		if rt.method != method || !entryRoute(rt.pattern) {
			continue
		}
		arg, ok := match(rt.pattern, path)
		if !ok {
			continue
		}
		req := &http.Request{Method: method, URL: &url.URL{Path: path, RawQuery: query}}
		v := &entryResult{header: http.Header{}, status: 200}
		c := &call{w: v, r: req.WithContext(r.Context()), sess: &session{User: "paired entry"}, ip: ip, arg: arg, body: []byte(body)}
		rt.h(s, c)
		if v.Len() > entryLimit {
			return nil, wat.CodeTooLarge
		}
		return map[string]any{"body": base64.StdEncoding.EncodeToString(v.Bytes()), "status": v.status, "disposition": v.header.Get("Content-Disposition")}, wat.CodeOK
	}
	return nil, wat.CodeDenied
}

func (s *Server) proxyEntry(c *call, rt route, path, id string) {
	p, ok := s.entries.peer(id)
	if !ok || !entryRoute(rt.pattern) {
		c.fail(404, "No such entry or operation.")
		return
	}
	body := c.body
	if len(body) > 0 {
		// Reauthentication belongs to this panel alone. Forward only the
		// action fields, including the peer's own last-link confirmation.
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			c.fail(400, "Bad request.")
			return
		}
		for key := range fields {
			if strings.EqualFold(key, "password") || strings.EqualFold(key, "code") {
				delete(fields, key)
			}
		}
		body, _ = json.Marshal(fields)
	}
	out, err := s.entries.rpc(c.r.Context(), p, "entry.call", map[string]any{"method": rt.method, "path": path, "query": c.r.URL.RawQuery, "body": string(body)})
	status, _ := out["status"].(float64)
	data, _ := out["body"].(string)
	b, decodeErr := base64.StdEncoding.DecodeString(data)
	if rt.tier != tierRead {
		result := "ok"
		if err != nil || decodeErr != nil {
			result = "no answer"
		} else if status >= 400 {
			result = "HTTP " + strconv.Itoa(int(status))
		}
		s.audit(c, "entry "+rt.method+" "+path, p.Label, result)
		if result == "ok" {
			go s.refreshEntry(p, true)
		}
	}
	if err != nil || decodeErr != nil || status < 200 || status > 599 {
		c.fail(502, "No answer from "+p.Label+".")
		return
	}
	// Never let a peer choose an executable content type on the primary.
	switch rt.pattern {
	case "traffic.csv", "kharej/*/backup", "backups/*/download":
		if d, ok := out["disposition"].(string); ok && strings.HasPrefix(d, "attachment;") {
			c.w.Header().Set("Content-Disposition", d)
		}
		c.w.Header().Set("Content-Type", "application/octet-stream")
	default:
		c.w.Header().Set("Content-Type", "application/json")
	}
	c.w.WriteHeader(int(status))
	c.w.Write(b)
}
