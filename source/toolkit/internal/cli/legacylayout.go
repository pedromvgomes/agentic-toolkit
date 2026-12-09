package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/memory"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// legacyLayoutGitTimeout bounds the `git ls-files` that decides whether a
// path at a legacy location is tracked. Past it the path is treated as
// untracked, which only changes the command the refusal suggests.
const legacyLayoutGitTimeout = 5 * time.Second

// The root directories of the layout ADR 0049 refuses, relative to the
// project root.
const (
	legacyLocalRoot = "agentic"
	legacyCatalog   = "definitions"
	legacyStacks    = "stacks"
)

// refuseLegacyLayout returns a *stack.ParseError of kind ErrLegacyLayout when
// workDir holds agtk's configuration or content outside the Toolkit
// namespace, and nil otherwise:
//
//   - the entry manifest or its lockfile at the repository root
//     (LegacyConfigFileName, LegacyLockFileName);
//   - the repo's own definitions in agentic/, unless the manifest sets
//     `root:`;
//   - a memory store at one of memory.LegacyDefaultRoots, unless the
//     manifest sets `memory.root`;
//   - a catalog in a root definitions/ or stacks/, unless the manifest sets
//     `bump.catalog`, and only when the directory has the catalog's shape.
//
// The directories are judged only when the repo has an entry manifest at
// either location: a repo agtk does not manage has no layout to migrate, and
// an agentic/ or definitions/ in it is not agtk's.
//
// Only the default invocation checks: --config names its manifest itself,
// even one called .agentic-toolkit.yaml, and --source reads a tree the
// command does not own. The refusal is one line naming the commands that
// bring the tree into the namespace — `git mv` for a tracked path, `mv` for
// an untracked one — and, where the namespace already holds the
// replacement, the file to remove or the directories to merge by hand, so a
// working tree holding both layouts is refused rather than read from
// whichever one agtk looks at.
func refuseLegacyLayout(workDir string) error {
	plan := legacyLayoutMoves(workDir)
	if plan.found == "" {
		return nil
	}
	var steps []string
	if len(plan.commands) > 0 {
		steps = append(steps, fmt.Sprintf("from %s, run `%s`", workDir, strings.Join(plan.commands, " && ")))
	}
	if len(plan.merges) > 0 {
		steps = append(steps, "merge by hand "+strings.Join(plan.merges, ", "))
	}
	return &stack.ParseError{
		Path: plan.found,
		Kind: stack.ErrLegacyLayout,
		Message: fmt.Sprintf(
			"agtk reads a repo's configuration and agentic content from %s/ (the entry manifest from %s, its lockfile from %s), not from %s; %s",
			NamespaceDir, ConfigFileName, LockFileName, strings.Join(plan.legacy, ", "), strings.Join(steps, "; then ")),
	}
}

// legacyLayoutPlan is what refuseLegacyLayout reports: every legacy path
// found, the commands that move them, and the pairs only a person can merge.
type legacyLayoutPlan struct {
	found    string   // absolute path of the first legacy path found
	legacy   []string // every legacy path found, relative to the project root
	commands []string
	merges   []string
}

// legacyLayoutMoves returns the plan that brings workDir to the Toolkit
// namespace layout. Its found is "" when workDir holds no legacy path.
func legacyLayoutMoves(workDir string) legacyLayoutPlan {
	var (
		plan    legacyLayoutPlan
		mkdirs  []string
		pending []string // namespace paths an earlier command creates
	)
	// present reports whether p is on disk or created by an earlier command;
	// an ancestor of a created path is created with it.
	present := func(p string) bool {
		if exists(filepath.Join(workDir, filepath.FromSlash(p))) {
			return true
		}
		for _, q := range pending {
			if p == q || strings.HasPrefix(q, p+"/") {
				return true
			}
		}
		return false
	}
	note := func(legacy string) {
		if plan.found == "" {
			plan.found = filepath.Join(workDir, filepath.FromSlash(strings.TrimSuffix(legacy, "/")))
		}
		plan.legacy = append(plan.legacy, legacy)
	}
	move := func(legacy, current string) {
		if parent := path.Dir(current); !present(parent) {
			mkdirs = append(mkdirs, parent)
			pending = append(pending, parent)
		}
		pending = append(pending, current)
		verb := "mv "
		if gitTracks(workDir, legacy) {
			verb = "git mv "
		}
		plan.commands = append(plan.commands, verb+legacy+" "+current)
	}

	for _, p := range []struct{ legacy, current string }{
		{LegacyConfigFileName, ConfigFileName},
		{LegacyLockFileName, LockFileName},
	} {
		if !exists(filepath.Join(workDir, p.legacy)) {
			continue
		}
		note(p.legacy)
		if present(p.current) {
			// Both layouts: the namespace copy is the one agtk reads, so the
			// root copy is the one to remove once its content is merged.
			if gitTracks(workDir, p.legacy) {
				plan.commands = append(plan.commands, "git rm "+p.legacy)
			} else {
				plan.commands = append(plan.commands, "rm "+p.legacy)
			}
			continue
		}
		move(p.legacy, p.current)
	}

	for _, p := range legacyDirectoryPairs(workDir) {
		note(p.legacy + "/")
		if present(p.current) {
			// Both layouts: either directory may hold what the other lacks,
			// and no command can tell which copy of a file is the one to keep.
			plan.merges = append(plan.merges, p.legacy+"/ into "+p.current+"/")
			continue
		}
		move(p.legacy, p.current)
	}

	if len(mkdirs) > 0 {
		plan.commands = append([]string{"mkdir -p " + strings.Join(innermost(mkdirs), " ")}, plan.commands...)
	}
	return plan
}

// innermost drops every directory in dirs that `mkdir -p` of another one
// already creates, keeping the rest in order.
func innermost(dirs []string) []string {
	var out []string
	for i, d := range dirs {
		covered := false
		for j, e := range dirs {
			if i != j && strings.HasPrefix(e, d+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, d)
		}
	}
	return out
}

type legacyPair struct{ legacy, current string }

// legacyDirectoryPairs returns the legacy directories present in workDir that
// the entry manifest leaves at their defaults, each with the namespace path
// it belongs at, in the order their moves have to run: the catalog before
// the stacks that move inside it.
func legacyDirectoryPairs(workDir string) []legacyPair {
	m, ok := readLayoutFields(workDir)
	if !ok {
		return nil
	}
	var pairs []legacyPair
	if m.Root == "" && isDir(filepath.Join(workDir, legacyLocalRoot)) {
		pairs = append(pairs, legacyPair{legacyLocalRoot, stack.DefaultLocalRoot})
	}
	if m.Memory.Root == "" {
		for _, legacy := range memory.LegacyDefaultRoots {
			if isDir(filepath.Join(workDir, filepath.FromSlash(legacy))) {
				pairs = append(pairs, legacyPair{legacy, memory.DefaultRoot})
			}
		}
	}
	if m.Bump.Catalog == "" {
		stacks := stackDocuments(filepath.Join(workDir, legacyStacks))
		if hasCategoryDir(filepath.Join(workDir, legacyCatalog)) && !namesRoot(rootNamingStacks(workDir, m, stacks), legacyCatalog) {
			pairs = append(pairs, legacyPair{legacyCatalog, definitions.DefinitionsDir})
		}
		if hasDefaultedRoot(stacks) {
			pairs = append(pairs, legacyPair{legacyStacks, stack.StacksDir})
		}
	}
	return pairs
}

// layoutFields are the entry manifest fields that exempt a legacy directory
// from the refusal.
type layoutFields struct {
	Root   string `yaml:"root"`
	Stacks []any  `yaml:"stacks"`
	Memory struct {
		Root string `yaml:"root"`
	} `yaml:"memory"`
	Bump struct {
		Catalog string `yaml:"catalog"`
	} `yaml:"bump"`
}

// readLayoutFields reads layoutFields from the entry manifest at either
// location, the namespace's first, ignoring every other field. ok is false
// when there is no manifest, or none that decodes: a path the manifest may
// set cannot be judged without it, and the command reading the manifest
// reports why it does not decode.
func readLayoutFields(workDir string) (layoutFields, bool) {
	for _, name := range []string{ConfigFileName, LegacyConfigFileName} {
		raw, err := os.ReadFile(filepath.Join(workDir, filepath.FromSlash(name))) // #nosec G304 -- one of two fixed paths under the working directory
		if err != nil {
			continue
		}
		var m layoutFields
		if yaml.Unmarshal(raw, &m) != nil {
			return layoutFields{}, false
		}
		return m, true
	}
	return layoutFields{}, false
}

// hasCategoryDir reports whether dir holds a category directory with a
// Definition's entry point in it, the shape that makes it a catalog. A
// directory merely named for a category is not enough: definitions/hooks/
// holding a React hook would otherwise refuse every command of the repo.
func hasCategoryDir(dir string) bool {
	for _, c := range definitions.AllCategories {
		if holdsEntryPoint(filepath.Join(dir, c.CategoryDir()), c) {
			return true
		}
	}
	return false
}

// holdsEntryPoint reports whether catDir holds a file where the catalog
// layout puts an entry point of cat: <name>/SKILL.md, <name>/AGENT.md, a
// flat .md rule or instruction, a .md command at any depth, or a flat
// .yaml/.yml hook, MCP server, setting or workflow. It mirrors the layout
// definitions.WalkCatalog reads.
func holdsEntryPoint(catDir string, cat definitions.Category) bool {
	entries, err := os.ReadDir(catDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if isEntryPoint(filepath.Join(catDir, e.Name()), e.IsDir(), cat) {
			return true
		}
	}
	return false
}

// isEntryPoint reports whether p, an entry of a directory of cat's catalog
// tree, is an entry point of cat or, for a directory, holds one where the
// catalog layout puts it.
func isEntryPoint(p string, dir bool, cat definitions.Category) bool {
	ext := strings.ToLower(filepath.Ext(p))
	switch cat {
	case definitions.CategorySkill:
		return dir && holdsFileNamed(p, "SKILL.md")
	case definitions.CategoryAgent:
		return dir && holdsFileNamed(p, "AGENT.md")
	case definitions.CategoryCommand:
		if dir {
			return holdsEntryPoint(p, cat)
		}
		return ext == ".md"
	case definitions.CategoryRule, definitions.CategoryInstruction:
		return !dir && ext == ".md"
	case definitions.CategoryHook, definitions.CategoryMCP, definitions.CategorySetting, definitions.CategoryWorkflow:
		return !dir && (ext == ".yaml" || ext == ".yml")
	}
	return false
}

// holdsFileNamed reports whether dir holds a file whose name matches name
// case-insensitively, as an entry point's name is matched. A directory that
// cannot be listed holds nothing.
func holdsFileNamed(dir, name string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(e.Name(), name) {
			return true
		}
	}
	return false
}

// stackDocuments returns every *.yaml or *.yml in dir that has the shape of a
// Stack, as stack.HasStackShape judges it, decoded as a generic map. Reading
// it as a map rather than a Stack means a stack carrying a mistake elsewhere
// still counts, and a YAML file of another kind that shares the directory (a
// CloudFormation template, or a Kubernetes Role whose `rules` names a
// category) does not.
func stackDocuments(dir string) []map[string]any {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, e := range entries {
		if ext := filepath.Ext(e.Name()); e.IsDir() || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		if doc, ok := readStackDocument(filepath.Join(dir, e.Name())); ok {
			out = append(out, doc)
		}
	}
	return out
}

// readStackDocument decodes the file at p as a generic map and reports whether
// it has the shape of a Stack. A file that cannot be read or does not decode
// in full is not one, whatever part of it decoded.
func readStackDocument(p string) (map[string]any, bool) {
	var doc map[string]any
	raw, err := os.ReadFile(p) // #nosec G304 -- a stack file of the working tree
	if err == nil {
		err = yaml.Unmarshal(raw, &doc)
	}
	if ok, _ := stack.HasStackShape(doc); err != nil || !ok {
		return nil, false
	}
	return doc, true
}

// rootNamingStacks returns the stack documents that can name the catalog's
// directory as their `root:`: those in the root stacks/ (rootStacks), those in
// the namespace's catalog stacks directory, and every local path the manifest
// lists under `stacks:`. A stack resolves its root the same wherever its file
// sits, so a stack outside stacks/ exempts definitions/ as much as one in it.
func rootNamingStacks(workDir string, m layoutFields, rootStacks []map[string]any) []map[string]any {
	docs := append([]map[string]any(nil), rootStacks...)
	docs = append(docs, stackDocuments(filepath.Join(workDir, filepath.FromSlash(stack.StacksDir)))...)
	for _, entry := range m.Stacks {
		ref, _ := entry.(string)
		if !strings.HasPrefix(ref, "./") {
			continue
		}
		if doc, ok := readStackDocument(filepath.Join(workDir, filepath.FromSlash(ref))); ok {
			docs = append(docs, doc)
		}
	}
	return docs
}

// stackRoot returns the `root:` a stack document sets, or "".
func stackRoot(doc map[string]any) string {
	root, _ := doc["root"].(string)
	return root
}

// hasDefaultedRoot reports whether any stack leaves `root:` unset. A stack
// that names its root resolves the same wherever its file sits, so it is
// never the reason to move stacks/.
func hasDefaultedRoot(stacks []map[string]any) bool {
	for _, doc := range stacks {
		if stackRoot(doc) == "" {
			return true
		}
	}
	return false
}

// namesRoot reports whether any stack names dir as its `root:`, which makes
// dir a path the repo chose for itself rather than the catalog's default.
func namesRoot(stacks []map[string]any, dir string) bool {
	for _, doc := range stacks {
		if root := stackRoot(doc); root != "" && path.Clean(root) == dir {
			return true
		}
	}
	return false
}

// exists reports whether p names anything on disk. A path that cannot be
// stat'ed for a reason other than its absence counts as present, so a
// permission problem is reported rather than read as an unmanaged repo.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// isDir reports whether p is a directory.
func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// gitTracks reports whether git tracks name, or for a directory any file
// under it, in the work tree at dir. Not a work tree, no git, or any other
// failure reads as untracked.
func gitTracks(dir, name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), legacyLayoutGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-files", "--error-unmatch", "--", name) // #nosec G204 -- fixed argv; name is one of the fixed legacy paths
	cmd.Dir = dir
	return cmd.Run() == nil
}
