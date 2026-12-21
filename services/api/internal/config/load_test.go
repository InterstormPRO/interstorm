package config

import (
	"strings"
	"testing"
	"time"
)

func TestEnv(t *testing.T) {
	t.Setenv("TEST_ENV_KEY", "value")
	if got := env("TEST_ENV_KEY", "fallback"); got != "value" {
		t.Fatalf("expected %q, got %q", "value", got)
	}
	if got := env("MISSING_ENV_KEY", "fallback"); got != "fallback" {
		t.Fatalf("expected fallback, got %q", got)
	}
}

func TestRequireEnv(t *testing.T) {
	t.Setenv("REQ_KEY", "ok")
	v, err := requireEnv("REQ_KEY")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v != "ok" {
		t.Fatalf("expected %q, got %q", "ok", v)
	}

	t.Setenv("REQ_KEY_EMPTY", "")
	if _, err := requireEnv("REQ_KEY_EMPTY"); err == nil {
		t.Fatal("expected error for empty env")
	}
}

func TestParseCommaList(t *testing.T) {
	if got := parseCommaList("*"); len(got) != 1 || got[0] != "*" {
		t.Fatalf("expected [\"*\"], got %v", got)
	}
	got := parseCommaList("https://a.example.com, https://b.example.com ,,")
	want := []string{"https://a.example.com", "https://b.example.com"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}

func TestParseDuration(t *testing.T) {
	d, err := parseDuration("15m")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d != 15*time.Minute {
		t.Fatalf("expected %v, got %v", 15*time.Minute, d)
	}

	if _, err := parseDuration("not-a-duration"); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestParseUint32(t *testing.T) {
	v, err := parseUint32("1024")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v != 1024 {
		t.Fatalf("expected 1024, got %d", v)
	}

	if _, err := parseUint32("not-a-uint"); err == nil {
		t.Fatal("expected parse error")
	}
	if _, err := parseUint32("-1"); err == nil {
		t.Fatal("expected parse error for negative value")
	}
}

func TestParseInt64(t *testing.T) {
	v, err := parseInt64("10485760")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v != 10485760 {
		t.Fatalf("expected 10485760, got %d", v)
	}

	if _, err := parseInt64("not-an-int"); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestLoad_Success(t *testing.T) {
	t.Setenv("ENV", "test")
	t.Setenv("PORT", "9090")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("PUBLIC_URL", "https://interstorm.example.com")
	t.Setenv("GIT_WEBHOOK_PUBLIC_URL", "https://interstorm-hooks.example.com")
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("JWT_ACCESS_TTL", "10m")
	t.Setenv("JWT_REFRESH_TTL", "48h")
	t.Setenv("JWT_REFRESH_SESSION_TTL", "12h")
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "password")
	t.Setenv("STORAGE_ACCESS_KEY_ID", "access-key")
	t.Setenv("STORAGE_SECRET_ACCESS_KEY", "secret-key")
	t.Setenv("AI_AGENT_INTERNAL_KEY", "internal-key")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Env != "test" {
		t.Fatalf("expected env test, got %q", cfg.Env)
	}
	if cfg.Server.Port != "9090" {
		t.Fatalf("expected port 9090, got %q", cfg.Server.Port)
	}
	if !cfg.Server.CookieSecure {
		t.Fatal("expected CookieSecure true")
	}
	if cfg.JWT.AccessTTL != 10*time.Minute {
		t.Fatalf("unexpected AccessTTL: %v", cfg.JWT.AccessTTL)
	}
	if cfg.JWT.RefreshTTL != 48*time.Hour {
		t.Fatalf("unexpected RefreshTTL: %v", cfg.JWT.RefreshTTL)
	}
	if cfg.JWT.RefreshSessionTTL != 12*time.Hour {
		t.Fatalf("unexpected RefreshSessionTTL: %v", cfg.JWT.RefreshSessionTTL)
	}
	if cfg.Server.PublicURL != "https://interstorm.example.com" || cfg.Server.WebhookPublicURL != "https://interstorm-hooks.example.com" {
		t.Fatalf("public urls: %q / %q", cfg.Server.PublicURL, cfg.Server.WebhookPublicURL)
	}
}

func TestLoad_AutomationRunRetention(t *testing.T) {
	setRequired := func(t *testing.T) {
		t.Helper()
		for k, v := range map[string]string{
			"JWT_SECRET": "secret", "DATABASE_URL": "postgres://test", "REDIS_URL": "redis://localhost:6379/0",
			"ADMIN_USERNAME": "admin", "ADMIN_PASSWORD": "password",
			"STORAGE_ACCESS_KEY_ID": "access-key", "STORAGE_SECRET_ACCESS_KEY": "secret-key",
			"AI_AGENT_INTERNAL_KEY": "internal-key",
		} {
			t.Setenv(k, v)
		}
	}
	t.Run("defaults to keeping run history forever", func(t *testing.T) {
		setRequired(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Automation.RunRetentionDays != 0 {
			t.Fatalf("RunRetentionDays = %d, want 0", cfg.Automation.RunRetentionDays)
		}
	})
	t.Run("reads the configured number of days", func(t *testing.T) {
		setRequired(t)
		t.Setenv("AUTOMATION_RUN_RETENTION_DAYS", "180")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Automation.RunRetentionDays != 180 {
			t.Fatalf("RunRetentionDays = %d, want 180", cfg.Automation.RunRetentionDays)
		}
	})
	for _, bad := range []string{"-1", "ninety", "1.5"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			setRequired(t)
			t.Setenv("AUTOMATION_RUN_RETENTION_DAYS", bad)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() accepted AUTOMATION_RUN_RETENTION_DAYS=%q", bad)
			}
		})
	}
}

func TestLoad_MissingRequired(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("REDIS_URL", "")
	t.Setenv("ADMIN_USERNAME", "")
	t.Setenv("ADMIN_PASSWORD", "")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for missing required vars")
	}
	msg := err.Error()
	for _, key := range []string{"JWT_SECRET", "DATABASE_URL", "REDIS_URL", "ADMIN_USERNAME", "ADMIN_PASSWORD"} {
		if !strings.Contains(msg, key) {
			t.Fatalf("expected error to contain %s, got %q", key, msg)
		}
	}
}

func TestLoad_InvalidBoolOrDuration(t *testing.T) {
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "password")

	t.Setenv("COOKIE_SECURE", "definitely-not-bool")
	if _, err := Load(); err == nil {
		t.Fatal("expected bool parse error")
	}

	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("JWT_ACCESS_TTL", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("expected duration parse error")
	}
}

func TestLoad_PluginFetchPrivateHosts(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Plugins.FetchPrivateHosts) != 0 {
		t.Fatalf("expected no private hosts by default, got %v", cfg.Plugins.FetchPrivateHosts)
	}

	t.Setenv("PLUGIN_FETCH_PRIVATE_HOSTS", " gitlab.internal, git.corp.example ,,")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.Plugins.FetchPrivateHosts; len(got) != 2 || got[0] != "gitlab.internal" || got[1] != "git.corp.example" {
		t.Fatalf("unexpected private hosts: %v", got)
	}
}

// TestLoad_MailPrivateHosts pins the mail connector's one environment line, and with it
// the rule that an OAuth application is not one: a deployment says which mail hosts live
// inside its network, and registers its provider application on the settings screen.
func TestLoad_MailPrivateHosts(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Mail.PrivateHosts) != 0 {
		t.Fatalf("expected no private mail hosts by default, got %v", cfg.Mail.PrivateHosts)
	}

	t.Setenv("MAIL_PRIVATE_HOSTS", " mail.exchangecorp.local , smtp.lan ,,")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.Mail.PrivateHosts; len(got) != 2 || got[0] != "mail.exchangecorp.local" || got[1] != "smtp.lan" {
		t.Fatalf("unexpected private mail hosts: %v", got)
	}
}

func TestLoad_PluginLimits_Defaults(t *testing.T) {
	setLoadDefaults(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Plugins.Limits.MaxCallDuration != 5*time.Second {
		t.Fatalf("expected default MaxCallDuration 5s, got %v", cfg.Plugins.Limits.MaxCallDuration)
	}
	if cfg.Plugins.Limits.MaxMemoryPages != 1024 {
		t.Fatalf("expected default MaxMemoryPages 1024, got %d", cfg.Plugins.Limits.MaxMemoryPages)
	}
	if cfg.Plugins.Limits.MaxRequestBodyBytes != 1*1024*1024 {
		t.Fatalf("expected default MaxRequestBodyBytes 1MiB, got %d", cfg.Plugins.Limits.MaxRequestBodyBytes)
	}
}

func TestLoad_PluginLimits_Custom(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_CALL_DURATION", "30s")
	t.Setenv("PLUGINS_MAX_MEMORY_PAGES", "2048")
	t.Setenv("PLUGINS_MAX_REQUEST_BODY_BYTES", "1048576")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Plugins.Limits.MaxCallDuration != 30*time.Second {
		t.Fatalf("expected MaxCallDuration 30s, got %v", cfg.Plugins.Limits.MaxCallDuration)
	}
	if cfg.Plugins.Limits.MaxMemoryPages != 2048 {
		t.Fatalf("expected MaxMemoryPages 2048, got %d", cfg.Plugins.Limits.MaxMemoryPages)
	}
	if cfg.Plugins.Limits.MaxRequestBodyBytes != 1048576 {
		t.Fatalf("expected MaxRequestBodyBytes 1048576, got %d", cfg.Plugins.Limits.MaxRequestBodyBytes)
	}
}

func TestLoad_PluginLimits_InvalidValues(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_CALL_DURATION", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid PLUGINS_MAX_CALL_DURATION")
	}

	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_MEMORY_PAGES", "not-a-uint")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid PLUGINS_MAX_MEMORY_PAGES")
	}

	setLoadDefaults(t)
	t.Setenv("PLUGINS_MAX_REQUEST_BODY_BYTES", "not-an-int")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid PLUGINS_MAX_REQUEST_BODY_BYTES")
	}
}

func TestLoad_AdminUsernameTooShort(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("ADMIN_USERNAME", "ab")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for short admin username")
	}
	if !strings.Contains(err.Error(), "ADMIN_USERNAME") || !strings.Contains(err.Error(), "3") {
		t.Fatalf("expected ADMIN_USERNAME length error, got %q", err.Error())
	}
}

func TestLoad_AdminPasswordTooShort(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("ADMIN_PASSWORD", "short")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for short admin password")
	}
	if !strings.Contains(err.Error(), "ADMIN_PASSWORD") || !strings.Contains(err.Error(), "8") {
		t.Fatalf("expected ADMIN_PASSWORD length error, got %q", err.Error())
	}
}

// setLoadDefaults is a helper that seeds the minimum valid env vars so that
// individual driver tests only need to set the vars they are exercising.
func setLoadDefaults(t *testing.T) {
	t.Helper()
	t.Setenv("ENV", "test")
	t.Setenv("PORT", "8080")
	t.Setenv("COOKIE_SECURE", "false")
	t.Setenv("JWT_SECRET", "secret")
	t.Setenv("JWT_ACCESS_TTL", "15m")
	t.Setenv("JWT_REFRESH_TTL", "168h")
	t.Setenv("JWT_REFRESH_SESSION_TTL", "24h")
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	t.Setenv("ADMIN_USERNAME", "admin")
	t.Setenv("ADMIN_PASSWORD", "password")
	t.Setenv("STORAGE_ACCESS_KEY_ID", "access-key")
	t.Setenv("STORAGE_SECRET_ACCESS_KEY", "secret-key")
	t.Setenv("AI_AGENT_INTERNAL_KEY", "internal-key")
}

func TestLoadAuthRateLimit(t *testing.T) {
	setLoadDefaults(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.AuthRateLimit != 20 {
		t.Fatalf("default AuthRateLimit = %d, want 20", cfg.Server.AuthRateLimit)
	}

	t.Setenv("AUTH_RATE_LIMIT_PER_MINUTE", "0")
	if cfg, err = Load(); err != nil || cfg.Server.AuthRateLimit != 0 {
		t.Fatalf("AUTH_RATE_LIMIT_PER_MINUTE=0: cfg=%v err=%v", cfg, err)
	}

	for _, bad := range []string{"-1", "lots"} {
		t.Setenv("AUTH_RATE_LIMIT_PER_MINUTE", bad)
		if _, err := Load(); err == nil {
			t.Fatalf("AUTH_RATE_LIMIT_PER_MINUTE=%q: want error", bad)
		}
	}
}

// Interstorm site hosting (slice F): the base domain is the host of PUBLIC_URL
// unless INTERSTORM_SITES_BASE_DOMAIN overrides it, and neither — or an
// IP/loopback PUBLIC_URL host — keeps the hosting off. The other values keep
// their deployment defaults; a set base domain is normalized, and one carrying
// a scheme/port/path is refused at startup.
func TestLoadSitesConfig(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("PUBLIC_URL", "")
	t.Setenv("INTERSTORM_SITES_BASE_DOMAIN", "")
	t.Setenv("INTERSTORM_SITES_PUBLIC_IP", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Sites.BaseDomain != "" {
		t.Fatalf("expected empty base domain, got %q", cfg.Sites.BaseDomain)
	}
	if cfg.Sites.CaddyAdminURL != "http://gateway:2019" {
		t.Fatalf("unexpected admin url: %q", cfg.Sites.CaddyAdminURL)
	}
	if cfg.Sites.HostingDir != "/var/www/sites" {
		t.Fatalf("unexpected hosting dir: %q", cfg.Sites.HostingDir)
	}
	if cfg.Sites.PublicIP != "" {
		t.Fatalf("expected empty public ip, got %q", cfg.Sites.PublicIP)
	}

	// No override: the deployment's own host becomes the base domain, so a site
	// answers at {slug}.<instance host> out of the box.
	t.Setenv("PUBLIC_URL", "https://interstorm.example.com")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Sites.BaseDomain != "interstorm.example.com" {
		t.Fatalf("expected base domain derived from PUBLIC_URL, got %q", cfg.Sites.BaseDomain)
	}

	// A PUBLIC_URL that is not a real hostname leaves the hosting off.
	for _, raw := range []string{"http://localhost", "http://localhost:3000", "https://203.0.113.10:8080"} {
		t.Setenv("PUBLIC_URL", raw)
		cfg, err = Load()
		if err != nil {
			t.Fatalf("PUBLIC_URL=%q: unexpected error: %v", raw, err)
		}
		if cfg.Sites.BaseDomain != "" {
			t.Fatalf("PUBLIC_URL=%q: expected no base domain, got %q", raw, cfg.Sites.BaseDomain)
		}
	}

	// The explicit override wins over the derived host.
	t.Setenv("PUBLIC_URL", "https://interstorm.example.com")
	t.Setenv("INTERSTORM_SITES_BASE_DOMAIN", " Sites.Example.ORG ")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Sites.BaseDomain != "sites.example.org" {
		t.Fatalf("expected the override to win, got %q", cfg.Sites.BaseDomain)
	}

	for _, bad := range []string{"https://example.com", "example.com:80", "example.com/path"} {
		t.Setenv("INTERSTORM_SITES_BASE_DOMAIN", bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "INTERSTORM_SITES_BASE_DOMAIN") {
			t.Fatalf("INTERSTORM_SITES_BASE_DOMAIN=%q: want error, got %v", bad, err)
		}
	}
}

// The host a site subdomain is minted under: only a real multi-label hostname
// qualifies — a bare IP, localhost or an unparsable URL keeps the hosting off.
func TestBaseDomainFromPublicURL(t *testing.T) {
	for _, ok := range [][2]string{
		{"https://interstorm.example.com", "interstorm.example.com"},
		{"https://Interstorm.Example.COM:8443/base", "interstorm.example.com"},
		{"http://site.example.co.uk/", "site.example.co.uk"},
		{"interstorm.example.com", "interstorm.example.com"},
	} {
		if got := baseDomainFromPublicURL(ok[0]); got != ok[1] {
			t.Fatalf("baseDomainFromPublicURL(%q) = %q, want %q", ok[0], got, ok[1])
		}
	}
	for _, bad := range []string{"", "  ", "http://localhost", "http://localhost:3000", "https://203.0.113.10", "https://203.0.113.10:8080/x", "ht tp://ex ample.com", "://"} {
		if got := baseDomainFromPublicURL(bad); got != "" {
			t.Fatalf("baseDomainFromPublicURL(%q) = %q, want empty", bad, got)
		}
	}
}

// The connect-domain wizard's instance address (slice F3): empty keeps the
// instructions valueless, a bare IP is trimmed and kept, anything else is
// refused at startup.
func TestLoadSitesPublicIP(t *testing.T) {
	setLoadDefaults(t)
	t.Setenv("INTERSTORM_SITES_BASE_DOMAIN", "example.com")

	t.Setenv("INTERSTORM_SITES_PUBLIC_IP", " 203.0.113.10 ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Sites.PublicIP != "203.0.113.10" {
		t.Fatalf("expected trimmed public ip, got %q", cfg.Sites.PublicIP)
	}

	t.Setenv("INTERSTORM_SITES_PUBLIC_IP", "2001:db8::1")
	if cfg, err = Load(); err != nil || cfg.Sites.PublicIP != "2001:db8::1" {
		t.Fatalf("ipv6 public ip: cfg=%v err=%v", cfg, err)
	}

	for _, bad := range []string{"example.com", "https://203.0.113.10", "203.0.113.10:443", "not-an-ip"} {
		t.Setenv("INTERSTORM_SITES_PUBLIC_IP", bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "INTERSTORM_SITES_PUBLIC_IP") {
			t.Fatalf("INTERSTORM_SITES_PUBLIC_IP=%q: want error, got %v", bad, err)
		}
	}
}

func TestValidBareHostname(t *testing.T) {
	for _, ok := range []string{"example.com", "a-b.c.d", "sub.site.example.org"} {
		if !validBareHostname(ok) {
			t.Fatalf("expected %q valid", ok)
		}
	}
	for _, bad := range []string{"", "localhost", "-a.com", "a-.com", "a..com", "https://example.com", "example.com:80", "exam ple.com", "a_b.com"} {
		if validBareHostname(bad) {
			t.Fatalf("expected %q invalid", bad)
		}
	}
}
