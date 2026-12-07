// Package teslasource reads Tesla's Owner API for the collector: it adapts the client of
// internal/tesla to collector.Source, which knows neither its transport nor its formats.
//
// A connection is the owner's refresh token. Each access is asked for with it, and the
// refresh token Tesla may give in exchange is kept before the access is used: the one
// given may no longer refresh. The vehicles are read by Tesla's identifier, listed with
// each access.
//
// A car read by vehicle_data does not fall asleep: vehicle_data is read only while the
// car is awake, and is left alone for a while once the car is parked, so that it may
// fall asleep (collector.Sleep). The car's state, read without waking it, is read
// throughout. A car asleep is not read by vehicle_data, but its state is still refreshed
// from what Tesla holds of it, vehicle_data_cached, which never wakes it.
package teslasource

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"runsten/internal/collector"
	"runsten/internal/core"
	"runsten/internal/tesla"
)

// Store reads and keeps the refresh token of each connection: the store's.
type Store interface {
	// TeslaToken returns the connection's refresh token, and when the owner set it.
	TeslaToken(ctx context.Context, accountID, connectionID string) (token string, setAt time.Time, err error)
	// RotateTeslaToken replaces the refresh token set at setAt with token, which a refresh
	// gave in exchange; a token the owner set since is left alone.
	RotateTeslaToken(ctx context.Context, accountID, connectionID string, setAt time.Time, token string) error
}

// Daily is the calls a day counted per refresh token: a prudent cap, the Owner API
// publishing no limit (ADR 0040 §4). A car awake all day is read about 1,700 times.
const Daily = 3_000

// Intervals are the cadences, to be tuned on a real car (ADR 0040 §4, §8): the car's
// state every minute; vehicle_data every minute parked and awake or charging, every 15 s
// driving. TeslaMate reads more often (2.5 s driving): the trips and charges do without,
// and each call is one more risk of being limited.
func Intervals() collector.Intervals {
	return collector.Intervals{Parked: time.Minute, Active: 15 * time.Second, Rare: time.Hour, Details: 24 * time.Hour}
}

// The sleep window: parked and idle for IdleBeforeSleep, vehicle_data is not read for
// SleepWindow, so that the car may fall asleep. Waiting 15 minutes keeps the collector
// reading through short coffee, toilet or errand stops while still giving the car a full
// 15-minute window to fall asleep on longer parks. A trip started meanwhile is seen at its
// end or at the window's, and derived from the odometer.
const (
	IdleBeforeSleep = 15 * time.Minute
	SleepWindow     = 15 * time.Minute
)

// Source is the Owner API as a collector.Source.
type Source struct {
	client *tesla.Client
	store  Store
	cars   *memory

	mu sync.Mutex
	// rotated are the refresh tokens a refresh gave that could not be kept yet, by
	// connection: the one stored may no longer refresh.
	rotated map[string]rotation
}

// rotation is a refresh token given in exchange for the one set at setAt.
type rotation struct {
	setAt time.Time
	token string
}

// New returns the Source reading through client, with the refresh token of each
// connection kept in st.
func New(client *tesla.Client, st Store) *Source {
	return &Source{client: client, store: st, cars: &memory{byVIN: map[string]*car{}}, rotated: map[string]rotation{}}
}

// Spec implements collector.Source.
func (*Source) Spec() collector.SourceSpec {
	return collector.SourceSpec{
		Name: tesla.Source,
		Endpoints: []collector.EndpointSpec{
			// What Tesla holds of a car asleep, read while the collector sees it asleep, once
			// per Rare interval (an hour): the car does not wake, and nothing new is likely
			// sooner, the call being kept for what the car reported since (see
			// session.cached). Before the vehicle's state, so that the state, which tells
			// the car asleep, is read after it: a response of other fields fetched after
			// the last one telling it asleep would make the current state forget the sleep.
			// Optional: a car that cannot give it is no failure told to the user.
			{
				Endpoint: collector.Endpoint(tesla.VehicleDataCached), API: tesla.Source,
				Parked: collector.PaceRare, Driving: collector.PaceRare, Charging: collector.PaceRare,
				Optional: true, Asleep: true,
			},
			// It tells whether the car is awake. Driving, vehicle_data tells it.
			{
				Endpoint: collector.Endpoint(tesla.VehicleState), API: tesla.Source,
				Parked: collector.PaceParked, Driving: collector.PaceRare, Charging: collector.PaceParked,
			},
			{
				Endpoint: collector.Endpoint(tesla.VehicleData), API: tesla.Source,
				Parked: collector.PaceParked, Driving: collector.PaceActive, Charging: collector.PaceParked,
				Awake: true,
			},
		},
		Settled:   []collector.Endpoint{collector.Endpoint(tesla.VehicleData)},
		Daily:     Daily,
		Intervals: Intervals(),
		Sleep:     collector.Sleep{IdleBefore: IdleBeforeSleep, Window: SleepWindow},
	}
}

// Login implements collector.Source: an access token of the connection's refresh token,
// the refresh token given in exchange kept first, and the account's vehicles.
func (s *Source) Login(ctx context.Context, accountID, connectionID string) (collector.Session, time.Duration, error) {
	stored, setAt, err := s.store.TeslaToken(ctx, accountID, connectionID)
	if err != nil {
		return nil, 0, fmt.Errorf("tesla refresh token: %w", err)
	}
	refresh := s.refreshToken(connectionID, stored, setAt)
	tok, err := s.client.Refresh(ctx, refresh)
	if err != nil {
		return nil, 0, sourceError(err)
	}
	if tok.Refresh != stored {
		s.keep(connectionID, rotation{setAt: setAt, token: tok.Refresh})
		if err := s.store.RotateTeslaToken(ctx, accountID, connectionID, setAt, tok.Refresh); err != nil {
			return nil, 0, fmt.Errorf("keep the tesla refresh token given: %w", err)
		}
		s.keep(connectionID, rotation{})
	}
	sess := &session{client: s.client, token: tok.Access, cars: s.cars}
	if err := sess.list(ctx); err != nil {
		return nil, 0, err
	}
	return sess, tok.ExpiresIn, nil
}

// refreshToken is the refresh token to refresh with: the one a refresh gave, not kept
// yet, unless the owner set another since.
func (s *Source) refreshToken(connectionID, stored string, setAt time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rotated[connectionID]
	if !ok || !r.setAt.Equal(setAt) {
		delete(s.rotated, connectionID)
		return stored
	}
	return r.token
}

// keep remembers r for the connection until it is stored; a zero r: it was.
func (s *Source) keep(connectionID string, r rotation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.token == "" {
		delete(s.rotated, connectionID)
		return
	}
	s.rotated[connectionID] = r
}

// Observe implements collector.Source: the vehicle's state tells whether the car is
// awake; vehicle_data, which only an awake car answers, whether it drives or charges.
func (*Source) Observe(ep collector.Endpoint, raw []byte, a *collector.Activity) error {
	switch tesla.Endpoint(ep) {
	case tesla.VehicleState:
		st, err := tesla.StateOf(raw)
		if err != nil {
			return err //nolint:wrapcheck // tesla's, which says what failed
		}
		a.Asleep = st == tesla.Asleep || st == tesla.Offline
	case tesla.VehicleDataCached:
		// What a car asleep last reported tells nothing of its mode now.
	case tesla.VehicleData:
		s, err := tesla.Normalize(tesla.VehicleData, raw)
		if err != nil {
			return err //nolint:wrapcheck // tesla's, which says what failed
		}
		a.Asleep = false
		a.Busy = tesla.BusyOf(raw)
		if s.Covers&core.FieldEngine != 0 && s.Engine.OK {
			a.Engine, a.Driving = string(s.Engine.V), s.Engine.V == core.EngineRunning
		}
		if s.Covers&core.FieldCharging != 0 && s.Charging.OK {
			a.Charging, a.Charges = string(s.Charging.V), s.Charging.V == core.ChargingActive
		}
	}
	return nil
}

// Fingerprint implements collector.Source.
func (*Source) Fingerprint(raw []byte) ([]byte, error) {
	return tesla.Fingerprint(raw) //nolint:wrapcheck // tesla's, which says what failed
}

// Upload implements collector.Source.
func (*Source) Upload(_ collector.Endpoint, raw []byte) (collector.Upload, error) {
	u, err := tesla.UploadOf(raw)
	if err != nil {
		return collector.Upload{}, err //nolint:wrapcheck // tesla's, which says what failed
	}
	return collector.Upload{At: u.At, ModelYear: u.ModelYear, Fields: u.Fields}, nil
}

// session reads with an access token. The collector uses it from one goroutine.
type session struct {
	client *tesla.Client
	token  string
	ids    map[string]string // Tesla's identifier of each vehicle, by VIN
	cars   *memory
}

// memory is what the Source keeps of its cars between accesses, in memory: it is
// relearned after a restart.
type memory struct {
	mu    sync.Mutex
	byVIN map[string]*car
}

// car is what is known of a vehicle from its responses.
type car struct {
	// dataAt is the latest timestamp of a vehicle_data or a vehicle_data_cached stored
	// response: a cached response not newer brings nothing.
	dataAt time.Time
	// rhd is the car's drive side, when a vehicle_data told it.
	rhd, rhdKnown bool
	// noCache: Tesla answered 412, the car does not support vehicle_data_cached, which is
	// not asked for again.
	noCache bool
}

// of returns the car vin, created if not known. The caller holds m.mu.
func (m *memory) of(vin string) *car {
	c, ok := m.byVIN[vin]
	if !ok {
		c = &car{}
		m.byVIN[vin] = c
	}
	return c
}

// sawData keeps what a vehicle_data response tells of the car.
func (m *memory) sawData(vin string, raw []byte) {
	u, err := tesla.UploadOf(raw)
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.of(vin)
	if err == nil && u.At.After(c.dataAt) {
		c.dataAt = u.At
	}
	if rhd, ok := tesla.RHDOf(raw); ok {
		c.rhd, c.rhdKnown = rhd, true
	}
}

// list reads the account's vehicles.
func (s *session) list(ctx context.Context) error {
	products, err := s.client.Products(ctx, s.token)
	if err != nil {
		return sourceError(err)
	}
	s.ids = make(map[string]string, len(products))
	for _, p := range products {
		s.ids[p.VIN] = p.ID
	}
	return nil
}

// errNotListed: the account no longer lists the vehicle (sold, or removed from it).
var errNotListed = errors.New("tesla: the vehicle is not among the account's products")

// Fetch implements collector.Session. A vehicle the account did not list at login is
// looked for again, once: it may have been added since.
func (s *session) Fetch(ctx context.Context, vin string, ep collector.Endpoint) ([]byte, error) {
	id, ok := s.ids[vin]
	if !ok {
		if err := s.list(ctx); err != nil {
			return nil, err
		}
		if id, ok = s.ids[vin]; !ok {
			return nil, &collector.SourceError{Kind: collector.KindUnshared, Err: errNotListed}
		}
	}
	var raw []byte
	var err error
	switch tesla.Endpoint(ep) {
	case tesla.VehicleState:
		raw, err = s.client.Vehicle(ctx, s.token, id)
	case tesla.VehicleData:
		raw, err = s.client.VehicleData(ctx, s.token, id)
		if err == nil {
			s.cars.sawData(vin, raw)
		}
	case tesla.VehicleDataCached:
		return s.cached(ctx, vin, id)
	default:
		return nil, fmt.Errorf("tesla: unknown endpoint %q", ep)
	}
	if err != nil {
		return nil, sourceError(err)
	}
	return raw, nil
}

// errNothingNew: the cache holds nothing the stored responses do not.
var errNothingNew = errors.New("tesla: vehicle_data_cached holds nothing newer than what is stored")

// cached reads vehicle_data_cached, the car asleep. It is a response worth storing when
// the car reported since the latest data stored, by the response's own timestamps: Tesla
// answers whatever its age, and a response not newer would only be read again, dated now.
// What is not worth it is told as KindNotAvailable, as a 404 (Tesla holds nothing) and a
// 412 (the car does not support it, which is remembered and not asked for again): the
// collector leaves the endpoint out for its rare interval, and tells no one.
func (s *session) cached(ctx context.Context, vin, id string) ([]byte, error) {
	notAvailable := func(status int, err error) error {
		return &collector.SourceError{Kind: collector.KindNotAvailable, Status: status, Err: err}
	}
	s.cars.mu.Lock()
	skip := s.cars.of(vin).noCache
	s.cars.mu.Unlock()
	if skip {
		return nil, notAvailable(statusPreconditionFailed, errNoCache)
	}
	raw, err := s.client.VehicleDataCached(ctx, s.token, id)
	if err != nil {
		var e *tesla.APIError
		if errors.As(err, &e) {
			switch e.Kind {
			case tesla.KindCacheUnsupported:
				s.cars.mu.Lock()
				s.cars.of(vin).noCache = true
				s.cars.mu.Unlock()
				return nil, notAvailable(e.Status, err)
			case tesla.KindNotCached:
				return nil, notAvailable(e.Status, err)
			}
		}
		return nil, sourceError(err)
	}
	u, err := tesla.UploadOf(raw)
	if err != nil {
		return nil, fmt.Errorf("tesla: %w", err)
	}
	s.cars.mu.Lock()
	defer s.cars.mu.Unlock()
	c := s.cars.of(vin)
	if !u.At.After(c.dataAt) {
		return nil, notAvailable(0, errNothingNew)
	}
	c.dataAt = u.At
	if c.rhdKnown {
		// The cache holds no configuration: the doors and windows need the drive side.
		return tesla.WithRHD(raw, c.rhd) //nolint:wrapcheck // tesla's, which says what failed
	}
	return raw, nil
}

// statusPreconditionFailed is the 412 a car without vehicle_data_cached answered, which is
// reported as it was when not asked for again.
const statusPreconditionFailed = 412

// errNoCache: the car does not support vehicle_data_cached.
var errNoCache = errors.New("tesla: the vehicle does not support vehicle_data_cached")

// sourceError tells the collector what a refusal of the Owner API means.
func sourceError(err error) error {
	var e *tesla.APIError
	if !errors.As(err, &e) {
		return err
	}
	se := &collector.SourceError{Status: e.Status, RetryIn: e.RetryIn, Err: err}
	switch e.Kind {
	case tesla.KindTokenRefused:
		se.Kind = collector.KindCredentialRefused
	case tesla.KindUnauthorized:
		se.Kind = collector.KindUnauthorized
	case tesla.KindOwnerAPIClosed:
		se.Kind = collector.KindAPIClosed
	case tesla.KindUnavailable:
		se.Kind = collector.KindAsleep
	case tesla.KindRateLimited:
		se.Kind = collector.KindRateLimited
	case tesla.KindOther:
		se.Kind = collector.KindOther
	}
	return se
}
