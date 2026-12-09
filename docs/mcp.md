# MCP server

evsys-back exposes the EVSys data to MCP clients (Claude, Claude Code, Claude
Desktop, any client speaking the Model Context Protocol) at

```
{public_url}/api/v1/mcp
```

It serves two kinds of work:

- **Technical analysis**: what is offline or faulted, what charge points
  reported (OCPP traffic, connector errors), why a session charged slowly
  (meter values: voltage, current drawn, current offered, assigned amperage).
- **Workload analysis**: the figures of the web statistics and reports pages -
  energy per month/user/charger/hour, power timelines, uptime, site
  concurrency against the load balancer's limits.

Every tool is read-only. A connection acts as the admin or operator who
approved it, under the same access rules the REST API applies to that user.

## Enabling it

```yaml
mcp:
  enabled: true
  public_url: "https://wattbrews.me"        # origin MCP clients reach this backend at
  frontend_url: "https://wattbrews.me"      # evsys-front origin, hosts the consent page
  access_token_ttl: 60                       # minutes
  refresh_token_ttl: 30                      # days
  request_timeout: 60                        # seconds per MCP request
```

Deployment sets `MCP_ENABLED`, `MCP_PUBLIC_URL` and `MCP_FRONTEND_URL` as
GitHub Actions variables; the token lifetimes and timeout keep their defaults
unless added to `back.yml`.

On start with MongoDB, the service creates the indexes of its two collections
(see [Storage](#storage)).

### Reverse proxy (required change)

The OAuth endpoints and the MCP endpoint live under `/api/v1`, which the proxy
already forwards. Discovery does not: an issuer with a path has its metadata at
the site root (RFC 8414), and clients try
`/.well-known/oauth-authorization-server/api/v1/oauth` first. On wattbrews.me
that path currently reaches the evsys-front SPA, which answers `200` with
`index.html` - and MCP client SDKs treat a 200 that is not JSON as a failure
instead of moving on to the next candidate URL. Forward the OAuth well-known
paths to the backend:

```nginx
# <port>: the backend, as for /api/; ^~ keeps regex locations (static files) from winning
location ^~ /.well-known/oauth-authorization-server { proxy_pass http://127.0.0.1:<port>; }
location ^~ /.well-known/oauth-protected-resource   { proxy_pass http://127.0.0.1:<port>; }
location ^~ /.well-known/openid-configuration/api/  { proxy_pass http://127.0.0.1:<port>; }
```

Check with:

```bash
curl -s https://wattbrews.me/.well-known/oauth-authorization-server/api/v1/oauth | head -c 80
# {"authorization_endpoint":"https://wattbrews.me/api/v1/oauth/authorize",...
```

Registration and authorization are unauthenticated, and at most 1000
requests can be pending at once, so rate-limit them per client address in the
proxy; nothing in the backend does:

```nginx
limit_req_zone $binary_remote_addr zone=oauth:1m rate=10r/m;
location ^~ /api/v1/oauth/register  { limit_req zone=oauth burst=5; proxy_pass http://127.0.0.1:<port>; }
location ^~ /api/v1/oauth/authorize { limit_req zone=oauth burst=5; proxy_pass http://127.0.0.1:<port>; }
```

Also allow `request_timeout` on `/api/v1/mcp` in the proxy: reports over a
long period can take tens of seconds. The MCP endpoint answers plain JSON, not
event streams, so no buffering settings are needed.

The backend listens on 127.0.0.1 behind the proxy. The MCP SDK's DNS
rebinding protection rejects exactly that combination (loopback address,
public Host header), so it is disabled; every request is authenticated by
bearer token instead.

## Connecting a client

**Claude (claude.ai, Desktop)**: Settings → Connectors → Add custom connector,
URL `https://wattbrews.me/api/v1/mcp`. Claude registers itself, opens the
consent page, and connects.

**Claude Code**:

```bash
claude mcp add --transport http evsys https://wattbrews.me/api/v1/mcp
```

then `/mcp` in a session to authenticate.

Either way the browser lands on the evsys-front consent page. Sign in if
needed, check the application name and where it returns to, and click Allow.

## Authorization

The backend is both the OAuth 2.1 authorization server and the protected
resource. Users never enter credentials into the OAuth server: the consent page
in evsys-front signs them in the usual way (Google, e-mail link or local
account) and reports the decision with the user's regular API token.

```
MCP client                  evsys-back                         evsys-front (browser)
    |  POST /api/v1/mcp            |                                    |
    |----------------------------->|  401, WWW-Authenticate:            |
    |<-----------------------------|  resource_metadata="..."           |
    |  GET  protected-resource     |                                    |
    |  GET  .well-known/oauth-authorization-server                     |
    |  POST /api/v1/oauth/register |  (dynamic client registration)     |
    |  open browser: GET /api/v1/oauth/authorize?...&code_challenge=... |
    |                              |-- 302 -> /oauth/authorize?request=ID
    |                              |<-- GET  /api/v1/oauth/requests/ID  | (user's API token)
    |                              |<-- POST /api/v1/oauth/requests/ID/approve
    |                              |--> {redirect_url: client?code=..}  |
    |<------------------------------------------------- browser redirect|
    |  POST /api/v1/oauth/token (code + code_verifier)                  |
    |<-- access_token, refresh_token                                    |
    |  POST /api/v1/mcp  Authorization: Bearer <access_token>           |
```

| Property | Value |
|---|---|
| Issuer | `{public_url}/api/v1/oauth` |
| Resource (token audience) | `{public_url}/api/v1/mcp` |
| Scope | `evsys:read` (the only one) |
| Grants | `authorization_code` with PKCE S256 (required), `refresh_token` |
| Client registration | open, RFC 7591; public clients (`none`) or `client_secret_post`/`client_secret_basic` |
| Redirect URIs | `https`, `http` on loopback (any port matches, RFC 8252), private-use schemes of desktop apps |
| Access token | opaque, 60 min, prefix `evsys_at_` |
| Refresh token | opaque, 30 days, rotated on every use, prefix `evsys_rt_` |

Rules worth knowing:

- **Client names are not verified**: registration is open, so anyone can
  register a client called "Claude" and send an admin the consent link. The
  consent page warns, naming the destination host, whenever the code would go
  anywhere other than claude.ai / claude.com or a local listener
  (`known_client: false`).
- **Who can connect**: admins and operators. The consent page tells other
  users they cannot, and the backend refuses their approval.
- **Role changes apply at once**: every MCP request reloads the user. Demote an
  admin and their connections stop working on the next call, not at token
  expiry; their refresh tokens are refused too.
- **Tokens are stored as SHA-256 hashes** only, so the database never holds a
  usable token. MCP tokens are not accepted by the REST API and REST API tokens
  are not accepted by the MCP endpoint.
- **Revocation** (`POST /api/v1/oauth/revoke`, RFC 7009) ends the whole grant:
  revoking either token of a connection invalidates both.
- **Pending requests and codes are in memory**: a request lives 10 minutes and
  a code 5. A restart in between only means clicking Connect again. At most
  1000 requests can be pending.

### Endpoints

Public:

| Method | Path | |
|---|---|---|
| GET | `/api/v1/oauth/protected-resource` | RFC 9728 metadata (announced in 401 responses) |
| GET | `/api/v1/oauth/.well-known/oauth-authorization-server` | RFC 8414 metadata |
| GET | `/api/v1/oauth/.well-known/openid-configuration` | same document, for clients that look there |
| GET | `/.well-known/oauth-protected-resource[/...]` | same document, served once the proxy forwards it (see Reverse proxy) |
| GET | `/.well-known/oauth-authorization-server[/...]` | same document, served once the proxy forwards it (see Reverse proxy) |
| POST | `/api/v1/oauth/register` | dynamic client registration |
| GET | `/api/v1/oauth/authorize` | starts authorization, redirects to the consent page |
| POST | `/api/v1/oauth/token` | code and refresh token grants (form-encoded) |
| POST | `/api/v1/oauth/revoke` | token revocation (form-encoded) |
| GET | `/api/v1/oauth/userinfo` | the user behind a configured client's access token (see below) |

User token (called by evsys-front):

| Method | Path | |
|---|---|---|
| GET | `/api/v1/oauth/requests/{id}` | describes the pending request: client name, redirect host, expiry, `known_client`, `can_approve` |
| POST | `/api/v1/oauth/requests/{id}/approve` | `{redirect_url}` carrying the code; 403 for users who may not connect |
| POST | `/api/v1/oauth/requests/{id}/deny` | `{redirect_url}` carrying `error=access_denied` |

A request is consumed by the decision: a second call returns 404.

### Configured clients (gok-pi)

Besides MCP clients that register themselves, `mcp.clients` in the config
lists fixed confidential clients of other services. gok-pi
(bat.wattbrews.es) signs staff in this way: users and roles stay in
evsys-back.

```yaml
mcp:
  clients:
    - client_id: gok-pi
      client_name: GOK
      secret: "${GOK_OAUTH_CLIENT_SECRET}"   # GitHub secret, same value in gok-pi
      redirect_uris:
        - https://bat.wattbrews.es/api/auth/callback
        - http://localhost:8080/api/auth/callback   # loopback: any port
      resource: https://bat.wattbrews.es
      first_party: true
      access_token_ttl: 60                    # minutes, capped at 60
```

- **Audience.** Each client is bound to its `resource`. Its tokens are issued
  for that resource only, whatever the request asks (another `resource` is
  `invalid_target`); the MCP endpoint refuses them, and the userinfo endpoint
  refuses MCP tokens. Registered MCP clients cannot ask for a client's
  resource either.
- **Confidential.** The code is exchanged server to server with the secret
  (`client_secret_basic` or `client_secret_post`) and PKCE S256. The secret is
  kept in memory as a hash. It must be at least 32 characters; generate it
  with `openssl rand -hex 32` (hex also keeps the `sed` of the deploy workflow
  safe: no `|`, `&` or `\`). An entry with no secret, an unreplaced
  `${...}` placeholder or another error is left out with an error in the
  log, and MCP keeps working: deploying before the secret is set is safe.
  One client per resource.
- **Needs `mcp.enabled`.** The OAuth server only runs with MCP on: switching
  MCP off also stops the gok-pi sign-in.
- **Who.** Same rule as MCP: only admins and operators can approve, and
  refresh refuses a user who no longer is one.
- **Lifetime.** Access tokens live at most an hour, so a changed role or a
  blocked user reaches the client within that time; refresh tokens as for MCP.
- **Consent.** `GET /api/v1/oauth/requests/{id}` returns `first_party: true`
  (and `known_client: true`); evsys-front may then approve without showing the
  page.
- **Userinfo.** `GET /api/v1/oauth/userinfo` with `Authorization: Bearer
  <access_token>` answers `{sub, username, name, role, access_level}`. A token
  of another audience, revoked or expired, or of a user who is no longer an
  admin or operator gets 401 with `WWW-Authenticate: Bearer ...,
  error="invalid_token"`.

## Tools

All inputs are optional unless marked. `from`/`to` take RFC 3339 or a date
(`2026-10-01`); a bare `to` date includes the whole day; times are UTC. Units in
results: Wh, W, A, V, cents of EUR.

| Tool | What it returns |
|---|---|
| `system_overview` | Charge points online/offline, connectors by status, current problems, sessions charging now with their power. The starting point. |
| `list_charge_points` | Charge points with connectors, firmware, last status and error, assigned current limit and the charger's answer to it. `search`, `problems_only`. |
| `get_charge_point` | One charge point in full. `charge_point_id` (required). |
| `list_locations` | Sites with power settings and their charge points. Needs access level 10. |
| `list_active_transactions` | Running sessions of all users, with the latest meter reading. |
| `search_transactions` | Finished sessions in a period (default 30 days), by charge point, user, RFID tag or payment failure; with totals. `limit` default 100, max 1000. |
| `get_transaction` | One session with tariff, payment and the meter value series, evenly sampled to `max_meter_points` (default 120, max 2000). `transaction_id` (required). |
| `read_log` | One log, newest first: `sys` (OCPP traffic), `back` (backend), `pay` (payments), `errors` (connector errors). Filters: period, `charge_point_id`, `search` (substring), `category` (OCPP feature / category / error code), `level`. `limit` default 100, max 1000. `log` (required). |
| `error_summary` | Connector errors counted per charge point, connector and error code, with first and last occurrence. Default 7 days. |
| `energy_report` | Energy and sessions per `month`, `user`, `charger` or `hour` for one user group (default `default`) - the statistics page. Default 30 days. `group_by` (required). |
| `power_report` | Power per `charger`, `session`, or as an `hour`/`day` timeline of fleet load. Default 7 days. |
| `station_uptime` | Connected time per enabled charge point. Default 7 days. |
| `station_status` | Whether each enabled charge point is connected now, and since when. |
| `site_concurrency` | Per location: overlapping sessions, assigned vs measured peak. Default 7 days. |
| `list_users` | Accounts with role, group, last activity. Admins only. |
| `list_user_tags` | RFID tags with owner and note. |
| `payment_retry_queue` | Failed payments waiting for retry. |
| `webhook_status` | Webhook subscriber counters and recent failed deliveries. |
| `energy_sites` | gok sites (one agent with its batteries) and the EVSys locations they serve, sites without a location included. |
| `site_energy_now` | Batteries (SoC, power), PV, grid, site load now; EVSys sessions charging at the site's locations; active alarms; freshness. `location_id` or `site`. |
| `site_energy_report` | Totals of PV, load, import, export, battery charge and discharge, EVSys charging energy, and a 15m / 1h / local-day series with the charging power per interval. `location_id` or `site`, `from`, `to`, `bucket`. |
| `site_energy_balance` | What covered the EVSys charging: PV, battery or grid, split per 15 min in proportion to the site's sources. Up to 31 days. |
| `battery_sessions` | Battery charge/discharge sessions with energy, SoC, price and cost in cents, totals per battery. `limit` default 100, max 500, `offset`. |

The energy tools read gok-cs (see [Site energy](#site-energy-gok-cs)) and
take dates of the site's local calendar, not UTC: `from=2026-12-08` is
00:00 Madrid time. A site is named by `location_id`, or by `site` - a
location id, gok agent id or site name - for the gok sites that serve no
EVSys location (Merce 5, Casa Sapena).

What the tools never return: passwords, API tokens, card tokens
(`identifier`, `merchant_cof_txnid`) and webhook subscriber secrets.

A result above 400 KB is refused with a request to narrow the query: an MCP
client hands the result to the model whole, and one that overflows the
context is worse than an error.

The server is stateless (no MCP sessions): each call stands alone, so a
backend restart does not break a connected client.

## Site energy (gok-cs)

Batteries, PV and grid stay in gok-cs; evsys-back reads its read-only service
API (`/api/svc/v1`, gok-pi `doc/service-api.md`) with the service token and
stores nothing. `impl/gok` is the client; `impl/core/energy.go` puts the
EVSys charging next to it. The same data serve the console under
`/api/v1/energy/*` (openapi.yaml, tag Energy).

```yaml
gok:
  enabled: true
  url: https://bat.wattbrews.es       # gok-cs
  token: "${GOK_SERVICE_TOKEN}"       # = service_token of gok-cs
  timeout: 5                           # seconds per request
```

- **Mapping.** A location belongs to the gok site whose `evsys_location_ids`
  (the charger links in gok-pi) contain it. Nothing is duplicated in this
  config. A location claimed by two sites is refused with both names.
- **Caching.** The site list is reused 5 minutes, the readings of a site 15
  seconds; failures are not cached.
- **gok-cs not answering** (no answer, timeout, 5xx, refused token) is an
  error - REST 502, a tool error in MCP - never zeros. An unknown site is
  404; without the `gok` block the endpoints answer 503.
- **Charging figures.** The power of EVSys sessions is read in 15 minute
  steps (`LocationLoad`, the dashboard's aggregation) and added to the gok
  interval holding each step; `energy_wh` of a period counts only the part
  of a session inside it. `sessions` / `sessions_energy_wh` are the sessions
  that finished in the period, by their meters.
- **Balance.** In every 15 minute interval each consumer of the site is
  taken to draw the same mix of PV, battery discharge and grid import, in
  proportion to their mean powers; the charging energy of the interval is
  split by that mix. It cannot see inside an interval or which circuit feeds
  the chargers, and with several batteries it uses their net power. The
  charging energy is integrated from the sessions' power per minute: an
  estimate, close to but not the same as their meters. Charging in intervals without site data is `unattributed_wh`.
- **Units.** As in the other tools: W, Wh, %, cents of EUR, UTC times; gok-cs
  sends kWh and EUR, converted here.

## Storage

Two collections, owned by this service:

- `oauth_clients` - registered clients. Unique index on `client_id`.
- `oauth_tokens` - `{hash, kind, grant_id, client_id, username, scope, resource,
  expires_at}`. Unique index on `hash`, index on `grant_id`, and a TTL index on
  `expires_at` that lets MongoDB delete expired tokens.

To disconnect everyone at once, drop `oauth_tokens`; to disconnect one user,
delete their documents (`{username: "..."}`).

## Code map

| Path | Role |
|---|---|
| `internal/mcpserver/` | MCP server: tools, input parsing, output views, bearer auth |
| `impl/oauth/` | Authorization server: registration, consent, codes, tokens |
| `internal/api/handlers/oauth/` | HTTP handlers of the OAuth endpoints |
| `impl/core/inspect.go` | Read-only data access for the tools, power users only |
| `impl/database/oauth.go` | OAuth storage |
| evsys-front `components/oauth-consent/` | Consent page |
