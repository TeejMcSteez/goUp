package config

import (
	"fmt"
	"slices"
)

const GB = 1 * 1e9

// Main yaml config
type Config struct {
	Database_Location *string            `yaml:"db_path"`
	Database_Max_Size *string            `yaml:"db_max_size"`
	Persist_db        *bool              `yaml:"persist_db"`
	Services          map[string]Service `yaml:"services"`
	Triggers          Trigger            `yaml:"triggers"`

	Schedule *ScheduleState `yaml:"schedule"`

	// ShareLinks are read-only public links to the dashboard (issue #125).
	// Anyone holding a link's token can view live data and analytics but
	// can't change config or trigger fetches.
	ShareLinks []ShareLink `yaml:"share_links,omitempty"`

	// OIDC hands admin sign-in to an external identity provider. When set,
	// every admin route needs a session from that provider; GoUp never
	// stores usernames or passwords. Read at startup only.
	OIDC *OIDCConfig `yaml:"oidc,omitempty"`

	// ConfigPath is the filesystem path this config was loaded from.
	// Used internally for write-back operations; not serialized to YAML.
	ConfigPath string `yaml:"-"`

	// Renames records old->new service names made by the current
	// store.Update so subscribers can tell a rename from delete+add.
	// Runtime-only: never persisted, reset by Clone so it can't leak into
	// the next change.
	Renames map[string]string `yaml:"-" json:"-"`
}

type ConfigData struct {
	Services       map[string]Service `json:"services"`
	MQTT           MQTTTrigger        `json:"mqtt"`
	Webhook        WebhookTrigger     `json:"webhook"`
	SMTP           SMTPTrigger        `json:"smtp"`
	Gotify         GotifyTrigger      `json:"gotify"`
	Slack          SlackTrigger       `json:"slack"`
	Telegram       TelegramTrigger    `json:"telegram"`
	HA             HATrigger          `json:"ha"`
	Discord        DiscordTrigger     `json:"discord"`
	Backoff_Period string             `json:"backoff_period"`
}

// Backoff is embedded in every trigger config. Backoff_Period is the
// configured value; the triggers package resolves it to a duration (falling
// back to Trigger.Backoff_Period) when it builds notifiers.
type Backoff struct {
	Backoff_Period *string `yaml:"backoff"`
}

// Endpoints and data for triggers
type Trigger struct {
	MQTT           MQTTTrigger     `yaml:"mqtt"`
	Webhook        WebhookTrigger  `yaml:"webhook"`
	SMTP           SMTPTrigger     `yaml:"smtp"`
	Gotify         GotifyTrigger   `yaml:"gotify"`
	Slack          SlackTrigger    `yaml:"slack"`
	Telegram       TelegramTrigger `yaml:"telegram"`
	HA             HATrigger       `yaml:"home_assistant"`
	Discord        DiscordTrigger  `yaml:"discord"`
	Backoff_Period *string         `yaml:"backoff"`
}

type MQTTTrigger struct {
	Mqtt_broker   *string `yaml:"mqtt_broker"`
	Mqtt_username *string `yaml:"mqtt_user"`
	Mqtt_key      *string `yaml:"mqtt_key"`
	Backoff       `yaml:",inline"`
}

type WebhookTrigger struct {
	Webhook_url *string `yaml:"webhook_url"`
	// Can use any authorization header string
	// Ex: Basic <creds>/Digest username=<username>.../Bearer <token_string>
	Webhook_key_string *string `yaml:"webhook_key"`
	Custom_message     *string `yaml:"custom_message"`
	Backoff            `yaml:",inline"`
}

type SMTPTrigger struct {
	Email        *string `yaml:"email"`
	App_Password *string `yaml:"app_password"`
	SMTPServer   *string `yaml:"smtp_server"`
	Backoff      `yaml:",inline"`
}

type GotifyTrigger struct {
	Gotify_Server      *string `yaml:"gotify_server"`
	Gotify_Token       *string `yaml:"gotify_app_token"`
	Gotify_Application *string `yaml:"gotify_application"`
	Gotify_Title       *string `yaml:"gotify_title"`
	Gotify_Priority    *int    `yaml:"gotify_priority"`
	Backoff            `yaml:",inline"`
}

type SlackTrigger struct {
	Slack_Token   *string `yaml:"slack_token"`
	Slack_Channel *string `yaml:"slack_channel"`
	Bot_Username  *string `yaml:"username"`
	Backoff       `yaml:",inline"`
}

type TelegramTrigger struct {
	Telegram_Token      *string `yaml:"telegram_token"`
	Telegram_Channel_Id *string `yaml:"telegram_channel_id"`
	Backoff             `yaml:",inline"`
}

type HATrigger struct {
	HA_Token *string `yaml:"ha_token"`
	HA_URL   *string `yaml:"ha_url"`
	Backoff  `yaml:",inline"`
}

type DiscordTrigger struct {
	// Can be Bot <token> or Bearer <token>
	Discord_Auth *string `yaml:"discord_auth"`
	// For now only one channel is supported
	// However, if needed many channels would be optional
	// Just need to use a string array over string pointer to send message to all channels
	Discord_Channel *string `yaml:"discord_channel_id"`
	Backoff         `yaml:",inline"`
}

// Data for service endponts
//
// JSON tags match the Go field names verbatim (the frontend has always
// read these fields as e.g. svc.Name / svc.URL, relying on encoding/json's
// untagged default of using the field name as-is) — don't switch these to
// snake_case without updating every frontend consumer.
type Service struct {
	Name            string    `yaml:"-" json:"Name"`
	URL             string    `yaml:"url" json:"URL"`
	Description     *string   `yaml:"description" json:"Description,omitempty"`
	API_URL         *string   `yaml:"api_url" json:"API_URL,omitempty"`
	API_KEY         *string   `yaml:"api_key" json:"API_KEY,omitempty"`
	Valid_Responses *[]string `yaml:"valid_responses" json:"Valid_Responses,omitempty"`
	Retry_Requests  *int      `yaml:"retry" json:"Retry_Requests,omitempty"`
	// Active is a *bool so an unset value (nil) can default to true,
	// distinct from an explicit `active: false`.
	Active       *bool `yaml:"active" json:"Active,omitempty"`
	SkipInsecure *bool `yaml:"skip_insecure" json:"SkipInsecure,omitempty"`
}

// IsActive reports whether the service should be actively monitored.
// A service defaults to active unless explicitly disabled in config.
func (s Service) IsActive() bool {
	return s.Active == nil || *s.Active
}

// ShareLink is one read-only public link. Token is the secret part of the
// URL (/share/<token>/); Name is only a label for the owner.
type ShareLink struct {
	Name    string `yaml:"name" json:"name"`
	Token   string `yaml:"token" json:"token"`
	Created string `yaml:"created" json:"created"`
}

// OIDCConfig configures sign-in through an OpenID Connect provider
// (Authentik, Keycloak, Authelia, Google...). At least one Allowed_* list
// must be set, so a public provider can't let in every account it has.
type OIDCConfig struct {
	Issuer    string `yaml:"issuer"`
	Client_ID string `yaml:"client_id"`
	// Client_Secret_Path is a file holding the client secret, so the
	// secret stays out of this file. GOUP_OIDC_CLIENT_SECRET overrides it.
	// Leave both empty for a public client (PKCE only).
	Client_Secret_Path string `yaml:"client_secret_path,omitempty"`
	// Redirect_URL must match the provider's registered redirect URI and
	// end in /oidc/callback, e.g. https://goup.example.com/oidc/callback.
	Redirect_URL    string   `yaml:"redirect_url"`
	Scopes          []string `yaml:"scopes,omitempty"`
	Allowed_Users   []string `yaml:"allowed_users,omitempty"`
	Allowed_Groups  []string `yaml:"allowed_groups,omitempty"`
	Allowed_Domains []string `yaml:"allowed_domains,omitempty"`
}

// Clone deep-copies the OIDC settings (nil-safe).
func (o *OIDCConfig) Clone() *OIDCConfig {
	if o == nil {
		return nil
	}
	n := *o
	n.Scopes = slices.Clone(o.Scopes)
	n.Allowed_Users = slices.Clone(o.Allowed_Users)
	n.Allowed_Groups = slices.Clone(o.Allowed_Groups)
	n.Allowed_Domains = slices.Clone(o.Allowed_Domains)
	return &n
}

// Schedule state persisted to config
type ScheduleState struct {
	Span     int    `yaml:"span" json:"timespan"`
	Interval string `yaml:"interval" json:"interval"`
}

// NoConfigError reports a missing or incomplete configuration value.
type NoConfigError struct {
	Field  string
	Reason string
}

func (e *NoConfigError) Error() string {
	return fmt.Sprintf("failed to check data for field '%s': %s", e.Field, e.Reason)
}
