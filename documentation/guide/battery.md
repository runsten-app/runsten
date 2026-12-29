---
description: "How Runsten estimates the remaining capacity of the battery from its charges: an estimate among the vehicle's health figures, not a measurement."
---

# Battery

The battery page estimates the remaining capacity of the battery, from its charges. It is reached from the **Health** tab, whose battery tile gives the estimate: one of the [health](./health.md)'s figures.

<Screen view="battery" alt="The battery page: the estimated capacity against the data sheet, and its estimates over time." />

- **The gauge** compares the current estimate with the reference capacity.
- **Capacity over time** shows each month’s median as a percentage of the reference capacity, or in kWh without a reference. Point to a month to see the capacity in kWh and the number of estimates. A gap means no estimates met the calculation criteria that month. For example, when Runsten uses rated range alone, charges with only power or billed energy estimates still appear in the details but do not contribute to the monthly median.
- **How is capacity estimated?** shows individual estimates by date or mileage. Select a point to open its charge, or expand **All estimates** to see each source, whether the estimate contributes to the current figure and a link to the charge.
- **The maker's own figure**, for a car that reports its state of health ([A Volvo](#a-volvo)): its latest value with its date, and its monthly value beside the estimates.
- **The evolution** over the months appears once there are 12 months of history and enough estimates.
- **The range at 100 %** is the car's own forecast; it follows the season and the driving, never the battery alone. A Tesla's is its rated range, which follows the battery ([A Tesla](#a-tesla)).

## Capacity when new

If you know how much energy your battery could **use** when new, open the vehicle’s settings and enter that value in kWh under **Battery when new**. Use the usable capacity, excluding the reserve. Leave the field empty and save to restore the automatic reference. Runsten uses the variant’s net capacity when available, then the capacity the car reports.

The battery page shows which reference it uses. For example, an estimate of 71 kWh compared with 76 kWh when new gives about 93% remaining. You can enter a reference even when Runsten has none for your car.

This setting changes only the comparison. Runsten still uses the automatic capacity to check estimates and count equivalent cycles. The charge history, energy calculations and the manufacturer’s own health figure stay the same.

## How it is estimated

Each charge gives an estimate: the energy it took, over the rise of the state of charge it gave. The energy is the charging power the car reports, added up over the charge, or the energy billed on a receipt you entered. The current capacity is the median of the latest 20 estimates.

::: warning An estimate, not a measurement
The car exposes no energy meter, and its state of charge is a whole number of percent. A single estimate is approximate; the trend over the months tells more than the level. Some charges are set aside, and the page says how many and why: a rise of less than 20 points, a slow charge (under 2 kW), readings too far apart, a charge above 95 %, an estimate far from the data sheet, or a reconstructed charge.
:::

Open a completed charge to see the result for each source under **Estimated capacity**. A receipt can give an estimate even if a gap rules out the power readings. Each rejected source counts once on the battery page, under the first reason that applies. An estimate kept in the history may be outside the latest 20, or the current capacity may depend on the rated range alone. The current capacity appears once there are five usable estimates.

## Pauses and gaps in power readings

If the car reports that charging stopped with the cable connected and resumes less than 24 hours later without a drive or disconnection, the two runs can appear as one charge. Runsten uses the continuous stretch of power readings with the largest rise in battery level. For example, a rise from 37 % to 90 % followed by a pause and a top-up from 89 % to 90 % can still give an estimate from the first run alone.

A gap of **more than three minutes** inside that stretch rules out the power estimate. The pause between runs does not count. Even when Runsten checks every minute, identical replies are stored together with only the first and last check times. These can be more than three minutes apart. A gap alone cannot tell you whether checks were missed or the car kept reporting the same values.

## A Volvo

A Volvo that supports it reports its battery's state of health, in percent of its capacity when new. The page shows it apart from Runsten's estimates: the latest value with the date Volvo gives it, and, for each month, the latest value read in it. It is Volvo's figure, computed by a method Runsten does not know, so it is never mixed with the estimates, which rest on your charges; a car that does not report it shows none.

## A Tesla

A Tesla tells more: the energy it counts into its battery during a charge, its rated range, a fixed conversion of the charge it can use, and that usable charge, which the cold lowers below the state of charge. Runsten reads them as TeslaMate does:

- **The rated efficiency**, the energy a kilometre of rated range holds: the energy the car measured over the rated range a charge added, the median over the charges of 10 minutes or more that end at 95 % at most. The capacity tile gives it.
- **An estimate per charge**: the rated range at its end, brought back to 100 % of the usable charge, times the rated efficiency. A charge that ends with less than 50 % usable gives none: its whole-number percent weighs too much.

The charges [imported from TeslaMate](./importing.md#from-teslamate) give these estimates too: years of history from the first day.

The car's own count is far more precise than the rise of its state of charge. Once there are 5 of these estimates, the current capacity, its evolution and the monthly median rest on them alone; the others stay on the chart, in another color. It is still the battery's estimate of itself, not a test of the battery.
