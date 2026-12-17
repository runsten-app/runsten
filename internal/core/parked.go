package core

import "time"

// A car that uploads only while parked can keep the old distance even as
// charging starts. Match the separate feeds by the car's clock, never by
// the order in which the collector happened to read them.
type parkedReadings struct {
	km               Value[float64]
	previous, latest socReading      // two idle uploads at this distance
	plug             Value[Position] // active charge at the distance stamp
	unplug           Value[float64]  // disconnected at the same place
	plugRow          time.Time
}

func (d *detector) trackParked(p point) {
	if !d.p.VehicleTimestamps || p.confirm || !d.st.mayFreeze(FieldOdometer) {
		return
	}
	b, s := &d.parked, d.st.snap
	o := s.OdometerKm
	if !o.OK || o.At.IsZero() || o.At.After(p.at) {
		return
	}
	if b.km.V != o.V || !b.km.OK {
		*b = parkedReadings{km: o}
	}
	if !s.Charging.OK || s.Charging.At.After(p.at) {
		return
	}
	at := s.Charging.At
	if s.Charging.V == ChargingActive {
		// A second session can start without the car moving. Only a
		// newer active reading can supersede a confirmed disconnect.
		if b.unplug.OK {
			if !at.After(b.unplug.At) {
				return
			}
			b.plug, b.unplug, b.plugRow = Value[Position]{}, Value[float64]{}, time.Time{}
		}
		if at.Equal(o.At) && s.Position.OK && s.Position.At.Equal(at) {
			b.plug = s.Position
			b.plugRow = earliestSet(d.st.rowAt(FieldCharging), d.st.rowAt(FieldPosition))
		}
		return
	}
	if (s.Charging.V != ChargingIdle && s.Charging.V != ChargingDone) || !s.SoC.OK || !s.SoC.At.Equal(at) {
		return
	}
	if s.Charging.V == ChargingIdle && at.Equal(o.At) {
		row := earliestSet(d.st.rowAt(FieldOdometer), d.st.rowAt(FieldCharging), d.st.rowAt(FieldSoC))
		reading := socReading{soc: s.SoC, row: row}
		switch {
		case at.After(b.latest.soc.At):
			b.previous, b.latest = b.latest, reading
		case at.Before(b.latest.soc.At) && at.After(b.previous.soc.At):
			b.previous = reading
		}
	}
	if b.plug.OK && at.After(d.charged) && !b.unplug.OK &&
		s.Connection.OK && s.Connection.V == Disconnected && s.Connection.At.Equal(at) &&
		s.Position.OK && s.Position.At.Equal(at) && distanceM(b.plug.V, s.Position.V) <= stayedM {
		b.unplug = s.SoC
		d.idleRun.reset(s)
	}
}

// A drop at the old distance followed by a charge starting at that lower
// level dates the drive to the charger, even if the distance caught up late.
func (d *detector) driveToCharge() bool {
	b, c := d.parked, d.charge
	return c != nil && !c.c.Reconstructed && b.previous.soc.OK &&
		b.latest.soc == c.c.StartSoC && b.previous.soc.V-b.latest.soc.V >= d.p.MinChargeSoC &&
		b.latest.soc.At.Before(c.c.Start.Before) && !c.c.Start.Before.After(d.odoMark.snap.OdometerKm.At) &&
		d.st.snap.Charging.V == ChargingActive && d.st.snap.Charging.At.Equal(d.st.snap.OdometerKm.At)
}
