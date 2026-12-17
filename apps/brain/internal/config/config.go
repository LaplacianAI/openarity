package config

import (
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"time"

	"github.com/caarlos0/env/v11"
)

// The names of the two origin settings, without the OPENARITY_ prefix, as
// their errors name them: ParseOrigin's callers pass them. A struct tag
// cannot name a constant, so a test pins each to its field's env tag.
const (
	PublicURLSetting  = "PUBLIC_URL"
	AppsOriginSetting = "APPS_ORIGIN"
)

type Config struct {
	/* Application Configuration */
	Environment      Environment `env:"ENVIRONMENT" envDefault:"development"`
	APIBind          string      `env:"API_BIND" envDefault:"127.0.0.1:21120"`
	WebhookBind      string      `env:"WEBHOOK_BIND" envDefault:"127.0.0.1:21121"`
	WebhookPublicURL string      `env:"WEBHOOK_PUBLIC_URL" envDefault:""`
	// PublicURL is the origin the dashboard is served from: where a browser
	// is sent back after signing in to an MCP server. Empty, and no server
	// can be signed in to.
	PublicURL string `env:"PUBLIC_URL" envDefault:""`
	// AppsOrigin is the origin the dashboard frames MCP Apps' pages from:
	// a host of its own, which the brain answers with the apps' proxy page
	// alone. Empty, and apps are drawn nowhere; their tools' words stand in.
	// Validate rewrites it as a browser names it (ParseOrigin); everything
	// after Load reads it so.
	AppsOrigin string `env:"APPS_ORIGIN" envDefault:""`

	/* Logging Configuration */
	LogLevel slog.Level `env:"LOG_LEVEL" envDefault:"info"`

	/* Datastore Configuration */
	PostgresDSN string `env:"POSTGRES_DSN" envDefault:"postgres://postgres:postgres@localhost:5432/openarity?sslmode=disable"`
	FalkorDBURL string `env:"FALKOR_DB_URL" envDefault:"redis://127.0.0.1:6380"`
	RedisURL    string `env:"REDIS_URL" envDefault:"redis://127.0.0.1:6379"`

	/* Secret Store Configuration */
	SecretsBackend       SecretsBackend `env:"SECRETS_BACKEND" envDefault:"static"`
	SecretsAddr          string         `env:"SECRETS_ADDR" envDefault:"http://localhost:8200"`
	SecretsAppRoleID     string         `env:"SECRETS_APPROLE_ID" envDefault:""`
	SecretsAppRoleSecret string         `env:"SECRETS_APPROLE_SECRET" envDefault:""`
	SecretsKVMount       string         `env:"SECRETS_KV_MOUNT" envDefault:"secret"`

	/* LLM Configuration */
	LLMBaseURL string `env:"LLM_BASE_URL" envDefault:"http://localhost:20128/v1"`
	LLMAPIKey  string `env:"LLM_API_KEY" envDefault:""`

	/* Authentication Configuration */
	OIDCEnabled  bool     `env:"OIDC_ENABLED" envDefault:"false"`
	OIDCIssuer   string   `env:"OIDC_ISSUER" envDefault:""`
	OIDCAudience string   `env:"OIDC_AUDIENCE" envDefault:"openarity"`
	DevToken     string   `env:"DEV_TOKEN" envDefault:""`
	SuperAdmins  []string `env:"SUPER_ADMINS" envDefault:""`

	// BootstrapFirstUser grants super admin to whoever logs in while the
	// install has no super admin at all — neither a row nor an entry in
	// SuperAdmins above. It is how an installer hands the machine to its owner
	// without knowing their subject in advance, which is the one thing
	// SUPER_ADMINS cannot do: that variable has to be written before anybody
	// has logged in, and a personal install has no subject to write.
	//
	// Off by default, and compose and Kubernetes leave it off — a deployment
	// that names its admins has already answered this question. The window
	// closes by itself the moment a super admin exists, so nothing has to
	// remember to turn it back off; leaving it on simply stops mattering.
	BootstrapFirstUser bool `env:"BOOTSTRAP_FIRST_USER" envDefault:"false"`

	/* Object Storage Configuration */
	ObjectsBackend   ObjectsBackend `env:"OBJECTS_BACKEND" envDefault:"memory"`
	ObjectsPath      string         `env:"OBJECTS_PATH" envDefault:"/var/lib/openarity/objects"`
	ObjectsEndpoint  string         `env:"OBJECTS_ENDPOINT" envDefault:""`
	ObjectsRegion    string         `env:"OBJECTS_REGION" envDefault:"us-east-1"`
	ObjectsBucket    string         `env:"OBJECTS_BUCKET" envDefault:"openarity"`
	ObjectsAccessKey string         `env:"OBJECTS_ACCESS_KEY" envDefault:""`
	ObjectsSecretKey string         `env:"OBJECTS_SECRET_KEY" envDefault:""`

	/* Skill Import Configuration */
	SkillImportHosts       []string `env:"SKILL_IMPORT_HOSTS" envDefault:""`
	SkillImportGitHubToken string   `env:"SKILL_IMPORT_GITHUB_TOKEN" envDefault:""`

	/* MCP Configuration */
	MCPPrivateNetworks []netip.Prefix `env:"MCP_PRIVATE_NETWORKS" envDefault:""`
	// MCPRegistryURL is where a team's builder looks MCP servers up: the
	// official registry, or one of the operator's. NoMCPRegistry, and it looks
	// nothing up; empty is unset, so it cannot say that.
	MCPRegistryURL string `env:"MCP_REGISTRY_URL" envDefault:"https://registry.modelcontextprotocol.io"`

	/* Browser Configuration */
	// BrowserProxyBind is where the worker serves the proxy that is a
	// self-hosted browser's only way out, on the browser's own network: it
	// dials public addresses only. Empty, and there is none.
	BrowserProxyBind string `env:"BROWSER_PROXY_BIND" envDefault:""`

	/* Sandbox Configuration */
	// SandboxImage overrides the lite room image, which a team's rooms start
	// from unless it chose standard. Empty means the brain's own choice: the
	// room image built with this very brain, or latest when it does not know
	// which commit it is. An E2B team's template is built from it.
	SandboxImage string `env:"SANDBOX_IMAGE" envDefault:""`
	// SandboxImageStandard overrides the standard room image, for the teams
	// that chose it, as SandboxImage does lite. An operator who mirrors the
	// images sets both.
	SandboxImageStandard string `env:"SANDBOX_IMAGE_STANDARD" envDefault:""`
	// SandboxIdle is how long a room may go unused before the reaper deletes
	// it; the next call to its server starts a fresh one.
	SandboxIdle time.Duration `env:"SANDBOX_IDLE" envDefault:"30m"`

	/* Embedding Configuration */
	EmbeddingBaseURL    string `env:"EMBEDDING_BASE_URL" envDefault:""`
	EmbeddingAPIKey     string `env:"EMBEDDING_API_KEY" envDefault:""`
	EmbeddingModel      string `env:"EMBEDDING_MODEL" envDefault:""`
	EmbeddingDimensions int    `env:"EMBEDDING_DIMENSIONS" envDefault:"0"`

	/* Team Configuration */
	TeamPurgeAfter time.Duration `env:"TEAM_PURGE_AFTER" envDefault:"168h"`
}

// NoMCPRegistry is the MCP_REGISTRY_URL that turns the builder's look-up off.
const NoMCPRegistry = "none"

func (c *Config) String() string {
	return fmt.Sprintf(
		"Config{Environment:%s LogLevel:%s APIBind:%s WebhookBind:%s WebhookPublicURL:%s PublicURL:%s AppsOrigin:%s "+
			"PostgresDSN:%s FalkorDBURL:%s RedisURL:%s "+
			"SecretsBackend:%s SecretsAddr:%s "+
			"ObjectsBackend:%s ObjectsPath:%s ObjectsEndpoint:%s ObjectsBucket:%s "+
			"LLMBaseURL:%s SkillImportHosts:%v MCPPrivateNetworks:%v MCPRegistryURL:%s BrowserProxyBind:%s "+
			"EmbeddingBaseURL:%s EmbeddingModel:%s EmbeddingDimensions:%d TeamPurgeAfter:%s SandboxImage:%s SandboxImageStandard:%s SandboxIdle:%s}",
		c.Environment,
		c.LogLevel,
		c.APIBind,
		c.WebhookBind,
		redactURL(c.WebhookPublicURL),
		redactURL(c.PublicURL),
		redactURL(c.AppsOrigin),
		redactURL(c.PostgresDSN),
		redactURL(c.FalkorDBURL),
		redactURL(c.RedisURL),
		c.SecretsBackend,
		redactURL(c.SecretsAddr),
		c.ObjectsBackend,
		c.ObjectsPath,
		redactURL(c.ObjectsEndpoint),
		c.ObjectsBucket,
		redactURL(c.LLMBaseURL),
		c.SkillImportHosts,
		c.MCPPrivateNetworks,
		redactURL(c.MCPRegistryURL),
		c.BrowserProxyBind,
		redactURL(c.EmbeddingBaseURL),
		c.EmbeddingModel,
		c.EmbeddingDimensions,
		c.TeamPurgeAfter,
		c.SandboxImage,
		c.SandboxImageStandard,
		c.SandboxIdle,
	)
}

func load(environ map[string]string) (*Config, error) {
	cfg, err := env.ParseAsWithOptions[Config](env.Options{
		Prefix:          "OPENARITY_",
		RequiredIfNoDef: true,
		Environment:     environ,
	})
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func Load() (*Config, error) {
	return load(nil)
}

func redactURL(v string) string {
	u, err := url.Parse(v)
	if err != nil {
		return "<invalid-url>"
	}
	return u.Redacted()
}
