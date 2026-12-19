# GoUp

GoUp is a server monitor featuring a web interface and API routes to track server(s) information.

The frontend is built with [React](https://react.dev/) and [Vite](https://vite.dev/), utilizing [μPlot](https://github.com/leeoniya/uplot) for uptime visualization.

The entire frontend directory is embedded directly into the Go server using Go's [embed](https://pkg.go.dev/embed) package. 

**READ BELOW**

This application does not include built-in authentication and is designed for use within a LAN or trusted networks:
1. Developing authentication solutions was not a primary focus, as it falls outside the scope of this project's initial intent.
2. The goal is to avoid imposing a specific authentication solution on users.

Development focusing on security may arise but is not planned hence this warning

## API

A full interactive API reference is available at `/swagger/index.html` when the server is running. Run `make docs` to regenerate it after modifying handler annotations.

UI uses Websocket connection for streaming data from server to client.

Status, TLS, and Service Data are pushed on demand when a full scan succeeds on the server.

Information can also be fetched sending JSON encoded Websocket text messages to a connected websocket client via `/ws`.

| Message | Response |
|---------|----------|
| `{"type": "errors"}` | `/api/errors` |
| `{"type": "rt"}` | `/api/rt` |
| `{"type": "uptime"}` | `/api/uptime` |
| `{"type": "fire" }` | `/api/fire` |

In the UI every push invalidates the current data and re-fetches other information from the server.

## AI Disclosure

Portions of this project were generated with the assistance of AI tools.
All generated code was reviewed and modified by the author.

## Example services.yml

The database path is specified by `db_path` as well as the `db_max_size` which is in the format `<number><size>` (Ex: 1gb, 20mb, 40kb,etc.) the minimum size is rougly 64KB as the database writes in WAL mode so when running it uses a WAL, SHM, and DB file for operation. 

When shrinking the database the system switches off WAL mode so the row deletion (and VACUUM) happens on disk then switches back into WAL mode for concurrent read/writes.

One can also specify whether or not to keep data after stopping the program with `persist_db` being `true` or `false`

Other command line flags can be found running `goUp -help`

Services are defined by their name, URL, and optional fields. Only `db_path`, the service name, and `url` are mandatory; all other fields are optional.

| Service field | Description |
|---|---|
| `url` | URL to monitor |
| `description` | Human-readable label shown in the UI |
| `api_url` | Secondary endpoint to query for API-level health |
| `api_key` | Bearer token sent with `api_url` requests |
| `valid_responses` | List of HTTP status codes considered healthy (default: `["200"]`) |
| `retry` | Number of times to retry a failed request before triggering |
| `active` | Tells the program whether the service is currently being monitored |
| `skip_insecure` | Skips TLS certificate verification for this service (e.g. self-signed or hostname-mismatched certs) |

Triggers fire when a service is detected as down. All trigger types are optional; only configure the ones you need.

- `backoff` — minimum time between trigger activations, e.g. `15s`, `5m`, `1h`. Set at the top level of `triggers` to apply globally. Each trigger type also accepts its own `backoff` field, which overrides the global value for that trigger only; triggers without their own `backoff` fall back to the global setting.
- `mqtt` — publishes service state JSON to a broker
  - `mqtt_broker` — broker URL (e.g. `mqtt://broker.example.com`)
  - `mqtt_user` — username (optional)
  - `mqtt_key` — password (optional)
  - `backoff` — per-trigger override of the global backoff period
- `webhook` — HTTP POST to any URL
  - `webhook_url` — target URL
  - `webhook_key` — `Authorization` header value (e.g. `Bearer <token>`)
  - `custom_message` — JSON object merged with the service payload
  - `backoff` — per-trigger override of the global backoff period
- `smtp` — sends an email via SMTP plain auth
  - `smtp_server` — server and port (e.g. `smtp.gmail.com:587`)
  - `email` — sender and recipient address
  - `app_password` — app password or SMTP credential
  - `backoff` — per-trigger override of the global backoff period
- `gotify` — push notification via a Gotify server
  - `gotify_server` — base URL of the Gotify instance
  - `gotify_app_token` — application token
  - `gotify_application` — application name (optional)
  - `gotify_title` — notification title (default: `GoUp Alert`)
  - `gotify_priority` — priority level 0–10 (default: `5`)
  - `backoff` — per-trigger override of the global backoff period
- `slack` — posts to a Slack channel via bot token
  - `slack_token` — bot OAuth token (`xoxb-...`)
  - `slack_channel` — channel ID used in the POST request (e.g. `C1234567890`)
  - `username` — display name for the bot (default: `GoUp Bot`)
  - `backoff` — per-trigger override of the global backoff period
- `telegram` — sends a message via Telegram Bot API
  - `telegram_token` — bot token from [@BotFather](https://t.me/BotFather)
  - `telegram_channel_id` — chat or channel ID (e.g. `@channelname` or `-100123456789`)
  - `backoff` — per-trigger override of the global backoff period
- `home_assistant` — fires a `goup_alert` event on the HA event bus; use an automation with `trigger: event_type: goup_alert` to act on it. Event data contains a `details` field with downed service info.
  - `ha_url` — base URL of your HA instance (e.g. `http://homeassistant.local:8123`)
  - `ha_token` — long-lived access token
  - `backoff` — per-trigger override of the global backoff period
- `discord` — posts a message to a Discord channel via the bot API
  - `discord_auth` — authorization header value (`Bot <token>` or `Bearer <token>`)
  - `discord_channel_id` — target channel ID (e.g. `123456789012345678`)
  - `backoff` — per-trigger override of the global backoff period

### Example

```yaml
db_path: "./database.db"
db_max_size: "1gb"
persist_db: true

services:
  home_assistant:
    url: "https://ha.example.com/"
    description: "Home automation hub"
    api_url: "https://ha.example.com/api/"
    api_key: "<token>"
    valid_responses: ["200", "201"]
    retry: 2
    active: null # Can be true or null for active monitoring

  truenas:
    url: "http://nas.example.com/"
    description: "NAS storage"
    active: false # Skips fetching data until changed to true or null

  streamer:
    url: "https://streamer.example.com:8080/"
    description: "Internal service with a self-signed cert"
    skip_insecure: true # Skips TLS certificate verification for this service only

triggers:
  backoff: "30m"
  mqtt:
    mqtt_broker: "mqtt://broker.example.com"
    mqtt_user: "<user>"
    mqtt_key: "<password>"
  webhook:
    webhook_url: "https://hooks.example.com/alert"
    webhook_key: "Bearer <token>"
    custom_message: '{ "source": "goUp" }'
    backoff: "5m" # overrides the global 30m backoff for this trigger only
  smtp:
    smtp_server: "smtp.gmail.com:587"
    email: "you@gmail.com"
    app_password: "<app-password>"
  gotify:
    gotify_server: "https://gotify.example.com"
    gotify_app_token: "<token>"
    gotify_title: "GoUp Alert"
    gotify_priority: 5
  slack:
    slack_token: "xoxb-<token>"
    slack_channel: "C1234567890"
    username: "GoUp Bot"
  telegram:
    telegram_token: "<bot-token>"
    telegram_channel_id: "@channelname"
  home_assistant:
    ha_url: "http://homeassistant.local:8123"
    ha_token: "<long-lived-access-token>"
  discord:
    discord_auth: "Bot <token>"
    discord_channel_id: "123456789012345678"
```
## Share links (read-only, proof of concept)

You can give someone a read-only link to the dashboard (issue #125). Create one under **Settings → Public Share Links**, or add it to `services.yml`:

```yaml
share_links:
  - name: Family
    token: <a long random string>
```

The link is `http://<host>:8101/share/<token>/`. It shows Overview, Services and Analytics live, with no Settings tab and no manual refresh. Its websocket refuses `fire` and `ServiceUpsert`, hides API response bodies, and drops viewers as soon as the link is revoked.

To put a share link on the internet, start GoUp with `-share-addr :8102` and expose only that port: it serves the share pages, their websocket and the built assets, and nothing else. Keep `:8101` on your LAN or tailnet.

### Admin sign-in with OIDC (optional)

GoUp can hand admin sign-in to an OpenID Connect provider (Authentik, Keycloak, Authelia, Google and so on), the way Headscale does. GoUp never stores usernames or passwords: it verifies the provider's signed ID token, checks your allow lists and sets its own session cookie. Add an `oidc` block to `services.yml`:

```yaml
oidc:
  issuer: https://auth.example.com/application/o/goup/
  client_id: goup
  client_secret_path: /run/secrets/goup_oidc   # or set GOUP_OIDC_CLIENT_SECRET; omit both for a public client
  redirect_url: https://goup.example.com/oidc/callback
  # scopes: [openid, profile, email]           # the default
  allowed_users: [you@example.com]
  # allowed_groups: [homelab-admins]
  # allowed_domains: [example.com]
```

At least one `allowed_*` list is required, so a public provider can't let in every account it has. Email matches are ignored when the provider marks the email unverified. The flow uses PKCE, state and nonce. Sessions last 7 days and are signed with a key made at startup, so a restart signs everyone out. Share links, `/assets/` and `/health` never need a sign-in. `/logout` signs you out of GoUp. The `oidc` block is read at startup, so restart GoUp after changing it. Behind a reverse proxy, send `X-Forwarded-Proto: https` so cookies are marked Secure.

## Notifications

These are **subject to change** 

- Webhook
- MQTT
- SMTP (via Gmail App Password)
- Slack (via bot token)
- Gotify
- Telegram
- Home Assistant (via event bus)
- Discord

## Building

Requires:
- Node package manager (npm, pnpm, yarn, or bun) 
- [swag](https://github.com/swaggo/swag) CLI (`go install github.com/swaggo/swag/cmd/swag@latest`)
- [sqlc](https://sqlc.dev/) CLI, v1.31.1 (`go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`)
- [goose](https://github.com/pressly/goose) CLI (`go install github.com/pressly/goose/v3/cmd/goose@latest`)
### Development:
- [golangci-lint](https://golangci-lint.run/)
- [pprof](https://github.com/google/pprof) - for performance profiling

The Makefile auto-detects the package manager by matching the existing lock file, then falls back to whichever is installed.

| Target | Description |
|--------|-------------|
| `make` / `make all` | Generate API docs, build frontend, then compile the Go binary |
| `make docs` | Regenerate Swagger docs from handler annotations (served at `/swagger/index.html`) |
| `make build` | Build the frontend, SQL codegen, then compile the Go binary (`./goUp`) |
| `make fmt` | Format Go source files via `golangci-lint fmt` |
| `make lint` | Lints frontend, Builds frontend (to sasitfy Go embed), and Lint Go source files via `golangci-lint run` |
| `make test` | Run all Go tests with coverage (`go test ./... -cover`) |
| `make prof` | Run benchmarks and write CPU + memory profiles to `perf/` use [pprof](https://github.com/google/pprof) for viewing (example: `pprof -http=:8080 perf/workers.mem.out`)|
| `make clean` | Remove the compiled binary and `perf/` directory |

### SQL codegen

Database access code is generated by [sqlc](https://sqlc.dev/) from `db/schema.sql` and `db/query.sql` (config: `db/sqlc.yaml`), producing Go code in `internal/db`. After editing the schema or a query, regenerate with:

```sh
cd db && sqlc generate
```

`make build` and `make dev` run this automatically, and the Docker build regenerates it in the builder stage as well, so the files in `internal/db` should always match `db/schema.sql` and `db/query.sql`.

## Storage

Uses SQLite with Go [database/sql](https://pkg.go.dev/database/sql) package and [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) driver as a dependency

Schema: 

```sql
"id" INTEGER PRIMARY KEY AUTOINCREMENT,
"service_url" TEXT,
"service_name" TEXT,
"service_description" TEXT,
"service_HTTP_response" TEXT,
"service_API_response" TEXT,
"service_response_time" INTEGER,
"timestamp" TEXT,
"error" INTEGER NOT NULL DEFAULT 0
"active" INTEGER NOT NULL DEFAULT 1
```

`service_response_time` is stored as nanoseconds (INTEGER) for efficient range queries and indexing. The column is indexed together with `service_name` via `idx_service_data_lookup`. Existing databases with legacy TEXT response times (e.g. `"1.234ms"`) are migrated automatically on startup. (now using [goose](https://pkg.go.dev/github.com/pressly/goose/v3))

```sql
"service_name" TEXT PRIMARY KEY,
"fingerprint" TEXT NOT NULL, -- sha256 of the soonest certs DER
"not_after" INTEGER NOT NULL, -- soonest expiry in chain
"subject" TEXT,
"issuer" TEXT,
"is_expired" INTEGER NOT NULL DEFAULT 0,
"chain" TEXT,
"first_seen" TEXT NOT NULL,
"last_checked" TEXT NOT NULL
```

## Arch. Support

- Linux ARM64/AMD64
- Windows ARM64/AMD64
- Darwin ARM64/AMD64

### Tested Arch.

- Debian x86_64 (AMD64)

## Current Test Coverage

- goUp coverage: 0.0% of statements
- goUp/config coverage: 74.9% of statements
- goUp/monitor coverage: 80.1% of statements
- goUp/server coverage: 40.3% of statements
- goUp/store coverage: 44.4% of statements
- goUp/triggers coverage: 62.7% of statements
- goUp/utils coverage: 87.9% of statements
- goUp/workers coverage: 67.6% of statements
