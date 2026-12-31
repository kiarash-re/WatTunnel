package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/mgr"
	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
	"github.com/JohnWatsoon/WatTunnel/internal/sysutil"
)

const mcpReadOnlyErrMsg = "MCP server is in read-only mode — turn off Read-only mode in Panel Settings → Assistant / MCP to enable control actions"

var (
	mcpControlNameRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)
	mcpControlLabelRe = regexp.MustCompile(`^[A-Za-z0-9 :./_+()·-]{1,64}$`)

	mcpValidActions   = map[string]bool{"start": true, "stop": true, "restart": true}
	mcpValidBondModes = map[string]bool{"balanced": true, "adaptive": true, "active-backup": true, "replicate": true}
	mcpValidRevLegs   = map[string]bool{"tcp": true, "tls": true, "ws": true, "wss": true, "h2": true, "h2c": true, "grpc": true}
	mcpValidPortOps   = map[string]bool{"add": true, "remove": true, "limit": true, "reset_quota": true}
	mcpValidPeriods   = map[string]bool{"": true, "day": true, "week": true, "month": true}
)

// Injectable seams so unit tests run 100% deterministically without systemd, disk, or network.
var (
	mcpPanelConfPathFn = mcpDefaultPanelConfPath
	mcpPanelDataDirFn  = mcpDefaultPanelDataDir

	mcpReadOnlyCheck    = panel.MCPReadOnlyFile
	mcpControlPeerRPC   = panel.MCPRPC
	mcpControlListPeers = panel.MCPListPeers
	mcpAuditAppend      = panel.MCPAppendAudit

	mcpLocalUnitAction    = defaultMCPLocalUnitAction
	mcpLocalCarrierMute   = defaultMCPLocalCarrierMute
	mcpLocalBondMode      = defaultMCPLocalBondMode
	mcpLocalSetTunnelIPs  = defaultMCPLocalSetTunnelIPs
	mcpLocalBondLeg       = defaultMCPLocalBondLeg
	mcpLocalPortManage    = defaultMCPLocalPortManage
	mcpLocalSpeedtest     = defaultMCPLocalSpeedtest
	mcpLocalChangeCarrier = defaultMCPLocalChangeCarrier
	mcpLocalUpdate        = defaultMCPLocalUpdate
)

func mcpDefaultPanelConfPath() string {
	conf := mgr.P.Conf
	if conf == "" {
		conf = "/etc/wattun"
	}
	return filepath.Join(conf, "panel.conf")
}

func mcpDefaultPanelDataDir() string {
	prefix := mgr.P.Prefix
	if prefix == "" {
		prefix = "wattun"
	}
	return filepath.Join("/var/lib", prefix, "panel")
}

// checkMCPWriteAllowed enforces the live read-only gate before any control action executes.
func checkMCPWriteAllowed(forceReadOnly bool) error {
	if forceReadOnly || mcpReadOnlyCheck(mcpPanelConfPathFn()) {
		return errors.New(mcpReadOnlyErrMsg)
	}
	return nil
}

func controlAnn() *mcpToolAnnotation {
	return &mcpToolAnnotation{
		ReadOnlyHint:    false,
		DestructiveHint: false,
		IdempotentHint:  false,
		OpenWorldHint:   false,
	}
}

// mcpControlToolDefs returns the 9 MCP v2 control tool definitions with strict JSON schemas.
func mcpControlToolDefs() []mcpToolDef {
	entryProp := map[string]any{
		"type":        "string",
		"description": "Optional peer entry ID or label to forward this action to. Omit to run on this local server.",
	}
	tunnelProp := map[string]any{
		"type":        "string",
		"description": "Tunnel name (or masked alias like tunnel-1).",
	}

	return []mcpToolDef{
		{
			Name:        "tunnel_action",
			Description: "Start, stop, or restart a tunnel on this server or a paired peer entry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"action": map[string]any{
						"type":        "string",
						"enum":        []string{"start", "stop", "restart"},
						"description": "Lifecycle action to perform on the tunnel.",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel", "action"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "carrier_mute",
			Description: "Mute or unmute a carrier path on a bonded tunnel (live, no restart).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"path": map[string]any{
						"type":        "string",
						"description": "Bonded carrier path name (e.g. udp, tls, tcp-rev).",
					},
					"mute": map[string]any{
						"type":        "boolean",
						"description": "True to mute the path, false to unmute it.",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel", "path", "mute"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "bond_mode",
			Description: "Set the bonding mode of a multi-carrier tunnel and restart it to apply.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"balanced", "adaptive", "active-backup", "replicate"},
						"description": "Bonding scheduler mode.",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel", "mode"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "set_tunnel_ips",
			Description: "Update IP binding, source IP / source pool, or dual-stack peer addresses for a tunnel and restart it.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"src_ip": map[string]any{
						"type":        "string",
						"description": "Optional single source IPv4/IPv6 address (empty string clears it).",
					},
					"src_pool": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional list of source IP addresses for source-IP pooling.",
					},
					"src_pool_mode": map[string]any{
						"type":        "string",
						"enum":        []string{"", "active-backup", "adaptive", "balanced"},
						"description": "Optional source pool selection mode.",
					},
					"src_pool_spread": map[string]any{
						"type":        "boolean",
						"description": "Optional flag to spread reverse bond legs across the source pool.",
					},
					"bind": map[string]any{
						"type":        "string",
						"description": "Optional comma-separated listen bind IP addresses.",
					},
					"peer_ip": map[string]any{
						"type":        "string",
						"description": "Optional single exit/peer IPv4 or IPv6 address (preserves existing tunnel port).",
					},
					"peer_pool": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional ordered list of exit/peer IPv4/IPv6 addresses (or ip:port) for exit failover/load-balancing.",
					},
					"peer_pool_mode": map[string]any{
						"type":        "string",
						"enum":        []string{"", "active-backup", "adaptive", "balanced"},
						"description": "Optional exit/peer pool selection mode.",
					},
					"peer_v4": map[string]any{
						"type":        "string",
						"description": "Optional IPv4 peer host or host:port override.",
					},
					"peer_v6": map[string]any{
						"type":        "string",
						"description": "Optional IPv6 peer host or [host]:port override.",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "bond_leg",
			Description: "Add or remove a reverse carrier leg on a paired entry tunnel.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"op": map[string]any{
						"type":        "string",
						"enum":        []string{"add", "remove"},
						"description": "Whether to add or remove the reverse leg.",
					},
					"carrier": map[string]any{
						"type":        "string",
						"enum":        []string{"tcp", "tls", "ws", "wss", "h2", "h2c", "grpc"},
						"description": "Pool carrier for the reverse leg.",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel", "op", "carrier"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "port_manage",
			Description: "Add or remove forwarded ports, set per-port rate/quota limits, or reset a port's quota counter.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"op": map[string]any{
						"type":        "string",
						"enum":        []string{"add", "remove", "limit", "reset_quota"},
						"description": "Port management operation.",
					},
					"ports": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Port mapping specs for add/remove (e.g. 443, 8443:443, 53/udp).",
					},
					"port": map[string]any{
						"type":        "string",
						"description": "Single port number (1-65535) for limit or reset_quota.",
					},
					"rate": map[string]any{
						"type":        "string",
						"description": "Optional rate limit for limit op (e.g. 10mbit, 5MB, or 0 to clear).",
					},
					"quota": map[string]any{
						"type":        "string",
						"description": "Optional traffic quota for limit op (e.g. 50G, 500MB, or 0 to clear).",
					},
					"period": map[string]any{
						"type":        "string",
						"enum":        []string{"month", "week", "day"},
						"description": "Optional quota reset period for limit op.",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel", "op"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "speedtest",
			Description: "Run a bidirectional (download + upload) speed test on an active entry tunnel.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"entry":  entryProp,
				},
				"required":             []string{"tunnel"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "change_carrier",
			Description: "Atomically switch a non-bonded entry tunnel to a different carrier on both entry and exit servers (with automatic rollback on failure).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": tunnelProp,
					"carrier": map[string]any{
						"type":        "string",
						"description": "Target non-auto carrier (e.g. udp, tcp, tls, ws, wss, h2, h2c, grpc, icmp, gre, ipip).",
					},
					"entry": entryProp,
				},
				"required":             []string{"tunnel", "carrier"},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
		{
			Name:        "update_fleet",
			Description: "Update WatTunnel across all paired entries and this server, this server only, or a single peer entry.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "Update target: \"all\" (default), \"local\", or a peer entry ID/label.",
					},
				},
				"additionalProperties": false,
			},
			Annotations: controlAnn(),
		},
	}
}

// resolveTunnelName resolves a masked alias (e.g. tunnel-1) to its real local tunnel name.
func (s *mcpServer) resolveTunnelName(tunnel string) string {
	tunnel = strings.TrimSpace(tunnel)
	if tunnel == "" {
		return ""
	}
	if s != nil && s.data != nil {
		s.seedTunnels()
	}
	if s != nil && s.mask != nil {
		return s.mask.ResolveTunnel(tunnel)
	}
	return tunnel
}

func (s *mcpServer) maskTunnelOut(real string) string {
	if s != nil && s.mask != nil {
		return s.mask.MaskTunnel(real)
	}
	return real
}

func (s *mcpServer) maskTextOut(text string) string {
	text = redactControlSecrets(text)
	if s != nil && s.mask != nil {
		return s.mask.MaskText(text)
	}
	return text
}

// redactControlSecrets strips WatTunnel tokens, pairing credentials, auth headers, and
// secret fields unconditionally so raw secrets never appear in MCP control responses.
func redactControlSecrets(s string) string {
	if s == "" {
		return s
	}
	s = reWatToken.ReplaceAllString(s, "wat1:[REDACTED]")
	s = reWatPairing.ReplaceAllString(s, "watp1:[REDACTED]")
	s = reWatEntry.ReplaceAllString(s, "wate1:[REDACTED]")
	s = reTelegram.ReplaceAllString(s, "${1}[REDACTED]")
	s = reAuthHeader.ReplaceAllString(s, "${1}[REDACTED]")
	s = reSecretJSON.ReplaceAllString(s, `${1}"[REDACTED]"`)
	s = reSecretKV.ReplaceAllString(s, "${1}${2}[REDACTED]")
	return s
}

func sanitizeControlValue(v any) any {
	switch x := v.(type) {
	case string:
		return redactControlSecrets(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			lk := strings.ToLower(k)
			if lk == "token" || lk == "psk" || lk == "secret" || lk == "password" || lk == "passwd" || lk == "key" || lk == "auth" || lk == "totp" || lk == "claim" || lk == "tg_bot_token" {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = sanitizeControlValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeControlValue(item)
		}
		return out
	default:
		return v
	}
}

func mcpAuditResult(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}

func isControlToolName(name string) bool {
	switch name {
	case "tunnel_action", "carrier_mute", "bond_mode", "set_tunnel_ips",
		"bond_leg", "port_manage", "speedtest", "change_carrier", "update_fleet":
		return true
	default:
		return false
	}
}

// dispatchControlTool executes one of the 9 MCP v2 control tools.
// Returns (result, handled, err). If name is not a control tool, handled is false.
func (s *mcpServer) dispatchControlTool(ctx context.Context, name string, args map[string]any, forceReadOnly bool) (res any, handled bool, err error) {
	if !isControlToolName(name) {
		return nil, false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if args == nil {
		args = map[string]any{}
	}

	target := mcpControlAuditTarget(name, args)
	defer func() {
		mcpAuditAppend(mcpPanelDataDirFn(), "mcp:"+name, target, mcpAuditResult(err))
	}()

	if err = checkMCPWriteAllowed(forceReadOnly); err != nil {
		return nil, true, err
	}

	switch name {
	case "tunnel_action":
		res, target, err = s.ctrlTunnelAction(ctx, args)
	case "carrier_mute":
		res, target, err = s.ctrlCarrierMute(ctx, args)
	case "bond_mode":
		res, target, err = s.ctrlBondMode(ctx, args)
	case "set_tunnel_ips":
		res, target, err = s.ctrlSetTunnelIPs(ctx, args)
	case "bond_leg":
		res, target, err = s.ctrlBondLeg(ctx, args)
	case "port_manage":
		res, target, err = s.ctrlPortManage(ctx, args)
	case "speedtest":
		res, target, err = s.ctrlSpeedtest(ctx, args)
	case "change_carrier":
		res, target, err = s.ctrlChangeCarrier(ctx, args)
	case "update_fleet":
		res, target, err = s.ctrlUpdateFleet(ctx, args)
	}
	if err != nil {
		return nil, true, err
	}
	return sanitizeControlValue(res), true, nil
}

func mcpControlAuditTarget(name string, args map[string]any) string {
	if name == "update_fleet" {
		t, _ := mcpArgString(args, "target")
		t = strings.TrimSpace(t)
		if t == "" {
			return "all"
		}
		return t
	}
	tun, _ := mcpArgString(args, "tunnel")
	entry, _ := mcpArgString(args, "entry")
	tun = strings.TrimSpace(tun)
	entry = strings.TrimSpace(entry)
	if entry != "" && tun != "" {
		return entry + "/" + tun
	}
	if entry != "" {
		return entry
	}
	return tun
}

func mcpArgString(args map[string]any, key string) (string, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func mcpArgBool(args map[string]any, key string) (bool, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func mcpArgStringSlice(args map[string]any, key string) ([]string, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch x := v.(type) {
	case []string:
		return slices.Clone(x), true, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, true, fmt.Errorf("%s must be an array of strings", key)
			}
			out = append(out, s)
		}
		return out, true, nil
	default:
		return nil, true, fmt.Errorf("%s must be an array of strings", key)
	}
}

func (s *mcpServer) resolveControlTunnel(args map[string]any) (tunnel, entry, auditTarget string, err error) {
	rawTun, _ := mcpArgString(args, "tunnel")
	rawTun = strings.TrimSpace(rawTun)
	if rawTun == "" {
		return "", "", "", fmt.Errorf("missing required parameter: tunnel")
	}
	entry, _ = mcpArgString(args, "entry")
	entry = strings.TrimSpace(entry)

	if entry == "" {
		tunnel = s.resolveTunnelName(rawTun)
	} else {
		tunnel = rawTun
	}
	if !mcpControlNameRe.MatchString(tunnel) {
		return "", entry, mcpControlAuditTarget("", args), fmt.Errorf("invalid tunnel name: %q", rawTun)
	}
	if entry != "" {
		auditTarget = entry + "/" + tunnel
	} else {
		auditTarget = tunnel
	}
	return tunnel, entry, auditTarget, nil
}

func (s *mcpServer) callPeerControl(ctx context.Context, entry, method, apiPath string, body any) (map[string]any, error) {
	status, raw, peer, err := mcpControlPeerRPC(ctx, mcpPanelDataDirFn(), entry, method, apiPath, body)
	if err != nil {
		return nil, fmt.Errorf("peer %q RPC failed: %w", entry, err)
	}

	var decoded any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	if status < 200 || status >= 300 {
		if m, ok := decoded.(map[string]any); ok {
			if msg, _ := m["error"].(string); msg != "" {
				return nil, fmt.Errorf("peer %q rejected request (HTTP %d): %s", peerLabel(peer, entry), status, redactControlSecrets(msg))
			}
		}
		return nil, fmt.Errorf("peer %q rejected request (HTTP %d)", peerLabel(peer, entry), status)
	}

	out := map[string]any{
		"ok":    true,
		"entry": peerLabel(peer, entry),
	}
	if decoded != nil {
		out["response"] = sanitizeControlValue(decoded)
	}
	return out, nil
}

func peerLabel(p panel.MCPPeerEntry, fallback string) string {
	if p.Label != "" {
		return p.Label
	}
	if p.ID != "" {
		return p.ID
	}
	return fallback
}

// ---- Tool 1: tunnel_action ----

func (s *mcpServer) ctrlTunnelAction(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	action, _ := mcpArgString(args, "action")
	action = strings.TrimSpace(action)
	if !mcpValidActions[action] {
		return nil, target, fmt.Errorf("invalid action %q: must be start, stop, or restart", action)
	}
	if entry != "" {
		res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/"+action, nil)
		return res, target, err
	}
	if err := mcpLocalUnitAction(tunnel, action); err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":     true,
		"tunnel": s.maskTunnelOut(tunnel),
		"action": action,
	}, target, nil
}

// ---- Tool 2: carrier_mute ----

func (s *mcpServer) ctrlCarrierMute(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	path, _ := mcpArgString(args, "path")
	path = strings.TrimSpace(path)
	if path == "" || !mcpControlLabelRe.MatchString(path) {
		return nil, target, fmt.Errorf("invalid carrier path: %q", path)
	}
	mute, ok := mcpArgBool(args, "mute")
	if !ok {
		return nil, target, fmt.Errorf("missing required boolean parameter: mute")
	}
	if entry != "" {
		res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/mute", map[string]any{
			"path": path,
			"mute": mute,
		})
		return res, target, err
	}
	if err := mcpLocalCarrierMute(ctx, tunnel, path, mute); err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":     true,
		"tunnel": s.maskTunnelOut(tunnel),
		"path":   path,
		"mute":   mute,
	}, target, nil
}

// ---- Tool 3: bond_mode ----

func (s *mcpServer) ctrlBondMode(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	mode, _ := mcpArgString(args, "mode")
	mode = strings.TrimSpace(mode)
	if !mcpValidBondModes[mode] {
		return nil, target, fmt.Errorf("invalid bond mode %q: must be balanced, adaptive, active-backup, or replicate", mode)
	}
	if entry != "" {
		res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/bond-mode", map[string]any{
			"mode": mode,
		})
		return res, target, err
	}
	if err := mcpLocalBondMode(ctx, tunnel, mode); err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":     true,
		"tunnel": s.maskTunnelOut(tunnel),
		"mode":   mode,
	}, target, nil
}

// ---- Tool 4: set_tunnel_ips ----

type mcpTunnelIPUpdate struct {
	HasSrcIP         bool
	SrcIP            string
	HasSrcPool       bool
	SrcPool          []string
	HasSrcPoolMode   bool
	SrcPoolMode      string
	HasSrcPoolSpread bool
	SrcPoolSpread    bool
	HasBind          bool
	Bind             string
	HasPeerIP        bool
	PeerIP           string
	HasPeerPool      bool
	PeerPool         []string
	HasPeerPoolMode  bool
	PeerPoolMode     string
	HasPeerV4        bool
	PeerV4           string
	HasPeerV6        bool
	PeerV6           string
}

func (u mcpTunnelIPUpdate) empty() bool {
	return !u.HasSrcIP && !u.HasSrcPool && !u.HasSrcPoolMode && !u.HasSrcPoolSpread && !u.HasBind && !u.HasPeerIP && !u.HasPeerPool && !u.HasPeerPoolMode && !u.HasPeerV4 && !u.HasPeerV6
}

func parseTunnelIPUpdate(args map[string]any) (mcpTunnelIPUpdate, error) {
	var u mcpTunnelIPUpdate

	if raw, exists := args["src_ip"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("src_ip must be a string")
		}
		norm, valid := sysutil.NormalizeSrcIP(sv)
		if !valid {
			return u, fmt.Errorf("invalid src_ip: %q", sv)
		}
		u.HasSrcIP, u.SrcIP = true, norm
	}

	if pool, exists, err := mcpArgStringSlice(args, "src_pool"); err != nil {
		return u, err
	} else if exists {
		norm, ok := panel.NormalizePool(pool)
		if !ok {
			return u, fmt.Errorf("invalid src_pool: every entry must be a valid IPv4 or IPv6 address")
		}
		u.HasSrcPool, u.SrcPool = true, norm
	}

	if raw, exists := args["src_pool_mode"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("src_pool_mode must be a string")
		}
		if !panel.ValidPoolMode(sv) {
			return u, fmt.Errorf("invalid src_pool_mode %q: must be \"\", active-backup, adaptive, or balanced", sv)
		}
		u.HasSrcPoolMode, u.SrcPoolMode = true, sv
	}

	if raw, exists := args["src_pool_spread"]; exists {
		bv, ok := raw.(bool)
		if !ok {
			return u, fmt.Errorf("src_pool_spread must be a boolean")
		}
		u.HasSrcPoolSpread, u.SrcPoolSpread = true, bv
	}

	if raw, exists := args["bind"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("bind must be a string")
		}
		norm, ok := panel.NormalizeBind(sv)
		if !ok {
			return u, fmt.Errorf("invalid bind list: %q", sv)
		}
		u.HasBind, u.Bind = true, norm
	}

	if raw, exists := args["peer_ip"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("peer_ip must be a string")
		}
		u.HasPeerIP, u.PeerIP = true, strings.TrimSpace(sv)
	}

	if pool, exists, err := mcpArgStringSlice(args, "peer_pool"); err != nil {
		return u, err
	} else if exists {
		u.HasPeerPool, u.PeerPool = true, pool
	}

	if raw, exists := args["peer_pool_mode"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("peer_pool_mode must be a string")
		}
		u.HasPeerPoolMode, u.PeerPoolMode = true, strings.TrimSpace(sv)
	}

	if raw, exists := args["peer_v4"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("peer_v4 must be a string")
		}
		u.HasPeerV4, u.PeerV4 = true, strings.TrimSpace(sv)
	}

	if raw, exists := args["peer_v6"]; exists {
		sv, ok := raw.(string)
		if !ok {
			return u, fmt.Errorf("peer_v6 must be a string")
		}
		u.HasPeerV6, u.PeerV6 = true, strings.TrimSpace(sv)
	}

	if u.empty() {
		return u, fmt.Errorf("at least one IP setting must be provided")
	}

	// Validate peer_v4/peer_v6 and full TunnelIPConfig consistency via panel.TunnelIPConfig.Normalize.
	cfg := panel.TunnelIPConfig{
		Bind:         u.Bind,
		SrcPool:      u.SrcPool,
		SrcPoolMode:  u.SrcPoolMode,
		PeerIP:       u.PeerIP,
		PeerPool:     u.PeerPool,
		PeerPoolMode: u.PeerPoolMode,
		PeerV4:       u.PeerV4,
		PeerV6:       u.PeerV6,
	}
	if err := cfg.Normalize(); err != nil {
		return u, err
	}
	u.Bind = cfg.Bind
	u.SrcPool = cfg.SrcPool
	u.SrcPoolMode = cfg.SrcPoolMode
	u.PeerIP = cfg.PeerIP
	u.PeerPool = cfg.PeerPool
	u.PeerPoolMode = cfg.PeerPoolMode
	u.PeerV4 = cfg.PeerV4
	u.PeerV6 = cfg.PeerV6
	return u, nil
}

func (s *mcpServer) ctrlSetTunnelIPs(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	upd, err := parseTunnelIPUpdate(args)
	if err != nil {
		return nil, target, err
	}
	if entry != "" {
		setMap := map[string]string{}
		if upd.HasSrcIP {
			setMap["src-ip"] = upd.SrcIP
		}
		if upd.HasBind {
			setMap["bind"] = upd.Bind
		}
		if upd.HasSrcPool {
			setMap["src-pool"] = strings.Join(upd.SrcPool, ",")
		}
		if upd.HasSrcPoolMode {
			setMap["src-pool-mode"] = upd.SrcPoolMode
		}
		if upd.HasSrcPoolSpread {
			if upd.SrcPoolSpread {
				setMap["src-pool-spread"] = "true"
			} else {
				setMap["src-pool-spread"] = "false"
			}
		}
		if upd.HasPeerIP {
			setMap["peer-ip"] = upd.PeerIP
		}
		if upd.HasPeerPool {
			setMap["peer-pool"] = strings.Join(upd.PeerPool, ",")
		}
		if upd.HasPeerPoolMode {
			setMap["peer-pool-mode"] = upd.PeerPoolMode
		}
		if upd.HasPeerV4 {
			setMap["peer-v4"] = upd.PeerV4
		}
		if upd.HasPeerV6 {
			setMap["peer-v6"] = upd.PeerV6
		}
		res, err := s.callPeerControl(ctx, entry, "PUT", "tunnels/"+tunnel+"/settings", map[string]any{
			"set": setMap,
		})
		return res, target, err
	}
	if err := mcpLocalSetTunnelIPs(tunnel, upd); err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":     true,
		"tunnel": s.maskTunnelOut(tunnel),
	}, target, nil
}

// ---- Tool 5: bond_leg ----

func (s *mcpServer) ctrlBondLeg(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	op, _ := mcpArgString(args, "op")
	op = strings.TrimSpace(op)
	if op != "add" && op != "remove" {
		return nil, target, fmt.Errorf("invalid op %q: must be add or remove", op)
	}
	carrier, _ := mcpArgString(args, "carrier")
	carrier = strings.TrimSpace(carrier)
	if !mcpValidRevLegs[carrier] {
		return nil, target, fmt.Errorf("invalid carrier %q: must be one of tcp, tls, ws, wss, h2, h2c, grpc", carrier)
	}
	if entry != "" {
		toolOp := "addrev"
		if op == "remove" {
			toolOp = "delrev"
		}
		res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/tool", map[string]any{
			"op":      toolOp,
			"carrier": carrier,
		})
		return res, target, err
	}
	if err := mcpLocalBondLeg(ctx, tunnel, op, carrier); err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":      true,
		"tunnel":  s.maskTunnelOut(tunnel),
		"op":      op,
		"carrier": carrier,
	}, target, nil
}

// ---- Tool 6: port_manage ----

type mcpPortManageReq struct {
	Op      string
	Ports   []string
	Port    string
	PortNum int
	Rate    string
	Quota   string
	Period  string
}

func (s *mcpServer) ctrlPortManage(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	op, _ := mcpArgString(args, "op")
	op = strings.TrimSpace(op)
	if !mcpValidPortOps[op] {
		return nil, target, fmt.Errorf("invalid op %q: must be add, remove, limit, or reset_quota", op)
	}

	req := mcpPortManageReq{Op: op}
	switch op {
	case "add", "remove":
		ports, exists, err := mcpArgStringSlice(args, "ports")
		if err != nil {
			return nil, target, err
		}
		var cleaned []string
		for _, p := range ports {
			p = strings.TrimSpace(p)
			if p != "" {
				cleaned = append(cleaned, p)
			}
		}
		if !exists || len(cleaned) == 0 {
			return nil, target, fmt.Errorf("ports is required and must be non-empty for op %q", op)
		}
		req.Ports = cleaned
	case "limit":
		port, _ := mcpArgString(args, "port")
		port = strings.TrimSpace(port)
		pn, err := strconv.Atoi(port)
		if err != nil || pn < 1 || pn > 65535 {
			return nil, target, fmt.Errorf("invalid port %q: must be 1-65535", port)
		}
		period, _ := mcpArgString(args, "period")
		period = strings.TrimSpace(period)
		if !mcpValidPeriods[period] {
			return nil, target, fmt.Errorf("invalid period %q: must be day, week, or month", period)
		}
		rate, _ := mcpArgString(args, "rate")
		quota, _ := mcpArgString(args, "quota")
		req.Port = port
		req.PortNum = pn
		req.Rate = strings.TrimSpace(rate)
		req.Quota = strings.TrimSpace(quota)
		req.Period = period
	case "reset_quota":
		port, _ := mcpArgString(args, "port")
		port = strings.TrimSpace(port)
		pn, err := strconv.Atoi(port)
		if err != nil || pn < 1 || pn > 65535 {
			return nil, target, fmt.Errorf("invalid port %q: must be 1-65535", port)
		}
		req.Port = port
		req.PortNum = pn
	}

	if entry != "" {
		switch op {
		case "add", "remove":
			res, err := s.callPeerControl(ctx, entry, "PUT", "tunnels/"+tunnel+"/ports", map[string]any{
				"ports": req.Ports,
				"op":    op,
			})
			return res, target, err
		case "limit":
			res, err := s.callPeerControl(ctx, entry, "PUT", "tunnels/"+tunnel+"/limit", map[string]any{
				"port":   req.Port,
				"rate":   req.Rate,
				"quota":  req.Quota,
				"period": req.Period,
			})
			return res, target, err
		case "reset_quota":
			res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/quota-reset", map[string]any{
				"port": req.PortNum,
			})
			return res, target, err
		}
	}

	if err := mcpLocalPortManage(tunnel, req); err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":     true,
		"tunnel": s.maskTunnelOut(tunnel),
		"op":     op,
	}, target, nil
}

// ---- Tool 7: speedtest ----

func (s *mcpServer) ctrlSpeedtest(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	if entry != "" {
		res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/speedtest", map[string]any{
			"mb": 10,
		})
		return res, target, err
	}
	down, up, err := mcpLocalSpeedtest(tunnel)
	if err != nil {
		return nil, target, err
	}
	return map[string]any{
		"ok":           true,
		"tunnel":       s.maskTunnelOut(tunnel),
		"down_mb_s":    down.MBps,
		"down_seconds": down.Seconds,
		"up_mb_s":      up.MBps,
		"up_seconds":   up.Seconds,
	}, target, nil
}

// ---- Tool 8: change_carrier ----

func (s *mcpServer) ctrlChangeCarrier(ctx context.Context, args map[string]any) (any, string, error) {
	tunnel, entry, target, err := s.resolveControlTunnel(args)
	if err != nil {
		return nil, target, err
	}
	carrier, _ := mcpArgString(args, "carrier")
	carrier = strings.TrimSpace(carrier)
	if !mgr.IsValidSwitchCarrier(carrier) {
		return nil, target, fmt.Errorf("invalid carrier %q: must be a valid non-auto carrier (e.g. udp, tcp, tls, ws, wss, h2, h2c, grpc, icmp, gre, ipip)", carrier)
	}
	if entry != "" {
		res, err := s.callPeerControl(ctx, entry, "POST", "tunnels/"+tunnel+"/carrier", map[string]any{
			"carrier": carrier,
		})
		return res, target, err
	}
	notes, err := mcpLocalChangeCarrier(tunnel, carrier)
	if err != nil {
		return nil, target, err
	}
	maskedNotes := make([]string, len(notes))
	for i, line := range notes {
		maskedNotes[i] = s.maskTextOut(line)
	}
	return map[string]any{
		"ok":      true,
		"tunnel":  s.maskTunnelOut(tunnel),
		"carrier": carrier,
		"notes":   maskedNotes,
	}, target, nil
}

// ---- Tool 9: update_fleet ----

func (s *mcpServer) ctrlUpdateFleet(ctx context.Context, args map[string]any) (any, string, error) {
	target, _ := mcpArgString(args, "target")
	target = strings.TrimSpace(target)
	if target == "" {
		target = "all"
	}

	switch target {
	case "local":
		if err := mcpLocalUpdate(ctx); err != nil {
			return nil, target, err
		}
		return map[string]any{
			"ok":     true,
			"target": "local",
		}, target, nil

	case "all":
		peers := mcpControlListPeers(mcpPanelDataDirFn())
		peerResults := make(map[string]any, len(peers))
		var errs []string
		for _, p := range peers {
			label := peerLabel(p, p.ID)
			res, err := s.callPeerControl(ctx, p.ID, "POST", "update", nil)
			if err != nil {
				peerResults[label] = map[string]any{"ok": false, "error": s.maskTextOut(err.Error())}
				errs = append(errs, label+": "+err.Error())
			} else {
				peerResults[label] = res
			}
		}
		localErr := mcpLocalUpdate(ctx)
		if localErr != nil {
			errs = append(errs, "local: "+localErr.Error())
		}
		if len(errs) > 0 {
			return nil, target, fmt.Errorf("fleet update completed with errors: %s", strings.Join(errs, "; "))
		}
		return map[string]any{
			"ok":     true,
			"target": "all",
			"local":  map[string]any{"ok": true},
			"peers":  peerResults,
		}, target, nil

	default:
		res, err := s.callPeerControl(ctx, target, "POST", "update", nil)
		return res, target, err
	}
}

// ---- Default live local backend implementations ----

func runManagerSubcmd(ctx context.Context, args ...string) error {
	argv := mgrBackend{}.ManagerArgv(args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "NONINTERACTIVE=1", "NO_COLOR=1", "WAT_NO_ANIM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s: %s", err, redactControlSecrets(msg))
		}
		return err
	}
	return nil
}

func defaultMCPLocalUnitAction(tunnel, action string) error {
	return mgrBackend{}.Unit(tunnel, action)
}

func defaultMCPLocalCarrierMute(ctx context.Context, tunnel, path string, mute bool) error {
	verb := "unmute"
	if mute {
		verb = "mute"
	}
	return runManagerSubcmd(ctx, verb, tunnel, path)
}

func defaultMCPLocalBondMode(ctx context.Context, tunnel, mode string) error {
	defer dropTunnels()
	return runManagerSubcmd(ctx, "bond-mode", tunnel, mode)
}

func defaultMCPLocalSetTunnelIPs(tunnel string, upd mcpTunnelIPUpdate) error {
	defer dropTunnels()

	bind := mgr.Cfg(tunnel, "bind")
	var srcPool []string
	if cur := mgr.Cfg(tunnel, "src-pool"); cur != "" {
		srcPool = strings.Split(cur, ",")
	}
	srcPoolMode := mgr.Cfg(tunnel, "src-pool-mode")
	var peerPool []string
	if cur := mgr.Cfg(tunnel, "peer-pool"); cur != "" {
		peerPool = strings.Split(cur, ",")
	}
	peerPoolMode := mgr.Cfg(tunnel, "peer-pool-mode")
	peerIP := ""
	peerV4 := mgr.Cfg(tunnel, "peer-v4")
	peerV6 := mgr.Cfg(tunnel, "peer-v6")

	if upd.HasBind {
		bind = upd.Bind
	}
	if upd.HasSrcPool {
		srcPool = upd.SrcPool
	}
	if upd.HasSrcPoolMode {
		srcPoolMode = upd.SrcPoolMode
	}
	if upd.HasPeerIP {
		peerIP = upd.PeerIP
	}
	if upd.HasPeerPool {
		peerPool = upd.PeerPool
	}
	if upd.HasPeerPoolMode {
		peerPoolMode = upd.PeerPoolMode
	}
	if upd.HasPeerV4 {
		peerV4 = upd.PeerV4
	}
	if upd.HasPeerV6 {
		peerV6 = upd.PeerV6
	}
	if upd.HasSrcPoolSpread {
		var err error
		if upd.SrcPoolSpread {
			err = mgr.UnsetValue(tunnel, "src-pool-spread")
		} else {
			err = mgr.SetValue(tunnel, "src-pool-spread", "false")
		}
		if err != nil {
			return err
		}
	}
	if upd.HasSrcIP {
		var err error
		if upd.SrcIP == "" {
			err = mgr.UnsetValue(tunnel, "src-ip")
		} else {
			err = mgr.SetValue(tunnel, "src-ip", upd.SrcIP)
		}
		if err != nil {
			return err
		}
	}
	if err := mgr.ApplyFullTunnelIPConfig(tunnel, panel.TunnelIPConfig{
		Bind:          bind,
		SrcPool:       srcPool,
		SrcPoolMode:   srcPoolMode,
		SrcPoolSpread: mgr.Cfg(tunnel, "src-pool-spread"),
		PeerIP:        peerIP,
		PeerPool:      peerPool,
		PeerPoolMode:  peerPoolMode,
		PeerV4:        peerV4,
		PeerV6:        peerV6,
	}); err != nil {
		return err
	}
	return mgr.RestartFamily(tunnel)
}

func defaultMCPLocalBondLeg(ctx context.Context, tunnel, op, carrier string) error {
	defer dropTunnels()
	if op == "add" {
		return runManagerSubcmd(ctx, "bond-add-rev", tunnel, carrier, "--yes")
	}
	arg := carrier + "-rev"
	if mgr.IsReverse(tunnel) {
		arg = carrier
	}
	return runManagerSubcmd(ctx, "bond-del-rev", tunnel, arg, "--yes")
}

func defaultMCPLocalPortManage(tunnel string, req mcpPortManageReq) error {
	be := mgrBackend{}
	switch req.Op {
	case "add":
		cur := mgr.YmlMaps(tunnel)
		seen := make(map[string]bool, len(cur))
		merged := make([]string, 0, len(cur)+len(req.Ports))
		for _, m := range cur {
			seen[m] = true
			merged = append(merged, m)
		}
		for _, p := range req.Ports {
			if !seen[p] {
				seen[p] = true
				merged = append(merged, p)
			}
		}
		return be.SetPorts(tunnel, merged)
	case "remove":
		drop := make(map[string]bool, len(req.Ports))
		for _, p := range req.Ports {
			drop[p] = true
		}
		cur := mgr.YmlMaps(tunnel)
		var remaining []string
		for _, m := range cur {
			if drop[m] || drop[mgr.SpecHuman(m)] || drop[mgr.SpecL(m)] || drop[mgr.SpecT(m)] {
				continue
			}
			remaining = append(remaining, m)
		}
		if len(remaining) == len(cur) {
			return fmt.Errorf("none of the specified ports were found on %s", tunnel)
		}
		return be.SetPorts(tunnel, remaining)
	case "limit":
		return be.SetLimit(tunnel, req.Port, req.Rate, req.Quota, req.Period)
	case "reset_quota":
		return be.QuotaReset(tunnel, req.PortNum)
	default:
		return fmt.Errorf("unsupported port_manage op: %s", req.Op)
	}
}

func defaultMCPLocalSpeedtest(tunnel string) (panel.Speed, panel.Speed, error) {
	be := mgrBackend{}
	down, err := be.SpeedTest(tunnel, "down", 10)
	if err != nil {
		return panel.Speed{}, panel.Speed{}, fmt.Errorf("download speedtest: %w", err)
	}
	if !down.OK {
		return panel.Speed{}, panel.Speed{}, fmt.Errorf("download speedtest failed: %s", down.Error)
	}
	up, err := be.SpeedTest(tunnel, "up", 10)
	if err != nil {
		return down, panel.Speed{}, fmt.Errorf("upload speedtest: %w", err)
	}
	if !up.OK {
		return down, panel.Speed{}, fmt.Errorf("upload speedtest failed: %s", up.Error)
	}
	return down, up, nil
}

func defaultMCPLocalChangeCarrier(tunnel, carrier string) ([]string, error) {
	var notes []string
	err := mgrBackend{}.SwitchCarrier(tunnel, carrier, func(format string, a ...any) {
		notes = append(notes, fmt.Sprintf(format, a...))
	})
	return notes, err
}

func defaultMCPLocalUpdate(ctx context.Context) error {
	return runManagerSubcmd(ctx, "update")
}
