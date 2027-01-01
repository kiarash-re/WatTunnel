package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

func TestDirectPoolMetrics(t *testing.T) {
	for _, tc := range []struct {
		name   string
		flags  []string
		labels []string
	}{
		{"ordinary", nil, nil},
		{"source", []string{"-src-pool", "127.0.0.1,::1"}, []string{"tls@127.0.0.1"}},
		{"dual-source", []string{"-src-pool", "127.0.0.1,::1", "-peer-v6", "[::1]:10"}, []string{"tls@127.0.0.1", "tls@::1"}},
		{"peer", []string{"-peer-pool", "127.0.0.1:10,127.0.0.1:11"}, []string{"tls@127.0.0.1:10", "tls@127.0.0.1:11"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
			args := []string{"-mode", "client", "-carrier", "tls", "-peer", "127.0.0.1:10", "-key", "test-key", "-metrics", addr, "-bind", "127.0.0.1", "-map", fmt.Sprintf("%d:20001", freeTCPPort(t))}
			ctx, cancel := context.WithCancel(t.Context())
			ready := make(chan struct{})
			done := make(chan error, 1)
			var logged string
			go func() {
				done <- runTunnel(ctx, append(args, tc.flags...), tunnelRunOpts{daemonMode: true, onReady: func(tunnelMeta) { close(ready) }, logf: func(f string, a ...any) {
					if strings.HasPrefix(f, "bonded carriers:") {
						logged = fmt.Sprintf(f, a...)
					}
				}})
				close(done)
			}()
			defer func() {
				cancel()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("shutdown timeout")
				}
			}()
			select {
			case <-ready:
			case err := <-done:
				t.Fatalf("startup: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("startup timeout")
			}
			client := http.Client{Timeout: 2 * time.Second}
			request := func(method, path string, out any) {
				t.Helper()
				req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				if res.StatusCode != 200 {
					t.Fatalf("%s: %s", path, res.Status)
				}
				if err := json.NewDecoder(res.Body).Decode(out); err != nil {
					t.Fatal(err)
				}
			}
			idx := len(tc.labels) - 1
			check := func(muted bool) {
				t.Helper()
				var stats struct{ Carriers []wat.CarrierStat }
				request("GET", "/stats", &stats)
				if len(stats.Carriers) != len(tc.labels) {
					t.Fatalf("carriers %+v, want %v", stats.Carriers, tc.labels)
				}
				for i, c := range stats.Carriers {
					if c.Name != tc.labels[i] || c.Muted != (muted && i == idx) {
						t.Fatalf("carrier %d: %+v", i, c)
					}
				}
			}
			check(false)
			if idx < 0 {
				if logged != "" {
					t.Fatal(logged)
				}
				return
			}
			if logged != "bonded carriers: "+strings.Join(tc.labels, " + ") {
				t.Fatalf("startup log %q", logged)
			}
			for i, q := range []string{"carrier=" + url.QueryEscape(tc.labels[idx]), fmt.Sprintf("path=%d", idx)} {
				var reply struct {
					Path    int
					Carrier string
					Muted   bool
				}
				request("POST", "/carrier/toggle?"+q, &reply)
				if reply.Path != idx || reply.Carrier != tc.labels[idx] || reply.Muted != (i == 0) {
					t.Fatalf("%s: %+v", q, reply)
				}
				check(i == 0)
			}
		})
	}
}
