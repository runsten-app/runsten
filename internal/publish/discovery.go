package publish

import (
	"encoding/json"
	"strconv"
	"time"

	"runsten/internal/core"
)

// Home Assistant's MQTT discovery: one retained configuration per entity, under
// <discovery prefix>/<component>/runsten_<vehicle id>/<object>/config, which creates
// the entity, grouped in a device per vehicle, and reads the topics of State. An empty
// configuration removes the entity.
//
// Home Assistant's MQTT integration (checked against 2026.9) ignores an empty payload,
// or refuses it with a warning, and takes "None" for unknown: the templates turn the
// empty payload of an unknown value into "None", so that the entity says unknown rather
// than keeping the previous value. A device tracker keeps its position on attributes
// without one, and drops it on null coordinates (with a warning in its log).

// Model is what a vehicle is taken to be, for its device: the variant in effect from
// the catalog, else the family the vendor reports. Empty fields are unknown.
type Model struct {
	// Name is the one its owner gave the vehicle in its vendor's app (Tesla's): it names
	// the device alone.
	Name    string
	Variant string // the variant's name
	Family  string
	Brand   string // as written: Volvo, Polestar
	Year    int    // model year; 0: unknown
	// Climate: the vehicle tells its temperatures and climate (a Tesla); their entities
	// are configured only then.
	Climate bool
	// ScheduledStart stays true between schedules for a source that reports them.
	ScheduledStart bool
	// Software: the vehicle tells its software's version (a Tesla); its update entity is
	// configured only then.
	Software bool
	// Openings are the topics of the lock, the doors, the windows, Sentry Mode and the alarm the
	// vehicle tells (Openings): each one's entity is configured only then, and the
	// warning of a vehicle left open with any of them.
	Openings OpeningSet
}

// idDigits of a vehicle's ID tell it apart where nothing else does.
const idDigits = 6

// Labels names the vehicles of an account, by ID, as the web interface does, but never
// by their VIN: the name its owner gave it, else the variant or the family, with the
// model year; before the details
// are read, Volvo and the first characters of its ID. Two that read alike end with the
// first characters of their ID.
func Labels(models map[string]Model) map[string]string {
	labels := make(map[string]string, len(models))
	count := map[string]int{}
	for id, m := range models {
		l := label(id, m)
		labels[id] = l
		count[l]++
	}
	for id, l := range labels {
		if count[l] > 1 {
			labels[id] = l + " · " + short(id)
		}
	}
	return labels
}

func label(id string, m Model) string {
	if m.Name != "" {
		return m.Name
	}
	name := m.name()
	if name == "" {
		return "Volvo " + short(id)
	}
	if m.Year > 0 {
		return name + " · " + strconv.Itoa(m.Year)
	}
	return name
}

func (m Model) name() string {
	if m.Variant != "" {
		return m.Variant
	}
	return m.Family
}

func short(id string) string { return id[:min(idDigits, len(id))] }

// entity is an entity of a vehicle's device.
type entity struct {
	component string // sensor, binary_sensor, device_tracker, update
	object    string
	name      string
	topic     string // the State topic it reads
	config    config
	// credential: an entity of the credential the vehicle is read with, configured only
	// for a vehicle read with one.
	credential bool
	// climate: an entity of the climate, configured only for a vehicle that tells it
	// (Model.Climate).
	climate        bool
	scheduledStart bool
	// software: the entity of the software, configured only for a vehicle that tells it
	// (Model.Software).
	software bool
	// opening: the topic of the lock, the door, the window, Sentry Mode or the alarm the entity
	// reads, configured only for a vehicle that tells it (Model.Openings); openings: an
	// entity of all of them, configured for a vehicle that tells any.
	opening  string
	openings bool
}

// unknown is a value template that takes an empty payload for unknown.
const unknown = "{{ value if value != '' else 'None' }}"

// onOff is a value template of a binary sensor on a text value: on, off, or unknown for
// any other (a cable fault, an error).
func onOff(on, off string) string {
	return "{{ 'ON' if value == '" + on + "' else ('OFF' if value == '" + off + "' else 'None') }}"
}

// problemTemplate is a problem while the credential is not valid: unknown only when its
// state is.
const problemTemplate = "{{ 'OFF' if value == '" + CredentialValid + "' else ('ON' if value != '' else 'None') }}"

// chargingTemplate tells whether the vehicle charges, from its charging status: unknown
// only when the status is.
const chargingTemplate = "{{ 'ON' if value == 'charging' else ('OFF' if value != '' else 'None') }}"

func entities() []entity {
	sensor := func(object, name, topic, deviceClass, unit, stateClass string) entity {
		return entity{component: "sensor", object: object, name: name, topic: topic, config: config{
			DeviceClass: deviceClass, Unit: unit, StateClass: stateClass, ValueTemplate: unknown,
		}}
	}
	enum := func(object, name, topic string, options ...string) entity {
		return entity{component: "sensor", object: object, name: name, topic: topic, config: config{
			DeviceClass: "enum", Options: options, ValueTemplate: unknown,
		}}
	}
	binary := func(object, name, topic, deviceClass, template string) entity {
		return entity{component: "binary_sensor", object: object, name: name, topic: topic, config: config{
			DeviceClass: deviceClass, ValueTemplate: template, PayloadOn: "ON", PayloadOff: "OFF",
		}}
	}
	pressure := func(object, name string, w core.Wheel) entity {
		return sensor(object, name, "tyre_pressure_"+string(w)+"_kpa", "pressure", "kPa", "measurement")
	}
	// A problem is on for any word but ok: the tyres' low, very_low, high or fault.
	problem := func(object, name, topic string) entity {
		return binary(object, name, topic, "problem", "{{ 'None' if value == '' else ('OFF' if value == 'ok' else 'ON') }}")
	}
	scheduled := sensor("scheduled_start_at", "Scheduled charge start", "scheduled_start_at", "timestamp", "", "")
	scheduled.scheduledStart = true
	readAt := sensor("read_at", "Last read", "read_at", "timestamp", "", "")
	readAt.config.EntityCategory = "diagnostic"
	credential := binary("credential", "Credential", "credential_status", "problem", problemTemplate)
	credential.credential = true
	expiresAt := sensor("credential_expires_at", "Credential expiry", "credential_expires_at", "timestamp", "", "")
	expiresAt.config.EntityCategory, expiresAt.credential = "diagnostic", true
	climate := func(e entity) entity {
		e.climate = true
		return e
	}
	leftOpen := binary("left_open", "Left open", "left_open", "problem", onOff(On, Off))
	leftOpen.openings = true
	// The alerts' states, as the notifications of the same names tell them.
	batteryLow := binary("battery_low", "Battery low", "battery_low", "battery", onOff(On, Off))
	notCharged := binary("not_charged", "Not charged", "not_charged", "problem", onOff(On, Off))
	openingsReadAt := sensor("openings_read_at", "Doors last read", "openings_read_at", "timestamp", "", "")
	openingsReadAt.config.EntityCategory, openingsReadAt.openings = "diagnostic", true
	es := []entity{
		sensor("battery_level", "Battery", "battery_level", "battery", "%", "measurement"),
		sensor("range", "Range", "range_km", "distance", "km", "measurement"),
		enum("charging_status", "Charging status", "charging_status", values(
			core.ChargingIdle, core.ChargingActive, core.ChargingDone, core.ChargingScheduled,
			core.ChargingDischarging, core.ChargingError)...),
		enum("charge_type", "Charge type", "charge_type", values(core.AC, core.DC, core.NoCharge)...),
		sensor("charging_power", "Charging power", "charging_power_kw", "power", "kW", "measurement"),
		sensor("target_soc", "Charge limit", "target_soc", "", "%", ""),
		scheduled,
		sensor("odometer", "Odometer", "odometer_km", "distance", "km", "total_increasing"),
		readAt,
		binary("plug", "Plug", "plug", "plug", onOff(string(core.Connected), string(core.Disconnected))),
		binary("charging", "Charging", "charging_status", "battery_charging", chargingTemplate),
		binary("engine", "Engine", "engine", "running", onOff(string(core.EngineRunning), string(core.EngineStopped))),
		// The health: the pressures (unknown where the vehicle gives none, as a Volvo),
		// the service, and the warnings as problems.
		pressure("tyre_pressure_front_left", "Tyre pressure front left", core.FrontLeft),
		pressure("tyre_pressure_front_right", "Tyre pressure front right", core.FrontRight),
		pressure("tyre_pressure_rear_left", "Tyre pressure rear left", core.RearLeft),
		pressure("tyre_pressure_rear_right", "Tyre pressure rear right", core.RearRight),
		problem("tyres", "Tyres", "tyre_warning"),
		enum("service", "Service", "service", values(core.ServiceOK, core.ServiceSoon, core.ServiceDue, core.ServiceOverdue)...),
		sensor("service_days", "Days to service", "service_days", "duration", "d", ""),
		sensor("service_months", "Months to service", "service_months", "", "months", ""),
		sensor("service_distance", "Distance to service", "service_distance_km", "distance", "km", ""),
		problem("brake_fluid", "Brake fluid", "warning_brake_fluid"),
		problem("coolant", "Coolant", "warning_coolant"),
		problem("oil", "Oil", "warning_oil"),
		problem("washer_fluid", "Washer fluid", "warning_washer_fluid"),
		problem("low_voltage_battery", "12 V battery", "warning_low_voltage_battery"),
		problem("lights", "Lights", "warning_lights"),
		credential,
		expiresAt,
		// The climate: unknown where it reports nothing, as asleep.
		climate(sensor("outside_temperature", "Outside temperature", "outside_temp_c", "temperature", "°C", "measurement")),
		climate(sensor("cabin_temperature", "Cabin temperature", "cabin_temp_c", "temperature", "°C", "measurement")),
		climate(binary("climate", "Climate", "climate", "running", onOff(On, Off))),
		climate(binary("preconditioning", "Preconditioning", "preconditioning", "running", onOff(On, Off))),
		climate(binary("battery_heater", "Battery heater", "battery_heater", "running", onOff(On, Off))),
		climate(sensor("climate_setpoint", "Climate setpoint", "climate_setpoint_c", "temperature", "°C", "")),
		leftOpen,
		batteryLow,
		notCharged,
		openingsReadAt,
		// Where the update waiting for the software stands, which the update entity cannot
		// show: none when none waits (the entity is configured only for a vehicle that
		// tells its software), other for a status Runsten does not know, since unknown is
		// Home Assistant's own state.
		{component: "sensor", object: "software_update", name: "Software update", topic: "software_update_status", software: true, config: config{
			DeviceClass: "enum", Options: append([]string{"none"}, append(values(core.UpdateAvailable, core.UpdateScheduled, core.UpdateDownloading,
				core.UpdateWaitingWiFi, core.UpdateInstalling), "other")...),
			ValueTemplate: "{{ 'none' if value == '' else ('other' if value == '" + string(core.UpdateUnknown) + "' else value) }}",
		}},
		// The software's version and the update waiting for it, from the JSON of software;
		// an empty one makes both unknown. Runsten installs nothing: no command topic.
		{component: "update", object: "software", name: "Software", topic: "software", software: true, config: config{
			DeviceClass: "firmware", ValueTemplate: `{{ value if value != '' else '{"installed_version": null, "latest_version": null}' }}`,
		}},
		// Its position from the attributes of the location's JSON; an empty location
		// makes it unknown.
		{component: "device_tracker", object: "location", name: "Location", topic: "location", config: config{
			SourceType: "gps", JSONAttributesTemplate: `{{ value if value != '' else '{"latitude": null, "longitude": null}' }}`,
		}},
	}
	// The lock, the doors, the windows, Sentry Mode and the alarm, each where the vehicle tells it.
	for _, p := range parts() {
		e := binary(p.topic, p.name, p.topic, p.deviceClass, p.template)
		e.opening = p.topic
		es = append(es, e)
	}
	return es
}

func values[T ~string](vs ...T) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = string(v)
	}
	return out
}

// config is an entity's discovery configuration, as Home Assistant reads it.
type config struct {
	Name                   string   `json:"name"`
	UniqueID               string   `json:"unique_id"`
	StateTopic             string   `json:"state_topic,omitempty"`
	JSONAttributesTopic    string   `json:"json_attributes_topic,omitempty"`
	JSONAttributesTemplate string   `json:"json_attributes_template,omitempty"`
	ValueTemplate          string   `json:"value_template,omitempty"`
	DeviceClass            string   `json:"device_class,omitempty"`
	StateClass             string   `json:"state_class,omitempty"`
	Unit                   string   `json:"unit_of_measurement,omitempty"`
	Options                []string `json:"options,omitempty"`
	PayloadOn              string   `json:"payload_on,omitempty"`
	PayloadOff             string   `json:"payload_off,omitempty"`
	SourceType             string   `json:"source_type,omitempty"`
	EntityCategory         string   `json:"entity_category,omitempty"`
	AvailabilityTopic      string   `json:"availability_topic"`
	PayloadAvailable       string   `json:"payload_available"`
	PayloadNotAvailable    string   `json:"payload_not_available"`
	QoS                    int      `json:"qos"`
	Device                 device   `json:"device"`
	Origin                 origin   `json:"origin"`
}

type device struct {
	Identifiers  []string `json:"identifiers"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer,omitempty"`
	Model        string   `json:"model,omitempty"`
}

type origin struct {
	Name       string `json:"name"`
	SupportURL string `json:"support_url"`
}

// discoveryTopic is where an entity's configuration goes.
func discoveryTopic(b Broker, vehicleID string, e entity) string {
	return b.DiscoveryPrefix + "/" + e.component + "/runsten_" + vehicleID + "/" + e.object + "/config"
}

// Discovery is the configuration of each entity of the vehicle, retained, named label
// (Labels). Without the location published, the device tracker's is empty: it removes
// the one published before; so are the credential's, for a vehicle read without one
// (credential false), the climate's and the software's, for a vehicle that does not tell
// them, and those of
// each opening it does not tell.
func Discovery(b Broker, vehicleID, label string, m Model, credential bool) []Message {
	base := b.TopicPrefix + "/vehicles/" + vehicleID + "/"
	dev := device{Identifiers: []string{"runsten_" + vehicleID}, Name: label, Manufacturer: m.Brand, Model: m.name()}
	es := entities()
	msgs := make([]Message, 0, len(es))
	for _, e := range es {
		msg := Message{Topic: discoveryTopic(b, vehicleID, e), Retained: true}
		if (e.component != "device_tracker" || b.PublishLocation) && (!e.credential || credential) && (!e.climate || m.Climate) && (!e.software || m.Software) &&
			(!e.scheduledStart || m.ScheduledStart) && (e.opening == "" || m.Openings.Has(e.opening)) && (!e.openings || m.Openings != 0) {
			c := e.config
			c.Name, c.UniqueID = e.name, "runsten_"+vehicleID+"_"+e.object
			if e.component == "device_tracker" {
				c.JSONAttributesTopic = base + e.topic
			} else {
				c.StateTopic = base + e.topic
			}
			c.AvailabilityTopic, c.PayloadAvailable, c.PayloadNotAvailable = AvailabilityTopic(b.TopicPrefix), Online, Offline
			c.QoS, c.Device = qos, dev
			c.Origin = origin{Name: "Runsten", SupportURL: "https://runsten.app"}
			payload, err := json.Marshal(c)
			if err != nil {
				panic(err) // a struct of strings always marshals
			}
			msg.Payload = string(payload)
		}
		msgs = append(msgs, msg)
	}
	return msgs
}

// qos is the quality of service of every message: at least once.
const qos = 1

// RemoveDiscovery empties the configuration of each entity of the vehicle: Home
// Assistant removes them.
func RemoveDiscovery(b Broker, vehicleID string) []Message {
	es := entities()
	msgs := make([]Message, len(es))
	for i, e := range es {
		msgs[i] = Message{Topic: discoveryTopic(b, vehicleID, e), Retained: true}
	}
	return msgs
}

// RemoveState empties the vehicle's state topics, its health's, its last trip's and
// charge's and its credential's included: the broker keeps none of its values.
func RemoveState(b Broker, vehicleID string) []Message {
	msgs := append(State(b, vehicleID, core.Current{}), LeftOpenState(b, vehicleID, core.Value[bool]{}),
		BatteryLowState(b, vehicleID, core.Value[bool]{}), NotChargedState(b, vehicleID, core.Value[bool]{}))
	msgs = append(msgs, Health(b, vehicleID, core.CurrentHealth{})...)
	for i := range msgs {
		msgs[i].Payload = ""
	}
	msgs = append(msgs, RemoveSettled(b, vehicleID)...)
	return append(msgs, CredentialState(b, vehicleID, nil, time.Time{})...)
}
