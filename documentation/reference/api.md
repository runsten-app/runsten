---
description: "The JSON API of Runsten: signing in, the routes, units, time bounds, costs and errors."
---

# API

`runsten-api` serves a JSON API under `/api/v1`, for the web interface and for your scripts: it reads the vehicles and their events, and writes the account's settings and the costs of charges.

The API is described by an OpenAPI 3.1 document, [`api/openapi.yaml`](https://github.com/runsten-app/runsten/blob/main/api/openapi.yaml): routes, parameters, schemas, error codes, and what the fields mean, and, under `webhooks`, the bodies of the events the [webhooks](../guide/webhooks.md) post. Clients can generate their types from it, for instance with `npx openapi-typescript api/openapi.yaml -o api.ts`.

## Signing in

Every route requires a session: sign in with `POST /api/v1/session`, which sets the session cookie, and send the cookie back.

```sh
curl -c jar -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"…"}' http://127.0.0.1:8081/api/v1/session
curl -b jar http://127.0.0.1:8081/api/v1/vehicles
```

A program can send a personal access token instead, created in the settings under **API access**: `Authorization: Bearer rst_…`. A token reads what the session reads, but the session's and the tokens' routes, at most 120 requests at once then 2 per second. It changes nothing, unless it was created with **May mark the trips' purpose** (the scope `trips:mark`), which allows `PUT /api/v1/vehicles/{id}/trip-marks` alone; a token created with **May receive notifications** (the scope `notifications`) registers its device, its Live Activities and sets the notification preferences (`PUT`, `DELETE /api/v1/devices/{id}`, `PUT /api/v1/devices/{id}/live-activity-token`, `PUT /api/v1/devices/{id}/live-activities/{vehicle}`, `PUT /api/v1/notification-preferences`); a token created with **May set the charges' place** (the scope `charges:place`) sets a charge's place by hand and removes it (`PUT`, `DELETE /api/v1/vehicles/{id}/charges/{charge}/place`). **May write charger sessions** (`measurements:write`) allows the [external charger session writes](#external-charger-sessions). Any other write answers `403 insufficient_scope`.

```sh
curl -H 'Authorization: Bearer rst_…' http://127.0.0.1:8081/api/v1/vehicles
```

A request body is sent as `application/json`, but the files of an import, as `multipart/form-data`.

## Routes

| Route | |
|---|---|
| `GET`, `POST`, `DELETE /api/v1/session` | the current session; sign in; sign out |
| `GET /api/v1/vehicles`, `…/vehicles/{id}` | the vehicles, their alias, their model, their sheet (colour, specifications, the name a Tesla's owner gave it), the state of their connection (Volvo, Polestar or Tesla) and what the collector did on its latest pass |
| `GET /api/v1/vehicles/{id}/picture` | the owner's picture if present, otherwise the maker's, when `sheet.picture` is true. Use `sheet.custom_picture` as a cache key for the owner's version |
| `PUT /api/v1/vehicles/{id}/picture` | send the bytes of a [vehicle picture](../guide/vehicle-models.md#your-own-picture) as `application/octet-stream` (session required) |
| `DELETE /api/v1/vehicles/{id}/picture` | remove the owner's picture and restore the maker's if available (session required) |
| `GET /api/v1/vehicles/{id}/variants` | the catalog's variants of the vehicle's family (of its brand, for a Polestar of the Data Portal), the candidates of the recognition first |
| `PUT /api/v1/vehicles/{id}/model` | choose the variant and the onboard charger (`null` for the recognition, and for a charger not stated) |
| `PUT /api/v1/vehicles/{id}/alias` | set the vehicle's alias (`{"alias": "Pool car 3"}`, 40 characters at most; `null` removes it) |
| `GET /api/v1/vehicles/{id}/state` | the latest known values: SoC, range, odometer, position, charging, each with when it was read |
| `GET /api/v1/vehicles/{id}/trips`, `…/charges` | newest first, by pages (`limit`, `cursor`), within a period (`from`, `to`) |
| `GET /api/v1/vehicles/{id}/trips/{trip}`, `…/charges/{charge}` | one trip or charge |
| `GET /api/v1/vehicles/{id}/trips.csv`, `…/charges.csv` | the trips or charges of a period (`from`, `to`, with optional `place` and `type` for charges) as a CSV file, oldest first |
| `GET /api/v1/vehicles/{id}/charge-statement` | the charges at a `place` that started in a period (`from`, `to`, at most 93 days), oldest first, each with the charger energy (`energy_source` is `charger` for a selected reading, `maker` for the manufacturer's record, `estimate` for an efficiency estimate, or null when unknown), and their total; and, when the place's meter was read near the period's bounds, the energy it counted (`meter`), with its gap to the charges' |
| `GET` / `POST /api/v1/places/{id}/meter-readings`, `DELETE …/meter-readings/{reading}` | the readings of a place's meter, entered by the user: the index (kWh) and when it was read, at most 1,000 per place |
| `GET /api/v1/vehicles/{id}/readings.csv` | every value the vehicle reported within a period (`from`, `to`, both required, a month at most) as a CSV file, one row per value: `fetched_at`, `source`, `endpoint`, `field`, `value` ([Exporting your data](../guide/exporting.md#every-reading)) |
| `GET /api/v1/vehicles/{id}/charging` | the charge in progress, `null` when none: what it added so far, its power, its cost so far, and `read_at`, its latest reading; not an event of the list, which has it under the same `id` once over |
| `GET /api/v1/vehicles/{id}/trips/{trip}/track` | the track of an imported trip, a GeoJSON `LineString`; `404` for a trip without one |
| `PUT`, `DELETE /api/v1/vehicles/{id}/charges/{charge}/cost` | enter what a charge cost; delete it |
| `PUT`, `DELETE /api/v1/vehicles/{id}/charges/{charge}/place` | set a charge's place by hand (`{"place": "<place ID>"}`, or `{"place": null}` outside every place), whatever its position; remove it, the position deciding again. The charge tells it with `place_origin`: `hand`, or `position` |
| `GET /api/v1/vehicles/{id}/imports`, `DELETE …/imports/{source}` | the trips and charges imported from other apps, by source; delete one source's |
| `POST /api/v1/vehicles/{id}/aximote-vehicles` | the vehicles of an Aximote account, the token in the body; the one with the vehicle's VIN marked |
| `POST`, `GET /api/v1/vehicles/{id}/import-job` | import the vehicle's history from Aximote, in the background (`202`, `409` while one runs); its progress and report |
| `POST /api/v1/vehicles/{id}/imports/volvo_data_portal` | import the files of the Volvo Data Portal, at once: a `multipart/form-data` body with the `trips` file and, optionally, the `waypoints` file (32 MiB at most); the report |
| `POST /api/v1/vehicles/{id}/imports/aaos_logging` | import the export of AAOS Logging, at once: a `multipart/form-data` body with one `export` field for the full car folder ZIP or a ZIP of selected trip archives, or one `export` field per daily or monthly ZIP (512 MiB total); the report |
| `POST /api/v1/vehicles/{id}/imports/vw_data_act` | import the one-time export of the Volkswagen group's EU Data Act portal, at once: a `multipart/form-data` body with the `export` file, the ZIP the portal gives or its JSON file (32 MiB at most); its charging sessions, a later export adding to an earlier one; `no_history` for an export without a session, `no_matching_car` for another car's; the report |
| `GET /api/v1/vehicles/{id}/stats` | totals of a period (`from`, `to`) and the odometer at its ends, by `day`, `week` or `month` in a time zone (`bucket`, `tz`); the loss while parked per day and its power leave out the stops under 6 hours and those with the climate seen running, which `parked.climate_left_out` counts |
| `GET /api/v1/vehicles/{id}/parked` | the stops of a period (`from`, `to`), newest first: the parked intervals behind the statistics' loss while parked, each with its time, its loss, its power, its time asleep, its temperature, whether the climate was seen running in it more than an hour from its ends (`climate_on`, then out of the rate; false when it was seen only within that hour, as after a drive or a preconditioning) and the events around it |
| `GET /api/v1/vehicles/{id}/consumption-factors` | what weighed on the consumption of a period (`from`, `to`), in kWh/100 km against the vehicle's usual conditions: the cold, the heat, the length of the trips and their speed, each with a 90 % interval, and the rest; fitted on the vehicle's observed trips of the 24 months before `to`, from 100 of them, each factor flagged when the vehicle does not tell it or its trips do not vary enough in it |
| `GET /api/v1/vehicles/{id}/battery` | the estimated battery capacity over the whole history |
| `GET`, `PUT /api/v1/settings` | the account's currency, and the accepted ones |
| `GET`, `POST /api/v1/places` | the places, with their tariffs; create one |
| `GET`, `PUT`, `DELETE /api/v1/places/{place}` | one place; replace it whole, tariff included; delete it |
| `GET /api/v1/places/{place}/unpriced` | the place's charges that started before its tariff's first day |
| `GET /api/v1/instance` | the release the instance runs and a newer one, its map tiles (`map_tiles`: the tiles' `url` and their `attribution`, `null` when the instance has no maps, see [Maps](../self-hosting/maps.md)), and whether it sends push notifications (`notifications`) |
| `PUT`, `DELETE /api/v1/devices/{id}` | register the device an app runs on, its ID drawn by the app (`platform` `apns` or `fcm`, its push `token`, `locale`, `app_version`); remove it |
| `PUT /api/v1/devices/{id}/live-activity-token` | the token the device's push service starts a charge's Live Activity with (iOS's push-to-start token); `null`: none is started |
| `PUT /api/v1/devices/{id}/live-activities/{vehicle}` | the Live Activity the device shows of the vehicle's charge in progress (`charge`, its push `token`, `null` once dismissed): the instance updates it at each new reading, at least 50 seconds apart, and ends it once the charge is over; only figures go out. The kind `charge_live_activity` of the notification preferences turns them off for a vehicle. Revoking the access token a device registered with removes the device |
| `GET`, `PUT /api/v1/notification-preferences` | what the user is told of: the account's kinds, a default for every vehicle, each vehicle's own choice (`on`, `off`, `default`); a `PUT` sets the kinds it lists, and leaves the others. The vehicles' kinds include `not_charged` (plugged in at one of your places in the evening, the state of charge not risen by the morning; on by default), `battery_low` (parked under a threshold; on by default) and `left_open` (parked and unlocked, or a window open, for more than 15 minutes; off by default, and listed only for a vehicle whose maker reports its locks or its windows). `battery_low` carries a `threshold` in %, from 5 to 50: 20 unless set, in `vehicles_default` the value for every vehicle, in each vehicle its own, `null` when it follows the default; a `PUT` item may carry it with or without its `enabled` or `choice`, and `null` resets it |
| `GET /api/v1/charge-costs/orphans` | the entered costs that no charge takes any more |
| `PUT /api/v1/charge-costs/orphans/{cost}/charge`, `DELETE …/orphans/{cost}` | attach one to a charge; delete it |

## Charge energy

Each completed charge in the list and detail responses has an `energy` object, even when costs are unavailable. Its battery, charger and loss figures are independently nullable.

- `battery` gives the selected gain in `kwh`, its `source` (`counter`, `soc`, `power` or `import`) and whether it is `estimated`.
- `charger` gives the delivered `kwh`, including losses, from the manufacturer's history or an external session (`source` is `manufacturer` or `external`, `estimated` is false). The existing `energy_grid_kwh` keeps its historical meaning and remains nullable. Neither value establishes the share imported from the electricity grid.
- `losses` gives `kwh`, `pct` of delivered energy (0–100) and `estimated`. A missing or [incomparable measurement](../guide/trips-and-charges.md#energy-at-the-charger-and-charging-losses) yields `null`, distinct from zero loss.

Clients that also support older servers should check for `energy` before reading it. The individual energy fields remain available.

## External charger sessions

Create a token under **Settings → API access** with **May write charger sessions** (`measurements:write`). As with other personal tokens, it can read the account. Use a separate token per installation. Selected readings affect cost estimates, receipts and statements. Only grant this permission to a trusted integration. Revoke the token to stop future requests. Revocation keeps the observations already sent.

**Before upgrading.** Pause collection and finish queued writes, corrections and withdrawals at their original URLs. Keep a record of unresolved keys. A new installation UUID changes the target. Replaying a correction there can create a second observation, and a successful DELETE there leaves the original intact. If work remains after cutover, have the owner reconcile the old reading in a signed-in session using its original source, instance and key. Withdraw the old reading before submitting a replacement, then check the selected total.

**Upgrading multiple API instances.** Before enabling pairing, block charger writes and withdrawals at every entry point, including integration proxies. Drain in-flight requests and remove all older API instances from service. Reopen writes and expose installation controls only when every serving instance checks the binding. Older versions accept a token with write scope even after disconnection. Before a rollback, block these mutations again and keep them blocked until all serving versions enforce pairing. Upgrading again cannot undo changes made during a mixed rollout.

After restoring the new version, check installations before resuming uploads. An older version can revoke a personal token without clearing its binding. The installation then appears inactive. Generate a new code for the same installation and pair a replacement token.

Under **Settings → Costs → Charger installations**, choose the saved place, a name and a source (`ha` for Home Assistant). The setup code contains the place UUID, installation UUID and single-use secret separated by dots. Keep the code private. Send the secret only in the JSON body, within 15 minutes. With the new bearer token, call `PUT /api/v1/charger-installations/{source}/{instance}` with `{"place":"<place UUID>","secret":"<secret>"}`. A successful pairing returns 204. An invalid, expired or reused code returns 404.

Only a signed-in session can list installations with `GET /api/v1/charger-installations` or manage them with `POST /api/v1/charger-installations`. Send `{"action":"create","name":"Garage","source":"ha","place":"<place UUID>"}` or `{"action":"rotate","id":"<installation UUID>"}` for a new code. Rotation and `{"action":"revoke","id":"<installation UUID>"}` immediately invalidate both the old association and outstanding code. They preserve the installation ID and history. Revoke the token separately to stop its read access.

Use `{"action":"rename","id":"<installation UUID>","name":"Garage"}` to change the display name without pairing again. The `received` flag records whether a completed session has ever arrived, even outside the visible history. Removing an installation with `{"action":"remove","id":"<installation UUID>"}` ends pairing and clears its name from historical readings. Saved sessions remain.

### Live charger power

With the paired measurement token, send `PUT /api/v1/charger-installations/{source}/{instance}/power` with `{"vehicle":"<vehicle UUID>","sampled_at":"2026-09-28T23:14:00Z","power_w":7300}`. Send the sensor report time, including on an unchanged value confirmed by the sensor. Never refresh the timestamp of a cached value. A zero is a measured stop. Skip unavailable readings.

The sample must be less than 90 seconds old, no earlier than detection of the open charge and no later than server time. Its vehicle must be charging at the paired place. A 404 with `charger_rejected` means the installation must be paired again. Other 404 responses can mean there is no matching open charge and do not invalidate the pairing. Discard failed samples. For the same charge, another installation can take over when its sample is at least 90 seconds newer than the previous installation’s last report. Earlier competing reports do not replace it. Use `charge.power_at` for the vehicle power timestamp, independently of `read_at`. The newest accepted sample appears under `charge.charger_power` on the charging endpoint. Check its timestamp before presenting it as live. The sample never enters energy totals or pricing.

For an aligned estimate, optionally include `"supply":{"sampled_at":"2026-09-28T23:13:57Z","solar_w":4200}`. Send the oldest of the three sensor times. Readings must be within ten seconds of one another. Only attribute power for a single charger with solar as the only local generation and no storage. Solar watts must be between zero and the positive charger power. The balance is grid power. Omit the split on uncertainty, including simultaneous import and export. A newer sample replaces the whole estimate. The split expires independently after 90 seconds.

Unpaired tokens, including existing tokens, cannot write or withdraw sessions. Pair existing integrations again. A new installation cannot modify legacy observations. The owner can still withdraw them from a signed-in session. For completed sessions, the source, installation and place must match the pairing. Out-of-scope writes return 404.

For pairing and session PUTs, check `error.code` on a 404. On a session PUT, `charger_rejected` means the session was refused. On a pairing PUT, it means only that this attempt was refused. If the first response was lost, pairing may already have succeeded and consumed the code. Keep queued readings. Ask the owner to check the installation in Settings or with a signed-in GET before rotating. Paired shows that a binding exists without identifying its credential. If paired, retry the intended session with the original credential and key. A new code immediately disconnects the current writer. Keep pending data on an ambiguous 404 such as `not_found` from an older server or a missing route. Retry with backoff while the request is still valid. The message can change.

Use `PUT /api/v1/charging-measurements/{source}/{instance}/{key}` once a session ends. Keep the assigned installation UUID and choose a stable key per session. Use letters, digits, underscores or hyphens, at most 64 for the source and 200 for the key. Use opaque identifiers, never credentials. If the charger reuses session numbers, include the charger ID in the key.

```sh
curl -X PUT -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  "$RUNSTEN/api/v1/charging-measurements/ha/$INSTANCE/wallbox-42" \
  -d '{
    "charger": "wallbox",
    "place": "5e1f0000-0000-4000-8000-000000000001",
    "vehicle": null,
    "started_at": "2026-09-28T22:30:00Z",
    "ended_at": "2026-09-29T01:15:00Z",
    "kwh": 20,
    "resolution_kwh": 0.01,
    "coverage": "complete",
    "method": "counter_delta"
  }'
```

Use the place ID from your account and the vehicle ID if known, otherwise `null`. Give the charger identifier (up to 128 characters), a positive time interval, the delivered energy and the meter's positive resolution in kWh. Use `session` for a session total or `counter_delta` for a difference measured across that session. A period meter index cannot establish a session total. Report `partial` or `unknown` coverage if gaps, resets or interruptions prevent verifying the entire interval.

If the cable stays connected while charging stops and resumes, keep the plug-in and unplug times on the session. Optionally add `periods` to the same PUT. For example, a 12 kWh session can include this breakdown.

```json
{
  "periods": [
    {"started_at":"2026-09-28T18:35:00Z","ended_at":"2026-09-28T18:50:00Z","kwh":5},
    {"started_at":"2026-09-28T19:05:00Z","ended_at":"2026-09-28T19:27:00Z","kwh":7}
  ]
}
```

Send 1 to 512 ordered, non-overlapping periods within the session. Each must have a positive duration at microsecond precision and positive metered kWh. Their sum must equal the session total (within 0.00000001 kWh). Use the meter's resolution for the session. Omit idle time. Mark the whole session partial if gaps could hide delivery. Keep the same key on retries and include the full breakdown on corrections. Omitting `periods` restores the original strict session matching.

Runsten groups periods by the completed charges they overlap. A period shared by multiple possible charges blocks automatic attribution to those charges. The first and last delivery boundaries must fall within the vehicle’s respective start and end bounds, allowing up to three minutes on either side for reporting delays. The allowance never creates an overlap or relaxes the comparison for charging losses. A long tail of continuous delivery can therefore prevent a match. A separate period after charging stays unassigned.

When a session splits across charges, each charge shows only its own total and delivery times. A driver can only choose a whole reading. Runsten keeps supply intervals wholly contained in the selected periods and drops the session-wide valuation on a split. Uncertain supply stays unattributed.

Use one writer per key and finish retrying a request before sending a correction or withdrawal. The last write wins. A delayed PUT can overwrite a correction or restore a withdrawn session, and a delayed DELETE can remove a replacement. Retry after a timeout only while the intended state is unchanged. To correct it, replace the whole body at the same URL. To withdraw it, send `DELETE` to that URL. Both return 204, including a repeated deletion. An unknown place or vehicle, including one in another account, returns 404. The account export includes `charging_measurements`, even before a charge exists. Deleting the place, the explicitly named vehicle or the account removes its measurements.

Runsten never creates a charge from this input. It checks all overlapping completed charges at the effective place, including places set by hand, across vehicles, pages and periods. A vehicle ID restricts the search to that vehicle. Intervals that only touch do not overlap. The decision is recomputed after corrections, late arrivals, place changes and rebuilds.

A charge in progress has no final interval yet. It enters the comparison once completed, so an earlier match can become ambiguous.

Read `energy.measurement_reason` on a completed charge.

| Reason | Decision |
|---|---|
| `unavailable` | The external lookup failed. The charge still shows its original figures. Retry the read later. |
| `none` | No external session overlaps at this place for this vehicle. |
| `incomplete` | Coverage is uncertain or the boundaries fall outside the car's respective start and end bounds. Separate PUT keys are never added. |
| `ambiguous` | More than one charge could own the observation. It stays unassigned. |
| `matched` | One complete session or an unambiguous group of its delivery periods covers the charge. |
| `duplicate` | Complete candidates agree on the total and supply attribution. The first by source, instance and key supplies it once. |
| `conflict` | Complete candidates disagree. If only supply differs, the shared delivered total remains available without a tariff estimate. |
| `confirmation` | A previous link is uncertain. Check the observation before confirming. |
| `chosen` | The driver selected a complete reading for this charge. |

If charger readings cannot be checked, a receipt preview returns `unavailable` with no candidates for each affected line. Retry those lines later. Other lines can still be confirmed. A trip whose price depends on a fallback tariff has a null cost and is counted as unpriced in the printable report. CSV exports fail if the missing readings could change a tariff amount, including when the charger was the only source of energy. A statement can still use valid period meter indexes for reimbursement. It counts affected charges as unknown and omits the gap to the meter. Without usable indexes, retry the statement after the readings recover.

Only complete, unambiguous candidates compete for automatic selection. For `matched`, `chosen` and `duplicate`, `energy.measurement` gives the selected identifiers, interval, method, resolution and coverage. Otherwise it is `null` and the manufacturer's figure remains available when present. Statements use delivered energy. With a complete supply split, tariffs and receipt matching use only the purchased share. It includes losses. The manufacturer field `energy_grid_kwh` stays unchanged. Corrections and withdrawals affect calculations on the next read. Entered and imported amounts retain priority.

### Driver readings and choices

`energy.measurements` lists overlapping candidates with an account-local `id`, `kwh`, `origin` (source, installation, key, charger, times, coverage, method and resolution), `selectable`, `chosen` and `confirmation_required`. A driver's reading has method `manual` and uses the charge's outer bounds. Its source `@manual` is outside the integration key alphabet. The selected total uses charger source `external` for both integrations and manual readings.

With a session cookie, send `POST /api/v1/vehicles/{vehicle}/charges/{id}/measurements` with the charge's current `start.after`, `end.before` and place ID (empty string outside saved places). For example, to enter or correct a reading without a price:

```json
{
  "action": "save",
  "started_after": "2026-09-28T18:20:00Z",
  "ended_before": "2026-09-28T21:56:00Z",
  "place": "",
  "id": "",
  "kwh": 30.25,
  "resolution_kwh": 0.01
}
```

For the other actions, send the candidate's `id` and set both numeric fields to `null`. Use `remove` for a manual reading, `choose` for a selectable total or `undo` for the current choice. When `confirmation_required` is true, use `confirm` only after verifying the new link. This also updates a manual reading's interval and place. A choice applies to one vehicle and one window. An integration correction changes the candidate ID and requires fresh confirmation of a previous choice. Identical retries keep the ID. A pending choice can be undone on the original vehicle. The API refuses an edit when several charges share the proposed vehicle, place and window. Undo restores automatic matching. Success returns 204. On 404, reload the charge and verify the window, place and candidate before retrying. Integration tokens cannot make these edits.

`GET /api/v1/charging-measurements/sources` groups visible external sessions by place, charger, reporting service and installation. The charger number is local to this response. Unknown device and service names become `other`. `first_observed_at` is the earliest visible session start, clipped to the history limit when a session crosses it. The latest session supplies coverage, `ended_at` and the optional vehicle ID. These times describe observed activity and cannot establish when a charger was installed or retired. `received_at` is the latest insert or correction among retained sessions, null when unknown. Replaying a session unchanged leaves the timestamp alone.

`GET /api/v1/charging-measurements/unassigned` lists observations currently supplying no charge, even if no charge overlaps. For a partially assigned session it returns the remaining kWh and the span of the remaining periods. The account’s history limit excludes observations with `ended_at` at or before `history_from`. Pass `next` as `?cursor=…` until it is empty. Each batch checks up to 100 observations, so `items` can be empty before the end. Selection flags apply only in charge context. Each session’s `targets` lists the vehicle and charge IDs where a driver can select it.

### Grid and solar supply

Add an optional `supply` object to the completed session PUT. For example, a 20 kWh session may include the following split.

```json
{
  "method": "reported",
  "storage_or_other_generation": false,
  "valuation": { "currency": "EUR", "amount_minor": 180 },
  "intervals": [
    {
      "started_at": "2026-09-28T11:00:00Z",
      "ended_at": "2026-09-28T13:00:00Z",
      "grid_kwh": 6,
      "solar_kwh": 14
    }
  ]
}
```

Use `reported` for direct measurements. Use `estimated` for a local calculation on aligned intervals with a single charger, no storage and no other generation. At each instant subtract household demand excluding the charger from solar generation, clamp the surplus between zero and charging power, then integrate. Keep household traces local. Set `valuation` to null if the source provides no amount.

Send up to 288 non-overlapping intervals in chronological order inside the session. Omit gaps. Include only known quantities, with a combined total at most the delivered energy. Split intervals at price changes, including local midnight when tariffs change. Replacing the session without `supply` removes the split. During an upgrade or rollback, route writes only to compatible servers. The database rejects older servers replacing attributed observations or tariffs with feed-in rates.

Set `feed_in_per_kwh` on each applicable place tariff version, in major currency units with up to five decimal places. Zero means no export compensation. On replacement, omission preserves the rate for the same `valid_from` date. Send `null` to clear it. A new date without a rate has unknown compensation. Removing a version removes its rate. If two readings agree on delivery but disagree on supply, the delivered total stays available. Choose a reading to price the charge. Receipt matching uses grid purchases for a complete split. An uncertain split cannot confirm a receipt with billed kWh. Read the selected split at `energy.supply` and period sums at `charges.supply` in statistics totals and buckets. A null split means no supply data. See [Solar charging](../guide/costs.md#solar-charging) for the calculation.

The charge statement flags a failed charger lookup with `readings_unavailable`. In that case the period meter is the only valid reimbursement basis. A successful response with no measured sessions and `readings_unavailable: false` is an ordinary empty selection.

## Charge filters

In stats totals, buckets and their charge type groups, `charger_kwh` sums known charger energy, rounded per session to two decimal places. `measured` and `estimated` count sessions. Subtract both from `count` to get the number with unknown energy. The charge CSV appends `charger_kwh` and `energy_source` (`charger`, `maker` or `estimate`), both empty when unknown. The original `energy_grid_kwh` column still holds only the manufacturer's reading.

In stats totals and buckets, `charges.charger` is null without a charger reading or manufacturer total. Its `delivered_kwh` covers `sessions` charges. Only `comparable` of them contribute to `comparable_kwh` and `losses_kwh`. Divide losses by comparable energy only when it is positive. The `estimated` flag marks an estimated battery gain in this subset.

`charges`, `charges.csv` and the charges in `stats` take the same filters. Combine `type=AC` or `type=DC` with a place ID, `outside`, `no_position` or `elsewhere` in `place`. Either filter can be used alone. `elsewhere` combines `outside` and `no_position`. AC includes unknown types, as in [the cost of a trip](../guide/costs.md#the-cost-of-a-trip).

Older servers silently ignore `type`. Before relying on it, check the OpenAPI document for the **deployed release**. If the version is unknown, try `GET /api/v1/vehicles/{id}/charges?type=invalid&limit=1` on a vehicle you can read. A supporting server returns HTTP 400 with `invalid_parameter` for `type`. A successful response means the server ignored the filter. Repeat the check after a rollback.

## Conventions

- **Units are in the field names**: `_km`, `_m`, `_kwh`, `_pct`, `_w`, `_kw`, `_s`; `_minor` in minor units of the account's currency (cents), `price_per_kwh` in its major units.
- **Times** are RFC 3339 in UTC. Trip and charge times are bounds: `start.after`, `start.before`, `end.after`, `end.before`. `reconstructed` marks the events that were never seen.
- **Imported events** come in the same lists as the derived ones, with `imported: true`: trips and charges another app (Aximote, the Volvo Cars app) or Volvo Cars' Data Portal cut from its own readings, before Runsten read the vehicle. Their times are exact (`after` equals `before`), and their ID is their source and their ID there, `aximote:8812`. `sources` tells where every event comes from: the sources of a derived event's readings (`volvo`), or the app of an imported one.
- **Unknown is `null`**, never zero.
- **Energies** are estimates: ΔSoC × `capacity_kwh`, with `capacity_source` `catalog_net` (the net capacity of the variant) or `api` (the capacity the car reports, a Volvo's).
- **Durations** are `{"min", "max"}` in seconds.
- **A cost** is `{"currency", "min_minor", "max_minor", "source", …}`, `min_minor = max_minor` when it is one amount; `source` is `tariff`, `entered`, or `imported` (what the app of an imported charge says it cost, in the account's currency).
- **An event is dated by its `start.before`**, the first instant it had certainly started (a reconstructed event's, the reading that revealed it): the lists are ordered by it, newest first, and the statistics count each event once, in the interval that holds it; a sum's `_unknown` companion counts the events that lacked a value. At most 400 intervals; `tz` is an IANA time zone, `UTC` by default.
- **Errors** are `{"error": {"code": …, "message": …}}`.
