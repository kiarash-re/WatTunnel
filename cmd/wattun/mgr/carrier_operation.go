package mgr

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var errCarrierCooldown = errors.New("manual carrier cooldown")
var errCarrierBusy = errors.New("carrier operation busy")

const manualWait = 45 * time.Second
const carrierTestLimit = 30 * time.Minute

type carrierOwner struct {
	ID, Kind, Progress string
	Started            int64
	Committed          bool
}
type carrierOp struct {
	name      string
	id        string
	lock      *os.File
	deadline  time.Time
	committed atomic.Bool
}

func carrierPath(name, suffix string) string { return filepath.Join(P.Run, name+".test."+suffix) }

// Serialize short publication, cancellation and commit transitions. This is
// separate from the long-lived test flock, which only its owner releases.
func carrierGuard(name string) (*os.File, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return nil, errors.New("invalid tunnel name")
	}
	if err := os.MkdirAll(P.Run, 0755); err != nil {
		return nil, err
	}
	for end := time.Now().Add(time.Second); ; {
		f, err := carrierFlock(carrierPath(name, "state.lock"))
		if err != errCarrierBusy || time.Now().After(end) {
			return f, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func readOwner(name string) carrierOwner {
	var owner carrierOwner
	b, err := os.ReadFile(carrierPath(name, "owner"))
	if err != nil || json.Unmarshal(b, &owner) != nil {
		return carrierOwner{}
	}
	return owner
}

func writeOwner(name string, o carrierOwner) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return os.WriteFile(carrierPath(name, "owner"), b, 0600)
}

func backgroundKind(k string) bool {
	return k == "auto-heal" || k == "auto-optimize" || k == "auto-heal-matrix"
}

func carrierCooldown(name string) (int, int) {
	seconds, err := strconv.Atoi(strings.TrimSpace(mustRead(filepath.Join(P.Conf, name+".carrier-cooldown"))))
	if err != nil || seconds < 0 || seconds > 86400 {
		seconds = 900
	}
	st, err := os.Stat(carrierPath(name, "manual"))
	if err != nil {
		return seconds, 0
	}
	return seconds, max(0, seconds-max(0, int(time.Since(st.ModTime())/time.Second)))
}

func SetCarrierCooldown(name string, seconds int) error {
	if seconds < 0 || seconds > 86400 {
		return errors.New("cooldown must be between 0 and 86400 seconds")
	}
	g, err := carrierGuard(name)
	if err != nil {
		return err
	}
	defer g.Close()
	if !fileExists(filepath.Join(P.Conf, name+".yml")) {
		return errors.New("unknown tunnel")
	}
	return atomicWrite(filepath.Join(P.Conf, name+".carrier-cooldown"), []byte(strconv.Itoa(seconds)+"\n"), 0600)
}

func (op *carrierOp) markManual() error {
	return os.WriteFile(carrierPath(op.name, "manual"), nil, 0600)
}

// A stale sidecar confers no authority. A successful probe means the
// kernel released the owner, even if a crashed process left files behind.
func activeOwner(name string) (carrierOwner, error) {
	f, err := carrierFlock(carrierPath(name, "lock"))
	if err == nil {
		f.Close()
		return carrierOwner{}, nil
	}
	if err != errCarrierBusy {
		return carrierOwner{}, err
	}
	owner := readOwner(name)
	if owner.ID == "" {
		owner.Kind = "unknown"
		owner.Committed = true
	}
	return owner, nil
}

func CarrierOperation(name string) map[string]any {
	g, err := carrierGuard(name)
	if err != nil {
		return map[string]any{"locked": true, "kind": "unavailable"}
	}
	defer g.Close()
	seconds, left := carrierCooldown(name)
	o, err := activeOwner(name)
	if err != nil {
		o.Kind = "unavailable"
		o.Committed = true
	}
	elapsed := int64(0)
	if o.Started > 0 {
		elapsed = max(0, time.Now().Unix()-o.Started)
	}
	cancelling := o.ID != "" && mustRead(carrierPath(name, "cancel")) == o.ID
	return map[string]any{"locked": o.Kind != "", "kind": o.Kind, "id": o.ID, "elapsed_s": elapsed, "progress": o.Progress, "cancellable": o.ID != "" && !o.Committed && !cancelling, "cancelling": cancelling, "cooldown_s": seconds, "remaining_s": left}
}

func CancelCarrierOperation(name, id string) error {
	g, err := carrierGuard(name)
	if err != nil {
		return err
	}
	defer g.Close()
	o, err := activeOwner(name)
	if err != nil {
		return err
	}
	if id == "" || id != o.ID {
		return errors.New("operation has changed or finished")
	}
	if o.Committed {
		return errors.New("applying or restoring settings; wait for cleanup")
	}
	return requestStop(name, o)
}

func requestStop(name string, o carrierOwner) error {
	if o.ID == "" || o.Committed {
		return nil
	}
	if mustRead(carrierPath(name, "cancel")) == o.ID {
		return nil
	}
	return os.WriteFile(carrierPath(name, "cancel"), []byte(o.ID), 0600)
}

func (op *carrierOp) cancelled() bool {
	if op.committed.Load() {
		return false
	}
	if time.Now().After(op.deadline) {
		return true
	}
	b, err := os.ReadFile(carrierPath(op.name, "cancel"))
	return (err != nil && !os.IsNotExist(err)) || string(b) == op.id
}

func (op *carrierOp) progress(msg string) {
	g, err := carrierGuard(op.name)
	if err != nil {
		return
	}
	defer g.Close()
	o := readOwner(op.name)
	if o.ID == op.id && o.Progress != msg {
		o.Progress = msg
		_ = writeOwner(op.name, o)
	}
}

func (op *carrierOp) commit() error {
	g, err := carrierGuard(op.name)
	if err != nil {
		return err
	}
	defer g.Close()
	o := readOwner(op.name)
	if o.ID != op.id || op.cancelled() {
		return errors.New("carrier operation cancelled or timed out before apply")
	}
	o.Committed = true
	if err := writeOwner(op.name, o); err != nil {
		return err
	}
	op.committed.Store(true)
	return nil
}

func (op *carrierOp) close() {
	g, err := carrierGuard(op.name)
	if err == nil {
		defer g.Close()
		_ = os.Remove(carrierPath(op.name, "owner"))
		_ = os.Remove(carrierPath(op.name, "cancel"))
	}
	op.lock.Close()
}

func acquireBackground(name, kind string) (*carrierOp, error) { return tryCarrier(name, kind, false) }

func acquireTest(name, kind string) (*carrierOp, error) { return tryCarrier(name, kind, false) }

func acquireManual(name, kind string) (*carrierOp, error) { return waitCarrier(name, kind, manualWait) }

func waitCarrier(name, kind string, limit time.Duration) (*carrierOp, error) {
	g, err := carrierGuard(name)
	if err != nil {
		return nil, err
	}
	gate, err := carrierFlock(carrierPath(name, "priority"))
	g.Close()
	if err != nil {
		return nil, fmt.Errorf("manual request for %s: %w", name, err)
	}
	defer gate.Close()
	for end := time.Now().Add(limit); ; {
		op, err := tryCarrier(name, kind, true)
		if !errors.Is(err, errCarrierBusy) {
			return op, err
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("timed out waiting for safe cleanup on %s: %w", name, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func tryCarrier(name, kind string, manual bool) (*carrierOp, error) {
	g, err := carrierGuard(name)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	if backgroundKind(kind) {
		reservation, err := carrierFlock(carrierPath(name, "cli"))
		if err != nil {
			return nil, err
		}
		reservation.Close()
	}
	if !manual {
		gate, err := carrierFlock(carrierPath(name, "priority"))
		if err != nil {
			return nil, err
		}
		gate.Close()
	}
	f, err := carrierFlock(carrierPath(name, "lock"))
	if err == errCarrierBusy {
		o := readOwner(name)
		if manual && backgroundKind(o.Kind) {
			if err := requestStop(name, o); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%s: %w", o.Kind, errCarrierBusy)
		}
		return nil, fmt.Errorf("another operation (%s) is already running on %s", orStr(o.Kind, "unknown"), name)
	}
	if err != nil {
		return nil, err
	}
	if backgroundKind(kind) {
		if _, left := carrierCooldown(name); left > 0 {
			f.Close()
			return nil, fmt.Errorf("%w on %s (%ds remaining)", errCarrierCooldown, name, left)
		}
	}
	o := carrierOwner{ID: rand.Text(), Kind: kind, Started: time.Now().Unix(), Progress: "Starting"}
	if err := writeOwner(name, o); err != nil {
		f.Close()
		return nil, err
	}
	return &carrierOp{name: name, id: o.ID, lock: f, deadline: time.Now().Add(carrierTestLimit)}, nil
}

// Reserve admission before waiting for manager.lock. Otherwise a heal
// retest can hold manager.lock while the manual CLI waits to ask it to stop.
func reserveCarrierCLI(name string) (*os.File, error) {
	g, err := carrierGuard(name)
	if err != nil {
		return nil, err
	}
	reservation, err := carrierFlock(carrierPath(name, "cli"))
	g.Close()
	if err != nil {
		return nil, err
	}
	op, err := acquireManual(name, "manual-switch")
	if err != nil {
		reservation.Close()
		return nil, err
	}
	op.close()
	return reservation, nil
}
