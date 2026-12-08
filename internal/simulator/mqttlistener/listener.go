// Package mqttlistener serves an embedded broker's (mochi) connections on a
// net.Listener, in place of mochi's listeners.Net, whose Close can deadlock the broker's.
// The simulated BMW stream serves on it, and so do the tests that embed a broker.
//
// listeners.Net's Close closes its clients through Clients.GetByListener, which takes the
// clients' read lock twice: a session ending between the two (Clients.Delete, a writer
// queued on the lock) blocks the second for good, and the broker's Close with it
// (mochi-mqtt/server#488, still in v2.7.9). A Listener closes the connections it accepted
// itself, without that lock, and waits for their sessions to end. Back to
// listeners.NewNet once a release of mochi fixes it.
package mqttlistener

import (
	"log/slog"
	"net"
	"sync"

	"github.com/mochi-mqtt/server/v2/listeners"
)

// Listener serves a broker's connections on a net.Listener: plain, or over TLS when it
// is one of tls.NewListener.
type Listener struct {
	id  string
	ln  net.Listener
	log *slog.Logger

	mu       sync.Mutex
	closed   bool
	conns    map[net.Conn]struct{} // the connections open
	sessions sync.WaitGroup        // their sessions, until mochi is done with them
}

// New creates the listener id, served on ln once added to a broker.
func New(id string, ln net.Listener) *Listener {
	return &Listener{id: id, ln: ln, conns: map[net.Conn]struct{}{}}
}

// Init is called by the broker as the listener is added: it logs on the broker's logger.
func (l *Listener) Init(log *slog.Logger) error { l.log = log; return nil }

// ID returns the listener's identifier.
func (l *Listener) ID() string { return l.id }

// Address returns the address it accepts connections on.
func (l *Listener) Address() string { return l.ln.Addr().String() }

// Protocol returns the network it accepts connections on.
func (l *Listener) Protocol() string { return l.ln.Addr().Network() }

// Serve hands each connection to the broker until the listener is closed.
func (l *Listener) Serve(establish listeners.EstablishFn) {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			return
		}
		l.mu.Lock()
		if l.closed { // accepted as it closed
			l.mu.Unlock()
			_ = conn.Close()
			return
		}
		l.conns[conn] = struct{}{}
		l.sessions.Add(1)
		l.mu.Unlock()
		go func() {
			defer l.sessions.Done()
			if err := establish(l.id, conn); err != nil {
				l.log.Warn("MQTT connection", "listener", l.id, "error", err)
			}
			l.mu.Lock()
			delete(l.conns, conn)
			l.mu.Unlock()
		}()
	}
}

// Close stops accepting connections, closes those open, and waits for their sessions
// to end: closing its connection ends a session's read, as mochi's own Stop does. The
// broker's closeClients is not called (see the package's comment).
func (l *Listener) Close(listeners.CloseFn) {
	l.mu.Lock()
	l.closed = true
	_ = l.ln.Close()
	for conn := range l.conns {
		_ = conn.Close()
	}
	l.mu.Unlock()
	l.sessions.Wait()
}
