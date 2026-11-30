package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// memWebhooks is an in-memory Webhooks.
type memWebhooks struct {
	mu         sync.Mutex
	hooks      map[string][]Webhook // by account, oldest first
	secrets    map[string]string    // by webhook
	payloads   map[string][]byte    // by delivery
	deliveries map[string][]WebhookDelivery
	next       int
	writes     int
	err        error // returned by every call when set
}

func newMemWebhooks() *memWebhooks {
	return &memWebhooks{
		hooks: map[string][]Webhook{}, secrets: map[string]string{}, payloads: map[string][]byte{},
		deliveries: map[string][]WebhookDelivery{},
	}
}

func (m *memWebhooks) id() string {
	m.next++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", m.next)
}

// find returns the index of the account's webhook; -1: none.
func (m *memWebhooks) find(accountID, id string) int {
	return slices.IndexFunc(m.hooks[accountID], func(w Webhook) bool { return w.ID == id })
}

func (m *memWebhooks) Webhooks(_ context.Context, accountID string) ([]Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.hooks[accountID]), m.err
}

func (m *memWebhooks) Webhook(_ context.Context, accountID, id string) (Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return Webhook{}, m.err
	}
	i := m.find(accountID, id)
	if i < 0 {
		return Webhook{}, ErrNotFound
	}
	return m.hooks[accountID][i], nil
}

func (m *memWebhooks) CreateWebhook(_ context.Context, accountID string, w Webhook, secret string, at time.Time) (Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return Webhook{}, m.err
	}
	if len(m.hooks[accountID]) >= MaxWebhooks {
		return Webhook{}, ErrTooManyWebhooks
	}
	m.writes++
	w.ID, w.CreatedAt, w.UpdatedAt = m.id(), at.UTC(), at.UTC()
	m.hooks[accountID] = append(m.hooks[accountID], w)
	m.secrets[w.ID] = secret
	return w, nil
}

func (m *memWebhooks) change(accountID, id string, f func(*Webhook)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	i := m.find(accountID, id)
	if i < 0 {
		return ErrNotFound
	}
	m.writes++
	f(&m.hooks[accountID][i])
	return nil
}

func (m *memWebhooks) UpdateWebhook(_ context.Context, accountID, id string, c WebhookChange, at time.Time) error {
	return m.change(accountID, id, func(w *Webhook) {
		if c.URL != nil {
			w.URL = *c.URL
		}
		if c.Description != nil {
			w.Description = *c.Description
		}
		if c.Events != nil {
			w.Events = c.Events
		}
		switch {
		case c.Enabled == nil:
		case *c.Enabled:
			w.DisabledAt, w.DisabledReason = time.Time{}, ""
		case w.DisabledAt.IsZero():
			w.DisabledAt, w.DisabledReason = at.UTC(), DisabledByUser
		}
		w.UpdatedAt = at.UTC()
	})
}

func (m *memWebhooks) RotateWebhookSecret(_ context.Context, accountID, id, secret string, at, previousUntil time.Time) (Webhook, error) {
	var out Webhook
	err := m.change(accountID, id, func(w *Webhook) {
		m.secrets[id] = secret
		w.PreviousSecretUntil, w.UpdatedAt = previousUntil.UTC(), at.UTC()
		out = *w
	})
	return out, err
}

func (m *memWebhooks) DeleteWebhook(_ context.Context, accountID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	i := m.find(accountID, id)
	if i < 0 {
		return ErrNotFound
	}
	m.writes++
	m.hooks[accountID] = slices.Delete(m.hooks[accountID], i, i+1)
	delete(m.deliveries, id)
	return nil
}

func (m *memWebhooks) QueueWebhookTest(_ context.Context, accountID, id string, payload []byte, at time.Time) (WebhookDelivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return WebhookDelivery{}, m.err
	}
	if m.find(accountID, id) < 0 {
		return WebhookDelivery{}, ErrNotFound
	}
	m.writes++
	d := WebhookDelivery{ID: m.id(), EventType: EventWebhookTest, CreatedAt: at.UTC(), NextAttemptAt: at.UTC()}
	m.deliveries[id] = append([]WebhookDelivery{d}, m.deliveries[id]...)
	m.payloads[d.ID] = payload
	return d, nil
}

func (m *memWebhooks) WebhookDeliveries(_ context.Context, accountID, id string, limit int) ([]WebhookDelivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	if m.find(accountID, id) < 0 {
		return nil, ErrNotFound
	}
	ds := m.deliveries[id]
	return slices.Clone(ds[:min(len(ds), limit)]), nil
}

// webhookID is a webhook's ID, which no account has.
const webhookID = "00000000-0000-4000-8000-000000000999"

// webhookBody is a webhook for the charges.
const webhookBody = `{"url":"https://n8n.example.com/webhook/runsten?token=abc","description":"n8n","events":["charge.completed"]}`

// webhookWith is webhookBody with its URL replaced.
func webhookWith(url string) string {
	return strings.Replace(webhookBody, "https://n8n.example.com/webhook/runsten?token=abc", url, 1)
}

// updateBody is a complete change of a webhook, enabled or not.
func updateBody(enabled bool) string {
	return fmt.Sprintf(`{"url":"https://hooks.example.org/x","description":"","events":["trip.completed"],"enabled":%t}`, enabled)
}

var secretPattern = regexp.MustCompile(`^whsec_[A-Za-z0-9+/]{32}$`)

type createdWebhook struct {
	Webhook struct {
		ID                  string     `json:"id"`
		Events              []string   `json:"events"`
		Enabled             bool       `json:"enabled"`
		DisabledReason      *string    `json:"disabled_reason"`
		PreviousSecretUntil *time.Time `json:"previous_secret_until"`
	} `json:"webhook"`
	Secret string `json:"secret"`
}

func readCreated(t *testing.T, body string) createdWebhook {
	t.Helper()
	var c createdWebhook
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return c
}

// TestWebhooksJSON: a webhook is created with its secret, returned once; read, changed,
// disabled and enabled, its secret replaced, tested, and removed; another account sees
// none of it.
func TestWebhooksJSON(t *testing.T) {
	e, c := readerEnv(t)
	u := e.api.URL + "/api/v1/webhooks"

	resp, body := get(t, noFollow(), u, c)
	if resp.status != http.StatusOK || body != `{"items":[],"public_only":false}`+"\n" {
		t.Fatalf("none: %d %s", resp.status, body)
	}

	created := `{"url":"https://n8n.example.com/webhook/runsten?token=abc","description":"n8n",` +
		`"events":["trip.completed","charge.completed","trip.completed"]}`
	resp, body = do(t, noFollow(), http.MethodPost, u, jsonType, created, c)
	if resp.status != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.status, body)
	}
	w := readCreated(t, body)
	id := w.Webhook.ID
	if !secretPattern.MatchString(w.Secret) || e.webhooks.secrets[id] != w.Secret ||
		!slices.Equal(w.Webhook.Events, []string{EventChargeCompleted, EventTripCompleted}) || !w.Webhook.Enabled {
		t.Errorf("created: %s", body)
	}
	_, body = get(t, noFollow(), u, c)
	golden(t, "webhooks.json", body)
	if strings.Contains(body, w.Secret) {
		t.Error("the list shows the secret")
	}
	if _, body := get(t, noFollow(), u, e.session(t, "other")); !strings.Contains(body, `"items":[]`) {
		t.Errorf("another account's webhooks: %s", body)
	}
	one := u + "/" + id
	if resp, body := get(t, noFollow(), one, c); resp.status != http.StatusOK || strings.Contains(body, "whsec_") {
		t.Errorf("get: %d %s", resp.status, body)
	}
	for _, missing := range []string{u + "/00000000-0000-4000-8000-999999999999", u + "/not-a-uuid"} {
		for _, r := range []struct{ method, path, body string }{
			{http.MethodGet, "", ""},
			{http.MethodPut, "", updateBody(true)},
			{http.MethodDelete, "", ""},
			{http.MethodPost, "/secret", ""},
			{http.MethodPost, "/test", ""},
			{http.MethodGet, "/deliveries", ""},
		} {
			resp, body := do(t, noFollow(), r.method, missing+r.path, jsonType, r.body, c)
			if resp.status != http.StatusNotFound {
				t.Errorf("%s %s%s: %d", r.method, missing, r.path, resp.status)
			}
			wantError(t, body, "not_found")
		}
	}
	if resp, _ := get(t, noFollow(), one, e.session(t, "other")); resp.status != http.StatusNotFound {
		t.Errorf("another account's webhook: %d", resp.status)
	}

	// Changed; disabled, then enabled.
	resp, body = do(t, noFollow(), http.MethodPut, one, jsonType, `{"url":"https://hooks.example.org/x","description":"n8n","events":["trip.completed"],"enabled":true}`, c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"url":"https://hooks.example.org/x"`) ||
		!strings.Contains(body, `"description":"n8n"`) || !strings.Contains(body, `"events":["trip.completed"]`) {
		t.Errorf("put: %d %s", resp.status, body)
	}
	resp, body = do(t, noFollow(), http.MethodPut, one, jsonType, updateBody(false), c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"enabled":false`) || !strings.Contains(body, `"disabled_reason":"user"`) {
		t.Errorf("disable: %d %s", resp.status, body)
	}
	resp, body = do(t, noFollow(), http.MethodPost, one+"/test", "", "", c)
	if resp.status != http.StatusConflict {
		t.Errorf("test while disabled: %d %s", resp.status, body)
	}
	wantError(t, body, "webhook_disabled")
	resp, body = do(t, noFollow(), http.MethodPut, one, jsonType, updateBody(true), c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"enabled":true`) || !strings.Contains(body, `"disabled_reason":null`) {
		t.Errorf("enable: %d %s", resp.status, body)
	}

	// The secret replaced: returned once, the previous one signing for a day.
	resp, body = do(t, noFollow(), http.MethodPost, one+"/secret", "", "", c)
	rotated := readCreated(t, body)
	if resp.status != http.StatusOK || !secretPattern.MatchString(rotated.Secret) || rotated.Secret == w.Secret ||
		e.webhooks.secrets[id] != rotated.Secret || rotated.Webhook.PreviousSecretUntil == nil ||
		!rotated.Webhook.PreviousSecretUntil.Equal(e.clk.Now().Add(SecretOverlap)) {
		t.Errorf("rotate: %d %s", resp.status, body)
	}

	// A test, queued at once, in the envelope of every event.
	resp, body = do(t, noFollow(), http.MethodPost, one+"/test", "", "", c)
	if resp.status != http.StatusAccepted || !strings.Contains(body, `"event_type":"webhook.test"`) || !strings.Contains(body, `"state":"pending"`) {
		t.Fatalf("test: %d %s", resp.status, body)
	}
	d := e.webhooks.deliveries[id][0]
	var payload struct {
		Type      string            `json:"type"`
		Timestamp time.Time         `json:"timestamp"`
		Data      map[string]string `json:"data"`
	}
	if err := json.Unmarshal(e.webhooks.payloads[d.ID], &payload); err != nil || payload.Type != EventWebhookTest ||
		!payload.Timestamp.Equal(e.clk.Now().Truncate(time.Second)) || payload.Data["webhook_id"] != id {
		t.Errorf("test payload: %s, %v", e.webhooks.payloads[d.ID], err)
	}
	// What the collector wrote of an attempt.
	e.webhooks.deliveries[id][0] = WebhookDelivery{
		ID: d.ID, EventType: d.EventType, CreatedAt: d.CreatedAt, Attempts: 2, LastAttemptAt: d.CreatedAt.Add(time.Minute),
		LastStatus: 503, LastFailure: string(deliveryHTTPStatus), AbandonedAt: d.CreatedAt.Add(time.Minute),
	}
	resp, body = get(t, noFollow(), one+"/deliveries", c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"state":"abandoned"`) || !strings.Contains(body, `"last_status":503`) ||
		!strings.Contains(body, `"last_failure":"http_status"`) || !strings.Contains(body, `"next_attempt_at":null`) {
		t.Errorf("deliveries: %d %s", resp.status, body)
	}

	// Removed.
	if resp, _ := do(t, noFollow(), http.MethodDelete, one, "", "", c); resp.status != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.status)
	}
	if resp, _ := get(t, noFollow(), one, c); resp.status != http.StatusNotFound {
		t.Errorf("after delete: %d", resp.status)
	}
}

// TestWebhooksChecked: what the schema cannot tell is checked, and the URL never repeated.
func TestWebhooksChecked(t *testing.T) {
	e, c := readerEnv(t)
	u := e.api.URL + "/api/v1/webhooks"
	for _, bad := range []string{
		webhookWith("ftp://example.com/hook"),
		webhookWith("https://"),
		webhookWith("https://user:hunter2@example.com/hook"),
		webhookWith("https://example.com/hook#hunter2"),
		webhookWith("https://example.com:0/hook"),
		webhookWith("https://example.com:65536/hook"),
		webhookWith("https:example.com"),
		webhookWith("https://%zz"),
		webhookWith(""),
		webhookWith("https://example.com/" + strings.Repeat("a", 2048)),
		strings.Replace(webhookBody, `"events":["charge.completed"]`, `"events":[]`, 1),
		strings.Replace(webhookBody, `"events":["charge.completed"]`, `"events":["webhook.test"]`, 1),
		strings.Replace(webhookBody, `,"events":["charge.completed"]`, ``, 1),
		strings.Replace(webhookBody, `"description":"n8n"`, `"description":"`+strings.Repeat("d", 201)+`"`, 1),
	} {
		resp, body := do(t, noFollow(), http.MethodPost, u, jsonType, bad, c)
		if resp.status != http.StatusBadRequest || strings.Contains(body, "hunter2") {
			t.Errorf("%.80s: %d %s", bad, resp.status, body)
		}
		wantError(t, body, "invalid_body")
	}
	if e.webhooks.writes != 0 {
		t.Errorf("%d writes", e.webhooks.writes)
	}
	// Plain HTTP and a path, a query and a port are fine on a self-hosted instance.
	resp, body := do(t, noFollow(), http.MethodPost, u, jsonType, webhookWith("http://homeassistant.local:8123/api/webhook/x?a=1"), c)
	if resp.status != http.StatusCreated {
		t.Fatalf("local: %d %s", resp.status, body)
	}
	one := u + "/" + readCreated(t, body).Webhook.ID
	// The scheme is stored lowercase, the rest as given.
	resp, body = do(t, noFollow(), http.MethodPut, one, jsonType,
		strings.Replace(updateBody(true), "https://hooks.example.org/x", "HTTPS://Hooks.example.org/X?Mode=Test", 1), c)
	if resp.status != http.StatusOK || !strings.Contains(body, `"url":"https://Hooks.example.org/X?Mode=Test"`) {
		t.Errorf("uppercase scheme: %d %s", resp.status, body)
	}
	for _, bad := range []string{
		strings.Replace(updateBody(true), "https://hooks.example.org/x", "ftp://example.com", 1),
		strings.Replace(updateBody(true), `["trip.completed"]`, `[]`, 1),
		strings.Replace(updateBody(true), `,"enabled":true`, ``, 1),
		webhookBody,
	} {
		resp, body := do(t, noFollow(), http.MethodPut, one, jsonType, bad, c)
		if resp.status != http.StatusBadRequest {
			t.Errorf("put %.60s: %d %s", bad, resp.status, body)
		}
		wantError(t, body, "invalid_body")
	}
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		target := u
		if method == http.MethodPut {
			target = one
		}
		resp, body := do(t, noFollow(), method, target, "text/plain", webhookBody, c)
		if resp.status != http.StatusUnsupportedMediaType {
			t.Errorf("%s not JSON: %d", method, resp.status)
		}
		wantError(t, body, "unsupported_media_type")
	}

	// The cap.
	for range MaxWebhooks - 1 {
		if resp, body := do(t, noFollow(), http.MethodPost, u, jsonType, webhookBody, c); resp.status != http.StatusCreated {
			t.Fatalf("create: %d %s", resp.status, body)
		}
	}
	resp, body = do(t, noFollow(), http.MethodPost, u, jsonType, webhookBody, c)
	if resp.status != http.StatusConflict {
		t.Errorf("beyond the cap: %d %s", resp.status, body)
	}
	wantError(t, body, "too_many_webhooks")

	// Failures: never a detail.
	e.webhooks.err = errors.New("boom")
	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, "", ""},
		{http.MethodPost, "", webhookBody},
	} {
		resp, body := do(t, noFollow(), r.method, u+r.path, jsonType, r.body, c)
		if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
			t.Errorf("%s %s failing: %d %s", r.method, r.path, resp.status, body)
		}
		wantError(t, body, "internal")
	}
	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, "", ""},
		{http.MethodPut, "", updateBody(true)},
		{http.MethodDelete, "", ""},
		{http.MethodPost, "/secret", ""},
		{http.MethodPost, "/test", ""},
		{http.MethodGet, "/deliveries", ""},
	} {
		resp, body := do(t, noFollow(), r.method, one+r.path, jsonType, r.body, c)
		if resp.status != http.StatusInternalServerError || strings.Contains(body, "boom") {
			t.Errorf("%s %s failing: %d %s", r.method, r.path, resp.status, body)
		}
		wantError(t, body, "internal")
	}
}

// TestWebhooksPublicOnly: an instance that sends to the Internet only refuses an address
// over plain HTTP, or on an address or a name of a local network.
func TestWebhooksPublicOnly(t *testing.T) {
	e, c := readerEnv(t)
	e.server.PublicDestinationsOnly = true
	u := e.api.URL + "/api/v1/webhooks"
	if _, body := get(t, noFollow(), u, c); !strings.Contains(body, `"public_only":true`) {
		t.Errorf("the rule is not told: %s", body)
	}
	for url, ok := range map[string]bool{
		"https://hooks.example.com/x?t=1":    true,
		"https://1.1.1.1/x":                  true,
		"HTTPS://hooks.example.com":          true,
		"http://hooks.example.com/x":         false,
		"HTTP://hooks.example.com/x":         false,
		"https://192.168.1.2/x":              false,
		"https://169.254.169.254/latest":     false,
		"https://[::1]:8443/x":               false,
		"https://localhost/x":                false,
		"https://localhost./x":               false,
		"https://homeassistant.:8123/x":      false,
		"https://homeassistant:8123/api/x":   false,
		"https://n8n.localhost/webhook/x":    false,
		"https://[fd00::1]/x":                false,
		"https://100.64.0.1/x":               false,
		"https://0.0.0.0/x":                  false,
		"https://homeassistant.local:8123/x": true, // a name: checked again when connecting
	} {
		resp, body := do(t, noFollow(), http.MethodPost, u, jsonType, webhookWith(url), c)
		switch {
		case ok && resp.status != http.StatusCreated:
			t.Errorf("%s: %d %s", url, resp.status, body)
		case !ok:
			if resp.status != http.StatusBadRequest {
				t.Errorf("%s: %d %s", url, resp.status, body)
			}
			wantError(t, body, "webhook_refused")
		}
	}
	id := e.webhooks.hooks[account][0].ID
	resp, body := do(t, noFollow(), http.MethodPut, u+"/"+id, jsonType, strings.Replace(updateBody(true), "https://", "http://", 1), c)
	if resp.status != http.StatusBadRequest {
		t.Errorf("put to plain HTTP: %d %s", resp.status, body)
	}
	wantError(t, body, "webhook_refused")
}

// TestWebhooksLimit: an account without webhooks neither adds, changes nor tests one; it
// reads and removes those it set before.
func TestWebhooksLimit(t *testing.T) {
	e, c := readerEnv(t)
	u := e.api.URL + "/api/v1/webhooks"
	resp, body := do(t, noFollow(), http.MethodPost, u, jsonType, webhookBody, c)
	if resp.status != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.status, body)
	}
	one := u + "/" + readCreated(t, body).Webhook.ID
	e.server.Limits = webhooksLimit{}
	if _, body := get(t, noFollow(), e.api.URL+"/api/v1/session", c); !strings.Contains(body, `"unavailable":["webhooks"]`) {
		t.Errorf("session: %s", body)
	}
	for _, r := range []struct{ method, url, body string }{
		{http.MethodPost, u, webhookBody},
		{http.MethodPut, one, updateBody(false)},
		{http.MethodPost, one + "/secret", ""},
		{http.MethodPost, one + "/test", ""},
	} {
		resp, body := do(t, noFollow(), r.method, r.url, jsonType, r.body, c)
		if resp.status != http.StatusForbidden {
			t.Errorf("%s %s without webhooks: %d %s", r.method, r.url, resp.status, body)
		}
		wantError(t, body, "feature_unavailable")
	}
	for _, r := range []struct {
		method, url string
		status      int
	}{
		{http.MethodGet, u, http.StatusOK},
		{http.MethodGet, one, http.StatusOK},
		{http.MethodGet, one + "/deliveries", http.StatusOK},
		{http.MethodDelete, one, http.StatusNoContent},
	} {
		if resp, body := do(t, noFollow(), r.method, r.url, "", "", c); resp.status != r.status {
			t.Errorf("%s %s without webhooks: %d %s", r.method, r.url, resp.status, body)
		}
	}
}

type webhooksLimit struct{}

func (webhooksLimit) Limits(context.Context, string, time.Time) (AccountLimits, error) {
	return AccountLimits{NoWebhooks: true}, nil
}
