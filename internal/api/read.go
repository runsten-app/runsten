package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// idFormat formats the ID of a derived event: its detection time, to the microsecond (the
// precision of the database). Unlike a row ID, it survives a rebuild of the derived
// tables, as long as the same reading reveals the event. An imported event's is its
// source and its ID there, source:id, which no time reads as.
const idFormat = "2006-01-02T15:04:05.000000Z"

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// The database's checks of an import's source and of its ID there.
	sourcePattern   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	sourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)
)

// body is an output made of a JSON body only.
type body[T any] struct {
	Body T
}

func respond[T any](v T) *body[T] { return &body[T]{Body: v} }

// vehicleInput is the {vehicle} of the path. Its format is not declared: an invalid ID
// is not found, like another account's vehicle, rather than a 400. The inputs repeat
// the field: huma ignores the fields of an unexported embedded struct.
type vehicleInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
}

// accountVehicle resolves the {vehicle} of the path within the session's account:
// another account's vehicle is not found, like a missing one.
func (s *Server) accountVehicle(ctx context.Context, id string) (Vehicle, error) {
	if !uuidPattern.MatchString(id) {
		return Vehicle{}, apiError(http.StatusNotFound, codeNotFound, "no such vehicle")
	}
	v, found, err := s.Reader.Vehicle(ctx, sessionFrom(ctx).AccountID, id)
	switch {
	case err != nil:
		return Vehicle{}, s.internal("vehicle not read", err)
	case !found:
		return Vehicle{}, apiError(http.StatusNotFound, codeNotFound, "no such vehicle")
	}
	return v, nil
}

type connectionStatus string

// Schema lists the statuses.
func (connectionStatus) Schema(huma.Registry) *huma.Schema {
	return enumSchema(connectionActive, connectionReauth, connectionNotConfigured)
}

const (
	connectionActive connectionStatus = "active"
	connectionReauth connectionStatus = "reauth_required"
	// connectionNotConfigured: the instance has no application of the provider.
	connectionNotConfigured connectionStatus = "not_configured"
)

// apiKeyStatus is the application key a vehicle is read with.
type apiKeyStatus string

// Schema lists the statuses.
func (apiKeyStatus) Schema(huma.Registry) *huma.Schema {
	return enumSchema(apiKeyInstance, apiKeyOwn, apiKeyRefused, apiKeyMissing)
}

const (
	apiKeyInstance apiKeyStatus = "instance"
	apiKeyOwn      apiKeyStatus = "own"
	apiKeyRefused  apiKeyStatus = "refused"
	apiKeyMissing  apiKeyStatus = "missing"
)

// providerJSON is the vendor a connection reads.
type providerJSON string

// Schema lists the providers.
func (providerJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(providerVolvo, providerPolestar, providerTesla, providerPolestarID,
		providerTeslaFleet, providerBMW, providerPleosHyundai, providerPleosKia, providerPleosGenesis, providerSkoda,
		providerRenault, providerFord, providerDemo)
}

const (
	providerVolvo    providerJSON = "volvo"
	providerPolestar providerJSON = "polestar"
	providerTesla    providerJSON = "tesla"
	// providerPolestarID: the Polestar app's API, read with the owner's Polestar ID.
	providerPolestarID providerJSON = "polestar_id"
	// providerTeslaFleet: Tesla's Fleet API, through an application the instance's
	// operator registered, read by a source an extension adds.
	providerTeslaFleet providerJSON = "tesla_fleet"
	// providerBMW: BMW CarData, read with the owner's client ID.
	providerBMW providerJSON = "bmw"
	// The Pleos Vehicle Data API, read with the owner's key of one brand: one provider
	// per brand, the connection of each its own.
	providerPleosHyundai providerJSON = "pleos_hyundai"
	providerPleosKia     providerJSON = "pleos_kia"
	providerPleosGenesis providerJSON = "pleos_genesis"
	// providerSkoda: the MyŠkoda Public API, read with the owner's key.
	providerSkoda providerJSON = "skoda"
	// providerRenault: the My Renault app's API, read with the owner's sign-in.
	providerRenault providerJSON = "renault"
	// providerFord: FordConnect Query, read with the owner's application.
	providerFord providerJSON = "ford"
	// providerDemo: the vehicle the instance simulates, read without a call.
	providerDemo providerJSON = "demo"
)

// credentialed reports whether p's connections read with a credential of their own,
// rather than a Volvo ID and an application key.
func (p providerJSON) credentialed() bool {
	return p == providerPolestar || p == providerTesla || p == providerPolestarID || p == providerTeslaFleet ||
		p == providerBMW || p.pleos() || p == providerSkoda || p == providerRenault || p == providerFord
}

// pleos reports whether p reads through the Pleos Vehicle Data API, one brand of the
// three its provider names.
func (p providerJSON) pleos() bool {
	return p == providerPleosHyundai || p == providerPleosKia || p == providerPleosGenesis
}

// tesla reports whether p reads Teslas.
func (p providerJSON) tesla() bool { return p == providerTesla || p == providerTeslaFleet }

// credentialStatus is the state of a Polestar or Tesla connection's credential.
type credentialStatus string

// Schema lists the statuses.
func (credentialStatus) Schema(huma.Registry) *huma.Schema {
	return enumSchema(credentialSet, credentialRefused, credentialMissing)
}

const (
	credentialSet     credentialStatus = "set"
	credentialRefused credentialStatus = "refused"
	credentialMissing credentialStatus = "missing"
)

type connectionJSON struct {
	Provider     providerJSON           `json:"provider" doc:"volvo: a Volvo ID and an application key read the vehicle; polestar: a credential of Polestar's Data Portal; tesla: a refresh token of Tesla's Owner API; polestar_id: the owner's Polestar ID, which reads the Polestar app's API; tesla_fleet: the owner's sign-in to Tesla's Fleet API, through an application the instance's operator registered, read where the instance adds a source for it; bmw: the owner's client ID of BMW CarData; pleos_hyundai, pleos_kia and pleos_genesis: the owner's key of the Pleos Vehicle Data API, per brand, for a Hyundai, a Kia or a Genesis; skoda: the owner's key of the MyŠkoda Public API; renault: the owner's sign-in to My Renault, for a Renault, a Dacia or an Alpine; ford: the owner's application of FordConnect Query, and their sign-in to Ford with it; demo: the vehicle the instance simulates (the flag source.demo)."`
	Status       connectionStatus       `json:"status" doc:"reauth_required once the Volvo ID's grant is lost: the vehicle is no longer read until the user connects the Volvo ID again. not_configured: the instance has no Volvo application, the vehicle is not read until its administrator sets one. Always active for a Polestar or Tesla connection: credential tells its state."`
	APIKey       null[apiKeyStatus]     `json:"api_key" doc:"The application key the vehicle is read with: instance, the instance's, which reads every vehicle when the instance has one; own, the account's. refused: the account's, refused by Volvo; missing: none, the instance has none either. Neither refused nor missing is read, until the user gives a key (PUT /connection/api-key). null for a Polestar or Tesla connection, read with its own credential."`
	Credential   null[credentialStatus] `json:"credential" doc:"The Polestar or Tesla connection's credential: set; refused by the provider (a Polestar credential expired after its 90 days, or deleted on the Data Portal; a Tesla refresh token signed out, or Tesla's Owner API closed to the account; a Polestar ID's session ended, or its password refused); missing, removed by the user. Neither refused nor missing is read, until the user gives another (PUT /connection/polestar, /connection/tesla, /connection/polestar-id/code or /password, PUT /connection/pleos/{brand}, POST /connection/bmw/token). null for a Volvo connection, and for the demo vehicle, which has none."`
	AuthorizedAt *time.Time             `json:"authorized_at" pattern:"Z$" doc:"When the user authorized the connection; null for a token pasted by hand, or a Polestar or Tesla connection."`
	RefreshedAt  *time.Time             `json:"refreshed_at" pattern:"Z$" doc:"When the current refresh token was issued: the collector renews an idle one daily, before it lapses. null without one (a token pasted by hand, or a Polestar or Tesla connection)."`
	ReauthAt     *time.Time             `json:"reauth_at" pattern:"Z$" doc:"When the grant was found lost; null while active."`
	ReauthReason *string                `json:"reauth_reason" doc:"Why the grant was lost; null while active."`
}

type vehicleJSON struct {
	ID                     string          `json:"id" format:"uuid"`
	VIN                    string          `json:"vin"`
	Alias                  *string         `json:"alias" doc:"The alias the user gave the vehicle (PUT /vehicles/{vehicle}/alias), used in place of its other names; null: none."`
	CapacityWhenNewKWh     *float64        `json:"capacity_when_new_kwh" exclusiveMinimum:"0" doc:"Usable capacity when new entered by the owner for comparison only. null for automatic selection."`
	IdleBeforeSleepMinutes *int            `json:"idle_before_sleep_minutes" minimum:"3" maximum:"30" doc:"Whole minutes the vehicle stands parked and awake before its sleep window opens (PUT /vehicles/{vehicle}/sleep), when set by the user; null: the default (3 minutes for a Tesla), or a vehicle without a sleep window."`
	Model                  modelJSON       `json:"model" doc:"What the vehicle is, from its latest details."`
	Sheet                  null[sheetJSON] `json:"sheet" doc:"What the vehicle is beyond its model, from its latest details: its colour, its specifications, its picture, the name its owner gave it. Each value is null when the source does not tell it; the sheet is null without details or a picture."`
	Connection             connectionJSON  `json:"connection" doc:"The state of the provider connection (Volvo ID) that reads the vehicle."`
	// Market refused: a fact of the vehicle, apart from its connection and from the
	// collector's latest pass.
	MarketRefusedAt *time.Time           `json:"market_refused_at" pattern:"Z$" doc:"When the vendor's API refused the vehicle's market: the API does not serve the market it was sold in, nothing of it can be read, and it is no longer read. Connecting the Volvo ID again tries it again. null: served."`
	UnsharedAt      *time.Time           `json:"unshared_at" pattern:"Z$" doc:"When Polestar's Data Portal or the Pleos Vehicle Data API answered that the owner no longer shares the vehicle with the credential: it is no longer read. Giving a credential that lists it again reads it again. null: shared, or a Volvo."`
	Collection      null[collectionJSON] `json:"collection" doc:"What the collector wrote of the vehicle after its latest pass; null before the first one."`
}

// The collector's statuses, the same strings as its own.
type (
	collectionModeJSON string
	failureKindJSON    string
)

// Schema lists the polling modes.
func (collectionModeJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema("parked", "driving", "charging")
}

// Schema lists the kinds of a failed call.
func (failureKindJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema("quota", "rate_limited", "unauthorized", "not_found", "unavailable", "token", "key_refused", "market",
		"credential_refused", "unshared", "not_granted", "api_closed", "stream_held", "key_shared", "other")
}

type collectionJSON struct {
	PassedAt    time.Time          `json:"passed_at" pattern:"Z$" doc:"The collector's latest pass over the vehicle, written again at least every minute while it runs: an old one means that it stopped, or cannot reach the database."`
	Mode        collectionModeJSON `json:"mode" doc:"The collector's polling mode, from the latest readings: it reads more often while driving or charging."`
	ReadAt      *time.Time         `json:"read_at" pattern:"Z$" doc:"The latest successful call; null when unknown."`
	NextReadAt  *time.Time         `json:"next_read_at" pattern:"Z$" doc:"When the next call is due, as of passed_at, pauses and quotas included; null when none is, the connection having lost its grant, or having no application key it may read with."`
	PausedUntil *time.Time         `json:"paused_until" pattern:"Z$" doc:"No call before this, as of passed_at: the vendor limited the rate, refused the token after a refresh, or refused the application key, tried again then. null when not paused."`
	Quota       []quotaJSON        `json:"quota" nullable:"false" doc:"The vendor's APIs whose quota is exhausted, as of passed_at, by name: what they give is not read until then. The quota is that of the application key the vehicle is read with: the instance's, which counts every vehicle of the instance, or on an instance without one, the account's own."`
	LastFailure null[failureJSON]  `json:"last_failure" doc:"The latest failed call; null when none is known."`
}

type quotaJSON struct {
	API   string    `json:"api" doc:"The vendor's API, by the vendor's name (Volvo: connected-vehicle, energy, location)."`
	Until time.Time `json:"until" pattern:"Z$"`
}

type failureJSON struct {
	At       time.Time       `json:"at" pattern:"Z$"`
	Endpoint *string         `json:"endpoint" doc:"The vendor's endpoint called; null when no call could be made, without an access token."`
	Status   *int            `json:"status" doc:"The HTTP status; null when the API did not respond."`
	Kind     failureKindJSON `json:"kind" doc:"quota: the API's quota is exhausted. rate_limited: too many calls, the account is paused. unauthorized: the token was refused again after a refresh. not_found: the vendor does not know the vehicle. unavailable: no response, or a server error. token: no access token could be had, the grant still held (Volvo ID unreachable). key_refused: the application key was refused, not the token. market: the vendor's API does not serve the vehicle's market (market_refused_at). credential_refused: Polestar's Data Portal refused the connection's credential. unshared: the vehicle is no longer shared with the credential (unshared_at). not_granted: the credential was not granted the endpoint's domain, left out for a day. api_closed: the vendor's API is closed to the connection's credential (Tesla's Owner API, which sends to its Fleet API). stream_held: another client holds the vendor's only connection to its stream (BMW CarData's, which Home Assistant or evcc may hold): its values are not read until it lets go. key_shared: another client reads with the same key (the Pleos Vehicle Data API's, of Hyundai, Kia and Genesis, which allows one at a time): Runsten waits for its turn, and the other reads undisturbed. other: another refusal."`
}

func collectionOf(v Vehicle) null[collectionJSON] {
	c := v.Collection
	if c == nil {
		return null[collectionJSON]{}
	}
	j := collectionJSON{
		PassedAt: c.PassedAt, Mode: collectionModeJSON(c.Mode), ReadAt: timeOrNil(c.ReadAt),
		NextReadAt: timeOrNil(c.NextAt), PausedUntil: timeOrNil(c.PausedUntil), Quota: []quotaJSON{},
	}
	for _, api := range slices.Sorted(maps.Keys(c.Quota)) {
		j.Quota = append(j.Quota, quotaJSON{API: api, Until: c.Quota[api]})
	}
	if f := c.Failure; !f.At.IsZero() {
		fj := failureJSON{At: f.At, Kind: failureKindJSON(f.Kind)}
		if f.Endpoint != "" {
			fj.Endpoint = &f.Endpoint
		}
		if f.Status != 0 {
			fj.Status = &f.Status
		}
		j.LastFailure = known(fj)
	}
	return known(j)
}

type vehicleListJSON struct {
	Items []vehicleJSON `json:"items" nullable:"false"`
}

func (s *Server) connectionOf(v Vehicle) connectionJSON {
	if providerJSON(v.Provider) == providerDemo {
		// Nothing to give nor to refuse: no credential, no key.
		return connectionJSON{Provider: providerDemo, Status: connectionActive}
	}
	if p := providerJSON(v.Provider); p.credentialed() {
		c := connectionJSON{Provider: p, Status: connectionActive, Credential: known(credentialSet)}
		switch {
		case v.CredentialMissing:
			c.Credential = known(credentialMissing)
		case v.CredentialRefused:
			c.Credential = known(credentialRefused)
		}
		return c
	}
	c := connectionJSON{
		Provider: providerVolvo, Status: connectionActive, APIKey: known(apiKeyInstance),
		AuthorizedAt: timeOrNil(v.AuthorizedAt), RefreshedAt: timeOrNil(v.RefreshedAt),
	}
	switch {
	case s.InstanceKey: // it reads every vehicle, whatever key an account left
	case v.OwnKey && v.KeyRefused:
		c.APIKey = known(apiKeyRefused)
	case v.OwnKey:
		c.APIKey = known(apiKeyOwn)
	case !s.InstanceKey:
		c.APIKey = known(apiKeyMissing)
	}
	if v.ReauthReason != "" {
		c.Status, c.ReauthAt, c.ReauthReason = connectionReauth, timeOrNil(v.ReauthAt), &v.ReauthReason
	}
	if !s.volvo() { // nothing of Volvo is read, whatever the grant or the key
		c.Status = connectionNotConfigured
	}
	return c
}

func (s *Server) listVehicles(ctx context.Context, _ *struct{}) (*body[vehicleListJSON], error) {
	vs, err := s.Reader.Vehicles(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, s.internal("vehicles not read", err)
	}
	items := make([]vehicleJSON, len(vs))
	for i, v := range vs {
		if items[i], err = s.vehicleOf(ctx, v); err != nil {
			return nil, err
		}
	}
	return respond(vehicleListJSON{items}), nil
}

func (s *Server) getVehicle(ctx context.Context, in *vehicleInput) (*body[vehicleJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	j, err := s.vehicleOf(ctx, v)
	if err != nil {
		return nil, err
	}
	return respond(j), nil
}

// reading is a current value: what the vehicle reported, and when Runsten read it.
type reading[T any] struct {
	Value      T          `json:"value"`
	ReportedAt *time.Time `json:"reported_at" pattern:"Z$" doc:"The vehicle's own timestamp of the value; null when the vehicle gives none."`
	FetchedAt  time.Time  `json:"fetched_at" pattern:"Z$" doc:"The first reading of this value. The value held at fetched_at and again at checked_at; nothing is known in between, nor after."`
	CheckedAt  time.Time  `json:"checked_at" pattern:"Z$" doc:"The last reading of the same value, unchanged."`
}

// readingOf is null when the value is unknown: never read, or not reported.
func readingOf[T, U any](c core.Current, f core.Field, v core.Value[T], conv func(T) U) null[reading[U]] {
	if !v.OK {
		return null[reading[U]]{}
	}
	fetched, checked := c.Read(f)
	return known(reading[U]{Value: conv(v.V), ReportedAt: timeOrNil(v.At), FetchedAt: fetched, CheckedAt: checked})
}

func same[T any](v T) T                       { return v }
func text[T ~string, U ~string](v T) U        { return U(v) }
func positionOf(p core.Position) positionJSON { return positionJSON(p) }

type positionJSON struct {
	Lat float64 `json:"lat" minimum:"-90" maximum:"90"`
	Lon float64 `json:"lon" minimum:"-180" maximum:"180"`
}

// Enumerations of the state, from the domain's values.
type (
	engineJSON            string
	chargingStatusJSON    string
	cableJSON             string
	chargeTypeJSON        string
	currentChargeTypeJSON string
	sleepJSON             string
)

// Schema lists the engine states.
func (engineJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.EngineRunning, core.EngineStopped)
}

// Schema lists the charging statuses.
func (chargingStatusJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.ChargingIdle, core.ChargingActive, core.ChargingDone, core.ChargingScheduled,
		core.ChargingDischarging, core.ChargingError)
}

// Schema lists the cable states.
func (cableJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.Connected, core.Disconnected, core.ConnectionFault)
}

// Schema lists the charge types.
func (chargeTypeJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.AC, core.DC)
}

// Schema lists the charge types a vehicle reports: a charge's, or none.
func (currentChargeTypeJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.AC, core.DC, core.NoCharge)
}

// Schema lists the sleep states.
func (sleepJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.Awake, core.Asleep, core.Offline)
}

type chargingJSON struct {
	Status       null[reading[chargingStatusJSON]]    `json:"status" doc:"A charge is in progress when it is charging."`
	Cable        null[reading[cableJSON]]             `json:"cable"`
	Type         null[reading[currentChargeTypeJSON]] `json:"type" doc:"none when the vehicle says no charge runs."`
	PowerW       null[reading[float64]]               `json:"power_w" doc:"Charging power, in W."`
	TargetSoCPct null[reading[float64]]               `json:"target_soc_pct" doc:"Target state of charge, in %."`
	CurrentA     null[reading[float64]]               `json:"current_a" doc:"The charge's current, in A, as the vehicle measures it: a Tesla's on AC only, on the grid's side; a Polestar's while it charges, the battery's side on DC as far as is known. null when the vehicle does not tell it (Volvo), or nothing flows."`
	VoltageV     null[reading[float64]]               `json:"voltage_v" doc:"The charge's voltage, in V, as current_a."`
	Phases       null[reading[int]]                   `json:"phases" doc:"The AC phases the charge draws on, for a vehicle that tells them (Tesla)."`
	// The limit is a setting: it holds whether a charge runs or not.
	CurrentLimitA    null[reading[float64]]      `json:"current_limit_a" doc:"The current the owner lets the vehicle draw on AC, in A."`
	ScheduledStartAt null[reading[time.Time]]    `json:"scheduled_start_at" doc:"When the next scheduled charge starts, in UTC. Null when no start is pending or the vehicle does not report it."`
	TimeLeft         null[reading[timeLeftJSON]] `json:"time_left" doc:"How long the vehicle expects the charge to run, from reported_at (else fetched_at). null when it says none is left, or does not tell it. A Volvo may tell it while no charge runs: the time a charge would take."`
	Charger          null[reading[chargerJSON]]  `json:"charger" doc:"The station and the cable, as the vehicle names them, for a vehicle that tells them (Tesla)."`
}

type chargeEndJSON string

// Schema lists what a charge's time left runs to.
func (chargeEndJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.ToFull, core.ToTarget)
}

type timeLeftJSON struct {
	DurationS int64         `json:"duration_s" minimum:"1" doc:"The time left, in seconds."`
	To        chargeEndJSON `json:"to" doc:"What the charge runs to, as the vehicle says: full, or its target (target_soc_pct). A Tesla's is taken as its target, its charge limit, though it names it full."`
}

func timeLeftOf(t core.TimeLeft) timeLeftJSON {
	return timeLeftJSON{DurationS: max(1, int64(t.Duration.Round(time.Second)/time.Second)), To: chargeEndJSON(t.To)}
}

type chargerJSON struct {
	Brand *string `json:"brand" doc:"The fast charger's brand, on DC; null when the vehicle does not name it." example:"Tesla"`
	Type  *string `json:"type" doc:"The fast charger's type, on DC; null when the vehicle does not name it." example:"Supercharger"`
	Cable *string `json:"cable" doc:"The cable connected, as the vehicle names it; null when it does not." example:"IEC"`
}

func chargerOf(c core.Charger) chargerJSON {
	word := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return chargerJSON{Brand: word(c.Brand), Type: word(c.Type), Cable: word(c.Cable)}
}

type climateJSON struct {
	OutsideTempC    null[reading[float64]] `json:"outside_temp_c" doc:"The temperature the vehicle measures outside, in °C."`
	CabinTempC      null[reading[float64]] `json:"cabin_temp_c" doc:"The temperature the vehicle measures in its cabin, in °C."`
	On              null[reading[bool]]    `json:"on" doc:"The cabin's climate is running: by hand, from the app or on a schedule."`
	Preconditioning null[reading[bool]]    `json:"preconditioning" doc:"The vehicle is heating or cooling its cabin and battery before a departure."`
	BatteryHeater   null[reading[bool]]    `json:"battery_heater" doc:"The battery is being heated."`
	SetpointC       null[reading[float64]] `json:"setpoint_c" doc:"The cabin temperature the climate is set to, in °C, whether it runs or not: above the cabin's, a climate running heats it; below, it cools it."`
}

// climateOf is the vehicle's climate, each value null where the source does not tell it
// (a Tesla tells them; a Volvo or a Polestar none).
func climateOf(c core.Current) climateJSON {
	n := c.Snapshot
	flag := func(get func(core.Climate) core.Value[bool]) null[reading[bool]] {
		if !n.Climate.OK {
			return null[reading[bool]]{}
		}
		return readingOf(c, core.FieldClimate, get(n.Climate.V), same)
	}
	return climateJSON{
		OutsideTempC:    readingOf(c, core.FieldClimate, n.OutsideTempC, same),
		CabinTempC:      readingOf(c, core.FieldClimate, n.CabinTempC, same),
		On:              flag(func(cl core.Climate) core.Value[bool] { return cl.On }),
		Preconditioning: flag(func(cl core.Climate) core.Value[bool] { return cl.Preconditioning }),
		BatteryHeater:   flag(func(cl core.Climate) core.Value[bool] { return cl.BatteryHeater }),
		SetpointC:       readingOf(c, core.FieldClimate, n.Climate.V.SetpointC, same),
	}
}

type stateJSON struct {
	VehicleID          string                            `json:"vehicle_id" format:"uuid"`
	Connection         connectionJSON                    `json:"connection"`
	CheckedAt          *time.Time                        `json:"checked_at" pattern:"Z$" doc:"The latest reading of any value: whether the collection is up to date. null before the first one."`
	Engine             null[reading[engineJSON]]         `json:"engine"`
	SoCPct             null[reading[float64]]            `json:"soc_pct" doc:"State of charge, in %."`
	RangeKm            null[reading[float64]]            `json:"range_km" doc:"Remaining electric range."`
	OdometerKm         null[reading[float64]]            `json:"odometer_km"`
	FuelL              null[reading[float64]]            `json:"fuel_l" doc:"What the tank holds, in litres, by its gauge: it wavers by a litre or two, and may tell a refuel a drive late. null for a battery-electric vehicle, and for a source that does not tell it (only the Volvo Cars API does)."`
	FuelRangeKm        null[reading[float64]]            `json:"fuel_range_km" doc:"Remaining range on the fuel, apart from range_km; null as fuel_l."`
	Position           null[reading[positionJSON]]       `json:"position"`
	Place              null[placeRefJSON]                `json:"place" doc:"The place of position: the account's nearest place whose circle holds it, as a trip's start_place. null without a position, and outside every place."`
	Address            *string                           `json:"address" doc:"The street and town of position, from the instance's reverse geocoder, outside every place, as a trip's start_address. null at a place, without a geocoder, when it knows none, and until it answered: a request made by this read is resolved for a later one. The reading of position tells how fresh both are."`
	AddressSource      null[addressSourceJSON]           `json:"address_source" doc:"The data the geocoder found address in, whose credit goes with it; null with address."`
	BatteryCapacityKWh null[reading[float64]]            `json:"battery_capacity_kwh" doc:"The battery capacity the vendor reports. The energy estimates rest on it when Runsten's catalog does not know the vehicle's variant or its net capacity (capacity_source api), and on the variant's net capacity otherwise."`
	Charging           chargingJSON                      `json:"charging"`
	Climate            climateJSON                       `json:"climate" doc:"The temperatures and what heats or cools the vehicle, for a source that tells them (Tesla); every value null for the others."`
	Software           null[reading[string]]             `json:"software" doc:"The version of the vehicle's software, for a source that tells it (Tesla or Polestar ID); null for the others. fetched_at is the response it was read in, as any value's, not its installation: that is in its history, GET /vehicles/{vehicle}/software-versions."`
	SoftwareUpdate     null[reading[softwareUpdateJSON]] `json:"software_update" doc:"The update waiting for the vehicle's software; null when none waits, or the source does not tell it."`
	Doors              null[reading[doorsJSON]]          `json:"doors" doc:"The doors, the lids and the locks, for a source that tells them; null for the others. One response tells them all: reported_at is the latest of their own timestamps, and a Polestar's are often hours older than fetched_at."`
	Windows            null[reading[windowsJSON]]        `json:"windows" doc:"The windows and the sunroof, for a source that tells them; null for the others."`
	Sleep              null[reading[sleepJSON]]          `json:"sleep" doc:"Whether the vehicle is awake, asleep, or offline (out of reach: asleep or without a network), for a source that lets it fall asleep and tells it (Tesla); null for the others. While it is not awake, Runsten leaves it alone: the other values are those it had when it fell asleep, read again when it wakes up. fetched_at is the first reading of the state, after the vehicle changed to it."`
}

// getState is Verdandi: the vehicle now.
func (s *Server) getState(ctx context.Context, in *vehicleInput) (*body[stateJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	c, err := s.States.Current(ctx, sessionFrom(ctx).AccountID, v.ID, s.Clock.Now())
	if err != nil {
		return nil, s.internal("state not read", err)
	}
	n := c.Snapshot
	if n.BatteryElectric() { // it may tell an empty tank all the same
		n.FuelL, n.FuelRangeKm = core.Value[float64]{}, core.Value[float64]{}
	}
	// The position named as a trip's ends are: by a place, else by the address of its
	// cell, which the geocoder is asked for once whatever the reads.
	var place null[placeRefJSON]
	var address *string
	var source null[addressSourceJSON]
	if n.Position.OK {
		places, err := s.Settings.Places(ctx, sessionFrom(ctx).AccountID)
		if err != nil {
			return nil, s.internal("places not read", err)
		}
		place = placeAt(n.Position, places)
		book := s.addresses(ctx, places, n.Position)
		address = book.of(n.Position)
		source = book.sourceOf(n.Position, address)
	}
	return respond(stateJSON{
		VehicleID:          v.ID,
		Connection:         s.connectionOf(v),
		CheckedAt:          timeOrNil(c.CheckedAt()),
		Engine:             readingOf(c, core.FieldEngine, n.Engine, text[core.EngineState, engineJSON]),
		SoCPct:             readingOf(c, core.FieldSoC, n.SoC, same),
		RangeKm:            readingOf(c, core.FieldRange, n.RangeKm, same),
		OdometerKm:         readingOf(c, core.FieldOdometer, n.OdometerKm, same),
		FuelL:              readingOf(c, core.FieldFuel, n.FuelL, same),
		FuelRangeKm:        readingOf(c, core.FieldFuelUse, n.FuelRangeKm, same),
		Position:           readingOf(c, core.FieldPosition, n.Position, positionOf),
		Place:              place,
		Address:            address,
		AddressSource:      source,
		BatteryCapacityKWh: readingOf(c, core.FieldCapacity, n.CapacityKWh, same),
		Charging: chargingJSON{
			Status:           readingOf(c, core.FieldCharging, n.Charging, text[core.ChargingStatus, chargingStatusJSON]),
			Cable:            readingOf(c, core.FieldConnection, n.Connection, text[core.Connection, cableJSON]),
			Type:             readingOf(c, core.FieldChargeType, n.ChargeType, text[core.ChargeType, currentChargeTypeJSON]),
			PowerW:           readingOf(c, core.FieldPower, n.PowerW, same),
			TargetSoCPct:     readingOf(c, core.FieldTargetSoC, n.TargetSoC, same),
			CurrentA:         readingOf(c, core.FieldChargeDetails, n.CurrentA, same),
			VoltageV:         readingOf(c, core.FieldChargeDetails, n.VoltageV, same),
			Phases:           readingOf(c, core.FieldChargeDetails, n.Phases, same),
			CurrentLimitA:    readingOf(c, core.FieldChargeDetails, n.CurrentLimitA, same),
			ScheduledStartAt: readingOf(c, core.FieldScheduledStart, n.ScheduledStart, same),
			TimeLeft:         readingOf(c, core.FieldChargeDetails, n.TimeLeft, timeLeftOf),
			Charger:          readingOf(c, core.FieldChargeDetails, n.Charger, chargerOf),
		},
		Climate:        climateOf(c),
		Doors:          readingOf(c, core.FieldDoors, n.Doors, doorsOf),
		Windows:        readingOf(c, core.FieldWindows, n.Windows, windowsOf),
		Sleep:          readingOf(c, core.FieldSleep, n.Sleep, text[core.SleepState, sleepJSON]),
		Software:       readingOf(c, core.FieldSoftware, n.Software, same),
		SoftwareUpdate: readingOf(c, core.FieldSoftwareUpdate, n.SoftwareUpdate, softwareUpdateOf),
	}), nil
}

// boundsJSON is the interval in which an instant lies: polling only brackets a
// transition.
type boundsJSON struct {
	After  time.Time `json:"after" pattern:"Z$"`
	Before time.Time `json:"before" pattern:"Z$"`
}

// EventFields are common to trips and charges. The type is exported because huma, unlike
// encoding/json, ignores the fields of an unexported embedded struct.
type EventFields struct {
	ID            string     `json:"id" doc:"Identifies the event for its vehicle. A derived event's is its detection time, to the microsecond: unlike a row ID, it survives a rebuild of the derived data, as long as the same reading reveals the event. An imported event's is its source and its ID there, source:id. Treat it as opaque." example:"2026-09-28T07:01:00.000000Z"`
	DetectedAt    time.Time  `json:"detected_at" pattern:"Z$" doc:"The first reading that revealed the event; for an imported event, when it was last imported."`
	Reconstructed bool       `json:"reconstructed" doc:"The event was never seen, only revealed by the odometer or the state of charge: it lies somewhere within [start.after, end.before], and start and end are that same interval."`
	Imported      bool       `json:"imported" doc:"The event was imported from another application, which cut it from its own readings: it is not derived from Runsten's, and its times are the application's own, start.after equal to start.before, end.after to end.before. Only events before the vehicle's first reading are listed as imported: the trips after it complete the derived ones instead (completion)."`
	Sources       []string   `json:"sources" nullable:"false" minItems:"1" doc:"Where the event comes from, sorted: the sources of the readings a derived event was derived from (volvo: the Volvo Cars API), or the application an imported one was imported from (aximote: Aximote; volvo_data_portal: the files of the Volvo Data Portal; teslamate: a TeslaMate backup; aaos_logging: the export of AAOS Logging; vw_data_act: the export of the Volkswagen group's EU Data Act portal). One vocabulary for both, which new sources extend." example:"[\"volvo\"]"`
	Start         boundsJSON `json:"start" doc:"When the event started. A derived event's bounds are never collapsed into a single time."`
	End           boundsJSON `json:"end" doc:"When the event ended."`
}

func eventOf(detected time.Time, reconstructed bool, start, end core.Bounds, sources []string, imp core.Value[core.Import]) EventFields {
	e := EventFields{
		ID: detected.UTC().Format(idFormat), DetectedAt: detected, Reconstructed: reconstructed,
		Sources: append([]string{}, sources...), Start: boundsJSON(start), End: boundsJSON(end),
	}
	if imp.OK {
		e.ID, e.Imported = imp.V.Source+":"+imp.V.SourceID, true
	}
	return e
}

// eventKey is an event's position in the lists.
func eventKey(start core.Bounds, detected time.Time, imp core.Value[core.Import]) EventKey {
	k := EventKey{Dated: core.Dated(start), DetectedAt: detected}
	if imp.OK {
		k.Import = imp.V.Source + ":" + imp.V.SourceID
	}
	return k
}

// addressOr is the instance's address of a position, else the name an import's source
// gave it, but never at a place: its name says where.
func addressOr(address *string, place null[placeRefJSON], source string) *string {
	if address != nil || place.ok || source == "" {
		return address
	}
	return &source
}

type capacitySourceJSON string

// Schema lists the sources of a capacity.
func (capacitySourceJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(core.CapacityCatalogNet, core.CapacityAPI)
}

// CapacityFields tell which battery capacity an energy estimate rests on. Exported, like
// EventFields, for huma.
type CapacityFields struct {
	CapacityKWh    *float64                 `json:"capacity_kwh" exclusiveMinimum:"0" doc:"The battery capacity the energy estimate rests on, as of the readings that ended the event. null when none was known, and for an event derived before Runsten recorded it: a rebuild of the derived data gives it."`
	CapacitySource null[capacitySourceJSON] `json:"capacity_source" doc:"Where capacity_kwh comes from. catalog_net: the net capacity of the vehicle's variant in Runsten's catalog; an assumption, the state of charge running from 0 to 100 % over the usable capacity. api: the capacity the vendor reports, gross as far as the published values tell, when the catalog does not know the variant or its net capacity. null with capacity_kwh."`
}

func capacityOf(c core.Value[core.Capacity]) CapacityFields {
	if !c.OK {
		return CapacityFields{}
	}
	return CapacityFields{CapacityKWh: &c.V.KWh, CapacitySource: known(capacitySourceJSON(c.V.Source))}
}

// vehicleTripJSON holds the vehicle's own trip figures.
type vehicleTripJSON struct {
	TripMeterKm            *float64 `json:"trip_meter_km"`
	ConsumptionKWhPer100km *float64 `json:"consumption_kwh_per_100km"`
}

type tripFuelJSON struct {
	Litres   float64 `json:"litres" minimum:"0" doc:"An estimate: the meter's distance × its average consumption, after the trip less before it."`
	ErrorL   float64 `json:"error_l" minimum:"0" doc:"What the rounding of the meter's average, to 0.1 l/100 km, may make of litres, either way: the longer since the meter started from zero, the larger."`
	Electric bool    `json:"electric" doc:"The engine did not run, as far as the vehicle tells: litres and error_l are 0.1 at most each. energy_kwh is then all the trip used, and tells its consumption."`
}

func tripFuelOf(f core.Fuel) tripFuelJSON {
	return tripFuelJSON{Litres: f.Litres, ErrorL: f.ErrorL, Electric: f.Electric()}
}

type tripJSON struct {
	EventFields
	DistanceKm      *float64 `json:"distance_km" doc:"Odometer difference."`
	StartOdometerKm *float64 `json:"start_odometer_km"`
	EndOdometerKm   *float64 `json:"end_odometer_km"`
	StartSoCPct     *float64 `json:"start_soc_pct"`
	EndSoCPct       *float64 `json:"end_soc_pct"`
	StartRangeKm    *float64 `json:"start_range_km"`
	EndRangeKm      *float64 `json:"end_range_km"`
	EnergyKWh       *float64 `json:"energy_kwh" doc:"An estimate, not a measurement: ΔSoC × capacity_kwh. For an imported trip, the application's own figure when it gives one, capacity_kwh then null."`
	CapacityFields
	StartPosition null[positionJSON] `json:"start_position"`
	EndPosition   null[positionJSON] `json:"end_position"`
	StartPlace    null[placeRefJSON] `json:"start_place" doc:"The place of start_position: the nearest one whose circle holds it. null without a position, and outside every place."`
	EndPlace      null[placeRefJSON] `json:"end_place" doc:"The place of end_position, as for start_place."`
	StartAddress  *string            `json:"start_address" doc:"The street and town of start_position, from the instance's reverse geocoder, outside every place; for an imported trip, else the name the application gave. null at a place, without a geocoder, when it knows none, and until it answered: a request made by this read is resolved for a later one."`
	EndAddress    *string            `json:"end_address" doc:"The address of end_position, as for start_address."`
	// The sources of the addresses, whose credits go with them.
	StartAddressSource null[addressSourceJSON] `json:"start_address_source" doc:"The data the instance's reverse geocoder found start_address in, whose credit goes with it; null with start_address, and for the name an imported trip's application gave."`
	EndAddressSource   null[addressSourceJSON] `json:"end_address_source" doc:"The data of end_address, as for start_address_source."`
	Fuel               null[tripFuelJSON]      `json:"fuel" doc:"What the engine of a plug-in hybrid burned over the trip, from the vehicle's own trip meter. null for a vehicle without a tank, for a source that does not tell it (only the Volvo Cars API does), for an imported trip, and when the meter was not read before and after the trip, or its distance does not match the odometer's: it then covers more, or less, than this trip."`
	OutsideTempC       *float64                `json:"outside_temp_c" doc:"The mean outside temperature, in °C, of the responses Runsten fetched while the trip ran, else of the latest one before it (a temperature that held), for a vehicle that tells it (Tesla). null for the others, a reconstructed or imported trip, and a trip derived before Runsten kept it: a rebuild of the derived data gives it."`
	VehicleReported    vehicleTripJSON         `json:"vehicle_reported" doc:"The vehicle's own trip figures, for comparison only: their exact semantics are unknown, and a reconstructed trip has none."`
	Completion         null[completionJSON]    `json:"completion" doc:"What trips imported from another application over the same period tell of this derived trip: its exact times, its track (GET …/track) and the levels the car measured. The trip keeps its own bounds, distance, state of charge and energy, read from the vehicle, which the statistics count. An imported trip completes the derived trip whose bounds, from start.after up to but not including end.before, hold its middle, and hold it within 5 minutes; several when the car stopped between two readings. A reconstructed trip is completed only by a single drive (one trip of each application, overlapping, each with a distance close to the odometer's): its bounds may hold several. null for an imported trip, and when none completes it."`
	TripPurposeFields
	Cost null[tripCostJSON] `json:"cost" doc:"What the trip's energy cost, at the average price of the kWh that reached the battery over the 30 days before it (the vehicle's charges that started then): the same whatever the period read. null without the account's currency, without the trip's energy_kwh, and when no charge of those 30 days has both a cost and an energy: never 0 for want of one."`
}

// completionJSON is what imported trips tell of a derived one (ADR 0057).
type completionJSON struct {
	Sources      []string  `json:"sources" nullable:"false" minItems:"1" doc:"The applications the completing trips were imported from, sorted, in the vocabulary of the events' sources." example:"[\"aaos_logging\"]"`
	Start        time.Time `json:"start" pattern:"Z$" doc:"When the first of them started, exact."`
	End          time.Time `json:"end" pattern:"Z$" doc:"When the last of them ended, exact."`
	Track        bool      `json:"track" doc:"One of them has a track: GET …/trips/{id}/track draws one application's, end to end."`
	StartSoCPct  *float64  `json:"start_soc_pct" doc:"The state of charge the car measured as the first of them started, as the application recorded it. null when it recorded none."`
	EndSoCPct    *float64  `json:"end_soc_pct" doc:"The state of charge the car measured as the last of them ended, as for start_soc_pct."`
	StartRangeKm *float64  `json:"start_range_km" doc:"The range the car displayed with start_soc_pct, as the application recorded it."`
	EndRangeKm   *float64  `json:"end_range_km" doc:"The range the car displayed with end_soc_pct, as for start_range_km."`
	EnergyKWh    *float64  `json:"energy_kwh" doc:"An estimate, not a measurement: the change from start_soc_pct to end_soc_pct × the trip's capacity_kwh. The trip's own energy_kwh stays the one the statistics and the cost count. null without either level or the capacity."`
}

func completionOf(c core.Completion) completionJSON {
	return completionJSON{
		Sources: append([]string{}, c.Sources...), Start: c.Start, End: c.End, Track: c.Track,
		StartSoCPct: opt(c.StartSoC, same), EndSoCPct: opt(c.EndSoC, same), EnergyKWh: opt(c.EnergyKWh, same),
		StartRangeKm: opt(c.StartRangeKm, same), EndRangeKm: opt(c.EndRangeKm, same),
	}
}

// tripOf converts a trip, its positions at the account's places or at their addresses.
func tripOf(t core.Trip, places []core.Place, book addressBook, cost core.Value[core.TripCost], purpose core.Value[core.TripPurpose]) tripJSON {
	// Printable reports sum the list's priced trips. Count an outage-dependent
	// price among the unpriced trips instead of printing a fallback.
	if cost.OK && cost.V.Price.Incomplete {
		cost.OK = false
	}
	start, end := placeAt(t.From, places), placeAt(t.To, places)
	startAddress := addressOr(book.of(t.From), start, t.Import.V.StartAddress)
	endAddress := addressOr(book.of(t.To), end, t.Import.V.EndAddress)
	return tripJSON{
		EventFields:     eventOf(t.DetectedAt, t.Reconstructed, t.Start, t.End, t.Sources, t.Import),
		DistanceKm:      opt(t.DistanceKm, same),
		StartOdometerKm: opt(t.StartOdometerKm, same), EndOdometerKm: opt(t.EndOdometerKm, same),
		StartSoCPct: opt(t.StartSoC, same), EndSoCPct: opt(t.EndSoC, same),
		StartRangeKm: opt(t.StartRangeKm, same), EndRangeKm: opt(t.EndRangeKm, same),
		EnergyKWh:      opt(t.EnergyKWh, same),
		CapacityFields: capacityOf(t.Capacity),
		StartPosition:  nullOf(t.From, positionOf), EndPosition: nullOf(t.To, positionOf),
		StartPlace: start, EndPlace: end,
		StartAddress: startAddress, EndAddress: endAddress,
		StartAddressSource: book.sourceOf(t.From, startAddress), EndAddressSource: book.sourceOf(t.To, endAddress),
		Fuel:         nullOf(t.Fuel, tripFuelOf),
		OutsideTempC: opt(t.OutsideTempC, same),
		Completion:   nullOf(t.Completion, completionOf),
		VehicleReported: vehicleTripJSON{
			TripMeterKm: opt(t.TripMeterKm, same), ConsumptionKWhPer100km: opt(t.ConsumptionKWhPer100km, same),
		},
		TripPurposeFields: purposeFieldsOf(purpose),
		Cost:              nullOf(cost, tripCostOf),
	}
}

type chargeJSON struct {
	EventFields
	Energy            chargeEnergyJSON     `json:"energy" doc:"Battery gain, charger measurement and comparable losses, independent of the cost."`
	Type              null[chargeTypeJSON] `json:"type"`
	StartSoCPct       *float64             `json:"start_soc_pct"`
	EndSoCPct         *float64             `json:"end_soc_pct"`
	TargetSoCPct      *float64             `json:"target_soc_pct"`
	EnergySoCKWh      *float64             `json:"energy_soc_kwh" doc:"One of two separate estimates, neither a measurement: ΔSoC × capacity_kwh."`
	EnergyPowerKWh    *float64             `json:"energy_power_kwh" doc:"The other estimate: the charging power integrated over the observed readings. null without observed power readings, as for a reconstructed charge. For an imported charge, the energy the application gives, a measured flow rather than a change of the state of charge."`
	EnergyMeasuredKWh *float64             `json:"energy_measured_kwh" doc:"The energy the vehicle measured into its battery over the charge, from its own counter (a Tesla's): a measurement, which the cost rests on when there is one. null for a vehicle without a counter (Volvo, Polestar), an imported or reconstructed charge, and a charge derived before Runsten kept it: a rebuild of the derived data gives it."`
	EnergyGridKWh     *float64             `json:"energy_grid_kwh" minimum:"0" doc:"The energy the vehicle's maker recorded as drawn from the grid over the charge, losses included (a BMW's charging history): used without efficiency when no charger reading is selected. The sum of the maker's sessions whose middle falls within [start.after, end.before]; for a charge imported from that history at the connection (its sources bmw, imported), its session's. null for a vehicle whose maker records none (Volvo, Polestar, Tesla), a charge imported from another application, when one of the sessions has none, and until the maker's history is read, once a day."`
	AveragePowerKW    *float64             `json:"average_power_kw" minimum:"0" doc:"An imported charge's average power, as the application gives it; null for a derived charge, which tells its power in its readings (GET /vehicles/{vehicle}/series)."`
	MaxCurrentA       *float64             `json:"max_current_a" exclusiveMinimum:"0" doc:"The highest current the vehicle measured over the charge, in A, as the state's current_a. null for a vehicle that does not tell it (Volvo), a Tesla on DC, an imported or reconstructed charge, and a charge derived before Runsten kept it: a rebuild of the derived data gives it."`
	Phases            *int                 `json:"phases" minimum:"1" doc:"The AC phases the charge drew on: those of its latest reading with a current, an assumption that it drew on as many throughout. null as max_current_a, and for a vehicle that tells no phases (Polestar)."`
	OutsideTempC      *float64             `json:"outside_temp_c" doc:"The mean outside temperature, in °C, of the responses Runsten fetched while the charge ran, for a vehicle that tells it (Tesla): the vehicle's own, which in a garage is not the weather. null for the others, a reconstructed or imported charge, and a charge derived before Runsten kept it: a rebuild of the derived data gives it."`
	CapacityFields
	Position    null[positionJSON]    `json:"position"`
	Place       null[placeRefJSON]    `json:"place" doc:"The place of the charge: the one the user set by hand (place_origin hand); else the nearest one whose circle holds its position; without a position, the place that takes such charges, unless the charge is DC. null elsewhere, and when the user set the charge outside every place."`
	PlaceOrigin null[placeOriginJSON] `json:"place_origin" doc:"hand: the user set the place by hand (PUT /vehicles/{vehicle}/charges/{id}/place), which its position no longer decides; place may then be null, the user said the charge is outside every place. position: place was found from the charge's position, or is the place that takes the charges without one. null at no place and not set by hand."`
	Address     *string               `json:"address" doc:"The street and town of position, from the instance's reverse geocoder, outside every place; for an imported charge, else the name the application gave. null at a place, without a geocoder, when it knows none, and until it answered: a request made by this read is resolved for a later one."`
	// AddressSource as a trip's start_address_source.
	AddressSource null[addressSourceJSON] `json:"address_source" doc:"The data the instance's reverse geocoder found address in, whose credit goes with it; null with address, and for the name an imported charge's application gave."`
	Cost          null[costJSON]          `json:"cost" doc:"What the charge cost: entered by the user, or for an imported charge what the application says it cost in the account's currency; or else estimated from the tariff of its place. null when unknown: without the account's currency, outside every place without an entered or imported cost, without an energy to rest on (energy_grid_kwh, else energy_measured_kwh, else energy_soc_kwh, or energy_power_kwh for a rise of the state of charge below 2 points), or when the tariff has no version for a part of the charge's window."`
}

func chargeOf(c core.Charge, places []core.Place, cost core.Value[core.Cost], book addressBook, params core.CostParams) chargeJSON {
	place, atPlace := core.PlaceOf(c, places)
	ref := nullOf(core.Value[core.Place]{V: place, OK: place.ID != ""}, placeRefOf)
	address := chargeAddress(c, ref, book)
	return chargeJSON{
		Energy:      chargeEnergyOf(core.Pricing{Params: params}.ChargeEnergy(c)),
		EventFields: eventOf(c.DetectedAt, c.Reconstructed, c.Start, c.End, c.Sources, c.Import),
		Type:        nullOf(c.Type, text[core.ChargeType, chargeTypeJSON]),
		StartSoCPct: opt(c.StartSoC, same), EndSoCPct: opt(c.EndSoC, same), TargetSoCPct: opt(c.TargetSoC, same),
		EnergySoCKWh: opt(c.EnergySoCKWh, same), EnergyPowerKWh: opt(c.EnergyPowerKWh, same),
		EnergyMeasuredKWh: opt(c.EnergyMeasuredKWh, same), EnergyGridKWh: opt(c.EnergyGridKWh, same),
		AveragePowerKW: opt(c.AveragePowerKW, same),
		MaxCurrentA:    opt(c.MaxCurrentA, same), Phases: opt(c.Phases, same),
		OutsideTempC:   opt(c.OutsideTempC, same),
		CapacityFields: capacityOf(c.Capacity),
		Position:       nullOf(c.Position, positionOf),
		Address:        address,
		AddressSource:  book.sourceOf(c.Position, address),
		Place:          ref,
		PlaceOrigin:    placeOriginOf(c, place, atPlace),
		Cost:           nullOf(cost, costOf),
	}
}

// chargeAddress is the address of a charge outside every place. A charge set at a place
// by hand has none, though its position lies outside every place.
func chargeAddress(c core.Charge, place null[placeRefJSON], book addressBook) *string {
	if place.ok {
		return nil
	}
	return addressOr(book.of(c.Position), place, c.Import.V.StartAddress)
}

// page is a page of a list, newest first (by start.before, then detected_at, then id).
type page[T any] struct {
	Items      []T     `json:"items" nullable:"false"`
	NextCursor *string `json:"next_cursor" doc:"The cursor of the next page; null on the last one."`
}

// listInput selects a page of events.
type listInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" doc:"Keeps the events that may have happened, at least partly, at or after this time: those with end.before after it, or start.before at or after it (a reconstructed event dated at it ended then). An event whose bounds straddle it is kept." example:"2026-09-28T00:00:00Z"`
	To      time.Time `query:"to" doc:"Keeps the events that may have happened, at least partly, before this time: those with start.after before it. With from, it must come after from." example:"2026-09-29T00:00:00Z"`
	// A cursor is opaque to clients: see encodeCursor.
	Cursor string `query:"cursor" doc:"The next_cursor of the previous page. It stays valid when from or to change."`
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"The maximum number of events of the page."`
}

// eventQuery checks what the schema cannot: the period and the cursor.
func eventQuery(in *listInput) (EventQuery, error) {
	q := EventQuery{From: in.From.UTC(), To: in.To.UTC(), Limit: in.Limit}
	if in.From.IsZero() {
		q.From = time.Time{}
	}
	if in.To.IsZero() {
		q.To = time.Time{}
	}
	if !q.From.IsZero() && !q.To.IsZero() && !q.From.Before(q.To) {
		return q, apiError(http.StatusBadRequest, codeInvalidParameter, "from must be before to")
	}
	if in.Cursor != "" {
		k, err := decodeCursor(in.Cursor)
		if errors.Is(err, errCursorOrder) {
			return q, apiError(http.StatusBadRequest, codeInvalidParameter, "cursor: given before the lists were ordered by start.before; list again from the first page")
		}
		if err != nil {
			return q, apiError(http.StatusBadRequest, codeInvalidParameter, "cursor: not a cursor returned by this API")
		}
		q.After = &k
	}
	return q, nil
}

// listEvents is Urd: a page of events of the vehicle.
func listEvents[E, J any](ctx context.Context, s *Server, in *listInput,
	list func(accountID string, v Vehicle, q EventQuery) ([]E, error), key func(E) EventKey,
	conv func([]E, Vehicle, AccountLimits) ([]J, error),
) (*body[page[J]], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	q, err := eventQuery(in)
	if err != nil {
		return nil, err
	}
	// A period before the history the account sees gets the events from its start on:
	// never an error, the session's limits tell why.
	l, err := s.limitsOf(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, err
	}
	if l.HistoryFrom.After(q.From) {
		q.From = l.HistoryFrom
		if !q.To.IsZero() && !q.From.Before(q.To) {
			return respond(page[J]{Items: []J{}}), nil
		}
	}
	want := q.Limit
	q.Limit++ // one more tells whether there is a next page
	events, err := list(sessionFrom(ctx).AccountID, v, q)
	if err != nil {
		return nil, s.internal("events not read", err)
	}
	p := page[J]{Items: []J{}}
	if len(events) > want {
		events = events[:want]
		next := encodeCursor(key(events[want-1]))
		p.NextCursor = &next
	}
	items, err := conv(events, v, l)
	if err != nil {
		return nil, err
	}
	p.Items = append(p.Items, items...)
	return respond(p), nil
}

// each converts the events one by one.
func each[E, J any](conv func(E) J) func([]E) []J {
	return func(events []E) []J {
		out := make([]J, len(events))
		for i, e := range events {
			out[i] = conv(e)
		}
		return out
	}
}

// tripPositions are the starts and ends of the trips.
func tripPositions(trips ...core.Trip) []core.Value[core.Position] {
	out := make([]core.Value[core.Position], 0, 2*len(trips))
	for _, t := range trips {
		out = append(out, t.From, t.To)
	}
	return out
}

// tripListInput is listInput with the purpose of the trips.
type tripListInput struct {
	Vehicle string            `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time         `query:"from" doc:"Keeps the events that may have happened, at least partly, at or after this time: those with end.before after it, or start.before at or after it (a reconstructed event dated at it ended then). An event whose bounds straddle it is kept." example:"2026-09-28T00:00:00Z"`
	To      time.Time         `query:"to" doc:"Keeps the events that may have happened, at least partly, before this time: those with start.after before it. With from, it must come after from." example:"2026-09-29T00:00:00Z"`
	Cursor  string            `query:"cursor" doc:"The next_cursor of the previous page. It stays valid when from or to change."`
	Limit   int               `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"The maximum number of events of the page."`
	Purpose purposeFilterJSON `query:"purpose" doc:"Keeps the trips of this purpose (by hand or by a place's rule); none keeps those without one." example:"business"`
}

// tripBatch is how many trips a filtered list reads at a time.
const tripBatch = 200

// listTrips is listEvents of the trips, with their purposes. Filtered by purpose, it reads
// the trips a batch at a time until the page is full: a purpose is the places' rules as
// much as the marks, known only once the trips are read.
func (s *Server) listTrips(ctx context.Context, in *tripListInput) (*body[page[tripJSON]], error) {
	var places []core.Place
	purposes := map[EventKey]core.Value[core.TripPurpose]{}
	key := func(t core.Trip) EventKey { return eventKey(t.Start, t.DetectedAt, t.Import) }
	list := &listInput{Vehicle: in.Vehicle, From: in.From, To: in.To, Cursor: in.Cursor, Limit: in.Limit}
	return listEvents(ctx, s, list, func(acc string, v Vehicle, q EventQuery) ([]core.Trip, error) {
		var err error
		if places, err = s.Settings.Places(ctx, acc); err != nil {
			return nil, err //nolint:wrapcheck // logged by listEvents, never shown
		}
		if in.Purpose == "" {
			return s.Reader.ListTrips(ctx, acc, v.ID, q)
		}
		var out []core.Trip
		batch := q
		batch.Limit = tripBatch
		for {
			trips, err := s.Reader.ListTrips(ctx, acc, v.ID, batch)
			if err != nil {
				return nil, err //nolint:wrapcheck // logged by listEvents, never shown
			}
			ps, err := s.tripPurposes(ctx, v.ID, trips, places)
			if err != nil {
				return nil, err
			}
			for i, t := range trips {
				if in.Purpose.matches(ps[i]) {
					out = append(out, t)
					purposes[key(t)] = ps[i]
				}
			}
			if len(out) >= q.Limit || len(trips) < batch.Limit {
				return out[:min(len(out), q.Limit)], nil
			}
			k := key(trips[len(trips)-1])
			batch.After = &k
		}
	}, key, func(trips []core.Trip, v Vehicle, l AccountLimits) ([]tripJSON, error) {
		costs, err := s.tripCosts(ctx, v, trips, l)
		if err != nil {
			return nil, s.internal("trip costs not read", err)
		}
		ps := make([]core.Value[core.TripPurpose], len(trips))
		if in.Purpose != "" {
			for i, t := range trips {
				ps[i] = purposes[key(t)]
			}
		} else if ps, err = s.tripPurposes(ctx, v.ID, trips, places); err != nil {
			return nil, s.internal("trip purposes not read", err)
		}
		book := s.addresses(ctx, places, tripPositions(trips...)...)
		out := make([]tripJSON, len(trips))
		for i, t := range trips {
			out[i] = tripOf(t, places, book, costs[i], ps[i])
		}
		return out, nil
	})
}

// chargeListInput is listInput with the place of the charges.
type chargeListInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" doc:"Keeps the events that may have happened, at least partly, at or after this time: those with end.before after it, or start.before at or after it (a reconstructed event dated at it ended then). An event whose bounds straddle it is kept." example:"2026-09-28T00:00:00Z"`
	To      time.Time `query:"to" doc:"Keeps the events that may have happened, at least partly, before this time: those with start.after before it. With from, it must come after from." example:"2026-09-29T00:00:00Z"`
	Cursor  string    `query:"cursor" doc:"The next_cursor of the previous page. It stays valid when from or to change."`
	Limit   int       `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"The maximum number of events of the page."`
	ChargeFilters
}

// ChargeFilters narrows the list, its CSV and the charges in its statistics alike.
type ChargeFilters struct {
	Place string `query:"place" pattern:"^(elsewhere|outside|no_position|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$" doc:"A place ID, outside (a position outside every place or set outside by hand), no_position (no position and no place assigned), or elsewhere (outside and no_position together). An unknown place ID matches nothing." example:"outside"`
	Type  string `query:"type" enum:"AC,DC" doc:"Charging type. AC includes charges of unknown type, as in a trip's price. Either filter excludes orphaned costs from the charge totals. Trips, parked intervals and the odometer are unaffected."`
}

func (in ChargeFilters) chargesAt() core.ChargesAt {
	at := core.ChargesAt{Group: core.PlaceGroup(in.Place), Type: core.ChargeType(in.Type)}
	switch at.Group {
	case core.PlaceGroupAny, core.PlaceGroupOutside, core.PlaceGroupNoPosition, core.PlaceGroupElsewhere:
	default:
		at.Group, at.PlaceID = core.PlaceGroupPlace, strings.ToLower(in.Place)
	}
	return at
}

func (s *Server) listCharges(ctx context.Context, in *chargeListInput) (*body[page[chargeJSON]], error) {
	var priced PricedCharges
	var charger core.Value[float64]
	list := &listInput{Vehicle: in.Vehicle, From: in.From, To: in.To, Cursor: in.Cursor, Limit: in.Limit}
	return listEvents(ctx, s, list, func(acc string, v Vehicle, q EventQuery) ([]core.Charge, error) {
		var err error
		if charger, err = s.chargerOf(ctx, v); err != nil {
			return nil, err
		}
		q.Place = in.chargesAt()
		priced, err = s.Reader.ListCharges(ctx, acc, v.ID, q)
		return priced.Charges, err //nolint:wrapcheck // logged by listEvents, never shown
	}, func(c core.Charge) EventKey { return eventKey(c.Start, c.DetectedAt, c.Import) }, func(page []core.Charge, _ Vehicle, l AccountLimits) ([]chargeJSON, error) {
		// The costs of the whole read: its extra charge, left out of the page, is one of
		// the vehicle's like the others.
		return s.chargesOf(ctx, priced, charger, l)[:len(page)], nil
	})
}

// eventInput is an event of a vehicle.
type eventInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	ID      string `path:"id" doc:"The event ID. For a derived event, any RFC 3339 form of the detection time is accepted too, such as 2026-09-28T07:01:00Z." example:"2026-09-28T07:01:00.000000Z"`
}

func (s *Server) getTrip(ctx context.Context, in *eventInput) (*body[tripJSON], error) {
	var places []core.Place
	return getEvent(ctx, s, in, "trip", func(acc, vehicle string, ref EventRef) (core.Trip, bool, error) {
		var err error
		if places, err = s.Settings.Places(ctx, acc); err != nil {
			return core.Trip{}, false, err //nolint:wrapcheck // logged by getEvent, never shown
		}
		return s.Reader.FindTrip(ctx, acc, vehicle, ref)
	}, func(t core.Trip) (core.Bounds, core.Bounds) { return t.Start, t.End }, func(t core.Trip, v Vehicle, l AccountLimits) (tripJSON, error) {
		costs, err := s.tripCosts(ctx, v, []core.Trip{t}, l)
		if err != nil {
			return tripJSON{}, s.internal("trip cost not read", err)
		}
		ps, err := s.tripPurposes(ctx, v.ID, []core.Trip{t}, places)
		if err != nil {
			return tripJSON{}, s.internal("trip purpose not read", err)
		}
		return tripOf(t, places, s.addresses(ctx, places, tripPositions(t)...), costs[0], ps[0]), nil
	})
}

// trackJSON is a GeoJSON LineString (RFC 7946).
type trackJSON struct {
	Type        string      `json:"type" enum:"LineString"`
	Coordinates []pointJSON `json:"coordinates" nullable:"false" minItems:"2" doc:"The points of the track in order."`
}

// pointJSON is a GeoJSON position: a longitude, then a latitude.
type pointJSON [2]float64

// Schema describes the pair, never null.
func (pointJSON) Schema(huma.Registry) *huma.Schema {
	two := 2
	return &huma.Schema{
		Type: huma.TypeArray, Items: &huma.Schema{Type: huma.TypeNumber, Format: "double"}, MinItems: &two, MaxItems: &two,
		Description: "A longitude, then a latitude, in degrees (WGS 84).",
	}
}

func (s *Server) getTripTrack(ctx context.Context, in *eventInput) (*body[trackJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	ref, err := eventRef(in.ID, "track")
	if err != nil {
		return nil, err
	}
	acc := sessionFrom(ctx).AccountID
	track, found, err := s.Reader.TripTrack(ctx, acc, v.ID, ref)
	switch {
	case err != nil:
		return nil, s.internal("track not read", err)
	case !found:
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such track")
	}
	l, err := s.limitsOf(ctx, acc)
	if err != nil {
		return nil, err
	}
	if l.hides(core.Bounds{After: track.Dated, Before: track.Dated}, core.Bounds{After: track.EndedAt, Before: track.EndedAt}) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such track")
	}
	return respond(trackJSON{Type: "LineString", Coordinates: each(func(p [2]float64) pointJSON { return p })(track.Line)}), nil
}

func (s *Server) getCharge(ctx context.Context, in *eventInput) (*body[chargeJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	ref, err := eventRef(in.ID, "charge")
	if err != nil {
		return nil, err
	}
	return s.chargeAt(ctx, v, ref)
}

// eventRef reads an event ID: a derived event's detection time, or an imported one's
// source:id. A malformed one is not found.
func eventRef(id, kind string) (EventRef, error) {
	if at, err := time.Parse(time.RFC3339Nano, id); err == nil {
		return EventRef{DetectedAt: at}, nil
	}
	source, sourceID, found := strings.Cut(id, ":")
	if !found || !sourcePattern.MatchString(source) || !sourceIDPattern.MatchString(sourceID) {
		return EventRef{}, apiError(http.StatusNotFound, codeNotFound, "no such "+kind)
	}
	return EventRef{Source: source, SourceID: sourceID}, nil
}

func getEvent[E, J any](ctx context.Context, s *Server, in *eventInput, kind string,
	find func(accountID, vehicleID string, ref EventRef) (E, bool, error), bounds func(E) (start, end core.Bounds),
	conv func(E, Vehicle, AccountLimits) (J, error),
) (*body[J], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	ref, err := eventRef(in.ID, kind)
	if err != nil {
		return nil, err
	}
	e, found, err := find(sessionFrom(ctx).AccountID, v.ID, ref)
	switch {
	case err != nil:
		return nil, s.internal(kind+" not read", err)
	case !found:
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such "+kind)
	}
	l, err := s.limitsOf(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, err
	}
	if l.hides(bounds(e)) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such "+kind)
	}
	j, err := conv(e, v, l)
	if err != nil {
		return nil, err
	}
	return respond(j), nil
}

// registerReads registers Verdandi and Urd.
func (s *Server) registerReads(api huma.API) {
	vehicleErrs := map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errVehicle, http.StatusInternalServerError: errInternal,
	}
	listErrs := map[int]string{
		http.StatusBadRequest: errParameter, http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errVehicle,
		http.StatusInternalServerError: errInternal,
	}
	chargeListErrs := maps.Clone(listErrs)
	chargeListErrs[http.StatusBadRequest] = "`invalid_parameter`: `from`, `to`, `limit`, `cursor` or `place`; the message names the parameter."
	eventErrs := map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errEvent, http.StatusInternalServerError: errInternal,
	}
	const listDescription = "Newest first, by `start.before` (the first instant the event had certainly started; " +
		"a reconstructed event's, the reading that revealed it) then `detected_at`. Figures are `null` when the readings do not give them. " +
		"The events derived from the readings and those imported from another application (`imported`) come in one list."

	huma.Register(api, s.operation(huma.Operation{
		OperationID: "listVehicles", Method: http.MethodGet, Path: "/vehicles", Tags: []string{"vehicles"},
		Summary: "The account's vehicles",
	}, "Every vehicle of the account, in no particular order.",
		map[int]string{http.StatusUnauthorized: errUnauthorized, http.StatusInternalServerError: errInternal}), s.listVehicles)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getVehicle", Method: http.MethodGet, Path: "/vehicles/{vehicle}", Tags: []string{"vehicles"},
		Summary: "A vehicle",
	}, "The vehicle.", vehicleErrs), s.getVehicle)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getVehicleState", Method: http.MethodGet, Path: "/vehicles/{vehicle}/state", Tags: []string{"vehicles"},
		Summary: "The current state of a vehicle (Verdandi)",
		Description: "The latest known value of each field, computed from the latest recorded response of each endpoint. " +
			"Each is a reading, or `null` when it was never read or not reported. The values stay those of the latest " +
			"readings when the connection is lost: `checked_at` tells how fresh they are. There is no \"mode\": parked, " +
			"driving or charging follow from `engine` and `charging.status`.",
	}, "The state.", vehicleErrs), s.getState)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "listTrips", Method: http.MethodGet, Path: "/vehicles/{vehicle}/trips", Tags: []string{"events"},
		Summary: "The trips of a vehicle (Urd)", Description: listDescription,
	}, "A page of trips, newest first.", listErrs), s.listTrips)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getTrip", Method: http.MethodGet, Path: "/vehicles/{vehicle}/trips/{id}", Tags: []string{"events"},
		Summary: "A trip", Description: "The same object as the item of the list.",
	}, "The trip.", eventErrs), s.getTrip)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getTripTrack", Method: http.MethodGet, Path: "/vehicles/{vehicle}/trips/{id}/track", Tags: []string{"events"},
		Summary: "The track of a trip",
		Description: "The path driven, as a GeoJSON LineString: an imported trip's, when the application it comes from " +
			"gave one, or a trip read by Runsten's, the tracks of one application's trips completing it, end to end " +
			"(its `completion` tells whether it has one). Otherwise a trip read by Runsten has its two ends only, " +
			"`start_position` and `end_position`.",
	}, "The track.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errTrack, http.StatusInternalServerError: errInternal,
	}), s.getTripTrack)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "listCharges", Method: http.MethodGet, Path: "/vehicles/{vehicle}/charges", Tags: []string{"events"},
		Summary: "The charges of a vehicle (Urd)", Description: listDescription,
	}, "A page of charges, newest first.", chargeListErrs), s.listCharges)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getCharge", Method: http.MethodGet, Path: "/vehicles/{vehicle}/charges/{id}", Tags: []string{"events"},
		Summary: "A charge", Description: "The same object as the item of the list.",
	}, "The charge.", eventErrs), s.getCharge)
}

// A cursor is opaque to clients: the position of the last event of a page, after the
// order's prefix (cursorOrder), its date and detection in microseconds since the epoch,
// then an imported event's source:id.
func encodeCursor(k EventKey) string {
	raw := fmt.Appendf(nil, "%s%d.%d", cursorOrder, k.Dated.UnixMicro(), k.DetectedAt.UnixMicro())
	if k.Import != "" {
		raw = fmt.Appendf(raw, ".%s", k.Import)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// cursorOrder starts the cursors of the lists ordered by date (start.before). Those given
// before held the event's start.after, a position in another order: where an uncertain
// window overlaps another event, it would skip events. decodeCursor reads them and
// tells them (errCursorOrder): the lists of trips and charges refuse them, the client
// lists again from the first page; that of the software versions, whose order did not
// change, takes them.
const cursorOrder = "d."

var errCursorOrder = errors.New("cursor of an earlier order of the lists")

func decodeCursor(s string) (EventKey, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return EventKey{}, fmt.Errorf("cursor: %w", err)
	}
	raw, current := strings.CutPrefix(string(b), cursorOrder)
	parts := strings.SplitN(raw, ".", 3)
	if len(parts) < 2 {
		return EventKey{}, fmt.Errorf("cursor %q: malformed", raw)
	}
	started, err1 := strconv.ParseInt(parts[0], 10, 64)
	detected, err2 := strconv.ParseInt(parts[1], 10, 64)
	k := EventKey{Dated: time.UnixMicro(started).UTC(), DetectedAt: time.UnixMicro(detected).UTC()}
	if len(parts) == 3 {
		source, sourceID, found := strings.Cut(parts[2], ":")
		if !found || !sourcePattern.MatchString(source) || !sourceIDPattern.MatchString(sourceID) {
			return EventKey{}, fmt.Errorf("cursor %q: malformed import", raw)
		}
		k.Import = parts[2]
	}
	if err1 != nil || err2 != nil {
		return EventKey{}, fmt.Errorf("cursor %q: malformed", raw)
	}
	if !current {
		return k, errCursorOrder
	}
	return k, nil
}

func opt[T, U any](v core.Value[T], conv func(T) U) *U {
	if !v.OK {
		return nil
	}
	u := conv(v.V)
	return &u
}

func nullOf[T, U any](v core.Value[T], conv func(T) U) null[U] {
	if !v.OK {
		return null[U]{}
	}
	return known(conv(v.V))
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
