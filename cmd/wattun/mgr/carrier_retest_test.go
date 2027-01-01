package mgr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run the actual screening loop with an in-flight speed measurement. The
// manual switch must wait for the probe, its private key and the retest lock.
func TestManualSwitchInterruptsScreening(t *testing.T) {
	for _, kind := range []string{"auto-heal", "auto-optimize"} {
		t.Run(kind, func(t *testing.T) {
			switchTestEnv(t, nil)
			oldSpawn, oldFetch, oldSpeed, oldStats, oldVer := envSpawnClient, p1FetchStats, p1Speedtest, p1Stats, engineVer
			oldQuiet, oldPreset, oldMB, oldSkip, oldAV, oldAR, oldTok, oldAVTok := atQuiet, atPreset, atMB, atSkip, av, ar, atTok, avTok
			t.Cleanup(func() {
				envSpawnClient, p1FetchStats, p1Speedtest, p1Stats, engineVer = oldSpawn, oldFetch, oldSpeed, oldStats, oldVer
				atQuiet, atPreset, atMB, atSkip, av, ar, atTok, avTok = oldQuiet, oldPreset, oldMB, oldSkip, oldAV, oldAR, oldTok, oldAVTok
			})
			t.Setenv("WAT_AUTO_HEAL", "1")
			writeSwitchYml(t, "t", "mode: client\ncarrier: gre\npeer: 198.51.100.9\npairing: true\n")
			token := MakeToken("auto", "198.51.100.9", "test-key", "", "", "", "", "", "d=gre,tls:8443;r=")
			if err := os.WriteFile(filepath.Join(P.Conf, "t.auto"), []byte(token), 0600); err != nil {
				t.Fatal(err)
			}
			scepterDial = func(string) (ScepterClient, error) { return nil, errors.New("no hello") }
			engineVer = func() string { return "5.0.2" }
			p1FetchStats = func(string) string { return `{"alive":true}` }
			p1Stats = func(string) (map[string]any, error) { return map[string]any{"alive": false}, nil }
			k := &killCount{}
			envSpawnClient = func([]string, string) (clientProc, error) { return k, nil }
			started := make(chan string, 1)
			p1Speedtest = func(int, string) (bool, float64) {
				select {
				case started <- atKeyFile:
				default:
				}
				select {
				case <-atContext.Done():
				case <-time.After(5 * time.Second):
				}
				return true, 10
			}
			done := make(chan error, 1)
			go func() {
				if kind == "auto-heal" {
					done <- autoRetest("t")
				} else {
					done <- runRetest("t", kind)
				}
			}()
			var key string
			select {
			case key = <-started:
			case err := <-done:
				t.Fatalf("test ended before probing: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("no probe started")
			}
			status := CarrierOperation("t")
			if status["kind"] != kind || !strings.Contains(status["progress"].(string), "Testing") {
				t.Errorf("status: %v", status)
			}
			var restarts int
			scepterRestartTunnel = func(string) error {
				restarts++
				if k.n.Load() == 0 || key == "" || fileExists(key) {
					t.Error("entry restarted before probe cleanup")
				}
				return nil
			}
			err := SwitchCarrier("t", "tls", nil)
			if bgErr := <-done; !errors.Is(bgErr, errTestCancelled) {
				t.Fatalf("background error: %v", bgErr)
			}
			if err != nil || restarts != 1 || Cfg("t", "carrier") != "tls" {
				t.Fatalf("switch: err=%v restarts=%d", err, restarts)
			}
			if err := runRetest("t", kind); err == nil || !strings.Contains(err.Error(), "cooldown") {
				t.Fatalf("immediate retest: %v", err)
			}
		})
	}
}
