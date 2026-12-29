package executor

import (
	"testing"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/secret"
)

// buildEnvForTest runs buildAgentContainerEnv for an llm-typed agent with a
// throwaway key, which is all the base-URL branch below needs.
func buildEnvForTest(t *testing.T, provider, baseURL string) map[string]string {
	t.Helper()
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sec, err := enc.Encrypt("sk-test")
	if err != nil {
		t.Fatal(err)
	}
	e := &Executor{encryptor: enc}
	env, err := e.buildAgentContainerEnv(agent.Config{
		AgentType:       agent.AgentTypeLLM,
		LLMProvider:     provider,
		LLMModel:        "m",
		LLMAPIKeySecret: sec,
		LLMBaseURL:      baseURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestBuildAgentContainerEnv_AnthropicBaseURLUsesAnthropicHost(t *testing.T) {
	env := buildEnvForTest(t, "anthropic", "http://gw.example")
	if env["ANTHROPIC_HOST"] != "http://gw.example" {
		t.Errorf("ANTHROPIC_HOST = %q, want the base url", env["ANTHROPIC_HOST"])
	}
	if _, ok := env["OPENAI_HOST"]; ok {
		t.Errorf("OPENAI_HOST should be unset for anthropic")
	}
	// And handed over exactly as typed: dropping a trailing /v1 is the quirk
	// Goose's *openai* client has (see gooseOpenAIHost), not this provider's.
	env = buildEnvForTest(t, "anthropic", "http://gw.example/v1")
	if env["ANTHROPIC_HOST"] != "http://gw.example/v1" {
		t.Errorf("ANTHROPIC_HOST = %q, want the base url as the agent row stores it", env["ANTHROPIC_HOST"])
	}
}

func TestBuildAgentContainerEnv_AnthropicWithoutBaseURLKeepsDefault(t *testing.T) {
	env := buildEnvForTest(t, "anthropic", "")
	if _, ok := env["ANTHROPIC_HOST"]; ok {
		t.Errorf("ANTHROPIC_HOST should be unset")
	}
}

func TestBuildAgentContainerEnv_OpenAIBaseURLStillUsesOpenAIHost(t *testing.T) {
	env := buildEnvForTest(t, "openai", "http://gw.example")
	if env["OPENAI_HOST"] != "http://gw.example" {
		t.Errorf("OPENAI_HOST = %q", env["OPENAI_HOST"])
	}
}

// The anthropic branch must not swallow Interstorm PRO's own /v1 normalization:
// gooseOpenAIHost exists because the catalog and the direct-chat API store
// OpenAI-compatible bases with /v1 already appended, while Goose's openai
// provider adds it again.
func TestBuildAgentContainerEnv_OpenAIBaseURLKeepsVersionSuffixStripped(t *testing.T) {
	env := buildEnvForTest(t, "openai", "http://gw.example/v1")
	if env["OPENAI_HOST"] != "http://gw.example" {
		t.Errorf("OPENAI_HOST = %q, want the /v1 suffix stripped", env["OPENAI_HOST"])
	}
	if _, ok := env["ANTHROPIC_HOST"]; ok {
		t.Errorf("ANTHROPIC_HOST = %q, want it unset for openai", env["ANTHROPIC_HOST"])
	}
}

// A named provider whose Goose-native client has no host override (zai,
// minimax, google, ...) only keeps that client when the base URL actually
// points at the vendor's own API. Pointing it anywhere else means the user
// configured an OpenAI-compatible gateway, so the resolved provider switches
// to "openai" and the base URL lands in the one variable Goose reads there —
// otherwise OPENAI_HOST is written and silently ignored, which is exactly how
// a gateway key ended up being sent to Google (see resolveProviderEnvForBase).
func TestBuildAgentContainerEnv_OtherNamedProviderOnForeignHostSwitchesToOpenAI(t *testing.T) {
	env := buildEnvForTest(t, "zai", "http://gw.example/v1")
	if env["GOOSE_PROVIDER"] != "openai" {
		t.Errorf("GOOSE_PROVIDER = %q, want openai", env["GOOSE_PROVIDER"])
	}
	if env["OPENAI_HOST"] != "http://gw.example" {
		t.Errorf("OPENAI_HOST = %q, want the /v1 suffix stripped for the switched-over key", env["OPENAI_HOST"])
	}
	if _, ok := env["ZHIPU_API_KEY"]; ok {
		t.Errorf("ZHIPU_API_KEY = %q, want the vendor's own key var dropped along with its provider", env["ZHIPU_API_KEY"])
	}
	if env["OPENAI_API_KEY"] == "" {
		t.Error("OPENAI_API_KEY is empty, want the agent's key under the provider actually used")
	}
	if _, ok := env["ANTHROPIC_HOST"]; ok {
		t.Errorf("ANTHROPIC_HOST = %q, want it unset for zai", env["ANTHROPIC_HOST"])
	}
}

// ...and the same provider pointed at api.z.ai must NOT be switched over:
// Goose's native zai client is what speaks that API's dialect.
func TestBuildAgentContainerEnv_OtherNamedProviderOnNativeHostKeepsProvider(t *testing.T) {
	env := buildEnvForTest(t, "zai", "https://api.z.ai/api/paas/v4")
	if env["GOOSE_PROVIDER"] != "zai" {
		t.Errorf("GOOSE_PROVIDER = %q, want zai", env["GOOSE_PROVIDER"])
	}
	if env["ZHIPU_API_KEY"] == "" {
		t.Error("ZHIPU_API_KEY is empty, want the agent's key under the native provider's var")
	}
	// Goose has no host override for its native zai client, so OPENAI_HOST is
	// written but ignored — pre-existing behavior, harmless once the provider
	// is genuinely the vendor's own, and narrower than teaching the env
	// builder to drop a user's base URL.
	if env["OPENAI_HOST"] != "https://api.z.ai/api/paas/v4" {
		t.Errorf("OPENAI_HOST = %q, want the base url unchanged", env["OPENAI_HOST"])
	}
}

// The incident itself, end to end through the env builder: llm_provider=google
// with a gateway base URL.
func TestBuildAgentContainerEnv_GoogleOnGatewayHost(t *testing.T) {
	env := buildEnvForTest(t, "google", "https://openrouter.interstorm.site/api/v1")
	if env["GOOSE_PROVIDER"] != "openai" {
		t.Errorf("GOOSE_PROVIDER = %q, want openai — goose's google client ignores OPENAI_HOST and posts to generativelanguage.googleapis.com", env["GOOSE_PROVIDER"])
	}
	if env["OPENAI_HOST"] != "https://openrouter.interstorm.site/api" {
		t.Errorf("OPENAI_HOST = %q", env["OPENAI_HOST"])
	}
	if _, ok := env["GOOGLE_API_KEY"]; ok {
		t.Errorf("GOOGLE_API_KEY = %q, want it unset", env["GOOGLE_API_KEY"])
	}
}
