package api

import "runsten/internal/core"

type chargeEnergyJSON struct {
	Battery null[batteryGainJSON]    `json:"battery" doc:"Selected battery gain, or null without a usable value. The vehicle counter takes priority, then power or an imported figure for a small rise in state of charge, otherwise the change in state of charge times capacity."`
	Charger null[chargerEnergyJSON]  `json:"charger" doc:"Energy delivered at the charger including losses. This does not identify the energy bought from the grid. Null without a measurement."`
	Losses  null[chargingLossesJSON] `json:"losses" doc:"Charger energy less battery gain, or null for missing or incompatible windows, non-positive delivered energy or an inconsistent gain."`
}

type batteryGainJSON struct {
	KWh       float64 `json:"kwh"`
	Source    string  `json:"source" enum:"counter,soc,power,import" doc:"Vehicle energy counter, change in state of charge, integrated charging power or an imported application's figure."`
	Estimated bool    `json:"estimated" doc:"Only the vehicle's battery counter establishes a measured gain. An imported figure may describe a different boundary."`
}

type chargerEnergyJSON struct {
	KWh       float64 `json:"kwh" minimum:"0"`
	Source    string  `json:"source" enum:"manufacturer" doc:"The vehicle maker's charging history, including sessions imported at connection."`
	Estimated bool    `json:"estimated"`
}

type chargingLossesJSON struct {
	KWh       float64 `json:"kwh" minimum:"0"`
	Pct       float64 `json:"pct" minimum:"0" maximum:"100" doc:"Percentage of charger energy."`
	Estimated bool    `json:"estimated" doc:"True when the battery gain is estimated."`
}

func chargeEnergyOf(e core.ChargeEnergy) chargeEnergyJSON {
	var out chargeEnergyJSON
	estimated := e.BatterySource != "counter"
	if e.BatteryKWh.OK {
		out.Battery = known(batteryGainJSON{KWh: e.BatteryKWh.V, Source: e.BatterySource, Estimated: estimated})
	}
	if e.ChargerKWh.OK {
		out.Charger = known(chargerEnergyJSON{KWh: e.ChargerKWh.V, Source: "manufacturer"})
	}
	if e.LossesKWh.OK {
		out.Losses = known(chargingLossesJSON{KWh: e.LossesKWh.V, Pct: e.LossesPct.V, Estimated: estimated})
	}
	return out
}
