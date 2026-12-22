---
description: "Read the trips and charges of your car in Runsten: times as ranges, reconstructed events and estimated energies."
---

# Trips and charges

The **Trips** and **Charges** tabs list the events of a period, by day, newest first, under a line of totals: "3 trips started in the period · 73 km · 18.8 kWh/100 km (estimated)". Each line names where the event happened when a place or an address does: a trip from where to where, a charge where it took place. With a currency, a trip shows on its right what it cost, and below it its cost per 100 km ([The cost of a trip](./costs.md#the-cost-of-a-trip)). The period stays in the address of the page: a link to it opens the same list. Above each list, its CSV files: the events of the period, and every value the car reported over it ([Exporting your data](./exporting.md)).

<Screen view="trips" alt="The Trips tab: the trips of a period, by day, under their totals." />

## Where the car went

Under the totals, the **Trips** tab draws the period on a map: where its trips started and ended, and a line between two spots for the trips between them, thicker the more often they were driven, either way. A month shows the daily commute as one thick line, a year the whole area the car drives in. The ends within a place's circle are that place; the others are gathered around the same address (within 250 m). Runsten reads where a trip starts and ends, not the road it took: the lines are straight. Below the map, the journeys made more than once, the most frequent first, with their trips and their distance. A trip without a position (a reconstructed one) is counted apart. The map is the API's `GET /vehicles/{vehicle}/trip-map`.

## The purpose of a trip

A trip made for work has to be declared: a mileage allowance, a company car's private use, an expense report. Each trip can be marked **Business**, **Commute** or **Personal**. Commute, the way between home and work, stands apart from Business: each country counts it its own way, as business in some, apart from it in others (a German logbook lists it on its own), so Runsten keeps it apart and leaves the sum to you.

- **By hand**: the button on the right of a trip in the list, or the **Purpose** card of its details. **Select**, above the list, puts a box before each trip, to mark several at once. A trip can also be marked **None**: it then has no purpose, whatever the places say.
- **By a place's rule**: a place gives the trips to or from it a purpose ([Places, tariffs and costs](./costs.md#places)), either those that **end** there (the way there, not the way back) or those that **start or end** there. "Trips ending at *Office* are Commute" marks every morning's drive at once. A trip marked by hand keeps its mark: the rule only marks the others, and says so ("auto", "From the rule of Office"). Only the rules that apply to a trip count: a rule on its end, and one on its start if that rule takes the trips starting there too. When two that apply disagree, the trip gets none: it is left for you to tell. Marked by hand, a trip can go **Back to the rule**.

A mark is yours, not derived: rebuilding the trips keeps it. Beside the period, the list keeps the trips of one purpose (or those **Unmarked**), its CSV file too, and the totals split the period's distance and cost by purpose. **Report** opens the period's trips of that purpose as a page to print, or to save as PDF from the browser: each trip with its date, where it started and ended, the odometer at both ends, its distance and its cost, and the totals.

## Charges by place

Beside the period, the **Charges** tab chooses a place: one of your places, **Elsewhere** (a position outside every place), **No position**, or both together (**Elsewhere or no position**). You can also filter by **Charging type**, with or without a place. AC includes charges whose type is unknown, as in the cost of a trip. The list, its totals, its chart and its CSV file use the same filters: "at home, over the last three months, 412 kWh for €61.20 – €64.80". A charge without a position is at the place that takes those, if you marked one ([Places, tariffs and costs](./costs.md)), never a DC one. A charge whose place you set by hand counts at that place, or **Elsewhere** when set outside every place ([The place of a charge](./costs.md#the-place-of-a-charge)). The place and charging type stay in the address of the page, with the period; in the statistics, selecting a place's bar opens the same list.

## A statement of the charges at home

An employer may refund the charging of a company car at home by the kWh, at a price it sets or the country publishes. **Refund statement**, above the **Charges** list, opens the charges of one place over a month or a quarter as a page to print, or to save as PDF from the browser: each charge with its date, its start and end, and the energy delivered at the charger, then the total. Enter the refund's **Price per kWh**, a different one for each period if it changes: the statement gives the amount, the total energy at that price, in your currency. It opens on the place chosen in the list and on the last month over; the place, the period and the price stay in the address of the page.

A charge is in the period it started in, never in two. The place of each charge is the one the list and the statistics give it.

The compact statement lists the date, times and energy. A note flags estimates. **Show energy source** adds a column per session. **Show calculation details and efficiency** explains estimates and shows the efficiency used, even without the source column. The browser remembers these options and leaves the controls off the printed page.

If the charger readings cannot be retrieved, only a valid period meter can support a statement. Retry before printing a measured-only statement.

**Measured charges only** keeps charger and manufacturer readings and calculates the refund on their sum. It excludes estimates, charges with unknown energy and the whole-period meter, which may include excluded sessions. Turn this option off to use the period meter again.

**Runsten does not verify meter certification.** Runsten uses the selected charger reading first, then the maker’s total when available (BMW or Mini). Otherwise it uses an estimate based on the energy the battery took over the charging efficiency, the place's or else 88 % in AC ([Places, tariffs and costs](./costs.md)). An estimate may differ from a meter's reading by a few percent; a place's efficiency closer to your charger's narrows it. A charge whose energy is unknown is listed, and left out of the total.

### A certified meter's readings

Where your employer or your country asks for a certified (MID) meter's readings, the charger's or a dedicated one, enter the meter's index, in kWh, with the date and time you read it: at any time on the place's page, under **Meter** (**Settings**, the place, then **Meter**), or from the statement, under **Meter readings (optional)**. The statement needs one near the start of the period and one near its end, at most 7 days away. Runsten takes the reading closest to each bound, and the statement then gives the meter's two readings, the energy it counted between them, the charges' total beside it and the gap between the two; the amount is on the meter's energy. The readings are yours, as you typed them: the statement says so.

The gap is expected to be small. The meter counts more when another vehicle charged at the place, when a charge was missed or its energy is unknown, or when the readings were taken a few days off the period's bounds; it counts less when an estimate's efficiency is too low. An index lower at the end than at the start (a meter replaced, a reading mistyped) gives no meter's energy, and the amount goes back to the charges' total. A reading is kept for the place, not for one period: the one at the end of a month is also the start of the next.

## Reading the times

The car is read every few minutes, never continuously. So a time is the two readings around it:

- **"06:55–07:01 → 07:40"**: the trip started between 06:55 and 07:01, and ended at 07:40. Two readings up to two minutes apart give one time, the nearest minute to their middle: two neighbouring minutes would tell nothing worth reading.
- **A Tesla** parked a few minutes is left alone for 15 minutes, so that it may fall asleep: reading it keeps it awake and drains its battery. A trip started meanwhile is seen at its first reading on the way, and its start spans the window: "20:35–20:50".
- **A duration** is every value those bounds allow: "38–45 min".
- **A trip that never moved**, the car put in drive and back without its odometer or its position changing (to unplug, say), is not a trip.
- **A reconstructed event** was never seen: the car drove or charged while nothing could be read (an outage, an exhausted quota), and the odometer or the state of charge revealed it afterwards. It says so, "Happened between 12:00 and 13:00", and has no duration.
- **The day of an event** is the day Runsten knows it had started: the first reading that saw it under way, or, for a reconstructed event, the reading that revealed it. A car out of reach overnight (an underground car park) is last read in the evening, and its morning trip reads "6 Dec 2026, 23:49 – 7 Dec 2026, 06:58 → 06:59" under the morning's day, its earliest start told with its date. The details, the timeline, the report, the statement and the statistics put it on that same day.

A value the car did not give says **Unknown**, never 0.

## Imported trips and charges

A vehicle's history may start before Runsten read it: trips and charges imported from another app ([Importing your history](./importing.md)) are marked with it, "Imported from Aximote", "Imported from the Volvo Data Portal" or "Imported from AAOS Logging". Only what started before Runsten's first reading of the vehicle is listed as imported, so they never duplicate the events Runsten saw. Their times and figures are the app's own: one time at each end, never a range, and the energy and cost it gave, when it gave them. A charge's cost is the app's when it is in your currency, else its place's tariff's.

An imported trip with a track draws it on its map, where your instance shows maps and you have not hidden them; otherwise, as a trip Runsten read, it has its two ends only: Runsten draws no track of the trips it reads.

A trip Runsten read can also be **completed** by an app that recorded it in the car, imported later ([what came after](./importing.md#how-an-import-works)): it says so, "Completed by AAOS Logging", shows the app's exact times instead of its windows, and draws the app's track. Its distance, energy and state of charge stay Runsten's, read from the car: the app may measure its distance another way, and differ by a little.

They count in the lists and the statistics like the others. The vehicle's settings list them by app, in **Import**, and delete one app's at once; what Runsten read stays.

## Energies

The **Charges** total, its chart and the charge CSV use [energy at the charger](./statistics.md#charging-totals), including losses. For the same sessions, the total matches the sum of the lines on the reimbursement statement. A separate period meter can still determine the refund.

The battery estimate for a trip or charge uses the change in state of charge times the battery's capacity. Runsten uses the net (usable) capacity of the vehicle's model when it knows it, else the capacity the car reports, if it reports one ([Vehicle models](./vehicle-models.md)). Each trip and charge tells which.

A Tesla also measures the energy that goes into its battery during a charge: the charge shows it first, measured by the vehicle, beside the two estimates.

### Energy at the charger and charging losses

The charger delivers more energy than the battery usually gains. A maker's charging history can tell Runsten how much the charger delivered, including losses. This figure alone cannot tell you how much electricity came from the grid or from solar panels.

Under **Charger readings** on a completed charge, enter the total shown by the charger in kWh, including losses. Use the energy for this session only. A cumulative meter index belongs under [Meter](./costs.md) on the place's page. You can save the reading without a place, a price, a currency or a known battery gain. Change the number and select **Update reading** to correct it, or **Remove reading** to delete it. A selected reading updates the tariff estimate. Entered and imported amounts stay unchanged.

A charger can also report a [completed session through the API](../reference/api.md#external-charger-sessions). Runsten selects a complete, unambiguous total at the charge's place even if it arrives later. It never adds that total to the maker's figure. The API explains which figure it used and why. Corrections and withdrawals update the tariff estimate and the prices used for subsequent trips.

Compare the times, sources and coverage below the energy figures. When totals disagree and you have not chosen a reading, Runsten keeps the maker's figure if available. Your choice takes priority until you undo it or the link needs confirmation. **Use this reading** selects one complete total for this charge. **Undo choice** restores automatic matching and keeps the readings. A partial session cannot supply the total.

Runsten checks the link again after rebuilding the history. A change to the detection time alone keeps it. If the time window or place changes, or an integration corrects the chosen reading, check the old reading against the new charge before selecting **Confirm for this charge**. For a split charge, only confirm if the total belongs to that part alone.

Open **Settings → Costs → Charging data sources** to see which chargers and services reported sessions at each place. The latest session and the last update can differ when a service corrects an older reading. After 30 days without a session Runsten flags the gap. A car that charges elsewhere can have a quiet charger at home. Paths appear after their first reading and disappear when no readings remain in your history. The service name tells you who sent the reading. Only a separate [energy breakdown](./statistics.md#energy-sources) tells you how much came from solar panels.

Under **Settings → Costs → Unassigned charger sessions**, select **Show sessions** to see unused readings, including those received before a charge was found. To resolve a conflict, select **Review charge**, then **Use this reading** beside the correct value. The conflicting readings appear automatically in the editing section. A session on its own never creates a charge.

Runsten uses the vehicle's battery counter when available. Otherwise it estimates the gain from the change in state of charge. For a rise of less than two percentage points, it prefers the integrated charging power if available, or the energy supplied by an imported record.

For example, if the charger delivered 20 kWh and the estimated battery gain is 17.6 kWh, **estimated charging losses** are 2.4 kWh, or 12% of the energy delivered. Runsten only compares the figures when the first session starts and the last session ends within the car's respective time bounds. For a gain estimated from the state of charge, the starting and ending levels must also match those in the maker’s history. If the car first reports its level partway through a charge, the missing gain would otherwise look like a loss. Losses stay hidden if either figure is missing, the charger total is zero or the gain falls outside the range from zero to the charger total.

### Connect a charger through Home Assistant

With the [Runsten integration for Home Assistant](https://github.com/runsten-app/runsten-homeassistant#optional-charging-measurements) and an HTTPS connection, you can share completed sessions from a dedicated charger. You need two sensors from that charger. One measures cumulative energy, the other stays on while the cable is connected, even during a pause.

1. In Runsten, open **Settings → Costs → Charger installations**. Choose the saved place, name the charger and use `ha` as the source. Create a pairing code.
2. In the integration options in Home Assistant, enable **Share completed charging sessions**, choose both sensors and enter the **Pairing code** within 15 minutes.
3. After you unplug, open the completed charge in Runsten and check **Charger readings**. If the reading is missing, check **Settings → Costs → Unassigned charger sessions**.

You can rename a charger before or after its first session. The name follows it on charge details. Disconnecting stops new readings. Removing also forgets the name while keeping completed sessions.

For live power, select the connected vehicle and a dedicated power sensor in Home Assistant and enable live sharing. Runsten shows charger power only when the vehicle has an open charge at the installation’s saved place. If the place is unknown or different, only vehicle data appears. The ring around the car shows the latest battery percentage when available. The vehicle and charger each show their own power and measurement time. The line moves only while the charger reports fresh, positive power during an active charge. The flow moves briefly, then stays still. With reduced motion enabled, it stays still throughout.

For a single charger with solar panels, no storage and no other generation, you can also enable the live solar estimate. Select separate grid import and export power sensors in W or kW. Home Assistant gives the house priority and shares only the estimated allocation to the charger. Runsten hides the split if readings expire, are missing or disagree. The live split never changes the final session totals or costs. A charger reading stops being live after 90 seconds and a vehicle reading after three minutes. A timestamped value can remain visible during a pause or outage. These readings in kW do not replace the completed session in kWh.

If the integration offers **Estimate solar charging locally**, you can also select separate cumulative grid import and export meters for the whole property, including the charger. Use this only with one charger, solar panels, no home battery and no other generator. Version 0.2.0 shares the total only.

Home Assistant gives the house priority in each interval with aligned readings. If the charger delivers 200 Wh in one interval and the property imports 60 Wh without exporting, the remaining 140 Wh (70%) count as solar. Home Assistant adds up these estimates across the session. The household readings stay local. Gaps and ambiguous intervals leave part of the charge unattributed.

Other integrations can send the same [grid and solar breakdown](../reference/api.md#grid-and-solar-supply) directly. Runsten uses it to calculate [solar savings](./costs.md#solar-charging) when the energy breakdown and tariffs are complete.

For a separate example, suppose the charger delivered 20 kWh entirely from the grid and the battery gained 17.6 kWh. A flat tariff of €0.25/kWh gives a charge cost of €5. If this is the only priced charge in the previous 30 days, a [trip](./costs.md#the-cost-of-a-trip) using 8.8 kWh costs €2.50. The price includes the energy lost during charging.

## A charge

<Screen view="charge" alt="A charge at home: its energy, its place and its cost." />

A completed charge starts with its energy and cost. The bar highlights the gain between the first and last known battery levels. When a tariff gives a single amount for an unsplit charge, the average price uses the rounded cost divided by the billed energy. It can differ slightly from the tariff. A complete grid-only breakdown needs just one line. Without a breakdown, Runsten leaves the source unknown.

Below these figures, the curve shows power and state of charge over time when readings are available. The details include the charging times and type (AC or DC). For a car that tells its current (a Tesla on AC, a Polestar), it shows the highest current read during the charge and, for a Tesla, the phases it drew on: a charge on three phases from one on a single phase. A Volvo tells neither. See [Places, tariffs and costs](./costs.md).

## A charge in progress

While the car charges, the **Charges** tab shows the charge first, under **Now**, marked **In progress**: since when, the state of charge from its start to now, the energy added so far and, at a place with a tariff, its cost so far. It leads to its details, which the vehicle's page links to as well, under **Charging**, read again every minute: the power now, the energies so far, the cost so far and the charge curve up to the latest reading. It is not yet a charge of the list: the totals and the statistics count it once it is over. Then the same page shows the charge as it ended, with its end and its duration, without leaving it.

If nothing has been read for 15 minutes (the collector stopped, or lost the car), it no longer says **In progress** but **Readings stopped**, and when it was last read: the charge may have ended since, unseen. It shows the charge as it was at that reading, never as if it went on.

A charge that stops with the cable still connected, and starts again before it is unplugged, is one charge: a solar charge, which stops and starts again with the sun, or a charge the car tops up later. Until it starts again, it shows as ended where it stopped. Unplugged, driven, or stopped for 24 hours or more, the next charge is a new one.
