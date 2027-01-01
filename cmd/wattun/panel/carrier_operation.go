package panel

import (
	"net/http"
	"strings"
)

// Metadata and cancellation belong to the Entry holding the kernel lock.
// Never use a browser-supplied PID or a cached overview to cancel an owner.
type carrierOperations interface {
	CarrierOperation(name string) map[string]any
	CancelCarrierOperation(name, id string) error
	SetCarrierCooldown(name string, seconds int) error
}

func (s *Server) apiCarrierOperation(c *call) {
	t, ok := s.tunnel(c.arg[0])
	if !ok || t.Role != "Iran" {
		c.fail(http.StatusNotFound, "No such entry tunnel.")
		return
	}
	be, ok := s.be.(carrierOperations)
	if !ok {
		c.fail(http.StatusNotImplemented, "Carrier controls unavailable on this entry.")
		return
	}
	switch c.r.Method {
	case http.MethodGet:
		c.ok(be.CarrierOperation(t.Name))
		return
	case http.MethodPost:
		var in struct {
			ID string `json:"id"`
		}
		if c.json(&in) != nil || strings.TrimSpace(in.ID) == "" || len(in.ID) > 128 {
			c.fail(http.StatusBadRequest, "Choose an active carrier operation.")
			return
		}
		err := be.CancelCarrierOperation(t.Name, in.ID)
		s.audit(c, "cancel carrier operation", t.Name, errText(err))
		if err != nil {
			c.fail(http.StatusConflict, err.Error())
			return
		}
	case http.MethodPut:
		var in struct {
			Seconds *int `json:"seconds"`
		}
		if c.json(&in) != nil || in.Seconds == nil || *in.Seconds < 0 || *in.Seconds > 86400 {
			c.fail(http.StatusBadRequest, "Use a cooldown of 0 to 86400 seconds.")
			return
		}
		err := be.SetCarrierCooldown(t.Name, *in.Seconds)
		s.audit(c, "set carrier cooldown", t.Name, errText(err))
		if err != nil {
			c.fail(http.StatusConflict, err.Error())
			return
		}
	}
	c.ok(map[string]bool{"ok": true})
}
