---
description: "Places, tariffs with off-peak hours, the cost of each charge as a range, entering the cost from a receipt, and the cost of each trip."
---

# Places, tariffs and costs

Costs appear once a currency is chosen in **Settings → Costs**. Every price and cost is in it, without conversion; once a price or an entered cost exists, it can no longer change.

## Places

A place is a named circle with a position and a radius (100 m by default). You can save a place without a tariff to see its name in Trips, for example a supermarket or a friend’s house.

If charging here is always free, turn on **Free** and save. This replaces any dated prices and time windows for past and future charges. Entered and imported costs still take priority.

Choose **Add a price** for a dated tariff. Without a tariff, the cost stays unknown unless you enter it or it comes with an imported charge. Use **0** for a free period. You can add a price later or remove the last price to keep just the place.

A charge takes the tariff of the nearest place that holds its position: the first one the car reports after the charge ends, within 15 minutes and before it drives off or another charge starts, else the last one it reported before. There can be up to 100 places.

- The position is typed, taken from a vehicle's current position, or, where the instance shows maps ([Maps](../self-hosting/maps.md)), picked on the map.
- A charge outside every place offers **Create a place here**, at its position.
- A charge at the wrong place, or at none, can be set at another by hand ([The place of a charge](#the-place-of-a-charge)).
- A place may also take the AC charges that have no position (one place at most).
- A place may state its charger's power, which narrows the cost of a charge across several prices, and its charging efficiency (by default 88 % in AC, 95 % in DC).
- A place may give the trips to or from it a purpose, under **Trips to and from this place**: Business, Commute or Personal ([The purpose of a trip](./trips-and-charges.md#the-purpose-of-a-trip)).

## The place of a charge

The position a car reports at the end of a charge may be wrong or missing: it told it late, from where it drove to next, or not at all. The charge then lands at the wrong place, or outside every place, and its tariff, its cost and the statistics by place follow.

**Change the place**, on the charge's **Cost** card, sets its place by hand: one of your places, or **Outside any place**. The charge takes that place's tariff, and counts there in the statistics and in the list of its charges ([Charges by place](./trips-and-charges.md#charges-by-place)); its place reads "Set by hand". Like an entered cost, the choice survives a rebuild of the trips and charges. **Remove the chosen place** removes it: the charge takes the place its position gives again; without a position, the place that takes the AC charges without one, if any; a DC charge, none. Deleting a place gives the charges set at it back to their positions.

## Tariffs

A tariff is a list of prices, each from a day on, in the place's time zone. **New price from…** copies the latest one.

- A price has a base price per kWh, and time windows with their own price: by day of the week, hours and months. Off-peak hours are a window.
- A window may cross midnight: 22:00–06:00 on Monday is the night from Monday to Tuesday. Where windows overlap, the last one wins.
- A new price leaves the past charges at theirs; correcting a price changes them.
- A tariff applies from its first day on, never before. When charges at the place started earlier, its page says how many, and offers to start the tariff on the day of the first.

## Solar charging

A [Home Assistant session total](./trips-and-charges.md#connect-a-charger-through-home-assistant) alone cannot tell you the solar share. A charger can report how much energy came from the grid and how much came from solar panels. The charge shows the physical split separately from the service that sent the reading. An estimate is labelled. Unattributed kWh stay visible. A household battery, another generator or another vehicle charging at the same place at the same time makes the whole split uncertain.

Enter the **Feed-in price** on each dated tariff to value the electricity you could have sold. Leave it empty if unknown, or enter zero if exports earn nothing. For a complete split, the tariff cost is the grid purchase. Runsten shows lost export income separately. Savings compare buying the entire charge from the grid at the same times with the grid purchase plus lost income.

For example, of 20 kWh delivered, 6 came from the grid and 14 from solar. At €0.25/kWh for purchases and €0.05/kWh for exports, you spend €1.50 and give up €0.70. Buying all 20 kWh would have cost €5.00, so the saving is €2.80.

A missing split leaves the usual tariff estimate in place. A partial split or an interval spanning different purchase prices leaves the grid cost unknown. Missing export prices leave solar savings unknown. Entered and imported amounts still take priority. A service’s valuation remains separate. Tariff edits recalculate the comparison when you next open the charge.

Statistics count only sessions with a selected split in these figures. Each charge belongs to its start period, even across midnight. The number of included sessions appears alongside the period’s charge count. A missing amount or an override prevents showing a misleading partial sum.

## The cost of a charge

Runsten applies the place's tariff to the selected [charger reading](./trips-and-charges.md#energy-at-the-charger-and-charging-losses), including losses. An explicit choice takes priority over an automatic match. If readings disagree and you have not chosen one, the maker's total applies when available. Runsten never adds the two figures together.

Without either total, Runsten divides the battery gain by the charging efficiency. For example, "30 kWh billed (estimated), assuming an efficiency of 88%". The energy the battery took is the one the vehicle measured, for a car that measures it (a Tesla); else the change of the state of charge, or, when it rose by less than 2 points and the car reported its charging power during the charge, that power added up (for an imported charge, the energy the app gave): a small charge barely moves a state of charge counted in whole percent, and 0.7 kWh into a large battery may read 66 % → 66 %.

When there is no selected reading and the car's maker records the energy delivered at the charger for each session (a BMW or a Mini, read once a day: [BMW](./bmw.md#charging-history)), the cost rests on it as it is, with no efficiency between: "31 kWh billed, as recorded by the maker". The charge shows that energy even when the time bounds are too uncertain to show [charging losses](./trips-and-charges.md#energy-at-the-charger-and-charging-losses).

The cost is a range when the charge's times allow several prices ("€5.24 – €5.79"), one amount otherwise. An unknown cost says so, and a cost of exactly 0 is "Free".

The power bounds how much energy each price can take, and narrows the range: the place's charger, and for an AC charge the car's onboard charger ([Vehicle models](./vehicle-models.md#onboard-charger)).

## Entering a cost

**Enter the cost** records what was paid, as on the receipt: the amount, and optionally the billed energy and a note. It replaces the tariff's estimate until it is deleted, and survives a rebuild. It fixes the amount only: when the charge is at the wrong place, set its place instead ([The place of a charge](#the-place-of-a-charge)), so that the statistics by place follow too.

## The cost of a refuel

For a plug-in hybrid whose refuels Runsten lists ([The fuel of a Volvo](./vehicle-models.md#the-fuel-of-a-volvo)), **Enter the cost** on a refuel records what was paid, as on the receipt: the amount, and optionally the litres and a note, such as the station. The litres entered replace the estimate in the statistics.

The statistics show what the refuels cost apart from what the charges cost, and count the refuels without a cost, which the total leaves out.

### Estimating it

Runsten can estimate what a refuel cost until you enter it. This is off until you turn it on, in **Settings → Costs → Estimated fuel costs**, which shows once a car of the account is a plug-in hybrid. The estimate is the refuel's litres at the average pump price of its country, the week it was made. It is not your station's price, which depends on the station, the grade and any discount. An entered cost always replaces it, and nothing replaces an entered cost.

- **The country** is that of the refuel's address, when the instance names the addresses ([Addresses](../self-hosting/addresses.md)). While that address is still being asked for, the refuel says it waits. When it is not known (no address, a stop in one of your places, or a place Runsten could not tell), the default country of the settings stands for it, if you chose one. **Change the country** on a refuel corrects either, as after filling up across a border.
- **The price** is the average of Euro-super 95, or of diesel for a car that burns it, taxes included. No other grade is known.
- **The week** has its own price or none. The prices of a week come out within it, by the Thursday most often: until then the refuel says it waits, and its estimate then comes by itself. A week without a price has no estimate.
- **The currency** is the account's, at the exchange rate of the same week: euros, Czech korunas, Danish kroner, Polish zlotys, Romanian lei or Swedish kronor. No estimate exists in another.

The countries are those of the European Union. A refuel in another, such as Norway or Switzerland, has no estimate, nor has one whose country nothing tells.

An estimate is marked ≈, and the statistics say how much of their total is estimated.

The prices are the European Commission's, from its [Weekly Oil Bulletin](https://energy.ec.europa.eu/data-and-analysis/weekly-oil-bulletin_en), under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/); Runsten computes the estimates from them. Once an account of the instance turns the estimates on, `runsten-api` reads the bulletin's file, about 5 MB, at each start and then as each week comes out, for every account. It asks for the whole file: nothing about the car, its refuels or where they were made is sent.

## Importing receipts

**Settings → Costs**, under **Charging receipts**, imports one or more charging receipts or monthly statements — **Runsten CSV** or **Factur-X / ZUGFeRD** (`.pdf` with embedded XML, or standalone `.xml`) — and matches each line against the derived charges of every vehicle in the account before anything is saved (up to 50 files, 32 MiB together, 2,000 rows; individual files up to 4 MiB for CSV/XML and 16 MiB for PDF).

- **Matching:** Each line is matched by its time window (15-minute buffer for timestamps, ±2 hours around midnight for date-only lines in your browser's time zone) and its billed grid energy against each charge's grid-side energy (grid share for a complete split, otherwise an unsplit charger reading, then maker’s total, then an estimate using charging efficiency). When multiple charges fit, `delivery_location` breaks ties without rejecting charges that lack a position. Unmatched lines are skipped — a receipt never creates a charge.
- **Review and conflicts:** Unique matches are pre-selected; ambiguous lines ask you to pick the charge; charges that already carry an entered cost ask for explicit confirmation to replace it.
- **Foreign currencies:** When a line's currency differs from your account's currency, Runsten shows its matching charge(s) and asks for an exchange rate (or a converted amount per line) before it can be applied. The original foreign amount is appended to the note.
- **Deduplication:** Each applied line records a canonical fingerprint on its entered cost so re-uploading the same statement (including both the XML and PDF copies of a Factur-X / ZUGFeRD invoice, or a CSV with matching period, amount, energy, seller, and location) skips already imported lines. Deleting an entered cost frees its fingerprint.

### Factur-X / ZUGFeRD (EN 16931 CII XML)

Runsten reads European e-invoices following the EN 16931 CrossIndustryInvoice (CII) standard — **Factur-X 1.0**, **ZUGFeRD 2.x** (`MINIMUM`, `BASIC WL`, `BASIC`, `EN 16931`, `EXTENDED`), and **XRechnung CII** — either as a standalone `.xml` file or embedded inside an unencrypted PDF/A-3 `.pdf` file.

- **Line totals and VAT:** Each line's net total (`BT-131`) is combined with its VAT rate (`BT-152`) using exact decimal arithmetic. For single-session invoices (or `MINIMUM` / `BASIC WL` invoices without line items), Runsten uses the invoice's grand total (`BT-112`) directly. Credit notes (`TypeCode 381`) are rejected.
- **Split sessions:** When a statement splits one charging session into an energy line (`unitCode="KWH"`) and a fee line (such as a session fee or idle fee) sharing the same explicit billing period and delivery location, Runsten merges them into one session with the combined gross amount. Timestamped lines merge only when a single session matches; date-only lines merge only with an immediately preceding energy or fee line.
- **Plain PDFs:** Standard PDFs without an embedded Factur-X/ZUGFeRD XML attachment are not parsed directly; convert them to Runsten CSV instead.

### Runsten CSV format

UTF-8 (optional BOM), RFC 4180 comma-separated, decimal point `.`, header row matched by column name (aligned on EN 16931 business terms), one row per billed charging session:

| Column | Required | Format / example | Description |
|---|---|---|---|
| `billing_period_start` | Yes | `2026-09-28T18:30:00+02:00` or `2026-09-28` | Session start (RFC 3339 with offset/`Z`, or date-only `YYYY-MM-DD`). |
| `billing_period_end` | No | `2026-09-28T19:15:00+02:00` or `2026-09-28` | Session end, in the same format. |
| `gross_amount` | Yes | `18.42` (`0` for free) | Gross amount paid (taxes included), in major units of `currency_code`. |
| `currency_code` | Yes | `EUR`, `SEK`, `CHF` | Three-letter ISO 4217 currency code. |
| `billed_quantity_kwh` | No | `31.45` | Billed grid energy in kWh (`> 0` and `<= 500`); omit for flat-fee or time-only receipts. |
| `seller_name` | No | `EnBW mobility+` | Charging provider or seller name. |
| `delivery_location` | No | `Am Mantel, Bruchsal` | Station name, street, or city (used only to break ties). |
| `line_note` | No | `DC fast charge` | Optional note (tariff, idle fee, session reference); combined with `seller_name`. |

### Converting plain provider PDFs with an LLM

If your charging provider only supplies plain PDF receipts without embedded Factur-X/ZUGFeRD XML, you can attach the PDF to an LLM with this prompt to produce a Runsten CSV:

```text
Extract every EV charging session from the attached receipt or monthly statement as RFC 4180 CSV with UTF-8 encoding, comma separator, decimal point `.`, and this exact header row:

billing_period_start,billing_period_end,gross_amount,currency_code,billed_quantity_kwh,seller_name,delivery_location,line_note

Rules:
- One row per billed charging session. Skip non-charging items such as monthly subscription fees.
- If a session has separate energy and fee lines (e.g. session fee or idle fee), merge them into one row with the combined gross_amount.
- billing_period_start and billing_period_end: RFC 3339 with time zone offset (e.g. 2026-09-28T18:30:00+02:00) when times are shown, or YYYY-MM-DD when only a date is shown. Leave billing_period_end empty if not given.
- gross_amount: total paid for that session INCLUDING VAT/taxes, as a plain decimal with `.` and no currency symbol (e.g. 18.42).
- currency_code: 3-letter ISO 4217 code (e.g. EUR, CHF, SEK).
- billed_quantity_kwh: kWh billed with `.` (e.g. 31.45), or empty for flat/time-only fees.
- Output only the CSV, with no extra commentary.
```

## The cost of a trip

A trip costs its energy at the average price of the kWh that went into the battery over the **30 days before it**: what the vehicle's charges that started then cost, over the energy they added. Both are on the battery's side, so the losses of charging are in the price: "6 kWh at €0.483/kWh, €2.90". A trip after a week of fast charging costs more than one after a week at home, as on the bills; and a trip keeps its cost whatever period you look at.

- Every charge with a cost counts: from a tariff, entered, or imported. A charge without a cost, or without an energy, is left out of the average, and the trip says how many.
- When no charge of those 30 days has both a cost and an energy, the trip's cost is unknown, never zero. So is the cost of a trip whose energy is unknown (one Runsten found from the odometer alone).
- The cost is shown as one amount when its lowest and highest lie within 10 % of each other, else as a range: the charges' costs it rests on are ranges.
- With a distance, the trip also tells its cost per 100 km.

The trip's page has a **Cost** card: the amount, the price per kWh, how many charges it rests on, and where their energy was charged: at each of your places, then AC and DC elsewhere, each with its price. An average price shows one decimal more than the currency's ("€0.483/kWh"); a tariff's keeps the decimals you typed.

Select a part to open **Charges** over the 30 days before the trip. A named place shows all its charges. **AC elsewhere** and **DC elsewhere** each show only their type, both outside your places and without a position. As in the price calculation, AC includes charges whose type is unknown. That is where its price changes: enter what a charge cost, or create the place it was at and give it a tariff. The trip's route plays no part in its cost, only its energy and the charges' prices.

A plug-in hybrid's trip costs the electricity it used only: the fuel is not counted, and it has no cost per 100 km, as it has no consumption.

## Costs without a charge

When the charges are worked out again (after an update or a rebuild), an entered cost may no longer match exactly one charge. It is never lost: **Settings → Costs**, under **Costs without a charge**, lists it, to attach to one of the charges around its time, or delete. Until then, the statistics show it apart, never in the total, where it would count its charge twice. The cost of a refuel follows the same rule, under **Fuel costs without a refuel**.
