package claude

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

const (
	instructionsBeginMarker = "<!-- BEGIN AGTK MANAGED -->"
	instructionsEndMarker   = "<!-- END AGTK MANAGED -->"
)

// instructionsPath returns the absolute target path for CLAUDE.md.
func instructionsPath(roots scopeRoots) string {
	return filepath.Join(roots.ProjectRoot, "CLAUDE.md")
}

// renderInstructions writes the managed region of CLAUDE.md from the
// instruction definitions in plan, as planInstructions lays it out.
func renderInstructions(plan *resolver.Plan, roots scopeRoots, opts Options) error {
	planned, err := planInstructions(plan, roots)
	if err != nil {
		return err
	}
	target := instructionsPath(roots)
	if planned.next == planned.current {
		if planned.instructions > 0 && opts.Stdout != nil {
			fmt.Fprintf(opts.Stdout, "unchanged %s\n", target)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { // #nosec G301 -- 0755: the CLAUDE.md directory in the user's repo, meant to be committed
		return fmt.Errorf("claude: mkdir %s: %w", filepath.Dir(target), err)
	}
	if err := os.WriteFile(target, []byte(planned.next), 0o644); err != nil { // #nosec G306 G703 -- 0644 and a scope-root-derived path: writing CLAUDE.md where the invoker asked is the command
		return fmt.Errorf("claude: write %s: %w", target, err)
	}
	if opts.Stdout != nil {
		fmt.Fprintf(opts.Stdout, "wrote %s\n", target)
	}
	return nil
}

// instructionsUpdate is what a render does to CLAUDE.md.
type instructionsUpdate struct {
	// current is what the file holds, empty when there is none, and next what
	// the render leaves in it.
	current, next string
	// instructions counts the instruction definitions in the plan.
	instructions int
}

// planInstructions reads CLAUDE.md and returns what a render of plan makes of
// it, writing nothing:
//
//   - No file, or an empty one → just the managed block.
//   - A managed region → the region is replaced, or removed when plan has no
//     instructions; everything outside it is kept byte for byte.
//   - No region → the managed block is appended after a blank line.
//
// Marker lines that do not bound exactly one region are an error, as is an
// instruction whose body holds one.
func planInstructions(plan *resolver.Plan, roots scopeRoots) (instructionsUpdate, error) {
	var defs []resolver.PlannedDefinition
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategoryInstruction {
			defs = append(defs, d)
		}
	}
	instructions := orderInstructions(defs)
	for _, inst := range instructions {
		if order, _ := markerLines(strings.TrimSpace(inst.Body)); order != "" {
			return instructionsUpdate{}, fmt.Errorf("claude: instruction %q has an agtk marker alone on a line; put the marker inside a sentence or a code span", inst.Name)
		}
	}

	target := instructionsPath(roots)
	existing, err := os.ReadFile(target) // #nosec G304 -- reads the CLAUDE.md agtk is about to update, under the scope root
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return instructionsUpdate{}, fmt.Errorf("claude: %w", err)
	}
	current := string(existing)
	region, err := managedRegion(current)
	if err != nil {
		return instructionsUpdate{}, fmt.Errorf("claude: %s: %w", target, err)
	}

	block := buildInstructionsRegion(instructions)
	next := current
	switch {
	case len(instructions) == 0:
		if region != nil {
			next = removeRegion(current, region[0], region[1])
		}
	case region != nil:
		next = current[:region[0]] + block + current[region[1]:]
	case current == "":
		next = block + "\n"
	default:
		joiner := "\n"
		if !strings.HasSuffix(current, "\n") {
			joiner = "\n\n"
		}
		next = current + joiner + block + "\n"
	}
	return instructionsUpdate{current: current, next: next, instructions: len(instructions)}, nil
}

// orderInstructions places the entry manifest's `context:` instruction
// first, then everything a stack declared — unchanged from the order
// plan.Definitions already carries — then locally scanned instructions
// last, sorted by EntryPath. A scanned file's filename decides its
// position, not its declared `name:`, since the filesystem scan that
// found it is itself lexicographic.
func orderInstructions(defs []resolver.PlannedDefinition) []*definitions.Instruction {
	var context *definitions.Instruction
	var declared []*definitions.Instruction
	var scanned []resolver.PlannedDefinition

	for _, d := range defs {
		switch {
		case d.IsContext:
			context = d.Definition.(*definitions.Instruction)
		case d.Scanned:
			scanned = append(scanned, d)
		default:
			declared = append(declared, d.Definition.(*definitions.Instruction))
		}
	}

	sort.Slice(scanned, func(i, j int) bool { return scanned[i].EntryPath < scanned[j].EntryPath })

	out := make([]*definitions.Instruction, 0, len(defs))
	if context != nil {
		out = append(out, context)
	}
	out = append(out, declared...)
	for _, d := range scanned {
		out = append(out, d.Definition.(*definitions.Instruction))
	}
	return out
}

// buildInstructionsRegion concatenates instruction bodies inside the
// agtk managed markers. Each instruction is separated by a blank line.
// Order follows orderInstructions: the entry manifest's own context
// first, then stack-declared instructions, then locally scanned ones by
// filename.
func buildInstructionsRegion(instructions []*definitions.Instruction) string {
	var b strings.Builder
	b.WriteString(instructionsBeginMarker)
	b.WriteString("\n")
	for i, inst := range instructions {
		if i > 0 {
			b.WriteString("\n")
		}
		body := strings.TrimSpace(inst.Body)
		if body == "" {
			continue
		}
		b.WriteString(body)
		b.WriteString("\n")
	}
	b.WriteString(instructionsEndMarker)
	return b.String()
}

// markerLines finds the lines of content that are a marker: order has a "B" for
// each BEGIN and an "E" for each END, first to last, and at the offset of each.
// A marker is one only when nothing but whitespace or a byte order mark shares
// its line: named in a sentence or a code span it is prose.
func markerLines(content string) (order string, at []int) {
	offset := 0
	for _, line := range strings.SplitAfter(content, "\n") {
		text := strings.TrimLeft(line, "\ufeff \t")
		start := offset + len(line) - len(text)
		switch strings.TrimRight(text, " \t\r\n") {
		case instructionsBeginMarker:
			order, at = order+"B", append(at, start)
		case instructionsEndMarker:
			order, at = order+"E", append(at, start)
		}
		offset += len(line)
	}
	return order, at
}

// managedRegion locates the managed region: content[region[0]:region[1]] runs
// from the BEGIN marker to the last byte of the END marker. region is nil when
// content has no marker line.
func managedRegion(content string) (region []int, err error) {
	order, at := markerLines(content)
	switch order {
	case "":
		return nil, nil
	case "BE":
		return []int{at[0], at[1] + len(instructionsEndMarker)}, nil
	}
	return nil, fmt.Errorf("found %d BEGIN and %d END marker lines; keep one %q line followed by one %q line, or delete them all",
		strings.Count(order, "B"), strings.Count(order, "E"), instructionsBeginMarker, instructionsEndMarker)
}

// removeRegion cuts the lines of the region at content[start:end], and the
// blank line before them that separates an appended block.
func removeRegion(content string, start, end int) string {
	before := strings.TrimRight(content[:start], " \t")
	rest := strings.TrimSuffix(strings.TrimSuffix(before, "\n"), "\r")
	if rest == "" || strings.HasSuffix(rest, "\n") {
		before = rest
	}
	_, after, _ := strings.Cut(content[end:], "\n")
	return before + after
}
