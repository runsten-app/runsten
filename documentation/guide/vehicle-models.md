---
description: "How Runsten recognizes the variant of your car, choosing it, the onboard charger, its specifications and the net battery capacity."
---

# Vehicle models

Runsten carries a catalog of the variants of the brands it reads: the electric Volvos and Polestars, the European Tesla Model 3 and Model Y, the electric BMWs and MINIs from the i3 on, the electric Hyundais, Kias and Genesis, the Škoda Enyaq, Enyaq Coupé and Elroq, the electric Renaults, Dacias and Alpines, the electric Fords, and the plug-in hybrids (the T6 and T8 Volvos of the 60 and 90 series, the T4 and T5 of the XC40, the Polestar 1, and the BMWs and MINIs from 2014 on: the 225xe and 225e, 230e, 320e, 330e, 530e, 550e, M5, 740e, 745e, 750e, i8, X1, X2, X3, X5, XM and the Countryman): for each, its model years, its gross and net battery capacities, its onboard charger (standard, and the optional 22 kW one), its DC power (most plug-in hybrids have none), and the sources of every figure. It comes with Runsten: an update brings its corrections.

The model matters for two things: the net capacity, on which energies rest, and the onboard charger, which bounds the cost of an AC charge.

## Recognition

The variant is worked out from what the manufacturer's API reports of the car and its VIN; nothing more is collected. What that is depends on the brand, below. The vehicle is recognized when exactly one variant fits, among those of its powertrain: a plug-in hybrid among the plug-in hybrids, an electric car among the electric ones, so that a hybrid is never taken for an electric car of a battery nearby. A car whose fuel type is not read yet, or that runs on fuel alone, has no variant.

When several variants fit, or none, the vehicle has no variant until you choose one: its energies then rest on the capacity the car reports, if it reports one (a Volvo, a BMW, a MINI, a Hyundai, a Kia or a Genesis does; a Polestar, a Tesla, a Škoda, a Renault or a Ford does not).

A Volvo tells its model, its model year, its fuel type and a capacity of its battery: it is recognized from them.

A Polestar read through the Data Portal tells its model year (from its VIN), but neither its model nor its battery's capacity: several Polestar variants fit, and none is recognized. Choose yours: without a variant, its energies are unknown ([Your Polestar](./polestar.md#choose-its-variant)).

A Tesla tells its model, its model year (from its VIN) and its trim badge, but not its battery's capacity: it is recognized when exactly one variant fits its model, year and badge, a variant that lists no badge always fitting. Otherwise, choose yours among those that fit: until you do, its trips and charges have no energy ([Your Tesla](./tesla.md#its-variant)).

A BMW or a MINI, read through BMW CarData, tells its model's name (i4 eDrive40: its family, i4, and its trim, eDrive40), its powertrain, its date of construction and a capacity of its battery: it is recognized from its family, its model year, that capacity and its trim. Two readings are assumed until a real car confirms them: the model year is the year of construction, or the next one for a car built from July on, when BMW's model year changes; and the capacity is the gross one ([Your BMW or Mini](./bmw.md)). Others are assumed too, until a real car's model name confirms them: a plug-in hybrid's family is its model's number for the Series (a 330e's is 330e, an X5 xDrive50e's X5), a Countryman plug-in hybrid's is Countryman, a John Cooper Works' is its model's (Cooper, Aceman), and an i3 with its range extender reads as an electric i3. When the model year or the capacity is read otherwise, choose the variant in the vehicle's settings; when the family or the powertrain is, its variant is not among those offered, if any are: [tell us](../contributing/variants.md).

A Hyundai, a Kia or a Genesis, read through Pleos, tells its sales name (its family: IONIQ 5, EV3), its powertrain, its model year (from its VIN) and a capacity of its battery: it is recognized from them. How Pleos counts that capacity is assumed until a real car confirms it ([Your Hyundai, Kia or Genesis](./hyundai-kia.md)).

A Škoda, read through the MyŠkoda Public API, tells its model year (from its VIN) and, unless its owner renamed it in the app, its model's name; its family otherwise comes from its VIN (an assumption until real cars confirm it). It tells no capacity of its battery: an Enyaq, an Enyaq Coupé or an Elroq is recognized only when one variant alone fits its model and year, which is rare. Choose yours: until you do, its trips and charges have no energy ([Your Škoda](./skoda.md)).

A Renault, a Dacia or an Alpine, read through the My Renault app's API, tells its brand, its model's code (which says its family and its generation: a Zoe phase 1 from a phase 2) and a battery code that tells the capacities apart when the model has several. It tells no capacity: the catalog gives it, and when several variants fit you choose yours. The Zoe, the Spring and the others are recognized from the code ([Your Renault, Dacia or Alpine](./renault.md)).

A Ford, read through FordConnect Query, tells its model's name, its model year and whether it is electric. The capacity it tells is not read: what it counts is not known. A Ford is recognized only when one variant alone fits its model and year; otherwise, choose yours: until you do, its trips and charges have no energy. How Ford names each model is not checked on a real car yet: when the name it tells is none the catalog knows, the variants offered are those of every electric Ford ([Your Ford](./ford.md)).

## Choosing

In the vehicle's settings (the menu of its name in the bar), choose the variant among those of its family (of its brand, for a Polestar of the Data Portal: the variant chosen sets its model; of its brand too, for a Hyundai, a Kia, a Genesis or a Ford whose model's name the catalog does not know), the candidates of the recognition first. Each shows its capacities and powers, and whether they come from the manufacturer or from public sources.

The choice outranks the recognition; **Automatic recognition** goes back to it.

## Onboard charger

When the variant offers a 22 kW onboard charger as an option, state which one the car has. Unstated, 22 kW is assumed: a higher bound never narrows a cost by mistake. State 11 kW if the car has the standard one.

## What a choice changes

- **A charger** applies at once: costs are computed on each reading.
- **A variant** changes the energies, and with them consumptions and costs. The collector works out the vehicle's trips and charges again after its next reading (within 10 minutes while parked), keeping the entered costs.

## Its alias

Runsten calls a vehicle by its model and model year (`EX30 · 2024`), or by the name you gave a Tesla in Tesla's app. An **Alias**, in the vehicle's settings, replaces that name with one you choose, up to 40 characters: `Pool car 3` to tell identical company cars apart, or `PS4` instead of a Polestar 4's long variant name.

Runsten then shows the alias in place of the model: in the menu in the bar, the Garage, the settings and the trip report. [Home Assistant](./mqtt.md#home-assistant-entities) names the vehicle's device after it from the vehicle's next reading. **Remove the alias** gives the vehicle its model's name again.

The alias stays in Runsten: the car and its maker's app never see it. Two vehicles with the same alias end with the last digits of their VIN, as two of the same model do.

## Its specifications

Below the model, the vehicle's settings show its **Specifications**: what the car's maker tells of it beyond its model. Nothing is shown for a value it does not tell.

- **A Volvo**: its colour, its drive, its power, its first registration and its seats; under **Show more**, its gearbox, its gross weight, its engine displacement (a plug-in hybrid's), its upholstery (most often Volvo's code) and the side of its steering wheel. And its picture, which also shows beside its name in the menu and on its state.
- **A Tesla**: the name you gave it in Tesla's app, its colour; under **Show more**, the side of its steering wheel, its wheels and roof as Tesla names them, a third row of seats and a performance package. The name is also what Runsten calls it, in the menu and in [Home Assistant](./mqtt.md). And its picture, as Tesla's configurator draws a Model S, 3, X or Y in its colour and on its wheels: the model as it was first sold (a 2025 Model Y looks like the one before it), and the model's first wheels when Tesla's are not among those it draws. A colour it does not draw for the model: no picture rather than a car of another colour. The administrator of the instance may turn it off ([Feature flags](../self-hosting/flags.md)).
- **A BMW or a MINI**: its colour, as BMW names it in English in every language (Brooklyn Grey), or BMW's code (B71) for a paint Runsten does not list, such as a paint made to order; under **Show more**, the side of its steering wheel. And its picture, as for a Volvo.
- **A Ford**: the name you gave it in the Ford app, and its colour as Ford names it.
- **A Polestar** read through the Data Portal tells none of it: no specifications.

Your browser never loads the picture from Volvo or Tesla: Runsten fetches it from their servers, keeps it a day, and gives it to your browser itself. A BMW's is read once a day with the access you gave, kept at 640 pixels wide at most, and given the same way.

## Your own picture

In the vehicle's settings, under **Specifications**, select **Choose a picture**. You can do this for any vehicle, even one whose maker provides no picture. The picture appears in the vehicle menu, the garage and the vehicle's state. Choose another file to replace it, or select **Use the vendor’s picture** to remove it. If the maker provides no picture, the vehicle will have none again.

Choose a PNG, JPEG or WebP file up to 10 MiB and 24 megapixels, with neither side longer than 16,384 pixels. Runsten keeps the whole frame and fits it within 640 × 640 pixels. It stores only the resulting PNG, without the original metadata, including GPS coordinates. The picture is included in your account export and deleted with the vehicle.

## Net capacity

A car that reports its battery's capacity (a Volvo) does not say which: Volvo's API has given the gross capacity, a pack's label or the net capacity. Runsten assumes, until a measurement confirms it, that the state of charge runs over the net (usable) capacity, and uses it when the catalog knows it. For an EX30 of 69 kWh gross, 64 net, energies are 7 % lower than on the gross capacity.

## Plug-in hybrids

A plug-in hybrid is read like any other car of its brand. Runsten knows a car is one when its manufacturer's API says so: a Volvo's tells its fuel type, a BMW's or a MINI's its drive train. Polestar's Data Portal does not: it reads every car as an electric one, so a Polestar 1 is never recognized as a plug-in hybrid. Tesla makes none.

What works for a plug-in hybrid:

- **Charges on a plug**, with their energy and their cost. While driving, the engine may also raise the state of charge (holding an empty battery, or a charge mode): such a rise is never taken for a charge. A rise seen while parked is a charge only when the car says its cable is connected.
- **Trips**, with their distance and the energy taken from the battery.
- **The variant**, its net capacity and its onboard charger, as for an electric car.
- **The health** (tyres, service, warnings) and the current state.
- **The refuels**, for a Volvo: see below.

- **The fuel of each trip**, for a Volvo: see below.

What does not, yet:

- **Electric consumption, when the engine ran**: none is shown, for a trip or in the statistics. The state of charge tells the battery's energy only, not which part of a trip the engine drove: an energy over the whole distance would pass for a very low consumption. A Volvo's trips on the battery alone have one.

### The fuel of a Volvo

A plug-in hybrid Volvo tells what its tank holds and its range on fuel: the vehicle's page shows both. Other makes' are not read.

Each trip shows **the fuel it burned**, and its average in l/100 km. It comes from the car's own trip meter, read before and after the trip: its distance times its average consumption. When that distance is not the odometer's, the trip's fuel is unknown: the meter covers another drive too, started again on the way, or was not told again by the end of the trip. It is unknown too when the meter tells clearly less fuel after the trip than before. The statistics say how many trips lack it.

A trip that burned no more than 0.1 litre was driven **on the battery alone**. All the energy it used then came from the battery, so its consumption in kWh/100 km is shown, as an electric car's. The meter must be precise enough to tell: its average is rounded, and from about 100 km after it last started from zero, the rounding alone can hide more than 0.1 litre. A trip that late shows its fuel instead, 0 litres as it may be.

When the level rises by 5 litres or more, Runsten lists a **refuel**. A smaller one is missed: the gauge itself wavers by a litre or two. So is one mostly burned before the car told its new level, as a few litres before a long drive. **Charges → Refuels** lists them, with:

- **the litres**, an estimate: the rise of the level, plus what the engine burned before the car told its new level. The car often tells it only at the end of the next drive. Expect a litre or two of difference with the receipt;
- **when**: between two times, as for a trip or a charge;
- **where**, when the car did not move between those two times. Otherwise the place is left out rather than guessed.

Enter what you paid for each, or have Runsten estimate it: [The cost of a refuel](./costs.md#the-cost-of-a-refuel).

After the update that brings them, the fuel of past trips and the past refuels appear by themselves, from the readings Runsten kept.

A missing or wrong variant? [Contribute it](../contributing/variants.md).
