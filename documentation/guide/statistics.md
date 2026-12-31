---
description: "Distance, consumption, energy charged and cost by day, week or month, and how Runsten counts each event."
---

# Statistics

The **Stats** tab shows the totals of a period, this month by default, a shortcut or any dates, and charts by day, week or month:

- the distance and the driving time;
- the odometer at the end of each interval;
- the consumption;
- the energy charged, by AC and by DC;
- with a currency, the cost of the charges: the lowest cost, with its uncertainty up to the highest;
- with a currency, the driving cost and the cost per 100 km: what the period's trips used, each at the price of the kWh of the 30 days before it ([The cost of a trip](./costs.md#the-cost-of-a-trip)). It differs from the cost of the charges when a month charges and the next one drives;
- the charge lost while parked, with the power it stands for and, for a car that tells it, the share of the time it slept;
- what weighed on the consumption: the cold, the heat, the length of the trips and their speed, each against the car's usual conditions ([below](#what-weighed-on-the-consumption)).

<Screen view="stats" alt="The Stats tab: distance, consumption, energy charged and cost, by day." />

Most bars open the trips or charges of their interval. A place's bar opens the charges of that place over the period ([Charges by place](./trips-and-charges.md#charges-by-place)).

## Charging totals

In the charging view, choose the whole period or one interval to inspect its energy and costs. The energy total and the AC/DC chart use the energy at the charger, including losses. Runsten uses the selected charger reading first, then the manufacturer's total, then an estimate from the battery gain and charging efficiency. Each session is rounded to 0.01 kWh before adding it up, as on the reimbursement statement. The counts show how many sessions were measured, estimated or missing. Missing values are excluded. The cost excludes unpriced charges and shows how many are missing.

Runsten compares battery gain and delivered energy only for sessions with matching measurements. The loss percentage divides the sum of those losses by the energy delivered on those same sessions. When any gain is estimated the loss is marked as estimated. Without a source breakdown, select a bar in the delivered energy chart to see its interval.

## Energy sources

When a selected reading includes an energy breakdown, **Energy sources** shows grid, solar and unattributed energy in stacked bars. Select a bar or choose a day, week or month from the list to see its figures and any known savings. Choose **Whole period** to return to the totals.

The session count shows how many charges contributed to the chart. If readings agree on the total but disagree on its source, the chart includes that session with all its energy unattributed. The solar percentage includes unattributed energy in its denominator. A gap means there is no breakdown for that interval.

## Consumption by outside temperature

For a car that tells its outside temperature (a [Tesla](./tesla.md#its-temperatures)), the driving view adds the consumption of its trips by band of 5 °C, from the coldest band holding a trip to the warmest: an electric car uses more in the cold, heating its battery and its cabin. Point at a band to see its trips, their distance and their average speed: a winter in town and a summer on the motorway differ by more than the temperature, and the speed tells them apart. The speed is a range, from its lowest to its highest, since the times of a trip are known within the minute Runsten reads the car. The table under the chart, for screen readers, holds the same figures.

Each trip counts in the band of its average outside temperature. A trip without one is left out, and the chart says how many: one Runsten did not see (found from the odometer), an imported one, or one recorded before Runsten kept the temperature, until the instance rebuilds its trips and charges. So is a temperature below -60 °C or from 70 °C, taken for a wrong reading. A Volvo or a Polestar tells no temperature: their statistics have no such chart.

## What weighed on the consumption

Below the charts by day, week or month, the driving view explains the period's consumption: from what the car usually uses, what each factor added or took off, in kWh/100 km, down to what it used over the period.

- **Usual for this vehicle**: its consumption in its usual conditions, those of its trips of the 24 months before the end of the period.
- **The cold (and the season)**: degree by degree below 15 °C.
- **The heat (air conditioning)**: degree by degree above 25 °C.
- **Trip length**: each trip pays a fixed cost, warming its cabin and its battery, which weighs more on a short one.
- **Speed**: the air's drag, which grows with the square of the speed.
- **The rest**: what the factors do not tell (below).
- **This period**: what the car used.

Each factor is compared with the car's own usual conditions, not with an ideal: a month with its usual share of cold costs nothing for it, even in Norway, and a milder one shows a gain. Its figure is what it added (+) or took off (−), all else equal: "the cold: +3.1" means that, had the month been as warm as usual, with the same trips at the same speeds, the car would have used 3.1 kWh/100 km less. The usual consumption, plus each factor, plus the rest, is the period's consumption, to the rounding of each figure.

### The uncertainty

Each factor comes with its 90 % interval: "between +2.9 and +3.3, 9 times out of 10", drawn as a thin line across its bar. One that holds zero reads **No visible effect**, its bar grey: the factor's weight cannot be told from none over this period. It is shown all the same, never hidden. The rest has no interval: it is what is left.

The length of the trips and their speed move together, short trips being slow in town: when one is a cost and the other a gain, they offset each other, and the card puts them on one line, with their joint interval, narrower than the two added up.

### How it is computed

The weights are fitted on the car's own trips of the 24 months before the end of the period (the history your account sees, at most), never on other cars': a weighted least squares fit of each trip's consumption on its four conditions together, each trip weighing by its distance, as it weighs in the consumption of a period. Fitted together, each factor's weight is its own, the others held: winter trips are often shorter too, and the cold is not charged with what their length costs. The intervals allow for trips whose consumption scatters more than others (heteroskedasticity-consistent, HC3).

A factor's figure is then its weight times the gap between the period's average of its term and the usual one, both averaged by distance. The terms are what the fit weighs: the degrees below 15 °C (none above it) for the cold, the degrees above 25 °C for the heat, the square of the speed, and the inverse of the distance, a fixed cost per trip. The card writes under each factor the plain means of its condition, which tell the direction ("-1.8 °C on average, 9.4 °C usually"); the figure rests on the terms: a month of 15 °C every day and one of 5 °C then 25 °C both average 15 °C, but only the second has degrees below 15 °C, and so a cost of cold.

A trip's speed is its distance over its duration, known within the minute Runsten reads the car: it is unknown when the duration's bounds are more than one and a half times apart, or below 5 km/h (a trip that mostly waited), and such a trip then weighs nothing in the speed.

### Which trips count

A trip counts when:

- Runsten saw it driving: a trip found from the odometer alone may hold several, and has no duration nor temperature; an imported one takes its energy from another application's estimate;
- its energy and its distance are known, and it covered 2 km at least: shorter, its consumption would be the rounding of the state of charge;
- the car did not charge in the middle of it: its energy would not be the drive's;
- from 10 km, it used between 3 and 60 kWh/100 km: beyond, a reading is wrong. A shorter trip is kept whatever its consumption: a cold start may really use that much, and leaving the costly ones out would hide what the warm-up costs. For the same reason no trip is left out for a small change of its state of charge.

It takes 100 such trips over the 24 months: until then, the card says how many there are. A period needs 10 of them over 100 km: fewer, its consumption scatters more than the factors weigh, and the card says the period has too few trips. The card says over how many of the period's trips it explains the consumption, which may differ a little from the tile's: the tile counts every trip.

### When a factor has no figure

- **Not told**: the cold and the heat need the outside temperature, which only some cars tell (a [Tesla](./tesla.md#its-temperatures)); a Volvo, a Polestar, a BMW or a Škoda tells none. When fewer than 80 % of the trips tell it, the temperature is no factor, and what it weighed stays in the rest; when more do, the trips without it are left out. No weather service fills it in: the trips' positions never leave your instance.
- **Not enough variety**: a factor's weight shows in trips that differ in it. The cold needs 20 trips at least below 15 °C and 20 above; the heat 20 above 25 °C and 20 below; the length of the trips 20 under 10 km and 20 over 20 km; the speed, 40 trips at least whose speed is known, their speeds spread over 15 km/h at least between their quartiles. A car that has seen no winter yet has no cost of cold; in a mild climate, the heat will mostly read so. What such a factor weighed stays in the rest.

### What it does not measure, and why

Runsten reads two points of a trip, its start and its end, never the way between. So the rest holds:

- **the climbs**: Runsten keeps no altitude. Over a month, the round trips cancel out; a one-way trip to the mountains lands in the rest;
- **the driving**: accelerations, braking and what it regenerates;
- **the load and the weather**: passengers, luggage, a roof box, the wind, rain, the tyres' pressure;
- **preconditioning on the plug**: a cabin warmed from the grid before leaving lowers the trip's consumption, unseen.

"The cold" takes everything that comes with winter and that Runsten cannot tell apart from the temperature: winter tyres, wet or snowy roads, denser air. Hence its name, "and the season". The heat likewise takes the summer's air conditioning and whatever comes with it.

The energy of a trip is itself an estimate, its change of state of charge times the battery's capacity, to a point: these are estimates on estimates. Read them as orders of magnitude, with their intervals. They are computed each time the page is shown, from the trips, and nothing is stored: a rebuild of the trips and charges changes them as it changes the statistics. A plug-in hybrid has no such card, as it has no consumption.

## The loss while parked

Imported history can include charges without the drives between them. When either event is imported, Runsten counts the gap as a stop only if the odometer is known and unchanged across it. This also applies between the last imported event and the first one Runsten recorded. Other gaps contribute neither loss nor time to the statistics and do not appear in the list of stops.

The charge lost while parked is the drop of the state of charge between two events (a trip, a charge), per day, over the stops of 6 hours or more. Just after a drive a car stays awake a while and its state of charge settles: a point lost in the hour after a trip is not what it loses in standby, and would weigh a lot on a few hours. The shorter stops still count in the period's total loss, not in the rate. So does a stop during which Runsten saw the climate running (a night spent in the car, a pet left inside, a long preconditioning): it uses far more than the standby, and a single night would multiply the month's rate. Only the readings taken while the car was awake tell it, as it is through such a night, and the climate seen within an hour of either end does not count: a car still runs it just after a drive, or preconditions the cabin before the next. The tile says how many stops it left out for their climate. A car whose readings do not tell whether the climate runs (a Volvo, a Polestar, a Ford) has none left out; nor does a period whose stops hold so many readings of the climate (more than 20,000, a reading every quarter of an hour) that reading them would slow the page down. The tile adds the mean power it stands for, in watts: that drop as energy, over the time parked, when the battery's capacity is known. For a car that tells whether it sleeps (a [Tesla](./tesla.md#letting-the-car-sleep)), it adds the share of the parked time it slept or was out of reach: a car that loses 1 % a day asleep differs from one an application, a Sentry Mode or a climate keeps awake. That share covers the time Runsten read the car's state; it never wakes the car to read it.

**See the detail, stop by stop**, under the tile (and on the [Health](./health.md) tab, over the last 30 days), opens the vampire drain of the period: its stops of 6 hours or more, those behind the rate, newest first, as TeslaMate's vampire drain lists them. Each tells when the car stood, how long, the charge it lost (and from what to what), the power that stands for, the share of it asleep, the outside temperature, and the trip or charge before and after it, each a link. A button shows the shorter stops too, and those with the climate running, each marked as not in the rate; the page says how many stops the climate left out, shown or not. With them, the page sums to the tile: the same stops, counted the same way. A stop of a few hours may read a point more or less: the state of charge has no finer resolution.

## The cold, parked and charging

For a car that tells its outside temperature, the charging view adds two charts by band of 5 °C, as the consumption's:

- **the loss while parked**, per day, by the temperature of the parked intervals; point at a band for the power lost, the share of the time asleep and the number of intervals. A car asleep is not read, and waking it to read would itself drain it: an interval takes the average temperature of the trip or charge before it and of the one after it, those that tell one. An interval between two events without a temperature is left out, and the chart says how many; so are the stops with the climate running, out of each band's rate as out of the tile's.
- **the charging power**, AC and DC apart, by the average outside temperature of the charges: a cold battery charges slower, warmed first. A charge's power is its energy (from the charging power the car reports) over its time, its pauses included, known within the minute Runsten reads the car: the bars are the lowest power those times allow, and pointing at a band gives both bounds. A charge Runsten did not see, an imported one, or one recorded before Runsten kept the temperature is left out, until the instance rebuilds its trips and charges.

The temperature is the one the car measures where it stands, which in a garage or an underground car park is not the weather outside. A Volvo or a Polestar tells none: their statistics have neither chart.

## How the figures are counted

- **Each trip and charge counts once**, in the interval it started in, never shared between two. Its start is the first time Runsten knows it had started: the first reading that saw the car driving or charging, or, for an event never seen, the reading that revealed it. A car left out of reach overnight (an underground car park) is last read in the evening: its morning trip counts on the morning, where the list puts it. The lists of trips and charges, instead, show every event that may overlap their period: the totals of a list and of a chart may differ for an event that crosses midnight or the end of a month.
- **A sum covers the known values**, and says how many events lacked one. An average over no known value is unknown.
- **The odometer** is read from the trips (at their start and end) and the charges (at their end). It only moves while driving, so it holds over a day without a trip. The distance it tells over the period may differ from the sum of the trips: a trip whose distance is unknown is in the one, not in the other.
- **Consumption and the loss while parked are estimates** from the state of charge; the page says so.
- **A plug-in hybrid's consumption is told in two figures**, when its maker tells its fuel ([Plug-in hybrids](./vehicle-models.md#plug-in-hybrids)): the fuel over the whole distance, in l/100 km, and the electricity of the trips on the battery alone, in kWh/100 km. The energy of the other trips is the battery's part only, whatever the engine drove: no consumption is made of it.
- **A refuel counts** in the interval it was dated in, with the litres of its receipt when you entered them, else the estimate. Its cost, entered or [estimated](./costs.md#estimating-it), is counted apart from the charges'; how much of the total is estimated is said, and how many refuels have no cost.
- **Days, weeks and months** are those of your browser's time zone. Weeks start on Monday.
