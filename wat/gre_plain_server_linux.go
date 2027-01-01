package wat

import (
	"bytes"
	"errors"
	"net"
	"sync"
	"syscall"
)

// NewGREPlainServer binds one explicit source or serves both families on wildcard.
func NewGREPlainServer(srcIP string, key []byte) (RawIO, error) {
	return openGREPlainServer(srcIP, func(src string) (*RawIPIO, error) {
		return NewRawIPIOPlain(true, "", src, key)
	})
}

func openGREPlainServer(src string, open func(string) (*RawIPIO, error)) (RawIO, error) {
	v4, err := open(src)
	if err != nil {
		return nil, err
	}
	if src != "" {
		return v4, nil
	}
	v6, err := open("::")
	if err != nil {
		if errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EPROTONOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL) {
			return v4, nil
		}
		v4.Close()
		return nil, err
	}
	s := &grePlainServer{v4: v4, v6: v6, in: make(chan grePlainResult), done: make(chan struct{})}
	for _, r := range []*RawIPIO{v4, v6} {
		s.wg.Go(func() { s.read(r) })
	}
	return s, nil
}

type grePlainResult struct {
	p    []byte
	lane int
	src  net.Addr
}

type grePlainServer struct {
	v4, v6   *RawIPIO
	in       chan grePlainResult
	done     chan struct{}
	wg       sync.WaitGroup
	once     sync.Once
	closeErr error
}

func (s *grePlainServer) read(r *RawIPIO) {
	var bo recvBackoff
	for {
		p, lane, src, err := r.Recv()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
				// Retry only this socket so the other family keeps serving.
				bo.fail(err, nil, "GRE Plain receive")
				continue
			}
		}
		bo.ok()
		// The next raw read reuses p. Transfer a private copy to the session inbox.
		result := grePlainResult{lane: lane, src: src, p: bytes.Clone(p)}
		select {
		case <-s.done:
			return
		case s.in <- result:
		}
	}
}

func (s *grePlainServer) Recv() ([]byte, int, net.Addr, error) {
	select {
	case <-s.done:
		return nil, 0, nil, net.ErrClosed
	case r := <-s.in:
		return r.p, r.lane, r.src, nil
	}
}

func (s *grePlainServer) socket(dst net.Addr) (*RawIPIO, error) {
	a, ok := dst.(*net.IPAddr)
	if !ok || a == nil || a.IP.To16() == nil {
		return nil, net.InvalidAddrError("gre-plain requires an IP destination")
	}
	if a.IP.To4() != nil {
		return s.v4, nil
	}
	return s.v6, nil
}

func (s *grePlainServer) SendTo(p []byte, lane int, dst net.Addr) error {
	r, err := s.socket(dst)
	if err != nil {
		return err
	}
	return r.SendTo(p, lane, dst)
}
func (s *grePlainServer) SendBatchTo(ps [][]byte, lanes []int, dst net.Addr) error {
	r, err := s.socket(dst)
	if err != nil {
		return err
	}
	return r.SendBatchTo(ps, lanes, dst)
}

// The IPv6 outer header sets the tighter limit for the shared profile.
func (s *grePlainServer) Profile() Profile   { return s.v6.Profile() }
func (s *grePlainServer) CopiesOnSend() bool { return true }
func (s *grePlainServer) OwnsRecv() bool     { return true }

func (s *grePlainServer) Close() error {
	s.once.Do(func() {
		close(s.done)
		s.closeErr = errors.Join(s.v4.Close(), s.v6.Close())
		s.wg.Wait()
	})
	return s.closeErr
}
