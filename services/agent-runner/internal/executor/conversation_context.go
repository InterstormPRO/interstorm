// conversation_context.go delivers the chat transcript a Code Interpreter
// conversation accumulated before its first sandboxed turn.
//
// A chat-type conversation keeps no sandbox of its own: every turn rebuilds
// its context from agent_conversation_events (see internal/chatloop's
// package doc comment). The moment the composer's Code Interpreter toggle
// sends a turn through the chat agent's llm-type twin instead, the sandbox
// starts with goose's own empty session — nothing of what the user and the
// chat agent already said exists inside the container. handler.Handle
// therefore renders the dialogue so far into agent.Trigger.ConversationContext
// on that first escalated turn, and coldStart writes it to the sandbox's
// working directory as a real file here. A pointer in the first prompt
// (buildInitialMessage) tells the model to read it before answering.
//
// A file, not another .goosehints section: .goosehints is rendered into the
// system-role message of *every* turn (see hints.go), which would keep
// resending a transcript that is frozen at escalation time, while later
// replies keep arriving as ordinary user messages in the same session. The
// file is written once per sandbox — the same lifecycle goose's own session
// has, so the two stay consistent: a resumed sandbox already contains both.
package executor

import (
	"archive/tar"
	"bytes"
	"fmt"
)

// conversationContextFile is where the pre-escalation transcript lands,
// relative to the sandbox working directory — the directory goose's session
// treats as its cwd (sandboxWorkdir). It is deliberately a plain, predictable
// name: buildInitialMessage points at it literally.
const conversationContextFile = "conversation-context.md"

// buildConversationContextTar renders content as a single-file tar archive
// containing just conversationContextFile. Returns a nil buffer for empty
// content so the caller can skip the CopyToContainer call entirely, the
// same convention buildHintsTar and buildSkillsTar use.
func buildConversationContextTar(content string) (*bytes.Buffer, error) {
	if content == "" {
		return nil, nil
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name: conversationContextFile,
		Mode: 0o644,
		Size: int64(len(content)),
	}); err != nil {
		return nil, fmt.Errorf("executor: write conversation context tar: %w", err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		return nil, fmt.Errorf("executor: write conversation context tar: %w", err)
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("executor: close conversation context tar: %w", err)
	}
	return &buf, nil
}
