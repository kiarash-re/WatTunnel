package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/mgr"
	"github.com/JohnWatsoon/WatTunnel/wat"
)

const (
	mcpProtocolVersion = "2024-11-05"
	mcpMaxLineBytes    = 4 << 20 // 4 MiB max incoming JSON-RPC line
)

const (
	rpcErrParse          = -32700
	rpcErrInvalidRequest = -32600
	rpcErrMethodNotFound = -32601
	rpcErrInvalidParams  = -32602
	rpcErrInternal       = -32603
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpServer struct {
	in            io.Reader
	out           io.Writer
	errOut        io.Writer
	outMu         sync.Mutex
	forceReadOnly bool

	data mcpDataSource
	mask *mcpMasker
}

func newMCPServer(in io.Reader, out, errOut io.Writer, data mcpDataSource, masked bool) *mcpServer {
	if errOut == nil {
		errOut = io.Discard
	}
	return &mcpServer{
		in:     in,
		out:    out,
		errOut: errOut,
		data:   data,
		mask:   newMCPMasker(masked),
	}
}

func runMCP(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("wattun mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	unmasked := fs.Bool("unmasked", false, "disable privacy masking (expose real tunnel names, IPs, and hostnames)")
	readOnly := fs.Bool("read-only", false, "force read-only mode (override Panel Settings -> Assistant / MCP)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: wattun mcp [--unmasked] [--read-only]")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Run the Model Context Protocol (MCP) server over stdio (JSON-RPC 2.0).")
		fmt.Fprintln(os.Stderr, "Privacy masking is ON by default; pass --unmasked to opt out.")
		fmt.Fprintln(os.Stderr, "Control tools are gated by Panel Settings -> Assistant / MCP (Read-only mode); pass --read-only to lock read-only.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument: %s", fs.Arg(0))
	}

	if err := mgr.InitPaths(); err != nil {
		return err
	}
	mgr.WireSystem()
	mgr.InitColor(false, 0)

	srv := newMCPServer(os.Stdin, os.Stdout, os.Stderr, liveMCPData{}, !*unmasked)
	srv.forceReadOnly = *readOnly
	return srv.Serve(ctx)
}

type lineEvent struct {
	line []byte
	err  error
}

// Serve processes newline-delimited JSON-RPC 2.0 messages until EOF or ctx cancellation.
// Reading happens in a background goroutine so signal/context cancellation exits promptly
// even while stdin is blocked.
func (s *mcpServer) Serve(ctx context.Context) error {
	ch := make(chan lineEvent, 1)
	go func() {
		defer close(ch)
		r := bufio.NewReaderSize(s.in, 64*1024)
		for {
			line, err := readBoundedLine(r, mcpMaxLineBytes)
			select {
			case ch <- lineEvent{line: line, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil && !errors.Is(err, errLineTooLong) {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if ev.err != nil {
				if errors.Is(ev.err, io.EOF) {
					if len(bytes.TrimSpace(ev.line)) > 0 {
						s.handleLine(ev.line)
					}
					return nil
				}
				if errors.Is(ev.err, errLineTooLong) {
					s.writeJSON(makeErrorResp(json.RawMessage("null"), rpcErrInvalidRequest, "request exceeds maximum line size"))
					continue
				}
				return ev.err
			}
			if len(bytes.TrimSpace(ev.line)) == 0 {
				continue
			}
			s.handleLine(ev.line)
		}
	}
}

var errLineTooLong = errors.New("line too long")

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if len(buf)+len(chunk) > maxBytes {
			// Drain remainder of oversized line so the stream stays aligned.
			for isPrefix && err == nil {
				_, isPrefix, err = r.ReadLine()
			}
			return nil, errLineTooLong
		}
		buf = append(buf, chunk...)
		if err != nil {
			return buf, err
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

func (s *mcpServer) handleLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}

	// JSON-RPC 2.0 batch request support (required by MCP 2025-03-26).
	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			s.writeJSON(makeErrorResp(json.RawMessage("null"), rpcErrParse, "parse error: "+err.Error()))
			return
		}
		if len(batch) == 0 {
			s.writeJSON(makeErrorResp(json.RawMessage("null"), rpcErrInvalidRequest, "empty batch"))
			return
		}
		resps := make([]rpcResponse, 0, len(batch))
		for _, item := range batch {
			if resp := s.processRequest(item); resp != nil {
				resps = append(resps, *resp)
			}
		}
		if len(resps) > 0 {
			s.writeJSON(resps)
		}
		return
	}

	if resp := s.processRequest(trimmed); resp != nil {
		s.writeJSON(*resp)
	}
}

func (s *mcpServer) processRequest(raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		r := makeErrorResp(json.RawMessage("null"), rpcErrParse, "parse error: "+err.Error())
		return &r
	}

	isNotification := len(bytes.TrimSpace(req.ID)) == 0

	if req.JSONRPC != "2.0" || req.Method == "" {
		if !isNotification {
			r := makeErrorResp(req.ID, rpcErrInvalidRequest, "invalid JSON-RPC 2.0 request")
			return &r
		}
		return nil
	}

	// Notifications must never produce a response.
	if isNotification {
		switch req.Method {
		case "notifications/initialized", "notifications/cancelled":
			return nil
		default:
			if strings.HasPrefix(req.Method, "notifications/") {
				return nil
			}
			fmt.Fprintf(s.errOut, "wattun mcp: ignoring unknown notification %q\n", req.Method)
			return nil
		}
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "ping":
		r := makeResultResp(req.ID, map[string]any{})
		return &r
	case "tools/list":
		r := makeResultResp(req.ID, map[string]any{"tools": mcpToolsList()})
		return &r
	case "tools/call":
		return s.handleToolsCall(req)
	default:
		r := makeErrorResp(req.ID, rpcErrMethodNotFound, fmt.Sprintf("method not found: %s", req.Method))
		return &r
	}
}

func (s *mcpServer) handleInitialize(req rpcRequest) *rpcResponse {
	proto := mcpProtocolVersion
	if len(req.Params) > 0 && string(req.Params) != "null" {
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			r := makeErrorResp(req.ID, rpcErrInvalidParams, "invalid initialize params: "+err.Error())
			return &r
		}
		switch p.ProtocolVersion {
		case "2024-11-05", "2025-03-26", "2025-06-18":
			proto = p.ProtocolVersion
		}
	}

	instructions := "WatTunnel fleet diagnostics, telemetry, and gated control tools (control actions are controlled live by Panel Settings -> Assistant / MCP Read-only mode). Privacy masking is enabled (tunnel names mapped to tunnel-1, tunnel-2, ...; IPs and secrets redacted)."
	if !s.mask.enabled {
		instructions = "WatTunnel fleet diagnostics, telemetry, and gated control tools (--unmasked mode: real tunnel names and IPs are visible; control actions are controlled live by Panel Settings -> Assistant / MCP Read-only mode)."
	}

	r := makeResultResp(req.ID, map[string]any{
		"protocolVersion": proto,
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
		"serverInfo": map[string]any{
			"name":    "wattun",
			"version": wat.Version,
		},
		"instructions": instructions,
	})
	return &r
}

func (s *mcpServer) handleToolsCall(req rpcRequest) *rpcResponse {
	if len(req.Params) == 0 || string(req.Params) == "null" {
		r := makeErrorResp(req.ID, rpcErrInvalidParams, "missing params for tools/call")
		return &r
	}
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		r := makeErrorResp(req.ID, rpcErrInvalidParams, "invalid tools/call params: "+err.Error())
		return &r
	}
	if p.Name == "" {
		r := makeErrorResp(req.ID, rpcErrInvalidParams, "missing tool name")
		return &r
	}

	var (
		res any
		err error
	)
	switch p.Name {
	case "status":
		res, err = s.toolStatus(p.Arguments)
	case "stats":
		res, err = s.toolStats(p.Arguments)
	case "doctor":
		res, err = s.toolDoctor(p.Arguments)
	case "logs":
		res, err = s.toolLogs(p.Arguments)
	case "exits":
		res, err = s.toolExits()
	default:
		argsMap := map[string]any{}
		if len(p.Arguments) > 0 && string(p.Arguments) != "null" {
			if uerr := json.Unmarshal(p.Arguments, &argsMap); uerr != nil {
				r := makeErrorResp(req.ID, rpcErrInvalidParams, "invalid arguments: "+uerr.Error())
				return &r
			}
		}
		if v, ok, derr := s.dispatchReadV2Tool(context.Background(), p.Name, argsMap); ok {
			res, err = v, derr
		} else if v, ok, derr := s.dispatchControlTool(context.Background(), p.Name, argsMap, s.forceReadOnly); ok {
			res, err = v, derr
		} else {
			r := makeErrorResp(req.ID, rpcErrInvalidParams, fmt.Sprintf("unknown tool: %s", p.Name))
			return &r
		}
	}

	if err != nil {
		r := makeResultResp(req.ID, map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": s.mask.MaskText(err.Error())},
			},
			"isError": true,
		})
		return &r
	}

	payload, merr := json.MarshalIndent(res, "", "  ")
	if merr != nil {
		r := makeErrorResp(req.ID, rpcErrInternal, "failed to encode tool result: "+merr.Error())
		return &r
	}
	r := makeResultResp(req.ID, map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(payload)},
		},
	})
	return &r
}

func makeResultResp(id json.RawMessage, result any) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func makeErrorResp(id json.RawMessage, code int, msg string) rpcResponse {
	if len(bytes.TrimSpace(id)) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &rpcError{
			Code:    code,
			Message: msg,
		},
	}
}

func (s *mcpServer) writeJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(s.errOut, "wattun mcp: marshal response failed: %v\n", err)
		return
	}
	b = append(b, '\n')
	s.outMu.Lock()
	defer s.outMu.Unlock()
	if _, err := s.out.Write(b); err != nil {
		fmt.Fprintf(s.errOut, "wattun mcp: write response failed: %v\n", err)
	}
}
