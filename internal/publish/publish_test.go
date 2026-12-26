package publish

import (
	"slices"
	"testing"
	"time"

	"runsten/internal/core"
)

const vehicle = "0b7e6a52-3f1d-4c8e-9a51-1f2d3c4b5a69"

func broker(location bool) Broker {
	return Broker{AccountID: "5f0c9c1e-8a2b-4d3c-b1e0-7a6f5e4d3c2b", TopicPrefix: "runsten", PublishLocation: location}
}

// payloads maps the topics under the vehicle to their payloads, and checks that every
// message is retained.
func payloads(t *testing.T, msgs []Message) map[string]string {
	t.Helper()
	m := make(map[string]string, len(msgs))
	for _, msg := range msgs {
		if !msg.Retained {
			t.Errorf("%s is not retained", msg.Topic)
		}
		m[msg.Topic[len("runsten/vehicles/"+vehicle+"/"):]] = msg.Payload
	}
	return m
}

func TestState(t *testing.T) {
	t0 := time.Date(2026, 10, 4, 8, 0, 0, 0, time.UTC)
	full := core.Snapshot{
		Covers: core.FieldEngine | core.FieldSoC | core.FieldRange | core.FieldCharging | core.FieldConnection |
			core.FieldChargeType | core.FieldPower | core.FieldTargetSoC | core.FieldOdometer | core.FieldPosition |
			core.FieldScheduledStart | core.FieldClimate | core.FieldDoors | core.FieldWindows,
		Engine:         core.Some(core.EngineStopped, t0),
		SoC:            core.Some(80.0, t0),
		RangeKm:        core.Some(312.5, t0),
		Charging:       core.Some(core.ChargingActive, t0),
		Connection:     core.Some(core.Connected, t0),
		ChargeType:     core.Some(core.AC, t0),
		PowerW:         core.Some(11040.0, t0),
		ScheduledStart: core.Some(t0.Add(time.Hour), t0),
		TargetSoC:      core.Some(90.0, t0),
		OdometerKm:     core.Some(12345.0, t0),
		Position:       core.Some(core.Position{Lat: 59.3293, Lon: 18.0686}, t0),
		// A Tesla's, its preconditioning untold.
		OutsideTempC: core.Some(-3.5, t0),
		CabinTempC:   core.Some(19.0, t0),
		Climate: core.Some(core.Climate{
			On: core.Some(true, t0), BatteryHeater: core.Some(false, t0), SetpointC: core.Some(21.5, t0),
		}, t0),
		// Locked, the tailgate open and a window ajar, the others untold.
		Doors: core.Some(core.Doors{
			Locked: core.Some(true, t0), FrontLeft: core.Some(core.Closed, t0), Tailgate: core.Some(core.Open, t0),
			Sentry: core.Some(true, t0), AlarmTriggered: core.Some(true, t0),
		}, t0),
		Windows: core.Some(core.Windows{FrontLeft: core.Some(core.Ajar, t0)}, t0),
	}
	climate := map[string]string{
		"outside_temp_c": "-3.5", "cabin_temp_c": "19", "climate": "on", "preconditioning": "", "battery_heater": "off",
		"climate_setpoint_c": "21.5",
	}
	none := map[string]string{
		"outside_temp_c": "", "cabin_temp_c": "", "climate": "", "preconditioning": "", "battery_heater": "", "climate_setpoint_c": "",
	}
	with := func(m, more map[string]string) map[string]string {
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	untold := map[string]string{
		"locked": "", "door_front_left": "", "door_front_right": "", "door_rear_left": "", "door_rear_right": "",
		"hood": "", "tailgate": "", "tank_lid": "", "window_front_left": "", "window_front_right": "",
		"window_rear_left": "", "window_rear_right": "", "sunroof": "", "sentry": "", "alarm_triggered": "", "openings_read_at": "",
		// A Tesla's software, untold here: TestSoftware.
		"software_version": "", "software_update_status": "", "software_update_version": "",
		"software_update_download_pct": "", "software_update_install_pct": "", "software": "",
	}
	openings := func(readAt string) map[string]string {
		return with(with(map[string]string{}, untold), map[string]string{
			"locked": "locked", "door_front_left": "closed", "tailgate": "open", "window_front_left": "ajar",
			"sentry": "on", "alarm_triggered": "on", "openings_read_at": readAt,
		})
	}
	tests := []struct {
		name    string
		records []core.Record
		b       Broker
		want    map[string]string
	}{
		{
			name:    "every value known",
			records: []core.Record{{FetchedAt: t0, CheckedAt: t0.Add(5 * time.Minute), Snapshot: full}},
			b:       broker(true),
			want: with(map[string]string{
				"battery_level": "80", "range_km": "312.5", "charging_status": "charging", "plug": "connected",
				"charge_type": "AC", "charging_power_kw": "11.04", "target_soc": "90", "scheduled_start_at": "2026-10-04T09:00:00Z", "odometer_km": "12345",
				"engine": "stopped", "location": `{"latitude":59.3293,"longitude":18.0686}`,
				"read_at": "2026-10-04T08:05:00Z",
			}, with(climate, openings("2026-10-04T08:05:00Z"))),
		},
		{
			name:    "location not published: emptied",
			records: []core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: full}},
			b:       broker(false),
			want: with(map[string]string{
				"battery_level": "80", "range_km": "312.5", "charging_status": "charging", "plug": "connected",
				"charge_type": "AC", "charging_power_kw": "11.04", "target_soc": "90", "scheduled_start_at": "2026-10-04T09:00:00Z", "odometer_km": "12345",
				"engine": "stopped", "location": "", "read_at": "2026-10-04T08:00:00Z",
			}, with(climate, openings("2026-10-04T08:00:00Z"))),
		},
		{
			name: "unknown values are empty, never zero",
			records: []core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
				Covers: core.FieldSoC | core.FieldPower | core.FieldPosition, SoC: core.Some(0.0, t0),
			}}},
			b: broker(true),
			want: with(map[string]string{
				"battery_level": "0", "range_km": "", "charging_status": "", "plug": "", "charge_type": "",
				"charging_power_kw": "", "target_soc": "", "scheduled_start_at": "", "odometer_km": "", "engine": "", "location": "",
				"read_at": "2026-10-04T08:00:00Z",
			}, with(none, untold)),
		},
		{
			name: "nothing read",
			b:    broker(true),
			want: with(map[string]string{
				"battery_level": "", "range_km": "", "charging_status": "", "plug": "", "charge_type": "",
				"charging_power_kw": "", "target_soc": "", "scheduled_start_at": "", "odometer_km": "", "engine": "", "location": "", "read_at": "",
			}, with(none, untold)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := State(tt.b, vehicle, core.Latest(tt.records))
			got := payloads(t, msgs)
			if len(got) != len(msgs) || len(got) != len(tt.want) {
				t.Fatalf("%d messages, %d topics, want %d: %v", len(msgs), len(got), len(tt.want), got)
			}
			for topic, want := range tt.want {
				if p, ok := got[topic]; !ok || p != want {
					t.Errorf("%s = %q (%v), want %q", topic, p, ok, want)
				}
			}
		})
	}
}

// TestSoftware: the software's version and the update waiting for it, in plain text and
// as the JSON of Home Assistant's update entity.
func TestSoftware(t *testing.T) {
	t0 := time.Date(2026, 10, 4, 8, 0, 0, 0, time.UTC)
	keys := []string{
		"software_version", "software_update_status", "software_update_version",
		"software_update_download_pct", "software_update_install_pct", "software",
	}
	for _, tt := range []struct {
		name   string
		update core.Value[core.SoftwareUpdate]
		want   []string
	}{
		{"none waits", core.Value[core.SoftwareUpdate]{}, []string{
			"2025.32.3", "", "", "", "",
			`{"installed_version":"2025.32.3","latest_version":"2025.32.3","in_progress":false,"update_percentage":null}`,
		}},
		{"downloading", core.Some(core.SoftwareUpdate{
			Status: core.UpdateDownloading, Version: "2025.38.1", DownloadPct: core.Some(45.0, time.Time{}), InstallPct: core.Some(0.0, time.Time{}),
		}, t0), []string{
			"2025.32.3", "downloading", "2025.38.1", "45", "0",
			`{"installed_version":"2025.32.3","latest_version":"2025.38.1","in_progress":false,"update_percentage":null}`,
		}},
		{"installing", core.Some(core.SoftwareUpdate{
			Status: core.UpdateInstalling, Version: "2025.38.1", DownloadPct: core.Some(100.0, time.Time{}), InstallPct: core.Some(12.5, time.Time{}),
		}, t0), []string{
			"2025.32.3", "installing", "2025.38.1", "100", "12.5",
			`{"installed_version":"2025.32.3","latest_version":"2025.38.1","in_progress":true,"update_percentage":12.5}`,
		}},
		{"its version untold", core.Some(core.SoftwareUpdate{Status: core.UpdateUnknown}, t0), []string{
			"2025.32.3", "unknown", "", "", "",
			`{"installed_version":"2025.32.3","latest_version":null,"in_progress":false,"update_percentage":null}`,
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			n := core.Snapshot{Covers: core.FieldSoftware | core.FieldSoftwareUpdate, Software: core.Some("2025.32.3", t0), SoftwareUpdate: tt.update}
			got := payloads(t, State(broker(true), vehicle, core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: n}})))
			for i, k := range keys {
				if got[k] != tt.want[i] {
					t.Errorf("%s = %q, want %q", k, got[k], tt.want[i])
				}
			}
		})
	}
}

// TestStateOrder: the topics come in the contract's order, under the prefix.
func TestStateOrder(t *testing.T) {
	b := broker(true)
	b.TopicPrefix = "home/cars"
	var topics []string
	for _, m := range State(b, vehicle, core.Latest(nil)) {
		topics = append(topics, m.Topic)
	}
	base := "home/cars/vehicles/" + vehicle + "/"
	want := []string{
		base + "battery_level", base + "range_km", base + "charging_status", base + "plug", base + "charge_type",
		base + "charging_power_kw", base + "target_soc", base + "scheduled_start_at", base + "odometer_km", base + "engine", base + "location",
		base + "read_at", base + "outside_temp_c", base + "cabin_temp_c", base + "climate", base + "preconditioning",
		base + "battery_heater", base + "climate_setpoint_c", base + "software_version", base + "software_update_status",
		base + "software_update_version", base + "software_update_download_pct", base + "software_update_install_pct",
		base + "software", base + "locked", base + "door_front_left", base + "door_front_right",
		base + "door_rear_left", base + "door_rear_right", base + "hood", base + "tailgate", base + "tank_lid",
		base + "window_front_left", base + "window_front_right", base + "window_rear_left", base + "window_rear_right",
		base + "sunroof", base + "sentry", base + "alarm_triggered", base + "openings_read_at",
	}
	if !slices.Equal(topics, want) {
		t.Errorf("topics = %v", topics)
	}
}

func TestAvailability(t *testing.T) {
	for _, tt := range []struct {
		online bool
		want   Message
	}{
		{true, Message{Topic: "runsten/status", Payload: "online", Retained: true}},
		{false, Message{Topic: "runsten/status", Payload: "offline", Retained: true}},
	} {
		if got := Availability("runsten", tt.online); got != tt.want {
			t.Errorf("Availability(%v) = %+v", tt.online, got)
		}
	}
}

func TestClientIdentifier(t *testing.T) {
	for _, tt := range []struct {
		b    Broker
		want string
	}{
		{Broker{AccountID: "5f0c9c1e-8a2b-4d3c-b1e0-7a6f5e4d3c2b"}, "runsten-5f0c9c1e8a2b4d3"},
		{Broker{AccountID: "5f0c9c1e-8a2b-4d3c-b1e0-7a6f5e4d3c2b", ClientID: "car-1"}, "car-1"},
	} {
		if got := tt.b.ClientIdentifier(); got != tt.want || len(got) > 23 {
			t.Errorf("ClientIdentifier(%+v) = %q, want %q", tt.b, got, tt.want)
		}
	}
}

// TestLeftOpen: left open once parked and open for LeftOpenAfter, by the readings;
// unknown for a vehicle that tells neither its doors nor its windows.
func TestLeftOpen(t *testing.T) {
	at := time.Date(2026, 10, 4, 8, 0, 0, 0, time.UTC)
	doors := core.Latest([]core.Record{{FetchedAt: at, CheckedAt: at, Snapshot: core.Snapshot{
		Covers: core.FieldDoors, Doors: core.Some(core.Doors{Locked: core.Some(false, at)}, at),
	}}})
	for _, tt := range []struct {
		name  string
		c     core.Current
		since time.Time
		want  core.Value[bool]
	}{
		{"neither doors nor windows told", core.Latest(nil), at.Add(-time.Hour), core.Value[bool]{}},
		{"not open", doors, time.Time{}, core.Value[bool]{V: false, OK: true}},
		{"open for less", doors, at.Add(-LeftOpenAfter + time.Second), core.Value[bool]{V: false, OK: true}},
		{"open for long enough", doors, at.Add(-LeftOpenAfter), core.Value[bool]{V: true, OK: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := LeftOpen(tt.c, tt.since, at)
			if got != tt.want {
				t.Errorf("LeftOpen = %+v, want %+v", got, tt.want)
			}
			want := map[bool]string{true: "on", false: "off"}[got.V]
			if !got.OK {
				want = ""
			}
			if m := LeftOpenState(broker(true), vehicle, got); m.Payload != want || !m.Retained || m.Topic != "runsten/vehicles/"+vehicle+"/left_open" {
				t.Errorf("message = %+v", m)
			}
		})
	}
	if got := Openings(doors.Snapshot); got != 1 || !got.Has("locked") || got.Has("tailgate") || got.Has("unknown") {
		t.Errorf("Openings = %v, want the lock alone", got)
	}
}

// TestAlertStates: the states of a low battery and of a night not charged, on or off, empty
// when unknown, on their own topics.
func TestAlertStates(t *testing.T) {
	for _, tt := range []struct {
		v    core.Value[bool]
		want string
	}{
		{core.Value[bool]{V: true, OK: true}, "on"},
		{core.Value[bool]{V: false, OK: true}, "off"},
		{core.Value[bool]{}, ""},
	} {
		b := broker(true)
		for topic, msg := range map[string]Message{
			"battery_low": BatteryLowState(b, vehicle, tt.v), "not_charged": NotChargedState(b, vehicle, tt.v),
		} {
			if msg.Payload != tt.want || !msg.Retained || msg.Topic != "runsten/vehicles/"+vehicle+"/"+topic {
				t.Errorf("%s of %+v = %+v", topic, tt.v, msg)
			}
		}
	}
}

func TestSoftwareBeforeFirstUpdateCheck(t *testing.T) {
	n := core.Snapshot{Covers: core.FieldSoftware, Software: core.Some("P3.1", time.Time{})}
	got := payloads(t, State(broker(true), vehicle, core.Current{Snapshot: n}))
	if got["software_version"] != "P3.1" || got["software"] != "" {
		t.Errorf("installed %q, firmware %q", got["software_version"], got["software"])
	}
}
