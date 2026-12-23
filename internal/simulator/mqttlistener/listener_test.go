package mqttlistener

import (
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
)

// serve starts a broker on a Listener on the loopback, and returns it with its address.
func serve(t *testing.T) (*mochi.Server, string) {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := mochi.New(&mochi.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := srv.AddHook(new(auth.AllowHook), nil); err != nil {
		t.Fatal(err)
	}
	if err := srv.AddListener(New("test", ln)); err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(); err != nil {
		t.Fatal(err)
	}
	return srv, "tcp://" + ln.Addr().String()
}

// connect opens a session on the broker at addr; lost is told when the broker cuts it.
func connect(t *testing.T, addr string) (cl paho.Client, lost <-chan struct{}) {
	t.Helper()
	ch := make(chan struct{}, 1)
	cl = paho.NewClient(paho.NewClientOptions().AddBroker(addr).SetClientID("test").SetProtocolVersion(4).
		SetAutoReconnect(false).SetConnectionLostHandler(func(paho.Client, error) { ch <- struct{}{} }))
	if tok := cl.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("connect: %v", tok.Error())
	}
	t.Cleanup(func() { cl.Disconnect(0) })
	return cl, ch
}

// closed closes srv, and fails unless it returns within a few seconds.
func closed(t *testing.T, srv *mochi.Server) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- srv.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the broker's Close did not return")
	}
}

// mochi's own listener closes its clients through Clients.GetByListener, which takes
// their read lock twice: a writer queued on the lock between the two blocks it for
// good. This one closes the broker while another goroutine holds that lock.
func TestCloseWithoutClientsLock(t *testing.T) {
	srv, addr := serve(t)
	cl, _ := connect(t, addr)
	cl.Disconnect(0)
	for i := 0; srv.Clients.Len() > 0; i++ { // a session that would end holds the lock
		time.Sleep(10 * time.Millisecond)
		if i == 500 {
			t.Fatal("the session did not end")
		}
	}
	srv.Clients.Lock()
	defer srv.Clients.Unlock()
	closed(t, srv)
}

// Close cuts the sessions still open, and returns once they ended.
func TestCloseCutsSessions(t *testing.T) {
	srv, addr := serve(t)
	_, lost := connect(t, addr)
	closed(t, srv)
	select {
	case <-lost:
	case <-time.After(5 * time.Second):
		t.Fatal("the session was not cut")
	}
	if n := srv.Clients.Len(); n != 0 {
		t.Errorf("%d sessions left", n)
	}
}
