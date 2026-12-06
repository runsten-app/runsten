---
description: "Webhooks: Runsten posts each settled trip and charge to an address you choose, signed as Standard Webhooks signs them. The events, how to verify the signature with or without a library, the retries, and the limits."
---

# Webhooks

A webhook is an address Runsten posts to when something happens: here, when a trip or a charge is **settled**. n8n, Make, Zapier, a Node-RED flow, a small server of your own: whatever can receive an HTTP `POST` can log your trips in a spreadsheet, tell you a charge ended, or fill your own database.

Unlike [MQTT](./mqtt.md), a webhook has a queue: an event your receiver misses is sent again, for three days. To miss as few events as possible, use a webhook; to follow the state of the car, use MQTT.

## When an event is sent

- A trip or a charge is sent once it is **settled**: a few hours after it ended, when Runsten knows nothing more will change it. Each is sent once, to each address that wants its type.
- Trips and charges Runsten **observed**, or **reconstructed** from the odometer after a gap (`reconstructed` is `true`), are sent. **Imported** history never is.
- Nothing from **before the address was added** is sent, nor what happened while it was disabled: Runsten does not replay the past. To have it, read the [API](../reference/api.md).
- The vehicle's other readings (its state, its health) are not events. Read them from the API, or on [MQTT](./mqtt.md).

## Adding an address

In **Settings → Integrations**, under **Webhooks**, add the address (`https://…`), a note to remember it by, and the events it wants: **Trip completed**, **Charge completed**, or both. Runsten then shows the signing secret, `whsec_…`, **once**: copy it into your receiver. **Send a test** posts a `webhook.test` event at once.

An account has up to 10 addresses. Webhooks are managed with the session, never with an access token: a token cannot add an address that would carry your trips elsewhere.

## The events

Every delivery is a `POST` of a JSON object, with the same three fields:

| Field | |
|---|---|
| `type` | `trip.completed`, `charge.completed` or `webhook.test` |
| `timestamp` | when the event was queued, in UTC |
| `data` | the event's content |

For a trip or a charge, `data` holds the vehicle's ID and **the object [the API](../reference/api.md) returns** for it, field for field (`GET /api/v1/vehicles/{vehicle}/trips`, `…/charges`): the same units, the same time bounds, with its cost when you set tariffs (`null` when it is not available), and a trip's purpose. The API's description, [`api/openapi.yaml`](https://github.com/runsten-app/runsten/blob/main/api/openapi.yaml), describes the events too, under `webhooks` (OpenAPI 3.1): each event's body is a schema of its own, `WebhookEventTripCompleted`, `WebhookEventChargeCompleted` and `WebhookEventTest`, whose `data` refers to the API's `Trip` and `Charge`. It is the reference for the fields, and a code generator can type your receiver from it; these examples are shortened.

A trip:

```json
{
  "type": "trip.completed",
  "timestamp": "2026-11-30T08:12:03Z",
  "data": {
    "vehicle_id": "0a6d2c1e-5f4b-4c52-9d3e-1b7a8e9f0c21",
    "trip": {
      "id": "5b0c9a2e-…",
      "reconstructed": false,
      "imported": false,
      "start": { "after": "2026-11-30T06:41:10Z", "before": "2026-11-30T06:41:40Z" },
      "end": { "after": "2026-11-30T07:02:05Z", "before": "2026-11-30T07:02:35Z" },
      "distance_km": 12.4,
      "start_soc_pct": 78,
      "end_soc_pct": 74,
      "start_address": "Rue de la République, Lyon",
      "end_address": null,
      "cost": null
    }
  }
}
```

A charge:

```json
{
  "type": "charge.completed",
  "timestamp": "2026-11-30T08:12:03Z",
  "data": {
    "vehicle_id": "0a6d2c1e-5f4b-4c52-9d3e-1b7a8e9f0c21",
    "charge": {
      "id": "c3f1d7a0-…",
      "type": "DC",
      "start": { "after": "2026-11-29T21:10:00Z", "before": "2026-11-29T21:10:30Z" },
      "end": { "after": "2026-11-29T21:48:00Z", "before": "2026-11-29T21:48:30Z" },
      "start_soc_pct": 22,
      "end_soc_pct": 80,
      "energy_soc_kwh": 46.4,
      "address": "Station, Lyon",
      "cost": { "source": "tariff", "currency": "EUR", "min_minor": 1260, "max_minor": 1260 }
    }
  }
}
```

A test:

```json
{ "type": "webhook.test", "timestamp": "2026-11-30T08:12:03Z", "data": { "webhook_id": "e2a5…" } }
```

Two things to know about `data`:

- **The addresses may be `null`.** They are looked up after the trip or the charge, and the event does not wait for them. If you need them, read the trip or the charge from the API with its `id`. With the addresses turned off in **Settings → Account → Addresses**, the events queued from then on have them `null`; an event queued before and not delivered yet keeps its body, retries included.
- **The cost may be `null`**: no tariff covers it, or the plan does not include costs. An entered cost, added by hand afterwards, is not in an event already sent.

## The headers

Each delivery carries the headers of [Standard Webhooks](https://www.standardwebhooks.com):

| Header | |
|---|---|
| `webhook-id` | the delivery's ID, the **same at every attempt** |
| `webhook-timestamp` | the time of this attempt, in Unix seconds |
| `webhook-signature` | `v1,` and the signature in base64; several, separated by spaces, during a [rotation](#rotating-the-secret) |
| `Content-Type` | `application/json` |
| `User-Agent` | `Runsten-Webhooks/` and the version |

## Verifying the signature

Anyone who knows your address can post to it. The signature tells that Runsten sent the body, and that nobody changed it: **verify it before you trust a delivery**, on the body exactly as you received it, not parsed and written again.

### With a library

Standard Webhooks has verification libraries for most languages, listed on [standardwebhooks.com](https://www.standardwebhooks.com). Give them the secret as it was shown, `whsec_…` included.

Python (`pip install standardwebhooks`), in a Flask handler:

```python
from flask import Flask, request
from standardwebhooks.webhooks import Webhook, WebhookVerificationError

app = Flask(__name__)
wh = Webhook("whsec_…")

@app.post("/runsten")
def runsten():
    try:
        event = wh.verify(request.get_data(), dict(request.headers))
    except WebhookVerificationError:
        return "", 401
    # event["type"], event["data"]
    return "", 204
```

Node.js (`npm install standardwebhooks`), in an Express handler:

```ts
import express from "express";
import { Webhook, WebhookVerificationError } from "standardwebhooks";

const wh = new Webhook("whsec_…");
const app = express();

app.post("/runsten", express.raw({ type: "application/json" }), (req, res) => {
  try {
    const event = wh.verify(req.body, req.headers as Record<string, string>) as {
      type: string;
      data: unknown;
    };
    // event.type, event.data
    res.sendStatus(204);
  } catch (e) {
    if (e instanceof WebhookVerificationError) return res.sendStatus(401);
    throw e;
  }
});
```

### Without a library

The signature is an HMAC-SHA256, in four steps:

1. **The key**: the secret without its `whsec_` prefix, decoded from base64.
2. **The content**: the `webhook-id`, the `webhook-timestamp` and the raw body, joined by dots: `id.timestamp.body`.
3. **The signature**: `base64(HMAC-SHA256(key, content))`; the header carries it after `v1,`.
4. **The comparison**: split the `webhook-signature` header on spaces, keep the entries that start with `v1,`, and compare each with yours **in constant time** (`hmac.compare_digest`, `crypto.timingSafeEqual`, `hmac.Equal`: never `==`). One that matches is enough.

Also compare the `webhook-timestamp` with your clock, and refuse a delivery more than five minutes away from it, either way: a signed delivery someone recorded cannot then be sent again later.

```python
import base64, hashlib, hmac, time

def verify(secret: str, headers: dict, body: bytes, tolerance: int = 300) -> bool:
    key = base64.b64decode(secret.removeprefix("whsec_"))
    msg_id, timestamp = headers["webhook-id"], headers["webhook-timestamp"]
    if abs(time.time() - int(timestamp)) > tolerance:
        return False
    content = f"{msg_id}.{timestamp}.".encode() + body
    expected = base64.b64encode(hmac.new(key, content, hashlib.sha256).digest()).decode()
    return any(
        hmac.compare_digest(expected, sig.removeprefix("v1,"))
        for sig in headers["webhook-signature"].split()
        if sig.startswith("v1,")
    )
```

Standard Webhooks' test vector, to check your code: the secret `whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw`, the id `msg_p5jXN8AQM9LWM0D4loKWxJek`, the timestamp `1614265330` and the body `{"test": 2432232314}` give `v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=`.

## Replying

Reply with a **2xx** status as soon as you have verified and stored the event, and do the slow work afterwards: Runsten waits **10 seconds** for the status, and anything else (a timeout, a connection refused, a 4xx or 5xx status) is a failure. A **redirect is a failure** too: Runsten does not follow it, so give the final address.

## Retries and idempotency

A failed delivery is sent again, after **1 minute, 5 minutes, 30 minutes, 2 hours, 5 hours, 10 hours, 14 hours, 20 hours and 24 hours**, each delay with a random spread of ±10 %: a little over three days in all. If the last attempt fails, the delivery is **abandoned**: it is not sent again, and the settings tell it did not arrive.

So an event may arrive **more than once**, and **not necessarily in order**; and one your receiver could not take for three days never arrives:

- A delivery sent again has the **same `webhook-id`** and the same body: keep the IDs you handled, and ignore one you have seen. Your receiver may also have handled the first attempt and failed to answer it.
- To order trips and charges, use their `end` times, not the order of arrival.
- For a complete history, reconcile with the API: `GET /api/v1/vehicles/{vehicle}/trips` and `…/charges` over the period your receiver was down.

## When an address is disabled

An address is **disabled**, and nothing more is queued for it, when:

- it answers **`410 Gone`**: you told Runsten it is no longer there; or
- every delivery to it has failed for **five days**.

The settings show it, and why. Its deliveries still waiting are abandoned. Once the receiver is back, **enable it again** in the settings: it receives the events from then on, and **not** those of the days it was disabled.

You can also disable an address yourself, to pause it. The events settled meanwhile are not sent either.

## Rotating the secret

If a secret leaked, or to change it regularly, ask for a new one in the settings. It is shown once, like the first. The **previous secret still signs for 24 hours**: during that time every delivery carries both signatures in `webhook-signature`, so your receiver accepts either, and you can change the secret on your side without losing a delivery. Libraries do it for you; written by hand, it is the loop over the entries of step 4.

## Limits

- 10 addresses per account.
- 10 seconds for the receiver to answer, from the connection to the status.
- Redirects are not followed.
- TLS 1.2 or later for `https://`, with a certificate a public authority issued.
- Runsten sends nothing else than the events above, and takes no command back: what your receiver answers is read for its status only.

## Self-hosting

An instance posts to addresses on your own network by default, in `http://` or `https://`: an n8n or a Node-RED next to it works as is. In Docker, the address is seen from the `collector` container, which sends the events: `http://n8n:5678/webhook/…`, not `localhost`.

`RUNSTEN_PRIVATE_DESTINATIONS=false` in `.env` (the setting [MQTT](./mqtt.md#self-hosting) uses too) restricts the instance to receivers on the Internet over TLS: it refuses `http://` and every address that is loopback, private, link-local or reserved, checked again at each delivery. Set it for an instance whose users are not all trusted, so that an address cannot be used to reach the server's own network.

## Privacy

A trip and a charge carry positions and addresses. With a webhook you send them to a service **you choose**: check what it does with them, and prefer an address you control. Runsten keeps the deliveries, with the events they carry, for **30 days after they end** (delivered or abandoned), then deletes them. The settings list the latest ones, without their content, so that you can see what arrived.
