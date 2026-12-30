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
	in     io.Reader
	out    io.Writer
	errOut io.Writer
	outMu  sync.Mutex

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
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: wattun mcp [--unmasked]")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Run the read-only Model Context Protocol (MCP) server over stdio (JSON-RPC 2.0).")
		fmt.Fprintln(os.Stderr, "Privacy masking is ON by default; pass --unmasked to opt out.")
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
	return srv.Serve(ctx)
}

// Serve processes newline-delimited JSON-RPC 2.0 messages until EOF or ctx cancellation.
func (s *mcpServer) Serve(ctx context.Context) error {
	r := bufio.NewReaderSize(s.in, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		line, err := readBoundedLine(r, mcpMaxLineBytes)
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(bytes.TrimSpace(line)) > 0 {
					s.handleLine(line)
				}
				return nil
			}
			if errors.Is(err, errLineTooLong) {
				s.writeError(json.RawMessage("null"), rpcErrInvalidRequest, "request exceeds maximum line size")
				continue
			}
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		s.handleLine(line)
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
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeError(json.RawMessage("null"), rpcErrParse, "parse error: "+err.Error())
		return
	}

	isNotification := len(bytes.TrimSpace(req.ID)) == 0

	if req.JSONRPC != "2.0" || req.Method == "" {
		if !isNotification {
			s.writeError(req.ID, rpcErrInvalidRequest, "invalid JSON-RPC 2.0 request")
		}
		return
	}

	// Notifications must never produce a response.
	if isNotification {
		switch req.Method {
		case "notifications/initialized", "notifications/cancelled":
			return
		default:
			if strings.HasPrefix(req.Method, "notifications/") {
				return
			}
			fmt.Fprintf(s.errOut, "wattun mcp: ignoring unknown notification %q\n", req.Method)
			return
		}
	}

	switch req.Method {
	case "initialize":
		s.handleInitialize(req)
	case "ping":
		s.writeResult(req.ID, map[string]any{})
	case "tools/list":
		s.writeResult(req.ID, map[string]any{"tools": mcpToolsList()})
	case "tools/call":
		s.handleToolsCall(req)
	default:
		s.writeError(req.ID, rpcErrMethodNotFound, fmt.Sprintf("method not found: %s", req.Method))
	}
}

func (s *mcpServer) handleInitialize(req rpcRequest) {
	proto := mcpProtocolVersion
	if len(req.Params) > 0 && string(req.Params) != "null" {
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			s.writeError(req.ID, rpcErrInvalidParams, "invalid initialize params: "+err.Error())
			return
		}
		switch p.ProtocolVersion {
		case "2024-11-05", "2025-03-26", "2025-06-18":
			proto = p.ProtocolVersion
		}
	}

	instructions := "Read-only WatTunnel diagnostics and telemetry. Privacy masking is enabled (tunnel names mapped to tunnel-1, tunnel-2, ...; IPs and secrets redacted)."
	if !s.mask.enabled {
		instructions = "Read-only WatTunnel diagnostics and telemetry (--unmasked mode: real tunnel names and IPs are visible)."
	}

	s.writeResult(req.ID, map[string]any{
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
}

func (s *mcpServer) handleToolsCall(req rpcRequest) {
	if len(req.Params) == 0 || string(req.Params) == "null" {
		s.writeError(req.ID, rpcErrInvalidParams, "missing params for tools/call")
		return
	}
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.writeError(req.ID, rpcErrInvalidParams, "invalid tools/call params: "+err.Error())
		return
	}
	if p.Name == "" {
		s.writeError(req.ID, rpcErrInvalidParams, "missing tool name")
		return
	}

	var (
		res any
		err error
	)
	switch p.Name {
	case "status":
		res, err = s.toolStatus()
	case "stats":
		res, err = s.toolStats(p.Arguments)
	case "doctor":
		res, err = s.toolDoctor(p.Arguments)
	case "logs":
		res, err = s.toolLogs(p.Arguments)
	case "exits":
		res, err = s.toolExits()
	default:
		s.writeError(req.ID, rpcErrInvalidParams, fmt.Sprintf("unknown tool: %s", p.Name))
		return
	}

	if err != nil {
		s.writeResult(req.ID, map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": err.Error()},
			},
			"isError": true,
		})
		return
	}

	payload, merr := json.MarshalIndent(res, "", "  ")
	if merr != nil {
		s.writeError(req.ID, rpcErrInternal, "failed to encode tool result: "+merr.Error())
		return
	}
	s.writeResult(req.ID, map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(payload)},
		},
	})
}

func (s *mcpServer) writeResult(id json.RawMessage, result any) {
	s.writeResponse(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

func (s *mcpServer) writeError(id json.RawMessage, code int, msg string) {
	if len(bytes.TrimSpace(id)) == 0 {
		id = json.RawMessage("null")
	}
	s.writeResponse(rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &rpcError{
			Code:    code,
			Message: msg,
		},
	})
}

func (s *mcpServer) writeResponse(resp rpcResponse) {
	b, err := json.Marshal(resp)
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
