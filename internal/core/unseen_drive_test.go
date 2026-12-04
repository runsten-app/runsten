package core

import "testing"

// A vehicle that reports nothing while it drives is seen first well into a fast charge:
// the reading before it, from before the drive, is not the charge's start.
func TestChargeSeenAfterUnseenDrive(t *testing.T) {
	tests := []struct {
		name    string
		records []Record
		trips   int
	}{
		{
			name: "SoC lower, odometer further",
			records: []Record{
				rec(0, 0, capacity(64)),
				rec(0, 0, odo(1000)),
				rec(0, 120, nrg(77, ChargingIdle)),
				rec(130, 130, odo(1143)),
				rec(131, 135, charging(50, 50000, DC)),
				rec(136, 140, charging(67, 50000, DC)),
				rec(150, 150, nrg(76, ChargingDone)),
			},
			trips: 1,
		},
		{
			name: "SoC lower, no odometer",
			records: []Record{
				rec(0, 0, capacity(64)),
				rec(0, 120, nrg(77, ChargingIdle)),
				rec(131, 135, charging(50, 50000, DC)),
				rec(136, 140, charging(67, 50000, DC)),
				rec(150, 150, nrg(76, ChargingDone)),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := derived(t, tt.records, Cursor{}, DefaultParams(), nil)
			if len(res.Charges) != 1 {
				t.Fatalf("charges %+v", res.Charges)
			}
			c := res.Charges[0]
			if c.StartSoC != val(50) || c.EndSoC != val(76) {
				t.Errorf("charge from %+v to %+v, want 50 to 76", c.StartSoC, c.EndSoC)
			}
			if !c.EnergySoCKWh.OK || c.EnergySoCKWh.V <= 0 {
				t.Errorf("energy %+v, want positive", c.EnergySoCKWh)
			}
			if len(res.Trips) != tt.trips {
				t.Errorf("trips %+v, want %d", res.Trips, tt.trips)
			}
		})
	}
}
