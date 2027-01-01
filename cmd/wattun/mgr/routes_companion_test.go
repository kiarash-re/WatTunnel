package mgr

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCarrierToggleReverseCompanion(t *testing.T) {
	old, active := P, p1IsActive
	defer func() { P, p1IsActive = old, active }()
	dir := setTempConf(t)
	p1IsActive = func(string) bool { return true }
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("main.token", MakeToken("auto", "h:1", "k", "", "", "", "", "", ""))
	posts := make(chan string, 8)
	for _, name := range []string{"main", "main-r"} {
		unit := name
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" && r.URL.Path == "/stats" {
				fmt.Fprint(w, `{"alive":true,"carriers":[{"name":"tcp+udp&x","alive":true,"muted":false}]}`)
				return
			}
			posts <- unit + " " + r.Method + " " + r.URL.RequestURI()
			fmt.Fprint(w, `{"muted":true}`)
		}))
		defer srv.Close()
		write(unit+".yml", "carrier: tcp\nmetrics: "+strings.TrimPrefix(srv.URL, "http://")+"\n")
	}
	for _, tc := range []struct{ path, unit string }{{"r:tcp+udp&x", "main-r"}, {"tcp+udp&x", "main"}} {
		if !carrierToggle("mute", "main", tc.path) {
			t.Fatal(tc.path)
		}
		select {
		case got := <-posts:
			if got != tc.unit+" POST /carrier/toggle?carrier=tcp%2Budp%26x" {
				t.Fatal(got)
			}
		default:
			t.Fatal("missing POST")
		}
	}
	if carrierToggle("mute", "main", "r:unknown") {
		t.Fatal("accepted unknown row")
	}
	write("main.token", "")
	if carrierToggle("mute", "main", "r:tcp+udp&x") {
		t.Fatal("accepted unrelated suffix")
	}
	if len(posts) != 0 {
		t.Fatal(<-posts)
	}
}
