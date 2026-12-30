// Package volvoapi exposes simulated vehicles as the Volvo Cars API (Connected
// Vehicle v2, Energy v2, Location v1). The response shapes reproduce the real
// responses captured on the Volvo demo car.
package volvoapi

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"runsten/internal/platform/clock"
	"runsten/internal/simulator/vehicle"
)

// Source provides the uploaded state of a simulated vehicle.
type Source interface {
	VIN() string
	ReportAt(at time.Time) vehicle.Report
	MarketRefused() bool // the API does not serve the vehicle's market
}

// Handler serves the simulated API.
type Handler struct {
	vins []string          // in the order of the sources
	srcs map[string]Source // by VIN
	clk  clock.Clock
	mux  *http.ServeMux
}

// API names used for quota accounting.
const (
	apiConnectedVehicle = "connected-vehicle"
	apiEnergy           = "energy"
	apiLocation         = "location"
)

// NewHandler creates the simulated API for the vehicles srcs, with the simulated clock
// clk, the limits limits, the faults faults and the authorization server auth. They
// are the vehicles of one account: one Volvo ID, whose tokens reach them all, and one
// quota. Their VINs must be distinct (scenario.NewFleet checks it): NewHandler panics
// otherwise, as http.ServeMux does on a duplicate pattern.
func NewHandler(srcs []Source, clk clock.Clock, limits Limits, faults Faults, auth OAuth) *Handler {
	h := &Handler{srcs: make(map[string]Source, len(srcs)), clk: clk, mux: http.NewServeMux()}
	for _, src := range srcs {
		if _, dup := h.srcs[src.VIN()]; dup {
			panic("volvoapi: duplicate VIN " + src.VIN())
		}
		h.srcs[src.VIN()] = src
		h.vins = append(h.vins, src.VIN())
	}
	iss := newIssuer(clk, auth)
	lim := newLimiter(clk, limits, iss)

	cvRoutes := map[string]func(vehicle.Report) any{
		"fuel":          renderFuel,
		"odometer":      renderOdometer,
		"statistics":    renderStatistics,
		"engine-status": renderEngineStatus,
		"engine":        renderEngine,
		"doors":         renderDoors,
		"windows":       renderWindows,
		"tyres":         renderTyres,
		"brakes":        renderBrakes,
		"diagnostics":   renderDiagnostics,
		"warnings":      renderWarnings,
	}

	cvMux := http.NewServeMux()
	cvMux.HandleFunc("GET /connected-vehicle/v2/vehicles", h.vehicles)
	cvMux.Handle("GET /connected-vehicle/v2/vehicles/{vin}", h.withReport(renderDetails))
	for name, render := range cvRoutes {
		cvMux.Handle("GET /connected-vehicle/v2/vehicles/{vin}/"+name, h.withReport(func(_ string, r vehicle.Report) any {
			return render(r)
		}))
	}
	// Commands are out of scope (Runsten is a logger and only requests read scopes):
	// respond as for a token lacking the required scopes.
	cvMux.HandleFunc("/connected-vehicle/v2/vehicles/{vin}/commands", forbidden)
	cvMux.HandleFunc("/connected-vehicle/v2/vehicles/{vin}/commands/{command}", forbidden)
	cvMux.HandleFunc("GET /connected-vehicle/v2/vehicles/{vin}/command-accessibility", forbidden)
	cvMux.HandleFunc("/", notFound)

	energyMux := http.NewServeMux()
	energyMux.HandleFunc("GET /energy/v2/vehicles/{vin}/state", h.energyState)
	energyMux.HandleFunc("GET /energy/v2/vehicles/{vin}/capabilities", h.energyCapabilities)
	energyMux.HandleFunc("/", notFound)

	locationMux := http.NewServeMux()
	locationMux.HandleFunc("GET /location/v1/vehicles/{vin}/location", h.location)
	locationMux.HandleFunc("/", notFound)

	api := http.NewServeMux()
	api.Handle("/connected-vehicle/", lim.middleware(apiConnectedVehicle, cvMux))
	api.Handle("/energy/v2/", lim.middleware(apiEnergy, energyMux))
	api.HandleFunc("/energy/v1/", gone)
	api.Handle("/location/", lim.middleware(apiLocation, locationMux))
	api.HandleFunc("/", notFound)
	h.mux.Handle("/", faults.middleware(clk, api))
	// Volvo ID is a separate service (volvoid.eu.volvocars.com, auth.volvocars.com):
	// the API faults and limits do not apply to it (assumption).
	volvoID := iss.routes()
	h.mux.Handle("/as/", volvoID)
	h.mux.Handle(KeycloakRealm+"/", volvoID)
	return h
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// report returns the uploaded state of the vehicle of the path's VIN.
func (h *Handler) report(w http.ResponseWriter, r *http.Request) (vehicle.Report, bool) {
	src, ok := h.srcs[r.PathValue("vin")]
	if !ok {
		notFound(w, r) // real behavior for an unknown VIN: not observed
		return vehicle.Report{}, false
	}
	if src.MarketRefused() {
		marketRefused(w, r)
		return vehicle.Report{}, false
	}
	return src.ReportAt(h.clk.Now()), true
}

func (h *Handler) withReport(render func(vin string, r vehicle.Report) any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rep, ok := h.report(w, r); ok {
			writeJSON(w, http.StatusOK, map[string]any{"data": render(r.PathValue("vin"), rep)})
		}
	})
}

func (h *Handler) vehicles(w http.ResponseWriter, _ *http.Request) {
	data := make([]map[string]string, len(h.vins))
	for i, vin := range h.vins {
		data[i] = map[string]string{"vin": vin}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func renderDetails(vin string, r vehicle.Report) any {
	fuel := "ELECTRIC"
	// The specifications of a real EX30 of a single motor and of a V60 T6 (2026-10).
	specs := map[string]any{
		"driveType": "RWD", "enginePowerKw": 200.0, "grossWeightKg": 2210, "numberOfSeats": 5,
	}
	if r.Spec.PlugInHybrid {
		fuel = "PETROL/ELECTRIC" // as two real V60s
		specs = map[string]any{
			"driveType": "FWD", "enginePowerKw": 251.0, "grossWeightKg": 2550, "numberOfSeats": 5, "engineCapacityCc": 1969,
		}
	}
	// Registered in the September before its model year, as most are.
	specs["firstRegistrationDate"] = fmt.Sprintf("%04d-09-15T00:00:00", r.Spec.ModelYear-1)
	return map[string]any{
		"vin":                vin,
		"modelYear":          r.Spec.ModelYear,
		"gearbox":            "AUTOMATIC",
		"fuelType":           fuel,
		"externalColour":     "Vapour Grey",
		"batteryCapacityKWH": r.Spec.BatteryKWh,
		"specifications":     specs,
		// No picture: the real ones are on Volvo's CDN, which the simulator does not stand in for.
		"images":       map[string]string{"exteriorImageUrl": "", "internalImageUrl": ""},
		"descriptions": map[string]string{"model": r.Spec.Model, "steering": "LEFT", "upholstery": "R310"},
	}
}

func renderFuel(r vehicle.Report) any {
	amount := 0.0 // electric vehicle: real value unknown
	if r.Spec.PlugInHybrid {
		amount = round1(r.Status.FuelGaugeL)
	}
	return map[string]cvValue{
		"batteryChargeLevel": cv(r.EnergyAt, tsNano, "%", round1(r.Energy.SoC)),
		"fuelAmount":         cv(r.StatusAt, tsNano, "l", amount),
	}
}

func renderOdometer(r vehicle.Report) any {
	return map[string]cvValue{"odometer": cv(r.StatusAt, tsNano, "km", int(r.Status.OdometerKm))}
}

func renderStatistics(r vehicle.Report) any {
	s, at := r.Status, r.StatusAt
	avg := func(kwh, km float64) any {
		if km <= 0 {
			return nil
		}
		return math.Round(kwh/km*100*10000) / 10000
	}
	speed := func(km float64, d time.Duration) any {
		if d <= 0 {
			return nil
		}
		return int(math.Round(km / d.Hours()))
	}
	// Combustion fields are null on an electric vehicle (community feedback reports the
	// reverse: electric fields are null on a combustion car).
	var fuelAverage, fuelTripAverage, fuelRange any
	if r.Spec.PlugInHybrid {
		litres := func(l, km float64) any {
			if km <= 0 {
				return nil
			}
			return round1(l / km * 100)
		}
		fuelAverage = litres(s.TotalFuelL, s.TotalDistanceKm)
		fuelTripAverage = litres(s.LastTrip.FuelL, s.LastTrip.DistanceKm) // tripMeterAutomatic's
		fuelRange = int(vehicle.FuelRangeKm(s.FuelRangeL)/10) * 10        // in tens, as the real one
	}
	return map[string]cvValue{
		"averageEnergyConsumption":            cv(at, tsMillis, "kWh/100km", avg(s.TotalEnergyKWh, s.TotalDistanceKm)),
		"averageEnergyConsumptionAutomatic":   cv(at, tsMillis, "kWh/100km", avg(s.LastTrip.EnergyKWh, s.LastTrip.DistanceKm)),
		"averageEnergyConsumptionSinceCharge": cv(at, tsMillis, "kWh/100km", avg(s.EnergySinceChargeKWh, s.DistanceSinceChargeKm)),
		"averageFuelConsumption":              cv(at, tsMillis, "l/100km", fuelAverage),
		"averageFuelConsumptionAutomatic":     cv(at, tsMillis, "l/100km", fuelTripAverage),
		"averageSpeed":                        cv(at, tsMillis, "km/h", speed(s.TotalDistanceKm, s.TotalDriveTime)),
		"averageSpeedAutomatic":               cv(at, tsMillis, "km/h", speed(s.LastTrip.DistanceKm, s.LastTrip.Duration)),
		"distanceToEmptyBattery":              cv(at, tsMillis, "km", electricRange(r.Spec, at, s.SoC)),
		"distanceToEmptyTank":                 cv(at, tsMillis, "km", fuelRange),
		"tripMeterAutomatic":                  cv(at, tsMillis, "km", round1(s.LastTrip.DistanceKm)),
		"tripMeterManual":                     cv(at, tsMillis, "km", round1(s.TotalDistanceKm)),
	}
}

func renderEngineStatus(r vehicle.Report) any {
	status := "STOPPED"
	if r.Status.Driving {
		status = "RUNNING" // assumption: a driving electric vehicle is "RUNNING"
	}
	return map[string]cvValue{"engineStatus": cv(r.StatusAt, tsNano, "", status)}
}

func renderDoors(r vehicle.Report) any {
	lock := "UNLOCKED"
	if r.Status.Locked {
		lock = "LOCKED"
	}
	out := openings(r, map[string]string{
		"frontLeftDoor": "front_left_door", "frontRightDoor": "front_right_door", "rearLeftDoor": "rear_left_door",
		"rearRightDoor": "rear_right_door", "hood": "hood", "tailgate": "tailgate", "tankLid": "tank_lid",
	})
	out["centralLock"] = cv(r.StatusAt, tsNano, "", lock)
	return out
}

func renderWindows(r vehicle.Report) any {
	return openings(r, map[string]string{
		"frontLeftWindow": "front_left_window", "frontRightWindow": "front_right_window",
		"rearLeftWindow": "rear_left_window", "rearRightWindow": "rear_right_window", "sunroof": "sunroof",
	})
}

// openings renders each field OPEN or CLOSED, by the name of its opening in the vehicle's.
func openings(r vehicle.Report, names map[string]string) map[string]cvValue {
	out := make(map[string]cvValue, len(names))
	for field, name := range names {
		v := "CLOSED"
		if r.Status.IsOpen(name) {
			v = "OPEN"
		}
		out[field] = cv(r.StatusAt, tsNano, "", v)
	}
	return out
}

func renderTyres(r vehicle.Report) any {
	return noWarnings(r.StatusAt, "frontLeft", "frontRight", "rearLeft", "rearRight")
}

func renderBrakes(r vehicle.Report) any {
	return noWarnings(r.StatusAt, "brakeFluidLevelWarning")
}

func renderEngine(r vehicle.Report) any {
	return noWarnings(r.StatusAt, "engineCoolantLevelWarning", "oilLevelWarning")
}

func renderDiagnostics(r vehicle.Report) any {
	out := noWarnings(r.StatusAt, "serviceWarning", "serviceTrigger", "washerFluidLevelWarning")
	out["distanceToService"] = cv(r.StatusAt, tsNano, "km", 20000)
	out["engineHoursToService"] = cv(r.StatusAt, tsNano, "h", 1000)
	out["timeToService"] = cv(r.StatusAt, tsNano, "months", 12)
	return out
}

func renderWarnings(r vehicle.Report) any {
	return noWarnings(r.StatusAt,
		"brakeLightCenterWarning", "brakeLightLeftWarning", "brakeLightRightWarning",
		"daytimeRunningLightLeftWarning", "daytimeRunningLightRightWarning",
		"fogLightFrontWarning", "fogLightRearWarning", "hazardLightsWarning",
		"highBeamLeftWarning", "highBeamRightWarning", "lowBeamLeftWarning", "lowBeamRightWarning",
		"positionLightFrontLeftWarning", "positionLightFrontRightWarning",
		"positionLightRearLeftWarning", "positionLightRearRightWarning",
		"registrationPlateLightWarning", "reverseLightsWarning", "sideMarkLightsWarning",
		"turnIndicationFrontLeftWarning", "turnIndicationFrontRightWarning",
		"turnIndicationRearLeftWarning", "turnIndicationRearRightWarning")
}

// noWarnings renders each field without a warning.
func noWarnings(at time.Time, fields ...string) map[string]cvValue {
	out := make(map[string]cvValue, len(fields))
	for _, f := range fields {
		out[f] = cv(at, tsNano, "", "NO_WARNING")
	}
	return out
}

func (h *Handler) energyState(w http.ResponseWriter, r *http.Request) {
	rep, ok := h.report(w, r)
	if !ok {
		return
	}
	e, at, caps := rep.Energy, rep.EnergyAt, rep.Spec.Capabilities

	connection, power := "DISCONNECTED", "NO_POWER_AVAILABLE" // assumed enum values
	if e.PluggedIn {
		connection = "CONNECTED"
	}
	if e.Charging == vehicle.Charging {
		power = "PROVIDING_POWER"
	}
	minutes := 0
	if e.Charging == vehicle.Charging && e.ChargingPowerW > 0 {
		// Over the usable capacity, which the SoC runs over (only batteryCapacityKWH
		// reports the nominal one).
		kwh := (e.TargetSoC - e.SoC) / 100 * rep.Spec.UsableKWhAt(at)
		minutes = int(math.Ceil(kwh / (e.ChargingPowerW / 1000) * 60))
	}

	state := map[string]energyValue{
		"batteryChargeLevel":      energyOK(at, "percentage", int(e.SoC)),
		"electricRange":           energyOK(at, "km", electricRange(rep.Spec, at, e.SoC)),
		"chargerConnectionStatus": energyOK(at, "", connection),
		"chargingStatus":          energyOK(at, "", chargingStatus(e.Charging)),
		"chargingType":            energyOK(at, "", chargeType(e.ChargeType)),
		"chargerPowerStatus":      energyOK(at, "", power),
		"estimatedChargingTimeToTargetBatteryChargeLevel": energyOK(at, "minutes", minutes),
		"targetBatteryChargeLevel":                        energyOK(at, "percentage", int(e.TargetSoC)),
		"chargingCurrentLimit":                            optional(caps.ChargingCurrentLimit, energyOK(at, "ampere", int(rep.Spec.ChargingCurrentLimitA))),
		"chargingPower":                                   optional(caps.ChargingPower.While(e.Charging == vehicle.Charging), energyOK(at, "watts", int(e.ChargingPowerW))),
		"batteryHealth":                                   optional(caps.BatteryHealth, energyOK(at, "percentage", round1(rep.Spec.HealthPctAt(at)))),
	}
	writeJSON(w, http.StatusOK, state)
}

func (h *Handler) energyCapabilities(w http.ResponseWriter, r *http.Request) {
	rep, ok := h.report(w, r)
	if !ok {
		return
	}
	caps := rep.Spec.Capabilities
	supported := func(ok bool) map[string]bool { return map[string]bool{"isSupported": ok} }
	state := map[string]any{"isSupported": true}
	for _, f := range []string{
		"batteryChargeLevel", "electricRange", "chargerConnectionStatus",
		"chargingSystemStatus", "chargingType", "chargerPowerStatus",
		"estimatedChargingTimeToTargetBatteryChargeLevel", "targetBatteryChargeLevel",
	} {
		state[f] = supported(true)
	}
	state["chargingCurrentLimit"] = supported(caps.ChargingCurrentLimit == vehicle.Supported)
	state["chargingPower"] = supported(caps.ChargingPower.While(true) == vehicle.Supported)
	writeJSON(w, http.StatusOK, map[string]any{"getEnergyState": state})
}

func (h *Handler) location(w http.ResponseWriter, r *http.Request) {
	rep, ok := h.report(w, r)
	if !ok {
		return
	}
	p := rep.Location
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"type": "Feature",
			"geometry": map[string]any{
				"type":        "Point",
				"coordinates": []float64{p.Lon, p.Lat, 0.0},
			},
			"properties": map[string]string{
				"timestamp": rep.LocationAt.UTC().Format(tsNano),
				"heading":   strconv.Itoa(int(math.Round(p.Heading)) % 360), // string, like the real API
			},
		},
		"operationId": operationID(),
		"status":      http.StatusOK,
	})
}

func optional(a vehicle.Availability, ok energyValue) energyValue {
	switch a {
	case vehicle.Unsupported:
		return energyErr("PROPERTY_NOT_SUPPORTED", "Property is not supported for this vehicle")
	case vehicle.NotFound:
		return energyErr("PROPERTY_NOT_FOUND", "No valid value could be found for the requested resource")
	default:
		return ok
	}
}

// electricRange is the range the vehicle forecasts at the SoC's instant: over the
// usable capacity, which the SoC runs over.
func electricRange(s vehicle.Spec, at time.Time, soc float64) int {
	return int(soc / 100 * s.UsableKWhAt(at) / s.ConsumptionKWhPer100km * 100)
}

func chargingStatus(c vehicle.ChargingStatus) string {
	switch c {
	case vehicle.Charging:
		return "CHARGING"
	case vehicle.Done:
		return "DONE"
	default:
		return "IDLE"
	}
}

func chargeType(t vehicle.ChargeType) string {
	switch t {
	case vehicle.AC:
		return "AC"
	case vehicle.DC:
		return "DC"
	default:
		return "NONE"
	}
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeStatusError(w, http.StatusNotFound, "Resource not found")
}

// marketRefused answers for a vehicle whose market the API does not serve, as observed
// on the real API (2026-10): the Energy API says so, every other endpoint, the details
// included, answers a plain "NOT_FOUND". Only the messages were seen, not the bodies:
// their formats are assumed (the Energy API's error, the Connected Vehicle API's).
func marketRefused(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/energy/") {
		writeEnergyError(w, http.StatusNotFound, "NOT_FOUND", "Vehicle does not belong to allowed markets")
		return
	}
	writeCVError(w, http.StatusNotFound, "NOT_FOUND", "Vehicle not found")
}

func forbidden(w http.ResponseWriter, _ *http.Request) {
	writeCVError(w, http.StatusForbidden, "FORBIDDEN", "Access Denied")
}

func gone(w http.ResponseWriter, _ *http.Request) {
	writeCVError(w, http.StatusGone, "GONE", "Version 1 is removed. See https://developer.volvocars.com/apis/energy/v2/overview/")
}
