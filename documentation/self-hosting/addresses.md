---
description: "Name the positions outside your places with a street and a town: choose a reverse geocoder in .env, Nominatim, OpenCage or Geoapify."
---

# Addresses

Runsten names a position outside your places (a trip's start and end, a charge's position) with its street and town, once the instance names a reverse geocoder. Without one, the position stays its coordinates, and no position leaves the instance.

With one, `runsten-api` sends the geocoder each position to name, rounded to about ten meters, one request per `RUNSTEN_GEOCODER_INTERVAL` (one second by default), and keeps each answer within the account: a position is asked for once. Neither the account nor the vehicle is sent.

## Turning them on

In `.env`, set `RUNSTEN_GEOCODER_URL` and, for OpenCage or Geoapify, `RUNSTEN_GEOCODER_API`, then run `docker compose up -d`. A wrong value stops `runsten-api` at startup, with the variable named: a missing URL or key, an unknown API. Whether the key works shows only once a position is asked for: a key refused is an error in `runsten-api`'s log, and each position is tried five times at most.

### Nominatim

`RUNSTEN_GEOCODER_API` left empty (or `nominatim`): the URL speaks [Nominatim's API](https://nominatim.org/release-docs/latest/api/Reverse/), as OpenStreetMap's own, a hosted provider's (LocationIQ, with its key in the URL's query) or a Nominatim of your own.

```sh
RUNSTEN_GEOCODER_URL=https://nominatim.openstreetmap.org
```

OpenStreetMap's own suits a personal instance, within its [usage policy](https://operations.osmfoundation.org/policies/nominatim/): one request per second at most, and no heavy use. For more users, take a provider or run your own.

### OpenCage

[OpenCage](https://opencagedata.com/) is a commercial geocoder whose terms allow keeping its answers, which Runsten does. Create an API key in its dashboard, then:

```sh
RUNSTEN_GEOCODER_API=opencage
RUNSTEN_GEOCODER_URL=https://api.opencagedata.com?key=your-key
```

Runsten asks it not to log the requests (`no_record=1`), and for one result without annotations. Its free trial allows 2,500 requests a day and one per second, the default interval; a paid plan, more. When the day's quota is spent (402) or the requests come too fast (429), the positions wait: Runsten tries again every 15 minutes, or after the wait OpenCage asks for, without counting it against the position.

OpenCage's answers are built from OpenStreetMap's data, under the [Open Database License](https://www.openstreetmap.org/copyright): Runsten credits "© OpenStreetMap contributors" where the addresses show (see [Credits](#credits)). OpenCage asks no credit of its own ([its FAQ](https://opencagedata.com/faq)).

### Geoapify

[Geoapify](https://www.geoapify.com/) is a commercial geocoder whose free plan allows 3,000 requests a day. Create an API key in its dashboard, then:

```sh
RUNSTEN_GEOCODER_API=geoapify
RUNSTEN_GEOCODER_URL=https://api.geoapify.com?apiKey=your-key
RUNSTEN_GEOCODER_INTERVAL=30s
```

Its limits are soft: Geoapify does not refuse the requests beyond the day's, but may suspend an account that keeps exceeding them. Runsten cannot tell when the day's credits are spent, so the interval sets the pace: 30 seconds keeps within the free plan's 3,000 a day, for one instance using the key (with several, count them all); a paid plan allows a shorter one. Should it answer 402 or 429, the positions wait as with OpenCage.

Unlike OpenCage, Geoapify cannot be asked not to log the requests: its privacy policy says it keeps each request, the position with it, for up to 24 hours.

Geoapify lets its answers be kept indefinitely, which Runsten does, its free plan included and in production, as long as "Powered by Geoapify", linking to its site, stays near the addresses ([its reverse geocoding page](https://www.geoapify.com/reverse-geocoding-api/), "Can I store my reverse geocoding results?"). Its answers come from OpenStreetMap's data, or from another source for some (OpenAddresses, Who's On First…), each under its own license, which Geoapify tells with each answer. Runsten shows both credits where the addresses show (see [Credits](#credits)).

## Credits

The addresses' data, and some geocoders, require a credit near the addresses. Runsten keeps the source of each address with it, as the geocoder told it (OpenStreetMap, OpenAddresses…), and credits those of the addresses on screen, each once, after the geocoder's own:

- with a map (a trip, a charge, the map of the trips), in the map's corner, after the tiles' attribution: "© OpenStreetMap contributors · Addresses: Powered by Geoapify · © OpenAddresses contributors". A source the tiles' attribution names already is not repeated;
- without a map (the lists of trips and charges, or the maps hidden), in one small line under the list or where the map would be: "Addresses: Powered by Geoapify · © OpenStreetMap contributors".

Nominatim's and OpenCage's addresses are credited "© OpenStreetMap contributors" only; Geoapify's add "Powered by Geoapify". Nothing is shown where no address from the geocoder is: at your places, or for the names an imported trip's application gave. The addresses kept before Runsten kept their source are credited to OpenStreetMap.

The CSV files of the trips and charges carry the addresses without their credits: where you share them, credit their sources and the geocoder as above.

The API gives the same to its other clients, so that an app credits as the web interface does: the geocoder's own credit in `geocoder_credit` of `GET /api/v1/instance` (`null` when it requires none), and each address's source beside it (`start_address_source` and `end_address_source` of a trip, `address_source` of a charge, of the vehicle's state and of a spot of the trips' map).

## Each account's choice

Once the instance names a geocoder, every account has its positions named, and each may refuse: **Settings → Account → Addresses** tells the user what is sent and to whom (the geocoder's API and host, never its key), and **Name positions by their address** turns it off for their account. Off, none of the account's positions is sent any more (a position the worker had already claimed may still be asked for, its answer then discarded), the addresses already known for it are deleted, and its positions show as coordinates, by their place, or, for an imported trip or charge, by the name its source gave; the webhooks queued from then on carry no address either. Back on, its positions are asked for again, as new ones. The API's clients read and set it with `GET` and `PUT /settings` (`addresses`).

## Turning them off

Empty `RUNSTEN_GEOCODER_URL` and `RUNSTEN_GEOCODER_API` (runsten-api refuses an API without its URL) and run `docker compose up -d` again: no position is sent, and the positions show as coordinates. The addresses already known are kept, and shown again if a geocoder is named later.
