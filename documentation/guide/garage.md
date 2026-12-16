---
description: "The Garage: the vehicles of an account side by side, their totals, their consumption, distance, cost, charging and battery compared, and the spending per month."
---

# The Garage

An account with two vehicles or more opens on the **Garage**: its vehicles side by side, over the same period. With a single vehicle, Runsten opens that vehicle's page, as before. **All vehicles**, first in the vehicle menu of the bar, leads back to the Garage from any page.

The period is the **last 30 days** or the **last 12 months** (this month and the eleven before). The totals, the tiles and the comparison follow it.

## The totals

At the top, the account's figures over the period, every vehicle added up: the distance driven, what the electricity cost, and what 100 km cost on average. Above them, how many vehicles are driving or charging right now. A cost needs the account's currency ([Places, tariffs and costs](./costs.md)); the average per 100 km is what the trips cost over their distance, each at the price of the kWh of the 30 days before it ([The cost of a trip](./costs.md#the-cost-of-a-trip)), as in each vehicle's statistics. It is unknown as soon as a trip's cost or distance is, since a part left out would bend it, and with a plug-in hybrid, which has no cost per 100 km.

## The vehicles

A tile per vehicle, in its color in the charts: its state of charge and range, what it does now (parked, charging to its target, driving), and over the period its distance, its consumption and what 100 km cost it. A state no longer current (not read for two hours, or its connection lost) says when it was read instead, and counts in nothing "now". The lowest consumption and the lowest cost per 100 km among the vehicles compared are marked **Lowest**; a consumption estimated over part of the trips only (some without a known energy or distance) is shown, never marked. A vehicle that drove nothing over the period says so, and is not ranked. Select a tile to open the vehicle's page.

**Hide from the comparison** takes a vehicle out of the charts and of the marks, for a car that is never driven or one you do not want to compare; its tile stays, faded, and the same button brings it back. Hiding lasts for the visit only. The totals and the spending stay the account's, hidden vehicles included.

To keep all vehicles in the charts without ranking them, open **Preferences** from the menu under your name. Under **Garage**, clear **Show rankings and comparison buttons on vehicle tiles**. This brings back any hidden vehicles and hides both the **Lowest** marks and the buttons. Select it again to restore the controls. The choice stays in this browser.

## Compare

The Garage remembers the last tab you selected in this browser. It starts with **Consumption** on your first visit. If no vehicle has data for that tab, the Garage opens another chart with data when it can. A link with a tab selected keeps that tab, even when you change the period or the chart is empty.

The vehicles compared, over the same period, one color each:

- **Consumption**: the consumption by outside temperature, by band of 5 °C, a line per vehicle. The cold raises the consumption of every car: compared band by band, two cars driven in different seasons compare fairly. It needs a car that tells its outside temperature (a [Tesla](./tesla.md#its-temperatures)); the others are named under the chart, not drawn ([Consumption by outside temperature](./statistics.md#consumption-by-outside-temperature)).
- **Distance** shows the distance driven by each vehicle, by day for the last 30 days or by month for the last 12 months. A short mark means zero. A gap means the distance is unknown, for example before the first reading or when a trip lacks a distance. In an interval without trips, an unchanged odometer counts as zero.
- **Cost**: what 100 km cost each vehicle, month by month over the last 12 months, whatever the period: its trips at the price of the kWh of the 30 days before each, as in its statistics. A cost known as a range is drawn at its lowest. A plug-in hybrid has none.
- **Charging**: the share of each vehicle's energy charged at your places, on AC elsewhere and on DC. Your places are those of the settings, with their tariffs: they explain most differences in cost. A charge Runsten did not see, or one without a position outside your places, counts as unknown.
- **Battery**: the charge lost per day while parked over the period ([The loss while parked](./statistics.md#the-loss-while-parked)), and the change of the estimated capacity since the vehicle's first estimates, over its whole history ([Battery](./battery.md)). Read both with the cars' ages: a capacity drops faster in the first months.

## Spending per month

What the electricity of every vehicle cost, month by month over the last 12 months, a bar a month stacked by vehicle. A month whose costs are all unknown has no part for that vehicle, never a zero; charges of unknown cost beside known ones are left out, and the chart says how many.

Where an instance limits the statistics by interval, the totals, the tiles and the comparison by temperature, by charging and by battery stay; the distance chart, the cost by month and the spending per month say they are unavailable.
