---
description: "Import your car's trips and charges from before Runsten read it: a Tesla's from a TeslaMate backup, a Volvo's from the files of the Volvo Data Portal (EU Data Act), a BMW's or a Mini's last 30 days of charges at the connection, a Škoda's charges from the export of the Volkswagen group's EU Data Act portal, any car's from Aximote, a car with Google built-in's from AAOS Logging."
---

# Importing your history

Runsten reads your car from the day you connect it. What came before may be in another app, or at the car's maker: Runsten imports it from these, by brand.

| Brand | Import | Gives |
|---|---|---|
| Tesla | [From TeslaMate](#from-teslamate), a backup of its database | drives with their tracks, charges |
| Volvo | [From the Volvo Data Portal](#from-the-volvo-data-portal) (EU), its files | trips with their tracks, no charges |
| BMW, Mini | [From BMW's charging history](#from-bmw-s-charging-history), by itself at the connection | the last 30 days' charges, no trips |
| Škoda | [From the Volkswagen group's data portal](#from-the-volkswagen-group-s-data-portal) (EU), its one-time export | charges, no trips |
| Any brand | [From Aximote](#from-aximote), with a personal access token of its Pro offer | trips with their tracks, charges |
| Any brand with Google built-in | [From AAOS Logging](#from-aaos-logging), its export on Google Drive | trips with their tracks, no charges |

Every import is in **beta**: tell us if one of yours is refused, or if a trip or a charge looks wrong.

## How an import works

- **Where**: in the vehicle's settings (the menu of its name in the bar), under **Import**. Each import has its own part there, and its report shows in the same place.
- **What came before, as trips and charges**: only what started before Runsten's first reading of the vehicle (or before the import, for a vehicle not read yet) is listed as imported trips and charges, so it never duplicates what Runsten saw.
- **What came after, to complete Runsten's trips**: a trip the app recorded after that reading is kept to complete the trip Runsten read at the same time, never listed apart. That trip then shows the app's exact times, draws its track, and shows the state of charge the app recorded at both ends, with the energy between them: a maker's API may upload none around a drive, and the trip would read the arrival's level at both ends. Its distance stays the odometer's, and the statistics and the cost still count the state of charge and energy Runsten read, consistent with the charges. An imported trip completes the one Runsten read whose window holds its middle, within 5 minutes (the car's clock against the maker's); two trips of the app, when the car stopped briefly between two readings, complete the same one, their tracks end to end. A trip Runsten only rebuilt from the odometer is completed only by a single drive within its window, whose distance the app recorded close to the odometer's: never by several, nor by one drive of an outage that held more. A trip of the app that matches none (the car not read then) stays aside, so that no distance is counted twice. Charges after that reading are still left out: no app gives better than Runsten's.
- **The report** tells how many events were imported, how many trips are kept to complete Runsten's, how many charges were left because they start at or after that reading, and how many events were left because they are unfinished or out of bounds.
- **Importing again** replaces what was imported, one by one: nothing is counted twice. **Deleting the import**, in the same place, removes every trip and charge it brought, with their tracks; what Runsten read stays.
- **Tracks**: a track is fine-grained location data. Runsten keeps it with the imported trip, reads it only to draw it on the map of the trip it belongs to or completes, and deletes it with the import.

See [Trips and charges](./trips-and-charges.md) for how imported events show.

## Tesla

### From TeslaMate

A Tesla's years in [TeslaMate](https://github.com/teslamate-org/teslamate) come with it: Runsten reads the backup TeslaMate's documentation tells every user to make, without TeslaMate running nor its database being reachable. It has been tried on a backup of four and a half years, TeslaMate 1.20 to 4.4.

#### Making the backup

In the folder of TeslaMate's `docker-compose.yml`:

```sh
docker compose exec -T database pg_dump -U teslamate teslamate > teslamate.bck
```

Runsten reads that plain file, or the same gzipped (`teslamate.bck.gz`). A backup made with `pg_dump -Fc` (a custom-format archive) is refused: make it again without `-F`. It holds everything TeslaMate recorded, positions included: keep it as you keep TeslaMate's database, and delete the copy once imported.

#### Importing it

From the web interface: in the vehicle's settings, under **Import**, then **Import from TeslaMate**, press **Choose the backup**. Check **Import TeslaMate's costs** if they are in the account's currency: TeslaMate keeps none, and Runsten does not guess it. Then **Import**. The browser compresses the backup before sending it (a few years are about a gigabyte, several times less compressed): it still takes a few minutes on a slow connection, the page open.

On a self-hosted instance, the command line needs no upload at all, and the backup may even go straight from TeslaMate's database to Runsten:

```sh
docker compose exec -T database pg_dump -U teslamate teslamate \
  | docker compose -f ~/runsten/compose.yaml run --rm -T api import teslamate --vin YOUR_VIN --currency EUR
```

or from a file, in Runsten's folder: `docker compose run --rm -T api import teslamate --vin YOUR_VIN < teslamate.bck`. `--vin` is the vehicle's, as Runsten lists it; `--currency` imports the costs in that currency, left out without it; `--user` names the user whose account holds the vehicle, on an instance of several. The report is logged at the end.

Behind a reverse proxy, the web interface's upload must pass it: a large request body, and an answer that comes once the whole file is read ([Reverse proxy](../self-hosting/reverse-proxy.md#good-to-know): nothing to do with Caddy, two settings with nginx), or use the command line. A sender that stops for more than a minute is cut off.

#### What is imported

Only the car with this vehicle's VIN: a backup of several cars imports the one that is this vehicle, never another. Runsten reads the backup as it comes and keeps nothing of it but what follows.

- **Drives**: their exact times, distance, odometer, state of charge and rated range at both ends, the positions at both ends, the outside temperature, and their energy as TeslaMate counts it (the rated range used times the car's efficiency). No place names: Runsten names the positions as it names those it reads.
- **Tracks**: TeslaMate's positions of each drive, at most 500 per drive, evenly kept.
- **Charges**: their exact times, the position and the odometer, the state of charge, the energy the car counted into its battery, AC or DC (a fast charger, or AC phases), the highest current and the phases, the outside temperature, the rated range at both ends and the usable charge at the end, and the cost when asked for. With these, the [battery page](./battery.md#a-tesla) estimates the capacity at each imported charge as TeslaMate does: its years of capacity history come along.
- **Not imported**: TeslaMate's other readings (Runsten reads its own), its geofences and addresses (set your [places](./costs.md) in Runsten), and its software updates, yet.

A drive TeslaMate never closed, or a charge still in progress, is left out and counted as unfinished. Importing again replaces the drives and charges by TeslaMate's IDs.

## Volvo

### From the Volvo Data Portal

In the EU, the Data Act lets the user of a connected car ask its maker for the data it collects. Volvo Cars answers on its [Data Portal](https://data.volvocars.com/), which Runsten reads the files of. The import follows the files an owner published, and has not yet been tried on many.

1. On the Data Portal, sign in with your Volvo ID, choose the car, and ask for the **trips** and the **waypoints**, over the period you want. The portal takes several hours to prepare them.
2. Download every file it gives: a ZIP per chunk of data, often a few dozen, plus `metadata.json` and `final.zip`. Leave them as they are.
3. In the vehicle's settings, under **Import**, then **Import from the Volvo Data Portal**, press **Choose the files**, and choose them all at once: the import starts as soon as they are chosen.

The import runs at once. It tells the trips from the waypoints by their columns, not by the files' names: a trip's waypoints are not always in the ZIP whose name matches it. The ZIPs zipped together into one, or the CSV files taken out of them, are read as well; `metadata.json` and `final.zip` hold no trip and are ignored. At most 1,000 files and 32 MiB together, 256 MiB once unzipped: a year of waypoints is a few megabytes. Files without any trip, or a file that is neither the portal's ZIP nor its CSV, are refused, and nothing is imported.

#### What is imported

- **Trips**: their exact times, the positions at both ends, the odometer at both ends and the distance (rounded to the kilometer by the portal), and the energy used, when the portal gives it (a trip of 0 kWh over a distance has none). No place names: Runsten names the positions as it names those it reads. No state of charge: the portal gives none.
- **Tracks**: the waypoints, about one a minute while driving, with a precise position. Those of a trip, from its start to its end, make its track.
- **No charges**: the portal gives none.

What the portal gives may be shorter than the period asked for: an owner found the last month missing. Fuel, regeneration and heading are given as 0 for an electric car: Runsten leaves them out. A trip that is unreadable or out of bounds (one that ends before it starts) is left out and counted in the report; a waypoint that is, is left out alone. Importing the same files again replaces the trips by their start time; a trip given twice is imported once.

## BMW and Mini

### From BMW's charging history

BMW keeps the charging sessions of the last 30 days. When you [connect your BMW or Mini](./bmw.md), Runsten reads them with the rest, with nothing for you to do and no call beyond its daily ones, and imports those that ended before its first reading of the car as charges: a month of charges from the first day. The import is in **beta**, as BMW's support is: how BMW dates and counts its sessions is not yet checked on a real car.

#### What is imported

- **Charges**: their exact times, the state of charge the car displayed at both ends, the **energy delivered at the charger**, losses included, as BMW measured it, the energy the battery took, estimated from the state of charge and the car's capacity, the position and the odometer. Their cost is the tariff of their place on the energy delivered at the charger, with no assumed efficiency ([Places, tariffs and costs](./costs.md)).
- **Not imported**: AC or DC, and what a session cost, which BMW does not tell; trips, which BMW does not keep.

A session still running at Runsten's first reading is left to the charge Runsten reads from it. The import is made once: deleting it is final, as BMW's sessions already read are not imported again.

## Škoda

### From the Volkswagen group's data portal

Under the EU Data Act, the Volkswagen group (Volkswagen, Audi, Cupra, SEAT, Škoda) gives each owner their car's data on [its portal](https://eu-data-act.vwgroup-datahub.com/). Beside the data it sends continuously, the portal makes a **one-time export of historical data**: a ZIP file to download, which Runsten reads. It holds the charging sessions the group's backend recorded, back to several months before.

1. On the portal, sign in with your brand's account, as the car's primary user, and open the vehicle.
2. Ask for the one-time export of its data (**Get your data**). The portal says it is generally ready within 24 hours, and tells you by email; it is downloaded from the portal, never sent.
3. Download the ZIP as soon as it is ready, and leave it as it is: the portal keeps it a few days only.
4. In the vehicle's settings, under **Import**, then **Import from the Volkswagen group's data portal**, press **Choose the export**, choose the ZIP, then **Import**.

The import runs at once. A ZIP of 32 MiB at most as sent, 512 MiB once unzipped; the JSON file the ZIP holds is accepted too, within the same 32 MiB. The export names its car: one of another VIN than the vehicle's is refused. An export whose VIN is missing or masked cannot be checked: make sure it is this vehicle's.

The import follows the format of real exports their owners published, and has not yet been tried on many: tell us if yours is refused.

#### What is imported

- **Charges**: each session's charging, from its start to its stop (not the time the cable stayed plugged), the state of charge at both ends, the energy, the average power, and whether it was AC or DC. The energy is the backend's count, in steps of 0.5 kWh; the portal does not say whether it is metered at the charger or at the battery.
- **No trips**: the export holds no list of trips. Where it holds the odometer over time, it is for a few days or weeks only; Runsten does not rebuild trips from it.
- **No positions**: the export tells where neither a charge nor the car was. An imported charge has no place until you [set it by hand](./costs.md#the-place-of-a-charge); an AC one goes to the place that takes the AC charges without a position, if you marked one: check that it is the right one.
- **Left out**: a session that added nothing (a wallbox waiting for solar power, a full battery), uncounted; a session without its start or its stop, or with a figure out of bounds, counted as left out.

A session keeps the identifier the group's backend gave it. **A later export adds to an earlier one**: its new sessions are imported, those already there are replaced by themselves, and none is removed, even once the portal no longer lists it. Asking for an export every few months keeps the history whole.

#### When it fails

- **The export holds no charge**: the portal often delivers an incomplete export first, a file of a few kilobytes with the car's current state alone. Ask for it again and import the new one. When that one holds none either, the group's backend records no charging session for your car: this is the case of cars with a combustion engine, and of some electric models.
- **The export never comes**: a request may stay pending for days, or disappear from the portal without a file. Ask again; this is on the portal's side.
- **This is not the portal's export**: the ZIPs the portal makes every 15 minutes for the continuous data hold the car's state at that moment, no history. Choose the one-time export.

## Any brand

### From Aximote

Aximote, an app that logs the trips and charges of many brands, gives its history to Runsten. The import follows Aximote's documentation, and has not yet been tried on many real accounts.

1. In the Aximote app, create a personal access token (it starts with `axm_pat_`).
2. In the vehicle's settings, under **Import**, then **Add history**, paste it in **Aximote token**, then **Find my vehicles**.
3. Runsten lists the vehicles of your Aximote account. The one with this vehicle's VIN is chosen; when none has it, choose the one whose history this is: Runsten never guesses.
4. **Import**. The import goes on in the background: you can leave the page. Its progress, then its report, show in the same place.

Runsten keeps the token encrypted while the import runs and erases it as soon as it ends, whether it succeeded or not. It is never shown again, and never leaves Runsten for anything but Aximote. Revoking it in Aximote afterwards is harmless.

#### What is imported

- **Trips**: their exact times, distance, energy used and places, named as Aximote names them ("Lyon, France"). Neither state of charge nor odometer: Aximote gives none.
- **Charges**: the charging session's times, the energy charged, the average power, the cost Aximote gives, and the state of charge from the battery's energy at both ends, when Aximote gives it. Never AC or DC: Aximote does not tell, and Runsten does not guess it from the power.
- **Tracks** of the trips, when Aximote gives them: the path driven.

A trip still under way or a charge in progress is left out and counted as unfinished; fuel stops are left out without being counted. Importing again replaces what was imported, event by event.

#### When it fails

- **Aximote refused the token**: it was mistyped, revoked, or the Pro offer ended. Create another one.
- **Aximote kept failing**: try again later. When Aximote asks to wait, the import waits, then resumes where it stopped; a restart of Runsten resumes it too.

### From AAOS Logging

[AAOS Logging](https://play.google.com/store/apps/details?id=com.aaoslogging) is an app for cars with Google built-in (Android Automotive: Volvo, Polestar, Renault and others). It records each trip and the values the car gives the app (battery, range, temperatures…), and syncs them to your own Google Drive: no manufacturer account, in any country. Runsten reads that export. The import follows the format the app's developer documents ([aaos-drive](https://github.com/devmcage/aaos-drive), Drive sync V3, trip schema 17), and has not yet been tried on many real exports.

1. In AAOS Logging, turn on the Google Drive sync, and let it sync: the app writes to `AAOSLogging/<car>_<id>/Sync/V3` on your Drive.
2. Once the sync finishes, choose what to download from Google Drive.

   - **For a few days or months**, open the car's `Sync/V3/Artifacts` folder. Choose the `day-YYYY-MM-DD-….zip` or `month-YYYY-MM-….zip` files you need. Keep their original names. If Drive bundles them into one ZIP, leave it zipped.
   - **For the full history**, download the car's folder, `AAOSLogging/<car>_<id>`. Its `Sync` or `Sync/V3` folder alone works too, as do the `Commits` and `Artifacts` folders inside `V3` selected together. Runsten ignores the car's `Backup` folder.

   After a reinstall, the app gives the car a new ID and a new folder. Once you have merged the old dataset into the new one in the app, download the new folder. It holds both sets of trips with their original IDs.

3. In the vehicle's settings, under **Import**, then **Import from AAOS Logging**, press **Choose the export**. Select the individual archives together or the single ZIP from Drive, then press **Import**.

The upload can total up to 512 MiB. Runsten checks the whole selection before saving any trips. Importing the same trip again updates it by its AAOS Logging ID. Trips outside your selection stay as they are.

**Selected archives** must come from the same dataset. If two archives contain the same day, Runsten reads it once if the day files are identical. If they differ, choose just one version or download the full folder. Without the sync manifest, Runsten cannot tell which version is newest or whether any files are missing. Selected archives can complete trips Runsten observed while driving. For trips reconstructed from the odometer during a gap in readings, import the full folder so Runsten can check for other drives in the gap.

**Full exports** include a manifest. Runsten reads the newest generation and checks the size and SHA-256 of each trip archive against it. If files are missing or inconsistent, download the folder again after the sync finishes.

The export names no VIN: it is imported into the vehicle you import it from. The part shows on every vehicle but a Tesla, which has no Google built-in.

#### What is imported

- **Trips**: their exact times, the positions at both ends, the app's distance, the state of charge and the range the car estimated at both ends (the first and last samples telling them), the mean of the car's outside temperature, and the energy used, net of regeneration, when the app measured or derived it and it is positive. Measured from the car's power readings, it is the traction energy, the energy that moved the car: climate, the battery's heating or cooling and the other auxiliaries are not in it, since Android Automotive does not give them to the app, so the trip's consumption reads lower than what the battery lost (on a Polestar 2's trip, 2.53 kWh, while its state of charge fell from 80 to 73 % of 80.4 kWh, about 5.6 kWh). Derived from the battery's remaining energy, when the car gives no power reading, it is an estimate of what the battery lost, auxiliaries included. A plug-in hybrid's trip keeps neither the range nor the energy: its range counts the fuel too, and its electric energy is not all the trip used, the engine's left out. No odometer: the app's distance comes from the odometer, the GPS or the speed, and is no odometer reading. No place names: Runsten names the positions as it names those it reads.
- **Tracks**: the app's route of each trip, with its precise positions.
- **No charges**: the app records trips only.
- **Not imported, yet**: the app's other telemetry (tyre pressures, battery temperature, speed, power over the trip…) and its weather samples.

A trip the app has not closed is left out and counted as unfinished.
