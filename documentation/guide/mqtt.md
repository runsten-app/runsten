---
description: "Publish each vehicle's state and health to your MQTT broker: Home Assistant's entities created by discovery, the topics and their payloads, and how to expose a broker over TLS."
---

# MQTT {#home-assistant-and-mqtt}

::: tip Home Assistant
[Runsten's integration for Home Assistant](https://github.com/runsten-app/runsten-homeassistant) is the simpler way there: it reads Runsten's API with an access token, and needs no broker. MQTT is for a broker you already run, or for other clients. Both at once, with Home Assistant discovery on, give each vehicle twice in Home Assistant: keep one, or turn discovery off.
:::

Runsten publishes the state of your vehicles to your MQTT broker: battery, range, charging, plug, engine, odometer and position, and their [health](./health.md): tyres, service and warnings. Home Assistant creates a device for each vehicle with its entities, without any configuration; Node-RED, openHAB or any MQTT client read the same topics, in plain text.

It only publishes: nothing sent to the broker reaches the car, and Runsten sends it no command.

## Setting the broker

In **Settings → Integrations**, under **MQTT**:

- **Broker URL**: `mqtt://host:1883`, or `mqtts://host:8883` over TLS. For Home Assistant's Mosquitto add-on, `mqtt://homeassistant.local:1883`; if Runsten runs in Docker and that name does not resolve there, use Home Assistant's IP address.
- **Username** and **Password**, if the broker asks for them. With the Mosquitto add-on, create a Home Assistant user for Runsten (or a login in the add-on's options). The password is stored encrypted, never shown again, and kept when the URL changes to the same host only.
- **Home Assistant discovery**: on by default; off, only the topics below are published.
- **Publish the position**: on by default; off, no position leaves Runsten, and Home Assistant gets no tracker.
- Under **Advanced**: the topic prefix (`runsten`, to change when several instances share a broker), the discovery prefix (`homeassistant`, unless changed in Home Assistant's MQTT integration) and the client ID (empty: Runsten derives one from the account).

Runsten connects within a minute. The section then says since when it is connected, or why it is not:

| Message | What to check |
|---|---|
| The broker could not be reached | the host and port, and that the broker accepts connections from Runsten's address |
| This instance does not publish to that address | the broker must be reachable from the Internet ([below](#a-broker-on-the-internet)) |
| The secure connection failed | the broker's certificate: issued by a public authority, for the name in the URL; or a port that does not speak TLS |
| The broker refused the username or the password | the credentials, and the user's rights on the broker |
| The broker refused the connection | the client ID (another client using it, or a broker limiting its length) |

## When it publishes

After each reading of a vehicle, at the pace its make's guide gives, which differs from one make to another: from every 15 seconds to every 5 minutes while it drives or charges, from every minute to every 20 minutes while it is parked. The health is read every hour. Only the values that changed are sent; nothing between two readings, since Runsten knows nothing more. At each connection, it publishes everything again. After a restart, the collector restores vehicle state from the database without waiting for the next vehicle reading.

Every message of the state is retained, with QoS 1: a client that subscribes (Home Assistant after a restart) gets the latest values at once.

## Topics

Under `<prefix>/vehicles/<vehicle id>/`, where the prefix is `runsten` by default and the vehicle ID is Runsten's (a UUID, the one in the web interface's addresses), never the VIN:

| Topic | Value |
|---|---|
| `battery_level` | state of charge, in % |
| `range_km` | range, in km |
| `charging_status` | `idle`, `charging`, `done`, `scheduled`, `discharging` or `error` |
| `plug` | `connected`, `disconnected` or `fault` |
| `charge_type` | `AC`, `DC`, or `none` when the car says no charge runs |
| `charging_power_kw` | charging power, in kW |
| `target_soc` | charge limit, in % |
| `scheduled_start_at` | next scheduled charge start (Tesla), in UTC (RFC 3339), empty when none is pending |
| `odometer_km` | odometer, in km |
| `engine` | `running` or `stopped` |
| `location` | `{"latitude": 45.764, "longitude": 4.8357}`, when the position is published |
| `read_at` | the latest reading of the vehicle, in RFC 3339, UTC (`2026-10-04T10:00:00Z`) |
| `tyre_pressure_front_left_kpa`, `…_front_right_kpa`, `…_rear_left_kpa`, `…_rear_right_kpa` | each tyre's pressure, in kPa (100 kPa = 1 bar); unknown for a car that gives a warning per tyre only, as a Volvo |
| `tyre_warning` | the worst warning of the tyres: `high`, `fault`, `low` or `very_low` as soon as one tyre says so; `ok` only when the four are known |
| `service` | `ok`, `soon`, `due` or `overdue` |
| `service_days`, `service_months` | the time left until the service, in days or in months, as the car counts it |
| `service_distance_km` | the distance left until the service, in km |
| `warning_brake_fluid`, `warning_coolant`, `warning_oil`, `warning_washer_fluid`, `warning_low_voltage_battery` | `warning` or `ok` |
| `warning_lights` | `warning` when an exterior light fails; `ok` only when every light the car reports is known; the web interface names which |
| `credential_status` | a Polestar's, a Hyundai's, a Kia's or a Genesis's only: `valid`, `expiring` (two weeks before its expiry), `expired`, `refused` (the brand refused it) or `missing` (none given) |
| `credential_expires_at` | a Polestar's, a Hyundai's, a Kia's or a Genesis's only: when its credential expires at the latest (a Pleos key's 90 days after it was given, an estimate), in RFC 3339, UTC; empty without one |
| `outside_temp_c`, `cabin_temp_c` | a Tesla's only: the temperature outside and in the cabin, in °C |
| `climate`, `preconditioning`, `battery_heater` | a Tesla's only: `on` or `off`, whether the climate runs, the car preconditions, or heats its battery |
| `climate_setpoint_c` | a Tesla's only: the cabin temperature its climate is set to, in °C, whether it runs or not |
| `software_version` | Tesla or Polestar ID: the version of its software, without its build hash (`2025.32.3`) |
| `software_update_status` | Tesla or Polestar ID, and `installing` on the Polestar Data Portal: the update waiting for it, `available`, `scheduled`, `downloading`, `waiting_wifi` (downloaded over Wi-Fi only, waiting for one), `installing`, or `unknown` (a status Runsten does not know yet: one waits all the same); empty when none waits |
| `software_update_version` | Tesla or Polestar ID: the version the update installs; empty when none waits, or the car does not tell it |
| `software_update_download_pct`, `software_update_install_pct` | a Tesla's only: the update's download and installation progress, in %; empty when none waits |
| `software` | Tesla or Polestar ID: after the first successful update check, the same as one JSON object, as Home Assistant's update entity reads it: `{"installed_version": "2025.32.3", "latest_version": "2025.38.1", "in_progress": false, "update_percentage": null}`. `latest_version` is the installed version when no update waits, `null` when one waits whose version the car does not tell; `in_progress` is `true` while it installs, with `update_percentage` its installation's progress |
| `locked` | `locked` or `unlocked` |
| `door_front_left`, `door_front_right`, `door_rear_left`, `door_rear_right`, `hood`, `tailgate`, `tank_lid` | `closed`, `ajar` (not fully shut) or `open` |
| `window_front_left`, `window_front_right`, `window_rear_left`, `window_rear_right`, `sunroof` | `closed`, `ajar` (open a crack) or `open` |
| `sentry` | a Tesla's only: `on` or `off`, whether Sentry Mode watches the car |
| `alarm_triggered` | a Polestar's only: `on` while the alarm goes off, `off` otherwise, whether it is armed or not (the car does not tell) |
| `openings_read_at` | when the car last told its doors and windows, in RFC 3339, UTC |
| `left_open` | `on` once the car has stood parked and open (unlocked, or a door, the hood, the tailgate, a window or the sunroof open or ajar) for 15 minutes, by its readings; `off` otherwise |
| `battery_low` | `on` while the car is parked (its engine read stopped, no charge in progress) with its state of charge strictly under its threshold: 20 % unless set for the car in its notification preferences (from 5 to 50); `off` otherwise, the car driving or charging included; empty while the state of charge, the engine or the charge is not read |
| `not_charged` | `on` from 07:00 on, when the night before the car was plugged in at one of your [places](./costs.md) in the evening and its state of charge did not rise by the morning, and while it still stands so; `off` otherwise; empty while the readings do not tell. The evening is 18:00 to 02:00, the morning 07:00, on the clock of the place's time zone. See [the night rule](#alerts-on-the-state-of-a-car) |

- Numbers are written with a point, as short as they read: `80`, `312.5`, `11.04`.
- **An unknown value is an empty message**, which removes the previous one: unknown is never zero.
- The credential's topics are checked at every pass of the collector, even while Polestar refuses the credential and nothing is read, and published when they change: the state follows the date by itself ([Every 90 days](./polestar.md#every-90-days)).
- `<prefix>/status` is `online` while Runsten is connected, and `offline` once it stops or loses the connection (its last will).

### Trips and charges

Under the same prefix, two more topics per vehicle, each a JSON object, the same as the `data` of a webhook's event: `{"vehicle_id": "…", "trip": {…}}` or `{"vehicle_id": "…", "charge": {…}}`, the trip or the charge being the object [the API](../reference/api.md) returns (with its cost when you set tariffs, and a trip's purpose).

| Topic | Retained | Value |
|---|---|---|
| `trip` | yes | the last trip settled |
| `charge` | yes | the last charge settled |
| `events/trip_completed` | no | each trip, as it is settled |
| `events/charge_completed` | no | each charge, as it is settled |

- A trip or a charge is published once it is settled: a few hours after it ended, when Runsten knows nothing more will change it. The ones from before the broker was set are not published.
- The addresses (`start_address`, `end_address`, `address`) may be `null`: they are looked up after the event, and not awaited. Read the trip or the charge from the API to have them.
- With **Publish the position** off, the positions, the places (`purpose_place` included) and the addresses of the object are `null`.
- `trip` and `charge` are sent again at each connection. The `events/` topics are not retained, and **an event published while Runsten is not connected to the broker is lost**: MQTT has no queue. To miss as few as possible, use a [webhook](./webhooks.md): it has a queue and sends again for three days.

These topics are a contract, like the API: a change to them is announced in the update notes.

To watch them, with Mosquitto's client:

```sh
mosquitto_sub -h homeassistant.local -u runsten -P '…' -v -t 'runsten/#'
```

## Home Assistant entities

With discovery on, each vehicle is a device named after its [alias](./vehicle-models.md#its-alias), else the name you gave a Tesla in Tesla's app, else its model and model year, as in the web interface, but never after its VIN: before its details are read, it is `Volvo` and the first characters of its ID, and two that read alike end with characters of their ID, where the web interface shows its VIN. It has these entities:

| Entity | Type | From |
|---|---|---|
| Battery | sensor, battery, % | `battery_level` |
| Range | sensor, distance, km | `range_km` |
| Charging status | sensor, enum | `charging_status` |
| Charge type | sensor, enum (AC, DC, none) | `charge_type` |
| Charging power | sensor, power, kW | `charging_power_kw` |
| Charge limit | sensor, % | `target_soc` |
| Scheduled charge start (Tesla) | sensor, timestamp | `scheduled_start_at` |
| Odometer | sensor, distance, km, total increasing | `odometer_km` |
| Last read | sensor, timestamp, diagnostic | `read_at` |
| Plug | binary sensor, plug | `plug` |
| Charging | binary sensor, battery charging | `charging_status` |
| Engine | binary sensor, running | `engine` |
| Location | device tracker | `location` |
| Tyre pressure front left, front right, rear left, rear right | sensor, pressure, kPa | `tyre_pressure_…_kpa` |
| Tyres | binary sensor, problem | `tyre_warning` |
| Service | sensor, enum | `service` |
| Days to service, Months to service | sensor | `service_days`, `service_months` |
| Distance to service | sensor, distance, km | `service_distance_km` |
| Brake fluid, Coolant, Oil, Washer fluid, 12 V battery, Lights | binary sensor, problem | `warning_…` |
| Credential | binary sensor, problem: on unless `valid` (a Polestar's, a Hyundai's, a Kia's or a Genesis's only) | `credential_status` |
| Credential expiry | sensor, timestamp, diagnostic (a Polestar's, a Hyundai's, a Kia's or a Genesis's only) | `credential_expires_at` |
| Outside temperature, Cabin temperature | sensor, temperature, °C (a Tesla's only) | `outside_temp_c`, `cabin_temp_c` |
| Climate, Preconditioning, Battery heater | binary sensor, running (a Tesla's only) | `climate`, `preconditioning`, `battery_heater` |
| Climate setpoint | sensor, temperature, °C (a Tesla's only) | `climate_setpoint_c` |
| Software | update, firmware (Tesla or Polestar ID): the version installed and the latest, on while an update waits, in progress while it installs | `software` |
| Software update | sensor, enum (Tesla or Polestar ID): `none` when no update waits, else its status, `available`, `scheduled`, `downloading`, `waiting_wifi`, `installing`, or `other` for the topic's `unknown` | `software_update_status` |
| Lock | binary sensor, lock: on unlocked | `locked` |
| Door front left, front right, rear left, rear right | binary sensor, door: on open or ajar | `door_…` |
| Hood, Tailgate, Tank lid | binary sensor, opening | `hood`, `tailgate`, `tank_lid` |
| Window front left, front right, rear left, rear right, Sunroof | binary sensor, window | `window_…`, `sunroof` |
| Sentry Mode | binary sensor (a Tesla's only) | `sentry` |
| Alarm triggered | binary sensor, safety (a Polestar's only) | `alarm_triggered` |
| Left open | binary sensor, problem | `left_open` |
| Battery low | binary sensor, battery: on is low | `battery_low` |
| Not charged | binary sensor, problem | `not_charged` |
| Doors last read | sensor, timestamp, diagnostic | `openings_read_at` |

The doors, windows and lock are entities only for what the car tells: a Tesla tells neither its tank lid nor its sunroof, a Polestar no sunroof, and the right and left doors of a Tesla only once Runsten knows its driver's side. The lock is a sensor: Runsten does not lock the car.

Runsten publishes the installed version as soon as it is known. Home Assistant discovers the software entities once Runsten has also received an update check. The **Software** entity shows in Home Assistant's updates (**Settings → Updates**) while an update waits for the car. It only tells: it has no **Install** button, since Runsten sends the car no command, and Tesla gives no release notes for it. Whether the update is scheduled, downloading or waiting for Wi-Fi is in the **Software update** sensor beside it. That sensor reads `other` where the topic reads `unknown`, a status Runsten does not know yet, since `unknown` is Home Assistant's own state for a value it does not have.

The **Credential** entity turns on two weeks before the Polestar credential expires, and stays on until another is given: an automation can notify your phone, without opening Runsten. For instance:

```yaml
automation:
  - alias: Renew the Polestar credential
    triggers:
      - trigger: state
        entity_id: binary_sensor.polestar_3_2025_credential
        to: "on"
    actions:
      - action: notify.mobile_app_my_phone
        data:
          title: Polestar credential
          message: >-
            {% set expiry = states('sensor.polestar_3_2025_credential_expiry') | as_datetime(none) %}
            Create a new credential on Polestar's Data Portal and give it to Runsten{{
            ' before ' ~ (expiry | as_local).strftime('%d %B') if expiry else '' }}.
```

The **Left open** entity turns on once the car has stood parked and open for 15 minutes: unlocked, or a door, the hood, the tailgate, a window or the sunroof open or ajar (not the tank lid, which may be an electric car's charge port). Runsten checks a Volvo’s doors, locks and windows again five minutes after it detects the end of a drive. Otherwise it checks them hourly on a Volvo or Polestar, so the entity can turn on up to an hour late. The message can say how old the reading is. For instance:

```yaml
automation:
  - alias: Car left open
    triggers:
      - trigger: state
        entity_id: binary_sensor.ex30_2025_left_open
        to: "on"
    actions:
      - action: notify.mobile_app_my_phone
        data:
          title: Car left open
          message: >-
            {% set read = states('sensor.ex30_2025_doors_last_read') | as_datetime(none) %}
            The EX30 is parked and open{{ ', as read at ' ~ (read | as_local).strftime('%H:%M') if read else '' }}.
```

### Alerts on the state of a car

**Battery low** and **Not charged** state what the notifications of the same names tell, so that an instance without push can act on them, with an automation as above. They follow the same rules, which an unknown value never satisfies: no state of charge read, no low battery; no cable read, no night not charged.

- **Battery low** is on while the car is parked with its state of charge under the threshold. The threshold is the one set for the car in its notification preferences (`battery_low` of `/api/v1/notification-preferences`), 20 % by default, from 5 to 50. A car that charges, or drives, is not low in this sense; a car whose engine the maker does not report is never.
- **Not charged** judges a night. The car was plugged in at one of your places at some reading between 18:00 and 02:00, with a charge limit known and its state of charge more than a point under it; from then to 07:00 no reading shows the state of charge above that of the evening, nor a charge in progress; and at 07:00 the cable is still read connected. All of it on the clock of the place's time zone, daylight saving time included. It is judged only if the car was read in the two hours before 07:00 (a stopped collector says nothing), and it turns off when the car is unplugged, charges, or at 18:00. A car already at its limit has nothing to charge, and an account without a place never has a night not charged.

The entity IDs follow the device's name: check them in Home Assistant.

Their configurations are published under `<discovery prefix>/<component>/runsten_<vehicle id>/<object>/config`. An unknown value shows as *Unknown*: what a car does not report (a Volvo's tyre pressures, a model's oil) stays so; while Runsten is stopped or cut off from the broker, the entities are *Unavailable*, and come back as they were.

Runsten clears what it published, and Home Assistant removes the entities:

- when the broker is removed from the settings, or replaced by another URL: the entities and the values;
- when discovery is turned off, or its prefix changes: the entities (created again under the new prefix);
- when the topic prefix changes: the values under the old one;
- when a vehicle leaves the account: its entities and values;
- when the position is no longer published: the tracker and the position.

This happens as the change is made, while Runsten is connected to the broker: what it could not clear then stays on the broker.

### Rolling back to a version without scheduled charge times

Stop the collector. For each vehicle, publish an empty retained message with QoS 1 to each of these topics, using your configured prefixes:

- `<prefix>/vehicles/<vehicle id>/scheduled_start_at`
- `<discovery prefix>/sensor/runsten_<vehicle id>/scheduled_start_at/config` if Home Assistant discovery was enabled

Check with a fresh subscription that neither topic returns a retained message before starting the older collector. It cannot update or remove these entries.

## A broker on the Internet

An instance that serves others from the Internet may publish only to brokers on the Internet, over TLS: the settings then ask for `mqtts://`, and refuse a local address (`192.168.…`, `homeassistant.local`). Your broker, at home behind your router, must then be reached from the Internet. Three ways:

- **Expose your broker over TLS.** Forward a port of your router (8883) to the broker, give the broker a certificate from a public authority for a name that leads to your address (Let's Encrypt, with a dynamic DNS name if your address changes), and keep its password strong. Runsten checks the certificate against the usual authorities: a self-signed one is refused. Mosquitto's add-on takes a certificate in its options (`certfile`, `keyfile`) and listens over TLS on 8883. With Mosquitto of your own, a listener such as:

  ```text
  listener 8883
  certfile /mosquitto/certs/fullchain.pem
  keyfile /mosquitto/certs/privkey.pem
  allow_anonymous false
  password_file /mosquitto/config/passwords
  acl_file /mosquitto/config/acl
  ```

  with an `acl` file that lets Runsten's user write its topics only:

  ```text
  user runsten
  topic write runsten/#
  topic write homeassistant/#
  ```

- **A broker in the cloud** (HiveMQ Cloud, EMQX Cloud…): Runsten publishes to it, and Home Assistant's MQTT integration connects to it rather than to a local broker. Nothing to open at home.
- **A bridge**: your local Mosquitto subscribes to that cloud broker's `runsten/#` and `homeassistant/#` topics (a `connection` with `topic … in`), and Home Assistant stays on the local broker.

A self-hosted instance reaches a broker on your own network directly, in `mqtt://`: none of this is needed.

## Self-hosting

An instance publishes to brokers on its own network by default. `RUNSTEN_PRIVATE_DESTINATIONS=false` in `.env` (formerly `RUNSTEN_MQTT_PRIVATE_BROKERS`, still read) restricts it to brokers on the Internet over TLS, as above: for an instance whose users are not all trusted, so that a broker URL cannot be used to reach the server's network. Runsten checks the addresses again each time it connects: a name may resolve to another one later.

To try the publishing without Home Assistant, `compose.yaml` has an `mqtt` profile that adds a Mosquitto broker, without a password, reachable from the host only (`127.0.0.1:1883`):

```sh
docker compose --profile mqtt up -d
```

Then set `mqtt://mosquitto:1883` in the settings, and watch what is published:

```sh
docker compose exec mosquitto mosquitto_sub -v -t '#'
```

It is meant for trying and testing, not for a real broker: it keeps nothing across restarts and accepts anyone who reaches it.
