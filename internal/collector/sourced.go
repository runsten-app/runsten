package collector

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"
)

// session is a Source's access to a connection's vehicles, kept until it expires.
type session struct {
	Session
	credential keyID // the credential it was asked for with
	at, until  time.Time
}

const (
	// sessionMargin is how long before it expires an access is asked for again, so that
	// a call does not meet its end.
	sessionMargin = time.Minute
	// loginRetry is how long a connection waits after its access could not be asked for
	// (the provider unreachable, or failing): it is not asked for again on every pass.
	loginRetry = time.Minute
)

// credentialOf is the credential t reads with, as set at a time.
func credentialOf(t Target) keyID { return keyID{connection: t.ConnectionID, setAt: t.CredentialSetAt} }

// credentialBlocked reports whether t's connection has no credential that reads: the
// user removed it, or the provider refused it.
func (c *Collector) credentialBlocked(t Target) bool {
	return t.CredentialSetAt.IsZero() || t.CredentialRefused || c.credentialRefused[credentialOf(t)]
}

// pollSource polls the due endpoints of t through src, with its connection's credential,
// and reports whether a snapshot was saved (stored or checked again).
func (c *Collector) pollSource(ctx context.Context, t Target, vs *vehicleState, src *source) (saved bool) {
	switch {
	case src == nil:
		c.logOnce(t, "no source reads the connection's provider: its vehicles are not polled", "provider", t.Provider)
		return false
	case t.CredentialSetAt.IsZero():
		c.logOnce(t, "no credential: its vehicles are not polled until the user sets one")
		return false
	case c.credentialBlocked(t):
		c.logOnce(t, "credential refused: its vehicles are not polled until the user sets another")
		return false
	case t.Unshared || vs.unshared:
		return false
	case c.held(t, src):
		return false
	}
	delete(c.sourceLogged, t.ConnectionID)
	var sess Session
	renewed := false // an access rejected is asked for again once per pass
	for _, spec := range src.Endpoints {
		now := c.clk.Now()
		if now.Before(c.connectionPause[t.ConnectionID]) || vs.unshared || c.credentialBlocked(t) {
			return saved
		}
		c.bringForward(t, vs, src, spec, now)
		if spec.Asleep && !vs.activity.Asleep {
			continue
		}
		if c.resting(t, vs, src, spec, now) || !c.due(t, vs, spec, now) {
			continue
		}
		if c.held(t, src) {
			// Held back by a read of this pass (a provider that wants its calls apart):
			// what is still due stays so, and is read once the hold ends.
			return saved
		}
		if c.endpointHeld(t, src, spec.Endpoint, now) {
			continue // stays due, read once the hold ends
		}
		if sess == nil {
			var err error
			if sess, err = c.session(ctx, t, src, now); err != nil {
				c.sourceFailed(ctx, t, vs, src, "", now, err)
				return saved
			}
		}
		due, wasDue := vs.next[spec.Endpoint]
		vs.next[spec.Endpoint] = now.Add(c.interval(t, src, vs.mode, spec))
		raw, err := c.fetchSource(ctx, t, src, sess, spec, now)
		var se *SourceError
		if errors.As(err, &se) && se.Kind == KindUnauthorized && !renewed {
			renewed = true
			// How long an access lasts at the provider, and what it answers past its end, are
			// measured here: an access told to last longer may not.
			args := []any{"account", t.AccountID, "connection", t.ConnectionID, "vehicle", t.VehicleID, "endpoint", spec.Endpoint, "status", se.Status}
			if s, ok := c.sessions[t.ConnectionID]; ok {
				args = append(args, "access_age", now.Sub(s.at).String())
			}
			c.log.Info("access rejected: asked for again", append(args, "err", err)...)
			delete(c.sessions, t.ConnectionID)
			if sess, err = c.session(ctx, t, src, now); err != nil {
				c.sourceFailed(ctx, t, vs, src, "", now, err)
				return saved
			}
			raw, err = c.fetchSource(ctx, t, src, sess, spec, now)
		}
		if err != nil {
			if errors.As(err, &se) && se.Kind == KindVehicleLimited {
				// The vehicle waits on its own limit: what was due stays so, read once
				// its Limiter no longer holds it, not an interval later.
				if wasDue {
					vs.next[spec.Endpoint] = due
				} else {
					delete(vs.next, spec.Endpoint)
				}
			}
			c.sourceFailed(ctx, t, vs, src, spec.Endpoint, now, err)
			continue
		}
		if spec.Local && bytes.Equal(raw, vs.local[spec.Endpoint]) {
			vs.readAt = now // read, with nothing new to save
			continue
		}
		ok := c.read(ctx, t, vs, src, spec.Endpoint, now, raw)
		if ok && spec.Local {
			vs.local[spec.Endpoint] = raw // a response not saved is saved at its next read
		}
		saved = ok || saved
	}
	return saved
}

// held reports whether src's provider holds the vehicle back, its own calls spent
// (Limiter).
func (c *Collector) held(t Target, src *source) bool {
	l, ok := src.ext.(Limiter)
	return ok && c.clk.Now().Before(l.HeldUntil(t.VIN))
}

// endpointHeld reports whether src's provider holds the vehicle's endpoint ep back, its
// own calls of it too recent (EndpointLimiter).
func (c *Collector) endpointHeld(t Target, src *source, ep Endpoint, now time.Time) bool {
	l, ok := src.ext.(EndpointLimiter)
	return ok && now.Before(l.EndpointHeldUntil(t.VIN, ep))
}

// resting reports whether the vehicle is left to sleep, so that spec, which would keep
// it awake, is not read: the vehicle is asleep, or in its sleep window. The window opens
// once the vehicle was parked and awake for Target.IdleBeforeSleep (or src's
// Sleep.IdleBefore when zero); should it stay awake, the reads resume at the window's
// end, and the next opens as long after.
func (c *Collector) resting(t Target, vs *vehicleState, src *source, spec EndpointSpec, now time.Time) bool {
	idle := src.Sleep.IdleBefore
	if t.IdleBeforeSleep > 0 {
		idle = t.IdleBeforeSleep
	}
	switch {
	case !spec.Awake:
		return false
	case vs.activity.Asleep, now.Before(vs.sleepUntil):
		return true
	case src.Sleep.Window <= 0 || vs.idleSince.IsZero() || now.Sub(vs.idleSince) < idle:
		return false
	}
	vs.sleepUntil = now.Add(src.Sleep.Window)
	vs.idleSince = vs.sleepUntil
	c.log.Info("sleep window: the vehicle is left alone", "vehicle", t.VehicleID, "until", vs.sleepUntil)
	return true
}

// session returns the access of t's connection, asked for with its credential unless
// one is kept for it.
func (c *Collector) session(ctx context.Context, t Target, src *source, now time.Time) (Session, error) {
	cred := credentialOf(t)
	if s, ok := c.sessions[t.ConnectionID]; ok && s.credential == cred && now.Before(s.until) {
		return s.Session, nil
	}
	delete(c.sessions, t.ConnectionID)
	s, ttl, err := src.ext.Login(ctx, t.AccountID, t.ConnectionID)
	if err != nil {
		return nil, err //nolint:wrapcheck // the Source's; its type drives the reaction
	}
	c.sessions[t.ConnectionID] = &session{Session: s, credential: cred, at: now, until: now.Add(ttl - min(sessionMargin, ttl/2))}
	return s, nil
}

// fetchSource calls the provider, counts the call in the budget (unless spec reads what
// the source holds) and reports a failed call to the observer.
func (c *Collector) fetchSource(ctx context.Context, t Target, src *source, sess Session, spec EndpointSpec, start time.Time) ([]byte, error) {
	if !spec.Local {
		c.budget.spend(t, spec.API, start)
		c.recentCalls[t.ConnectionID] = append(recent(c.recentCalls[t.ConnectionID], start), start)
	}
	raw, err := sess.Fetch(ctx, t.VIN, spec.Endpoint)
	if err != nil {
		call := Call{
			At: start, Duration: c.clk.Now().Sub(start), AccountID: t.AccountID, VehicleID: t.VehicleID,
			VIN: t.VIN, Source: src.Name, Endpoint: spec.Endpoint, Err: err.Error(),
		}
		var se *SourceError
		if errors.As(err, &se) {
			call.Status = se.Status
		}
		c.obs.Called(call)
	}
	return raw, err //nolint:wrapcheck // the Source's; its type drives the reaction
}

// sourceFailed reacts to a failure of src's provider: of the access when ep is empty,
// else of a call of ep.
func (c *Collector) sourceFailed(ctx context.Context, t Target, vs *vehicleState, src *source, ep Endpoint, now time.Time, err error) {
	var se *SourceError
	if !errors.As(err, &se) {
		se = &SourceError{Kind: KindOther, Err: err}
	}
	args := []any{
		"account", t.AccountID, "connection", t.ConnectionID, "vehicle", t.VehicleID, "endpoint", ep,
		"status", se.Status,
	}
	switch se.Kind {
	case KindNotAvailable, KindNotGranted:
		// The endpoint's, not the vehicle's: tried again later, logged once until it
		// answers. Not given is nothing the user can act upon; not granted is told, but
		// for an optional endpoint.
		if _, logged := vs.missing[ep]; !logged {
			c.log.Info("endpoint not given: tried again later", append(args, "err", err)...)
		}
		if se.Kind == KindNotAvailable {
			vs.missing[ep] = now.Add(c.interval(t, src, parked, EndpointSpec{Parked: PaceRare}))
			return
		}
		vs.missing[ep] = now.Add(c.detailsInterval(t, src))
		if !src.optional(ep) {
			vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailNotGranted}
		}
		return
	case KindCredentialRefused, KindAPIClosed:
		// Not a passing state: refused, expired, or an account ID not the credential's;
		// or the API closed to it.
		cred := credentialOf(t)
		c.credentialRefused[cred] = true
		delete(c.sessions, t.ConnectionID)
		if err := src.store.SetCredentialRefused(ctx, t.AccountID, t.ConnectionID, t.CredentialSetAt); err != nil {
			c.log.Warn("save refused credential", "connection", t.ConnectionID, "err", err)
		}
		kind, msg := FailCredentialRefused, "credential refused: its vehicles are no longer polled"
		if se.Kind == KindAPIClosed {
			kind, msg = FailAPIClosed, "API closed to the credential: its vehicles are no longer polled"
		}
		c.log.Error(msg, append(args, "err", err)...)
		vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: kind}
		return
	case KindAsleep:
		// Not a failure: the vehicle fell asleep, or went out of reach, since it was seen
		// awake.
		a := vs.activity
		a.Asleep = true
		c.setActivity(t, vs, src, a, now)
		return
	case KindUnshared:
		vs.unshared = true
		if err := src.store.SetUnshared(ctx, t.AccountID, t.VehicleID); err != nil {
			c.log.Warn("save unshared vehicle", "vehicle", t.VehicleID, "err", err)
		}
		c.log.Error("vehicle no longer shared with the credential: no longer polled", args...)
		vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailUnshared}
		return
	case KindRateLimited:
		c.connectionPause[t.ConnectionID] = now.Add(se.RetryIn)
		// What the provider's limit is, and what it answers past it, are measured here.
		c.log.Warn("rate limit", append(args, "retry_in", se.RetryIn.String(),
			"calls_last_minute", len(recent(c.recentCalls[t.ConnectionID], now)),
			"budget_left", int(c.budget.left(t, src.Endpoints[0].API, now)), "err", err)...)
		vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailRateLimited}
		return
	case KindUnauthorized:
		// Rejected again with a new access: wait, rather than asking in a loop.
		delete(c.sessions, t.ConnectionID)
		c.connectionPause[t.ConnectionID] = now.Add(c.iv.Parked)
		c.log.Warn("access rejected again", append(args, "retry_in", c.iv.Parked.String())...)
		vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailRejected}
		return
	case KindVehicleLimited:
		// The vehicle's own quota: it waits, its Limiter holding it; nothing the user
		// can act upon.
		c.log.Info("vehicle limit: waits", append(args, "retry_in", se.RetryIn.String(), "err", err)...)
		return
	case KindStreamHeld:
		c.logOnce(t, "stream held by another client: tried again later", append(args, "err", err)...)
		vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailStreamHeld}
		return
	case KindKeyShared:
		// The key is shared with another client, which keeps taking the source's place
		// at the provider: the connection waits, and the user is told (one key reads
		// one client at Pleos). The access the other client took the place of is
		// dropped: past the wait, a new one is asked for.
		delete(c.sessions, t.ConnectionID)
		c.connectionPause[t.ConnectionID] = now.Add(se.RetryIn)
		c.logOnce(t, "another client reads with the same key: tried again later", append(args,
			"retry_in", se.RetryIn.String(), "err", err)...)
		vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailKeyShared}
		return
	case KindOther:
	}
	if ep == "" {
		// No access: asked for again after a while, not on every pass.
		c.connectionPause[t.ConnectionID] = now.Add(loginRetry)
		c.log.Warn("no access", append(args, "err", err)...)
		vs.failure = Failure{At: now, Status: se.Status, Kind: FailToken}
		return
	}
	c.log.Warn("call", append(args, "err", err)...)
	vs.failure = Failure{At: now, Endpoint: ep, Status: se.Status, Kind: FailOther}
	if se.Status == 0 || se.Status >= 500 {
		vs.failure.Kind = FailUnavailable
	}
}

// logOnce logs an error once per connection, until its vehicles are polled again.
func (c *Collector) logOnce(t Target, msg string, args ...any) {
	if c.sourceLogged[t.ConnectionID] {
		return
	}
	c.sourceLogged[t.ConnectionID] = true
	c.log.Error(msg, append([]any{"account", t.AccountID, "connection", t.ConnectionID}, args...)...)
}

// recent keeps the calls of the last minute, at now.
func recent(calls []time.Time, now time.Time) []time.Time {
	i := 0
	for i < len(calls) && !calls[i].After(now.Add(-time.Minute)) {
		i++
	}
	return calls[i:]
}

// logUpload logs a new upload of the vehicle seen in a response of ep: when the vehicle
// sent it, how old it was when read, and how long after the previous one, in the
// vehicle's mode; and the fields it gives when they change. They measure how often a
// provider's vehicles upload, driving above all, and what each model gives.
func (c *Collector) logUpload(t Target, vs *vehicleState, src *source, ep Endpoint, now time.Time, raw []byte) {
	u, err := src.ext.Upload(ep, raw)
	if err != nil {
		c.log.Warn("read upload", "vehicle", t.VehicleID, "endpoint", ep, "err", err)
		return
	}
	prev, seen := vs.uploads[ep]
	if !u.At.IsZero() && !u.At.Equal(prev.at) {
		args := []any{"vehicle", t.VehicleID, "endpoint", ep, "mode", vs.mode.String(), "sent_at", u.At, "age", now.Sub(u.At).String()}
		if !u.ReceivedAt.IsZero() {
			args = append(args, "received_after", u.ReceivedAt.Sub(u.At).String())
		}
		if !prev.at.IsZero() {
			args = append(args, "since_previous", u.At.Sub(prev.at).String())
		}
		c.log.Info("vehicle upload", args...)
	}
	fields := strings.Join(u.Fields, ",")
	if !seen || fields != prev.fields {
		c.log.Info("upload fields", "vehicle", t.VehicleID, "endpoint", ep, "model_year", u.ModelYear, "fields", fields)
	}
	if u.At.IsZero() {
		u.At = prev.at
	}
	vs.uploads[ep] = uploadSeen{at: u.At, fields: fields}
}
