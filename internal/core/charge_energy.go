package core

// ChargeEnergy keeps the two sides of the charger separate. ChargerKWh includes
// losses and says nothing about the split between grid and local generation.
type ChargeEnergy struct {
	BatteryKWh, ChargerKWh Value[float64]
	BatterySource          string
	Measurement            MeasurementMatch
	LossesKWh, LossesPct   Value[float64]
}

// batteryGain selects the same battery-side value for prices and loss estimates.
// For imports the power column holds the application's figure, not our integral.
func (pr Pricing) batteryGain(c Charge) (Value[float64], string) {
	if c.EnergyMeasuredKWh.OK {
		return c.EnergyMeasuredKWh, "counter"
	}
	if rise := diff(c.EndSoC, c.StartSoC); rise.OK && rise.V < pr.Params.MinSoCRise && c.EnergyPowerKWh.OK {
		if c.Import.OK {
			return c.EnergyPowerKWh, "import"
		}
		return c.EnergyPowerKWh, "power"
	}
	return c.EnergySoCKWh, "soc"
}

// ChargeEnergy returns the figures even when they cannot safely be compared.
// A session's midpoint alone suffices for historical pricing, not for losses.
func (pr Pricing) ChargeEnergy(c Charge) ChargeEnergy {
	battery, source := pr.batteryGain(c)
	e := ChargeEnergy{BatteryKWh: battery, BatterySource: source, ChargerKWh: c.EnergyGridKWh}
	e.Measurement = c.Measurement
	comparable := c.ChargerWindowMatches
	if m := c.Measurement.Selected; m != nil {
		e.ChargerKWh = known(m.KWh)
		// Allow polling lag for attribution only. Comparing losses still
		// requires both boundaries to agree with the car.
		comparable = len(m.Periods) == 0 || m.covers(c)
	} else if c.Measurement.AgreedKWh.OK {
		e.ChargerKWh = c.Measurement.AgreedKWh
		comparable = true
		for _, o := range c.Measurement.Options {
			if len(o.Reading.Periods) > 0 && !o.Reading.covers(c) {
				comparable = false
			}
		}
	}
	if !battery.OK || !e.ChargerKWh.OK || !comparable || !c.End.Before.After(c.Start.After) {
		return e
	}
	// After an unseen drive the first reading may already be well into
	// charging. Comparing that partial gain with a full session inflates losses.
	if source == "soc" && !c.ChargerSoCMatches {
		return e
	}
	delivered := e.ChargerKWh.V
	if delivered > 0 && battery.V >= 0 && battery.V <= delivered {
		e.LossesKWh = known(delivered - battery.V)
		e.LossesPct = known(e.LossesKWh.V / delivered * 100)
	}
	return e
}
