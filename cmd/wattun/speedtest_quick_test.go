package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func speedTestRequest(t *testing.T, h http.Handler, query string) speedResult {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/speedtest?"+query, nil))
	var r speedResult
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s: HTTP %d: %s", query, w.Code, w.Body)
	}
	return r
}

func TestSpeedTestQuickBothDirections(t *testing.T) {
	h := speedTestHandler(newMultiRig(t, 2, 0, newAllow(t.Context(), "", "", nil)))
	for _, dir := range []string{"down", "up"} {
		r := speedTestRequest(t, h, "dir="+dir+"&kib=64&streams=1")
		if !r.OK || r.Dir != dir || r.Bytes != 64<<10 || r.MBps <= 0 || r.Sessions != 2 || r.Streams != 1 {
			t.Fatalf("%s: %+v", dir, r)
		}
	}
}

func TestSpeedTestPayloadSize(t *testing.T) {
	// Even a disconnected tunnel reports the requested total byte count.
	h := speedTestHandler(newTunnel(nil))
	for query, want := range map[string]uint64{
		"":                  10 << 20,
		"mb=0":              10 << 20,
		"mb=4":              4 << 20,
		"mb=4&kib=64":       64 << 10,
		"mb=4&kib=invalid":  4 << 20,
		"mb=9999&streams=2": 2 * speedTestMaxMB << 20,
	} {
		if got := speedTestRequest(t, h, query).Bytes; got != want {
			t.Errorf("%s: requested %d bytes, want %d", query, got, want)
		}
	}
}
