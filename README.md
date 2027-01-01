# GoUp

GoUp is a server monitor featuring a web interface and API routes to track server(s) information.

The frontend is built with [React](https://react.dev/) and [Vite](https://vite.dev/), utilizing [μPlot](https://github.com/leeoniya/uplot) for uptime visualization.

The entire frontend directory is embedded directly into the Go server using Go's [embed](https://pkg.go.dev/embed) package. 

## Authentication

Currently piloting forms of authentication with the current only option being passkey enrollment using software like [1Password](https://1password.com/) or [Bitwarden](https://bitwarden.com/) and/or with a physical security key like a [Yubikey](https://www.yubico.com/)

Authentication is optional being specified at start with `-auth=<boolean>` 

- `true` gates server API to users with a registered session validated via passkey using [go-webauthn](https://github.com/go-webauthn/webauthn)
- `false` starts the server normally without registering authentication middleware allowing anyone admin access

For passkey recovery use `cmd/recover/main.go` (in docker run `docker exec -it goup ./recover`) this will register a new one-time sign-up link from the command line without being logged into the server. Use this link to register a new passkey.

This is currently still under testing/development so should **NOT** be taken as secure. 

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

## Example Configuration

Configuration file in YAML or JSON format. JSON is the preferred automated/machine readable format while YAML provides a more human readable format for users who hand edit their configuration.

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

The same configuration as JSON, for use with a `.json` config file (`goUp -config services.json`). The keys are identical, but JSON doesn't allow comments:

```json
{
  "db_path": "./database.db",
  "db_max_size": "1gb",
  "persist_db": true,
  "services": {
    "home_assistant": {
      "url": "https://ha.example.com/",
      "description": "Home automation hub",
      "api_url": "https://ha.example.com/api/",
      "api_key": "<token>",
      "valid_responses": ["200", "201"],
      "retry": 2,
      "active": null
    },
    "truenas": {
      "url": "http://nas.example.com/",
      "description": "NAS storage",
      "active": false
    },
    "streamer": {
      "url": "https://streamer.example.com:8080/",
      "description": "Internal service with a self-signed cert",
      "skip_insecure": true
    }
  },
  "triggers": {
    "backoff": "30m",
    "mqtt": {
      "mqtt_broker": "mqtt://broker.example.com",
      "mqtt_user": "<user>",
      "mqtt_key": "<password>"
    },
    "webhook": {
      "webhook_url": "https://hooks.example.com/alert",
      "webhook_key": "Bearer <token>",
      "custom_message": "{ \"source\": \"goUp\" }",
      "backoff": "5m"
    },
    "smtp": {
      "smtp_server": "smtp.gmail.com:587",
      "email": "you@gmail.com",
      "app_password": "<app-password>"
    },
    "gotify": {
      "gotify_server": "https://gotify.example.com",
      "gotify_app_token": "<token>",
      "gotify_title": "GoUp Alert",
      "gotify_priority": 5
    },
    "slack": {
      "slack_token": "xoxb-<token>",
      "slack_channel": "C1234567890",
      "username": "GoUp Bot"
    },
    "telegram": {
      "telegram_token": "<bot-token>",
      "telegram_channel_id": "@channelname"
    },
    "home_assistant": {
      "ha_url": "http://homeassistant.local:8123",
      "ha_token": "<long-lived-access-token>"
    },
    "discord": {
      "discord_auth": "Bot <token>",
      "discord_channel_id": "123456789012345678"
    }
  }
}
```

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
- [sqlc](https://sqlc.dev/) CLI, v1.32.0 (`go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0`)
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

`service_data`

```sql
"id" INTEGER PRIMARY KEY AUTOINCREMENT,
"service_url" TEXT,
"service_name" TEXT,
"service_description" TEXT,
"service_http_response" TEXT,
"service_api_response" TEXT,
"service_response_time" INTEGER,
"timestamp" TEXT,
"error" INTEGER NOT NULL DEFAULT 0,
"active" INTEGER NOT NULL DEFAULT 1
```

`service_response_time` is stored as nanoseconds (INTEGER) for efficient range queries. The table is indexed on (`service_name`, `id`) via `idx_service_name_id` and on (`error`, `timestamp`) via `idx_error_timestamp`. Existing databases with legacy TEXT response times (e.g. `"1.234ms"`) are migrated automatically on startup. (now using [goose](https://pkg.go.dev/github.com/pressly/goose/v3))

`tls_status`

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

Authentication tables (created by migration `00005`, used for passkey authentication):

`users`

```sql
"id" INTEGER PRIMARY KEY AUTOINCREMENT,
"handle" BLOB NOT NULL UNIQUE, -- random WebAuthn user handle
"name" TEXT NOT NULL,
"created_at" INTEGER NOT NULL
```

`user_credentials`

```sql
"id" BLOB PRIMARY KEY, -- WebAuthn credential ID
"user_id" INTEGER NOT NULL REFERENCES users(id),
"data" TEXT NOT NULL -- webauthn.Credential as json
```

`referrals`

```sql
"token_hash" TEXT PRIMARY KEY, -- sha256 of the token, which is never stored
"created_by" INTEGER REFERENCES users(id), -- NULL for bootstrap and recovery links
"created_at" INTEGER NOT NULL,
"expires_at" INTEGER NOT NULL,
"used_at" INTEGER
```

Referrals are deleted once used. Expired ones are deleted hourly and on every startup, by the unversioned goose scripts in `db/startup`.

## Arch. Support

- Linux ARM64/AMD64
- Windows ARM64/AMD64
- Darwin ARM64/AMD64

### Tested Arch.

- Debian x86_64 (AMD64)

## Current Test Coverage

- goUp coverage: 0.0% of statements
- goUp/config coverage: 74.0% of statements
- goUp/monitor coverage: 80.2% of statements
- goUp/server coverage: 39.4% of statements
- goUp/store coverage: 38.5% of statements
- goUp/triggers coverage: 62.7% of statements
- goUp/utils coverage: 87.9% of statements
- goUp/workers coverage: 67.9% of statements
