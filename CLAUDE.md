# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Linked Projects

| Repository | Local path | Role |
|---|---|---|
| [evsys](https://github.com/ruslan-hut/evsys) | `~/projects/evsys` | OCPP central system; writes the MongoDB documents this service reads |
| [evsys-front](https://github.com/ruslan-hut/evsys-front) | `~/projects/evsys-front` | Angular web app (operator/admin) |
| Wattbrews | `~/projects/WattBrews` | Android app, Jetpack Compose + Kotlin (`energy.h2plt.evcharge`); REST + WebSocket |
| wattbrews-web | `~/projects/wattbrews-web` | Angular 21 web app; REST + one global WebSocket |

### Rule: this API has clients that cannot be updated in lockstep

evsys-front is only one of four consumers. The Android app in particular ships
through the Play Store and released versions stay in use long after a deploy -
a user on an old build cannot be made to upgrade. **Treat every response shape
and endpoint as a published contract.**

Safe:
- Adding a field to a response
- Adding an endpoint
- Adding an optional request field, decoded as a pointer so an absent value is
  distinguishable from a zero one and leaves stored data alone

Breaking - needs a new endpoint or an explicit version, never an edit in place:
- Removing or renaming a response field, or changing its type or units
- Making an optional request field required, or tightening validation
- Changing an endpoint's path, method, or status codes

No compile error will warn about a break - the clients are separate codebases.
Before changing a shape, grep all four for the JSON field name:

```bash
grep -rn "field_name" ~/projects/evsys-front/src ~/projects/wattbrews-web/src \
  ~/projects/WattBrews/app/src
```

### Rule: entity structs mirror evsys, by hand

evsys owns the schema and writes the documents; the structs in `entity/` are a
hand-maintained copy. Go's BSON decoder ignores document fields with no
matching struct member, so a field added in evsys reaches no client and nothing
fails loudly. When a field appears in `~/projects/evsys/entity/`, mirror it
here with the same bson tag, add it to `ChargeState` in
`entity/charge_state.go` if it belongs to a transaction - the transaction
detail endpoint returns that DTO, not the entity - and carry it into the
mapping in `impl/database/mongo.go`.

`UpdateChargePoint` writes a named `$set` list rather than replacing the
document, which is what keeps fields this service does not model from being
wiped on save. Keep it that way.

### Rule: payment plan and price

The same text stands in the CLAUDE.md of evsys and evsys-back; change both.

- A tag with no username gets no plan and `payment_amount` 0 (CC terminal
  sessions are paid on the terminal).
- Otherwise the user's own active plan, if now is inside its window; else the
  default plan, read from the database at every start. There is no plan per
  location.
- The window (`start_time` / `end_time`, "15:04") is wall-clock time in
  `time_zone` from the config (Europe/Madrid on prod, `vars.TIME_ZONE` in both
  repos; the two services must agree). No start and end - always; only one -
  never; start after end runs past midnight; both ends inclusive.
- Price in cents, each part rounded down: the first 60 minutes carry no hourly
  part, after that whole minutes × `price_per_hour` / 60; plus Wh consumed ×
  `price_per_kwh` / 1000, a negative meter difference counting as 0 (evsys
  `billing.price`). The tests pin the current values; changing the formula or
  the rounding is the owner's decision.
- evsys picks the plan once, at session start (`Affleck.choosePaymentPlan`);
  evsys-back repeats the pick in `Core.startsFree` to decide whether a card is
  needed. evsys `TestChoosePaymentPlanMadridWindow` and evsys-back
  `TestStartsFreeMadridWindow` use the same instants; keep them in step.
- `time_zone` is shared with other uses on purpose (evsys logs, evsys-back
  nothing else as of P-273) rather than a separate plan key: one value to keep
  equal across the two services, not two.

## Build and Run Commands

```bash
# Download dependencies
go mod download

# Run locally (mock DB, no MongoDB required)
go run ./main.go -conf config.yml -log ./logs

# Build binary
go build -v -o evsys-back

# Run tests
go test ./...

# Format and vet
go fmt ./...
go vet ./...
```

## Project Overview

Go 1.24 backend for EV charging management. Exposes REST API (`/api/v1`) and WebSocket (`/ws`) for managing users, locations, charge points, transactions, and payments.

## Architecture

```
main.go                     Entry point: parses flags, loads config, initializes components
    ↓
config/                     YAML configuration loader (cleanenv)
    ↓
impl/                       Core implementations
├── core/                   Business logic orchestrator - aggregates all services
├── database/               MongoDB persistence (mongo.go)
├── database-mock/          In-memory mock for local dev (returns stubs)
├── authenticator/          Token-based auth + optional Firebase
├── redsys/                 Redsys payment gateway client (MIT payments, preauth, refunds)
├── brevo/                  Brevo (Sendinblue) transactional email client
├── mail/                   Scheduled report-mail service (daily/weekly/monthly)
├── aireport/               Weekly AI analysis: snapshot → OpenAI → email (docs/ai-report.md)
├── openai/                 OpenAI Responses API client
├── nomadus/                Roaming tariffs from Nomadus
├── oauth/                  OAuth 2.1 authorization server guarding the MCP endpoint
├── reports/                Statistics generation
├── status-reader/          Transaction state management
└── central-system/         External API proxy
    ↓
internal/mcpserver/         MCP server: read-only tools over the data (see docs/mcp.md)
internal/api/
├── http/server.go          Chi router, WebSocket pool, middleware stack
├── handlers/               REST endpoints (users/, locations/, transactions/, payments/, report/)
├── middleware/             authenticate (token validation), timeout (5s REST, mcp.request_timeout for /api/v1/mcp)
└── lib/                    Utilities (logger, validate, api/response, api/request)
    ↓
entity/                     Domain models and DTOs (26 files)
```

## Key Patterns

**Repository Pattern**: All handlers depend on interfaces defined in `impl/core/`, not concrete implementations. Storage is switchable between MongoDB and in-memory mock via config.

**WebSocket Pool**: `internal/api/websocket` (`pool.go`, `client.go`); two subscription types: log-event, charge-point-event. Since P-234 the pool has no goroutine: a mutex-guarded client set, delivery on a copy of it, and sends that never block (`WsResponse` queues; a full queue of 256 closes the client). A client's `send` channel is never closed; closing cancels the client's context, which stops the write pump and the listeners, and `Unregister` never waits for a delivery. Keepalive: ping 30 s, pong wait 75 s, write deadline 10 s (constants in `client.go`). Keep these rules when changing it: a blocking send there stops events for every client.

**WebSocket privacy (P-150, P-230)**: what a client gets depends on who signed in, decided in evsys-back on the way out:
- `ListenTransaction`: the price (response `price`, `meter_value.price`) only for the session's owner, admins and operators - `Core.SeesTransactionInFull`, the same rule as `/transactions/info` (`impl/core/transaction_privacy.go`).
- `ListenLog` (`log-event`, the whole evsys log): admins and operators only; the pool checks the role again on fan-out. `StopListenLog` (evsys-front, on leaving the page; P-260) returns a client on `log-event` to the default `charge-point-event`; `StopListenChargePoints` is accepted and changes nothing, since that subscription is everyone's default.
- Stopping a session (WS `StopTransaction`, `POST /csc` `RemoteStopTransaction`; P-233): admins and operators always; anyone else only their own running session, on the charge point and connector it runs on - `Core.checkStopAccess` (`impl/core/stop_access.go`), one check for both paths. A refused WS stop is answered `{status: error, stage: stop, info, id}`: the clients wait for the stop stage. `/csc` `RemoteStartTransaction` is admins and operators only - its payload is the id tag the session is billed to; users start over the WebSocket, which always sends their own tag.
- A refused or failed WS `StartTransaction` (card check, unpaid session, central system; P-245) is answered `{status: error, stage: start, info, id: -1}`; `info` is `core.StartRefusalInfo` - one user-facing text per sentinel in `impl/core/start_errors.go`, never the error text. A new refusal in the start path gets a sentinel there, or the client sees the general text.
- WS `StartTransaction` needs a usable card unless the session would be billed on a free plan (P-251, `Core.startsFree`): the plan is picked as evsys picks it at session start (billing `choosePaymentPlan`) - the user's own active plan while its `start_time`/`end_time` window is open, else the default - and is free when `price_per_kwh` and `price_per_hour` are both 0. Unpaid sessions are settled first on every plan. Keep `PaymentPlan.IsCurrentTimeRange` in step with evsys; see "Rule: payment plan and price".
- `charge-point-event` (on by default for every connection, signed in or not): RFID tags in `info` masked for everyone else (`internal/api/websocket/rfid_mask.go`). The masking knows the evsys log formats one by one; when evsys adds a log text with an id tag, add its format there.

**Structured Logging**: Uses `log/slog`. Environment determines output format:
- local: text to stdout (DEBUG)
- dev: JSON to file (DEBUG)
- prod: JSON to file (INFO)

**Backend log page (P-259)**: records of Warn and above are also written to `back_log`, which `/log/backend` and MCP `read_log back` read (`internal/lib/logger/backlog.go`): a tee handler queues them (1024, a full queue drops and counts), one writer goroutine started in `main.go` after Mongo connects; its own errors go to the file only. `mod` becomes the category. TTL 30 days (`EnsureBackLogIndexes`). Log levels on `back_log`/`payment_log` are the marks the pages read: `entity.LogLevelError` `!`, `LogLevelWarn` `?`, `LogLevelInfo` `i`; payment records before P-259 carry `error`/`info`.

**Secret Masking**: `internal/lib/sl/sl.go` provides `sl.Secret()` that shows only first 5 characters in logs.

**Redsys Payment Integration**: `impl/redsys/` provides the Redsys REST API client behind an adapter pattern (`core.RedsysClient` interface). Supports:
- **Preauthorization/Capture** — two-phase payment: hold amount, then capture later
- **Direct MIT Payment** — Merchant Initiated Transaction using stored card tokens (PSD2 exempt)
- **Refunds** — full (by transaction) or partial (by order)
- **Webhook notifications** — async Redsys callbacks via `POST /api/v1/payment/notify` (unauthenticated)
- **Per-order locking** — `sync.Map`-based mutex in Core for concurrent payment safety
- **Payment method fallback** — auto-switches to alternative method when FailCount > 0
- **Debt collection** — a captured payment, or a card enrolled/saved, triggers `collectDebts`: the user's failed payments (exhausted retries included) are charged one by one on that card. Orders carry `debt: true`; their decline does not raise the card's fail count, does not requeue an exhausted debt, and the debt rests 24 h (`debtRetryGap`)
- **DisablePayment mode** — bypasses Redsys calls for testing (`redsys.disable_payment: true`)

**Mail Reports (Brevo)**: `impl/brevo/` posts transactional emails to the Brevo HTTP API; `impl/mail/` runs a goroutine that wakes daily at 06:00 UTC and dispatches per-charger statistics to admin-managed subscribers (daily / weekly on Mon / monthly on the 1st). See [docs/brevo-setup.md](docs/brevo-setup.md) for provider setup.

## Configuration

Two config files:
- `config.yml` - Local development (hardcoded values, mongo disabled)
- `back.yml` - Deployment template with `${ENV_VAR}` placeholders

Key config sections: `listen` (server), `mongo` (database), `central_system` (external API), `firebase_key` (optional auth), `redsys` (payment gateway), `brevo` (mail provider), `mcp` (MCP server and its OAuth).

### Redsys Payment Config

```yaml
redsys:
  enabled: false              # Enable Redsys integration
  disable_payment: false      # Bypass Redsys API calls (test mode — marks transactions as paid)
  merchant_code: ""           # Redsys merchant code
  terminal: "001"             # Terminal ID
  secret_key: ""              # Base64-encoded secret for signature generation
  rest_api_url: "https://sis-t.redsys.es:25443/sis/rest/trataPeticionREST"  # Test endpoint
  currency: "978"             # ISO 4217 currency code (978 = EUR)
  api_key: ""                 # API key for service-to-service auth (central system → payment endpoints)
```

### Brevo Mail Config

```yaml
brevo:
  enabled: false                                   # Enable scheduled report emails
  api_key: ""                                      # Brevo v3 API key (xkeysib-...)
  sender_name: "EVSys Reports"                     # From-name shown in inbox
  sender_email: "noreply@example.com"              # Verified Brevo sender address
  api_url: "https://api.brevo.com/v3/smtp/email"   # Brevo transactional endpoint
```

See [docs/brevo-setup.md](docs/brevo-setup.md) for full provider walk-through.

1. With mock DB (no external dependencies):
   ```bash
   go run ./main.go -conf config.yml -log ./logs
   ```
   Test token: `12345678901234567890123456789000` (user: test, access level 1)

2. With MongoDB: Set `mongo.enabled: true` in config.yml and provide connection details.

## Adding New Features

**New REST endpoint:**
1. Create handler in `internal/api/handlers/{domain}/`
2. Register route in `internal/api/http/server.go`
3. Define request/response entities in `entity/`

**New database operation:**
1. Add method to repository interface in `impl/core/`
2. Implement in both `impl/database/mongo.go` and `impl/database-mock/mock-db.go`

**New Redsys transaction type:**
1. Add constant in `impl/redsys/client.go`
2. Add method to `Client` (use `sendRequest`/`performMITTransaction`/`performSimpleTransaction`)
3. Add corresponding method to `core.RedsysClient` interface + request type in `impl/core/core.go`
4. Add adapter method in `impl/redsys/adapter.go`

## Payment API Endpoints

User-authenticated (require user token):
- `GET /api/v1/payment/methods` — List user's payment methods
- `POST /api/v1/payment/save` — Save a payment method
- `POST /api/v1/payment/update` — Update a payment method
- `POST /api/v1/payment/delete` — Delete a payment method
- `POST /api/v1/payment/order` — Create a payment order

`POST /payment/order` (P-285, `impl/core/payment_order.go`) only enrolls cards,
which is all the clients use it for. Taken from the body: amount, currency,
description and an `identifier` that must be the user's own card; everything
else is the server's. A `transaction_id` is refused: the Redsys answer would
count as payment of the session whatever the amount. An `order` number writes
nothing - the own open order comes back as stored, any other gets one and the
same refusal. New orders are inserted with `AddPaymentOrder`, which never
replaces a stored one; `SavePaymentOrder` is an upsert by number, and
`payTransaction` still numbers its orders with it.

API-key-authenticated (service-to-service, `Authorization: Bearer {api_key}`):
- `GET /api/v1/payment/pay/{transactionId}` — Initiate direct MIT payment
- `GET /api/v1/payment/return/{transactionId}` — Full refund for transaction
- `POST /api/v1/payment/return/order/{orderId}` — Partial refund (JSON body: `{"amount": N}`)

Unauthenticated (Redsys webhook):
- `POST /api/v1/payment/notify` — Redsys async payment notification

## Invoice Profile API Endpoints

User-authenticated; the profile (tax id, address) is stored in `invoice_profiles`, one document per user, and is only returned to its owner:
- `GET    /api/v1/invoice/profile` — Own profile; empty with `enabled: false` if none
- `PUT    /api/v1/invoice/profile` — Save `{enabled, consent, kind, name, tax_id, email, address, city, postal_code, province, country_code}`; `enabled: true` requires `name`, `tax_id`, `address`, `city`, `postal_code`, `consent` and checks the ES tax id checksum (`kind` defaults to `person`, `country_code` to `ES`); the server sets `consent_at` once
- `DELETE /api/v1/invoice/profile` — Remove the profile with all its data

`holded_contact_id` is server-only (never in JSON, never overwritten by a save).

### Holded client

`impl/holded` is a thin client of the Holded API (contact, invoice, approve, payment, send); config section `holded` (`api_key` only in the config, never in MongoDB; `enabled: false` by default, so nothing below runs). Request shapes follow the public docs and have not been run against a live account. `*holded.Error` tells the caller what to do: `Retryable()` (no answer, 429, 5xx), `Ambiguous()` (the document may exist - Holded has no idempotency key), `Unauthorized()` (key or permission problem), `Wait()` (Retry-After).

### Invoice queue

`impl/core/invoice.go`. With `holded.enabled`, `processPaymentResponse` queues an `InvoiceJob` (collection `invoice_jobs`, unique index on `transaction_id` created at startup by `ensureInvoiceIndexes`) on a successful Redsys answer, when `PaymentBilled >= PaymentAmount > 0`, the payer is an app user, and the user's profile is `enabled` with consent. Never use `PaymentBilled >= PaymentAmount` alone as proof of payment: failed sessions get it set too. The payment processor tick (5 min, started with Redsys) runs `processInvoices`, one job at a time; a Holded failure never touches the payment.

Steps, each saved before the next: contact (id kept on the profile) -> create invoice (id saved at once) -> approve -> register payment. A retry continues after the last finished step. Failures: 429/5xx/no answer on approve are retried with backoff (1 min ... 24 h, 6 attempts, then `failed`); 401/403 waits an hour without counting an attempt; other 4xx -> `failed`; an ambiguous failure of a *creating* call (create invoice, add payment) -> `needs_check`, never repeated: look in Holded for the document with `custom_fields.transaction_id`. Failures are in the payment log (category `invoice`) and slog errors. Operators (`RequirePowerUser`) work the stopped jobs over HTTP:
- `GET  /api/v1/invoice/jobs` — `failed` and `needs_check` jobs; `?all=true` every job, newest first, at most 500
- `POST /api/v1/invoice/jobs/{transactionId}/resolve` — `{action, holded_invoice_id?}`, only for a `failed` or `needs_check` job: `retry` (back to `pending` from the stored step, attempts reset), `done` (finished by hand in Holded), `skip` (no invoice). `holded_invoice_id` is the document the operator found in Holded: a job without an id then continues from approval instead of creating a second invoice; a different id than the stored one is refused. Retrying a `needs_check` job without it creates the invoice again - check the account first. A job whose progress is held in memory (failed save) is refused until a restart. Every decision goes to the payment log (category `invoice`) with the operator's name; `last_error` keeps the decision and the previous error. Document settings (`holded.tax`, `number_line_id`, `treasury_id`, `description`) are empty until the accountant decides; the price goes to Holded as the amount charged, so with a tax code set compare the first invoice's total to the payment to the cent. Not done yet: sending the document, updating a changed contact, refunds (credit note), transaction field with the invoice number, a Telegram alert (evsys-back has no Telegram).

## Saving a Charge Point

`POST /api/v1/point/{id}` is admin only (`RequireAdmin`, and `requireAdmin` in
core), P-283; the access level is checked on top. The body's `charge_point_id`
must equal the id in the path, else 400. `GET /point/{id}`, `/chp` and
`/locations` stay open to every signed-in user: the apps read them.

## User Accounts: Who Sets Role and Level

P-284; rules in `impl/authenticator/user_access.go`, checked under the
authenticator's lock before anything is written. A refusal wraps
`entity.ErrAccessDenied` and is answered 403.
- `POST /users/register` (no token, invite code) reads only
  `entity.UserRegistration`: username, password, name, email, invite code in
  `token`. Role, access level, plan and group are the server's; sent ones are
  ignored without an error. Never decode that body into `entity.User`.
- Create, update, delete: an admin - anyone. An operator - regular users only
  (role empty or `user`), access level not above their own before and after; on
  their own account everything but role and access level.
- No answer carries the password hash.

## Station Password

Admin only (`RequireAdmin`, and `requireAdmin` in core), P-282. The password a
charge point connects with (OCPP over HTTP Basic auth); evsys checks it.
- `GET /api/v1/point/{id}/password` — `{charge_point_id, is_set, updated_at?}`
- `PUT /api/v1/point/{id}/password` — `{password}`, same answer; 400 against the rules, 404 unknown station (exact id)

Contract with evsys (its `entity/charge_point_credentials.go`, `stationauth`):
collection `charge_point_credentials`, one document per station with
`charge_point_id`, `password_hash` (lower-case hex SHA-256, no salt) and
`updated_at`. evsys rereads it every minute and owns the unique index
(migration 006); do not create it here. Rules: 16-20 latin letters and digits,
at least one letter outside a-f; the same as evsys `ValidatePassword` except for
the upper bound, which only this service has.

The password, its hash and the request body never go to a response, an error or
a log: errors are written to `back_log` and sent to the client. Keep them out of
`ChargePoint` and the `/point/{id}` and `/chp` answers.

## Mail Subscription API Endpoints

Admin/operator only (`RequirePowerUser`):
- `GET    /api/v1/mail/subscriptions`               — List all subscriptions
- `POST   /api/v1/mail/subscriptions`               — Create subscription `{email, report, period, user_group, language, enabled}`
- `PUT    /api/v1/mail/subscriptions/{id}`          — Update subscription
- `DELETE /api/v1/mail/subscriptions/{id}`          — Delete subscription
- `POST   /api/v1/mail/subscriptions/{id}/send-now` — Trigger an immediate report email
- `POST   /api/v1/mail/test`                        — Send a minimal diagnostic email `{email}` to verify Brevo

`period` is one of `daily | weekly | monthly`. `user_group` matches the same value the frontend statistic page sends as the `group` query param (e.g. `default`, `office`).

`report` is `statistic` (default, and every document written before the field
existed) or `ai_analysis`; `language` is `es` (default) or `en`;
`location_ids` limits an AI analysis to some locations (absent keeps the
stored list on update, `[]` means the whole network). An
`ai_analysis` subscription needs neither period nor group, and the statistic
scheduler skips it. An update that omits `report`/`language` keeps them.

## AI Analysis

Weekly OpenAI report on the network's health, emailed to the `ai_analysis`
subscribers. Admin-only API under `/api/v1/ai` (settings, test, run, reports,
preview, usage); the OpenAI key is `openai.api_key` in the config and never
stored in MongoDB. Collections `ai_settings`, `ai_reports`, `ai_usage`. Every
request is recorded with its cost; model prices live in `entity.AIModels()` -
update them when OpenAI reprices. See [docs/ai-report.md](docs/ai-report.md).

## Site Energy (gok-cs)

Batteries, PV and grid of the sites are read from gok-cs (`impl/gok`, config
block `gok`, secret `GOK_SERVICE_TOKEN`, vars `GOK_ENABLED`, `GOK_URL`) and
never stored here. `impl/core/energy.go` resolves a site by EVSys location
(gok's `evsys_location_ids`) or by agent id/name, reads dates in the site's
local calendar, and adds the charging load of its locations. MCP tools
`energy_sites`, `site_energy_*`, `battery_sessions`; REST `GET
/api/v1/energy/sites` and `/api/v1/energy/{id}/now|series|summary|sessions`
(power users, 30 s timeout). gok-cs failing must surface as
`entity.ErrEnergyUnavailable` (502), never as zeros. See
[docs/mcp.md](docs/mcp.md#site-energy-gok-cs).

## Roaming Tariffs (Nomadus)

`GET /api/v1/roaming/tariffs`, no sign-in: id, currency, `price_per_kwh`
without VAT, `last_updated`, for the public page `/roaming-tariff` of
evsys-front that partner contracts refer to. Nomadus owns the tariffs;
`impl/nomadus` reads its `GET /svc/v1/tariffs` (config block `nomadus`, secret
`NOMADUS_SERVICE_TOKEN`, vars `NOMADUS_ENABLED`, `NOMADUS_URL`) and stores
nothing. Answers are cached 5 minutes, one request at a time, 30 s rest after a
failure. On failure the last good answer is served; without one 502, switched
off 503. A zero price or an empty list is a failure, never an answer. The
endpoint is public: add no internal data (app plans, error causes) to it. The
price is the sum of the `ENERGY` components, as Nomadus bills it; keep the two
in step. See [docs/api-endpoints.md](docs/api-endpoints.md#get-apiv1roamingtariffs).

## Site Concurrency Report

`GET /api/v1/report/concurrency?from=&to=&location_id=&min_sessions=` answers,
per location, when sessions overlapped and how much the site drew. It reports
two peaks that must not be confused: `peak_assigned_amps` is what the load
balancer permitted, `peak_power_watts` what the chargers measured. See
[docs/api-endpoints.md](docs/api-endpoints.md#get-apiv1reportconcurrency).

The interval sweep lives in `entity/concurrency_report.go` as a pure function,
not in the aggregation, because its edge cases - sessions that touch without
overlapping, ties, a session still running, one that began before the window -
are where the report is right or wrong and are worth unit tests. What has to be
in the pipeline is the meter-value explosion, which is covered by the
MongoDB-backed tests in `impl/database/concurrency_test.go`. Those are skipped
unless `MONGO_TEST_URI` is set, so `go test ./...` stays green without Docker:

```bash
docker run -d --name evsys-test-mongo -p 27019:27017 mongo:7
MONGO_TEST_URI=mongodb://localhost:27019 go test ./...
```

## MCP Server

`/api/v1/mcp` serves MCP clients (Claude, Claude Code) read-only tools over
charge points, transactions, logs and the workload reports. It authenticates
with OAuth access tokens issued by `impl/oauth`; the consent step is a page in
evsys-front (`/oauth/authorize`) that signs the user in as usual and posts the
decision with the user's API token. Only admins and operators can connect, and
the user is reloaded on every call. Full reference: [docs/mcp.md](docs/mcp.md).

Deployment needs nginx to forward `/.well-known/oauth-authorization-server`,
`/.well-known/oauth-protected-resource` and `/.well-known/openid-configuration/api/`
to the backend: OAuth discovery starts at the site root, where the evsys-front
SPA otherwise answers 200 with HTML and breaks it (docs/mcp.md, Reverse proxy).

```yaml
mcp:
  enabled: false
  public_url: "https://wattbrews.me"        # MCP endpoint = {public_url}/api/v1/mcp
  frontend_url: "https://wattbrews.me"      # consent page = {frontend_url}/oauth/authorize
  access_token_ttl: 60                       # minutes
  refresh_token_ttl: 30                      # days
  request_timeout: 60                        # seconds, MCP requests only
```

When changing it:
- Tools read through the `Inspect*` methods in `impl/core/inspect.go` and the
  existing report methods, so they keep the REST access rules. Add a tool in
  `internal/mcpserver/tools.go`; return a view from `views.go`, not an entity -
  views leave out credentials (API tokens, card `identifier`/`merchant_cof_txnid`)
  and unset times.
- Every tool result is one JSON object; lists are wrapped (`{count, rows}`) and
  carry a `note` where a field's meaning is not obvious from its name. Bound
  list sizes with a `limit` input.
- The OAuth endpoints answer in the RFC 6749 error shape, not
  `response.Error`: OAuth client libraries parse them.
- `mcp.clients` adds fixed confidential clients (gok-pi): each is bound to its
  `resource`, its tokens live at most an hour and are refused by MCP; it reads
  the user with `GET /api/v1/oauth/userinfo`, which refuses MCP tokens. Keep
  that audience split. Secret: GitHub secret `GOK_OAUTH_CLIENT_SECRET`; a
  client without one is skipped, MCP keeps running (docs/mcp.md).
- Tool output shapes are read by a model, not by the four app clients, so the
  published-contract rule above does not bind them; the OAuth endpoints are
  bound by the RFCs instead.

## Webhook Admin API Endpoints

Admin/operator only (`RequirePowerUser`). Manages the `webhook_subscribers` /
`webhook_outbox` collections written and consumed by evsys (protocol contract:
evsys `docs/WEBHOOKS.md`):
- `GET    /api/v1/webhooks/subscribers`      — List all subscribers (incl. disabled)
- `POST   /api/v1/webhooks/subscribers`      — Create `{name, url, token, events[], is_enabled}`
- `PUT    /api/v1/webhooks/subscribers/{id}` — Update subscriber
- `DELETE /api/v1/webhooks/subscribers/{id}` — Delete subscriber (outbox history kept)
- `GET    /api/v1/webhooks/health`           — Per-subscriber counters: pending/delivered/failed, oldest_pending, last_delivered
- `GET    /api/v1/webhooks/failures`         — Last 100 failed or retrying deliveries (no payload bytes)

`name` must stay unique (evsys enforces a unique index). `events` entries are
exact types (`transaction.start`), prefix wildcards (`transaction.*`) or `*`.
evsys picks up subscriber changes within one minute, no restart needed.

## Deployment

CI/CD via GitHub Actions (`.github/workflows/deploy.yml`):
- Push to master triggers build and deploy
- Replaces env placeholders in `back.yml`
- Deploys to `/usr/local/bin/evsys-back`
- Restarts systemd service `evsys-back.service`

## User Preferences

- **Always verify builds on significant code changes** - Run `go build ./...` (and `go vet ./...` when warranted) after non-trivial backend edits. For the Angular frontend at `~/projects/evsys-front`, run `npm run build` after non-trivial changes. Skip only for purely trivial edits (typos, comments, single-line tweaks).
