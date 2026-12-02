package webhookrecv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"runsten/internal/platform/clock"
	"runsten/internal/webhook"
)

// Standard Webhooks' public test vector's secret.
const secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" //nolint:gosec // public test vector

type fixed time.Time

func (f fixed) Now() time.Time { return time.Time(f) }

var _ clock.Clock = fixed{}

func post(t *testing.T, h http.Handler, path, body string, hdr map[string]string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func signed(t *testing.T, id string, at time.Time, body string) map[string]string {
	t.Helper()
	sig, err := webhook.Sign([]string{secret}, id, at, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		webhook.HeaderID: id, webhook.HeaderTimestamp: strconv.FormatInt(at.Unix(), 10), webhook.HeaderSignature: sig,
	}
}

func report(t *testing.T, h http.Handler) Report {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, Prefix, nil))
	var r Report
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestReceive(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	h := NewHandler(fixed(now))
	body := `{"type":"trip.completed","timestamp":"2026-11-30T08:12:03Z","data":{}}`

	if got := post(t, h, Prefix, body, signed(t, "msg_1", now, body)); got != http.StatusServiceUnavailable {
		t.Errorf("without a secret: %d", got)
	}
	if got := post(t, h, Prefix+"/secret", "", nil); got != http.StatusBadRequest {
		t.Errorf("empty secret: %d", got)
	}
	if got := post(t, h, Prefix+"/secret", secret+"\n", nil); got != http.StatusNoContent {
		t.Fatalf("secret: %d", got)
	}
	if got := post(t, h, Prefix, body, signed(t, "msg_1", now, body)); got != http.StatusNoContent {
		t.Errorf("signed: %d", got)
	}
	if got := post(t, h, Prefix, body+" ", signed(t, "msg_1", now, body)); got != http.StatusUnauthorized {
		t.Errorf("body changed: %d", got)
	}
	if got := post(t, h, Prefix, body, signed(t, "msg_1", now.Add(-time.Hour), body)); got != http.StatusUnauthorized {
		t.Errorf("stale: %d", got)
	}
	if got := post(t, h, Prefix, body, nil); got != http.StatusUnauthorized {
		t.Errorf("unsigned: %d", got)
	}
	notEvent := `{"x":1}`
	if got := post(t, h, Prefix, notEvent, signed(t, "msg_2", now, notEvent)); got != http.StatusBadRequest {
		t.Errorf("not an event: %d", got)
	}
	r := report(t, h)
	if r.Rejected != 4 || len(r.Received) != 1 || r.Received[0].ID != "msg_1" || r.Received[0].Type != "trip.completed" {
		t.Errorf("report: %+v", r)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodDelete, Prefix, nil))
	if r := report(t, h); rec.Code != http.StatusNoContent || r.Rejected != 0 || len(r.Received) != 0 {
		t.Errorf("reset: %d %+v", rec.Code, r)
	}
}
