package core

import (
	"strconv"
	"time"
)

// Bounds is the interval in which an instant lies. Polling only brackets transitions:
// the vehicle started (or stopped) somewhere between the last reading that showed the
// old state (After) and the first that showed the new one (Before).
type Bounds struct {
	After, Before time.Time
}

// Import is what an event imported from another application keeps of it (ADR 0030): a
// summary the source cut, never derived. Its times are the source's own, exact: the
// bounds of the event are each a single instant.
type Import struct {
	Source   string // in the vocabulary of the snapshots' sources
	SourceID string // the event's ID at the source, unique per vehicle and source
	// ImportedAt is when the event was last imported: its DetectedAt.
	ImportedAt time.Time
	// The source's names of the places, empty when it gives none: a trip's start and
	// end, a charge's in StartAddress.
	StartAddress, EndAddress string
}

// Trip is a trip derived from snapshots: two points, never a track. Or one imported from
// another application (Import).
//
// An observed trip was seen driving: it started in Start and ended in End. A
// reconstructed trip was not seen at all (outage, stopped collector, exhausted quota):
// only the odometer revealed it, so it happened somewhere between Start.After and
// End.Before, and Start and End are that same interval.
type Trip struct {
	// DetectedAt is the time of the first reading that revealed the trip. It identifies
	// a derived trip for a given vehicle.
	DetectedAt    time.Time
	Reconstructed bool
	Start, End    Bounds
	// Sources are where the trip comes from, sorted: those of the readings it was
	// derived from, or its import's.
	Sources []string
	Import  Value[Import]
	// Completion is what trips imported over the same period tell of a derived trip
	// (ADR 0057): its exact times and its track. Set when the trip is read, never stored.
	Completion Value[Completion]

	StartOdometerKm, EndOdometerKm Value[float64]
	DistanceKm                     Value[float64]
	StartSoC, EndSoC               Value[float64]
	StartRangeKm, EndRangeKm       Value[float64]
	EnergyKWh                      Value[float64] // ΔSoC × Capacity
	// Capacity is the battery capacity EnergyKWh rests on: that of the readings as of the
	// first one showing the trip over (for a reconstructed trip, revealing it). A reading
	// that settles the trip later may be one an incremental derivation never replays.
	Capacity Value[Capacity]
	// Fuel is what the engine burned, for a vehicle with a tank (tripFuel).
	Fuel     Value[Fuel]
	From, To Value[Position]
	// OutsideTempC is the mean of the outside temperatures the responses fetched while
	// the trip ran tell (outsideTemp), else that of the latest fetched before it, in °C;
	// absent for a reconstructed trip.
	OutsideTempC Value[float64]

	// Vehicle's own trip figures at the end of the trip, for comparison: their exact
	// semantics are unknown, they are never used to derive anything.
	TripMeterKm            Value[float64]
	ConsumptionKWhPer100km Value[float64]
}

// Dated is the instant that dates an event, a trip or a charge: its Start.Before, the
// first at which it had certainly started. An observed event's is the first reading
// that saw it under way, a reconstructed one's the reading that revealed it (by then it
// had certainly happened), an imported one's its exact start. Its Start.After only says
// it had not started yet: for a vehicle out of reach overnight, the evening before.
//
// An event counts in the interval that holds it (the statistics, the periods), and the
// lists are ordered by it. A trip's Completion does not move it.
func Dated(start Bounds) time.Time { return start.Before }

// Dated is the instant that dates the trip (the package's Dated).
func (t Trip) Dated() time.Time { return Dated(t.Start) }

// PowerSpan is the stretch of a charge's power integral that a battery capacity
// estimate rests on: the energy and the SoC change are read at the same readings.
type PowerSpan struct {
	StartSoC  float64       // %, at the span's first reading
	EndSoC    float64       // %, at its last integrated reading
	EnergyKWh float64       // integral of the charging power between the two
	MaxGap    time.Duration // widest interval between two consecutive of its readings
	Duration  time.Duration // from its first to its last integrated reading
}

// Charge is a charging session derived from snapshots, or imported (Import). A
// reconstructed charge was not seen charging: only a rise of the SoC revealed it.
type Charge struct {
	// DetectedAt is the time of the first reading that revealed the charge. It
	// identifies a derived charge for a given vehicle.
	DetectedAt    time.Time
	Reconstructed bool
	Start, End    Bounds
	Sources       []string // as a trip's
	Import        Value[Import]

	Type                        Value[ChargeType]
	StartSoC, EndSoC, TargetSoC Value[float64]
	// StartRangeKm and EndRangeKm are the range the vehicle displayed at the readings of
	// StartSoC and EndSoC, and EndUsableSoC the usable level of the latter's, when the
	// vehicle tells it: a Tesla's rated range, a fixed conversion of its usable level,
	// which the rated capacity estimate rests on.
	StartRangeKm, EndRangeKm Value[float64]
	EndUsableSoC             Value[float64]
	// Two estimates, kept apart: neither is a measurement.
	EnergySoCKWh   Value[float64] // ΔSoC × Capacity
	EnergyPowerKWh Value[float64] // integral of the charging power over the observed readings
	// EnergyMeasuredKWh is the energy the vehicle measured into its battery over the
	// charge, from its own counter (EnergyAddedKWh), when it has one.
	EnergyMeasuredKWh Value[float64]
	// EnergyGridKWh is the energy the vehicle's maker recorded as drawn from the grid over
	// the charge (a BMW's chargingHistory), losses included: the sum of the sessions
	// (ChargeSession) whose middle falls within [Start.After, End.Before], unknown when
	// one of them has no energy: a part would bill too little. The derivation
	// never sets it: the store reads it with the charge, the sessions coming a day later.
	EnergyGridKWh Value[float64]
	// ChargerWindowMatches means the first and last session boundaries agree
	// with the vehicle's start and end bounds, including any pauses between.
	ChargerWindowMatches bool
	// ChargerSoCMatches confirms that the battery estimate spans the same
	// change in state of charge as the maker's first and last sessions.
	ChargerSoCMatches bool
	Measurement       MeasurementMatch // external observation, resolved on read only
	// Span is the stretch of that integral a battery capacity estimate rests on. Absent
	// when no two of the charge's power readings follow each other below MaxSpanSoC: a
	// reconstructed charge, or a vehicle that reports no charging power.
	Span Value[PowerSpan]
	// OdometerKm is the odometer known at the reading that ends the charge, taken as
	// Capacity is, never from a later reading.
	OdometerKm Value[float64]
	// Capacity is the battery capacity EnergySoCKWh rests on: that of the readings as of
	// the one that gave EndSoC or ended the charge.
	Capacity Value[Capacity]
	Position Value[Position]
	// MaxCurrentA is the highest current the vehicle measured over the charge, and Phases
	// the AC phases it drew on at the last reading with a current: a 3-phase charge from a
	// 1-phase one. Absent for a vehicle that does not tell them (Volvo), and a reconstructed
	// or imported charge.
	MaxCurrentA Value[float64]
	Phases      Value[int]
	// OutsideTempC is the mean of the outside temperatures the responses fetched while
	// the charge ran tell (outsideTemp), in °C: the vehicle's own, which in a garage is
	// not the weather. Absent for a reconstructed or imported charge, and one of a
	// vehicle that tells none.
	OutsideTempC Value[float64]

	// An imported charge's own figures: its average power, and what the source says it
	// cost.
	AveragePowerKW Value[float64]
	PaidCost       Value[Amount]

	// PlaceMark is the place the user set the charge at by hand, which PlaceOf takes over
	// its position. The derivation never sets it: the store reads it with the charge.
	PlaceMark Value[PlaceMark]
}

// Dated is the instant that dates the charge (the package's Dated).
func (c Charge) Dated() time.Time { return Dated(c.Start) }

// ChargeSession is a charging session the vehicle's maker recorded, which Runsten reads
// beside its readings (a BMW's chargingHistory): its own start and end, the energy it
// drew from the grid, and what else it tells. A charge Runsten derived takes the
// energies of the sessions whose middle falls within its window (Charge.EnergyGridKWh).
type ChargeSession struct {
	Start, End       time.Time
	EnergyGridKWh    Value[float64]
	StartSoC, EndSoC Value[float64]
	Position         Value[Position]
	OdometerKm       Value[float64]
}

// Imported is the session as a charge imported from source (ADR 0030) at at, for a
// session no derived charge can hold, Runsten not reading the vehicle then: its exact
// times, identified by its start in Unix seconds, and its energy from the state of
// charge rests on capacity, as a derived charge's.
func (s ChargeSession) Imported(source string, capacity Value[Capacity], at time.Time) Charge {
	c := Charge{
		DetectedAt: at.UTC(),
		Start:      Bounds{After: s.Start.UTC(), Before: s.Start.UTC()},
		End:        Bounds{After: s.End.UTC(), Before: s.End.UTC()},
		Sources:    []string{source},
		Import: Some(Import{
			Source: source, SourceID: strconv.FormatInt(s.Start.Unix(), 10), ImportedAt: at.UTC(),
		}, at),
		StartSoC: s.StartSoC, EndSoC: s.EndSoC, EnergyGridKWh: s.EnergyGridKWh, ChargerWindowMatches: true, ChargerSoCMatches: s.StartSoC.OK && s.EndSoC.OK,
		Position: s.Position, OdometerKm: s.OdometerKm,
	}
	if e := energy(s.EndSoC, s.StartSoC, capacity); e.OK {
		c.EnergySoCKWh, c.Capacity = e, capacity
	}
	return c
}

// SoftwareVersion is a version of the vehicle's software, from when it was first read.
type SoftwareVersion struct {
	// DetectedAt is the time of the first reading of the version: it identifies the
	// version for a given vehicle, as an event's detection time.
	DetectedAt time.Time
	Version    string
	// Installed bounds when the vehicle took it: after the last reading of the previous
	// version, before its first one. After is zero for the first version Runsten read,
	// installed at any time before.
	Installed Bounds
	// InstallStarted bounds when the vehicle started installing it: after the last
	// reading without an installation in progress, before the first reading of one. Zero
	// when no reading saw it installing (the vehicle asleep or out of reach, or a source
	// that does not tell it). The installation ended within Installed: the vehicle tells
	// the previous version until it restarts on the new one.
	InstallStarted Bounds
}

// Amount is a sum of money in minor units of an ISO 4217 currency, which may be one
// Runsten does not accept.
type Amount struct {
	Currency string
	Minor    int64
}
