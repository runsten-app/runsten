package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// The account's webhooks (ADR 0056): addresses the collector sends the settled trips and
// charges to, in HTTP POSTs signed as Standard Webhooks sign them. Several per account,
// each with its secret, returned once, and the events it wants. Managed with the session
// alone: an access token neither reads nor changes them, nor learns where the data goes.

// MaxWebhooks bounds the addresses of an account: a safety cap, well above use.
const MaxWebhooks = 10

// SecretOverlap is how long a secret replaced still signs, beside the new one: the
// receiver has the time to take the new one.
const SecretOverlap = 24 * time.Hour

// DeliveriesShown is how many of an address's latest deliveries are listed.
const DeliveriesShown = 50

// ErrTooManyWebhooks is the refusal of a webhook beyond MaxWebhooks.
var ErrTooManyWebhooks = errors.New("too many webhooks")

// The events a webhook sends.
const (
	EventTripCompleted   = "trip.completed"
	EventChargeCompleted = "charge.completed"
	// EventWebhookTest is sent on the user's demand only: never in an address's events.
	EventWebhookTest = "webhook.test"
)

// The reasons an address is disabled.
const (
	DisabledByUser = "user"
	// DisabledFailing: every delivery to it failed for days.
	DisabledFailing = "failing"
	// DisabledGone: it answered 410 Gone.
	DisabledGone = "gone"
)

// Webhooks keeps the account's webhooks and their deliveries. Every method is restricted
// to the account: another account's address is not found (ErrNotFound).
type Webhooks interface {
	// Webhooks are the account's addresses, oldest first.
	Webhooks(ctx context.Context, accountID string) ([]Webhook, error)
	Webhook(ctx context.Context, accountID, id string) (Webhook, error)
	// CreateWebhook stores w (its URL, description and events) with its secret, as of
	// at, and returns it as stored, from the same transaction; ErrTooManyWebhooks at
	// MaxWebhooks.
	CreateWebhook(ctx context.Context, accountID string, w Webhook, secret string, at time.Time) (Webhook, error)
	// UpdateWebhook changes what c sets, as of at.
	UpdateWebhook(ctx context.Context, accountID, id string, c WebhookChange, at time.Time) error
	// RotateWebhookSecret replaces the secret, the previous one signing until
	// previousUntil, and returns the webhook as stored, from the same transaction.
	RotateWebhookSecret(ctx context.Context, accountID, id, secret string, at, previousUntil time.Time) (Webhook, error)
	// DeleteWebhook removes the address and its deliveries.
	DeleteWebhook(ctx context.Context, accountID, id string) error
	// QueueWebhookTest queues a webhook.test of payload to the address, due at at.
	QueueWebhookTest(ctx context.Context, accountID, id string, payload []byte, at time.Time) (WebhookDelivery, error)
	// WebhookDeliveries are the address's latest deliveries, newest first, at most limit.
	WebhookDeliveries(ctx context.Context, accountID, id string, limit int) ([]WebhookDelivery, error)
}

// Webhook is an address of the account. Its secret is never read back.
type Webhook struct {
	ID          string
	URL         string
	Description string
	Events      []string
	// PreviousSecretUntil: the secret a rotation replaced still signs until then; zero:
	// none does.
	PreviousSecretUntil time.Time
	DisabledAt          time.Time // zero: enabled
	DisabledReason      string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// WebhookChange is what an update sets; nil: kept.
type WebhookChange struct {
	URL         *string
	Description *string
	Events      []string
	// Enabled: true enables the address again, whatever disabled it; false disables
	// it, keeping the reason of an address disabled already.
	Enabled *bool
}

// WebhookDelivery is a delivery of an event to an address.
type WebhookDelivery struct {
	ID            string
	EventType     string
	CreatedAt     time.Time
	Attempts      int
	NextAttemptAt time.Time // zero: none, it is over
	LastAttemptAt time.Time // zero: not attempted yet
	LastStatus    int       // the HTTP status of the latest attempt; 0: none
	LastFailure   string
	DeliveredAt   time.Time
	AbandonedAt   time.Time
}

type webhookEventJSON string

// Schema lists the events an address may want.
func (webhookEventJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(webhookEventJSON(EventTripCompleted), webhookEventJSON(EventChargeCompleted))
}

type deliveryEventJSON string

// Schema lists the events a delivery may carry.
func (deliveryEventJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(deliveryEventJSON(EventTripCompleted), deliveryEventJSON(EventChargeCompleted),
		deliveryEventJSON(EventWebhookTest))
}

type disabledReasonJSON string

// Schema lists the reasons.
func (disabledReasonJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(disabledReasonJSON(DisabledByUser), disabledReasonJSON(DisabledFailing), disabledReasonJSON(DisabledGone))
}

type deliveryFailureJSON string

// The kinds of failure of a delivery, as the collector writes them.
const (
	deliveryUnreachable    deliveryFailureJSON = "unreachable"
	deliveryRefusedAddress deliveryFailureJSON = "refused_address"
	deliveryTLS            deliveryFailureJSON = "tls"
	deliveryTimeout        deliveryFailureJSON = "timeout"
	deliveryRedirect       deliveryFailureJSON = "redirect"
	deliveryHTTPStatus     deliveryFailureJSON = "http_status"
)

// Schema lists the kinds.
func (deliveryFailureJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(deliveryUnreachable, deliveryRefusedAddress, deliveryTLS, deliveryTimeout, deliveryRedirect,
		deliveryHTTPStatus)
}

type deliveryStateJSON string

const (
	deliveryPending   deliveryStateJSON = "pending"
	deliveryDelivered deliveryStateJSON = "delivered"
	deliveryAbandoned deliveryStateJSON = "abandoned"
)

// Schema lists the states.
func (deliveryStateJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(deliveryPending, deliveryDelivered, deliveryAbandoned)
}

type webhookJSON struct {
	ID                  string                   `json:"id" format:"uuid"`
	URL                 string                   `json:"url" doc:"Where the events are posted."`
	Description         string                   `json:"description" doc:"The user's note; empty: none."`
	Events              []webhookEventJSON       `json:"events" nullable:"false" minItems:"1" doc:"The events posted to it. trip.completed: a trip settled, which no later reading can change. charge.completed: a charge settled, as the trip."`
	Enabled             bool                     `json:"enabled" doc:"Events are queued for it. false: nothing is, until it is enabled again; what happened meanwhile is never sent."`
	DisabledAt          *time.Time               `json:"disabled_at" pattern:"Z$" doc:"When it was disabled; null: enabled."`
	DisabledReason      null[disabledReasonJSON] `json:"disabled_reason" doc:"user: by the user. failing: every delivery to it failed for five days. gone: it answered 410 Gone. null: enabled."`
	PreviousSecretUntil *time.Time               `json:"previous_secret_until" pattern:"Z$" doc:"The secret a rotation replaced still signs the deliveries until then, beside the new one; null: none does."`
	CreatedAt           time.Time                `json:"created_at" pattern:"Z$"`
	UpdatedAt           time.Time                `json:"updated_at" pattern:"Z$"`
}

type webhookListJSON struct {
	Items []webhookJSON `json:"items" nullable:"false" doc:"Oldest first."`
	// PublicOnly is the instance's rule, which the interface tells before a refusal.
	PublicOnly bool `json:"public_only" doc:"The instance sends to addresses on the Internet only, over HTTPS: an address on a local network must be exposed to it."`
}

type webhookSecretJSON struct {
	Webhook webhookJSON `json:"webhook"`
	Secret  string      `json:"secret" pattern:"^whsec_[A-Za-z0-9+/]+=*$" doc:"The signing secret, as Standard Webhooks writes it: shown this once, never again. The deliveries are signed with it (webhook-signature)." example:"whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"`
}

type webhookCreateJSON struct {
	URL         string             `json:"url" minLength:"1" maxLength:"2048" doc:"http:// or https://, with a path and a query if needed; no credentials, no fragment." example:"https://n8n.example.com/webhook/runsten"`
	Description string             `json:"description" maxLength:"200" doc:"The user's note; empty: none."`
	Events      []webhookEventJSON `json:"events" minItems:"1" nullable:"false"`
}

type webhookUpdateJSON struct {
	URL         string             `json:"url" minLength:"1" maxLength:"2048" doc:"As at its creation. The secret stays."`
	Description string             `json:"description" maxLength:"200"`
	Events      []webhookEventJSON `json:"events" minItems:"1" nullable:"false"`
	Enabled     bool               `json:"enabled" doc:"true enables it again, whatever disabled it; false disables it, keeping why it was disabled already."`
}

type deliveryJSON struct {
	ID            string                    `json:"id" format:"uuid" doc:"The webhook-id of the delivery, the same at every attempt."`
	EventType     deliveryEventJSON         `json:"event_type"`
	State         deliveryStateJSON         `json:"state" doc:"pending: to be attempted at next_attempt_at. delivered: an attempt got a 2xx. abandoned: its last attempt failed."`
	CreatedAt     time.Time                 `json:"created_at" pattern:"Z$" doc:"When it was queued."`
	Attempts      int                       `json:"attempts" minimum:"0"`
	NextAttemptAt *time.Time                `json:"next_attempt_at" pattern:"Z$" doc:"null once delivered or abandoned."`
	LastAttemptAt *time.Time                `json:"last_attempt_at" pattern:"Z$" doc:"null: not attempted yet."`
	LastStatus    *int                      `json:"last_status" minimum:"100" maximum:"599" doc:"The HTTP status of the latest attempt; null: it got none."`
	LastFailure   null[deliveryFailureJSON] `json:"last_failure" doc:"The kind of failure of the latest attempt, never the response's body. unreachable: no connection to the host. refused_address: the instance does not send to the host's address. tls: the TLS handshake failed. timeout: no answer within 10 seconds. redirect: a redirection, which is not followed. http_status: a status other than 2xx (last_status). null: none."`
	DeliveredAt   *time.Time                `json:"delivered_at" pattern:"Z$"`
	AbandonedAt   *time.Time                `json:"abandoned_at" pattern:"Z$"`
}

type webhookInput struct {
	ID string `path:"id" doc:"The webhook ID."`
}

type webhookCreateInput struct {
	Body webhookCreateJSON
}

type webhookUpdateInput struct {
	ID   string `path:"id" doc:"The webhook ID."`
	Body webhookUpdateJSON
}

func webhookOf(w Webhook) webhookJSON {
	out := webhookJSON{
		ID: w.ID, URL: w.URL, Description: w.Description, Events: []webhookEventJSON{}, Enabled: w.DisabledAt.IsZero(),
		DisabledAt: timeOrNil(w.DisabledAt), PreviousSecretUntil: timeOrNil(w.PreviousSecretUntil),
		CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
	for _, e := range w.Events {
		out.Events = append(out.Events, webhookEventJSON(e))
	}
	if w.DisabledReason != "" {
		out.DisabledReason = known(disabledReasonJSON(w.DisabledReason))
	}
	return out
}

func deliveryOf(d WebhookDelivery) deliveryJSON {
	out := deliveryJSON{
		ID: d.ID, EventType: deliveryEventJSON(d.EventType), State: deliveryPending, CreatedAt: d.CreatedAt,
		Attempts: d.Attempts, NextAttemptAt: timeOrNil(d.NextAttemptAt), LastAttemptAt: timeOrNil(d.LastAttemptAt),
		DeliveredAt: timeOrNil(d.DeliveredAt), AbandonedAt: timeOrNil(d.AbandonedAt),
	}
	switch {
	case !d.DeliveredAt.IsZero():
		out.State = deliveryDelivered
	case !d.AbandonedAt.IsZero():
		out.State = deliveryAbandoned
	}
	if d.LastStatus != 0 {
		out.LastStatus = &d.LastStatus
	}
	if d.LastFailure != "" {
		out.LastFailure = known(deliveryFailureJSON(d.LastFailure))
	}
	return out
}

// eventsOf are the events, each once, in a stable order.
func eventsOf(in []webhookEventJSON) []string {
	out := make([]string, 0, len(in))
	for _, e := range in {
		out = append(out, string(e))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// newWebhookSecret is a secret as Standard Webhooks writes them: whsec_ and 24 random
// bytes in base64.
func newWebhookSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return "whsec_" + base64.StdEncoding.EncodeToString(b)
}

// webhookError answers a store's error.
func (s *Server) webhookError(msg string, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	case errors.Is(err, ErrTooManyWebhooks):
		return apiError(http.StatusConflict, codeTooManyWebhooks, fmt.Sprintf("an account has at most %d webhooks", MaxWebhooks))
	}
	return s.internal(msg, err)
}

// checkWebhookURL checks an address as far as its URL tells; the collector checks every
// address again when it connects.
// It returns the URL to store: its scheme lowercase, the rest as given.
func (s *Server) checkWebhookURL(raw string) (string, error) {
	host, err := webhookHost(raw)
	if err != nil {
		return "", apiError(http.StatusBadRequest, codeInvalidBody, "body.url: "+err.Error())
	}
	scheme, rest, _ := strings.Cut(raw, ":")
	raw = strings.ToLower(scheme) + ":" + rest
	if s.PublicDestinationsOnly {
		if why := publicWebhook(raw, host); why != "" {
			return "", apiError(http.StatusBadRequest, codeWebhookRefused, why)
		}
	}
	return raw, nil
}

func (s *Server) listWebhooks(ctx context.Context, _ *struct{}) (*body[webhookListJSON], error) {
	ws, err := s.Webhooks.Webhooks(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, s.internal("webhooks not read", err)
	}
	out := webhookListJSON{Items: []webhookJSON{}, PublicOnly: s.PublicDestinationsOnly}
	for _, w := range ws {
		out.Items = append(out.Items, webhookOf(w))
	}
	return respond(out), nil
}

func (s *Server) createWebhook(ctx context.Context, in *webhookCreateInput) (*body[webhookSecretJSON], error) {
	account := sessionFrom(ctx).AccountID
	u, err := s.checkWebhookURL(in.Body.URL)
	if err != nil {
		return nil, err
	}
	secret := newWebhookSecret()
	w := Webhook{URL: u, Description: in.Body.Description, Events: eventsOf(in.Body.Events)}
	// The webhook as stored comes back with the write: a secret stored is never left
	// unanswered by a read failing after it.
	if w, err = s.Webhooks.CreateWebhook(ctx, account, w, secret, s.Clock.Now()); err != nil {
		return nil, s.webhookError("webhook not stored", err)
	}
	s.Log.Info("webhook created", "account", account, "webhook", w.ID)
	return respond(webhookSecretJSON{Webhook: webhookOf(w), Secret: secret}), nil
}

func (s *Server) getWebhook(ctx context.Context, in *webhookInput) (*body[webhookJSON], error) {
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	}
	w, err := s.Webhooks.Webhook(ctx, sessionFrom(ctx).AccountID, in.ID)
	if err != nil {
		return nil, s.webhookError("webhook not read", err)
	}
	return respond(webhookOf(w)), nil
}

func (s *Server) putWebhook(ctx context.Context, in *webhookUpdateInput) (*body[webhookJSON], error) {
	account := sessionFrom(ctx).AccountID
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	}
	u, err := s.checkWebhookURL(in.Body.URL)
	if err != nil {
		return nil, err
	}
	c := WebhookChange{
		URL: &u, Description: &in.Body.Description, Events: eventsOf(in.Body.Events), Enabled: &in.Body.Enabled,
	}
	if err := s.Webhooks.UpdateWebhook(ctx, account, in.ID, c, s.Clock.Now()); err != nil {
		return nil, s.webhookError("webhook not stored", err)
	}
	s.Log.Info("webhook changed", "account", account, "webhook", in.ID)
	return s.getWebhook(ctx, &webhookInput{ID: in.ID})
}

func (s *Server) deleteWebhook(ctx context.Context, in *webhookInput) (*struct{}, error) {
	account := sessionFrom(ctx).AccountID
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	}
	if err := s.Webhooks.DeleteWebhook(ctx, account, in.ID); err != nil {
		return nil, s.webhookError("webhook not deleted", err)
	}
	s.Log.Info("webhook deleted", "account", account, "webhook", in.ID)
	return &struct{}{}, nil
}

func (s *Server) rotateWebhookSecret(ctx context.Context, in *webhookInput) (*body[webhookSecretJSON], error) {
	account := sessionFrom(ctx).AccountID
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	}
	secret, now := newWebhookSecret(), s.Clock.Now()
	w, err := s.Webhooks.RotateWebhookSecret(ctx, account, in.ID, secret, now, now.Add(SecretOverlap))
	if err != nil {
		return nil, s.webhookError("webhook secret not stored", err)
	}
	s.Log.Info("webhook secret rotated", "account", account, "webhook", in.ID)
	return respond(webhookSecretJSON{Webhook: webhookOf(w), Secret: secret}), nil
}

// EventPayload is the body of a webhook's event: Standard Webhooks' envelope, its type,
// the time it was queued at, to the second, and its data. The collector builds its
// events' with it, the test's here: every event has the same envelope.
func EventPayload(eventType string, at time.Time, data any) ([]byte, error) {
	b, err := json.Marshal(struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Data      any    `json:"data"`
	}{eventType, at.UTC().Format(time.RFC3339), data})
	if err != nil {
		return nil, fmt.Errorf("%s payload: %w", eventType, err)
	}
	return b, nil
}

// testPayload is the body of a webhook.test.
func testPayload(id string, at time.Time) ([]byte, error) {
	return EventPayload(EventWebhookTest, at, map[string]string{"webhook_id": id})
}

func (s *Server) testWebhook(ctx context.Context, in *webhookInput) (*body[deliveryJSON], error) {
	account := sessionFrom(ctx).AccountID
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	}
	w, err := s.Webhooks.Webhook(ctx, account, in.ID)
	if err != nil {
		return nil, s.webhookError("webhook not read", err)
	}
	if !w.DisabledAt.IsZero() {
		return nil, apiError(http.StatusConflict, codeWebhookDisabled, "the webhook is disabled: enable it first")
	}
	now := s.Clock.Now()
	payload, err := testPayload(in.ID, now)
	if err != nil {
		return nil, s.internal("webhook test not built", err)
	}
	d, err := s.Webhooks.QueueWebhookTest(ctx, account, in.ID, payload, now)
	if err != nil {
		return nil, s.webhookError("webhook test not queued", err)
	}
	return respond(deliveryOf(d)), nil
}

type deliveriesJSON struct {
	Items []deliveryJSON `json:"items" nullable:"false" doc:"The latest deliveries, newest first, at most 50; each kept 30 days after it is over."`
}

func (s *Server) webhookDeliveries(ctx context.Context, in *webhookInput) (*body[deliveriesJSON], error) {
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such webhook")
	}
	ds, err := s.Webhooks.WebhookDeliveries(ctx, sessionFrom(ctx).AccountID, in.ID, DeliveriesShown)
	if err != nil {
		return nil, s.webhookError("webhook deliveries not read", err)
	}
	out := deliveriesJSON{Items: []deliveryJSON{}}
	for _, d := range ds {
		out.Items = append(out.Items, deliveryOf(d))
	}
	return respond(out), nil
}

// webhookHost checks an address and returns its host, lowercase, without brackets. The
// errors never repeat the URL: its query may hold a token.
func webhookHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", errors.New("not a URL")
	case u.Scheme != "http" && u.Scheme != "https":
		return "", errors.New("the scheme must be http or https")
	case u.User != nil:
		return "", errors.New("no credentials in the URL")
	case u.Opaque != "" || u.Fragment != "" || strings.HasSuffix(raw, "#"):
		return "", errors.New("no fragment")
	case u.Hostname() == "":
		return "", errors.New("a host is required")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", errors.New("the port must be between 1 and 65535")
		}
	}
	return strings.ToLower(u.Hostname()), nil
}

// publicWebhook returns why an instance that sends to the Internet only refuses an
// address, as far as its URL tells without resolving its name; empty: it does not.
func publicWebhook(raw, host string) string {
	if strings.HasPrefix(strings.ToLower(raw), "http://") {
		return "this instance sends over HTTPS only (https://)"
	}
	if localHost(host) {
		return "this instance does not send to a local or reserved address"
	}
	return ""
}

func (s *Server) registerWebhooks(api huma.API) {
	registerWebhookEvents(api)
	readErrs := map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errSessionOnly, http.StatusInternalServerError: errInternal,
	}
	oneErrs := map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errSessionOnly, http.StatusNotFound: errWebhook,
		http.StatusInternalServerError: errInternal,
	}
	const urlErrs = " The URL is checked beyond its schema. `webhook_refused`: the instance sends to addresses on the " +
		"Internet only, over HTTPS (`public_only`), and the URL names another."
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "listWebhooks", Method: http.MethodGet, Path: "/webhooks", Tags: []string{"webhooks"},
		Summary:     "The account's webhooks",
		Description: "The addresses the settled trips and charges are posted to, without their secrets.",
	}, "The webhooks.", readErrs), s.listWebhooks)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "createWebhook", Method: http.MethodPost, Path: "/webhooks", Tags: []string{"webhooks"},
		Summary: "Add a webhook",
		Description: "The events it wants are posted to it from now on, signed with its secret, which this answer " +
			"alone returns. Nothing that happened before is sent.",
		DefaultStatus: http.StatusCreated,
		Middlewares:   huma.Middlewares{s.requireJSON, s.requireWebhooks},
	}, "The webhook and its secret.", writeErrors(map[int]string{
		http.StatusBadRequest: errBody + urlErrs,
		http.StatusForbidden:  errCrossOrigin + " " + errSessionOnly + " " + errFeature,
		http.StatusConflict:   fmt.Sprintf("`too_many_webhooks`: the account has %d webhooks already.", MaxWebhooks),
	})), s.createWebhook)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "getWebhook", Method: http.MethodGet, Path: "/webhooks/{id}", Tags: []string{"webhooks"},
		Summary: "A webhook",
	}, "The webhook.", oneErrs), s.getWebhook)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "putWebhook", Method: http.MethodPut, Path: "/webhooks/{id}", Tags: []string{"webhooks"},
		Summary:     "Change a webhook",
		Description: "Its address, description and events, and whether it is enabled. The secret stays.",
		Middlewares: huma.Middlewares{s.requireJSON, s.requireWebhooks},
	}, "The webhook.", writeErrors(map[int]string{
		http.StatusBadRequest: errBody + urlErrs,
		http.StatusForbidden:  errCrossOrigin + " " + errSessionOnly + " " + errFeature,
		http.StatusNotFound:   errWebhook,
	})), s.putWebhook)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "deleteWebhook", Method: http.MethodDelete, Path: "/webhooks/{id}", Tags: []string{"webhooks"},
		Summary:       "Remove a webhook",
		Description:   "Nothing more is posted to it; its pending deliveries go with it.",
		DefaultStatus: http.StatusNoContent,
	}, "Removed.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin + " " + errSessionOnly,
		http.StatusNotFound: errWebhook, http.StatusInternalServerError: errInternal,
	}), s.deleteWebhook)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "rotateWebhookSecret", Method: http.MethodPost, Path: "/webhooks/{id}/secret", Tags: []string{"webhooks"},
		Summary: "Replace a webhook's secret",
		Description: "A new secret, which this answer alone returns. The previous one still signs the deliveries for 24 " +
			"hours, beside the new one (webhook-signature carries both): the receiver has the time to take the new one.",
		Middlewares: huma.Middlewares{s.requireWebhooks},
	}, "The webhook and its new secret.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin + " " + errSessionOnly + " " + errFeature,
		http.StatusNotFound: errWebhook, http.StatusInternalServerError: errInternal,
	}), s.rotateWebhookSecret)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "testWebhook", Method: http.MethodPost, Path: "/webhooks/{id}/test", Tags: []string{"webhooks"},
		Summary: "Send a test event to a webhook",
		Description: "Queues a webhook.test, a pending delivery, which the collector posts signed as any event. Its " +
			"state shows in the webhook's deliveries.",
		DefaultStatus: http.StatusAccepted,
		Middlewares:   huma.Middlewares{s.requireWebhooks},
	}, "The delivery queued.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin + " " + errSessionOnly + " " + errFeature,
		http.StatusNotFound: errWebhook, http.StatusConflict: "`webhook_disabled`: the webhook is disabled; enable it first.",
		http.StatusInternalServerError: errInternal,
	}), s.testWebhook)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "listWebhookDeliveries", Method: http.MethodGet, Path: "/webhooks/{id}/deliveries", Tags: []string{"webhooks"},
		Summary:     "A webhook's latest deliveries",
		Description: "Their events, attempts and outcomes, without their payloads.",
	}, "The deliveries.", oneErrs), s.webhookDeliveries)
}

// errWebhook is the 404 of an operation on a webhook.
const errWebhook = "`not_found`: no such webhook in the account."
