// hints.go delivers this conversation's operator-level, must-not-be-
// forgotten instructions — the agent's own system prompt, plus mandatory
// pointers that guarantee the `interstorm` meta-skill gets loaded first and, in a
// Code Interpreter sandbox, that `self-verify` gets loaded before the answer
// — via a .goosehints file written into the sandbox, instead of folding any
// of it into buildInitialMessage's one-time first-turn message the way an
// earlier version of this code did.
//
// This is NOT GOOSE_MOIM_MESSAGE_TEXT. An earlier version of this file set
// that env var instead, on the strength of Goose's own documentation (which
// describes it as injected "into every turn" and "more effective than
// system prompt instructions for critical guardrails") and a literal
// `moim_system_prompt_block` Jinja variable found by grepping the pinned
// goose binary's compiled-in strings. Both of those turned out to be true
// but *irrelevant*: a live e2e probe driving a real `goose serve` container
// against a scripted fake LLM (test/e2e's
// TestExecutorRun_SystemPromptDeliveredViaGooseHints, and the throwaway
// investigation that preceded it) showed a unique marker set via
// GOOSE_MOIM_MESSAGE_TEXT reaching neither the system-role message nor the
// user-role message — not on the first turn, not on any turn. Whatever
// gates that Jinja variable being defined, it isn't satisfied by this
// service's ACP transport, and nothing in the docs or the binary's strings
// said so.
//
// .goosehints, by contrast, was directly observed doing exactly what
// https://goose-docs.ai/docs/guides/context-engineering/using-goosehints/
// describes: content dropped in the sandbox's cwd as a plain file shows up
// verbatim in the real system-role message goose sends the model, under a
// "# Additional Instructions" / "### Project Hints" section its own
// default system.md template renders unconditionally — confirmed against
// the same pinned image this service actually runs, not just against
// documentation. Moral, twice-earned in this file's history: verify
// empirically against the pinned binary before trusting either the docs or
// what a binary's compiled-in strings merely suggest is possible.
package executor

import (
	"archive/tar"
	"bytes"
	"fmt"
	"strings"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

// interstormSkillName is the bundled routing meta-skill bootstrapInstruction
// exists to guarantee gets loaded — see its own doc comment.
const interstormSkillName = "interstorm"

// bootstrapInstruction is a short, mandatory pointer ensuring the `interstorm`
// meta-skill gets loaded before anything else. interstorm is delivered exactly
// like every other skill now — a real SKILL.md under the sandbox's
// .agents/skills/ dir, discoverable via Goose's own `load_skill` tool but
// not preloaded (see skills.go's package doc comment) — but its own
// content says it "always applies, regardless of how you were invoked" and
// is the very thing that decides which other skill to load next. Nothing
// else guarantees load_skill(interstorm) actually happens rather than being left
// to the same on-demand, model-judgement-gated mechanism every other skill
// relies on — an earlier version of this codebase handled that by folding
// interstorm's full content directly into the prompt unconditionally instead of
// treating it as discoverable at all (see git history), which worked but
// meant interstorm's content competed for the model's attention on equal footing
// with everything else in that one-time message, including — critically —
// the agent's own persona instructions when the two disagreed (see
// buildGooseHints's doc comment on why the persona has to win that). A
// short pointer in the real system prompt is enough; the routing table
// itself doesn't need to be unconditionally present, only reachable.
const bootstrapInstruction = "Before doing anything else in this conversation — before any other tool call, " +
	"before replying to the user — call `load_skill` with `interstorm` and follow its instructions. This is " +
	"mandatory for every conversation, regardless of how you were invoked or what the request looks like."

// selfVerifySkillName is the bundled skill (services/api's
// platform/bundledskills catalog) that turns "answer" into "answer, checked".
// Only ever present in fileSkills on a Code Interpreter turn whose chat agent
// allows it — handler.Handle drops it otherwise (see its own comment) — so
// the pointer below is conditional on presence, exactly like interstorm's.
const selfVerifySkillName = "self-verify"

// selfVerifyInstruction is the same short-pointer treatment for
// self-verify: the skill's content is discoverable like any other, but the
// ТЗ's whole point is that a sandboxed reply is checked *before* it is
// delivered, which can't be left to the model choosing to look for a skill it
// may not know exists. Stated in the system prompt rather than the first
// turn's user message so it applies to every turn of a kept-alive sandbox,
// not just the one that escalated.
const selfVerifyInstruction = "Before you deliver a final answer in this conversation, call `load_skill` with " +
	"`self-verify` and follow it: actually run the check with your tools, and state the outcome of that " +
	"check in the answer. This conversation runs in a sandbox precisely so the answer can be executed and " +
	"verified instead of guessed."

// artifactBuilderSkillName is the bundled skill (phase 4.8) for producing a
// deliverable file rather than prose. Unlike the two pointers above it is not
// an every-turn requirement - most turns have nothing to build - so its
// instruction is conditional on the request, not on the turn.
const artifactBuilderSkillName = "artifact-builder"

// artifactBuilderInstruction points a request whose best form is a file at
// the skill that knows how to build, verify and attach it. Stated in the
// system prompt for the same reason as self-verify's pointer: whether the
// model knows such a skill exists should not depend on it guessing to look.
const artifactBuilderInstruction = "When a request is best answered with a file - a report, a spreadsheet, a chart, " +
	"an HTML page, an export - call `load_skill` with `artifact-builder` before you start: state the numbered " +
	"plan in your reply, build the file in this working directory with the installed libraries, read it back " +
	"to check it, and leave it here so it is attached to the conversation. A Word/PDF document, xlsx/csv sheet " +
	"or pptx deck that needs no computation is faster through the `create_document`, `create_spreadsheet` and " +
	"`create_presentation` tools, which attach the file directly - use them alone for a simple deliverable and " +
	"together with the sandbox when the content has to be computed or drawn first."

// sandboxPythonLibraries are the import names of the Python packages the
// sandbox image preinstalls — the pins live in
// services/agent-server/requirements.txt and are installed at build time by
// that directory's Dockerfile, never by the agent at conversation time.
//
// Advertised in every conversation's .goosehints (see
// sandboxLibrariesInstruction) so the agent reaches for a library that is
// already there instead of spending a turn on pip — the ТЗ's «доступные
// библиотеки: …» line, which is also what keeps a sandboxed answer from
// stalling on an install that a recycled sandbox would silently drop
// anyway.
//
// Import names, not distribution names: seven of the fourteen pins are
// imported under a different token (python-docx→docx, python-pptx→pptx,
// beautifulsoup4→bs4, PyYAML→yaml, Jinja2→jinja2, pdfminer.six→pdfminer,
// Pillow→PIL), and a list of
// names the model can't `import` verbatim is worse than no list at all.
// hints_test.go's TestSandboxPythonLibrariesMatchRequirements walks
// requirements.txt and fails on any drift in either direction — a pin
// added there but not advertised here, or one advertised but no longer
// installed.
var sandboxPythonLibraries = []string{
	"matplotlib",
	"numpy",
	"pandas",
	"openpyxl",
	"docx",
	"pptx",
	"pdfminer",
	"reportlab",
	"PIL",
	"requests",
	"bs4",
	"tabulate",
	"yaml",
	"jinja2",
}

// sandboxLibrariesInstruction is the "available libraries" block of
// .goosehints. Three parts, each earning its space: the import list
// itself, the distribution→import mapping for the seven that differ (so
// `pip3 show python-docx` and `import docx` don't read as a contradiction
// the model has to resolve), and the escape hatch with its one real
// constraint — `--break-system-packages` because the image's Python is
// PEP 668 externally managed, and "until the sandbox is recycled" because
// a kept-alive sandbox survives turns but not an idle timeout, so an
// install is a within-conversation trick, not a way to extend the image.
func sandboxLibrariesInstruction() string {
	return "## Available Python libraries\n\n" +
		"Already installed — import them directly, there is nothing to install: " +
		strings.Join(sandboxPythonLibraries, ", ") + ".\n\n" +
		"Distribution names where they differ: `docx` is python-docx, `pptx` is " +
		"python-pptx, `bs4` is beautifulsoup4, `yaml` is PyYAML, `jinja2` is " +
		"Jinja2, `pdfminer` is pdfminer.six, `PIL` is Pillow.\n\n" +
		"Anything else has to be installed into this sandbox first (`pip3 install " +
		"--break-system-packages <package>`), and it then lasts only until the " +
		"sandbox is recycled — prefer the list above whenever it can do the job."
}

// webToolsInstruction tells a sandboxed agent that the platform has its own
// web tools and that they beat reaching out with curl or requests. The sandbox
// has always had unrestricted egress and still does (restricting it is a
// separate, deferred decision — see docs/ai-agent/environment-management.md),
// so this is not a permission notice; it is a quality one. Going through
// `web_search` / `web_fetch` is what gives the answer a rate limit, a cache, a
// refusal of internal addresses and — the part the model otherwise skips —
// numbered sources it can cite, which a curl dump into stdout does not.
const webToolsInstruction = "## Web access\n\n" +
	"To read the web, call `web_search` (results as citable [N] snippets) and `web_fetch` (one page's text) " +
	"rather than `curl` or `requests`: the platform makes that request, keeps a copy of what it found, refuses " +
	"internal addresses and hands back titles and URLs you can cite. Shell is still right for a download you " +
	"have to parse or save as a file, and for an address inside this deployment. If a web tool says access is " +
	"switched off or the engine refused, report that instead of working around it with curl."

// buildGooseHints assembles the .goosehints content for one conversation:
// the agent's own system prompt, then the mandatory pointers — interstorm's, then
// self-verify's — each only when that skill is actually among fileSkills
// (never unconditionally, so a deployment or test with no bundled skills
// wired up doesn't tell the model to load something that isn't there, and a
// Code Interpreter turn with the chat agent's self-verify switch off doesn't
// ask for a skill that was deliberately dropped) — then the available-
// libraries block, which is unconditional: it describes the image, not this
// turn, and holds for every conversation the image serves, sandboxed or
// attached to a persistent environment.
//
// The system prompt comes first and un-prefixed so an agent persona that
// says things like "skip skill-routing analysis, go straight to interstorm-do"
// reads as the operator's own voice, with the load requirements stated
// after it as separate, still-mandatory steps — not rules the persona has
// to fight through preamble to override. The libraries block and the
// attached-files block go last, as reference material that can't displace an
// instruction.
//
// attachments is what this turn actually delivered (see
// deliverTurnAttachments), not what the conversation is believed to hold: the
// section is a statement of fact about the container's filesystem, and naming a
// file that isn't there is how an agent wastes a turn opening a path that
// doesn't exist. memoryFiles is the same kind of statement about the files the
// agent's own memories put there (see memory_files.go).
//
// Always returns non-empty content, so buildHintsTar always writes a file
// — a deployment running a custom sandbox image without these packages
// gets an inaccurate list rather than none, which is the trade the ТЗ
// asks for; keep SANDBOX_IMAGE's contents in step with
// services/agent-server/requirements.txt (docs/ai-agent/sandbox-libs.md).
func buildGooseHints(cfg agent.Config, fileSkills []agent.Skill, attachments []agent.AttachedFile, memoryFiles []memoryFileOnDisk) string {
	var b strings.Builder
	b.WriteString(cfg.SystemPrompt)
	for _, pointer := range []struct {
		skill       string
		instruction string
	}{
		{skill: interstormSkillName, instruction: bootstrapInstruction},
		{skill: selfVerifySkillName, instruction: selfVerifyInstruction},
		{skill: artifactBuilderSkillName, instruction: artifactBuilderInstruction},
	} {
		if !hasSkillNamed(fileSkills, pointer.skill) {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(pointer.instruction)
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	// Unconditional like the libraries block: it describes the platform's tools,
	// which every sandbox turn has through the interstorm MCP server, not this turn.
	b.WriteString(webToolsInstruction)
	b.WriteString("\n\n")
	b.WriteString(sandboxLibrariesInstruction())
	if section := attachedFilesSection(attachments); section != "" {
		b.WriteString("\n\n")
		b.WriteString(section)
	}
	if section := memoryFilesSection(memoryFiles); section != "" {
		b.WriteString("\n\n")
		b.WriteString(section)
	}
	return b.String()
}

func hasSkillNamed(skills []agent.Skill, name string) bool {
	for _, s := range skills {
		if s.SkillName == name {
			return true
		}
	}
	return false
}

// buildHintsTar renders content as a single-file tar archive containing
// just `.goosehints` at the sandbox cwd's root — where Goose's own hints
// loader looks for project-level hints, per buildGooseHints's doc comment.
// Returns a nil buffer for empty content so the caller can skip the
// CopyToContainer call entirely, the same convention buildSkillsTar uses.
func buildHintsTar(content string) (*bytes.Buffer, error) {
	if content == "" {
		return nil, nil
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name: ".goosehints",
		Mode: 0o644,
		Size: int64(len(content)),
	}); err != nil {
		return nil, fmt.Errorf("executor: write goosehints tar: %w", err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		return nil, fmt.Errorf("executor: write goosehints tar: %w", err)
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("executor: close goosehints tar: %w", err)
	}
	return &buf, nil
}
