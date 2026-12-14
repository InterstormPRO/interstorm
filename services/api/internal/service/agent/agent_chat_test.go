package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
)

// chatAgentInput is a valid chat-agent create request; individual tests
// override the one field they care about.
func chatAgentInput(roleID uuid.UUID) agentdom.CreateAgentInput {
	return agentdom.CreateAgentInput{
		Name:         "Quick Chat",
		Handle:       "quick-chat",
		AgentType:    agentdom.AgentTypeChat,
		LLMProvider:  "openai",
		LLMModel:     "gpt-4.1-mini",
		LLMAPIKey:    "sk-test",
		LLMBaseURL:   "https://api.openai.com/v1",
		SystemPrompt: "You are a helpful assistant.",
		RoleIDs:      []uuid.UUID{roleID},
	}
}

func chatAgentRepo(created **agentdom.Agent) *mockAgentRepo {
	return &mockAgentRepo{
		findAgentByHandle: func(context.Context, uuid.UUID, string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		createAgentWithMembership: func(_ context.Context, a *agentdom.Agent, _ uuid.UUID, _ uuid.UUID, _ uuid.UUID) error {
			*created = a
			return nil
		},
	}
}

func TestCreateAgent_ChatTypeSucceeds(t *testing.T) {
	projectID, roleID := uuid.New(), uuid.New()
	var created *agentdom.Agent
	svc := New(chatAgentRepo(&created), projectRepoWithRole(projectID), nil, &mockPluginRepo{})

	got, err := svc.CreateAgent(context.Background(), projectID, chatAgentInput(roleID))

	assert.NoError(t, err)
	assert.Equal(t, agentdom.AgentTypeChat, got.AgentType)
	assert.Equal(t, "openai", got.LLMProvider)
	assert.Equal(t, "gpt-4.1-mini", got.LLMModel)
	assert.Equal(t, "https://api.openai.com/v1", got.LLMBaseURL)
	assert.Equal(t, "sk-test", got.LLMAPIKeySecret)
	assert.Equal(t, "You are a helpful assistant.", got.SystemPrompt)
	// No sandbox shape at all.
	assert.Nil(t, got.DefaultEnvironmentID)
	assert.False(t, got.DockerEnabled)
	assert.Empty(t, got.GitCommitterName)
	assert.Empty(t, got.GitCommitterEmail)
	assert.NotNil(t, created)
}

func TestCreateAgent_ChatTypeRequiresCompleteLLMConfig(t *testing.T) {
	cases := map[string]func(*agentdom.CreateAgentInput){
		"provider": func(in *agentdom.CreateAgentInput) { in.LLMProvider = " " },
		"model":    func(in *agentdom.CreateAgentInput) { in.LLMModel = "" },
		"api key":  func(in *agentdom.CreateAgentInput) { in.LLMAPIKey = "" },
		"base url": func(in *agentdom.CreateAgentInput) { in.LLMBaseURL = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			projectID, roleID := uuid.New(), uuid.New()
			repo := &mockAgentRepo{
				findAgentByHandle: func(context.Context, uuid.UUID, string) (*agentdom.Agent, error) {
					return nil, agentdom.ErrAgentNotFound
				},
				createAgentWithMembership: func(context.Context, *agentdom.Agent, uuid.UUID, uuid.UUID, uuid.UUID) error {
					t.Fatal("an under-configured chat agent must not be created")
					return nil
				},
			}
			svc := New(repo, projectRepoWithRole(projectID), nil, &mockPluginRepo{})
			in := chatAgentInput(roleID)
			mutate(&in)

			_, err := svc.CreateAgent(context.Background(), projectID, in)

			assert.ErrorIs(t, err, agentdom.ErrChatAgentLLMRequired)
		})
	}
}

func TestCreateAgent_ChatTypeRejectsSandboxAndCLIShape(t *testing.T) {
	envID := uuid.New()
	cases := map[string]struct {
		mutate func(*agentdom.CreateAgentInput)
		field  string
	}{
		"acp provider": {
			mutate: func(in *agentdom.CreateAgentInput) { in.ACPProvider = "claude-code" },
			field:  "acp_provider",
		},
		"cli provider": {
			mutate: func(in *agentdom.CreateAgentInput) { in.CLIProvider = "codex" },
			field:  "cli_provider",
		},
		"docker": {
			mutate: func(in *agentdom.CreateAgentInput) { in.DockerEnabled = true },
			field:  "docker_enabled",
		},
		"environment": {
			mutate: func(in *agentdom.CreateAgentInput) { in.DefaultEnvironmentID = &envID },
			field:  "default_environment_id",
		},
		"git committer": {
			mutate: func(in *agentdom.CreateAgentInput) { in.GitCommitterName = "interstorm-agent" },
			field:  "git_committer_name",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			projectID, roleID := uuid.New(), uuid.New()
			repo := &mockAgentRepo{
				findAgentByHandle: func(context.Context, uuid.UUID, string) (*agentdom.Agent, error) {
					return nil, agentdom.ErrAgentNotFound
				},
				createAgentWithMembership: func(context.Context, *agentdom.Agent, uuid.UUID, uuid.UUID, uuid.UUID) error {
					t.Fatal("a chat agent with sandbox/CLI shape must not be created")
					return nil
				},
			}
			svc := New(repo, projectRepoWithRole(projectID), nil, &mockPluginRepo{})
			in := chatAgentInput(roleID)
			tc.mutate(&in)

			_, err := svc.CreateAgent(context.Background(), projectID, in)

			var ferr *agentdom.FieldNotSupportedError
			if assert.ErrorAs(t, err, &ferr) {
				assert.Contains(t, ferr.Fields, tc.field)
			}
		})
	}
}

func TestCreateGlobalAgent_ChatTypeSucceeds(t *testing.T) {
	var created *agentdom.Agent
	repo := &mockAgentRepo{
		findGlobalAgentByHandle: func(context.Context, string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		createGlobalAgent: func(_ context.Context, a *agentdom.Agent) error {
			created = a
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	got, err := svc.CreateGlobalAgent(context.Background(), agentdom.CreateGlobalAgentInput{
		Name:        "Workspace Chat",
		Handle:      "workspace-chat",
		AgentType:   agentdom.AgentTypeChat,
		LLMProvider: "anthropic",
		LLMModel:    "claude-sonnet-4-5",
		LLMAPIKey:   "sk-ant-test",
		LLMBaseURL:  "https://api.anthropic.com",
	})

	assert.NoError(t, err)
	assert.Equal(t, agentdom.AgentTypeChat, got.AgentType)
	assert.Equal(t, agentdom.AgentScopeGlobal, got.AgentScope)
	assert.Empty(t, got.GitCommitterName)
	assert.NotNil(t, created)
}

func TestCreateGlobalAgent_ChatTypeRequiresBaseURL(t *testing.T) {
	repo := &mockAgentRepo{
		findGlobalAgentByHandle: func(context.Context, string) (*agentdom.Agent, error) {
			return nil, agentdom.ErrAgentNotFound
		},
		createGlobalAgent: func(context.Context, *agentdom.Agent) error {
			t.Fatal("an under-configured chat agent must not be created")
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.CreateGlobalAgent(context.Background(), agentdom.CreateGlobalAgentInput{
		Name: "Workspace Chat", Handle: "workspace-chat",
		AgentType:   agentdom.AgentTypeChat,
		LLMProvider: "anthropic", LLMModel: "claude-sonnet-4-5",
		LLMAPIKey: "sk-ant-test",
	})

	assert.ErrorIs(t, err, agentdom.ErrChatAgentLLMRequired)
}

func TestUpdateAgent_ChatTypeAllowsSystemPromptAndLLMFields(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	agentType := agentdom.AgentTypeChat
	prompt := "New persona"
	model := "gpt-4.1"
	var updated *agentdom.Agent
	repo := &mockAgentRepo{
		findVisibleAgentInProject: func(context.Context, uuid.UUID, uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID: agentID, ProjectID: projectID, AgentType: agentType,
				LLMProvider: "openai", LLMModel: "gpt-4.1-mini", LLMBaseURL: "https://api.openai.com/v1",
				LLMAPIKeySecret: "sk-test",
			}, nil
		},
		updateAgent: func(_ context.Context, a *agentdom.Agent) error {
			updated = a
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	got, err := svc.UpdateAgent(context.Background(), projectID, agentID, agentdom.UpdateAgentInput{
		SystemPrompt: &prompt,
		LLMModel:     &model,
	})

	assert.NoError(t, err)
	assert.Equal(t, prompt, got.SystemPrompt)
	assert.Equal(t, model, got.LLMModel)
	assert.Equal(t, "openai", got.LLMProvider)
	assert.NotNil(t, updated)
}

func TestUpdateAgent_ChatTypeRejectsSandboxShape(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	envID := uuid.New()
	docker := true
	repo := &mockAgentRepo{
		findVisibleAgentInProject: func(context.Context, uuid.UUID, uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID: agentID, ProjectID: projectID, AgentType: agentdom.AgentTypeChat,
				LLMProvider: "openai", LLMModel: "gpt-4.1-mini", LLMBaseURL: "https://api.openai.com/v1",
				LLMAPIKeySecret: "sk-test",
			}, nil
		},
		updateAgent: func(context.Context, *agentdom.Agent) error {
			t.Fatal("a chat agent update with sandbox shape must not be stored")
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.UpdateAgent(context.Background(), projectID, agentID, agentdom.UpdateAgentInput{
		DockerEnabled:        &docker,
		DefaultEnvironmentID: &envID,
	})

	var ferr *agentdom.FieldNotSupportedError
	if assert.ErrorAs(t, err, &ferr) {
		assert.Contains(t, ferr.Fields, "docker_enabled")
		assert.Contains(t, ferr.Fields, "default_environment_id")
	}
}

func TestUpdateAgent_ChatTypeCannotBlankBaseURL(t *testing.T) {
	projectID, agentID := uuid.New(), uuid.New()
	empty := ""
	repo := &mockAgentRepo{
		findVisibleAgentInProject: func(context.Context, uuid.UUID, uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{
				ID: agentID, ProjectID: projectID, AgentType: agentdom.AgentTypeChat,
				LLMProvider: "openai", LLMModel: "gpt-4.1-mini", LLMBaseURL: "https://api.openai.com/v1",
				LLMAPIKeySecret: "sk-test",
			}, nil
		},
		updateAgent: func(context.Context, *agentdom.Agent) error {
			t.Fatal("a chat agent must not be left without a base url")
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.UpdateAgent(context.Background(), projectID, agentID, agentdom.UpdateAgentInput{
		LLMBaseURL: &empty,
	})

	assert.ErrorIs(t, err, agentdom.ErrChatAgentLLMRequired)
}
