package core

import (
	"testing"
	"time"
)

func TestDeliveryPeriods(t *testing.T) {
	at := func(s string) time.Time {
		d, err := time.ParseDuration(s)
		if err != nil {
			t.Fatal(err)
		}
		return time.Unix(0, 0).Add(d)
	}
	charge := func(a, b, x, y string) Charge {
		c := fixture()
		c.Start = Bounds{After: at(a), Before: at(b)}
		c.End = Bounds{After: at(x), Before: at(y)}
		return c
	}
	period := func(a, b string, k float64) DeliveryPeriod { return DeliveryPeriod{at(a), at(b), k} }
	m := ChargingMeasurement{PlaceID: "home", Start: at("0s"), End: at("9h43m28s"), Coverage: "complete", KWh: 16.328, Periods: []DeliveryPeriod{
		period("1h13m24s", "1h39m42s", 1.618),
		period("2h11m7s", "2h55m48s", 3.702),
		period("2h57m21s", "4h17m18s", 7.047),
		period("4h18m47s", "5h19m39s", 3.961),
	}}
	check := func(c Charge, reason string, want float64, others ...Charge) *ChargingMeasurement {
		t.Helper()
		page := []Charge{c}
		MatchMeasurements(page, "car", []Place{flatPlace()}, []ChargingMeasurement{m}, func(yield func(string, Charge) bool) {
			yield("car", c)
			for _, other := range others {
				yield("car", other)
			}
		})
		got := page[0].Measurement
		page[0].EnergyMeasuredKWh = known(0.1)
		if got.Selected != nil && !got.Selected.covers(c) && (Pricing{}).ChargeEnergy(page[0]).LossesKWh.OK {
			t.Fatal("estimated losses across mismatched boundaries")
		}
		if got.Reason != reason || (got.Selected != nil) != (want > 0) || got.Selected != nil && got.Selected.KWh != want {
			t.Fatalf("want %s %v, got %+v %+v", reason, want, got, got.Selected)
		}
		return got.Selected
	}
	a := charge("1h10m2s", "1h19m1s", "5h17m2s", "5h17m36s")
	check(a, "matched", 16.328)
	check(a, "ambiguous", 0, a)
	m.Coverage = "partial"
	check(a, "incomplete", 0)
	m.Coverage = "complete"
	m.Periods[0].Start = a.Start.Before.Add(17 * time.Second)
	check(a, "matched", 16.328)
	m.Periods[3].End = a.End.Before.Add(25 * time.Minute)
	check(a, "incomplete", 0)
	// A slow meter can group the three bursts after the long pause.
	m.Periods = []DeliveryPeriod{
		period("1h13m24s", "1h39m42s", 1.618),
		period("2h11m7s", "5h19m39s", 14.710),
	}
	check(a, "matched", 16.328)
	check(a, "ambiguous", 0, charge("3h", "3h1m", "4h", "4h1m"))
	m.End = at("4h25m40s")
	m.KWh = 5.436
	m.Periods = []DeliveryPeriod{
		period("12s", "2m16s", 0.214),
		period("1h20m46s", "1h34m23s", 1.353),
		// The meter confirms the last 0.060 kWh at 3h08m31s, after power stopped.
		period("1h44m44s", "2h49m39s", 3.428),
		period("4h17m22s", "4h25m37s", 0.441),
	}
	first := charge("-21s", "30s", "1m39s", "2m13s")
	second := charge("1h14m39s", "1h24m38s", "2h49m39s", "2h50m49s")
	if !m.ValidPeriods() {
		t.Fatal("invalid split session")
	}
	used := make(map[time.Time]bool)
	for _, selected := range []*ChargingMeasurement{
		check(first, "matched", 0.214, second),
		check(second, "matched", 4.781, first),
	} {
		for _, p := range selected.Periods {
			used[p.Start] = true
		}
	}
	if rest := m.Unassigned(used); rest == nil || rest.KWh != 0.441 || !rest.Start.Equal(at("4h17m22s")) {
		t.Fatalf("unexpected unassigned energy: %+v", rest)
	}
	check(charge("10m", "11m", "20m", "21m"), "", 0)
}

func TestDeliverySupply(t *testing.T) {
	start := time.Unix(0, 0)
	end := start.Add(time.Hour)
	later := end.Add(time.Hour)
	m := ChargingMeasurement{
		Start: start, End: later, KWh: 5, Periods: []DeliveryPeriod{{start, end, 2}, {end, later, 3}},
		Supply: &Supply{Method: "reported", Valuation: &SourceValue{Currency: "EUR", Minor: 100}, Intervals: []SupplyInterval{
			{Start: start, End: end, Solar: 2}, {Start: end, End: later, Grid: 3},
		}},
	}
	rest := m.Unassigned(map[time.Time]bool{start: true})
	if rest.KWh != 3 || rest.Supply.Valuation != nil || rest.SupplyBalance().Grid != 3 || rest.SupplyBalance().Solar != 0 {
		t.Fatal(rest)
	}
	m.Supply.Intervals = []SupplyInterval{{Start: start, End: later, Grid: 3, Solar: 2}}
	if b := m.Unassigned(map[time.Time]bool{start: true}).SupplyBalance(); b.Unknown != 3 {
		t.Fatal(b)
	}
	if m.Unassigned(map[time.Time]bool{start: true, end: true}) != nil {
		t.Fatal("fully assigned")
	}
}

func TestDeliveryAgreement(t *testing.T) {
	c := fixture()
	c.EnergyMeasuredKWh = known(3.0)
	a := ChargingMeasurement{PlaceID: "home", Start: c.Start.Before, End: c.End.After, Coverage: "complete", KWh: 3.3}
	b := a
	b.KWh = 4.3
	b.End = c.End.Before.Add(time.Hour)
	b.Periods = []DeliveryPeriod{
		{a.Start, a.Start.Add(time.Hour), 1.1},
		{a.End.Add(-time.Hour), a.End, 2.2},
		{c.End.Before, b.End, 1},
	}
	match := func(ms ...ChargingMeasurement) Charge {
		page := []Charge{c}
		MatchMeasurements(page, "car", []Place{flatPlace()}, ms, func(yield func(string, Charge) bool) { yield("car", c) })
		return page[0]
	}
	if got := match(a, b).Measurement; got.Reason != "duplicate" {
		t.Fatal(got)
	}
	different := a
	different.KWh += 0.001
	if got := match(b, different).Measurement; got.Reason != "conflict" || got.Selected != nil || got.AgreedKWh.OK {
		t.Fatal(got)
	}
	a.Supply = &Supply{Method: "reported"}
	partial := b
	partial.Coverage = "partial"
	if e := (Pricing{}).ChargeEnergy(match(a, partial, b)); !e.Measurement.AgreedKWh.OK || !e.LossesKWh.OK {
		t.Fatal(e)
	}
	b.Periods[1].End = c.End.Before.Add(time.Minute)
	b.Periods[2].Start = b.Periods[1].End
	if e := (Pricing{}).ChargeEnergy(match(b, a)); !e.Measurement.AgreedKWh.OK || e.LossesKWh.OK {
		t.Fatal(e)
	}
}
