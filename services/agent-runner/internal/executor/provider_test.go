package executor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

func TestResolveProviderEnv_KnownProvider(t *testing.T) {
	provider, envVar := resolveProviderEnv("Anthropic")
	if provider != "anthropic" || envVar != "ANTHROPIC_API_KEY" {
		t.Errorf("got (%q, %q), want (anthropic, ANTHROPIC_API_KEY)", provider, envVar)
	}
}

func TestResolveProviderEnv_UnknownProviderFallsBackToOpenAI(t *testing.T) {
	provider, envVar := resolveProviderEnv("some-custom-litellm-provider")
	if provider != "openai" || envVar != "OPENAI_API_KEY" {
		t.Errorf("got (%q, %q), want (openai, OPENAI_API_KEY)", provider, envVar)
	}
}

func TestResolveProviderEnv_InterstormUsesOpenAICompatibleGateway(t *testing.T) {
	provider, envVar := resolveProviderEnv("Interstorm")
	if provider != "openai" || envVar != "OPENAI_API_KEY" {
		t.Errorf("got (%q, %q), want (openai, OPENAI_API_KEY)", provider, envVar)
	}
}

func TestGooseOpenAIHost_NormalizesVersionedBaseURL(t *testing.T) {
	cases := map[string]string{
		"https://api.interstorm.site/api/v1": "https://api.interstorm.site/api",
		"https://api.openai.com/v1/":         "https://api.openai.com",
		"https://gateway.example":            "https://gateway.example",
	}
	for input, want := range cases {
		if got := gooseOpenAIHost(input); got != want {
			t.Errorf("gooseOpenAIHost(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestResolveProviderEnv_GeminiMapsToGoosesGoogleProviderID(t *testing.T) {
	provider, envVar := resolveProviderEnv("gemini")
	if provider != "google" || envVar != "GOOGLE_API_KEY" {
		t.Errorf("got (%q, %q), want (google, GOOGLE_API_KEY) — GOOSE_PROVIDER must be Goose's own provider id, not Interstorm PRO's llm_provider value", provider, envVar)
	}
}

func TestResolveProviderEnv_GoogleStillResolvesToItself(t *testing.T) {
	provider, envVar := resolveProviderEnv("google")
	if provider != "google" || envVar != "GOOGLE_API_KEY" {
		t.Errorf("got (%q, %q), want (google, GOOGLE_API_KEY)", provider, envVar)
	}
}

// TestResolveProviderEnv_DeepseekMapsToGoosesCustomDeepseekProviderID is a
// regression test verified directly against block/goose's declarative
// provider definition (declarative/definitions/deepseek.json), which
// registers DeepSeek under the provider id "custom_deepseek" — passing the
// bare "deepseek" as GOOSE_PROVIDER fails to initialize, exactly like the
// unmapped "gemini" case this same alias table already fixes.
func TestResolveProviderEnv_DeepseekMapsToGoosesCustomDeepseekProviderID(t *testing.T) {
	provider, envVar := resolveProviderEnv("deepseek")
	if provider != "custom_deepseek" || envVar != "DEEPSEEK_API_KEY" {
		t.Errorf("got (%q, %q), want (custom_deepseek, DEEPSEEK_API_KEY)", provider, envVar)
	}
}

// TestResolveProviderEnv_MistralResolvesToItself confirms mistral needs no
// alias — verified against declarative/definitions/mistral.json, whose
// provider id is the plain "mistral", matching Interstorm PRO's own llm_provider
// value for it.
func TestResolveProviderEnv_MistralResolvesToItself(t *testing.T) {
	provider, envVar := resolveProviderEnv("mistral")
	if provider != "mistral" || envVar != "MISTRAL_API_KEY" {
		t.Errorf("got (%q, %q), want (mistral, MISTRAL_API_KEY)", provider, envVar)
	}
}

// TestResolveProviderEnv_AliasedToDifferentGooseProviderID covers the
// providers added alongside the Goose 1.46.0 -> 1.50.1 bump (2026-09-15)
// whose Goose-registered id differs from Interstorm PRO's own pre-existing
// llm_provider value — verified directly against aaif-goose/goose v1.50.1's
// declarative provider definitions (declarative/definitions/*.json), same
// as the gemini/deepseek cases above. Interstorm PRO's own value is kept unchanged in
// each case (not renamed to match Goose) so an already-configured agent's
// stored llm_provider keeps resolving correctly.
func TestResolveProviderEnv_AliasedToDifferentGooseProviderID(t *testing.T) {
	cases := []struct {
		llmProvider  string
		wantProvider string
		wantEnvVar   string
	}{
		{"fireworks_ai", "fireworks-ai", "FIREWORKS_API_KEY"},
		{"friendliai", "friendli", "FRIENDLI_API_KEY"},
		{"together_ai", "together", "TOGETHER_API_KEY"},
		{"nvidia_nim", "nvidia", "NVIDIA_API_KEY"},
		{"dashscope", "alibaba", "DASHSCOPE_API_KEY"},
		{"aiml", "aimlapi", "AIMLAPI_API_KEY"},
	}
	for _, c := range cases {
		provider, envVar := resolveProviderEnv(c.llmProvider)
		if provider != c.wantProvider || envVar != c.wantEnvVar {
			t.Errorf("resolveProviderEnv(%q) = (%q, %q), want (%q, %q)",
				c.llmProvider, provider, envVar, c.wantProvider, c.wantEnvVar)
		}
	}
}

// TestResolveProviderEnv_NewDirectProvidersResolveToThemselves covers
// providers added alongside the same 1.50.1 bump whose Goose-registered id
// already matches Interstorm PRO's llm_provider value verbatim, so no gooseProviderID
// alias is needed — a mirror of TestResolveProviderEnv_MistralResolvesToItself
// above, verified the same way against declarative/definitions/*.json.
func TestResolveProviderEnv_NewDirectProvidersResolveToThemselves(t *testing.T) {
	cases := []struct {
		llmProvider string
		wantEnvVar  string
	}{
		{"cerebras", "CEREBRAS_API_KEY"},
		{"moonshot", "MOONSHOT_API_KEY"},
		{"minimax", "MINIMAX_API_KEY"},
		{"novita", "NOVITA_API_KEY"},
		{"ovhcloud", "OVHCLOUD_API_KEY"},
		{"perplexity", "PERPLEXITY_API_KEY"},
		{"inception", "INCEPTION_API_KEY"},
		{"vercel_ai_gateway", "AI_GATEWAY_API_KEY"},
		{"zai", "ZHIPU_API_KEY"},
	}
	for _, c := range cases {
		provider, envVar := resolveProviderEnv(c.llmProvider)
		if provider != c.llmProvider || envVar != c.wantEnvVar {
			t.Errorf("resolveProviderEnv(%q) = (%q, %q), want (%q, %q)",
				c.llmProvider, provider, envVar, c.llmProvider, c.wantEnvVar)
		}
	}
}

// TestResolveCLIProviderEnv_SetsISSandbox is a regression test for a live
// incident: GOOSE_MODE=auto makes Goose's claude-code provider spawn
// `claude` with --dangerously-skip-permissions (see
// aaif-goose/goose's crates/goose/src/providers/claude_code.rs,
// apply_permission_flags), and Claude Code CLI refuses that flag outright
// when running as root — confirmed live: "--dangerously-skip-permissions
// cannot be used with root/sudo privileges for security reasons", which
// surfaced to the user as "Claude CLI process terminated unexpectedly"
// (Goose's read loop sees immediate EOF on the child's closed stdout).
// This entire sandbox image runs as root deliberately (so a conversation
// can run apt-get/etc. without sudo — see
// services/agent-server/Dockerfile's own doc comment), so IS_SANDBOX=1 —
// Claude Code's own confirmed escape hatch for "I know I'm root, I know
// I'm in an isolated sandbox" — must always be set for every provider_cli
// agent, not just Claude Code (harmless for a CLI that doesn't look at
// it). Uses cursor-agent specifically (an unmapped provider — see
// TestResolveCLIProviderEnv_UnmappedProvidersPassThroughUnchanged below) so
// this test's own pass/fail is independent of the claude-code/codex ACP
// aliasing covered separately.
func TestResolveCLIProviderEnv_SetsISSandbox(t *testing.T) {
	env := resolveCLIProviderEnv(agent.Config{CLIProvider: "cursor-agent", CLIModel: "sonnet"})
	if env["IS_SANDBOX"] != "1" {
		t.Errorf("resolveCLIProviderEnv IS_SANDBOX = %q, want \"1\"", env["IS_SANDBOX"])
	}
	if env["GOOSE_PROVIDER"] != "cursor-agent" {
		t.Errorf("resolveCLIProviderEnv GOOSE_PROVIDER = %q, want cursor-agent", env["GOOSE_PROVIDER"])
	}
	if env["GOOSE_MODEL"] != "sonnet" {
		t.Errorf("resolveCLIProviderEnv GOOSE_MODEL = %q, want sonnet", env["GOOSE_MODEL"])
	}
	if env["GOOSE_MODE"] != "auto" {
		t.Errorf("resolveCLIProviderEnv GOOSE_MODE = %q, want auto", env["GOOSE_MODE"])
	}
}

// TestResolveCLIProviderEnv_ClaudeCodeAndCodexUseACPProviders is a
// regression test for a live incident: a Interstorm PRO conversation using the
// claude-code cli_provider lost all memory of prior turns on every new
// message, and separately never surfaced any tool_call/tool_call_update
// events even on turns where the agent's own reply made clear it had used
// tools — both traced directly to Goose 1.46.0's own source for the raw
// claude-code/codex providers (see gooseCLIProviderID's own doc comment for
// the full trace and citations) and fixed by aliasing onto their real ACP
// implementations instead. cfg.CLIProvider itself — Interstorm PRO's own stable
// domain value, used elsewhere for auth-status checks and config sync —
// must NOT change; only the GOOSE_PROVIDER env value goes through the
// alias.
func TestResolveCLIProviderEnv_ClaudeCodeAndCodexUseACPProviders(t *testing.T) {
	cases := []struct {
		cliProvider  string
		wantProvider string
	}{
		{"claude-code", "claude-acp"},
		{"codex", "codex-acp"},
	}
	for _, c := range cases {
		env := resolveCLIProviderEnv(agent.Config{CLIProvider: c.cliProvider, CLIModel: "sonnet"})
		if env["GOOSE_PROVIDER"] != c.wantProvider {
			t.Errorf("resolveCLIProviderEnv(%q) GOOSE_PROVIDER = %q, want %q (goose's raw %s provider is deprecated, drops tool calls, and has no real session resume)",
				c.cliProvider, env["GOOSE_PROVIDER"], c.wantProvider, c.cliProvider)
		}
		if env["IS_SANDBOX"] != "1" {
			t.Errorf("resolveCLIProviderEnv(%q) IS_SANDBOX = %q, want \"1\"", c.cliProvider, env["IS_SANDBOX"])
		}
		if env["GOOSE_MODEL"] != "sonnet" {
			t.Errorf("resolveCLIProviderEnv(%q) GOOSE_MODEL = %q, want sonnet", c.cliProvider, env["GOOSE_MODEL"])
		}
	}
}

// TestResolveCLIProviderEnv_UnmappedProvidersPassThroughUnchanged guards
// against cursor-agent/gemini-cli silently picking up an ACP alias they
// don't have — Goose has no ACP equivalent for either (confirmed against
// https://goose-docs.ai/docs/guides/acp-providers's own provider list: only
// amp-acp/claude-acp/codex-acp/pi-acp exist). This is exactly the class of
// bug a mixed-up case order caused elsewhere in this codebase (agent-picker.
// tsx's useEnvironmentPicker briefly matched isChat before provider_cli, so
// a provider_cli conversation's resume lookup silently checked the wrong
// registry) — worth its own explicit guard here too.
func TestResolveCLIProviderEnv_UnmappedProvidersPassThroughUnchanged(t *testing.T) {
	for _, provider := range []string{"cursor-agent", "gemini-cli"} {
		env := resolveCLIProviderEnv(agent.Config{CLIProvider: provider})
		if env["GOOSE_PROVIDER"] != provider {
			t.Errorf("resolveCLIProviderEnv(%q) GOOSE_PROVIDER = %q, want unchanged %q — no ACP equivalent exists for this provider",
				provider, env["GOOSE_PROVIDER"], provider)
		}
	}
}

// TestResolveProviderEnvForBase_GoogleOnGatewayHostRoutesThroughOpenAI is the
// regression test for the live incident described on resolveProviderEnvForBase:
// an agent with llm_provider=google and a gateway llm_base_url used to get
// GOOSE_PROVIDER=google, whose native client ignores OPENAI_HOST and posts to
// generativelanguage.googleapis.com — answering 400 "API key not valid" for a
// key the gateway happily accepts. Verified against the hosted stand: the same
// key returns 200 from openrouter.interstorm.site and 400 from Google.
func TestResolveProviderEnvForBase_GoogleOnGatewayHostRoutesThroughOpenAI(t *testing.T) {
	provider, envVar := resolveProviderEnvForBase("google", "https://openrouter.interstorm.site/api/v1")
	if provider != "openai" || envVar != "OPENAI_API_KEY" {
		t.Errorf("got (%q, %q), want (openai, OPENAI_API_KEY) — a foreign base URL can only mean an OpenAI-compatible endpoint", provider, envVar)
	}
}

// TestResolveProviderEnvForBase_NativeHostKeepsNativeProvider guards the other
// half of the rule: a user who really does point a provider at its own API
// (or leaves llm_base_url empty) must keep Goose's native client, not get
// flattened into the openai fallback — the native clients are what carry each
// vendor's own auth/param handling.
func TestResolveProviderEnvForBase_NativeHostKeepsNativeProvider(t *testing.T) {
	cases := []struct {
		llmProvider  string
		baseURL      string
		wantProvider string
		wantEnvVar   string
	}{
		{"google", "https://generativelanguage.googleapis.com/v1beta", "google", "GOOGLE_API_KEY"},
		{"gemini", "", "google", "GOOGLE_API_KEY"},
		{"groq", "api.groq.com/openai/v1", "groq", "GROQ_API_KEY"},
		{"zai", "https://api.z.ai/api/paas/v4", "zai", "ZHIPU_API_KEY"},
		// Empty/unparseable base URL: nothing to contradict the native choice.
		{"mistral", "   ", "mistral", "MISTRAL_API_KEY"},
		{"mistral", "://", "mistral", "MISTRAL_API_KEY"},
	}
	for _, c := range cases {
		provider, envVar := resolveProviderEnvForBase(c.llmProvider, c.baseURL)
		if provider != c.wantProvider || envVar != c.wantEnvVar {
			t.Errorf("resolveProviderEnvForBase(%q, %q) = (%q, %q), want (%q, %q)",
				c.llmProvider, c.baseURL, provider, envVar, c.wantProvider, c.wantEnvVar)
		}
	}
}

// TestResolveProviderEnvForBase_AlreadyOpenAICompatibleIsUnchanged covers the
// providers that already resolve to a client with a real host override: the
// gateways aliased onto "openai" in gooseProviderID, openai/anthropic
// themselves, and an unknown provider's fallback. None of them may be
// re-routed, and anthropic in particular must keep ANTHROPIC_API_KEY rather
// than being pulled into the openai branch by a non-anthropic host.
func TestResolveProviderEnvForBase_AlreadyOpenAICompatibleIsUnchanged(t *testing.T) {
	cases := []struct {
		llmProvider  string
		wantProvider string
		wantEnvVar   string
	}{
		{"Interstorm", "openai", "OPENAI_API_KEY"},
		{"fluxionai", "openai", "OPENAI_API_KEY"},
		{"openai", "openai", "OPENAI_API_KEY"},
		{"anthropic", "anthropic", "ANTHROPIC_API_KEY"},
		{"some-custom-litellm-provider", "openai", "OPENAI_API_KEY"},
	}
	for _, c := range cases {
		provider, envVar := resolveProviderEnvForBase(c.llmProvider, "https://gw.example/v1")
		if provider != c.wantProvider || envVar != c.wantEnvVar {
			t.Errorf("resolveProviderEnvForBase(%q, gateway) = (%q, %q), want (%q, %q)",
				c.llmProvider, provider, envVar, c.wantProvider, c.wantEnvVar)
		}
	}
}

func TestProviderBaseURLHostname(t *testing.T) {
	cases := map[string]string{
		"https://API.InterStorm.site/api/v1": "api.interstorm.site",
		"http://gw.example:8080/v1":          "gw.example",
		"api.deepseek.com":                   "api.deepseek.com",
		"":                                   "",
		"   ":                                "",
		"not a url \x7f":                     "",
		"https://[::1]:9443/v1":              "::1",
	}
	for input, want := range cases {
		if got := providerBaseURLHostname(input); got != want {
			t.Errorf("providerBaseURLHostname(%q) = %q, want %q", input, got, want)
		}
	}
}

// TestProviderNativeHostMatchesCatalog keeps providerNativeHost honest against
// the model catalog the UI's provider dropdown actually offers: the table
// claims "this is vendor X's own API host", and data/llm_models.json's own
// base_url for the same key is the authoritative statement of that. A host
// entered wrong here silently switches a legitimate native configuration onto
// the openai fallback, while a catalog host that appeared after the table was
// written silently keeps the native client and drops the user's base URL on
// the floor — the exact bug class this table exists to prevent. Same
// read-the-real-file approach as TestSandboxPythonLibrariesMatchRequirements.
func TestProviderNativeHostMatchesCatalog(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "data", "llm_models.json"))
	if err != nil {
		t.Fatalf("read data/llm_models.json: %v", err)
	}
	var catalog map[string]struct {
		BaseURL string `json:"base_url"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatalf("parse data/llm_models.json: %v", err)
	}

	for key, entry := range catalog {
		if entry.BaseURL == "" {
			continue
		}
		host := providerBaseURLHostname(entry.BaseURL)
		if native, ok := providerNativeHost[strings.ToLower(key)]; ok {
			if native != host {
				t.Errorf("providerNativeHost[%q] = %q but data/llm_models.json's base_url for it is on %q", key, native, host)
			}
			continue
		}
		// Not in the table: only legitimate when Goose has no native client
		// needing a host guess for it — i.e. resolveProviderEnvForBase already
		// returns early for it.
		gooseProvider, _ := resolveProviderEnv(key)
		if gooseProvider != "openai" && gooseProvider != "anthropic" {
			t.Errorf("catalog provider %q resolves to Goose's native %q but has no providerNativeHost entry — its base_url would be silently ignored; add it (or alias the provider to openai in gooseProviderID)", key, gooseProvider)
		}
	}

	// Conversely, every table key must be reachable, so a renamed catalog key
	// doesn't leave a dead entry behind claiming a host nobody uses.
	var catalogKeys []string
	for key := range catalog {
		catalogKeys = append(catalogKeys, strings.ToLower(key))
	}
	for key, host := range providerNativeHost {
		if slices.Contains(catalogKeys, key) {
			continue
		}
		// "google" is Interstorm PRO's accepted second spelling of the
		// catalog's "gemini" (see gooseProviderID), and "cohere" is kept ahead
		// of its catalog re-add. Anything else is stale.
		if key != "google" && key != "cohere" {
			t.Errorf("providerNativeHost has %q -> %q, which data/llm_models.json no longer offers — drop it", key, host)
		}
	}
}
