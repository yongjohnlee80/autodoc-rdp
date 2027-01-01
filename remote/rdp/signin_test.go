package rdp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/yongjohnlee80/autodoc-rdp/remote"
)

// server answers as an RDP server does up to TLS, and keeps every byte that a client sends it: before TLS,
// and within it. After that it hangs up.
type server struct {
	slow time.Duration // it answers after this, and then stays silent within TLS, instead of hanging up

	addr string
	sum  remote.Fingerprint

	ln            net.Listener
	mu            sync.Mutex
	plain, secret bytes.Buffer
	conns         int
	done          sync.WaitGroup
}

func newServer(t *testing.T) *server { t.Helper(); return newSlowServer(t, 0) }

func newSlowServer(t *testing.T, slow time.Duration) *server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(1)}, &x509.Certificate{SerialNumber: big.NewInt(1)}, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	s := &server{slow: slow, ln: ln, addr: ln.Addr().String(), sum: remote.Fingerprint(hex.EncodeToString(sum[:]))}
	cfg := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	s.done.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.done.Go(func() { s.serve(c, cfg) })
		}
	})
	t.Cleanup(func() { _ = ln.Close(); s.done.Wait() })
	return s
}

func (s *server) serve(c net.Conn, cfg *tls.Config) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5*time.Second + 10*s.slow))
	head := make([]byte, 4) // TPKT: 3, 0, the length of it all
	if _, err := io.ReadFull(c, head); err != nil {
		return
	}
	body := make([]byte, int(binary.BigEndian.Uint16(head[2:]))-4)
	if _, err := io.ReadFull(c, body); err != nil {
		return
	}
	s.mu.Lock()
	s.conns++
	s.plain.Write(body)
	s.mu.Unlock()
	<-time.After(s.slow)
	// X.224 Connection Confirm with RDP_NEG_RSP: TLS, and no NLA
	if _, err := c.Write([]byte{3, 0, 0, 19, 14, 0xd0, 0, 0, 0, 0, 0, 2, 0, 8, 0, 1, 0, 0, 0}); err != nil {
		return
	}
	in := tls.Server(c, cfg)
	if in.Handshake() != nil {
		return
	}
	b := make([]byte, 64<<10)
	n, _ := in.Read(b)
	s.mu.Lock()
	s.secret.Write(b[:n])
	s.mu.Unlock()
	for s.slow > 0 {
		if _, err := in.Read(b); err != nil {
			return
		}
	}
}

// heard is what the server was told, once every client has gone, and how many came. It takes none after that.
func (s *server) heard() (plain, secret string, conns int) {
	_ = s.ln.Close()
	s.done.Wait() // each connection is served until its client hangs up: nothing is on its way any more
	return s.plain.String(), s.secret.String(), s.conns
}

func login(addr string, sum remote.Fingerprint) remote.Login {
	return remote.Login{Target: remote.Target{Addr: addr, User: `OFFICE\ana-the-user`}, Fingerprint: sum, Password: "the-password", Width: 800, Height: 600}
}

// Only the machine that the user agreed to hears who signs in. Every other hears nothing within TLS, and
// neither name nor password before it.
func TestAnotherMachineIsToldNothing(t *testing.T) {
	other := remote.Fingerprint(hex.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	ended := remote.Events{Ended: func(error) { t.Error("Ended was called for a session that never was") }}
	for name, try := range map[string]func(*testing.T, *server){
		"its fingerprint is asked for": func(t *testing.T, s *server) {
			got, err := Engine{}.Fingerprint(t.Context(), login(s.addr, "").Target)
			if got != s.sum || err != nil {
				t.Errorf("%v, %v; want %v", got, err, s.sum)
			}
		},
		"it has another certificate": func(t *testing.T, s *server) {
			_, err := Engine{}.Connect(t.Context(), login(s.addr, other), ended)
			if c := (*remote.ChangedError)(nil); !errors.As(err, &c) || c.Got != s.sum || c.Want != other {
				t.Errorf("%v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			try(t, s)
			plain, secret, conns := s.heard()
			if secret != "" {
				t.Errorf("it heard %d bytes within TLS", len(secret))
			}
			if conns != 1 || bytes.Contains([]byte(plain), []byte("ana")) {
				t.Errorf("%d connections, and before TLS it heard %q", conns, plain)
			}
		})
	}
}

// The control of the test above: the machine that was agreed to is spoken to. This one then hangs up.
func TestTheRightMachineIsSpokenTo(t *testing.T) {
	s := newServer(t)
	_, err := Engine{}.Connect(t.Context(), login(s.addr, s.sum), remote.Events{})
	if !errors.Is(err, remote.ErrRefused) {
		t.Errorf("%v", err)
	}
	if _, secret, _ := s.heard(); secret == "" {
		t.Error("it heard nothing within TLS")
	}
}

func TestNobodyIsSignedInToWithoutAFingerprint(t *testing.T) {
	s := newServer(t)
	for _, none := range []remote.Fingerprint{"", "00", noFingerprint} {
		if _, err := (Engine{}).Connect(t.Context(), login(s.addr, none), remote.Events{}); !errors.Is(err, remote.ErrNoFingerprint) {
			t.Errorf("%q: %v", none, err)
		}
	}
	if _, _, conns := s.heard(); conns != 0 {
		t.Errorf("%d connections", conns)
	}
}

func TestNoAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close()
	if _, err := (Engine{}).Fingerprint(t.Context(), remote.Target{Addr: gone}); !errors.Is(err, remote.ErrUnreachable) {
		t.Errorf("nobody listens: %v", err)
	}
	silent, err := net.Listen("tcp", "127.0.0.1:0") // takes the connection, and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := (Engine{}).Fingerprint(ctx, remote.Target{Addr: silent.Addr().String()}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a silent one: %v", err)
	}
}

// The right machine that falls silent during the sign-in is out of reach, and has not refused anybody: a program
// that connects again after a lost line goes on trying.
func TestSilenceDuringTheSignInIsNoRefusal(t *testing.T) {
	if testing.Short() {
		t.Skip("it waits for signInWait")
	}
	t.Parallel()
	s := newSlowServer(t, 6*time.Second)
	from := time.Now()
	_, err := Engine{}.Connect(t.Context(), login(s.addr, s.sum), remote.Events{})
	if !errors.Is(err, remote.ErrUnreachable) || errors.Is(err, remote.ErrRefused) {
		t.Errorf("%v", err)
	}
	if took := time.Since(from); took < signInWait-time.Second || took > signInWait+2*time.Second {
		t.Errorf("it took %v, and %v is the limit", took, signInWait)
	}
}
