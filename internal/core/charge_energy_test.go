package core

import (
	"testing"
	"time"
)

func TestChargeEnergy(t *testing.T) {
	pr := Pricing{Params: DefaultCostParams()}
	c := Charge{
		StartSoC: known(30.), EndSoC: known(32.), EnergySoCKWh: known(8.), EnergyPowerKWh: known(7.),
		EnergyGridKWh: known(10.), ChargerWindowMatches: true, End: Bounds{Before: time.Unix(100, 0)},
	}
	check := func(source string, gain, losses float64) {
		t.Helper()
		e := pr.ChargeEnergy(c)
		if e.BatterySource != source || e.BatteryKWh != known(gain) || e.LossesKWh != known(losses) ||
			e.LossesPct != known(losses*10) || e.ChargerKWh != c.EnergyGridKWh {
			t.Errorf("%s: %+v", source, e)
		}
	}
	if e := pr.ChargeEnergy(c); e.LossesKWh.OK || e.LossesPct.OK || e.BatteryKWh != known(8.) || e.ChargerKWh != known(10.) {
		t.Errorf("unconfirmed battery window: %+v", e)
	}
	c.ChargerSoCMatches = true
	check("soc", 8, 2)
	c.ChargerSoCMatches = false
	pr.Params.MinSoCRise = 3
	check("power", 7, 3)
	c.Import = known(Import{})
	check("import", 7, 3)
	c.EnergyMeasuredKWh = known(10.)
	check("counter", 10, 0)
	for name, change := range map[string]func(*Charge){
		"missing battery": func(c *Charge) {
			c.EnergyMeasuredKWh, c.EnergyPowerKWh, c.EnergySoCKWh = Value[float64]{}, Value[float64]{}, Value[float64]{}
		},
		"missing charger": func(c *Charge) { c.EnergyGridKWh = Value[float64]{} },
		"zero delivered":  func(c *Charge) { c.EnergyGridKWh, c.EnergyMeasuredKWh = known(0.), known(0.) },
		"negative losses": func(c *Charge) { c.EnergyMeasuredKWh = known(11.) },
		"negative gain":   func(c *Charge) { c.EnergyMeasuredKWh = known(-1.) },
		"partial session": func(c *Charge) { c.ChargerWindowMatches = false },
		"empty window":    func(c *Charge) { c.End.Before = c.Start.After },
	} {
		ch := c
		change(&ch)
		e := pr.ChargeEnergy(ch)
		if e.LossesKWh.OK || e.LossesPct.OK || e.ChargerKWh != ch.EnergyGridKWh {
			t.Errorf("%s: %+v", name, e)
		}
	}
}
