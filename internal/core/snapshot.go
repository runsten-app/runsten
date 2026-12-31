// Package core is the vendor-neutral domain: normalized snapshots, and the trips and
// charges derived from them.
//
// Vendor formats never reach this package: an adapter (internal/volvo today, Polestar
// later) converts its responses into Snapshot values, in km, kWh, W and %, with UTC
// timestamps.
package core

import (
	"math/bits"
	"time"
)

// Value is an optional reading. An absent value (OK false) is never a zero: the vendor
// did not report it, reported it as null, or as unsupported.
type Value[T any] struct {
	V  T
	At time.Time // vehicle-side timestamp of the reading, UTC; zero if unknown
	OK bool
}

// Some returns a present value read by the vehicle at at.
func Some[T any](v T, at time.Time) Value[T] { return Value[T]{V: v, At: at.UTC(), OK: true} }

// Position is a WGS 84 position, in degrees.
type Position struct {
	Lat, Lon float64
}

// EngineState tells whether the vehicle reports itself as running.
type EngineState string

// Engine states.
const (
	EngineRunning EngineState = "running"
	EngineStopped EngineState = "stopped"
)

// ChargingStatus is the state of the charging system.
type ChargingStatus string

// Charging statuses.
const (
	ChargingIdle        ChargingStatus = "idle"
	ChargingActive      ChargingStatus = "charging"
	ChargingDone        ChargingStatus = "done"
	ChargingScheduled   ChargingStatus = "scheduled"
	ChargingDischarging ChargingStatus = "discharging"
	ChargingError       ChargingStatus = "error"
)

// Connection is the state of the charging cable.
type Connection string

// Cable states.
const (
	Connected       Connection = "connected"
	Disconnected    Connection = "disconnected"
	ConnectionFault Connection = "fault"
)

// ChargeType is the current type of a charge.
type ChargeType string

// Charge types.
const (
	AC ChargeType = "AC"
	DC ChargeType = "DC"
	// NoCharge is a vehicle's own word that no charge runs: a reading of the current
	// state, never a charge's type.
	NoCharge ChargeType = "none"
)

// SleepState is whether the vehicle is awake, for a source that lets it fall asleep and
// tells it without waking it (Tesla).
type SleepState string

// Sleep states.
const (
	Awake  SleepState = "awake"
	Asleep SleepState = "asleep"
	// Offline is a vehicle out of reach: asleep, or without a network, the source cannot
	// tell.
	Offline SleepState = "offline"
)

// Powertrain is what moves the vehicle.
type Powertrain string

// Powertrains.
const (
	// Electric runs on its battery alone.
	Electric Powertrain = "electric"
	// PlugInHybrid has a battery charged on a plug and an engine, which may also move the
	// SoC while driving (charge sustain, a charge mode).
	PlugInHybrid Powertrain = "plugin_hybrid"
	// OtherPowertrain is a combustion car, or a fuel the source names that Runsten does
	// not know.
	OtherPowertrain Powertrain = "other"
)

// FuelKind is what the engine of a vehicle burns.
type FuelKind string

// Kinds of fuel.
const (
	Petrol FuelKind = "petrol"
	Diesel FuelKind = "diesel"
)

// Field identifies a value of Snapshot.
type Field uint32

// Snapshot fields, in processing order for readings taken at the same time: the engine
// and energy states first, as the collector reads them first in a pass.
const (
	FieldEngine Field = 1 << iota
	// FieldSoC covers SoC and UsableSoC: a source that tells the usable level tells it
	// with the SoC, in the same block.
	FieldSoC
	FieldRange
	FieldCharging
	FieldConnection
	FieldChargeType
	FieldPower
	FieldTargetSoC
	FieldOdometer
	FieldPosition
	FieldTripMeter
	FieldConsumption
	FieldCapacity
	// FieldModel covers Brand, Family, ModelYear, Trim, Powertrain and FuelKind: what identifies
	// the model, always reported together, by the same response as the capacity.
	FieldModel
	// FieldSleep covers Sleep: no other value depends on it.
	FieldSleep
	FieldEnergyAdded
	// FieldChargeDetails covers CurrentA, VoltageV, Phases, TimeLeft, CurrentLimitA and
	// Charger: what a source tells of a charge beyond its power, in the same block.
	FieldChargeDetails
	// FieldSoftware covers the installed version.
	FieldSoftware
	// FieldClimate covers OutsideTempC, CabinTempC and Climate, told in the same block.
	FieldClimate
	// FieldDoors covers Doors: the doors, the hood, the tailgate, the tank lid and the
	// locks, which every source tells together.
	FieldDoors
	// FieldWindows covers Windows: a Volvo tells them apart from the doors.
	FieldWindows
	// FieldSheet covers Sheet: what the vehicle is, told by the details' response.
	FieldSheet
	// FieldStateOfHealth covers StateOfHealth: the maker's own figure, which a source
	// tells with its energy state or apart from it.
	FieldStateOfHealth
	// FieldSoftwareUpdate is separate because a pending update can be read independently.
	FieldSoftwareUpdate
	// FieldScheduledStart covers a source that reports the next scheduled charge.
	FieldScheduledStart
	// FieldFuel covers FuelL: a source may tell the tank's level apart from the rest.
	FieldFuel
	// FieldFuelUse covers FuelRangeKm and ConsumptionLPer100km, told with the trip meter.
	FieldFuelUse

	fieldCount = iota
)

// index returns the position of the lowest field of f.
func (f Field) index() int { return bits.TrailingZeros32(uint32(f)) }

// Snapshot is a normalized reading of some of the vehicle's values. Covers lists the
// fields the reading reports on: a covered field that is absent replaces the previous
// value, an uncovered field leaves it unchanged.
type Snapshot struct {
	Covers Field

	Engine  Value[EngineState]
	SoC     Value[float64] // %
	RangeKm Value[float64]
	// UsableSoC is the part of the battery the vehicle can draw on now, in % of it (Tesla's
	// usable_battery_level): below SoC when the cold locks some away.
	UsableSoC   Value[float64]
	Charging    Value[ChargingStatus]
	Connection  Value[Connection]
	ChargeType  Value[ChargeType]
	PowerW      Value[float64] // charging power
	TargetSoC   Value[float64] // %
	OdometerKm  Value[float64]
	Position    Value[Position]
	TripMeterKm Value[float64] // vehicle trip meter, stored for comparison only
	// ConsumptionKWhPer100km is the vehicle's average consumption for its trip meter,
	// stored for comparison only.
	ConsumptionKWhPer100km Value[float64]
	// FuelL is what the tank holds, in litres, as its gauge tells it: it wavers by a litre or
	// two. FuelRangeKm is how far the vehicle expects to go on it.
	FuelL, FuelRangeKm Value[float64]
	// ConsumptionLPer100km is the vehicle's average fuel consumption for its trip meter:
	// times the meter, the fuel burned since the meter started from zero.
	ConsumptionLPer100km Value[float64]
	CapacityKWh          Value[float64] // battery capacity
	// StateOfHealthPct is the battery's state of health as the maker reports it, in % of
	// its capacity when new (Volvo's batteryHealth): the maker's own figure, whose method
	// Runsten does not know, kept apart from its capacity estimates.
	StateOfHealthPct Value[float64]
	// EnergyAddedKWh is the energy the vehicle counts into its battery since its charging
	// session began (Tesla's charge_energy_added): it holds after the charge, and starts
	// again from zero with the next session.
	EnergyAddedKWh Value[float64]

	// CurrentA and VoltageV are the charge's current and voltage, as the vehicle measures
	// them: an AC charge's on the grid's side for a Tesla; Phases the AC phases it draws
	// on. CurrentLimitA is the current the owner let the vehicle draw, on AC.
	CurrentA      Value[float64]
	VoltageV      Value[float64]
	Phases        Value[int]
	CurrentLimitA Value[float64]
	// TimeLeft is how long the vehicle expects the charge to run, and to what.
	TimeLeft       Value[TimeLeft]
	ScheduledStart Value[time.Time]
	// Charger is the charging station and the cable, as the vehicle names them (Tesla).
	Charger Value[Charger]

	// Brand is the maker (volvo, polestar), when the source tells it; Family the model as
	// the vendor names it (XC40, EX30), without its powertrain or battery.
	Brand     Value[string]
	Family    Value[string]
	ModelYear Value[int]
	// Trim is the vendor's badge of the powertrain and battery, when it tells one (Tesla's
	// trim_badging: 74d, p74d, 50).
	Trim Value[string]
	// Powertrain tells whether the vehicle runs on its battery alone, is a plug-in hybrid,
	// or neither.
	Powertrain Value[Powertrain]
	// FuelKind is what the engine burns, for a vehicle that has one and tells it.
	FuelKind Value[FuelKind]

	// Sleep is whether the vehicle is awake, asleep or out of reach.
	Sleep Value[SleepState]

	// Software is the version of the vehicle's software (Tesla's car_version, without
	// its build hash), and SoftwareUpdate the update waiting for it: absent when none is.
	Software       Value[string]
	SoftwareUpdate Value[SoftwareUpdate]
	// SoftwareCompleted is an explicit completion report, separate from a pending update.
	SoftwareCompleted Value[string]

	// OutsideTempC is the temperature the vehicle measures outside, CabinTempC inside, in
	// °C; Climate what heats or cools it.
	OutsideTempC Value[float64]
	CabinTempC   Value[float64]
	Climate      Value[Climate]

	// Doors and Windows are what of the vehicle is open, and whether it is locked; absent
	// when the source tells none of it.
	Doors   Value[Doors]
	Windows Value[Windows]
	// Sheet is what the vehicle is beyond its model: its colour, its specifications, its
	// picture, the name its owner gave it; absent when the source tells none of it.
	Sheet Value[Sheet]
}

// ChargeEnd is what a charge's time left runs to.
type ChargeEnd string

// Charge ends.
const (
	ToFull   ChargeEnd = "full"
	ToTarget ChargeEnd = "target"
)

// TimeLeft is how long a charge has to run, as the vehicle estimates it.
type TimeLeft struct {
	Duration time.Duration
	// To is what the vehicle says the charge runs to: full, or its target.
	To ChargeEnd
}

// Charger is what a vehicle tells of the station and the cable of a charge, as it names
// them; each empty when it does not tell it.
type Charger struct {
	// Brand and Type are the fast charger's (DC).
	Brand, Type string
	Cable       string
}

// Climate is what of the vehicle's climate runs. Each is absent when the source does not
// tell it.
type Climate struct {
	// On is the cabin's climate running, by hand, from the app or on a schedule.
	On Value[bool]
	// Preconditioning is the vehicle heating or cooling its cabin and battery before a
	// departure.
	Preconditioning Value[bool]
	// BatteryHeater is the battery being heated.
	BatteryHeater Value[bool]
	// SetpointC is the cabin temperature the climate is set to, in °C, whether it runs or
	// not: with the cabin's, it tells whether a climate running heats or cools.
	SetpointC Value[float64]
}

// Opening is whether a door, a window or a lid is open.
type Opening string

// Openings.
const (
	Closed Opening = "closed"
	// Ajar is a door not fully shut, or a window left open a crack.
	Ajar Opening = "ajar"
	Open Opening = "open"
)

// Doors is what a source tells of the doors and the locks. Each is absent when it does
// not tell it.
type Doors struct {
	// Locked is the central lock.
	Locked                                     Value[bool]
	FrontLeft, FrontRight, RearLeft, RearRight Value[Opening]
	// Hood is the front lid, a front trunk's on an electric car; Tailgate the rear one.
	Hood, Tailgate Value[Opening]
	// TankLid is the fuel filler's lid.
	TankLid Value[Opening]
	// Sentry is the vehicle watching its surroundings with its cameras while parked
	// (Tesla's Sentry Mode).
	Sentry Value[bool]
	// AlarmTriggered is the vehicle's alarm going off (the Polestar's). Not going off
	// (idle) says nothing of whether the alarm is armed or disarmed: the source does not
	// tell it.
	AlarmTriggered Value[bool]
}

// Windows is what a source tells of the windows. Each is absent when it does not tell it.
type Windows struct {
	FrontLeft, FrontRight, RearLeft, RearRight Value[Opening]
	Sunroof                                    Value[Opening]
}

// Gearbox is the vehicle's transmission.
type Gearbox string

// Gearboxes.
const (
	Automatic Gearbox = "automatic"
	Manual    Gearbox = "manual"
)

// Drive is which wheels the motors or the engine drive.
type Drive string

// Drives.
const (
	FrontWheelDrive Drive = "fwd"
	RearWheelDrive  Drive = "rwd"
	AllWheelDrive   Drive = "awd"
)

// Steering is the side of the steering wheel.
type Steering string

// Steering sides.
const (
	LeftHand  Steering = "left"
	RightHand Steering = "right"
)

// Sheet is what a source tells of the vehicle itself, values that hardly ever change. A
// zero value is one it does not tell.
type Sheet struct {
	// Name is the one the owner gave the vehicle in its vendor's app (Tesla's).
	Name string
	// Colour is the exterior's, RoofColour the roof's when it differs, Wheels the rims',
	// Upholstery the seats'; as the vendor names them, often a code.
	Colour, RoofColour, Wheels, Upholstery string
	Gearbox                                Gearbox
	Drive                                  Drive
	Steering                               Steering
	// PowerKW is the maximum power of the motors, or of the engine and motors.
	PowerKW float64
	// EngineCC is the combustion engine's displacement, in cm³.
	EngineCC int
	// GrossWeightKg is the maximum the vehicle may weigh, loaded.
	GrossWeightKg int
	Seats         int
	// ThirdRow is a third row of seats; Performance a performance package.
	ThirdRow, Performance bool
	// FirstRegistration is the day of the first registration, YYYY-MM-DD.
	FirstRegistration string
	// Picture is the URL of the vendor's picture of the vehicle, from the outside.
	Picture string
}

// UpdateStatus is where an update of the vehicle's software stands.
type UpdateStatus string

// Update statuses.
const (
	UpdateAvailable   UpdateStatus = "available"
	UpdateScheduled   UpdateStatus = "scheduled"
	UpdateDownloading UpdateStatus = "downloading"
	// UpdateWaitingWiFi is an update the vehicle downloads only over Wi-Fi, waiting for
	// one.
	UpdateWaitingWiFi UpdateStatus = "waiting_wifi"
	UpdateInstalling  UpdateStatus = "installing"
	// UpdateUnknown is an update whose status the source tells in a word Runsten does not
	// know: one waits all the same.
	UpdateUnknown UpdateStatus = "unknown"
)

// SoftwareUpdate is an update waiting for the vehicle's software.
type SoftwareUpdate struct {
	Status UpdateStatus
	// Version is the version it installs; empty when the source does not tell it.
	Version string
	// DownloadPct and InstallPct are its progress, in %.
	DownloadPct, InstallPct Value[float64]
	// Duration is how long the vehicle expects its installation to take.
	Duration Value[time.Duration]
	// ScheduledAt is when the owner set it to install.
	ScheduledAt Value[time.Time]
}

// HasSoftwareStatus requires a successful update check as well as an installed
// version. A missing check cannot confirm that the installed version is current.
func (s Snapshot) HasSoftwareStatus() bool {
	return s.Software.OK && s.Covers&FieldSoftwareUpdate != 0
}

// BatteryElectric is whether the vehicle is known to run on its battery alone.
func (s Snapshot) BatteryElectric() bool { return s.Powertrain.OK && s.Powertrain.V == Electric }

// PlugInHybrid is whether the vehicle is known to be a plug-in hybrid.
func (s Snapshot) PlugInHybrid() bool { return s.Powertrain.OK && s.Powertrain.V == PlugInHybrid }

// merge copies the fields covered by o.
func (s *Snapshot) merge(o Snapshot) {
	s.Covers |= o.Covers
	c := o.Covers
	set := func(f Field) bool { return c&f != 0 }
	if set(FieldEngine) {
		s.Engine = o.Engine
	}
	if set(FieldSoC) {
		s.SoC, s.UsableSoC = o.SoC, o.UsableSoC
	}
	if set(FieldRange) {
		s.RangeKm = o.RangeKm
	}
	if set(FieldCharging) {
		s.Charging = o.Charging
	}
	if set(FieldConnection) {
		s.Connection = o.Connection
	}
	if set(FieldChargeType) {
		s.ChargeType = o.ChargeType
	}
	if set(FieldPower) {
		s.PowerW = o.PowerW
	}
	if set(FieldTargetSoC) {
		s.TargetSoC = o.TargetSoC
	}
	if set(FieldOdometer) {
		s.OdometerKm = o.OdometerKm
	}
	if set(FieldPosition) {
		s.Position = o.Position
	}
	if set(FieldTripMeter) {
		s.TripMeterKm = o.TripMeterKm
	}
	if set(FieldConsumption) {
		s.ConsumptionKWhPer100km = o.ConsumptionKWhPer100km
	}
	if set(FieldCapacity) {
		s.CapacityKWh = o.CapacityKWh
	}
	if set(FieldStateOfHealth) {
		s.StateOfHealthPct = o.StateOfHealthPct
	}
	if set(FieldModel) {
		s.Brand, s.Family, s.ModelYear, s.Trim = o.Brand, o.Family, o.ModelYear, o.Trim
		s.Powertrain, s.FuelKind = o.Powertrain, o.FuelKind
	}
	if set(FieldSleep) {
		s.Sleep = o.Sleep
	}
	if set(FieldEnergyAdded) {
		s.EnergyAddedKWh = o.EnergyAddedKWh
	}
	if set(FieldScheduledStart) {
		s.ScheduledStart = o.ScheduledStart
	}
	if set(FieldChargeDetails) {
		s.CurrentA, s.VoltageV, s.Phases, s.CurrentLimitA = o.CurrentA, o.VoltageV, o.Phases, o.CurrentLimitA
		s.TimeLeft, s.Charger = o.TimeLeft, o.Charger
	}
	if set(FieldSoftware) {
		s.Software = o.Software
	}
	if set(FieldSoftwareUpdate) {
		s.SoftwareUpdate = o.SoftwareUpdate
		s.SoftwareCompleted = o.SoftwareCompleted
	}
	if set(FieldClimate) {
		s.OutsideTempC, s.CabinTempC, s.Climate = o.OutsideTempC, o.CabinTempC, o.Climate
	}
	if set(FieldDoors) {
		s.Doors = o.Doors
	}
	if set(FieldWindows) {
		s.Windows = o.Windows
	}
	if set(FieldSheet) {
		s.Sheet = o.Sheet
	}
	if set(FieldFuel) {
		s.FuelL = o.FuelL
	}
	if set(FieldFuelUse) {
		s.FuelRangeKm, s.ConsumptionLPer100km = o.FuelRangeKm, o.ConsumptionLPer100km
	}
}

// Kind is a kind of stored response: the source of the readings (the Volvo Cars API, an
// app, an import) and one of its endpoints. Each source names its own endpoints.
type Kind struct {
	Source, Endpoint string
}

// Record is a stored snapshot. Its values were read at FetchedAt and were read again,
// unchanged, at CheckedAt (the last identical response). Nothing is known in between:
// failed calls do not interrupt a run of identical responses.
type Record struct {
	Source    string // the source of the readings, as in Kind
	FetchedAt time.Time
	CheckedAt time.Time
	Snapshot  Snapshot
	// MayFreeze: its source may keep returning the vehicle's last send while the vehicle
	// drives without sending (it sends as it parks or charges). Read again unchanged, the
	// response tells the source unchanged, not the vehicle: its values held at FetchedAt,
	// not up to CheckedAt. The source declares it, as its normalizer reads the record.
	MayFreeze bool
}
