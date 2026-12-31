package mgr

import (
	"fmt"
	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
	"path/filepath"
	"strings"
)

func ValidateBindList(s string) (string, bool)      { return panel.NormalizeBind(s) }
func ValidateSrcPool(ips []string) ([]string, bool) { return panel.NormalizePool(ips) }
func ValidateSrcPoolMode(m string) bool             { return panel.ValidPoolMode(m) }

func tunnelIPs(name string) panel.TunnelIPConfig {
	v := panel.TunnelIPConfig{Bind: Cfg(name, "bind"), SrcPool: []string{}, SrcPoolMode: Cfg(name, "src-pool-mode"), PeerV4: Cfg(name, "peer-v4"), PeerV6: Cfg(name, "peer-v6")}
	if pool := Cfg(name, "src-pool"); pool != "" {
		v.SrcPool = strings.Split(pool, ",")
	}
	return v
}

func ApplyTunnelIPConfig(name, bind string, srcPool []string, srcPoolMode, peerV4, peerV6 string) error {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid tunnel name")
	}
	v := panel.TunnelIPConfig{Bind: bind, SrcPool: srcPool, SrcPoolMode: srcPoolMode, PeerV4: peerV4, PeerV6: peerV6}
	if err := v.Normalize(); err != nil {
		return err
	}
	if !fileExists(filepath.Join(P.Conf, name+".yml")) {
		return fmt.Errorf("no such tunnel %s", name)
	}
	for _, item := range [][2]string{{"bind", v.Bind}, {"src-pool", strings.Join(v.SrcPool, ",")}, {"src-pool-mode", v.SrcPoolMode}, {"peer-v4", v.PeerV4}, {"peer-v6", v.PeerV6}} {
		k, val := item[0], item[1]
		if Cfg(name, k) == val {
			continue
		}
		var err error
		if val == "" {
			err = UnsetValue(name, k)
		} else {
			err = SetValue(name, k, val)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func init() {
	panel.RegisterTunnelIPConfig(tunnelIPs, func(name string, v panel.TunnelIPConfig) error {
		if err := ApplyTunnelIPConfig(name, v.Bind, v.SrcPool, v.SrcPoolMode, v.PeerV4, v.PeerV6); err != nil {
			return err
		}
		return RestartFamily(name)
	})
}
