---
description: "What Runsten records of your electric car, the cars it reads, how it reads them, and what a self-hosted instance needs."
---

# What Runsten is

Runsten records the trips, charges and costs of your electric car, and shows them as a history and as statistics. It reads the car from its manufacturer, on a server of your own.

The name comes from runestones (*runsten* in Swedish), which often commemorated journeys.

::: warning Early development
Runsten works end to end, but is young: expect changes between versions. For those who don't want to run a server, a hosted version runs at [runsten.app](https://runsten.app), in beta; its [pricing](https://runsten.app/pricing) compares it with self-hosting.
:::

## Supported cars

- **Volvo**, through the Volvo Cars API: [Your Volvo application](./self-hosting/volvo.md).
- **Polestar**, through Polestar's Data Portal: [Your Polestar](./guide/polestar.md); outside the EU and the EEA, on a self-hosted instance, through the Polestar app's API (beta): [Your Polestar, with the Polestar ID](./guide/polestar-id.md).
- **Tesla**, through the Owner API of the Tesla app, as TeslaMate reads it: [Your Tesla](./guide/tesla.md).
- **BMW and Mini**, through BMW CarData, with a client ID of your own: [Your BMW or Mini](./guide/bmw.md).
- **Hyundai, Kia and Genesis** (beta), through the Pleos Vehicle Data API, with a key of your own per brand: [Your Hyundai, Kia or Genesis](./guide/hyundai-kia.md).
- **Škoda** (beta), through the MyŠkoda Public API, with a key of your own: [Your Škoda](./guide/skoda.md).
- **Renault, Dacia and Alpine** (beta), through the My Renault app's unofficial API, once the instance turns it on: [Your Renault, Dacia or Alpine](./guide/renault.md).
- **Ford** (beta), through FordConnect Query, with an application of your own, once the instance turns it on: [Your Ford](./guide/ford.md).

## How it works

- **The collector** reads each car through the API its manufacturer offers ([supported cars](#supported-cars)), at a pace of its own for each, within the limits the API sets: most often while the car drives or charges (every minute, down to every 15 seconds for a Tesla or BMW's stream), mostly less while it is parked; a Tesla so that it can sleep. Each make's guide gives its pace. It stores every response as it came, and the credentials it keeps (tokens, keys) encrypted.
- **Trips and charges** are worked out from those responses. A trip or a charge that happened while nothing could be read (an outage of the API, an exhausted quota) is still found, from the odometer or the state of charge, and marked as **reconstructed**. Since the responses are kept, the whole history can be worked out again after an update that improves it.
- **The web interface** shows the car's state, its trips and charges, their costs from your tariffs, statistics and an estimate of the battery's capacity. It works on a phone as well as a desktop, in English, French, German, Italian, Dutch, Norwegian, Spanish and Swedish, light or dark; on a phone, it installs on the home screen like an app ([Installing it on a phone](./guide/index.md#installing-it-on-a-phone)).
- **The API** (`/api/v1`) serves the same data to your own scripts.

## Figures you can trust

Runsten shows what it read, and when:

- **Times are ranges.** The car is read every few minutes: a trip started somewhere between two readings, and is shown so ("06:55–07:01 → 07:39–07:40").
- **Unknown is not zero.** A value the car did not give is shown as unknown, and left out of the totals.
- **Energies are estimates**, from the change of the state of charge and the battery's capacity. The pages say so.
- **A cost can be a range**, when a charge may fall on either side of a change of price.

## What you need

- A Linux server with Docker: a NAS, a small VPS, or a Raspberry Pi 4 or 5 on a 64-bit system.
- An electric car of a [supported brand](#supported-cars), with what its manufacturer asks of its owner: an account of its app, and for some makes a key, a credential or an application of your own on its developer portal. The make's guide, linked above, says which, and how to get it. A Volvo needs its Volvo ID, and a car sold in a market the Volvo Cars API serves (Volvo publishes no list of them: a car of another market is refused by every call, and Runsten says so on its pages).
- To read a Volvo, an application of your own on the [Volvo Cars developer portal](https://developer.volvocars.com/), for the instance: see [Your Volvo application](./self-hosting/volvo.md). Some sources are turned on by the instance first (Renault, Ford, the Polestar ID): their guide says how. The others need nothing of it.

Then follow the [installation](./self-hosting/index.md).

---

Runsten is an independent project, not affiliated with any of the manufacturers whose cars it reads. Their names and those of their cars are trademarks of their respective owners. It is licensed under the [AGPL-3.0-or-later](https://github.com/runsten-app/runsten/blob/main/LICENSE).
