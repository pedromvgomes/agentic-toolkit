package codex

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

var wholeOps = fsops.New("codex")

// planWholeOwned builds every whole-owned WholeOp for plan: a bundle per
// skill, a bundle per command converted to a skill, a file per rule
// (plus its AGENTS.md index entry), a TOML file per subagent, and — if
// there is at least one instruction or rule to say something — the
// synthesized AGENTS.md itself. A Workflow Definition and a review note
// contribute none.
// All RelPaths are relative to
// rts.ProjectRoot, per this package's doc comment.
//
// A skill and a command sharing a name resolve onto the same
// .agents/skills/<name>/SKILL.md. The authored skill wins and the
// converted command is not written, matching what Claude Code does with
// the same collision rather than inventing a second rule for it. The
// skipped command is reported on stdout, not raised as an error: a
// collision leaves both platforms with a working render, since the
// command still renders as a command on Claude.
func planWholeOwned(plan *resolver.Plan, rts roots, stdout io.Writer) ([]fsops.WholeOp, error) {
	var ops []fsops.WholeOp
	var instructions []resolver.PlannedDefinition
	var rules []*definitions.Rule
	var notes []string

	skillNames := map[string]bool{}
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategorySkill {
			skillNames[d.Name] = true
		}
	}
	// The notes on these servers are reported with config.toml.
	mcpServers, _ := collectMCPServers(plan)

	for _, d := range plan.Definitions {
		switch d.Category {
		case definitions.CategorySkill:
			for _, kv := range d.Definition.(*definitions.Skill).Foreign {
				if kv.Key == foreignUserOnly && kv.Value == true {
					continue
				}
				notes = append(notes, fmt.Sprintf("codex: skill %q: frontmatter key %q not rendered: Codex documents only name and description", d.Name, fmt.Sprint(kv.Key)))
			}
			built, err := wholeOps.BuildBundleOps(d, rts.ProjectRoot, ".agents/skills", "SKILL.md", renderSkill)
			if err != nil {
				return nil, err
			}
			ops = append(ops, built...)
			copied, err := wholeOps.BuildActionOps(d, rts.ProjectRoot, ".agents/skills")
			if err != nil {
				return nil, err
			}
			ops = append(ops, copied...)
			if modelMayNotInvoke(d.Definition.(*definitions.Skill)) {
				policy := invocationPolicyOp(rts, d.Name)
				if slices.ContainsFunc(append(built, copied...), func(op fsops.WholeOp) bool { return op.RelPath == policy.RelPath }) {
					notes = append(notes, fmt.Sprintf("codex: skill %q: disable_model_invocation only stated in its body: the skill ships its own %s", d.Name, invocationPolicyFile))
				} else {
					ops = append(ops, policy)
				}
			}
		case definitions.CategoryRule:
			r := d.Definition.(*definitions.Rule)
			rules = append(rules, r)
			content, err := renderRule(d.Definition)
			if err != nil {
				return nil, err
			}
			ops = append(ops, fsops.SingleFileOp(rts.ProjectRoot, ".agents/rules", d.Name+".md", content))
		case definitions.CategoryCommand:
			if skillNames[d.Name] {
				notes = append(notes, fmt.Sprintf("codex: command %q not rendered: a skill of the same name owns .agents/skills/%s/SKILL.md", d.Name, d.Name))
				continue
			}
			// A command is a single file, not a bundle directory, so
			// there are no companion files to carry across — only the
			// converted SKILL.md the skill directory is created for, and
			// its invocation policy.
			content, err := renderCommandAsSkill(d.Definition)
			if err != nil {
				return nil, err
			}
			ops = append(ops, fsops.SingleFileOp(rts.ProjectRoot, ".agents/skills/"+d.Name, "SKILL.md", content), invocationPolicyOp(rts, d.Name))
		case definitions.CategoryAgent:
			op, agentNotes, err := planAgent(d, rts, mcpServers)
			if err != nil {
				return nil, err
			}
			ops = append(ops, op)
			notes = append(notes, agentNotes...)
		case definitions.CategoryInstruction:
			instructions = append(instructions, d)
		case definitions.CategoryWorkflow:
			// A Workflow Definition writes nothing under .agents/ or
			// .codex/ and adds nothing to AGENTS.md: the Factory reads
			// its source through `agtk workflow show` (ADR 0031). No op
			// means no manifest entry, so it is never a collision and
			// never stale.
		case definitions.CategoryReviewNote:
			// A review note writes nothing under .agents/ or .codex/ and
			// adds nothing to AGENTS.md: a Review reads it, never a
			// Platform (ADR 0050). No op, so no manifest entry, for the
			// same reasons as a Workflow Definition.
		}
	}

	if len(instructions) > 0 || len(rules) > 0 {
		// Codex reads a user's instructions from .codex/ below the home
		// directory and does not say where they came from, so a rule link
		// there has to be absolute.
		agentsMD, ruleDir := "AGENTS.md", ".agents/rules"
		if rts.Scope == ScopeUser {
			agentsMD, ruleDir = ".codex/AGENTS.md", filepath.ToSlash(filepath.Join(rts.AgentsRoot, "rules"))
		}
		ops = append(ops, fsops.SingleFileOp(rts.ProjectRoot, "", agentsMD, buildAgentsMD(instructions, rules, ruleDir)))
	}

	reportNotes(stdout, notes)

	if err := wholeOps.CheckActionOverlaps(ops); err != nil {
		return nil, err
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].RelPath < ops[j].RelPath })
	return ops, nil
}

// planAgent builds the one file of a subagent and the notes on what it leaves
// out. servers holds the table of every MCP server rendered for Codex.
func planAgent(d resolver.PlannedDefinition, rts roots, servers map[string]any) (fsops.WholeOp, []string, error) {
	a := d.Definition.(*definitions.Agent)
	granted, notes := grantedServers(a, servers)
	content, err := renderAgent(a, granted)
	if err != nil {
		return fsops.WholeOp{}, nil, err
	}
	if note := modelNote(a); note != "" {
		notes = append(notes, note)
	}
	if len(a.Tools) > 0 && (a.Extensions.Codex == nil || a.Extensions.Codex.SandboxMode == "") {
		notes = append(notes, fmt.Sprintf("codex: agent %q: tools not rendered: the subagent is not restricted to them (extensions.codex.sandbox_mode limits what it may write)", a.Name))
	}
	companions, err := companionFiles(d)
	if err != nil {
		return fsops.WholeOp{}, nil, fmt.Errorf("codex: agent %q: list companion files: %w", a.Name, err)
	}
	if len(companions) > 0 {
		notes = append(notes, fmt.Sprintf("codex: agent %q: companion files not rendered: %s", a.Name, strings.Join(companions, ", ")))
	}
	return fsops.SingleFileOp(rts.ProjectRoot, ".codex/agents", d.Name+".toml", content), notes, nil
}

// companionFiles names the files a subagent's bundle holds beside its
// AGENT.md, relative to the bundle.
func companionFiles(d resolver.PlannedDefinition) ([]string, error) {
	if d.SourceFS == nil {
		return nil, nil
	}
	dir := path.Dir(d.EntryPath)
	var names []string
	err := fs.WalkDir(d.SourceFS, dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && p != d.EntryPath {
			names = append(names, strings.TrimPrefix(p, dir+"/"))
		}
		return nil
	})
	return names, err
}

// invocationPolicyFile is where Codex reads a skill's metadata, relative to
// the skill's directory.
const invocationPolicyFile = "agents/openai.yaml"

// invocationPolicyOp plans the metadata file that keeps the skill called name
// out of the list Codex gives the model, so only a user starts it.
func invocationPolicyOp(rts roots, name string) fsops.WholeOp {
	return fsops.SingleFileOp(rts.ProjectRoot, ".agents/skills/"+name, invocationPolicyFile, []byte("policy:\n  allow_implicit_invocation: false\n"))
}

// foreignUserOnly is Claude's own key for the restriction, which a skill
// imported by URL carries as written.
const foreignUserOnly = "disable-model-invocation"

// modelMayNotInvoke reports whether s is only for a user to start.
func modelMayNotInvoke(s *definitions.Skill) bool {
	if s.Extensions.Claude != nil && s.Extensions.Claude.DisableModelInvocation {
		return true
	}
	return slices.ContainsFunc(s.Foreign, func(kv yaml.MapItem) bool {
		return kv.Key == foreignUserOnly && kv.Value == true
	})
}

// renderSkill renders a skill's SKILL.md. Codex's documented frontmatter
// shape is just name and description — no allowed-tools or argument-hint
// vocabulary the way Claude's skills have. A skill Claude's model may not
// invoke says so at the top of its body.
func renderSkill(def definitions.Definition) ([]byte, error) {
	s := def.(*definitions.Skill)
	type fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	body := s.Body
	if modelMayNotInvoke(s) {
		body = strings.TrimSpace(commandInvocationNotice + "\n\n" + strings.TrimSpace(body))
	}
	return frontmatterPlusBody(fm{Name: s.Name, Description: s.Description}, body)
}

// renderRule renders a rule's whole-owned file under .agents/rules/.
// Codex has no rules-discovery mechanism of its own — buildAgentsMD is
// what makes the file reachable at all.
func renderRule(def definitions.Definition) ([]byte, error) {
	r := def.(*definitions.Rule)
	type fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description,omitempty"`
	}
	return frontmatterPlusBody(fm{Name: r.Name, Description: r.Description}, r.Body)
}

func frontmatterPlusBody(frontmatter any, body string) ([]byte, error) {
	yamlBytes, err := yaml.Marshal(frontmatter)
	if err != nil {
		return nil, fmt.Errorf("codex: marshal frontmatter: %w", err)
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.Write(yamlBytes)
	b.WriteString("---\n")
	if body != "" {
		if !strings.HasPrefix(body, "\n") {
			b.WriteString("\n")
		}
		b.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			b.WriteString("\n")
		}
	}
	return []byte(b.String()), nil
}
