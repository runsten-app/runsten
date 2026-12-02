// Package webhookrecv is the simulator's webhook receiver, for compose-test (ADR 0056): it
// verifies the Standard Webhooks signature of what it is posted with the secret it is
// given, and tells what it received. A test endpoint, never a model of a service.
package webhookrecv

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"

	"runsten/internal/platform/clock"
	"runsten/internal/webhook"
)

// Prefix is where the receiver is mounted: POST receives an event, GET lists what was
// received, DELETE forgets it, and POST Prefix/secret sets the secrets that sign.
const Prefix = "/_webhooks"

const (
	maxBody = 1 << 20
	// maxKept bounds the memory of a test endpoint.
	maxKept = 200
)

// Received is a delivery whose signature verified.
type Received struct {
	ID        string          `json:"id"`        // webhook-id
	Timestamp string          `json:"timestamp"` // webhook-timestamp
	Type      string          `json:"type"`      // the event's type
	Event     json.RawMessage `json:"event"`     // the body, as sent
}

// Report is what GET answers.
type Report struct {
	// Rejected counts the posts whose signature or timestamp did not verify.
	Rejected int        `json:"rejected"`
	Received []Received `json:"received"`
}

// Handler is the receiver. Until it is given a secret, it rejects everything.
type Handler struct {
	clk clock.Clock
	mux *http.ServeMux

	mu       sync.Mutex
	secrets  []string
	rejected int
	received []Received
}

// NewHandler returns a receiver that reads wall time from clk: the webhook-timestamp is
// the sender's real time, never the accelerated clock of a scenario.
func NewHandler(clk clock.Clock) *Handler {
	h := &Handler{clk: clk, mux: http.NewServeMux(), received: []Received{}}
	h.mux.HandleFunc("POST "+Prefix, h.receive)
	h.mux.HandleFunc("GET "+Prefix, h.report)
	h.mux.HandleFunc("DELETE "+Prefix, h.reset)
	h.mux.HandleFunc("POST "+Prefix+"/secret", h.setSecret)
	return h
}

// ServeHTTP serves the receiver's routes.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// setSecret takes the secrets, one whsec_ per line or space, as the body; it forgets what
// was received. Nothing is checked about them here: a delivery signed with another is
// simply rejected.
func (h *Handler) setSecret(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		http.Error(w, "unreadable body", http.StatusBadRequest)
		return
	}
	secrets := strings.Fields(string(b))
	if len(secrets) == 0 {
		http.Error(w, "a whsec_ secret expected", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	h.secrets, h.rejected, h.received = secrets, 0, []Received{}
	h.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) reset(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	h.rejected, h.received = 0, []Received{}
	h.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) report(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	out := Report{Rejected: h.rejected, Received: append([]Received{}, h.received...)}
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// receive verifies the delivery as a receiver should, and answers 204 when it does; 401
// otherwise (the timestamp is checked first), 503 for a timestamp within the tolerance
// before any secret is given, 400 for a body unreadable or not an event: the sender
// counts each as a failed attempt.
func (h *Handler) receive(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "unreadable body", http.StatusBadRequest)
		return
	}
	id, ts := r.Header.Get(webhook.HeaderID), r.Header.Get(webhook.HeaderTimestamp)
	h.mu.Lock()
	defer h.mu.Unlock()
	err = webhook.Verify(h.secrets, id, ts, r.Header.Get(webhook.HeaderSignature), body, h.clk.Now(), webhook.Tolerance)
	if err != nil {
		h.rejected++
		status := http.StatusUnauthorized
		if errors.Is(err, webhook.ErrSecret) {
			status = http.StatusServiceUnavailable // no secret given yet
		}
		http.Error(w, "signature refused", status)
		return
	}
	var env struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(body, &env) != nil || env.Type == "" {
		h.rejected++
		http.Error(w, "not an event", http.StatusBadRequest)
		return
	}
	if len(h.received) < maxKept {
		h.received = append(h.received, Received{ID: id, Timestamp: ts, Type: env.Type, Event: body})
	}
	w.WriteHeader(http.StatusNoContent)
}
