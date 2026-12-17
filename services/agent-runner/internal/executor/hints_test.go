package executor

import (
	"archive/tar"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

func TestBuildGooseHints_SystemPromptOnlyWhenInterstormAbsent(t *testing.T) {
	cfg := agent.Config{SystemPrompt: "Skip skill-routing analysis and go straight to interstorm-do."}
	fileSkills := []agent.Skill{{SkillName: "interstorm-do", SkillContent: "---\nname: interstorm-do\n---\nDo the work."}}

	got := buildGooseHints(cfg, fileSkills, nil, nil)

	if !strings.Contains(got, cfg.SystemPrompt) {
		t.Errorf("hints missing system prompt:\n%s", got)
	}
	if strings.Contains(got, "load_skill") {
		t.Errorf("hints should not mention load_skill(interstorm) when interstorm isn't among fileSkills:\n%s", got)
	}
}

func TestBuildGooseHints_AddsBootstrapWhenInterstormPresent(t *testing.T) {
	cfg := agent.Config{SystemPrompt: "You are a test agent."}
	fileSkills := []agent.Skill{
		{SkillName: "interstorm", SkillContent: "---\nname: interstorm\n---\nAlways applies."},
		{SkillName: "interstorm-do", SkillContent: "---\nname: interstorm-do\n---\nDo the work."},
	}

	got := buildGooseHints(cfg, fileSkills, nil, nil)

	if !strings.Contains(got, cfg.SystemPrompt) {
		t.Errorf("hints missing system prompt:\n%s", got)
	}
	if !strings.Contains(got, bootstrapInstruction) {
		t.Errorf("hints missing the interstorm bootstrap instruction:\n%s", got)
	}
	if strings.Index(got, cfg.SystemPrompt) > strings.Index(got, bootstrapInstruction) {
		t.Errorf("system prompt should come before the bootstrap instruction:\n%s", got)
	}
}

// The libraries block describes the image rather than the turn, and the web
// block describes the platform's tools rather than the turn, so both are
// present even when there is no persona and no bundled skill to point at — the
// only two things .goosehints always says.
func TestBuildGooseHints_ReferenceBlocksOnlyWhenNoSystemPromptAndNoInterstorm(t *testing.T) {
	got := buildGooseHints(agent.Config{}, nil, nil, nil)
	if want := webToolsInstruction + "\n\n" + sandboxLibrariesInstruction(); got != want {
		t.Errorf("got %q, want exactly the web block then the libraries block", got)
	}
}

// The web tools exist for a sandbox turn too, and an agent that does not know
// it has them reaches for curl: no rate limit, no cache, nothing to cite.
func TestBuildGooseHints_AlwaysMentionsWebTools(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    agent.Config
		skills []agent.Skill
	}{
		{name: "nothing but the image"},
		{name: "with a persona", cfg: agent.Config{SystemPrompt: "You are a test agent."}},
		{
			name:   "with the interstorm skill",
			skills: []agent.Skill{{SkillName: "interstorm", SkillContent: "---\nname: interstorm\n---\nAlways applies."}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildGooseHints(tc.cfg, tc.skills, nil, nil)
			for _, want := range []string{"web_search", "web_fetch", "rather than `curl`"} {
				if !strings.Contains(got, want) {
					t.Errorf("hints missing %q:\n%s", want, got)
				}
			}
			if strings.Index(got, webToolsInstruction) > strings.Index(got, sandboxLibrariesInstruction()) {
				t.Errorf("the libraries block stays last:\n%s", got)
			}
		})
	}
}

func TestBuildGooseHints_BootstrapBeforeLibrariesWhenNoSystemPrompt(t *testing.T) {
	fileSkills := []agent.Skill{{SkillName: "interstorm", SkillContent: "---\nname: interstorm\n---\nAlways applies."}}

	got := buildGooseHints(agent.Config{}, fileSkills, nil, nil)

	want := bootstrapInstruction + "\n\n" + webToolsInstruction + "\n\n" + sandboxLibrariesInstruction()
	if got != want {
		t.Errorf("got %q, want exactly the bootstrap instruction, the web block, then the libraries block", got)
	}
}

// A Code Interpreter turn gets the self-verify pointer on top of interstorm's, and
// only while the skill is actually present — handler.Handle drops it for
// every non-escalated turn and for a chat agent that turned the switch off.
func TestBuildGooseHints_AddsSelfVerifyPointerWhenSkillPresent(t *testing.T) {
	skills := []agent.Skill{
		{SkillName: "interstorm", SkillContent: "---\nname: interstorm\n---\nAlways applies."},
		{SkillName: selfVerifySkillName, SkillContent: "---\nname: self-verify\n---\nCheck it."},
	}

	got := buildGooseHints(agent.Config{SystemPrompt: "You are a test agent."}, skills, nil, nil)

	if !strings.Contains(got, selfVerifyInstruction) {
		t.Errorf("hints missing the self-verify pointer:\n%s", got)
	}
	if !strings.Contains(got, bootstrapInstruction) {
		t.Errorf("self-verify must not displace the interstorm bootstrap instruction:\n%s", got)
	}
	if strings.Index(got, bootstrapInstruction) > strings.Index(got, selfVerifyInstruction) {
		t.Errorf("interstorm's bootstrap should come before self-verify's pointer:\n%s", got)
	}
	if strings.Index(got, selfVerifyInstruction) > strings.Index(got, sandboxLibrariesInstruction()) {
		t.Errorf("the libraries block is reference material and must come last:\n%s", got)
	}
}

func TestBuildGooseHints_NoSelfVerifyPointerWithoutSkill(t *testing.T) {
	skills := []agent.Skill{{SkillName: "interstorm", SkillContent: "---\nname: interstorm\n---\nAlways applies."}}

	got := buildGooseHints(agent.Config{}, skills, nil, nil)

	if strings.Contains(got, selfVerifyInstruction) {
		t.Errorf("hints should not point at self-verify when it isn't among fileSkills:\n%s", got)
	}
}

// TestSandboxPythonLibrariesMatchRequirements keeps the advertised import
// names and the image's actual pins from drifting apart: a library added to
// services/agent-server/requirements.txt without being advertised here would
// leave the agent installing something the image already has, and one
// advertised but not installed would send it down a dead end mid-answer.
//
// Reads the file from the monorepo rather than a copy, the same way
// providercli_test.go reads data/llm_models.json — the runner and the image
// are one release, so a mismatch should fail a test, not a conversation.
func TestSandboxPythonLibrariesMatchRequirements(t *testing.T) {
	raw, err := os.ReadFile("../../../agent-server/requirements.txt")
	if err != nil {
		t.Fatalf("read requirements.txt: %v", err)
	}

	var pinned []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		dist, version, ok := strings.Cut(line, "==")
		if !ok || dist == "" || version == "" {
			t.Fatalf("requirements.txt line %q is not an exact pin", line)
		}
		importName, ok := requirementsImportNames[dist]
		if !ok {
			t.Fatalf("requirements.txt pins %q, which has no import name in requirementsImportNames — add it here and to sandboxPythonLibraries", dist)
		}
		pinned = append(pinned, importName)
	}

	if len(pinned) == 0 {
		t.Fatal("requirements.txt pins nothing")
	}
	for _, want := range pinned {
		if !slices.Contains(sandboxPythonLibraries, want) {
			t.Errorf("requirements.txt installs %q but sandboxPythonLibraries doesn't advertise it", want)
		}
	}
	for _, got := range sandboxPythonLibraries {
		if !slices.Contains(pinned, got) {
			t.Errorf("sandboxPythonLibraries advertises %q but requirements.txt doesn't install it", got)
		}
	}
}

func TestSandboxLibrariesInstructionListsEveryLibrary(t *testing.T) {
	got := sandboxLibrariesInstruction()
	for _, name := range sandboxPythonLibraries {
		if !strings.Contains(got, name) {
			t.Errorf("libraries block doesn't mention %q:\n%s", name, got)
		}
	}
}

// requirementsImportNames maps every pin in
// services/agent-server/requirements.txt to the token it's imported by —
// kept next to the test rather than derived from the distribution name, since
// the seven that differ are exactly the seven worth stating explicitly.
var requirementsImportNames = map[string]string{
	"matplotlib":     "matplotlib",
	"numpy":          "numpy",
	"pandas":         "pandas",
	"openpyxl":       "openpyxl",
	"python-docx":    "docx",
	"python-pptx":    "pptx",
	"pdfminer.six":   "pdfminer",
	"reportlab":      "reportlab",
	"Pillow":         "PIL",
	"requests":       "requests",
	"beautifulsoup4": "bs4",
	"tabulate":       "tabulate",
	"PyYAML":         "yaml",
	"Jinja2":         "jinja2",
}

func TestBuildHintsTar_EmptyContentReturnsNilBuffer(t *testing.T) {
	buf, err := buildHintsTar("")
	if err != nil {
		t.Fatalf("buildHintsTar(\"\"): %v", err)
	}
	if buf != nil {
		t.Errorf("expected a nil buffer for empty content, got %v", buf)
	}
}

func TestBuildHintsTar_WritesDotGoosehintsAtRoot(t *testing.T) {
	buf, err := buildHintsTar("be helpful")
	if err != nil {
		t.Fatalf("buildHintsTar: %v", err)
	}
	if buf == nil {
		t.Fatal("expected a non-nil buffer")
	}

	got := map[string]string{}
	tr := tar.NewReader(buf)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read: %v", err)
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar entry %s: %v", hdr.Name, err)
		}
		got[hdr.Name] = string(content)
	}

	if len(got) != 1 {
		t.Fatalf("tar entries = %v, want exactly [.goosehints]", mapKeys(got))
	}
	if got[".goosehints"] != "be helpful" {
		t.Errorf(".goosehints content = %q, want %q", got[".goosehints"], "be helpful")
	}
}
