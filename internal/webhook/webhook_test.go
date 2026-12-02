package webhook

import (
	"errors"
	"testing"
	"time"
)

// The vector of Standard Webhooks' reference libraries.
const (
	vectorSecret    = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" //nolint:gosec // Standard Webhooks' public test vector
	vectorID        = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	vectorTimestamp = 1614265330
	vectorBody      = `{"test": 2432232314}`
	vectorSignature = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
)

func TestSign(t *testing.T) {
	at := time.Unix(vectorTimestamp, 0)
	got, err := Sign([]string{vectorSecret}, vectorID, at, []byte(vectorBody))
	if err != nil || got != vectorSignature {
		t.Fatalf("Sign = %q, %v; want %q", got, err, vectorSignature)
	}
	other := "whsec_" + "c2Vjb25kIHNlY3JldCBvZiB0aGUgYWRkcmVzcw=="
	both, err := Sign([]string{vectorSecret, other}, vectorID, at, []byte(vectorBody))
	if err != nil {
		t.Fatal(err)
	}
	second, _ := Sign([]string{other}, vectorID, at, []byte(vectorBody))
	if both != vectorSignature+" "+second {
		t.Errorf("two secrets: %q", both)
	}
	for _, bad := range [][]string{nil, {"MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"}, {"whsec_"}, {"whsec_not base64!"}, {vectorSecret, "x"}} {
		if _, err := Sign(bad, vectorID, at, []byte(vectorBody)); !errors.Is(err, ErrSecret) {
			t.Errorf("Sign(%q) = %v, want ErrSecret", bad, err)
		}
	}
}

func TestNext(t *testing.T) {
	for _, tc := range []struct {
		attempts int
		jitter   float64
		want     time.Duration
		ok       bool
	}{
		{0, 0, 0, false},
		{1, 0, time.Minute, true},
		{1, -1, 54 * time.Second, true},
		{1, 0.5, 63 * time.Second, true},
		{2, 0, 5 * time.Minute, true},
		{9, 0, 24 * time.Hour, true},
		{9, 0.5, 24*time.Hour + 72*time.Minute, true},
		{10, 0, 0, false},
	} {
		got, ok := Next(tc.attempts, tc.jitter)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Next(%d, %v) = %v, %v; want %v, %v", tc.attempts, tc.jitter, got, ok, tc.want, tc.ok)
		}
	}
}

// A delivery held keeps to its calendar: MaxAge passes its whole calendar, at the
// longest jitter, with room for the passes.
func TestMaxAgeAfterSchedule(t *testing.T) {
	var total time.Duration
	for i := range Schedule {
		d, _ := Next(i+1, 1)
		total += d
	}
	if total+time.Hour > MaxAge {
		t.Errorf("schedule %v, MaxAge %v", total, MaxAge)
	}
	if MaxAge >= FailingFor {
		t.Errorf("MaxAge %v reaches FailingFor %v", MaxAge, FailingFor)
	}
}
