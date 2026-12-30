package main

import (
	"slices"
	"testing"
)

func TestBindList(t *testing.T) {
	for input, want := range map[string][]string{
		"": {"0.0.0.0"}, "0.0.0.0": {"0.0.0.0"}, "127.0.0.1": {"127.0.0.1"},
		" 192.0.2.1, [2001:db8::1], [::1]:,192.0.2.1 ": {"192.0.2.1", "2001:db8::1", "::1"},
	} {
		if got := parseBindList(input); !slices.Equal(got, want) {
			t.Errorf("%q got %v want %v", input, got, want)
		}
	}
}

func TestSrcPoolRoutes(t *testing.T) {
	sources, err := parseSrcPool("[2001:db8::1], 192.0.2.2,2001:db8:0::1,192.0.2.1")
	if err != nil || !slices.Equal(sources, []string{"2001:db8::1", "192.0.2.2", "192.0.2.1"}) {
		t.Fatalf("%v %v", sources, err)
	}
	if _, err := parseSrcPool("192.0.2.2,bad"); err == nil {
		t.Fatal("accepted invalid IP")
	}
	const v4 = "192.0.2.10:443"
	const v6 = "[2001:db8::10]:443"
	want := []sourceRoute{{sources[0], v6}, {sources[1], v4}, {sources[2], v4}}
	for _, tc := range []struct {
		fallback, four, six string
		expected            []sourceRoute
	}{
		{"192.0.2.11:443", v4, v6, want}, {v4, "", v6, want}, {v6, v4, "", want}, {v4, "", "", want[1:]}, {v6, "", "", want[:1]}, {"", v6, v4, nil},
	} {
		if got := sourceRoutes(sources, tc.fallback, tc.four, tc.six, true); !slices.Equal(got, tc.expected) {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}
func TestSrcPoolMode(t *testing.T) {
	for _, mode := range []string{"active-backup", "adaptive", "balanced"} {
		if err := validateSrcPoolMode(mode); err != nil {
			t.Error(err)
		}
	}
	for _, mode := range []string{"", "replicate", "unknown"} {
		if validateSrcPoolMode(mode) == nil {
			t.Errorf("accepted %q", mode)
		}
	}
}
