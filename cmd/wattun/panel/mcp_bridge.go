package panel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// MCPPeerEntry exposes only the public fields of a paired entry.
type MCPPeerEntry struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

func mcpPeer(p entryPeer) MCPPeerEntry {
	return MCPPeerEntry{ID: p.ID, Label: p.Label, URL: "https://" + p.Address}
}

func MCPListPeers(dataDir string) []MCPPeerEntry {
	var e entries
	e.load(dataDir)
	peers := make([]MCPPeerEntry, 0, len(e.config.Peers))
	for _, p := range e.config.Peers {
		peers = append(peers, mcpPeer(p))
	}
	return peers
}

// MCPRPC forwards a panel API request through the authenticated entry channel.
func MCPRPC(ctx context.Context, dataDir, entryQuery, method, apiPath string, body any) (status int, raw json.RawMessage, peer MCPPeerEntry, err error) {
	var e entries
	e.load(dataDir)
	if e.err != nil {
		return 0, nil, peer, e.err
	}
	p, ok := e.peer(entryQuery)
	if !ok && entryQuery != "" {
		for _, candidate := range e.config.Peers {
			if strings.EqualFold(candidate.Label, entryQuery) {
				p, ok = candidate, true
				break
			}
		}
	}
	if !ok {
		return 0, nil, peer, fmt.Errorf("unknown entry %q", entryQuery)
	}
	peer = mcpPeer(p)
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return 0, nil, peer, err
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(payload, &fields); err != nil {
			return 0, nil, peer, err
		}
		for key := range fields {
			if strings.EqualFold(key, "password") || strings.EqualFold(key, "code") {
				delete(fields, key)
			}
		}
		payload, _ = json.Marshal(fields)
	}
	path, query, _ := strings.Cut(apiPath, "?")
	path = strings.TrimPrefix(strings.TrimPrefix(path, "/"), "api/")
	if method == "GET" && (path == "overview" || path == "live") {
		cmd := "entry." + path
		out, err := e.rpc(ctx, p, cmd, nil)
		if err != nil {
			return 0, nil, peer, err
		}
		var target any = out
		if path == "overview" {
			target = out["snapshot"]
		}
		raw, err = json.Marshal(target)
		if err != nil {
			return 0, nil, peer, err
		}
		return 200, raw, peer, nil
	}
	out, err := e.rpc(ctx, p, "entry.call", map[string]any{"method": method, "path": path, "query": query, "body": string(payload)})
	if err != nil {
		return 0, nil, peer, err
	}
	code, _ := out["status"].(float64)
	data, ok := out["body"].(string)
	raw, err = base64.StdEncoding.DecodeString(data)
	if !ok || err != nil || code < 200 || code > 599 {
		return 0, nil, peer, errEntry
	}
	return int(code), raw, peer, nil
}

func MCPAppendAudit(dataDir, action, target, result string) {
	s := Server{dataDir: dataDir}
	s.audit(&call{sess: &session{User: "mcp"}}, action, target, result)
}
