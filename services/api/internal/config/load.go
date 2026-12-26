// Package config loads runtime configuration from environment variables and
// optional .env files.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Minimum lenths enforced across the entire stack — install.sh, the Go
// config loader, and the frontend auth-validation module all use these.
const (
	minUsernameLength = 3
	minPasswordLength = 8
)

// Load reads .env (if present) then environment variables and returns a
// validated Config.  Missing required keys cause a non-nil error that names
// every absent variable so operators see all gaps at once.
func Load() (*Config, error) {
	// .env is optional; ignore "file not found" error.
	_ = godotenv.Load()

	// An unparseable value keeps the permissive default rather than silently
	// disabling a feature an operator still expects — agent-runner applies the
	// same rule to the same variable, so the two never disagree.
	dockerInSandbox := true
	if v := env("SANDBOX_DOCKER_IN_SANDBOX", ""); v != "" {
		if parsed, parseErr := strconv.ParseBool(v); parseErr == nil {
			dockerInSandbox = parsed
		}
	}

	accessTTL, err := parseDuration(env("JWT_ACCESS_TTL", "15m"))
	if err != nil {
		return nil, fmt.Errorf("config: JWT_ACCESS_TTL: %w", err)
	}
	refreshTTL, err := parseDuration(env("JWT_REFRESH_TTL", "168h"))
	if err != nil {
		return nil, fmt.Errorf("config: JWT_REFRESH_TTL: %w", err)
	}
	refreshSessionTTL, err := parseDuration(env("JWT_REFRESH_SESSION_TTL", "24h"))
	if err != nil {
		return nil, fmt.Errorf("config: JWT_REFRESH_SESSION_TTL: %w", err)
	}

	cookieSecure, err := strconv.ParseBool(env("COOKIE_SECURE", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: COOKIE_SECURE: %w", err)
	}

	proxyHops, err := strconv.Atoi(env("TRUSTED_PROXY_HOPS", "1"))
	if err != nil || proxyHops < 0 {
		return nil, fmt.Errorf("config: TRUSTED_PROXY_HOPS must be a non-negative integer, got %q", env("TRUSTED_PROXY_HOPS", "1"))
	}

	authRateLimit, err := strconv.Atoi(env("AUTH_RATE_LIMIT_PER_MINUTE", "20"))
	if err != nil || authRateLimit < 0 {
		return nil, fmt.Errorf("config: AUTH_RATE_LIMIT_PER_MINUTE must be a non-negative integer, got %q", env("AUTH_RATE_LIMIT_PER_MINUTE", "20"))
	}

	runRetentionDays, err := strconv.Atoi(env("AUTOMATION_RUN_RETENTION_DAYS", "0"))
	if err != nil || runRetentionDays < 0 {
		return nil, fmt.Errorf("config: AUTOMATION_RUN_RETENTION_DAYS must be a non-negative integer, got %q", env("AUTOMATION_RUN_RETENTION_DAYS", "0"))
	}

	// Collect all missing required keys before returning so the caller sees
	// every problem in a single error rather than one failure at a time.
	var errs []error

	secret, err := requireEnv("JWT_SECRET")
	if err != nil {
		errs = append(errs, err)
	}

	dsn, err := requireEnv("DATABASE_URL")
	if err != nil {
		errs = append(errs, err)
	}

	redisURL, err := requireEnv("REDIS_URL")
	if err != nil {
		errs = append(errs, err)
	}

	// The knowledge base is optional: a deployment that does not run kb-db
	// simply has no RAG. Half-configured is never valid, though — one DSN
	// without the other would mean either search without ingestion or a reader
	// pool nobody uses, both silent.
	kbAppDSN := env("KB_APP_DSN", "")
	kbReaderDSN := env("KB_READER_DSN", "")
	if (kbAppDSN == "") != (kbReaderDSN == "") {
		errs = append(errs, fmt.Errorf("config: KB_APP_DSN and KB_READER_DSN must be set together (leave both empty to disable the knowledge base)"))
	}
	// The two mirror cadences (task 4.6). Mirroring is a poll of the main
	// database, so the interval is the worst case for "edited in Interstorm PRO, found
	// by the knowledge base"; a page's own refresh period is how often its
	// site is read at all.
	kbSyncInterval, err := parseDuration(env("KB_SYNC_INTERVAL", "30s"))
	if err != nil {
		return nil, fmt.Errorf("config: KB_SYNC_INTERVAL: %w", err)
	}
	kbWebRefreshInterval, err := parseDuration(env("KB_WEB_REFRESH_INTERVAL", "24h"))
	if err != nil {
		return nil, fmt.Errorf("config: KB_WEB_REFRESH_INTERVAL: %w", err)
	}

	cacheProjectTTL, err := parseDuration(env("CACHE_PROJECT_TTL", "5m"))
	if err != nil {
		return nil, fmt.Errorf("config: CACHE_PROJECT_TTL: %w", err)
	}
	cacheConfigTTL, err := parseDuration(env("CACHE_CONFIG_TTL", "10m"))
	if err != nil {
		return nil, fmt.Errorf("config: CACHE_CONFIG_TTL: %w", err)
	}
	cacheSprintTTL, err := parseDuration(env("CACHE_SPRINT_TTL", "2m"))
	if err != nil {
		return nil, fmt.Errorf("config: CACHE_SPRINT_TTL: %w", err)
	}

	marketplaceTimeout, err := parseDuration(env("PLUGINS_MARKETPLACE_TIMEOUT", "20s"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MARKETPLACE_TIMEOUT: %w", err)
	}

	releaseCacheTTL, err := parseDuration(env("RELEASE_CHECK_CACHE_TTL", "1h"))
	if err != nil {
		return nil, fmt.Errorf("config: RELEASE_CHECK_CACHE_TTL: %w", err)
	}
	releaseTimeout, err := parseDuration(env("RELEASE_CHECK_TIMEOUT", "5s"))
	if err != nil {
		return nil, fmt.Errorf("config: RELEASE_CHECK_TIMEOUT: %w", err)
	}

	// Defaults here must match pluginrt.DefaultResourceLimits().
	pluginMaxCallDuration, err := parseDuration(env("PLUGINS_MAX_CALL_DURATION", "5s"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MAX_CALL_DURATION: %w", err)
	}
	pluginMaxMemoryPages, err := parseUint32(env("PLUGINS_MAX_MEMORY_PAGES", "1024"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MAX_MEMORY_PAGES: %w", err)
	}
	pluginMaxRequestBodyBytes, err := parseInt64(env("PLUGINS_MAX_REQUEST_BODY_BYTES", "1048576"))
	if err != nil {
		return nil, fmt.Errorf("config: PLUGINS_MAX_REQUEST_BODY_BYTES: %w", err)
	}

	meetingsEnabled, err := strconv.ParseBool(env("MEETINGS_ENABLED", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: MEETINGS_ENABLED: %w", err)
	}
	meetingAudioRetention, err := parseDuration(env("MEETING_AUDIO_RETENTION", "720h"))
	if err != nil || meetingAudioRetention <= 0 {
		return nil, fmt.Errorf("config: MEETING_AUDIO_RETENTION must be a positive duration")
	}
	meetingMaxDuration, err := strconv.Atoi(env("MEETING_MAX_DURATION_MINUTES", "480"))
	if err != nil || meetingMaxDuration < 5 || meetingMaxDuration > 480 {
		return nil, fmt.Errorf("config: MEETING_MAX_DURATION_MINUTES must be between 5 and 480")
	}
	meetingSTTMaxUploadBytes, err := parseByteSize(env("MEETING_STT_MAX_UPLOAD_BYTES", "24MiB"))
	if err != nil || meetingSTTMaxUploadBytes <= 0 {
		return nil, fmt.Errorf("config: MEETING_STT_MAX_UPLOAD_BYTES must be a positive byte size")
	}
	meetingTokenTTL, err := parseDuration(env("MEETING_TOKEN_TTL", "10m"))
	if err != nil || meetingTokenTTL <= 0 {
		return nil, fmt.Errorf("config: MEETING_TOKEN_TTL must be a positive duration")
	}
	meetings := MeetingsConfig{
		Enabled:            meetingsEnabled,
		LiveKitURL:         env("LIVEKIT_URL", ""),
		LiveKitPublicURL:   env("LIVEKIT_PUBLIC_URL", ""),
		LiveKitAPIKey:      env("LIVEKIT_API_KEY", ""),
		LiveKitAPISecret:   env("LIVEKIT_API_SECRET", ""),
		STTBaseURL:         env("MEETING_STT_BASE_URL", ""),
		STTAPIKey:          env("MEETING_STT_API_KEY", ""),
		STTModel:           env("MEETING_STT_MODEL", ""),
		STTLanguage:        env("MEETING_STT_LANGUAGE", ""),
		LLMBaseURL:         env("MEETING_LLM_BASE_URL", ""),
		LLMAPIKey:          env("MEETING_LLM_API_KEY", ""),
		LLMModel:           env("MEETING_LLM_MODEL", ""),
		AudioRetention:     meetingAudioRetention,
		MaxDurationMinutes: meetingMaxDuration,
		STTMaxUploadBytes:  meetingSTTMaxUploadBytes,
		TokenTTL:           meetingTokenTTL,
	}
	if meetingsEnabled {
		// Only the LiveKit pair is required: transcription and protocol
		// providers are configured in the admin settings page, so an empty
		// MEETING_STT_* block is a supported state, not a startup failure.
		for name, value := range map[string]string{
			"LIVEKIT_URL": meetings.LiveKitURL, "LIVEKIT_PUBLIC_URL": meetings.LiveKitPublicURL,
			"LIVEKIT_API_KEY": meetings.LiveKitAPIKey, "LIVEKIT_API_SECRET": meetings.LiveKitAPISecret,
		} {
			if value == "" {
				errs = append(errs, fmt.Errorf("config: %s must be set when MEETINGS_ENABLED=true", name))
			}
		}
		if meetings.STTBaseURL == "" || meetings.STTAPIKey == "" || meetings.STTModel == "" {
			slog.Warn("config: MEETING_STT_* is incomplete; the transcription provider must be configured in the admin settings page")
		}
	}

	imageGenTimeout, err := parseDuration(env("IMAGE_PROVIDER_TIMEOUT", "120s"))
	if err != nil || imageGenTimeout <= 0 {
		return nil, fmt.Errorf("config: IMAGE_PROVIDER_TIMEOUT must be a positive duration")
	}
	imageGen := ImageGenConfig{
		BaseURL:     env("IMAGE_PROVIDER_BASE_URL", ""),
		APIKey:      env("IMAGE_PROVIDER_API_KEY", ""),
		Model:       env("IMAGE_PROVIDER_MODEL", ""),
		DefaultSize: env("IMAGE_PROVIDER_SIZE", ""),
		Timeout:     imageGenTimeout,
	}

	docauto, err := loadDocautoConfig()
	if err != nil {
		return nil, err
	}

	webSearch, err := loadWebSearchConfig()
	if err != nil {
		return nil, err
	}

	officePreviewTimeout, err := parseDuration(env("OFFICE_PREVIEW_TIMEOUT", "60s"))
	if err != nil || officePreviewTimeout <= 0 {
		return nil, fmt.Errorf("config: OFFICE_PREVIEW_TIMEOUT must be a positive duration")
	}
	officePreviewMaxBytes, err := parseByteSize(env("OFFICE_PREVIEW_MAX_BYTES", "25MiB"))
	if err != nil || officePreviewMaxBytes <= 0 {
		return nil, fmt.Errorf("config: OFFICE_PREVIEW_MAX_BYTES must be a positive byte size")
	}
	officePreviewConcurrency, err := strconv.Atoi(env("OFFICE_PREVIEW_CONCURRENCY", "2"))
	if err != nil || officePreviewConcurrency < 1 || officePreviewConcurrency > 8 {
		return nil, fmt.Errorf("config: OFFICE_PREVIEW_CONCURRENCY must be between 1 and 8")
	}

	adminUser, err := requireEnv("ADMIN_USERNAME")
	if err != nil {
		errs = append(errs, err)
	} else if len(strings.TrimSpace(adminUser)) < minUsernameLength {
		errs = append(errs, fmt.Errorf(
			"config: ADMIN_USERNAME must be at least %d characters", minUsernameLength))
	}

	adminPass, err := requireEnv("ADMIN_PASSWORD")
	if err != nil {
		errs = append(errs, err)
	} else if len(adminPass) < minPasswordLength {
		errs = append(errs, fmt.Errorf(
			"config: ADMIN_PASSWORD must be at least %d characters", minPasswordLength))
	}

	storageAccessKey, err := requireEnv("STORAGE_ACCESS_KEY_ID")
	if err != nil {
		errs = append(errs, err)
	}

	storageSecretKey, err := requireEnv("STORAGE_SECRET_ACCESS_KEY")
	if err != nil {
		errs = append(errs, err)
	}

	storageUseSSL, err := strconv.ParseBool(env("STORAGE_USE_SSL", "false"))
	if err != nil {
		return nil, fmt.Errorf("config: STORAGE_USE_SSL: %w", err)
	}

	// Required even though it authenticates only a handful of internal
	// ai-agent routes: ai-agent's own INTERNAL_API_KEY is a required,
	// non-empty pydantic field (see services/ai-agent/src/config.py), so an
	// empty key here would never actually authenticate anything — it would
	// just silently break ACP bridge status/disconnect calls instead of
	// failing loudly at startup.
	aiAgentInternalKey, err := requireEnv("AI_AGENT_INTERNAL_KEY")
	if err != nil {
		errs = append(errs, err)
	}

	// Interstorm site hosting (slice F, variant A). The base domain sites get
	// subdomains under defaults to the deployment's own host — the host of
	// PUBLIC_URL — so a site answers at {slug}.<instance host> with nothing
	// extra set; INTERSTORM_SITES_BASE_DOMAIN overrides that with a dedicated
	// sites domain. Either way a value must be a bare hostname: subdomains are
	// minted under it ({slug}.<domain>), and a scheme, port or path in it would
	// poison every site block the API pushes to Caddy. An empty result — no
	// PUBLIC_URL, or an IP/loopback host and no override — keeps hosting off.
	sitesBaseDomain := strings.ToLower(strings.TrimSpace(env("INTERSTORM_SITES_BASE_DOMAIN", "")))
	if sitesBaseDomain != "" && !validBareHostname(sitesBaseDomain) {
		return nil, fmt.Errorf("config: INTERSTORM_SITES_BASE_DOMAIN must be a bare hostname (no scheme, port or path), got %q", env("INTERSTORM_SITES_BASE_DOMAIN", ""))
	}
	if sitesBaseDomain == "" {
		sitesBaseDomain = baseDomainFromPublicURL(env("PUBLIC_URL", ""))
	}
	// The instance's public address the connect-domain wizard's DNS records
	// point at (slice F3) — optional, but a set value must be a bare IP.
	sitesPublicIP := strings.TrimSpace(env("INTERSTORM_SITES_PUBLIC_IP", ""))
	if sitesPublicIP != "" {
		if _, err := netip.ParseAddr(sitesPublicIP); err != nil {
			return nil, fmt.Errorf("config: INTERSTORM_SITES_PUBLIC_IP must be a bare IP address, got %q", env("INTERSTORM_SITES_PUBLIC_IP", ""))
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &Config{
		Env: env("ENV", "development"),
		// Defaults to true: an existing deployment that never set this keeps
		// offering docker toggles exactly as before.
		DockerInSandbox: dockerInSandbox,
		Server: ServerConfig{
			Port:               env("PORT", "8080"),
			CookieSecure:       cookieSecure,
			PublicURL:          env("PUBLIC_URL", ""),
			WebhookPublicURL:   env("GIT_WEBHOOK_PUBLIC_URL", ""),
			PasskeyRPID:        env("PASSKEY_RP_ID", ""),
			CORSAllowedOrigins: parseCommaList(env("CORS_ORIGINS", "*")),
			AuthRateLimit:      authRateLimit,
			TrustedProxyHops:   proxyHops,
		},
		Database: DatabaseConfig{
			DSN: dsn,
		},
		KB: KBConfig{
			AppDSN:             kbAppDSN,
			ReaderDSN:          kbReaderDSN,
			SyncInterval:       kbSyncInterval,
			WebRefreshInterval: kbWebRefreshInterval,
		},
		Redis: RedisConfig{
			URL: redisURL,
		},
		Cache: CacheConfig{
			ProjectTTL: cacheProjectTTL,
			ConfigTTL:  cacheConfigTTL,
			SprintTTL:  cacheSprintTTL,
		},
		JWT: JWTConfig{
			Secret:            secret,
			AccessTTL:         accessTTL,
			RefreshTTL:        refreshTTL,
			RefreshSessionTTL: refreshSessionTTL,
		},
		Admin: AdminConfig{
			Username: adminUser,
			Password: adminPass,
		},
		Storage: StorageConfig{
			Provider:        env("STORAGE_PROVIDER", "rustfs"),
			Endpoint:        env("STORAGE_ENDPOINT", "rustfs:9000"),
			PublicURL:       env("STORAGE_PUBLIC_URL", ""),
			Region:          env("STORAGE_REGION", "us-east-1"),
			Bucket:          env("STORAGE_BUCKET", "interstorm"),
			AccessKeyID:     storageAccessKey,
			SecretAccessKey: storageSecretKey,
			UseSSL:          storageUseSSL,
		},
		Meetings:  meetings,
		ImageGen:  imageGen,
		Docauto:   docauto,
		WebSearch: webSearch,
		OfficePreview: OfficePreviewConfig{
			Binary:      env("OFFICE_PREVIEW_BIN", "soffice"),
			Timeout:     officePreviewTimeout,
			MaxBytes:    officePreviewMaxBytes,
			Concurrency: officePreviewConcurrency,
		},
		// The cloud-drive connector works with no configuration at all
		// (public links, pasted tokens); the OAuth application is what turns
		// the consent button on.
		Drive: DriveConfig{
			APIBaseURL:        env("DRIVE_API_BASE_URL", ""),
			OAuthClientID:     env("DRIVE_OAUTH_CLIENT_ID", ""),
			OAuthClientSecret: env("DRIVE_OAUTH_CLIENT_SECRET", ""),
			OAuthRedirectURL:  env("DRIVE_OAUTH_REDIRECT_URL", ""),
			OAuthAuthorizeURL: env("DRIVE_OAUTH_AUTHORIZE_URL", ""),
			OAuthTokenURL:     env("DRIVE_OAUTH_TOKEN_URL", ""),
		},
		// The mail connector works with no configuration at all: a mailbox and its
		// provider's OAuth application are both rows edited on a screen. The one
		// environment line says which mail hosts may resolve inward, which only the
		// deployment can know.
		Mail: MailConfig{
			PrivateHosts: parseCommaList(env("MAIL_PRIVATE_HOSTS", "")),
		},
		// Interstorm site hosting (slice F): empty BaseDomain keeps the feature
		// off. The admin URL defaults to the compose-network address of the
		// gateway service; the hosting dir is the shared volume both api and
		// gateway mount (see docker-compose.prod.yml).
		Sites: SitesConfig{
			BaseDomain:    sitesBaseDomain,
			CaddyAdminURL: env("INTERSTORM_SITES_CADDY_ADMIN_URL", "http://gateway:2019"),
			HostingDir:    env("INTERSTORM_SITES_HOSTING_DIR", "/var/www/sites"),
			PublicIP:      sitesPublicIP,
		},
		Automation: AutomationConfig{RunRetentionDays: runRetentionDays},
		Security: SecurityConfig{
			// ENCRYPTION_KEY should be a 64-character lowercase hex string
			// representing 32 bytes (AES-256).
			// Backward compatibility: fall back to legacy GITHUB_ENCRYPTION_KEY.
			EncryptionKey: env("ENCRYPTION_KEY", env("GITHUB_ENCRYPTION_KEY", "")),
		},
		Plugins: PluginsConfig{
			// PLUGINS_STORE controls where installed plugins (backend, frontend,
			// MCP and skills bundles) are stored. "local" uses the PLUGINS_*_DIR
			// folders; "s3" uses the object-storage bucket configured via
			// STORAGE_* variables under PLUGINS_S3_PREFIX.
			Store:                 env("PLUGINS_STORE", "local"),
			WASMDir:               env("PLUGINS_WASM_DIR", "./plugins/local/backend"),
			FrontendDir:           env("PLUGINS_FRONTEND_DIR", "./plugins/local/frontend"),
			MCPDir:                env("PLUGINS_MCP_DIR", "./plugins/local/mcp"),
			SkillsDir:             env("PLUGINS_SKILLS_DIR", "./plugins/local/skills"),
			S3Prefix:              env("PLUGINS_S3_PREFIX", "plugins"),
			MarketplaceCatalogURL: env("PLUGINS_MARKETPLACE_CATALOG_URL", "https://raw.githubusercontent.com/InterstormPRO/interstorm-plugins/master/catalog/plugins.json"),
			MarketplaceTimeout:    marketplaceTimeout,
			FetchPrivateHosts:     parseCommaList(env("PLUGIN_FETCH_PRIVATE_HOSTS", "")),
			Limits: PluginLimitsConfig{
				MaxCallDuration:     pluginMaxCallDuration,
				MaxMemoryPages:      pluginMaxMemoryPages,
				MaxRequestBodyBytes: pluginMaxRequestBodyBytes,
			},
		},
		Release: ReleaseConfig{
			Version:      env("INTERSTORM_VERSION", "dev"),
			UpstreamRepo: env("RELEASE_UPSTREAM_REPO", "InterstormPRO/interstorm"),
			ForkRepo:     env("RELEASE_FORK_REPO", ""),
			CacheTTL:     releaseCacheTTL,
			Timeout:      releaseTimeout,
		},
		AIAgentURL:         env("AI_AGENT_URL", "http://ai-agent:8080"),
		AIAgentInternalKey: aiAgentInternalKey,
		SSHBastionHost:     env("SSH_BASTION_HOST", ""),
		PortForwardHost:    env("PORT_FORWARD_HOST", ""),
		SandboxNamespace:   strings.ToLower(strings.TrimSpace(env("INTERSTORM_SANDBOX_NAMESPACE", ""))),
	}, nil
}

// baseDomainFromPublicURL extracts the host a deployment answers on — the
// default base domain site subdomains are minted under, so a site reaches
// {slug}.<instance host> without the operator naming a second domain. A bare
// IP, a single-label host (localhost) or an unparsable URL yield "": a site
// address has to be a real DNS name, and the hosting stays off otherwise.
func baseDomainFromPublicURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		// PUBLIC_URL is normally absolute; a bare host is tolerated here the
		// same way every other consumer of the value reads it.
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if !validBareHostname(host) {
		return ""
	}
	return host
}

// validBareHostname reports whether v is a bare DNS hostname: dot-separated
// labels of letters, digits and dashes (a label may not start or end with a
// dash), at least two labels, no scheme, port or path. The same shape the
// site service validates a site's domain against (sitedom's domainPattern). A
// bare address is refused on purpose: an instance reached by IP has no domain
// of its own to serve site subdomains under.
func validBareHostname(v string) bool {
	if _, err := netip.ParseAddr(v); err == nil {
		return false
	}
	labels := strings.Split(v, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
				continue
			}
			return false
		}
	}
	return true
}

// parseCommaList splits a comma-separated value into a list, trimming
// whitespace and dropping empty entries.
func parseCommaList(v string) []string {
	parts := strings.Split(v, ",")
	items := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			items = append(items, p)
		}
	}
	return items
}

// env returns the environment variable value or a fallback default.
func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// requireEnv returns the value of the named environment variable, or an error
// if the variable is unset or empty.
func requireEnv(key string) (string, error) {
	if v := os.Getenv(key); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("config: %s must be set", key)
}

func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", s, err)
	}
	return d, nil
}

func parseUint32(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid uint32 %q: %w", s, err)
	}
	return uint32(v), nil
}

func parseByteSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	multiplier := int64(1)
	for _, suffix := range []struct {
		suffix string
		factor int64
	}{{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"KB", 1000}, {"MB", 1000 * 1000}, {"GB", 1000 * 1000 * 1000}, {"B", 1}} {
		if strings.HasSuffix(s, suffix.suffix) {
			s = strings.TrimSuffix(s, suffix.suffix)
			multiplier = suffix.factor
			break
		}
	}
	value, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || value <= 0 || value > (1<<63-1)/multiplier {
		return 0, fmt.Errorf("invalid byte size %q", s)
	}
	return value * multiplier, nil
}

func parseInt64(s string) (int64, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid int64 %q: %w", s, err)
	}
	return v, nil
}

// loadDocautoConfig reads the optional docauto providers. Every field is
// optional: an installation without them can still author and publish forms,
// and the blocks report "provider not configured" when they run.
func loadDocautoConfig() (DocautoConfig, error) {
	ocrTimeout, err := parseDuration(env("DOCAUTO_OCR_TIMEOUT", "90s"))
	if err != nil || ocrTimeout <= 0 {
		return DocautoConfig{}, fmt.Errorf("config: DOCAUTO_OCR_TIMEOUT must be a positive duration")
	}
	llmTimeout, err := parseDuration(env("DOCAUTO_LLM_TIMEOUT", "120s"))
	if err != nil || llmTimeout <= 0 {
		return DocautoConfig{}, fmt.Errorf("config: DOCAUTO_LLM_TIMEOUT must be a positive duration")
	}
	visionTimeout, err := parseDuration(env("DOCAUTO_VISION_TIMEOUT", "120s"))
	if err != nil || visionTimeout <= 0 {
		return DocautoConfig{}, fmt.Errorf("config: DOCAUTO_VISION_TIMEOUT must be a positive duration")
	}
	// The worker reads a whole document locally before any paid engine is
	// asked, so it needs room for a long scan; the value is generous on
	// purpose and still bounded.
	workerTimeout, err := parseDuration(env("DOC_WORKER_TIMEOUT", "180s"))
	if err != nil || workerTimeout <= 0 {
		return DocautoConfig{}, fmt.Errorf("config: DOC_WORKER_TIMEOUT must be a positive duration")
	}
	return DocautoConfig{
		OCREndpoint:   env("DOCAUTO_OCR_ENDPOINT", ""),
		OCRAPIKey:     env("DOCAUTO_OCR_API_KEY", ""),
		OCRFolderID:   env("DOCAUTO_OCR_FOLDER_ID", ""),
		OCRModel:      env("DOCAUTO_OCR_MODEL", ""),
		OCRTimeout:    ocrTimeout,
		WorkerURL:     env("DOC_WORKER_URL", ""),
		WorkerToken:   env("DOC_WORKER_TOKEN", ""),
		WorkerTimeout: workerTimeout,
		LLMBaseURL:    env("DOCAUTO_LLM_BASE_URL", ""),
		LLMAPIKey:     env("DOCAUTO_LLM_API_KEY", ""),
		LLMModel:      env("DOCAUTO_LLM_MODEL", ""),
		LLMTimeout:    llmTimeout,
		VisionModel:   env("DOCAUTO_VISION_MODEL", ""),
		VisionTimeout: visionTimeout,
	}, nil
}

// loadWebSearchConfig reads the operators' web-search environment. Nothing here
// is required: an installation that sets no WEB_SEARCH_* variable gets
// DuckDuckGo, which needs no credential, exactly as the settings row defaults
// to it. Only a value that could silently misroute traffic is refused — an
// unknown provider name, an unparsable switch.
func loadWebSearchConfig() (WebSearchConfig, error) {
	provider := strings.ToLower(strings.TrimSpace(env("WEB_SEARCH_PROVIDER", "")))
	switch provider {
	case "", "ddg", "searxng", "yandex":
	default:
		return WebSearchConfig{}, fmt.Errorf("config: WEB_SEARCH_PROVIDER must be ddg, searxng or yandex")
	}
	enabled, err := strconv.ParseBool(env("WEB_SEARCH_ENABLED", "true"))
	if err != nil {
		return WebSearchConfig{}, fmt.Errorf("config: WEB_SEARCH_ENABLED must be true or false")
	}
	return WebSearchConfig{
		Provider:         provider,
		DDGLocale:        env("WEB_SEARCH_LOCALE", "ru-ru"),
		SearXNGBaseURL:   env("SEARXNG_URL", ""),
		SearXNGLanguages: env("WEB_SEARCH_LANGUAGES", "ru"),
		YandexAPIKey:     env("YANDEX_SEARCH_API_KEY", ""),
		YandexFolderID:   env("YANDEX_SEARCH_FOLDER_ID", ""),
		YandexIndex:      strings.ToLower(strings.TrimSpace(env("YANDEX_SEARCH_INDEX", "ru"))),
		ProxyURL:         env("WEB_SEARCH_PROXY_URL", ""),
		AllowedHosts:     parseCommaList(env("WEB_SEARCH_ALLOWED_HOSTS", "")),
		UserAgent:        env("WEB_SEARCH_USER_AGENT", ""),
		Disabled:         !enabled,
	}, nil
}
