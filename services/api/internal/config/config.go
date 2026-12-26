// Package config defines the typed configuration model for the API service.
package config

import "time"

// Config holds all runtime configuration for the service.
type Config struct {
	Server   ServerConfig
	Database DatabaseConfig
	Redis    RedisConfig
	Cache    CacheConfig
	JWT      JWTConfig
	Admin    AdminConfig
	Storage  StorageConfig
	Security SecurityConfig
	Meetings MeetingsConfig
	// ImageGen is the provider agents generate pictures through (an
	// OpenAI-compatible /images/generations endpoint). The admin settings
	// page writes the same values into image_provider_settings; the fields
	// here are the fallback for installations configured through the
	// environment, and an empty base URL/model means "not configured".
	ImageGen ImageGenConfig
	// Docauto configures the providers behind the two document-automation
	// blocks: a classic OCR engine and one OpenAI-compatible chat provider
	// used both for field extraction and, with a separate multimodal model,
	// as the OCR escalation path. Everything is optional — forms can be
	// authored and published without any provider, and the blocks fail with
	// "provider not configured" until an operator sets them.
	Docauto DocautoConfig
	// WebSearch is the operator's half of the agents' web tools: the fallback
	// values behind the web_search_settings row, plus the two knobs that can
	// only come from the environment (which private names the search client may
	// dial, and whether the feature may run at all). See WebSearchConfig.
	WebSearch WebSearchConfig
	// OfficePreview drives the in-app PDF rendering of Office documents
	// (docx/xlsx/pptx preview in the chat and task attachments).
	OfficePreview OfficePreviewConfig
	// Drive configures the cloud-drive connector behind the automation
	// "Файлы из папки" node. Everything is optional: public links and pasted
	// tokens work with no configuration at all, and the consent flow turns on
	// once an OAuth application is registered.
	Drive DriveConfig
	// Mail is the deployment's half of the mailbox connector: the one thing an
	// installation knows and a project does not, which mail hosts sit inside its own
	// network. See MailConfig.
	Mail MailConfig
	// Sites is the deployment's half of the site hosting (growth plan slice F,
	// variant A): the base domain hosted sites get subdomains under, and
	// where the published dist lands for the gateway's Caddy to serve. Empty
	// BaseDomain means the hosting is off — built-in publishes are refused.
	// See SitesConfig.
	Sites SitesConfig
	// KB points at the vector knowledge base, which lives in its own database
	// (kb-db) — see KBConfig. Both DSNs empty means the RAG feature is off.
	KB         KBConfig
	Plugins    PluginsConfig
	Release    ReleaseConfig
	Automation AutomationConfig
	AIAgentURL string // base URL of the ai-agent service, e.g. http://ai-agent:8080
	// AIAgentInternalKey authenticates server-to-server calls into ai-agent's
	// internal-only routes (see services/ai-agent's _require_internal_key) —
	// must match ai-agent's own INTERNAL_API_KEY.
	AIAgentInternalKey string
	// SSHBastionHost/PortForwardHost are purely descriptive, deployment-wide
	// values this service never itself acts on — agent-runner is what
	// actually relays SSH connections and port forwards (see
	// docs/ai-agent/environment-management.md's "Port Forwarding" and
	// "Terminal / SSH Access" sections). They're duplicated here, read from
	// the exact same SSH_BASTION_HOST/PORT_FORWARD_HOST env vars already set
	// on agent-runner, solely so GET /environments/config
	// (handler.EnvironmentHandler.GetConfig) can hand the frontend a real
	// `ssh` command and a real port-forward host instead of a placeholder —
	// see that handler's own doc comment. Empty means the operator hasn't
	// set the matching env var there either, which the frontend treats as
	// "not configured."
	SSHBastionHost  string
	PortForwardHost string
	// SandboxNamespace mirrors agent-runner's SANDBOX_NAMESPACE (INTERSTORM_SANDBOX_NAMESPACE,
	// set by the Helm chart, empty under Compose). Its only reader is the sites
	// studio's preview proxy: an environment's dev server is reached by the
	// gateway through its in-cluster Service DNS name, which needs to know the
	// namespace it lives in (see sitesvc.Service.WithPreviewConfig). Empty means
	// "this deployment publishes port forwards on the docker host instead".
	SandboxNamespace string
	// DockerInSandbox mirrors agent-runner's own SANDBOX_DOCKER_IN_SANDBOX:
	// whether a docker_enabled sandbox can run at all on this deployment.
	// Its only reader is GET /environments/config, which the frontend uses
	// to decide whether to offer the docker toggle at all — the enforcement
	// itself lives in agent-runner, which refuses the sandbox before
	// submitting it.
	DockerInSandbox bool
	Env             string // development | production
}

// AutomationConfig holds operational settings for the automation engine.
type AutomationConfig struct {
	// RunRetentionDays is how long finished automation runs (and their
	// per-node steps) are kept before the retention worker deletes them.
	// 0, the default, keeps run history forever. Set via
	// AUTOMATION_RUN_RETENTION_DAYS.
	RunRetentionDays int
}

// ReleaseConfig holds settings for the "new version available" check that the
// home screen surfaces. The API queries the GitHub releases/latest endpoint of
// the upstream project and (optionally) the fork, caching the result.
type ReleaseConfig struct {
	// Version is the version of the running build, e.g. "v0.9.4".
	// Injected via the INTERSTORM_VERSION env var; unset builds report "dev" and
	// never show an update banner.
	Version string
	// UpstreamRepo is the "owner/name" whose releases represent the original
	// project's evolution (default: "InterstormPRO/interstorm").
	UpstreamRepo string
	// ForkRepo is the "owner/name" of the fork whose releases represent the
	// deployer's own versions. Empty disables the fork check.
	ForkRepo string
	// CacheTTL is how long a GitHub releases/latest response is cached in
	// Valkey before a fresh request is made (keeps well under the unauthenticated
	// rate limit).
	CacheTTL time.Duration
	// Timeout is the HTTP timeout for each GitHub request.
	Timeout time.Duration
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port         string
	CookieSecure bool   // set Secure flag on auth cookies; enable when behind an SSL-terminating proxy
	PublicURL    string // externally reachable base URL (for example, https://interstorm.example.com)
	// WebhookPublicURL is the origin Git providers are told to deliver to.
	// Empty: PublicURL. Set it when the public edge reaches only the browser
	// and setup paths, so webhooks need their own host.
	WebhookPublicURL string
	// PasskeyRPID overrides the WebAuthn relying-party ID, which defaults to
	// the host of PublicURL. Set it to a parent domain to share passkeys
	// across subdomains. Changing it invalidates every registered passkey.
	PasskeyRPID string
	// CORSAllowedOrigins is the allow-list of frontend origins permitted to
	// make cross-origin requests. A single "*" (the default, for backward
	// compatibility with existing deployments that don't set CORS_ORIGINS)
	// reflects Access-Control-Allow-Origin: * for every request; any other
	// value is an exact-match allow-list. Configure via the comma-separated
	// CORS_ORIGINS environment variable, e.g. "https://interstorm.example.com".
	CORSAllowedOrigins []string
	// AuthRateLimit is how many requests per minute one client IP may make
	// to each credential endpoint under /auth (password login, password set,
	// SSO login/callback); token refresh gets 3x that. 0 disables the
	// limits. Configure via AUTH_RATE_LIMIT_PER_MINUTE (default 20).
	AuthRateLimit int
	// TrustedProxyHops is how many reverse proxies sit in front of the API
	// and append to X-Forwarded-For; the client address is read that many
	// entries from the right. 0 ignores the header and uses the socket peer
	// (API exposed directly). It feeds the IP allow-lists and rate limits, so
	// an exposed API with a non-zero value lets callers spoof their address.
	// Configure via TRUSTED_PROXY_HOPS (default 1).
	TrustedProxyHops int
}

// AdminConfig holds the default administrator credentials seeded on first startup.
type AdminConfig struct {
	Username string
	Password string
}

// KBConfig holds the two connections into the knowledge-base database.
//
// The customer's security requirement is that the vector store is physically
// separate from the main database the agent tools can reach, and that search
// cannot write: the API therefore keeps two pools, and every query path is
// bound to the one whose grant matches it.
type KBConfig struct {
	// AppDSN connects as kb_app: schema owner, migrations, ingestion, and every
	// write to knowledge_bases / kb_documents / kb_chunks / agent_kb_bindings.
	AppDSN string
	// ReaderDSN connects as kb_reader: SELECT only. Query-time search and the
	// rag_* tools use nothing else.
	ReaderDSN string
	// SyncInterval is how often a base that mirrors a project's documents is
	// compared with the project (task 4.6). KB_SYNC_INTERVAL, default 30s.
	SyncInterval time.Duration
	// WebRefreshInterval is how long a web source waits before it is fetched
	// again. KB_WEB_REFRESH_INTERVAL, default 24h.
	WebRefreshInterval time.Duration
}

// DatabaseConfig holds the primary database connection settings.
type DatabaseConfig struct {
	DSN string
}

// RedisConfig holds Redis connection settings.
type RedisConfig struct {
	URL string
}

// CacheConfig holds TTL settings for the different cache categories.
//
// Each TTL controls how long the corresponding data is served from Valkey/Redis
// before a fresh database read is made.  Set a TTL to zero to disable caching
// for that category entirely.
//
// Environment variables (loaded by config.Load):
//
//	CACHE_PROJECT_TTL  – project + member data          (default: 5m)
//	CACHE_CONFIG_TTL   – task types, statuses, custom
//	                     field definitions, and roles    (default: 10m)
//	CACHE_SPRINT_TTL   – sprints and views               (default: 2m)
type CacheConfig struct {
	// ProjectTTL is the cache duration for project detail and member list data.
	ProjectTTL time.Duration
	// ConfigTTL is the cache duration for infrequently-changing project
	// configuration: task types, task statuses, custom field definitions, and
	// project roles.  Global roles also use this TTL.
	ConfigTTL time.Duration
	// SprintTTL is the cache duration for sprint and view configuration data.
	SprintTTL time.Duration
}

// JWTConfig holds JWT signing and expiry settings.
type JWTConfig struct {
	Secret            string
	AccessTTL         time.Duration
	RefreshTTL        time.Duration // persistent session (remember me = true)
	RefreshSessionTTL time.Duration // ephemeral session (remember me = false)
}

// StorageConfig holds object-storage settings.
// When Provider is "s3" the service connects to AWS S3 using the Region field.
// When Provider is anything else (default: "rustfs") it targets the Endpoint
// URL as a self-hosted, S3-compatible store.
// The bucket is created automatically on startup if it does not exist.
type StorageConfig struct {
	Provider        string // "s3" | "rustfs"  (default: "rustfs")
	Endpoint        string // self-hosted S3-compatible URL, e.g. "rustfs:9000"; ignored for AWS S3
	PublicURL       string // public-facing base URL for presigned URLs, e.g. "http://localhost/storage"
	Region          string // AWS region; used for S3; also supplied to the self-hosted store (can be any value)
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	UseSSL          bool // set true when Endpoint is HTTPS
}

// DriveConfig holds the cloud-drive connector settings.
//
// The OAuth application is optional by design: a self-hosted installation can
// read a fully public folder and a folder shared with a member who pasted a
// token without registering anything at the provider. The consent flow appears
// in the UI only when the three application fields are set.
type DriveConfig struct {
	// APIBaseURL overrides the provider's REST root (DRIVE_API_BASE_URL):
	// the e2e stack points it at a stub, and a proxied installation keeps the
	// traffic local.
	APIBaseURL string
	// OAuthClientID, OAuthClientSecret and OAuthRedirectURL identify the
	// application registered at the provider. Redirect URL is the web page
	// the provider sends the browser back to, e.g.
	// https://interstorm.example.com/drive/callback.
	OAuthClientID     string
	OAuthClientSecret string
	OAuthRedirectURL  string
	// OAuthAuthorizeURL and OAuthTokenURL override the consent and token
	// endpoints (DRIVE_OAUTH_AUTHORIZE_URL / DRIVE_OAUTH_TOKEN_URL).
	OAuthAuthorizeURL string
	OAuthTokenURL     string
}

// MailConfig holds the deployment-wide knob of the mail connector, and only that
// one. Everything about a mailbox — hosts, ports, folders, window, credential — is a
// row in mail_mailboxes, edited per project, and everything about a provider's
// OAuth application is a row in mail_oauth_applications, edited on the settings
// screen by an admin. Neither is read from the environment: a self-hosted fork
// registers its own application in Entra or Yandex and types it in, which is the
// whole reason the table exists instead of a MAIL_OAUTH_CLIENT_ID.
type MailConfig struct {
	// PrivateHosts lists exact hostnames whose mail server may resolve to a private
	// address (MAIL_PRIVATE_HOSTS): a self-hosted Exchange or Postfix on the same
	// network as the API. Empty by default, so a mailbox may only be pointed at a
	// public address. This is an operator's line rather than a project's because
	// "inside our network" is a fact about the deployment, and letting a project
	// author it would turn a mailbox setting into an SSRF probe.
	PrivateHosts []string
}

// SitesConfig is the deployment's half of the built-in site hosting (growth
// plan slice F, variant A). Every value here is an operator's fact about the
// deployment — the base domain under which site subdomains are minted, the
// gateway's admin endpoint the API hot-reloads through, and the shared volume
// the published dist lands in — so none of it comes from a project's settings.
type SitesConfig struct {
	// BaseDomain is the domain Interstorm-hosted sites get subdomains under
	// ({slug}.<BaseDomain>). INTERSTORM_SITES_BASE_DOMAIN is an optional
	// override; unset, the value is derived from the host of PUBLIC_URL, so a
	// site answers on the instance's own domain with no extra configuration.
	// Empty (no PUBLIC_URL, or an IP/loopback host and no override) means the
	// hosting is off.
	BaseDomain string
	// CaddyAdminURL is the gateway Caddy's admin API (INTERSTORM_SITES_CADDY_ADMIN_URL,
	// default http://gateway:2019 — the compose-network address of the gateway
	// service; the port is never published to the host). The API pushes the
	// site's server entry through it to hot-reload the config.
	CaddyAdminURL string
	// HostingDir is INTERSTORM_SITES_HOSTING_DIR (default /var/www/sites): the shared
	// volume the API writes published dist into. The gateway must mount the same
	// volume at the same path — the Caddy server entries' root is built from it,
	// which is why both containers see one path.
	HostingDir string
	// PublicIP is INTERSTORM_SITES_PUBLIC_IP: the instance's public address the
	// connect-domain wizard's DNS instructions point at (slice F3). Empty
	// falls back to the addresses BaseDomain resolves to; the wizard's records
	// stay valueless when neither is known — the site status still resolves and
	// probes, it just cannot tell the user where to point DNS.
	PublicIP string
}

// OfficePreviewConfig holds the settings of the LibreOffice-backed preview of
// Office documents. The converter ships in the API image; the rendered PDFs
// are cached in the attachments bucket.
type OfficePreviewConfig struct {
	// Binary is the LibreOffice executable (OFFICE_PREVIEW_BIN), "soffice"
	// by default.
	Binary string
	// Timeout bounds one conversion (OFFICE_PREVIEW_TIMEOUT).
	Timeout time.Duration
	// MaxBytes is the largest document handed to LibreOffice
	// (OFFICE_PREVIEW_MAX_BYTES); a larger file is download-only.
	MaxBytes int64
	// Concurrency is the number of conversions allowed at once
	// (OFFICE_PREVIEW_CONCURRENCY).
	Concurrency int
}

// MeetingsConfig holds the opt-in browser meeting, LiveKit, transcription and
// protocol settings.
//
// STT and LLM providers are normally configured by an administrator in the
// settings page (meeting_provider_settings); the values here are only the
// fallback for installations that configured them through the environment.
// Either source alone is enough, so an empty MEETING_STT_* block no longer
// prevents startup.
type MeetingsConfig struct {
	Enabled            bool
	LiveKitURL         string
	LiveKitPublicURL   string
	LiveKitAPIKey      string
	LiveKitAPISecret   string
	STTBaseURL         string
	STTAPIKey          string
	STTModel           string
	STTLanguage        string
	LLMBaseURL         string
	LLMAPIKey          string
	LLMModel           string
	AudioRetention     time.Duration
	MaxDurationMinutes int
	STTMaxUploadBytes  int64
	TokenTTL           time.Duration
}

// ImageGenConfig holds the OpenAI-compatible image generation provider.
// IMAGE_PROVIDER_* is only a fallback: the admin settings page is the normal
// place to configure it (see image_provider_settings).
type ImageGenConfig struct {
	BaseURL     string
	APIKey      string
	Model       string
	DefaultSize string
	Timeout     time.Duration
}

// WebSearchConfig is the environment's half of the agents' web tools.
//
// Every value here is a fallback for the web_search_settings row, so an
// installation that configures its search engine through the deployment keeps
// working without anyone opening the admin UI, and one that configures it in
// the UI is not silently overridden at the next restart. The two exceptions
// are the fields that must never come from a database an application user can
// influence through a form: AllowedHosts, which decides which private names the
// search client may dial, and Disabled, the air-gap switch.
type WebSearchConfig struct {
	// Provider is WEB_SEARCH_PROVIDER: ddg | searxng | yandex.
	Provider string
	// DDGLocale is WEB_SEARCH_LOCALE, DuckDuckGo's kl region code ("ru-ru").
	DDGLocale string
	// SearXNGBaseURL is SEARXNG_URL, the operator's own instance.
	SearXNGBaseURL string
	// SearXNGLanguages is WEB_SEARCH_LANGUAGES, the instance's languages filter.
	SearXNGLanguages string
	// YandexAPIKey is YANDEX_SEARCH_API_KEY, YANDEX_SEARCH_FOLDER_ID and
	// YANDEX_SEARCH_INDEX the paid index's three knobs. The key here is stored
	// in the process's memory only, never written to the settings row.
	YandexAPIKey   string
	YandexFolderID string
	YandexIndex    string
	// ProxyURL is WEB_SEARCH_PROXY_URL: where the search client exits from.
	ProxyURL string
	// AllowedHosts is WEB_SEARCH_ALLOWED_HOSTS, exact hostnames that may resolve
	// to a private address — a SearXNG inside the perimeter, typically.
	AllowedHosts []string
	// UserAgent is WEB_SEARCH_USER_AGENT — what the engines see. Empty keeps the
	// client's own browser-like default, without which the keyless HTML endpoint
	// answers a challenge page instead of results; an operator sets this to name
	// the deployment.
	UserAgent string
	// Disabled is WEB_SEARCH_ENABLED=false. It refuses the tools even when the
	// row says otherwise, because a stand that must not reach the internet
	// cannot depend on nobody having ticked a box.
	Disabled bool
}

// DocautoConfig configures the docauto providers. OCR is the classic engine
// (Yandex Vision today, DOCAUTO_OCR_*); LLM is one OpenAI-compatible chat
// endpoint (DOCAUTO_LLM_*) used for field extraction, and with VisionModel set
// also as the image escalation path.
//
// WorkerURL points at the document worker — the cheap first OCR tier
// (DOC_WORKER_*). Empty means the installation starts at the paid engine.
type DocautoConfig struct {
	OCREndpoint   string
	OCRAPIKey     string
	OCRFolderID   string
	OCRModel      string
	OCRTimeout    time.Duration
	WorkerURL     string
	WorkerToken   string
	WorkerTimeout time.Duration
	LLMBaseURL    string
	LLMAPIKey     string
	LLMModel      string
	LLMTimeout    time.Duration
	VisionModel   string
	VisionTimeout time.Duration
}

// PluginsConfig holds runtime settings for the plugin subsystem.
type PluginsConfig struct {
	// Store selects where installed plugins live (PLUGINS_STORE): backend
	// binaries, manifests, migrations, and the frontend, MCP and skills
	// bundles. Accepted values: "local" (default) or "s3".
	// When "local", the *Dir fields below are the roots on the local
	// filesystem. When "s3", the Storage bucket (STORAGE_*) is used with
	// S3Prefix, and the *Dir fields are ignored.
	Store string

	// WASMDir is the local filesystem directory that contains plugin WASM
	// binaries.  Each plugin is expected at {WASMDir}/{pluginName}/backend.wasm.
	// Only used when Store is "local".  Defaults to "./plugins/local/backend".
	WASMDir string

	// FrontendDir is the local filesystem directory that contains extracted
	// frontend assets for installed plugins.
	// Each plugin is expected at {FrontendDir}/{pluginName}/assets/remoteEntry.js.
	FrontendDir string

	// MCPDir is the local filesystem directory that contains extracted MCP
	// bundles for installed plugins.  Served at /plugins-mcp/<pluginName>/.
	// Each plugin is expected at {MCPDir}/{pluginName}/mcp.js.
	MCPDir string

	// SkillsDir is the local filesystem directory that contains extracted
	// Agent Skills bundles for installed plugins.  Served at
	// /plugins-skills/<pluginName>/.  Each skill is expected at
	// {SkillsDir}/{pluginName}/{skillName}/SKILL.md.
	SkillsDir string

	// S3Prefix is the S3 key prefix used when Store is "s3". Objects are
	// {S3Prefix}/{pluginName}/backend.wasm, plugin.json, migrations/*.sql,
	// frontend/..., mcp/... and skills/{skill}/SKILL.md.
	S3Prefix string

	// MarketplaceCatalogURL points to a public JSON catalog in a GitHub repository
	// (for example, the raw URL of interstorm-plugins/catalog/plugins.json).
	MarketplaceCatalogURL string

	// MarketplaceTimeout is the HTTP timeout used when fetching marketplace
	// metadata and artifacts.
	MarketplaceTimeout time.Duration

	// FetchPrivateHosts lists exact hostnames that interstorm.fetch may reach on a
	// private network address, for plugins whose manifest names them
	// (PLUGIN_FETCH_PRIVATE_HOSTS). Empty by default.
	FetchPrivateHosts []string

	// Limits holds resource limits enforced on plugin WASM execution.
	Limits PluginLimitsConfig
}

// PluginLimitsConfig holds resource limits enforced on plugin WASM module
// execution. Mirrors platform/plugin.ResourceLimits; see that type's field
// docs for why each limit exists.
type PluginLimitsConfig struct {
	// MaxCallDuration is the maximum time allowed for a single plugin
	// function call.
	MaxCallDuration time.Duration
	// MaxMemoryPages is the maximum number of 64-KiB WASM linear-memory pages
	// a plugin module may allocate.
	MaxMemoryPages uint32
	// MaxRequestBodyBytes is the maximum size of an inbound HTTP request body
	// that may be proxied to a plugin route, and of an event payload
	// dispatched to a plugin. 0 means "no limit".
	MaxRequestBodyBytes int64
}

// SecurityConfig holds secrets used by first-party and plugin features.
type SecurityConfig struct {
	// EncryptionKey is a 32-byte AES-256 key (hex-encoded) used to encrypt
	// sensitive data at rest.
	EncryptionKey string
}
