package panel

// One-step pairing (3.6.1): Kharej shows its pairing token (made on first use), Iran adds a Kharej with it
// (`wattun add-kharej`), and a Kharej added that way can be removed again. Pairing connects on the first working
// carrier (ICMP, then direct, then reverse) with no speed test and runs as a manager job.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/JohnWatsoon/WatTunnel/wat"
)

// apiPairing: who this Kharej is paired with and whether its token exists (the token itself is a secret: POST).
func (s *Server) apiPairing(c *call) {
	tok, state := s.be.Pairing()
	c.ok(map[string]any{"made": tok != "", "state": state, "role": s.be.Host().Role})
}

// apiPairingMake: action show (the token, full tier like Show token), make (first time) or rotate.
func (s *Server) apiPairingMake(c *call) {
	var in struct{ Action string }
	if c.json(&in) != nil {
		c.fail(http.StatusBadRequest, "bad request")
		return
	}
	if role := s.be.Host().Role; role == "iran" {
		c.fail(http.StatusConflict, "This is the entry server; the pairing token is made on the exit server.")
		return
	}
	switch in.Action {
	case "show":
		tok, state := s.be.Pairing()
		s.audit(c, "pairing token shown", "", "ok")
		c.ok(map[string]any{"token": tok, "state": state})
	case "make", "rotate":
		args := []string{"pair-token", "--yes"}
		title := "Pairing token"
		if in.Action == "rotate" {
			args, title = []string{"pair-token", "--rotate", "--yes"}, "New pairing token"
		}
		id, err := s.jobs.run("pair", title, c.sess.User, s.be.ManagerArgv(args...))
		s.jobReply(c, "pairing token "+in.Action, "", id, err)
	default:
		c.fail(http.StatusBadRequest, "action is show, make or rotate")
	}
}

// apiKharejAdd: pair this Iran with the Kharej that printed TOKEN.
func (s *Server) apiKharejAdd(c *call) {
	var in struct{ Token, Test, Claim string }
	if c.json(&in) != nil {
		c.fail(http.StatusBadRequest, "bad request")
		return
	}
	in.Token = strings.TrimSpace(in.Token)
	if !strings.HasPrefix(in.Token, "wat1:") || strings.ContainsAny(in.Token, " \n\t") {
		c.fail(http.StatusBadRequest, "Paste the pairing token the exit server shows (it starts with wat1:).")
		return
	}
	if !testPresets[in.Test] {
		c.fail(http.StatusBadRequest, "unknown test preset")
		return
	}
	if s.be.Host().Role == "kharej" {
		c.fail(http.StatusConflict, "This is an exit server; add exit servers on the entry server.")
		return
	}
	if claim := strings.TrimSpace(in.Claim); claim != "" {
		if _, err := wat.ParsePairingLine(claim); err != nil || strings.ContainsAny(claim, "\r\n") {
			c.fail(http.StatusBadRequest, "invalid shared pairing claim")
			return
		}
		dir := os.Getenv("WAT_CONF")
		if dir == "" {
			dir = "/etc/wattun"
			if cf := s.conf(); cf != nil && cf.file != "" {
				dir = filepath.Dir(cf.file)
			}
		}
		if err := savePairingClaim(dir, claim); err != nil {
			c.fail(http.StatusInternalServerError, "Could not save the shared pairing claim: "+err.Error())
			return
		}
	}
	args := []string{"add-kharej", "--token", in.Token, "--yes"}
	id, err := s.jobs.run("pair", "Add exit server", c.sess.User, s.be.ManagerArgv(args...))
	s.jobReply(c, "add kharej", "", id, err)
}

// Serialize the read/merge/rename across concurrent panel requests.
var pairingClaimsMu sync.Mutex

func savePairingClaim(dir, claim string) error {
	pairingClaimsMu.Lock()
	defer pairingClaimsMu.Unlock()
	path := filepath.Join(dir, ".pairing.claims")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.TrimSuffix(line, "\r") == claim {
			return nil
		}
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	data = append(data, claim...)
	data = append(data, '\n')
	f, err := os.CreateTemp(dir, ".pairing.claims-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(data)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// apiKharejRemove: drop the pairing link to HOST. The tunnels to it keep running.
func (s *Server) apiKharejRemove(c *call) {
	for _, k := range s.kharejSnap() {
		if k.Host != c.arg[0] {
			continue
		}
		if k.Link == "" {
			c.fail(http.StatusConflict, "This exit server is paired through a tunnel of its own ("+strings.Join(k.Via, ", ")+"): forget the pairing in that tunnel's drawer.")
			return
		}
		id, err := s.jobs.run("pair", "Remove exit server "+k.Host, c.sess.User, s.be.ManagerArgv("remove-kharej", k.Host, "--yes"))
		s.jobReply(c, "remove kharej", k.Host, id, err)
		s.refreshKharej()
		return
	}
	c.fail(http.StatusNotFound, "no such the exit server")
}
