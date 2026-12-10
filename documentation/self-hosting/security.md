---
description: "Is self-hosting Runsten safe: what it stores and how, what the stack exposes, what leaves the server, what is yours to do, and how to report a flaw."
---

# Security

A self-hosted Runsten holds the credentials of your cars and where they have been. This page says how Runsten protects them, and what is left to you, the instance's owner.

## What Runsten stores, and how

- **The makers' credentials** (access and refresh tokens, application keys, the credentials and passwords given on the Connection page), the passwords of the MQTT brokers, the secrets of the webhooks, and an import's token until the import ends: encrypted in the database with AES-256-GCM under `RUNSTEN_TOKEN_KEY`, each bound to its account. The key is read from `.env` and stored nowhere else: a copy of the database alone does not give them.
- **The users' passwords**: hashed with argon2id, never stored nor logged in clear, 15 characters at least ([Users](./users.md)).
- **The sessions and the personal access tokens**: only their SHA-256 fingerprint is stored, so that a stolen table gives none that works. The session cookie is `HttpOnly`, `SameSite=Lax`, and `Secure` over https.
- **The collected data** (the readings, trips, charges, positions and VINs): not encrypted by Runsten. It lives in the `runsten_postgres` volume, in the backups, and for a week in the archives of the accounts' exports, as protected as the disks they are on.
- **The logs**: each request's method, path, status and duration; never a header, a password, a token or a key.

## What the stack exposes

- **The host's loopback only**: the web interface on `127.0.0.1:8082`, `runsten-api` on `127.0.0.1:8081`, the collector's debug page on `127.0.0.1:8090` when enabled; PostgreSQL on no port, on an internal network only `api` and `collector` join, as `runsten`, which is not a superuser ([Installation](./index.md#what-the-stack-exposes)).
- **`runsten-api`** accepts plain http on a loopback address only, refuses the requests that change state when their `Origin` does not match the host, and, after 10 failed sign-ins within 15 minutes for a username or from an address, refuses the next ones until the 15 minutes are over ([Users](./users.md)).
- **`runsten-web`** holds neither a database nor a secret: it serves the interface, with a Content Security Policy, and relays to `runsten-api`.
- **The images** are distroless, without a shell, and run as a user other than root; each release publishes them with their SBOM and provenance ([Images](./index.md#images)).

## What leaves the server

- The calls to the makers' APIs, with your credentials, and the vehicles' pictures, fetched from the makers' sites.
- Only when you turn them on: the positions outside your places to the [reverse geocoder](./addresses.md) you choose, the [map tiles](./maps.md) (fetched by the browser, so their provider sees the areas shown), the [check for a newer release](./updating.md) on GitHub, once a day, and what the accounts send to their MQTT brokers and webhooks.

Nothing else: Runsten sends no usage statistics.

## What is yours to do

- **https**: put the web interface behind a [reverse proxy](./reverse-proxy.md), or open it on the server itself or through an SSH tunnel. Never publish the debug page: it shows VINs and locations. `runsten-api`'s own port needs no publishing either.
- **The key**: keep `.env` readable by you alone (`chmod 600 .env`), and a copy of `RUNSTEN_TOKEN_KEY` in a password manager, apart from the backups. Should `.env` and a backup leak together, revoke the credentials at each maker and connect the cars again.
- **The updates**: only the latest release gets security fixes ([Updating](./updating.md)). Follow the [releases](https://github.com/runsten-app/runsten/releases) (on GitHub, **Watch → Custom → Releases**), or let the instance tell a newer one (`RUNSTEN_UPDATE_CHECK=true`). Keep the server itself, its system and Docker, up to date too.
- **The backups**: they hold the VINs and the positions. Copy them off the server and protect them as you protect the server ([Backup and restore](./backup.md)).
- **The password**: a passphrase or one from a password manager, used nowhere else.
- **On the Internet**: `RUNSTEN_WEB_NOINDEX=true` asks search engines not to index the instance. For an uptime monitor, the health report asks for a token of its own (`RUNSTEN_HEALTH_TOKEN`).
- **Users you do not all trust**: by default the MQTT brokers and the webhooks may be on the server's own network, in plain `mqtt://` and `http://`. `RUNSTEN_PRIVATE_DESTINATIONS=false` restricts them to the Internet, over TLS, so that the address a user gives cannot reach the server's network ([MQTT](../guide/mqtt.md#self-hosting), [Webhooks](../guide/webhooks.md#self-hosting)).

## Reporting a flaw

Do not open a public issue: report it privately through GitHub's [Report a vulnerability](https://github.com/runsten-app/runsten/security/advisories/new) form, as the [security policy](https://github.com/runsten-app/runsten/blob/main/SECURITY.md) describes. You get an answer within a week.
