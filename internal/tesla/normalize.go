package tesla

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"runsten/internal/core"
)

// Source names Tesla's Owner API among the sources of readings.
const Source = "tesla"

// FleetSource names Tesla's Fleet API, through an application the instance's operator
// registered at Tesla: the provider of a connection whose vehicles a source an extension
// registers reads, and the source of its readings. The core reads none of them itself.
const FleetSource = "tesla_fleet"

// Brand is the maker of every vehicle the Owner API reads, as the catalog names it.
const Brand = "tesla"

// kmPerMile converts the API's distances: miles, whatever units the car displays (seen
// with gui_distance_units km/hr).
const kmPerMile = 1.609344

// Normalizer reads the stored responses of the Owner API into snapshots, for the
// derivation. Each Endpoint is an endpoint of the source.
type Normalizer struct{}

// Kinds returns the kinds of response the derivation reads: vehicle_data holds every
// value, the vehicle's state whether it sleeps. vehicle_data_cached is not one: it is what
// a car asleep last reported, hours old, read by the current state alone (StateKinds); it
// must not move a trip's or a charge's detection, nor a capacity estimate.
func (Normalizer) Kinds() []core.Kind { return kinds(VehicleState, VehicleData) }

// EnergyKinds returns the kinds holding the energy state: the state of charge, the range
// and the charging power.
func (Normalizer) EnergyKinds() []core.Kind { return kinds(VehicleData) }

// StateKinds returns vehicle_data_cached, which refreshes the current state of a car
// asleep, its readings dated by the car's own timestamps. The doors and the windows ride
// in vehicle_data, which Kinds holds.
func (Normalizer) StateKinds() []core.Kind { return kinds(VehicleDataCached) }

// HealthKinds returns the kinds of response NormalizeHealth reads.
func (Normalizer) HealthKinds() []core.Kind { return kinds(VehicleData) }

// SleepKinds returns the vehicle's state, the only response telling whether it sleeps.
func (Normalizer) SleepKinds() []core.Kind { return kinds(VehicleState) }

// ClimateKinds returns the vehicle's data, read awake: its climate state. The cached
// data is left out: read while the car sleeps, it repeats what it last read awake.
func (Normalizer) ClimateKinds() []core.Kind { return kinds(VehicleData) }

// Normalize reads a stored response of kind k.
func (Normalizer) Normalize(k core.Kind, raw []byte) (core.Snapshot, error) {
	if k.Source != Source {
		return core.Snapshot{}, fmt.Errorf("normalize: source %q is not %s", k.Source, Source)
	}
	return Normalize(Endpoint(k.Endpoint), raw)
}

// NormalizeHealth reads a stored response of kind k into a health reading.
func (Normalizer) NormalizeHealth(k core.Kind, raw []byte) (core.Health, error) {
	if k.Source != Source {
		return core.Health{}, fmt.Errorf("normalize health: source %q is not %s", k.Source, Source)
	}
	return NormalizeHealth(Endpoint(k.Endpoint), raw)
}

func kinds(es ...Endpoint) []core.Kind {
	out := make([]core.Kind, len(es))
	for i, e := range es {
		out[i] = core.Kind{Source: Source, Endpoint: string(e)}
	}
	return out
}

// vehicleData is what the normalization reads of a vehicle_data response. A block left
// out of the response covers nothing; a field of a block present but null is absent.
type vehicleData struct {
	Response *struct {
		VIN           string         `json:"vin"`
		State         *string        `json:"state"`
		ChargeState   *chargeState   `json:"charge_state"`
		ClimateState  *climateState  `json:"climate_state"`
		DriveState    *driveState    `json:"drive_state"`
		VehicleState  *vehicleState  `json:"vehicle_state"`
		VehicleConfig *vehicleConfig `json:"vehicle_config"`
	} `json:"response"`
}

type chargeState struct {
	Timestamp          *int64   `json:"timestamp"`
	BatteryLevel       *float64 `json:"battery_level"`
	UsableLevel        *float64 `json:"usable_battery_level"`
	BatteryRange       *float64 `json:"battery_range"` // mi, rated: a fixed conversion of the usable level
	ScheduledStart     *int64   `json:"scheduled_charging_start_time"`
	ScheduledPending   *bool    `json:"scheduled_charging_pending"`
	ChargingState      *string  `json:"charging_state"`
	FastChargerPresent *bool    `json:"fast_charger_present"`
	ChargerPower       *float64 `json:"charger_power"` // kW, whole
	ChargeLimitSoC     *float64 `json:"charge_limit_soc"`
	EnergyAdded        *float64 `json:"charge_energy_added"` // kWh, this session's
	// The AC charger's: on DC they stay near zero (a voltage of 2 V read plugged in, not
	// charging), and the phases null.
	ActualCurrent *float64 `json:"charger_actual_current"` // A
	Voltage       *float64 `json:"charger_voltage"`        // V
	Phases        *int     `json:"charger_phases"`
	CurrentLimit  *float64 `json:"charge_current_request"` // A, the owner's
	MinutesToFull *float64 `json:"minutes_to_full_charge"`
	ChargerBrand  *string  `json:"fast_charger_brand"`
	ChargerType   *string  `json:"fast_charger_type"`
	Cable         *string  `json:"conn_charge_cable"`
}

// climateState is what the normalization reads of the climate. Assumption: temperatures
// in °C whatever the car displays (gui_temperature_units), as the community documents
// them; the real car read was set to °C, which does not tell.
type climateState struct {
	Timestamp         *int64   `json:"timestamp"`
	OutsideTemp       *float64 `json:"outside_temp"`
	InsideTemp        *float64 `json:"inside_temp"`
	ClimateOn         *bool    `json:"is_climate_on"`
	Preconditioning   *bool    `json:"is_preconditioning"`
	BatteryHeater     *bool    `json:"battery_heater"`
	DriverTemp        *float64 `json:"driver_temp_setting"`
	ClimateKeeperMode *string  `json:"climate_keeper_mode"`
	COPCooling        *bool    `json:"cabin_overheat_protection_actively_cooling"`
}

type driveState struct {
	Timestamp  *int64   `json:"timestamp"`
	GPSAsOf    *int64   `json:"gps_as_of"` // s
	ShiftState *string  `json:"shift_state"`
	Latitude   *float64 `json:"latitude"`
	Longitude  *float64 `json:"longitude"`
}

type vehicleState struct {
	Timestamp *int64   `json:"timestamp"`
	Odometer  *float64 `json:"odometer"` // mi
	// The software's version, then its build hash: 2025.32.3 abcdef123456.
	CarVersion     *string         `json:"car_version"`
	SoftwareUpdate *softwareUpdate `json:"software_update"`
	// The name the owner gave the car in Tesla's app.
	VehicleName *string `json:"vehicle_name"`

	PressureFL *float64 `json:"tpms_pressure_fl"` // bar
	PressureFR *float64 `json:"tpms_pressure_fr"`
	PressureRL *float64 `json:"tpms_pressure_rl"`
	PressureRR *float64 `json:"tpms_pressure_rr"`
	// When each sensor last told its pressure (s): days before the response for a car
	// parked a while.
	SeenFL *int64 `json:"tpms_last_seen_pressure_time_fl"`
	SeenFR *int64 `json:"tpms_last_seen_pressure_time_fr"`
	SeenRL *int64 `json:"tpms_last_seen_pressure_time_rl"`
	SeenRR *int64 `json:"tpms_last_seen_pressure_time_rr"`
	// The recommended cold pressures (bar).
	RecommendedFront *float64 `json:"tpms_rcp_front_value"`
	RecommendedRear  *float64 `json:"tpms_rcp_rear_value"`
	SoftFL           *bool    `json:"tpms_soft_warning_fl"`
	SoftFR           *bool    `json:"tpms_soft_warning_fr"`
	SoftRL           *bool    `json:"tpms_soft_warning_rl"`
	SoftRR           *bool    `json:"tpms_soft_warning_rr"`
	HardFL           *bool    `json:"tpms_hard_warning_fl"`
	HardFR           *bool    `json:"tpms_hard_warning_fr"`
	HardRL           *bool    `json:"tpms_hard_warning_rl"`
	HardRR           *bool    `json:"tpms_hard_warning_rr"`

	Locked *bool `json:"locked"`
	// The doors and windows, the driver's side and the passenger's (d, p), front and
	// rear; the trunks, front and rear. Assumption: 0 is closed, any other value open, as
	// the community reads them (a window vented is not told apart).
	DriverFront          *int  `json:"df"`
	DriverRear           *int  `json:"dr"`
	PassengerFront       *int  `json:"pf"`
	PassengerRear        *int  `json:"pr"`
	FrontTrunk           *int  `json:"ft"`
	RearTrunk            *int  `json:"rt"`
	DriverFrontWindow    *int  `json:"fd_window"`
	PassengerFrontWindow *int  `json:"fp_window"`
	DriverRearWindow     *int  `json:"rd_window"`
	PassengerRearWindow  *int  `json:"rp_window"`
	Sentry               *bool `json:"sentry_mode"`
	UserPresent          *bool `json:"is_user_present"`
}

// softwareUpdate is the update waiting for the car; an empty status when none waits.
type softwareUpdate struct {
	Status   *string  `json:"status"`
	Version  *string  `json:"version"`
	Download *float64 `json:"download_perc"`
	Install  *float64 `json:"install_perc"`
	Duration *float64 `json:"expected_duration_sec"`
	// Scheduled is when the owner set it to install, in milliseconds.
	Scheduled *int64 `json:"scheduled_time_ms"`
}

type vehicleConfig struct {
	Timestamp   *int64  `json:"timestamp"`
	CarType     *string `json:"car_type"`
	TrimBadging *string `json:"trim_badging"`

	// The sheet's: DeepBlue, HelixV220Dark, RoofColorGlass, Base, None, as read on a
	// Model Y.
	ExteriorColor      *string `json:"exterior_color"`
	WheelType          *string `json:"wheel_type"`
	RoofColor          *string `json:"roof_color"`
	RHD                *bool   `json:"rhd"`
	PerformancePackage *string `json:"performance_package"`
	ThirdRowSeats      *string `json:"third_row_seats"`
}

func parseVehicleData(raw []byte) (vehicleData, error) {
	var v vehicleData
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, err //nolint:wrapcheck // wrapped by the callers
	}
	return v, nil
}

// sleepStates maps the vehicle's State; an unknown word is absent.
var sleepStates = map[State]core.SleepState{
	Online:  core.Awake,
	Asleep:  core.Asleep,
	Offline: core.Offline,
}

// Normalize converts a raw response of endpoint e into a vendor-neutral snapshot, each
// value dated by its block's timestamp (the car's, in milliseconds). The vehicle's state
// gives whether the car sleeps, and nothing else. vehicle_data tells it too, but changes
// at each read (its temperatures): the state read from it would seem first read at the
// latest change, so the vehicle's state alone gives it.
func Normalize(e Endpoint, raw []byte) (core.Snapshot, error) {
	var s core.Snapshot
	if e != VehicleData && e != VehicleState && e != VehicleDataCached {
		return s, nil
	}
	// Both responses have the vehicle's fields under response; the state's has no block.
	v, err := parseVehicleData(raw)
	if err != nil {
		return s, fmt.Errorf("normalize %s: %w", e, err)
	}
	r := v.Response
	if r == nil {
		return s, nil
	}
	if e == VehicleState {
		// Undated: the API tells no time of the state. Without one, the previous holds.
		if r.State != nil {
			s.Covers |= core.FieldSleep
			if st, ok := sleepStates[State(*r.State)]; ok {
				s.Sleep = core.Some(st, time.Time{})
			}
		}
		return s, nil
	}
	if c := r.ChargeState; c != nil {
		normalizeCharge(c, &s)
	}
	if c := r.ClimateState; c != nil {
		normalizeClimate(c, &s)
	}
	if d := r.DriveState; d != nil {
		normalizeDrive(d, &s)
	}
	// The cable can be reported before Park. Keep an explicit stop's time.
	// Cached data may predate the last live gear even when fetched later.
	if e == VehicleData && s.Connection.OK && s.Connection.V == core.Connected &&
		(!s.Engine.OK || s.Engine.V == core.EngineRunning) {
		s.Covers |= core.FieldEngine
		s.Engine = core.Some(core.EngineStopped, s.Connection.At)
	}
	if vs := r.VehicleState; vs != nil {
		s.Covers |= core.FieldOdometer
		if vs.Odometer != nil {
			s.OdometerKm = core.Some(*vs.Odometer*kmPerMile, millis(vs.Timestamp))
		}
		normalizeSoftware(vs, &s)
		normalizeOpenings(vs, r.VehicleConfig, &s)
	}
	// vehicle_data_cached has no configuration but the drive side the source adds (WithRHD):
	// the model and the sheet are not a cached response's to tell, and would be emptied.
	if r.VehicleConfig != nil && e == VehicleData {
		model(r.VIN, r.VehicleConfig, &s)
		sheet(r.VehicleConfig, r.VehicleState, &s)
	}
	return s, nil
}

// sheet reads what the car is from its configuration, and the name its owner gave it from
// its state, dated by the configuration. Tesla's words for none (None, an empty string,
// <invalid>) are absent. Assumption: a performance package other than Base is one, and
// a third row other than None is one; only Base and None were read.
func sheet(c *vehicleConfig, vs *vehicleState, s *core.Snapshot) {
	s.Covers |= core.FieldSheet
	word := func(p *string) string {
		if p == nil {
			return ""
		}
		switch w := strings.TrimSpace(*p); w {
		case "None", "<invalid>":
			return ""
		default:
			return w
		}
	}
	sh := core.Sheet{
		Colour:      spaced(word(c.ExteriorColor)),
		RoofColour:  spaced(word(c.RoofColor)),
		Wheels:      word(c.WheelType),
		Performance: word(c.PerformancePackage) != "" && word(c.PerformancePackage) != "Base",
		ThirdRow:    word(c.ThirdRowSeats) != "",
		Picture:     pictureURL(c),
	}
	// RoofColorGlass: the colour without its prefix.
	if r, ok := strings.CutPrefix(sh.RoofColour, "Roof Color "); ok {
		sh.RoofColour = r
	}
	if c.RHD != nil {
		sh.Steering = core.LeftHand
		if *c.RHD {
			sh.Steering = core.RightHand
		}
	}
	if vs != nil {
		sh.Name = word(vs.VehicleName)
	}
	if sh != (core.Sheet{}) {
		s.Sheet = core.Some(sh, millis(c.Timestamp))
	}
}

// spaced writes Tesla's camel case in words: DeepBlue is Deep Blue.
func spaced(w string) string {
	var b strings.Builder
	prev := ' '
	for _, r := range w {
		if unicode.IsUpper(r) && !unicode.IsUpper(prev) && prev != ' ' {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// millis returns the instant of a block's timestamp; zero if missing.
func millis(ms *int64) time.Time {
	if ms == nil || *ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(*ms).UTC()
}

// seconds returns the instant of a timestamp in seconds; zero if missing.
func seconds(s *int64) time.Time {
	if s == nil || *s <= 0 {
		return time.Time{}
	}
	return time.Unix(*s, 0).UTC()
}

func number(v *float64, at time.Time) core.Value[float64] {
	if v == nil {
		return core.Value[float64]{}
	}
	return core.Some(*v, at)
}

func scaled(v *float64, factor float64, at time.Time) core.Value[float64] {
	if v == nil {
		return core.Value[float64]{}
	}
	return core.Some(*v*factor, at)
}

// chargingStates maps charging_state. Starting is the charge beginning; NoPower is
// plugged to a station that gives nothing, Stopped a charge stopped before its limit:
// both idle. Assumption: the words listed by the community, Complete and Disconnected
// seen on a real car; an unknown one is absent.
var chargingStates = map[string]core.ChargingStatus{
	"Charging":     core.ChargingActive,
	"Starting":     core.ChargingActive,
	"Complete":     core.ChargingDone,
	"Stopped":      core.ChargingIdle,
	"NoPower":      core.ChargingIdle,
	"Disconnected": core.ChargingIdle,
}

func normalizeCharge(c *chargeState, s *core.Snapshot) {
	at := millis(c.Timestamp)
	s.Covers |= core.FieldSoC | core.FieldRange | core.FieldCharging | core.FieldConnection |
		core.FieldChargeType | core.FieldPower | core.FieldTargetSoC | core.FieldEnergyAdded | core.FieldScheduledStart
	chargeDetails(c, at, s)
	s.SoC = number(c.BatteryLevel, at)
	s.UsableSoC = number(c.UsableLevel, at)
	s.EnergyAddedKWh = number(c.EnergyAdded, at)
	s.RangeKm = scaled(c.BatteryRange, kmPerMile, at)
	s.PowerW = scaled(c.ChargerPower, 1000, at)
	s.TargetSoC = number(c.ChargeLimitSoC, at)
	// Tesla can keep a start time even after the charge is complete. The start
	// is in seconds, unlike the block timestamp in milliseconds.
	if start := seconds(c.ScheduledStart); start.After(at) && start.Year() <= 9999 &&
		(c.ScheduledPending == nil || *c.ScheduledPending) {
		s.ScheduledStart = core.Some(start, at)
	}
	if c.ChargingState == nil {
		return
	}
	status, ok := chargingStates[*c.ChargingState]
	if !ok {
		return
	}
	s.Charging = core.Some(status, at)
	if *c.ChargingState == "Disconnected" {
		s.Connection = core.Some(core.Disconnected, at)
	} else {
		s.Connection = core.Some(core.Connected, at)
	}
	switch {
	case status != core.ChargingActive:
		s.ChargeType = core.Some(core.NoCharge, at)
	case c.FastChargerPresent != nil && *c.FastChargerPresent:
		s.ChargeType = core.Some(core.DC, at)
	case c.FastChargerPresent != nil:
		// fast_charger_type is no guide: it reads MCSingleWireCAN on an AC station.
		s.ChargeType = core.Some(core.AC, at)
	}
}

// minChargerVoltage is the AC voltage below which the charger draws nothing: plugged in
// and not charging, the car reads 2 V.
const minChargerVoltage = 50

// chargeDetails reads the charge's current, voltage and phases (the AC charger's), the
// owner's current limit, the time left, and the station and cable. Assumption:
// minutes_to_full_charge is the time to the charge limit, what the app shows as left, not
// to 100 %.
func chargeDetails(c *chargeState, at time.Time, s *core.Snapshot) {
	s.Covers |= core.FieldChargeDetails
	if c.Voltage != nil && *c.Voltage >= minChargerVoltage {
		s.VoltageV = number(c.Voltage, at)
		s.CurrentA = number(c.ActualCurrent, at)
		if c.Phases != nil && *c.Phases > 0 {
			s.Phases = core.Some(*c.Phases, at)
		}
	}
	s.CurrentLimitA = number(c.CurrentLimit, at)
	if m := c.MinutesToFull; m != nil && *m > 0 {
		s.TimeLeft = core.Some(core.TimeLeft{
			Duration: time.Duration(*m * float64(time.Minute)), To: core.ToTarget,
		}, at)
	}
	ch := core.Charger{Brand: word(c.ChargerBrand), Type: word(c.ChargerType), Cable: word(c.Cable)}
	if c.FastChargerPresent == nil || !*c.FastChargerPresent {
		// Read on an AC station too (MCSingleWireCAN): only a fast charger's are its own.
		ch.Brand, ch.Type = "", ""
	}
	if ch != (core.Charger{}) {
		s.Charger = core.Some(ch, at)
	}
}

// word is a value the car names, empty when it names none: <invalid> on a charger it does
// not know, as on a CCS station.
func word(v *string) string {
	if v == nil || *v == "<invalid>" {
		return ""
	}
	return *v
}

// updateStatuses maps software_update.status. Assumption: the words the community lists,
// downloading_wifi_wait seen on a real car; an unknown one is an update all the same.
var updateStatuses = map[string]core.UpdateStatus{
	"available":             core.UpdateAvailable,
	"scheduled":             core.UpdateScheduled,
	"downloading":           core.UpdateDownloading,
	"downloading_wifi_wait": core.UpdateWaitingWiFi,
	"installing":            core.UpdateInstalling,
}

// normalizeSoftware reads the software's version and the update waiting for it. A
// response without a version covers neither: the version a derivation compares a new
// one with is the latest read, never one a response left out.
func normalizeSoftware(vs *vehicleState, s *core.Snapshot) {
	v := version(vs.CarVersion)
	if v == "" {
		return
	}
	at := millis(vs.Timestamp)
	s.Covers |= core.FieldSoftware | core.FieldSoftwareUpdate
	s.Software = core.Some(v, at)
	u := vs.SoftwareUpdate
	if u == nil || u.Status == nil || strings.TrimSpace(*u.Status) == "" {
		return
	}
	status, ok := updateStatuses[*u.Status]
	if !ok {
		status = core.UpdateUnknown
	}
	up := core.SoftwareUpdate{
		Status: status, Version: version(u.Version),
		DownloadPct: number(u.Download, time.Time{}), InstallPct: number(u.Install, time.Time{}),
	}
	if u.Duration != nil && *u.Duration > 0 {
		up.Duration = core.Some(time.Duration(*u.Duration)*time.Second, time.Time{})
	}
	if t := millis(u.Scheduled); !t.IsZero() {
		up.ScheduledAt = core.Some(t, time.Time{})
	}
	s.SoftwareUpdate = core.Some(up, at)
}

// version is a version without its build hash; empty when there is none.
func version(v *string) string {
	if v == nil {
		return ""
	}
	if f := strings.Fields(*v); len(f) > 0 {
		return f[0]
	}
	return ""
}

func normalizeClimate(c *climateState, s *core.Snapshot) {
	at := millis(c.Timestamp)
	s.Covers |= core.FieldClimate
	s.OutsideTempC = number(c.OutsideTemp, at)
	s.CabinTempC = number(c.InsideTemp, at)
	flag := func(b *bool) core.Value[bool] {
		if b == nil {
			return core.Value[bool]{}
		}
		return core.Some(*b, at)
	}
	cl := core.Climate{
		On: flag(c.ClimateOn), Preconditioning: flag(c.Preconditioning), BatteryHeater: flag(c.BatteryHeater),
		SetpointC: number(c.DriverTemp, at),
	}
	if cl.On.OK || cl.Preconditioning.OK || cl.BatteryHeater.OK || cl.SetpointC.OK {
		s.Climate = core.Some(cl, at)
	}
}

// shiftStates maps shift_state: the API has no engine status, and a car in gear drives.
// null is parked (seen on a car parked, asleep a moment before).
var shiftStates = map[string]core.EngineState{
	"D": core.EngineRunning, "R": core.EngineRunning, "N": core.EngineRunning,
	"P": core.EngineStopped,
}

func normalizeDrive(d *driveState, s *core.Snapshot) {
	at := millis(d.Timestamp)
	engine, ok := core.EngineStopped, true
	if d.ShiftState != nil {
		engine, ok = shiftStates[*d.ShiftState]
	}
	// An unknown gear does not cover the engine, which keeps its previous state.
	if ok {
		s.Covers |= core.FieldEngine
		s.Engine = core.Some(engine, at)
	}
	s.Covers |= core.FieldPosition
	if d.Latitude != nil && d.Longitude != nil {
		// The position is the latest fix's, older than the block's timestamp.
		fix := seconds(d.GPSAsOf)
		if fix.IsZero() {
			fix = at
		}
		s.Position = core.Some(core.Position{Lat: *d.Latitude, Lon: *d.Longitude}, fix)
	}
}

// families maps car_type to the families of the catalog.
var families = map[string]string{
	"models":     "Model S",
	"modelx":     "Model X",
	"model3":     "Model 3",
	"modely":     "Model Y",
	"cybertruck": "Cybertruck",
}

// model reads the model: the brand, the family from car_type (absent when unknown: the
// brand stands in for it), the model year from the VIN. The VIN's year is the one ISO
// 3779 gives, which may differ from Tesla's model year (a 2021 VIN on a car whose
// efficiency_package reads MY2020): the catalog's recognition does not rest on it alone.
func model(vin string, c *vehicleConfig, s *core.Snapshot) {
	s.Covers |= core.FieldModel
	s.Brand = core.Some(Brand, time.Time{})
	if c.CarType != nil {
		if f, ok := families[strings.ToLower(*c.CarType)]; ok {
			s.Family = core.Some(f, time.Time{})
		}
	}
	if c.TrimBadging != nil && *c.TrimBadging != "" {
		s.Trim = core.Some(strings.ToLower(*c.TrimBadging), time.Time{})
	}
	if y, ok := modelYear(vin); ok {
		s.ModelYear = core.Some(y, time.Time{})
	}
	// Every car_type the Owner API reads is battery electric.
	s.Powertrain = core.Some(core.Electric, time.Time{})
}

// modelYear reads the model year at the VIN's tenth position (ISO 3779, on a 30-year
// cycle), from 2010 to 2039: the Owner API reads the Model S onwards (2012).
func modelYear(vin string) (int, bool) {
	if len(vin) != 17 {
		return 0, false
	}
	const codes = "ABCDEFGHJKLMNPRSTVWXY123456789"
	i := strings.IndexByte(codes, vin[9])
	if i < 0 {
		return 0, false
	}
	return 2010 + i, true
}

// normalizeOpenings reads the locks, the doors and the windows. The driver's side is the
// left, or the right where the configuration tells a right-hand drive.
func normalizeOpenings(vs *vehicleState, cfg *vehicleConfig, s *core.Snapshot) {
	at := millis(vs.Timestamp)
	open := func(v *int) core.Value[core.Opening] {
		if v == nil {
			return core.Value[core.Opening]{}
		}
		if *v == 0 {
			return core.Some(core.Closed, at)
		}
		return core.Some(core.Open, at)
	}
	flag := func(b *bool) core.Value[bool] {
		if b == nil {
			return core.Value[bool]{}
		}
		return core.Some(*b, at)
	}
	// Without the configuration's rhd, the driver's side is unknown: the doors and windows
	// of a side are left absent rather than put on the left of a right-hand drive car.
	sides := func(driver, passenger *int) (left, right core.Value[core.Opening]) {
		switch {
		case cfg == nil || cfg.RHD == nil:
			return core.Value[core.Opening]{}, core.Value[core.Opening]{}
		case *cfg.RHD:
			return open(passenger), open(driver)
		}
		return open(driver), open(passenger)
	}
	s.Covers |= core.FieldDoors | core.FieldWindows
	d := core.Doors{
		Locked: flag(vs.Locked), Hood: open(vs.FrontTrunk), Tailgate: open(vs.RearTrunk), Sentry: flag(vs.Sentry),
	}
	d.FrontLeft, d.FrontRight = sides(vs.DriverFront, vs.PassengerFront)
	d.RearLeft, d.RearRight = sides(vs.DriverRear, vs.PassengerRear)
	if d != (core.Doors{}) {
		s.Doors = core.Some(d, at)
	}
	var w core.Windows
	w.FrontLeft, w.FrontRight = sides(vs.DriverFrontWindow, vs.PassengerFrontWindow)
	w.RearLeft, w.RearRight = sides(vs.DriverRearWindow, vs.PassengerRearWindow)
	if w != (core.Windows{}) {
		s.Windows = core.Some(w, at)
	}
}
