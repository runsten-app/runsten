package api

import (
	"time"

	"runsten/internal/core"
)

type measurementJSON struct {
	InstallationName string    `json:"installation_name" doc:"Driver-provided name, empty for an unregistered source."`
	Source           string    `json:"source"`
	Instance         string    `json:"instance"`
	Key              string    `json:"key"`
	Charger          string    `json:"charger"`
	Start            time.Time `json:"started_at"`
	End              time.Time `json:"ended_at"`
	Resolution       float64   `json:"resolution_kwh"`
	Coverage         string    `json:"coverage" enum:"complete,partial,unknown"`
	Method           string    `json:"method" enum:"session,counter_delta,manual"`
}

type chargeEnergyJSON struct {
	Supply      null[supplyJSON]         `json:"supply" doc:"Physical attribution of the selected charger session, null when unreported."`
	Options     []measurementOptionJSON  `json:"measurements" nullable:"false" doc:"Overlapping charger readings. Only selectable readings can be chosen."`
	Reason      string                   `json:"measurement_reason" enum:"none,matched,duplicate,ambiguous,conflict,incomplete,unavailable,confirmation,chosen" doc:"External session decision. Conflicting splits can retain an agreed external total without selecting a source."`
	Measurement null[measurementJSON]    `json:"measurement" doc:"Origin and precision of the selected external charger total, otherwise null."`
	Battery     null[batteryGainJSON]    `json:"battery" doc:"Selected battery gain, or null without a usable value. The vehicle counter takes priority, then power or an imported figure for a small rise in state of charge, otherwise the change in state of charge times capacity."`
	Charger     null[chargerEnergyJSON]  `json:"charger" doc:"Energy delivered at the charger including losses. This does not identify the energy bought from the grid. Null without a measurement."`
	Losses      null[chargingLossesJSON] `json:"losses" doc:"Charger energy less battery gain, or null for missing or incompatible windows, non-positive delivered energy or an inconsistent gain."`
}

type batteryGainJSON struct {
	KWh       float64 `json:"kwh"`
	Source    string  `json:"source" enum:"counter,soc,power,import" doc:"Vehicle energy counter, change in state of charge, integrated charging power or an imported application's figure."`
	Estimated bool    `json:"estimated" doc:"Only the vehicle's battery counter establishes a measured gain. An imported figure may describe a different boundary."`
}

type chargerEnergyJSON struct {
	KWh       float64 `json:"kwh" minimum:"0"`
	Source    string  `json:"source" enum:"manufacturer,external" doc:"The vehicle maker’s history or a complete external session."`
	Estimated bool    `json:"estimated"`
}

type chargingLossesJSON struct {
	KWh       float64 `json:"kwh" minimum:"0"`
	Pct       float64 `json:"pct" minimum:"0" maximum:"100" doc:"Percentage of charger energy."`
	Estimated bool    `json:"estimated" doc:"True when the battery gain is estimated."`
}

func chargeEnergyOf(e core.ChargeEnergy) chargeEnergyJSON {
	out := chargeEnergyJSON{Reason: e.Measurement.Reason}
	out.Options = make([]measurementOptionJSON, 0, len(e.Measurement.Options))
	for _, o := range e.Measurement.Options {
		out.Options = append(out.Options, optionOf(o))
	}
	if out.Reason == "" {
		out.Reason = "none"
	}
	source := "manufacturer"
	if e.Measurement.AgreedKWh.OK {
		source = "external"
	}
	if m := e.Measurement.Selected; m != nil {
		source = "external"
		out.Measurement = known(originOf(m))
	}
	estimated := e.BatterySource != "counter"
	if e.BatteryKWh.OK {
		out.Battery = known(batteryGainJSON{KWh: e.BatteryKWh.V, Source: e.BatterySource, Estimated: estimated})
	}
	if e.ChargerKWh.OK {
		out.Charger = known(chargerEnergyJSON{KWh: e.ChargerKWh.V, Source: source})
	}
	if e.LossesKWh.OK {
		out.Losses = known(chargingLossesJSON{KWh: e.LossesKWh.V, Pct: e.LossesPct.V, Estimated: estimated})
	}
	return out
}

func originOf(m *core.ChargingMeasurement) measurementJSON {
	return measurementJSON{InstallationName: m.InstallationName, Source: m.Source, Instance: m.Instance, Key: m.ExternalKey, Charger: m.Charger, Start: m.Start.UTC(), End: m.End.UTC(), Resolution: m.ResolutionKWh, Coverage: m.Coverage, Method: m.Method}
}
