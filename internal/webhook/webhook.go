// Package webhook is what a webhook's delivery is made of (ADR 0056 §3): Standard
// Webhooks' signature, the calendar of the attempts, and the rules that abandon a
// delivery or disable an address. Pure: the network is webhook/sender's, the queue the
// store's.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SecretPrefix starts every secret: Standard Webhooks' whsec_, before the key in base64.
const SecretPrefix = "whsec_"

// The headers of a delivery, Standard Webhooks'.
const (
	HeaderID        = "webhook-id"
	HeaderTimestamp = "webhook-timestamp"
	HeaderSignature = "webhook-signature"
)

// The kinds of a failed attempt, as webhook_deliveries.last_failure stores them: never
// the response's body.
const (
	FailUnreachable    = "unreachable"
	FailRefusedAddress = "refused_address"
	FailTLS            = "tls"
	FailTimeout        = "timeout"
	FailRedirect       = "redirect"
	FailHTTPStatus     = "http_status"
)

// Timeout bounds an attempt, from the connection to the response's status.
const Timeout = 10 * time.Second

// Schedule is how long after each failed attempt the next one is made: Standard
// Webhooks' calendar, a little over three days. A delivery whose last attempt fails is
// abandoned.
var Schedule = []time.Duration{
	time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
	10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
}

// Jitter is the share of a delay drawn at random, either way: deliveries failed together
// are not tried again together.
const Jitter = 0.1

// MaxAge is how long a delivery may stay pending, from its queueing: one held back (its
// account's publication withheld, its address disabled by the user) and released later
// keeps to its calendar, and is abandoned past it. Above Schedule's total, its jitter
// and the passes' delays.
const MaxAge = 4 * 24 * time.Hour

// FailingFor is how long an address may fail every attempt before it is disabled.
const FailingFor = 5 * 24 * time.Hour

// Tolerance is how far a webhook-timestamp may be from the receiver's clock, either way:
// Standard Webhooks' reference libraries accept five minutes, against a replay.
const Tolerance = 5 * time.Minute

// ErrTimestamp is a webhook-timestamp that is not Unix seconds, or too far from now.
var ErrTimestamp = errors.New("webhook timestamp: outside the tolerance")

// ErrSignature is a signature none of the secrets made.
var ErrSignature = errors.New("webhook signature: none matches")

// ErrSecret is a secret that is not whsec_ and a key in base64.
var ErrSecret = errors.New("webhook secret: whsec_ and a key in base64 expected")

// Next is the delay before the attempt after attempts failed ones, jitter drawn in
// [-1, 1) scaling Jitter; false when attempts used the calendar up.
func Next(attempts int, jitter float64) (time.Duration, bool) {
	if attempts < 1 || attempts > len(Schedule) {
		return 0, false
	}
	d := Schedule[attempts-1]
	return d + time.Duration(float64(d)*Jitter*jitter), true
}

// Sign is the value of webhook-signature for the body of the delivery id sent at at:
// one v1 signature per secret, separated by spaces (the current one, and the one a
// rotation replaced while it still signs).
func Sign(secrets []string, id string, at time.Time, body []byte) (string, error) {
	if len(secrets) == 0 {
		return "", ErrSecret
	}
	content := id + "." + strconv.FormatInt(at.Unix(), 10) + "." + string(body)
	sigs := make([]string, 0, len(secrets))
	for _, s := range secrets {
		key, err := secretKey(s)
		if err != nil {
			return "", err
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(content))
		sigs = append(sigs, "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}
	return strings.Join(sigs, " "), nil
}

// secretKey is the key a secret holds.
func secretKey(secret string) ([]byte, error) {
	enc, ok := strings.CutPrefix(secret, SecretPrefix)
	if !ok {
		return nil, ErrSecret
	}
	key, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(key) == 0 {
		return nil, ErrSecret
	}
	return key, nil
}

// Verify checks a delivery as a receiver does: the webhook-timestamp is within tolerance
// of now, and one of the signatures of the webhook-signature header (v1, separated by
// spaces; a version it does not know is skipped) is the one a secret makes of the id, the
// timestamp and the body. The comparison is constant-time.
func Verify(secrets []string, id, timestamp, signature string, body []byte, now time.Time, tolerance time.Duration) error {
	sec, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrTimestamp
	}
	if d := now.Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
		return ErrTimestamp
	}
	want, err := Sign(secrets, id, time.Unix(sec, 0), body)
	if err != nil {
		return err
	}
	// Both sides are split alike: the expected signatures, one per secret, and the
	// received ones. Every pair is compared, so the time does not tell which matched.
	matched := false
	for _, got := range strings.Fields(signature) {
		for _, w := range strings.Fields(want) {
			if hmac.Equal([]byte(got), []byte(w)) {
				matched = true
			}
		}
	}
	if !matched {
		return ErrSignature
	}
	return nil
}
