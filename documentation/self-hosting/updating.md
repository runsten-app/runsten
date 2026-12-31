---
description: "Update a self-hosted Runsten, and the notes of the updates that change past trips and charges."
---

# Updating

## Knowing a release is out

**Settings → Account → About Runsten** shows the release the instance runs, and whether the instance checks for newer ones. With `RUNSTEN_UPDATE_CHECK=true` in `.env`, `runsten-api` reads the latest release on GitHub once a day (one request to GitHub's API, which carries nothing about the accounts), and that section tells a newer one, with its notes and how to update. While one is out, a dot on the user menu, on its **Settings** and on the settings' **Account** leads there from every page; it goes once the instance runs that release. The check is off by default: nothing is asked of GitHub, no dot is shown, and the section says how to turn it on and links to the [releases](https://github.com/runsten-app/runsten/releases). Either way, `deploy/update.sh --check` tells it on demand, and the health report (`/healthz/full`, with `RUNSTEN_HEALTH_TOKEN`) gives the version running.

## Keeping the web interface and API together

Use the same release for `runsten-web` and `runsten-api`. Compose starts the web interface after the API is healthy. If you deploy them separately, update all API instances before serving the new web interface. During a rollback, take the web interface offline until both services run the same release, then reload any open tabs. An older API can silently ignore the [charging type filter](../reference/api.md#charge-filters) and return both AC and DC charges in lists, totals and CSV files. Download any affected exports again after the versions match.

## With the update script

In the directory of the [installation](./index.md#install):

```sh
deploy/update.sh --check   # says whether a newer release is out
deploy/update.sh           # updates to the latest release
deploy/update.sh 0.11.0    # or to the one named
```

It finds the latest release on GitHub, shows the [update notes](#update-notes) since the release running and links to the release's notes, then asks before changing anything. It then pulls the new images, [backs the database up](./backup.md) into `backups/`, fetches the release's files (`.env` is left alone), sets `RUNSTEN_VERSION` in `.env` and restarts the stack, waiting until it is healthy. When a note asks for a [rebuild](./backup.md#rebuild), it offers one once the stack runs.

It stops, changing nothing, when:

- the release adds a variable to `.env.example` that `.env` lacks: it shows the variable with its comments; add it to `.env`, empty when you do not need it, and run it again;
- the images cannot be pulled, or the backup cannot be taken (`--no-backup` goes on without one: take one yourself).

`--yes` asks nothing, the rebuild included, for a scheduled update. The script needs bash, curl and Docker Compose. It runs the newer release's own `update.sh` when it differs, so that a release's new files and checks apply on the way to it. An installation from before the script has none: fetch it once, from the latest release (`X.Y.Z` below), which has it:

```sh
v=X.Y.Z   # the latest release: https://github.com/runsten-app/runsten/releases
curl -fsSL --create-dirs -o deploy/update.sh "https://raw.githubusercontent.com/runsten-app/runsten/v$v/deploy/update.sh"
chmod +x deploy/update.sh
```

The backups stay in `backups/`, one per update: copy them off the server with the others, and delete the old ones.

### Going back

After migration `0065`, the previous API cannot read manual charger totals with a null place. A single such row can hide the charger totals for a whole page. Before rolling back, stop writes and [back up the upgraded database](./backup.md) separately to preserve new readings and choices. Restore the **pre-update** backup with the previous release as described below. Keep the upgraded backup for use with a compatible release. Restoring it later replaces any changes made while running the previous release.

After migration `0064`, older API binaries and export workers omit external charger sessions from account exports even if the database still holds them. Once you restore the updated release, restart all export workers and request a **new export**. Downloading an existing ZIP again returns the archive built by the old worker. For a command-line export, run the updated binary.

Should a release not suit you, go back to the previous one with the backup the update took, named after that release:

```sh
deploy/update.sh --restore backups/runsten-0.10.1-20261026-103412.dump 0.10.1
```

The database is replaced with the backup, in a new database, as the migrations of the newer release are not undone otherwise: what was read since the update is lost. The script backs the database up before replacing it, and prints the command for the way back at the end of each update.

If you saved [places without a tariff](../guide/costs.md#places), older editors and servers that require a price cannot save those places unchanged. Use a compatible editor and server to keep them unpriced. Entering zero would count charging there as free. API clients should accept an empty `tariff` array before you start saving places without prices.

## By hand

Read the release's notes ([releases](https://github.com/runsten-app/runsten/releases)) and [back up](./backup.md) first. Then, in the directory of the installation, fetch the files of the new release (`.env` is left alone):

```sh
v=X.Y.Z   # the new release
for f in compose.yaml .env.example deploy/postgres/init-runsten.sh deploy/mosquitto/mosquitto.conf deploy/update.sh; do
  curl -fsSL --create-dirs -o "$f" "https://raw.githubusercontent.com/runsten-app/runsten/v$v/$f"
done
chmod +x deploy/update.sh
```

Compare `.env` with the new `.env.example` (a release that needs a new variable says so in its notes), set `RUNSTEN_VERSION=X.Y.Z` in `.env`, and:

```sh
docker compose pull && docker compose up -d
```

From a clone of the repository, `git fetch --tags && git checkout vX.Y.Z` brings the same files.

The new images replace the containers; the database migrations are applied at startup.

## Following latest

With `RUNSTEN_VERSION` empty or `latest`, `docker compose pull && docker compose up -d` alone brings the latest release, and with `0.10` the latest fix of that minor: no file is fetched, and no one chooses the update. A release that needs a new variable, a new file or a rebuild then starts without it, unannounced: prefer a release, which the script sets.

An update that changes how trips and charges are worked out says so below: the new events follow it at once, the past ones only after a [rebuild](./backup.md#rebuild).

## Update notes

<!-- deploy/update.sh shows the bullets added since the release running, one a line, and offers a rebuild when one says "Rebuild after updating". -->

- **Energies on the net capacity** (migration `0007`): the energy of a trip or a charge rests on the net (usable) capacity of the vehicle's variant when the catalog knows it, rather than on the gross one Volvo reports: for an EX30 of 69 kWh gross, 64 net, energies, consumptions and costs are 7 % lower. Rebuild after updating: until then, the past events keep their energies.
- **Spans and odometers of charges** (migration `0009`): each charge stores what the battery's estimate rests on. Nothing visible changes with it; the battery page reads it. Rebuild after updating: until then, the past charges give no estimate.
- **Net capacities of the Polestars**: the catalog gives the net capacity of every Polestar variant but the Polestar 2 Standard Range of 2022 and 2023 (its sources disagree), those of the Polestar 4 and 5 and of the Polestar 3 of 2026 included. The Data Portal reports no capacity: until then, the trips and charges of these variants had no energy. Rebuild after updating: until then, the past events stay without one.

- **The address, and Volvo optional**: `RUNSTEN_APP_URL` is the address Runsten is opened at, and the Volvo application is only needed to read a Volvo. An `.env` that sets `RUNSTEN_VOLVO_REDIRECT_URI` works as before; `RUNSTEN_APP_URL` may replace it, the redirect URI then being derived from it. An instance that reads only Polestars may leave the Volvo variables empty.
- **The vehicles' health**: a vehicle's page leads to its health (tyres, service, warnings), read from the responses already stored: a Volvo's history shows at once. MQTT publishes it under new topics (`tyre_pressure_…_kpa`, `tyre_warning`, `service…`, `warning_…`), and Home Assistant gets 15 new entities per vehicle; the existing topics are unchanged. A Polestar's needs its credential granted the Data Portal's optional health domain.
- **The place of a charge**: a charge takes the first position the car reports after it ends, rather than the one it had before. Unplugged at one charger and driven straight to another, a car may report its new position late: the second charge took the first one's place, its tariff and its cost. Rebuild after updating: the past charges whose car reported its position within 15 minutes of their end, before driving off or charging again, then take that position.
- **The place of a charge, again**: a charge after a drive Runsten did not see, revealed by the odometer read as the charge ended, now takes the position read just after it, and the next trip starts there. Rebuild after updating: until then, these charges and trips keep the previous place.
- **The place of a charge, for cars that stamp the odometer late**: a charge whose car recorded its position during the charge, read only after it ended, takes that position even when the odometer read in between reveals the drive to it; and a trip keeps its arrival when a position read later was recorded earlier. Rebuild after updating: until then, these charges and trips keep the previous place.
- **One charge while the cable stays connected**: a charge that stops with the cable connected (a solar charge, a car topping up later) and starts again within 24 hours, before it is unplugged or driven, is one charge rather than several. Rebuild after updating: until then, the past charges stay split.
- **The energy a Tesla measured** (migration `0026`): a Tesla's charge keeps the energy the car measured into its battery, and its cost rests on it rather than on the change of the state of charge. Rebuild after updating: until then, the past charges have none, and keep their cost.
- **A Tesla's software** (migration `0028`): a Tesla's page tells the version of its software and the update waiting for it, and its Health tab the versions it had, each with when it was installed. Rebuild after updating: until then, the versions read before are not listed.
- **The variants of the plug-in hybrids**: the catalog recognizes the plug-in hybrid Volvos (T6 and T8 of the 60 and 90 series, from model year 2016; T4 and T5 of the XC40) and the Polestar 1, and their energies rest on the net capacity of their variant when the catalog knows it (the 18.8 kWh pack, 14.9 net, and those of 10.4 and 10.7 kWh), rather than on the gross one Volvo reports: for a V60 of 2027, energies, consumptions and costs are 21 % lower. Their onboard charger bounds the costs of their AC charges. Rebuild after updating: until then, the past events keep their energies.
- **A Tesla's capacity from its rated range** (migration `0027`): a Tesla's charge keeps its rated range at its start and end, and its usable charge at the end, from which the battery page estimates the capacity as TeslaMate does. Rebuild after updating: until then, the past charges give no such estimate.
- **How long a Tesla's update took** (migration `0029`): the history of a Tesla's software, now a page of its own from the Health tab, tells how long each version's installation took, when Runsten read the car installing it, and how long the car ran each version. Rebuild after updating: until then, the versions installed before have no installation's time.
- **Trips and charges ended on the way**: a car read while it already drives off (a Tesla, read every few seconds) ended the charge or the trip before with that reading. A charge now keeps the position it charged at, and a trip the odometer it arrived with, rather than taking those of the drive that follows; and a trip that never moved, its odometer and its position unchanged (put in drive and back, to unplug), is no longer a trip. Rebuild after updating: until then, the past charges keep a position a few hundred metres off, which may leave them out of their place, and the past trips their odometers.
- **A Tesla's temperatures** (migration `0030`): a Tesla's page tells the outside and cabin temperatures and the climate, and each trip Runsten saw driving the average outside temperature it read (none for a trip found from the odometer, nor for an imported one), also in the trips' CSV file (a new column, `outside_temp_c`). MQTT publishes them under new topics (`outside_temp_c`, `cabin_temp_c`, `climate`, `preconditioning`, `battery_heater`), and Home Assistant gets 5 new entities per Tesla; the existing topics are unchanged. Rebuild after updating: until then, the past trips have none.
- **The current of a charge** (migration `0031`): a Tesla's or a Polestar's charge keeps the highest current the car read during it, and a Tesla's the phases it drew on, in its details and in the charges' CSV file (two new columns, `max_current_a` and `phases`, before `imported`). Rebuild after updating: until then, the past charges have none.
- **The loss while parked and the cold** (migration `0033`): the statistics give the power lost while parked; for a Tesla, the share of the parked time it slept, and the loss while parked and the charging power (AC and DC) by band of outside temperature. Each charge Runsten saw keeps the average outside temperature it read, also in the charges' CSV file (a new column, `outside_temp_c`, before `imported`). Rebuild after updating: until then, the past charges have none, and the parked intervals between past events only the temperature of their trips.
- **Doors, windows and locks**: MQTT publishes them under new topics (`locked`, `door_…`, `hood`, `tailgate`, `tank_lid`, `window_…`, `sunroof`, `sentry`, `alarm_triggered` (a Polestar's alarm going off), `openings_read_at`, and `left_open`, on once the car has stood parked and open for 10 minutes), and Home Assistant gets an entity for each one the car tells, a **Left open** problem and the doors' latest reading; the existing topics are unchanged.
- **A Tesla's climate setpoint**: a Tesla's page tells, while its climate runs, whether it heats or cools its cabin and to what temperature. MQTT publishes the setpoint under a new topic (`climate_setpoint_c`), and Home Assistant gets 1 new entity per Tesla; the existing topics are unchanged.
- **No charge made up while parked unplugged**: an electric car's state of charge rising by a few points while parked, its cable read disconnected before and after, less than 30 minutes apart, is its battery estimating its level again, no longer a charge of a few kWh. A larger rise, or one over a longer gap, stays a charge: it may have been made out of reach. Rebuild after updating: until then, the past charges made up this way stay, with their cost.
- **No charge made up while parked unplugged, for a Polestar read through the Polestar ID**: its state of charge and its cable come from two responses, read one after the other; the cable read within a minute after the rise now counts as read with it, and the rule above applies. Without that reading (the battery's service not granted), a rise stays a charge. Rebuild after updating: until then, the past charges made up this way stay, with their cost.
- **No charge made up by a wrong reading**: a parked car's state of charge read lower once and back to its level within 30 minutes, whatever the cable says (seen on a Polestar 3: 67, 65, 67 %), is a wrong reading, no longer a charge of a few kWh. A rise above the earlier level, or one after longer, stays a charge. Rebuild after updating: until then, the past charges made up this way stay, with their cost.

- **Alerts on a vehicle's state** (migration `0049`): MQTT publishes two new states per vehicle, `battery_low` (`on` while the parked car is under its threshold, 20 % unless set for the car) and `not_charged` (`on` in the morning when the car was plugged in at one of your places in the evening and its state of charge did not rise, until it is unplugged, charges, or the evening comes), and Home Assistant gets 2 new entities per car. `left_open` now turns on after 15 minutes parked and open, no longer 10, the delay of the notification of the same name. The existing topics are otherwise unchanged.
- **Webhooks** (migrations `0052`, `0053`, `0054`): **Settings → Integrations** adds webhooks, which post each settled trip and charge to an address you choose, signed, and send them again for three days. `RUNSTEN_PRIVATE_DESTINATIONS` replaces `RUNSTEN_MQTT_PRIVATE_BROKERS` and covers the webhooks too; an `.env` that sets the old name works as before. Nothing from before an address is added is sent.
- **Trips and charges on MQTT**: each settled trip and charge is published under new topics (`trip` and `charge`, retained, and `events/trip_completed` and `events/charge_completed`); the existing topics are unchanged. Nothing from before the update is published, and an event published while Runsten is not connected to the broker is lost (a webhook sends it again).
- **Importing receipts** (migration `0054`): **Settings → Costs** imports charging receipts and monthly statements (Runsten's CSV, or Factur-X / ZUGFeRD as a PDF or its XML) and matches each line with a charge before saving its cost.
- **Trips ended out of reach**: a car that falls asleep right after a drive, before Runsten reads it parked (a Tesla), ends its trip when it was last read driving, rather than when it wakes hours later to charge; one read offline ends it there too when the odometer did not move since. A drive Runsten did not see, on a source that returns the car's last upload until it parks or charges, starts after the car recorded the reading before it rather than after Runsten last read that reading again, and ends with an unknown state of charge when the car is next read already charging. Rebuild after updating: until then, the past trips keep the stop or the charge after them, and their energy.
- **Trip start state of charge**: a trip no longer takes its starting state of charge from a reading the car measured after the drive started (or after the odometer reading that bounds a reconstructed trip), when a source uploads battery, availability and odometer on separate paces (seen on the Polestar Data Portal, where a drive could read 0 % energy and push its consumption into parked loss); it takes the last level measured before, or leaves the starting state of charge absent when none was. Rebuild after updating: until then, past trips keep their previous starting state of charge and energy.
- **The levels of an imported trip, and a Polestar's frozen odometer**: a trip an import completes shows the battery levels, ranges and energy the import recorded, the reconstructed trips included; a Polestar whose odometer is read late no longer gets trips that start at the last reading and show no level change. Rebuild after updating: until then, the past Polestar trips keep their former bounds.
- **A Tesla's software on MQTT**: MQTT publishes the version of a Tesla's software and the update waiting for it under new topics (`software_version`, `software_update_status`, `software_update_version`, `software_update_download_pct`, `software_update_install_pct`, and `software`, the same as JSON), and Home Assistant gets 2 new entities per Tesla, the update entity **Software** and the sensor **Software update**, its status; the existing topics are unchanged.
- **Missing destinations on reconstructed trips**. Runsten can now use a position read more than 15 minutes after the odometer revealed a trip, when the vehicle timestamp of the position matches or follows that of the odometer reading and the car has not moved again. Until a qualifying position arrives or the car moves again, Runsten can delay publishing the trip and subsequent charge events through webhooks and MQTT. Rebuild after updating to recover destinations from stored readings.
- **Plugging in on arrival**. When Runsten saw the car driving and the first battery reading on arrival already shows it charging at a lower level, Runsten uses that level and range to estimate where the trip ended. The battery may already have gained some charge. Rebuild after updating to correct past trips and their energy.
- **Trips around a charge**. When the odometer catches up during charging, Runsten can use battery readings from before the charge for the drive to the charger and the level at unplugging for the next drive when the car confirms it was still there. Rebuild after updating to correct the times and energy estimates of past trips.
- **The refuels and the fuel of a plug-in hybrid** (migrations `0077` and `0078`): for each Volvo whose tank ever told some fuel, the collector works the history out again at its next pass, which finds the past refuels and the fuel of past trips, and takes up what earlier updates changed. Nothing to do: no rebuild is needed.

## PostgreSQL

The PostgreSQL image is pinned in `compose.yaml` and updated with Runsten. A new major version (after 18) changes the format of the volume: Runsten will announce it, and the migration will be a backup, a new volume and a restore.
