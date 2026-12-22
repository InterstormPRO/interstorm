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

// The switch keys on the resolved Goose provider, not on llm_provider's name,
// so a named provider outside the two Goose reads a host override for (zai,
// minimax, google, ...) keeps the pre-existing behavior: OPENAI_HOST only,
// passed through unchanged.
func TestBuildAgentContainerEnv_OtherNamedProviderKeepsOpenAIHost(t *testing.T) {
	env := buildEnvForTest(t, "zai", "http://gw.example/v1")
	if env["OPENAI_HOST"] != "http://gw.example/v1" {
		t.Errorf("OPENAI_HOST = %q, want the base url unchanged", env["OPENAI_HOST"])
	}
	if _, ok := env["ANTHROPIC_HOST"]; ok {
		t.Errorf("ANTHROPIC_HOST = %q, want it unset for zai", env["ANTHROPIC_HOST"])
	}
	if env["GOOSE_PROVIDER"] != "zai" {
		t.Errorf("GOOSE_PROVIDER = %q, want zai", env["GOOSE_PROVIDER"])
	}
}
