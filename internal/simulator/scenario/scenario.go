// Package scenario reads a YAML scenario and evolves a virtual vehicle over
// simulated time.
package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"time"

	"runsten/internal/simulator/vehicle"

	"go.yaml.in/yaml/v3"
)

// Scenario describes a day (or more) in the life of a vehicle.
type Scenario struct {
	// Brand is the vehicle's maker, which says the API that serves it: volvo (the
	// default, the Volvo Cars API), polestar (the Polestar Data Portal's), tesla (the
	// Owner API), bmw or mini (BMW CarData), hyundai, kia or genesis (the Pleos
	// Vehicle Data API), skoda (the MyŠkoda Public API), renault, dacia or alpine (the
	// My Renault app's API, the model's code in the vehicle's trim), ford (FordConnect
	// Query).
	Brand string `yaml:"brand"`
	// Source is the API a Polestar is served on: empty, the Data Portal's; polestar_id,
	// the Polestar app's, read with the Polestar ID (polestaridapi). For brand polestar
	// only.
	Source  string           `yaml:"source"`
	VIN     string           `yaml:"vin"`
	Start   time.Time        `yaml:"start"`
	Vehicle VehicleConfig    `yaml:"vehicle"`
	Places  map[string]Place `yaml:"places"`
	Steps   []Step           `yaml:"steps"`
	API     API              `yaml:"api"`
	// MarketRefused: the API does not serve the vehicle's market. It is listed with the
	// account's vehicles, and every other endpoint refuses it (volvoapi).
	MarketRefused bool `yaml:"marketRefused"`
}

// API sets the simulated API's behavior for this scenario: limits, faults and token
// lifetimes. The simulator's environment variables take precedence. With several
// scenarios, only the first may have one (NewFleet).
type API struct {
	DailyQuota *int          `yaml:"dailyQuota"` // nil: default value
	PerMinute  *int          `yaml:"perMinute"`
	TokenTTL   time.Duration `yaml:"tokenTTL"` // tokens not issued by the simulator
	ErrorRate  float64       `yaml:"errorRate"`
	Latency    time.Duration `yaml:"latency"`
	Outages    []Outage      `yaml:"outages"`

	// Lifetimes of what the simulated Volvo ID issues; zero: default value.
	AccessTokenTTL  time.Duration `yaml:"accessTokenTTL"`
	RefreshTokenTTL time.Duration `yaml:"refreshTokenTTL"`
	GrantTTL        time.Duration `yaml:"grantTTL"`
}

// Outage makes the API unavailable for Duration, starting After the scenario start.
type Outage struct {
	After    time.Duration `yaml:"after"`
	Duration time.Duration `yaml:"duration"`
}

// VehicleConfig describes the vehicle and its initial state.
type VehicleConfig struct {
	Profile                string  `yaml:"profile"`
	Model                  string  `yaml:"model"`
	Trim                   string  `yaml:"trim"`
	ModelYear              int     `yaml:"modelYear"`
	BatteryKWh             float64 `yaml:"batteryKWh"`
	UsableKWh              float64 `yaml:"usableKWh"`
	FadePerYear            float64 `yaml:"fadePerYear"`
	ConsumptionKWhPer100km float64 `yaml:"consumptionKWhPer100km"`
	ChargingCurrentLimitA  float64 `yaml:"chargingCurrentLimitA"`
	// Powertrain is electric (the default) or plugin_hybrid: a Volvo whose engine holds
	// its empty battery at HoldSoC (default 2 %), and whose drives may charge it. Its
	// tank holds TankL litres (default 60), FuelL of them at the start (default none).
	Powertrain string  `yaml:"powertrain"`
	HoldSoC    float64 `yaml:"holdSoc"`
	TankL      float64 `yaml:"tankL"`
	FuelL      float64 `yaml:"fuelL"`
	SoC        float64 `yaml:"soc"`
	TargetSoC  float64 `yaml:"targetSoc"`
	OdometerKm float64 `yaml:"odometerKm"`
	Place      string  `yaml:"place"`
}

// Place is a named location.
type Place struct {
	Lat float64 `yaml:"lat"`
	Lon float64 `yaml:"lon"`
}

// Step is a scenario step: exactly one of the fields is set.
type Step struct {
	Park   *Park   `yaml:"park"`
	Drive  *Drive  `yaml:"drive"`
	Charge *Charge `yaml:"charge"`
	Refuel *Refuel `yaml:"refuel"`
}

// Park keeps the vehicle parked for Duration. Unlocked leaves it unlocked, Open lists
// what it leaves open (vehicle.Openings), until its next drive; without either, it stays
// as the previous step left it, locked and closed after a drive. SoCLoss is the standby
// loss over the step, in points of SoC, lost evenly: the energy is uploaded within a
// simulated minute of each point crossed, a reading the vehicle would not send otherwise
// while parked.
type Park struct {
	Duration time.Duration `yaml:"duration"`
	Unlocked bool          `yaml:"unlocked"`
	Open     []string      `yaml:"open"`
	SoCLoss  float64       `yaml:"socLoss"`
}

// Drive moves the vehicle to To, over DistanceKm, in Duration. A plug-in hybrid's engine
// may charge its battery meanwhile, EngineChargeKWhPer100km (a charge mode).
type Drive struct {
	To                      string        `yaml:"to"`
	DistanceKm              float64       `yaml:"distanceKm"`
	Duration                time.Duration `yaml:"duration"`
	EngineChargeKWhPer100km float64       `yaml:"engineChargeKWhPer100km"`
}

// Charge charges the vehicle in place up to UntilSoC.
type Charge struct {
	Type     string  `yaml:"type"` // AC or DC
	PowerKW  float64 `yaml:"powerKW"`
	UntilSoC float64 `yaml:"untilSoc"`
}

// Refuel fills a parked plug-in hybrid's tank with Litres, up to its capacity, the
// vehicle staying put for Duration.
type Refuel struct {
	Litres   float64       `yaml:"litres"`
	Duration time.Duration `yaml:"duration"`
}

// Powertrains of a scenario's vehicle.
const (
	PowertrainElectric     = "electric"
	PowertrainPlugInHybrid = "plugin_hybrid"
)

// defaultHoldSoC is the SoC a plug-in hybrid's engine holds its empty battery at, unless
// the scenario says: a V60 of 2027 held 2 to 3 %.
const defaultHoldSoC = 2

// defaultTankL is a plug-in hybrid's tank, unless the scenario says: a V60's.
const defaultTankL = 60

// tank returns the capacity of a plug-in hybrid's tank, none for another vehicle.
func (v VehicleConfig) tank() float64 {
	switch {
	case v.Powertrain != PowertrainPlugInHybrid:
		return 0
	case v.TankL == 0:
		return defaultTankL
	}
	return v.TankL
}

// Brands of a scenario.
const (
	BrandVolvo    = "volvo"
	BrandPolestar = "polestar"
	BrandTesla    = "tesla"
	BrandBMW      = "bmw"
	BrandMini     = "mini"
	// The three the Pleos Vehicle Data API reads, by their header value: hyundai and
	// genesis read a Hyundai's or a Genesis's, kia a Kia's.
	BrandHyundai = "hyundai"
	BrandKia     = "kia"
	BrandGenesis = "genesis"
	// BrandSkoda is read through the MyŠkoda Public API.
	BrandSkoda = "skoda"
	// The three the My Renault app's API reads, by the brand its vehicle details tell.
	BrandRenault = "renault"
	BrandDacia   = "dacia"
	BrandAlpine  = "alpine"
	// BrandFord is read through FordConnect Query.
	BrandFord = "ford"
)

// SourcePolestarID serves a Polestar on the Polestar app's API rather than the Data
// Portal's.
const SourcePolestarID = "polestar_id"

var vinPattern = regexp.MustCompile(`^[A-HJ-NPR-Z0-9]{17}$`)

// Parse reads and validates a YAML scenario. Unknown fields are rejected.
func Parse(data []byte) (*Scenario, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var s Scenario
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("reading scenario: %w", err)
	}
	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("invalid scenario: %w", err)
	}
	return &s, nil
}

// Validate checks that the scenario is consistent.
func (s *Scenario) Validate() error {
	var errs []error
	if s.Brand != "" && !slices.Contains([]string{
		BrandVolvo, BrandPolestar, BrandTesla, BrandBMW, BrandMini,
		BrandHyundai, BrandKia, BrandGenesis, BrandSkoda, BrandRenault, BrandDacia, BrandAlpine, BrandFord,
	}, s.Brand) {
		errs = append(errs, fmt.Errorf("brand %q: volvo, polestar, tesla, bmw, mini, hyundai, kia, genesis, skoda, renault, dacia, alpine or ford expected", s.Brand))
	}
	if s.Source != "" && (s.Source != SourcePolestarID || s.Brand != BrandPolestar) {
		errs = append(errs, fmt.Errorf("source %q: polestar_id, for brand polestar only", s.Source))
	}
	if s.Brand != "" && s.Brand != BrandVolvo && s.MarketRefused {
		errs = append(errs, fmt.Errorf("marketRefused: a Volvo API refusal, not for a %s", s.Brand))
	}
	switch s.Vehicle.Powertrain {
	case "", PowertrainElectric:
		if s.Vehicle.HoldSoC != 0 {
			errs = append(errs, errors.New("vehicle.holdSoc: a plug-in hybrid's"))
		}
		if s.Vehicle.TankL != 0 || s.Vehicle.FuelL != 0 {
			errs = append(errs, errors.New("vehicle.tankL and vehicle.fuelL: a plug-in hybrid's"))
		}
	case PowertrainPlugInHybrid:
		if s.Brand != "" && s.Brand != BrandVolvo {
			errs = append(errs, fmt.Errorf("vehicle.powertrain: no plug-in hybrid of %s simulated", s.Brand))
		}
		if v := s.Vehicle; !(v.TankL >= 0) || !(v.FuelL >= 0 && v.FuelL <= v.tank()) {
			errs = append(errs, errors.New("vehicle.tankL must be ≥ 0, and vehicle.fuelL between 0 and the tank's capacity"))
		}
	default:
		errs = append(errs, fmt.Errorf("vehicle.powertrain %q: electric or plugin_hybrid expected", s.Vehicle.Powertrain))
	}
	if !vinPattern.MatchString(s.VIN) {
		errs = append(errs, fmt.Errorf("vin %q: 17 characters, no I, O or Q", s.VIN))
	}
	if _, ok := vehicle.Profile(s.Vehicle.Profile); !ok {
		errs = append(errs, fmt.Errorf("unknown profile: %q", s.Vehicle.Profile))
	}
	if _, ok := s.Places[s.Vehicle.Place]; !ok {
		errs = append(errs, fmt.Errorf("unknown starting place: %q", s.Vehicle.Place))
	}
	if len(s.Steps) == 0 {
		errs = append(errs, errors.New("no steps"))
	}
	for i, st := range s.Steps {
		if err := s.validateStep(st); err != nil {
			errs = append(errs, fmt.Errorf("step %d: %w", i+1, err))
		}
	}
	errs = append(errs, s.API.validate())
	return errors.Join(errs...)
}

func (a API) validate() error {
	var errs []error
	for name, n := range map[string]*int{"api.dailyQuota": a.DailyQuota, "api.perMinute": a.PerMinute} {
		if n != nil && *n < 0 {
			errs = append(errs, fmt.Errorf("%s must be ≥ 0", name))
		}
	}
	if a.TokenTTL < 0 || a.Latency < 0 {
		errs = append(errs, errors.New("api.tokenTTL and api.latency must be ≥ 0"))
	}
	if a.AccessTokenTTL < 0 || a.RefreshTokenTTL < 0 || a.GrantTTL < 0 {
		errs = append(errs, errors.New("api.accessTokenTTL, api.refreshTokenTTL and api.grantTTL must be ≥ 0"))
	}
	if a.ErrorRate < 0 || a.ErrorRate > 1 {
		errs = append(errs, errors.New("api.errorRate must be in [0, 1]"))
	}
	for i, o := range a.Outages {
		if o.After < 0 || o.Duration <= 0 {
			errs = append(errs, fmt.Errorf("api.outages[%d]: after ≥ 0 and duration > 0 expected", i))
		}
	}
	return errors.Join(errs...)
}

func (s *Scenario) validateStep(st Step) error {
	n := 0
	for _, set := range []bool{st.Park != nil, st.Drive != nil, st.Charge != nil, st.Refuel != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return errors.New("a step must contain exactly one of park, drive, charge, refuel")
	}
	switch {
	case st.Park != nil:
		if st.Park.Duration <= 0 {
			return errors.New("park.duration must be > 0")
		}
		if math.IsNaN(st.Park.SoCLoss) || st.Park.SoCLoss < 0 || st.Park.SoCLoss > 100 {
			return errors.New("park.socLoss must be between 0 and 100")
		}
		for _, o := range st.Park.Open {
			if !slices.Contains(vehicle.Openings(), o) {
				return fmt.Errorf("park.open: unknown opening %q", o)
			}
		}
	case st.Drive != nil:
		if _, ok := s.Places[st.Drive.To]; !ok {
			return fmt.Errorf("drive.to: unknown place %q", st.Drive.To)
		}
		if st.Drive.DistanceKm <= 0 || st.Drive.Duration <= 0 {
			return errors.New("drive.distanceKm and drive.duration must be > 0")
		}
		if st.Drive.EngineChargeKWhPer100km < 0 || st.Drive.EngineChargeKWhPer100km > 0 && s.Vehicle.Powertrain != PowertrainPlugInHybrid {
			return errors.New("drive.engineChargeKWhPer100km: ≥ 0, and a plug-in hybrid's")
		}
	case st.Charge != nil:
		if _, err := chargeType(st.Charge.Type); err != nil {
			return err
		}
		if st.Charge.PowerKW <= 0 {
			return errors.New("charge.powerKW must be > 0")
		}
		if st.Charge.UntilSoC <= 0 || st.Charge.UntilSoC > 100 {
			return errors.New("charge.untilSoc must be in ]0, 100]")
		}
	case st.Refuel != nil:
		if s.Vehicle.Powertrain != PowertrainPlugInHybrid {
			return errors.New("refuel: a plug-in hybrid's")
		}
		// The level it is filled from depends on the drives: the rest is cut at the brim.
		if !(st.Refuel.Litres > 0 && st.Refuel.Litres <= s.Vehicle.tank()) {
			return errors.New("refuel.litres must be > 0 and within the tank's capacity")
		}
		if st.Refuel.Duration <= 0 {
			return errors.New("refuel.duration must be > 0")
		}
	}
	return nil
}

func chargeType(s string) (vehicle.ChargeType, error) {
	switch s {
	case "AC":
		return vehicle.AC, nil
	case "DC":
		return vehicle.DC, nil
	}
	return vehicle.NoCharge, fmt.Errorf("charge.type %q: AC or DC expected", s)
}

func (p Place) position() vehicle.Position { return vehicle.Position{Lat: p.Lat, Lon: p.Lon} }
