package bundledskills

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
)

func TestList_DefaultsToCLI(t *testing.T) {
	if len(List("")) == 0 {
		t.Fatal("expected List(\"\") to return the cli flavor, got none")
	}
	if len(List("bogus")) == 0 {
		t.Fatal("expected List of an unrecognized target to fall back to cli flavor, got none")
	}
	if len(List(TargetCLI)) != len(List("")) {
		t.Fatal("List(\"\") and List(TargetCLI) should be identical")
	}
}

func TestList_SortedAndWellFormed(t *testing.T) {
	for _, target := range []string{TargetCLI, TargetAgent} {
		t.Run(target, func(t *testing.T) {
			skills := List(target)
			if len(skills) == 0 {
				t.Fatal("expected at least one bundled skill")
			}
			for i := 1; i < len(skills); i++ {
				if skills[i-1].Name >= skills[i].Name {
					t.Fatalf("skills not sorted: %q before %q", skills[i-1].Name, skills[i].Name)
				}
			}
			for _, s := range skills {
				if s.Name == "" {
					t.Fatal("skill with empty name")
				}
				if s.Path == "" {
					t.Fatalf("skill %q has empty path", s.Name)
				}
				// Every skill in both flavors declares a frontmatter `name:`
				// field matching its directory name, except the one legacy
				// bare-.md exception (the agent flavor of "interstorm"), which has
				// no frontmatter at all.
				if s.Path == s.Name+".md" {
					continue
				}
				if !strings.HasPrefix(s.Content, "---\n") {
					t.Errorf("skill %q content does not start with a YAML frontmatter fence", s.Name)
				}
				if !strings.Contains(s.Content, "name: "+s.Name) {
					t.Errorf("skill %q content frontmatter does not contain a matching name field", s.Name)
				}
			}
		})
	}
}

// TestList_CLIOnlySkillHasNoAgentEquivalent guards interstorm-setup's exclusion
// from the agent flavor — the in-product agent's MCP server is always
// auto-configured, so it has nothing to set up.
func TestList_CLIOnlySkillHasNoAgentEquivalent(t *testing.T) {
	found := false
	for _, s := range List(TargetCLI) {
		if s.Name == "interstorm-setup" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected interstorm-setup in the cli flavor")
	}
	for _, s := range List(TargetAgent) {
		if s.Name == "interstorm-setup" {
			t.Fatal("interstorm-setup should not appear in the agent flavor")
		}
	}
}

// TestList_DerivedAgentContent guards the mechanical cli->agent transform
// applied to every skill that doesn't hand-author its own AgentContent: the
// `compatibility:` frontmatter line becomes `triggers:`, and the
// "not connected" fallback section is dropped.
func TestList_DerivedAgentContent(t *testing.T) {
	const derivedSkillName = "interstorm-breakdown"

	var cliContent, agentContent string
	for _, s := range List(TargetCLI) {
		if s.Name == derivedSkillName {
			cliContent = s.Content
		}
	}
	for _, s := range List(TargetAgent) {
		if s.Name == derivedSkillName {
			agentContent = s.Content
		}
	}
	if cliContent == "" || agentContent == "" {
		t.Fatalf("expected %q in both flavors", derivedSkillName)
	}

	if !strings.Contains(cliContent, "compatibility:") {
		t.Errorf("expected cli flavor of %q to have a compatibility: line", derivedSkillName)
	}
	if strings.Contains(agentContent, "compatibility:") {
		t.Errorf("expected agent flavor of %q to have its compatibility: line replaced", derivedSkillName)
	}
	if !strings.Contains(agentContent, "triggers:\n  - /"+derivedSkillName) {
		t.Errorf("expected agent flavor of %q to declare a matching trigger", derivedSkillName)
	}

	if !strings.Contains(cliContent, "If Interstorm PRO MCP is not connected") {
		t.Errorf("expected cli flavor of %q to have the fallback section", derivedSkillName)
	}
	if strings.Contains(agentContent, "If Interstorm PRO MCP is not connected") {
		t.Errorf("expected agent flavor of %q to have the fallback section stripped", derivedSkillName)
	}
}

// TestList_HandAuthoredAgentContentDiffersFromCLI guards the two skills
// whose content genuinely diverges by agent type (not just the mechanical
// transform every other skill gets) — interstorm-do's sandboxed clone/push/PR
// section, and interstorm's invoke_skill-based routing.
func TestList_HandAuthoredAgentContentDiffersFromCLI(t *testing.T) {
	for _, name := range []string{"interstorm", "interstorm-do"} {
		var cliContent, agentContent string
		for _, s := range List(TargetCLI) {
			if s.Name == name {
				cliContent = s.Content
			}
		}
		for _, s := range List(TargetAgent) {
			if s.Name == name {
				agentContent = s.Content
			}
		}
		if cliContent == "" || agentContent == "" {
			t.Fatalf("expected %q in both flavors", name)
		}
		if cliContent == agentContent {
			t.Errorf("expected %q to have hand-authored, differing content per flavor", name)
		}
	}
}

// TestList_InterstormAgentFlavorIsLegacyFormat guards the one path exception: the
// agent flavor of "interstorm" is the bare-.md legacy format (no frontmatter, so
// the OpenHands SDK treats it as always-active), while the cli flavor is a
// standard <name>/SKILL.md.
func TestList_InterstormAgentFlavorIsLegacyFormat(t *testing.T) {
	for _, s := range List(TargetCLI) {
		if s.Name == "interstorm" && s.Path != "interstorm/SKILL.md" {
			t.Errorf("expected cli interstorm path %q, got %q", "interstorm/SKILL.md", s.Path)
		}
	}
	for _, s := range List(TargetAgent) {
		if s.Name == "interstorm" && s.Path != "interstorm.md" {
			t.Errorf("expected agent interstorm path %q, got %q", "interstorm.md", s.Path)
		}
	}
}

const rolePolicySkillName = "interstorm-role-policy"

func rolePolicySkill(t *testing.T, target string) Skill {
	t.Helper()
	for _, s := range List(target) {
		if s.Name == rolePolicySkillName {
			return s
		}
	}
	t.Fatalf("expected %q in the %s flavor", rolePolicySkillName, target)
	return Skill{}
}

// TestRolePolicySkill_BothFlavorsAndGuard guards that the draft-only role
// policy skill ships in both flavors, is routed to by the interstorm router skill,
// and states that it never writes a role.
func TestRolePolicySkill_BothFlavorsAndGuard(t *testing.T) {
	for _, target := range []string{TargetCLI, TargetAgent} {
		s := rolePolicySkill(t, target)
		if s.Path != rolePolicySkillName+"/SKILL.md" {
			t.Errorf("%s: unexpected path %q", target, s.Path)
		}
		if !strings.HasPrefix(s.Content, "---\nname: "+rolePolicySkillName+"\n") {
			t.Errorf("%s: frontmatter must start with the skill name", target)
		}
		if !strings.Contains(s.Content, "description: ") {
			t.Errorf("%s: missing description", target)
		}
		for _, want := range []string{
			"NEVER create, update, attach, assign or delete a role",
			"Do NOT say or imply the role was created",
			"Advanced (JSON)",
			"Do NOT invent actions",
		} {
			if !strings.Contains(s.Content, want) {
				t.Errorf("%s: skill content is missing guard %q", target, want)
			}
		}
	}
	if !strings.Contains(rolePolicySkill(t, TargetAgent).Content, "triggers:\n  - /"+rolePolicySkillName) {
		t.Error("agent flavor should be derived with a matching trigger")
	}
	for _, s := range List(TargetCLI) {
		if s.Name == "interstorm" && !strings.Contains(s.Content, "/"+rolePolicySkillName) {
			t.Error("cli interstorm router skill does not route to interstorm-role-policy")
		}
	}
	for _, s := range List(TargetAgent) {
		if s.Name == "interstorm" && !strings.Contains(s.Content, `load_skill(name: "`+rolePolicySkillName+`")`) {
			t.Error("agent interstorm router skill does not route to interstorm-role-policy")
		}
	}
	if !IsBuiltinName(rolePolicySkillName) {
		t.Error("interstorm-role-policy should be a reserved builtin name")
	}
}

var (
	quotedActionRe = regexp.MustCompile(`"([a-z][a-z_.]*:[a-z_*]+)"`)
	backtickRe     = regexp.MustCompile("`([a-z][a-z_.]*:[a-z_*]+)`")
	jsonBlockRe    = regexp.MustCompile("(?s)```json\n(.*?)```")
)

// TestRolePolicySkill_ActionsAreReal checks every action the skill mentions
// (in prose or JSON) against the IAM action registry.
func TestRolePolicySkill_ActionsAreReal(t *testing.T) {
	reg := iam.NewRegistry()
	content := rolePolicySkill(t, TargetCLI).Content
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{quotedActionRe, backtickRe} {
		for _, m := range re.FindAllStringSubmatch(content, -1) {
			a := m[1]
			if seen[a] || a == "domain:verb" || a == "domain:*" {
				continue // the notation itself, not an action
			}
			seen[a] = true
			if !reg.HasAction(a) {
				t.Errorf("skill mentions %q which is not a registered action", a)
			}
		}
	}
	// Every builtin action should be documented in the skill.
	for _, a := range iam.BuiltinActions() {
		if !strings.Contains(content, "`"+string(a)+"`") {
			t.Errorf("builtin action %q is missing from the skill's action list", a)
		}
	}
}

// TestRolePolicySkill_ExamplesValidate parses every ```json example and runs
// it through the real policy validator.
func TestRolePolicySkill_ExamplesValidate(t *testing.T) {
	reg := iam.NewRegistry()
	schema := iam.NewAttributeSchema()
	blocks := jsonBlockRe.FindAllStringSubmatch(rolePolicySkill(t, TargetCLI).Content, -1)
	if len(blocks) < 5 {
		t.Fatalf("expected at least 5 worked examples, got %d", len(blocks))
	}
	for i, b := range blocks {
		p, err := iam.ParsePolicy([]byte(b[1]))
		if err != nil {
			t.Errorf("example %d does not parse: %v", i+1, err)
			continue
		}
		if issues := iam.Validate(p, reg, schema); len(issues) > 0 {
			t.Errorf("example %d is invalid: %v", i+1, issues)
		}
	}
}

// TestList_EngineeringPractices guards the engineering-practice guidance
// (adapted from mattpocock/skills) folded into the existing skills, in both
// flavors.
func TestList_EngineeringPractices(t *testing.T) {
	want := map[string][]string{
		"interstorm-do":        {"failing test", "ranked, falsifiable hypotheses", "regression test"},
		"interstorm-breakdown": {"tracer bullets", "expand → migrate in batches → contract"},
		"interstorm-clarify":   {"recommended answer", "glossary", "standalone brief"},
		"interstorm-test":      {"exact reproduction"},
	}
	for _, target := range []string{TargetCLI, TargetAgent} {
		for _, s := range List(target) {
			for _, phrase := range want[s.Name] {
				if !strings.Contains(s.Content, phrase) {
					t.Errorf("%s/%s: missing guidance %q", target, s.Name, phrase)
				}
			}
		}
	}
}

// TestList_InterstormFeatureSkills guards the skills built on Interstorm PRO's own features:
// present in both flavors, routed to by the interstorm skill, reserved as builtin
// names, and the retired interstorm-workflow no longer shipped.
func TestList_InterstormFeatureSkills(t *testing.T) {
	names := []string{"interstorm-analyst", "interstorm-automation", "interstorm-review", "interstorm-triage", "interstorm-retro", "interstorm-feedback", "interstorm-board", "interstorm-team", "interstorm-mail-triage", "interstorm-sites"}
	for _, target := range []string{TargetCLI, TargetAgent} {
		byName := map[string]Skill{}
		for _, s := range List(target) {
			byName[s.Name] = s
		}
		if _, ok := byName["interstorm-workflow"]; ok {
			t.Errorf("%s: retired skill interstorm-workflow is still shipped", target)
		}
		for _, n := range names {
			s, ok := byName[n]
			if !ok {
				t.Errorf("%s: missing skill %q", target, n)
				continue
			}
			if !strings.Contains(s.Content, "description: ") {
				t.Errorf("%s/%s: missing description", target, n)
			}
			route := "/" + n
			if target == TargetAgent {
				route = `load_skill(name: "` + n + `")`
			}
			if !strings.Contains(byName["interstorm"].Content, route) {
				t.Errorf("%s: interstorm router does not route to %s", target, n)
			}
		}
	}
	for _, n := range names {
		if !IsBuiltinName(n) {
			t.Errorf("%s should be a reserved builtin name", n)
		}
	}
	if IsBuiltinName("interstorm-workflow") {
		t.Error("interstorm-workflow should no longer be reserved")
	}
}

func interstormRouter(t *testing.T, skills []Skill) string {
	t.Helper()
	for _, s := range skills {
		if s.Name == "interstorm" {
			return s.Content
		}
	}
	t.Fatal("interstorm router skill not found")
	return ""
}

// TestRouter_NoPluginRoutesLeavesNoTrace guards that, with no plugin routes,
// the router mentions no plugin skill and no marker leaks into the content.
func TestRouter_NoPluginRoutesLeavesNoTrace(t *testing.T) {
	for _, target := range []string{TargetCLI, TargetAgent} {
		c := interstormRouter(t, List(target))
		if strings.Contains(c, "interstorm:plugin-routes") {
			t.Errorf("%s: routes marker leaked into the router", target)
		}
	}
}

// TestRouter_PluginRoutesJoinTheTable guards that plugin routes become rows of
// the same table (directly after the last bundled row), in each flavor's
// routing syntax, and are flattened so they cannot break the table.
func TestRouter_PluginRoutesJoinTheTable(t *testing.T) {
	routes := []Route{
		{Skill: "interstorm-bdd-scenarios", When: "Write Given/When/Then scenarios"},
		{Skill: "interstorm-x", When: "Odd | text with `ticks`\nand a newline"},
	}
	cli := interstormRouter(t, ListWithRoutes(TargetCLI, routes))
	for _, want := range []string{
		"| Write Given/When/Then scenarios | `/interstorm-bdd-scenarios` |\n",
		"| Odd / text with 'ticks' and a newline | `/interstorm-x` |\n",
	} {
		if !strings.Contains(cli, want) {
			t.Errorf("cli router missing row %q", want)
		}
	}
	// Directly after the last bundled row (today interstorm-sites): no blank
	// line that would end the table.
	if !strings.Contains(cli, "`/interstorm-sites <what the site should be>` |\n| Write Given") {
		t.Error("plugin rows are not contiguous with the router table")
	}
	agent := interstormRouter(t, ListWithRoutes(TargetAgent, routes))
	if !strings.Contains(agent, "| Write Given/When/Then scenarios | `load_skill(name: \"interstorm-bdd-scenarios\")` |\n") {
		t.Error("agent router missing load_skill row")
	}
	if strings.Contains(interstormRouter(t, List(TargetCLI)), "interstorm-bdd-scenarios") {
		t.Error("List must not mention plugin skills")
	}
}

// TestList_AgentOnlySkillHasNoCLIEquivalent guards self-verify's exclusion
// from the cli flavor: its instruction is "run your own check with the
// sandbox's tools", and a Claude Code / Cursor install has no Interstorm-managed
// sandbox for it to point at.
func TestList_AgentOnlySkillHasNoCLIEquivalent(t *testing.T) {
	found := false
	for _, s := range List(TargetAgent) {
		if s.Name == "self-verify" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected self-verify in the agent flavor")
	}
	for _, s := range List(TargetCLI) {
		if s.Name == "self-verify" {
			t.Fatal("self-verify should not appear in the cli flavor")
		}
	}
}

// TestList_AgentFlavorHasNoCLIOnlyText guards deriveAgentContent: if a content
// file's compatibility line or fallback block drifts, the replace silently
// no-ops and the agent flavor would ship CLI-only instructions.
func TestList_AgentFlavorHasNoCLIOnlyText(t *testing.T) {
	for _, s := range List(TargetAgent) {
		for _, banned := range []string{compatibilityLine, "## If Interstorm PRO MCP is not connected"} {
			if strings.Contains(s.Content, banned) {
				t.Errorf("agent/%s: contains CLI-only text %q", s.Name, banned)
			}
		}
	}
}

// TestInterstormAnalyst_ToolReferenceNamesRealTools guards the analyst skill's
// tool reference against MCP tool names that do not exist: an agent told to
// call a missing tool fails mid-conversation.
func TestInterstormAnalyst_ToolReferenceNamesRealTools(t *testing.T) {
	registered := mcpToolNames(t)
	var content string
	for _, s := range List(TargetCLI) {
		if s.Name == "interstorm-analyst" {
			content = s.Content
		}
	}
	_, ref, ok := strings.Cut(content, "## Tool reference")
	if !ok {
		t.Fatal("interstorm-analyst has no Tool reference section")
	}
	for _, m := range toolNameRe.FindAllStringSubmatch(ref, -1) {
		if !registered[m[1]] {
			t.Errorf("tool reference names %q, which is not an Interstorm PRO MCP tool", m[1])
		}
	}
}

// mcpToolNames scans the MCP server's tool sources for the tool names it
// registers. The directory lives in another module, so a checkout without
// apps/mcp skips rather than fails.
func mcpToolNames(t *testing.T) map[string]bool {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "..", "apps", "mcp", "src", "tools")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("MCP tool sources not available: %v", err)
	}
	registered := map[string]bool{}
	nameRe := regexp.MustCompile(`name: "([a-z_]+)"`)
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range nameRe.FindAllStringSubmatch(string(b), -1) {
			registered[m[1]] = true
		}
	}
	return registered
}

var toolNameRe = regexp.MustCompile("`([a-z_]+)`")

// TestMailTriageSkill guards the service-desk skill: shipped in both flavors,
// routed to by the interstorm skill, reserved as a builtin name, stating the two
// rules that make an agent safe to point at a customer's inbox — and naming no
// tool or IAM action that does not exist, since an agent invents nothing beyond
// what it is told here.
func TestMailTriageSkill(t *testing.T) {
	const name = "interstorm-mail-triage"
	registered := mcpToolNames(t)
	reg := iam.NewRegistry()

	for _, target := range []string{TargetCLI, TargetAgent} {
		var content string
		for _, s := range List(target) {
			if s.Name == name {
				content = s.Content
			}
		}
		if content == "" {
			t.Fatalf("%s: missing skill %q", target, name)
		}
		if !strings.HasPrefix(content, "---\nname: "+name+"\n") {
			t.Errorf("%s: frontmatter must start with the skill name", target)
		}
		if !strings.Contains(content, "description: ") {
			t.Errorf("%s: missing description", target)
		}
		for _, want := range []string{
			"Never promise a date",
			"Never write to a customer who did not write first",
			"body: not stored",
			"idempotencyKey",
		} {
			if !strings.Contains(content, want) {
				t.Errorf("%s: skill is missing guard %q", target, want)
			}
		}
		_, ref, ok := strings.Cut(content, "## Tool reference")
		if !ok {
			t.Fatalf("%s: no Tool reference section", target)
		}
		for _, m := range toolNameRe.FindAllStringSubmatch(ref, -1) {
			if !registered[m[1]] {
				t.Errorf("%s: tool reference names %q, which is not an Interstorm PRO MCP tool", target, m[1])
			}
		}
		for _, m := range backtickRe.FindAllStringSubmatch(content, -1) {
			if !reg.HasAction(m[1]) {
				t.Errorf("%s: skill mentions %q which is not a registered action", target, m[1])
			}
		}
	}

	if !IsBuiltinName(name) {
		t.Errorf("%s should be a reserved builtin name", name)
	}
	for _, s := range List(TargetCLI) {
		if s.Name == "interstorm" && !strings.Contains(s.Content, "/"+name) {
			t.Error("cli interstorm router does not route to interstorm-mail-triage")
		}
	}
	for _, s := range List(TargetAgent) {
		if s.Name == "interstorm" && !strings.Contains(s.Content, `load_skill(name: "`+name+`")`) {
			t.Error("agent interstorm router does not route to interstorm-mail-triage")
		}
	}
}

// TestSitesSkill guards the Astro Sites skill (growth-plan slice K, sites studio
// stages 2-3): shipped in both flavors, routed to by the interstorm router,
// reserved as a builtin name, and still holding the rules that make site work
// safe to hand to an agent — the workspace path it must edit, the workspace git
// as the site's version store (a repository is a mirror, never a prerequisite),
// pictures referenced solely by the url the generator returned, the marker
// contract the studio's inline editor reads, the refusal codes reported to
// the user instead of worked around, and the rule that a site files its leads in
// another project only where a super admin allowed it — reach without a licence to
// read the receiver. Its tool names are checked against the MCP server like every
// other skill's.
func TestSitesSkill(t *testing.T) {
	const name = "interstorm-sites"
	registered := mcpToolNames(t)

	for _, target := range []string{TargetCLI, TargetAgent} {
		var content string
		for _, s := range List(target) {
			if s.Name == name {
				content = s.Content
			}
		}
		if content == "" {
			t.Fatalf("%s: missing skill %q", target, name)
		}
		if !strings.HasPrefix(content, "---\nname: "+name+"\n") {
			t.Errorf("%s: frontmatter must start with the skill name", target)
		}
		for _, want := range []string{
			"description: ",
			"/home/interstorm/workspaces/",
			"Never report a site as live from an edit alone",
			"only the url it returned",
			"IMAGE_PROVIDER_NOT_CONFIGURED",
			"CONTENT_ENTRY_INVALID",
			"CROSS_PROJECT_ACCESS_DENIED",
			"cross-project allow-list",
			"reach, never a licence",
			"the workspace is the site's version store",
			"data-paca-field",
			"src/paca-kit/README.md",
		} {
			if !strings.Contains(content, want) {
				t.Errorf("%s: skill is missing guard %q", target, want)
			}
		}
		_, ref, ok := strings.Cut(content, "## Tool reference")
		if !ok {
			t.Fatalf("%s: no Tool reference section", target)
		}
		for _, m := range toolNameRe.FindAllStringSubmatch(ref, -1) {
			if !registered[m[1]] {
				t.Errorf("%s: tool reference names %q, which is not an Interstorm PRO MCP tool", target, m[1])
			}
		}
	}

	if !IsBuiltinName(name) {
		t.Errorf("%s should be a reserved builtin name", name)
	}
	for _, s := range List(TargetCLI) {
		if s.Name == "interstorm" && !strings.Contains(s.Content, "/"+name) {
			t.Error("cli interstorm router does not route to interstorm-sites")
		}
	}
	for _, s := range List(TargetAgent) {
		if s.Name == "interstorm" && !strings.Contains(s.Content, `load_skill(name: "`+name+`")`) {
			t.Error("agent interstorm router does not route to interstorm-sites")
		}
	}
}

// A task in Refinement is a draft: the in-product agent's status table must
// route it to the analyst skill, not to breakdown or implementation.
func TestInterstormAgentRouter_RoutesRefinementToAnalyst(t *testing.T) {
	for _, s := range List(TargetAgent) {
		if s.Name != "interstorm" {
			continue
		}
		for _, line := range strings.Split(s.Content, "\n") {
			if strings.HasPrefix(line, "| Refinement") && strings.Contains(line, `"interstorm-analyst"`) {
				return
			}
		}
		t.Fatal("interstorm agent router has no Refinement row loading interstorm-analyst")
	}
	t.Fatal("no interstorm skill in the agent flavor")
}
