---
description: "A vehicle's health in Runsten: its battery's estimated capacity, its loss while parked, its tyres and their pressures over time, its next service, its warnings, and what each brand reports."
---

# Health

The **Health** tab shows the vehicle's latest health, and, folded, the tyres' pressures over time. Under its title, one line answers first: what needs your attention, named (a tyre, the service, a warning), or that nothing the car reports needs attention; then when it was last read. It never says more: what the car does not report, or reports without a state, is not known to be fine, and which checks it reports depends on its model. A dot on the tab, from every page of the vehicle, says that something needs your attention: a tyre, the service, a warning. Runsten reads it every hour: it changes slowly.

<Screen view="health" alt="The Health tab: the battery, the tyres, the service and the warnings." />

- **Battery**: its estimated capacity, its evolution once it rests on 12 months of charges (as on the [battery page](./battery.md)), and a small line of its monthly median over the whole history, the reference capacity dashed, once two months have one. It leads to the battery page: its estimates, one by one, and their chart.
- **Loss while parked**: the charge the car lost per day while parked over the last 30 days, on stops of 6 hours or more, those with the climate running left out ([as the statistics say](./statistics.md#the-loss-while-parked)), with the power it stands for and its share of time asleep, as the [statistics](./statistics.md) give it. **See the detail, stop by stop** leads to each stop of those 30 days: what it lost, how long the car slept, in what weather. Shown when the statistics are.
- **Software**, for a car that tells its version (Tesla or Polestar ID): the version running, since when, and the update waiting for it (its progress, or the time it is scheduled for). **See the version history** leads to every version the car had, newest first, each with:
  - a link from the version number to EV Inventory for Tesla, or to the official software notes for the model and year for Polestar 2, 3 and 4 when known. Browsers that support text fragments jump to the version if it appears in the manual;
  - when the car took it: between the last time Runsten read the previous version and the first time it read this one;
  - how long the car ran it, until the next one or until now; for the first version Runsten read, at least since that reading;
  - how long its installation took, from the first reading of the car installing it to the first reading of the version, when a reading saw it installing. A dash otherwise: the car was asleep or out of reach meanwhile, and the installation's time is not known, never shown as 0.
- **Tyres**: each tyre's pressure, against the pressure the car recommends at its axle, and what the tyre pressure monitoring says of it: OK, low, very low, high, or a fault (of a sensor, or of the system).
- **Service and warnings**, in one tile: whether the service is due (not yet, soon, due, overdue), and the time and the distance left until it; then the warnings: the brake fluid, the coolant, the oil, the washer fluid, the 12 V battery and each exterior light. The active ones are named; with none active, the tile says how many checks the car reported. A car that tells neither gets one sentence.
- **Doors and windows**, last, for a car that tells them: whether it is locked and what is open, as on the vehicle's page. Never a warning: a door open while parked is no fault.
- **Pressures over time**, folded under the tiles: opened, one chart per axle: the left and right tyres, and the recommended pressure, dashed, over 7 days, 30 days or 12 months. A pressure rises as the tyres warm up while driving, and falls in the cold. The line breaks where nothing was read.

What a car does not report is said as such, never shown as fine.

## What each car tells

| | Volvo | Polestar | Tesla |
|---|---|---|---|
| Tyres | a warning per tyre, no pressure | the pressures and the warnings, when the model gives them | the pressures, the recommended ones and the warnings |
| Service | the months and the distance left | the days and the distance left | none |
| Warnings | the fluids and the lights | the fluids, the 12 V battery and the lights | none |
| Software | none | version and updates with Polestar ID when available | its version and its updates |

- A **Volvo**'s health comes from the Connected Vehicle API's tyres, warnings and diagnostics, which Runsten reads every hour already: it costs no more calls. Without a pressure, its page has no chart.
- A **Polestar**'s comes from the Data Portal's **health** domain, optional: grant it to your credential ([Your Polestar](./polestar.md)), else the page says the car told nothing of it. The Polestar 2 we have seen a response of reports no tyre; which models give their pressures is not known yet. Tell us what yours gives.

::: info History
Runsten keeps every response it reads, and reads the health from them: what it learns later of a car's format applies to the whole history.
:::

## Home Assistant

The health is published to your MQTT broker with the rest of the state: the pressures as sensors, the warnings as *problem* binary sensors ([MQTT](./mqtt.md)).
