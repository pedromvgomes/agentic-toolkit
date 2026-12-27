// Package curator runs the memory store's curator: the one operation in agtk
// that invokes a model.
//
// It is the only package that constructs an agentic-driver Driver. Every other
// memory operation — index, anchor, audit, lint, show, stats, candidates — must
// stay reachable without one, because that is the property hooks and CI depend
// on, and it is checkable by grep.
//
// The curator has no agent definition. A scripted run refuses to load settings
// files, which is what closes apiKeyHelper and also what puts a consumer's
// rendered .claude/agents/ out of reach — so the prompt below is embedded and
// inlined into the request itself, and the tool grant is constructed here
// rather than instructed in prose. See docs/adr/0004.
package curator

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	agentic "go.pedromvgomes.dev/agentic-driver"

	"github.com/pedromvgomes/agentic-toolkit/internal/memory"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// prompt is the curator's instructions, and their single home. It ships with
// the binary rather than with the lockfile-pinned definitions, which is the
// one cost of the curator not being a definition.
//
//go:embed prompt.md
var prompt string

// defaultTimeout bounds a curation run. Generous: the curator reads the store,
// verifies pointers against real files and writes notes, and a run killed
// half-way leaves promoted notes beside candidates it never deleted.
const defaultTimeout = 20 * time.Minute

// Providers are the names `memory.agent` accepts, in the order help lists them.
//
// One list, shared with every other subsystem that resolves a provider: two
// copies drift, and a name one of them knows and the other does not reads as a
// typo in the manifest rather than as a gap in the toolkit.
var Providers = provider.Names

// ErrNoProvider means the repo has not named one. There is deliberately no
// default: this is the only memory operation that spends money and reaches
// outside the machine, so an unconfigured repo gets a refusal rather than a
// guess about which CLI it meant.
//
// It carries the whole message rather than being wrapped with a hint at the
// point of return, because the top-level renderer prints every level of a
// wrap chain — and a hint wrapped around a sentinel is read out twice.
var ErrNoProvider = fmt.Errorf(
	"memory: no curation provider configured; set `memory.agent` in the entry manifest to one of %s",
	strings.Join(Providers, ", "))

// Prompt is the curator's embedded instructions.
//
// Exported so a test can assert the embed is populated and still says the
// things that live nowhere else now that the curator is not a definition. An
// empty embed would hand the run no instructions, and a run that answers
// instead of refusing.
func Prompt() string { return prompt }

// AllowedTools is the grant a curation run is given.
func AllowedTools(agtk, notesDir, candidatesDir string) []string {
	return allowedTools(agtk, notesDir, candidatesDir, grantScope{})
}

// PermissionMode is how a curation run answers permission prompts.
func PermissionMode() string { return permissionMode }

// CheckProvider reports whether name resolves to a provider, without building
// a driver or touching PATH.
func CheckProvider(name string) error {
	_, err := newProvider(name, provider.Session{})
	return err
}

// Ready is what a run would need, answered without starting one.
type Ready struct {
	// Provider is the descriptor's stable ID, e.g. "claude-code".
	Provider string
	// Binary is the executable a run would execute.
	Binary string
	// Tools is the grant the run would be given.
	Tools []string
	// Mode is the permission mode the run would use.
	Mode string
	// DisallowedTools is the deny list a run would apply on top of Tools, to
	// close off delegation. Empty on a provider with no vocabulary for it —
	// which for anything but a dry run, Check refuses before this is ever
	// returned.
	DisallowedTools []string
}

// Check resolves everything a curation run depends on and starts nothing.
//
// Curation is the only operation here that spends money and writes notes, so
// confirming it is configured must not require performing it. Without this the
// only way to find out whether `memory.agent` resolves is to run the curator
// and watch what happens, which is a costly way to read a config file.
func Check(opts Options) (Ready, error) {
	provider, err := newProvider(opts.Provider, provider.Session{})
	if err != nil {
		return Ready{}, err
	}

	driverOpts := []agentic.Option{agentic.WithWorkDir(opts.WorkDir)}
	if opts.Binary != "" {
		driverOpts = append(driverOpts, agentic.WithBinary(opts.Binary))
	}
	driver, err := agentic.New(provider, driverOpts...)
	if err != nil {
		return Ready{}, err
	}
	// Ready is the difference between "configured" and "runnable": the driver
	// constructs happily around a CLI that is not installed, because a
	// provider that vendors its binary needs Install reachable first.
	if err := driver.Ready(); err != nil {
		return Ready{}, err
	}
	// Confinement is resolved here rather than only in Run, because a grant the
	// provider cannot express is exactly the misconfiguration this command
	// exists to surface. Reporting a tool list codex has no vocabulary for is a
	// green light for a run that cannot start.
	b, err := confine(provider, allowedTools(opts.AgtkPath, opts.NotesDir, opts.CandidatesDir, opts.scope()), opts.DryRun)
	if err != nil {
		return Ready{}, err
	}
	denied, err := disallow(provider, opts.DryRun)
	if err != nil {
		return Ready{}, err
	}
	return Ready{
		Provider:        driver.Descriptor().ID,
		Binary:          driver.Binary(),
		Tools:           b.tools,
		Mode:            b.mode,
		DisallowedTools: denied,
	}, nil
}

// Options configure one curation run.
type Options struct {
	// Provider is the value of `memory.agent`.
	Provider string
	// WorkDir is where the child runs, so relative store and anchor paths
	// mean what they mean to agtk.
	WorkDir string
	// Stale asks for a sweep of stale notes rather than the candidate
	// backlog.
	Stale bool
	// DryRun asks the curator to report what it would do and write nothing.
	// It is enforced by withholding every writing tool from the grant, not by
	// asking the model nicely: a run told to hold back but handed the note
	// write grant is one refusal away from editing the store.
	DryRun bool
	// Notes scopes the run to the named notes. It narrows the stamping grant
	// to exactly those names, so a scoped run cannot clear the staleness
	// signal on a note it was not asked to check.
	Notes []string
	// Timeout overrides the default bound.
	Timeout time.Duration
	// Binary pins the executable instead of resolving the provider's name on
	// PATH, so nothing PATH resolves and no repointed symlink can stand in
	// for the CLI that was chosen.
	Binary string
	// CandidatesDir is the staging directory the run may clear. It scopes the
	// deletion grant, so it is required for a run and not merely cosmetic.
	CandidatesDir string
	// NotesDir is the directory the run may author notes in. It scopes the
	// write grant, so it is required for a run and not merely cosmetic.
	NotesDir string
	// AgtkPath is the agtk the curator shells back into to stamp anchors and
	// regenerate the index.
	//
	// It must be the running binary's own path, not the name `agtk`. Consumers
	// install the binary separately from the lockfile-pinned definitions, so
	// whatever PATH resolves may be older than the build that started this run
	// — old enough not to have `memory` at all, in which case the curator's
	// stamping commands fail and it finishes having verified everything and
	// recorded nothing.
	AgtkPath string
	// StoreRoot is the store's `memory.root`, absolute or relative to WorkDir,
	// and empty for the default — the value memory.New takes. Run snapshots the
	// store it names before the child starts and re-reads it after, to check
	// the run's completion report against what is actually on disk. Naming a
	// different store than the grant's NotesDir and CandidatesDir sit in
	// verifies a store the run never touched.
	StoreRoot string
	// Limit narrows the non-stale backlog job description to the oldest N
	// staged candidates by id, so the model is pointed at exactly those rather
	// than at the whole backlog. It is a soft boundary, unlike Notes: it shapes
	// only the prose job description, never the tool grant, so a run that goes
	// beyond the N candidates named is possible and is not itself an error.
	// Zero means unset — the job names the whole backlog, as it always has.
	// Ignored under Stale, whose job names the stale list rather than the
	// candidate backlog.
	Limit int
	// Monitor gives the run its own session. The zero value gives none.
	Monitor provider.Monitor
}

// scope is the narrowing this run's grant gets.
func (o Options) scope() grantScope {
	return grantScope{dryRun: o.DryRun, notes: o.Notes}
}

// backlog reports whether this run is the backlog job: unscoped, unlimited,
// not the stale job and not a dry run. It is the one job pointed at every
// staged candidate, so it is the one verify holds to leaving none staged
// unreported — every other shape may leave a candidate staged by design.
func (o Options) backlog() bool {
	return len(o.Notes) == 0 && o.Limit <= 0 && !o.Stale && !o.DryRun
}

// Result is what a run produced.
type Result struct {
	// Text is the curator's report.
	Text string
	// IsError reports that the CLI declared the turn a failure. The report is
	// still populated and carries the explanation.
	IsError bool
	// Model and CostUSD are what the provider reported, and are zero when it
	// reported nothing.
	Model   string
	CostUSD float64
	// Report is the run's own account of what it resolved, parsed from the
	// completion report every run is required to end on. See completionSchema.
	Report Report
	// Cleared names, by id, every candidate agtk removed after verification
	// because the report resolved it and the run left it in candidates/.
	// Empty when the run deleted every candidate it resolved, and always empty
	// for a dry run or a run that failed verification, neither of which clears
	// anything.
	Cleared []string
	// Unreadable is every candidate in candidates/ that did not parse once the
	// run ended, each an *memory.UnreadableCandidateError naming its file. The
	// curator cannot repair one — its grant only deletes candidates — so each
	// is a finding still waiting on a person, and Run returns an error beside
	// the Result whenever this is non-empty. Clearing never removes one.
	Unreadable []error
	// Compaction is the hit shards agtk folded into the compacted hit record
	// after verification, and the shards it could not read and left in place.
	// Empty for a dry run, for a run that failed verification, and for a store
	// with no shards.
	Compaction memory.Compaction
}

// Report is the curator's completion report: the run's own account of which
// candidates it ruled on and which notes it wrote to, parsed from
// Request.Structured rather than scraped out of prose.
//
// A run that ends without one is refused before this is ever populated — see
// completionSchema and the check in Run — so every Result a caller holds
// carries a Report whose fields, however empty, the run actually reported.
type Report struct {
	// CandidatesResolved names every candidate the run ruled on this pass —
	// promoted, merged or rejected — by id: the filename stem `memory
	// candidates --json` reports as `name`. A candidate whose note was
	// retracted belongs here too, alongside NotesRetracted.
	CandidatesResolved []string
	// NotesRetracted names every note the run deleted outright, because the
	// candidate that named it turned out false. A note merely edited, not
	// deleted, belongs in NotesTouched instead.
	NotesRetracted []string
	// NotesTouched names every note the run created or edited. Each one is
	// expected to have been anchored and re-stamped in the same run — a name
	// here that was not also anchored is a run that edited a note and left
	// its staleness signal lying.
	NotesTouched []string
}

// completionSchema binds a run's final turn to a machine-readable completion
// report, so what a run resolved is parsed rather than scraped out of prose.
// See prompt.md's Report section for what belongs in each field.
var completionSchema = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["candidatesResolved", "notesRetracted", "notesTouched"],
	"properties": {
		"candidatesResolved": {"type": "array", "items": {"type": "string"}},
		"notesRetracted": {"type": "array", "items": {"type": "string"}},
		"notesTouched": {"type": "array", "items": {"type": "string"}}
	}
}`)

// reportWire is the completion report's wire shape, decoded straight off
// Result.Structured.
type reportWire struct {
	CandidatesResolved []string `json:"candidatesResolved"`
	NotesRetracted     []string `json:"notesRetracted"`
	NotesTouched       []string `json:"notesTouched"`
}

// allowedTools is what the curator may do, constructed here rather than
// instructed in markdown.
//
// This is what makes ADR 0003's single-writer rule enforcement for the curator
// rather than an honour system: it is an argv flag, so no settings file can
// widen it.
//
// Both the write grant and the deletion grant are scoped to a named directory
// rather than left bare. Authoring notes and clearing the backlog are the only
// things the curator writes and deletes, and grants that read `Write` or
// `rm *` would let the one agent with a constructed grant touch anything in
// the repo — which is the guarantee this list exists to make, given away in
// its own entries. Both directories are parameters because `memory.root` is
// configurable, so there is no path to hard-code.
func allowedTools(agtk, notesDir, candidatesDir string, opts grantScope) []string {
	if agtk == "" {
		agtk = "agtk"
	}
	// Reading is the whole grant for a dry run. Write, Edit, anchor, index and
	// the deletion of candidates are exactly the operations that change the
	// store, so a preview that keeps any of them is a preview only for as long
	// as the model chooses to make it one.
	//
	// Reading is scoped to the working directory, which is the repository. A
	// bare tool name grants every file the user can read, their credentials
	// included, and a curator writes what it reads into notes that are committed.
	tools := []string{
		"Read(./**)",
		"Grep(./**)",
		"Glob(./**)",
		"Bash(" + agtk + " memory show *)",
		"Bash(" + agtk + " memory candidates*)",
		"Bash(" + agtk + " memory stats*)",
		"Bash(" + agtk + " memory audit*)",
		"Bash(" + agtk + " memory lint*)",
	}
	if opts.dryRun {
		return tools
	}

	// Spelled `Edit(...)`, never `Write(...)`: an Edit rule covers every
	// file-editing tool including Write, while a Write rule is not consulted
	// by the file permission check at all — so a grant written the obvious
	// way names the right path and constrains nothing.
	//
	// An empty directory would compose to a pattern rooted at `/`, which is
	// the widest possible reading of a grant meant to be the narrowest. A
	// caller that names no notes directory gets no write grant at all: the
	// run finishes having promoted nothing, which is visible, rather than the
	// curator holding a licence over the repo nobody meant to give it.
	if notesDir != "" {
		tools = append(tools, "Edit("+editPattern(notesDir)+")")
	}
	tools = append(tools, "Bash("+agtk+" memory index*)")
	tools = append(tools, anchorGrants(agtk, opts.notes)...)

	// The deletion grant is scoped to the candidates directory rather than
	// left as a bare `rm`. Clearing the backlog is the only thing the curator
	// deletes, and a grant that reads `rm *` would let the one agent with a
	// constructed grant remove anything in the repo — which is the guarantee
	// this list exists to make, given away in its last line. The directory is
	// a parameter because `memory.root` is configurable, so there is no path
	// to hard-code.
	//
	// An empty directory would compose to `rm /*`, which is the widest
	// possible reading of a grant meant to be the narrowest. A caller that
	// names no staging directory gets no deletion grant at all: the backlog
	// goes uncleared, which is visible, rather than the curator holding a
	// licence nobody meant to give it.
	if candidatesDir != "" {
		tools = append(tools, "Bash(rm "+candidatesDir+"/*)")
	}
	// Retraction. A note whose claim is simply gone is deleted rather than
	// kept, and the prompt says so — an instruction the grant denies leaves
	// the store asserting something false while the run reports success. Same
	// scoping as the backlog's, and withheld on the same terms when no
	// directory names it.
	if notesDir != "" {
		tools = append(tools, "Bash(rm "+notesDir+"/*)")
	}
	return tools
}

// grantScope is what narrows a run's grant below the full one.
type grantScope struct {
	dryRun bool
	notes  []string
}

// anchorGrants permits stamping.
//
// Stamping is the write that matters most, because `agtk memory anchor` clears
// the one signal saying nobody has checked a claim — so a run scoped to some
// notes must not be able to stamp the others.
//
// A scoped grant names each note exactly, with no trailing wildcard. Note names
// are kebab-case, so a name may be a prefix of another name: a grant reading
// `anchor lockfile-pins*` also permits `anchor lockfile-pins-shas-not-tags`,
// which is a different note the run never checked. The cost of the exact form
// is that a scoped run stamps one note per call, which the prompt says to do.
//
// An unscoped run gets the open grant, since its scope is the store.
func anchorGrants(agtk string, notes []string) []string {
	if len(notes) == 0 {
		return []string{"Bash(" + agtk + " memory anchor*)"}
	}
	grants := make([]string, 0, len(notes))
	for _, n := range notes {
		grants = append(grants, "Bash("+agtk+" memory anchor "+n+")")
	}
	return grants
}

// editPattern renders a directory as the body of an Edit rule matching
// everything beneath it.
//
// An absolute path is doubled at the root — `//tmp/x/**` — because a single
// leading slash is read as relative to the project directory, and a pattern
// that resolves nowhere denies every write including the ones the run exists
// to make.
func editPattern(dir string) string {
	if filepath.IsAbs(dir) {
		return "/" + dir + "/**"
	}
	return dir + "/**"
}

// bound is how one run is confined, in the vocabulary its provider has. The
// two fields are alternatives rather than layers: a provider that takes a
// per-tool allowlist is bounded by the list, and one that does not is bounded
// by a sandbox mode.
type bound struct {
	mode  string
	tools []string
}

// sandboxReadOnly is the mode a provider without a per-tool allowlist is
// confined with. The spelling belongs to the provider package, which asks a
// provider whether it accepts it rather than assuming any CLI's vocabulary.
const sandboxReadOnly = provider.SandboxReadOnly

// confine works out how to bound this run on this provider.
//
// It discovers the vocabulary by asking, never by switching on the provider's
// ID: the narrower grant — the per-tool allowlist — is offered first, and a
// provider with no such vocabulary refuses it with ErrInvalidRequest, which is
// the signal to fall back to a sandbox mode.
//
// A run that writes is refused outright on a provider with no allowlist. The
// widest sandbox that would let it write covers the whole workspace, and
// accepting that would make the store's own notes false: they say the grant is
// what confines the curator and that it is scoped to the notes directory. A
// preview writes nothing, so a read-only sandbox expresses it exactly — more
// tightly, in fact, than withholding tools from a list does.
func confine(p agentic.Provider, tools []string, dryRun bool) (bound, error) {
	granted, err := provider.GrantsTools(p, permissionMode, tools)
	if err != nil {
		return bound{}, fmt.Errorf("%w, so curation cannot be bounded on it", err)
	}
	if granted {
		return bound{mode: permissionMode, tools: tools}, nil
	}

	if !dryRun {
		return bound{}, fmt.Errorf(
			"%s has no per-tool allowlist, so a curation run that writes notes cannot be confined to the store on it; "+
				"re-run with --dry-run, which is bounded by the %q sandbox, or point memory.agent at a provider that grants tools",
			p.Descriptor().ID, sandboxReadOnly)
	}

	if err := provider.AcceptsSandbox(p, sandboxReadOnly); err != nil {
		return bound{}, fmt.Errorf("%s has no per-tool allowlist and %w", p.Descriptor().ID, err)
	}
	return bound{mode: sandboxReadOnly}, nil
}

// disallowedDelegationTools (with the usage state directory, which holds the
// ingest token file, added by disallow) closes delegation on a provider that can deny
// tools outright. AllowedTools alone cannot reach this: a subagent tool needs
// no permission of its own to be spawned, so a curator run with no roster and
// no instruction to delegate is bounded only by whether the child ever gets
// the chance.
var disallowedDelegationTools = []string{"Agent", "Task"}

// disallow works out whether this run may deny delegation tools, in the same
// shape confine works out whether it may grant them: the vocabulary is
// discovered by asking, never by switching on the provider's ID.
//
// A dropped denial fails in the dangerous direction, the same as a dropped
// AllowedTools — the run proceeds with delegation open rather than closed —
// so a real run on a provider with no such vocabulary is refused outright
// rather than let the field silently disappear. A dry run proceeds without
// it: nothing it does reaches a subagent either way, so there is nothing for
// the denial to close.
func disallow(p agentic.Provider, dryRun bool) ([]string, error) {
	if _, ok := p.(agentic.Disallower); !ok {
		if !dryRun {
			return nil, fmt.Errorf(
				"%s cannot deny individual tools, so a curation run cannot be closed against delegating to another agent; "+
					"re-run with --dry-run, or point memory.agent at a provider that can deny tools",
				p.Descriptor().ID)
		}
		return nil, nil
	}
	files, err := usagetoken.DenyTools()
	if err != nil {
		return nil, err
	}
	return append(slices.Clone(disallowedDelegationTools), files...), nil
}

// permissionMode is empty, which passes no mode and leaves the CLI's own
// default in force. Under a constructed grant that is already the behaviour
// this run wants: every tool in AllowedTools proceeds unprompted, and anything
// outside it is denied outright rather than prompted for, because a
// non-interactive run has nobody to ask.
//
// Emphatically not a mode that waives prompting. Those outrank AllowedTools
// rather than combining with it, which would leave the grant above as
// decoration and hollow out the enforcement claim in ADR 0004. `acceptEdits`
// is exactly such a mode for the half of the grant that matters most: it
// approves every file edit anywhere on disk, so the notes directory named in
// the Edit rule stops being a boundary and becomes a comment.
const permissionMode = ""

// Run curates the store and returns the curator's report.
//
// A run that writes is held to its completion report: the store is diffed
// against a snapshot taken before the child started, and a report that does
// not account for the difference in both directions is an error. That error
// comes back beside the populated Result, whose Text is then the curator's own
// account of the run the store contradicts. A report that holds up has every
// candidate it resolved and the run left staged removed, named in
// Result.Cleared. The hit shards are then compacted into the store's hit
// record — see memory.Store.CompactHits — and named in Result.Compaction; a
// dry run and a run the store contradicts compact nothing.
//
// Every run, dry or not, ends by reading candidates/ again: a candidate that
// does not parse is named in Result.Unreadable and fails the run, since
// nothing the curator can do repairs it and a run that passed over it in
// silence would read as a backlog handled.
func Run(ctx context.Context, opts Options) (Result, error) {
	usagetoken.Withhold()
	provider.WithholdCredentials()
	provider, err := newProvider(opts.Provider, opts.Monitor.Session(ctx, opts.Provider, opts.WorkDir))
	if err != nil {
		return Result{}, err
	}

	timeout := opts.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	driverOpts := []agentic.Option{
		agentic.WithWorkDir(opts.WorkDir),
		agentic.WithTimeout(timeout),
	}
	if opts.Binary != "" {
		driverOpts = append(driverOpts, agentic.WithBinary(opts.Binary))
	}
	driver, err := agentic.New(provider, driverOpts...)
	if err != nil {
		return Result{}, err
	}
	if err := driver.Ready(); err != nil {
		return Result{}, err
	}

	b, err := confine(provider, allowedTools(opts.AgtkPath, opts.NotesDir, opts.CandidatesDir, opts.scope()), opts.DryRun)
	if err != nil {
		return Result{}, err
	}
	denied, err := disallow(provider, opts.DryRun)
	if err != nil {
		return Result{}, err
	}

	// Taken before the child starts, since the check afterwards diffs against
	// it. A dry run takes none: its grant writes nothing, so there is nothing
	// on disk to diff.
	store := memory.New(opts.WorkDir, opts.StoreRoot)
	var before snapshot
	if !opts.DryRun {
		if before, err = takeSnapshot(store); err != nil {
			return Result{}, err
		}
	}

	res, err := driver.Run(ctx, agentic.Request{
		Prompt:          task(opts, store),
		AllowedTools:    b.tools,
		DisallowedTools: denied,
		PermissionMode:  b.mode,
		WorkDir:         opts.WorkDir,
		Schema:          completionSchema,
	})
	if err != nil {
		return Result{}, err
	}
	// Checked ahead of and independent of IsError: a schema-bound run with no
	// payload already comes back with IsError set, on the one provider that
	// forces the verdict itself — but relaying that would report a generic
	// failure and lose the one fact that actually explains it, and a provider
	// that does not force the verdict would otherwise slip an empty Report
	// past this into a Result nothing populated.
	if res.Structured == nil {
		return Result{}, fmt.Errorf(
			"curator: run produced no completion report; nothing says what it resolved (is_error=%v): %s",
			res.IsError, strings.TrimSpace(res.Text))
	}
	var wire reportWire
	if err := json.Unmarshal(res.Structured, &wire); err != nil {
		return Result{Text: strings.TrimSpace(res.Text), IsError: res.IsError, Model: res.Model, CostUSD: res.Usage.CostUSD},
			fmt.Errorf("curator: run produced a completion report that does not parse: %w", err)
	}
	result := Result{
		Text:    strings.TrimSpace(res.Text),
		IsError: res.IsError,
		Model:   res.Model,
		CostUSD: res.Usage.CostUSD,
		Report: Report{
			CandidatesResolved: wire.CandidatesResolved,
			NotesRetracted:     wire.NotesRetracted,
			NotesTouched:       wire.NotesTouched,
		},
	}
	// A report is the run's account of itself, and a run that stopped part-way
	// or skipped a step reports as confidently as one that finished. Only the
	// store says which it was. Clearing follows only a report that held up, so
	// a run the store contradicts leaves every candidate where it was.
	//
	// Unreadable candidates are read ahead of verification so they reach the
	// caller whichever way it goes, are not held against a backlog run as
	// leftovers it failed to rule on, and are withheld from clearing: a report
	// naming one as resolved cannot have ruled on a finding nobody could parse.
	_, result.Unreadable = store.LoadCandidates()
	if !opts.DryRun {
		if err := verify(store, before, result.Report, opts.backlog(), result.Unreadable); err != nil {
			return result, err
		}
		result.Cleared, err = clearResolved(store, withoutUnreadable(before, result.Unreadable), result.Report)
		if err != nil {
			return result, err
		}
		// Every job shape compacts, since the hit record grows with reads rather
		// than with the backlog. It is filing, done here rather than by the
		// model: which reads were recorded is already on disk, and summing them
		// takes no judgement.
		result.Compaction, err = store.CompactHits()
		if err != nil {
			return result, fmt.Errorf("curator: compact the hit record: %w", err)
		}
	}
	if len(result.Unreadable) > 0 {
		return result, unreadableErr(result.Unreadable)
	}
	return result, nil
}

// withoutUnreadable is s with every unreadable candidate's id removed from its
// candidates, so nothing handed it can reach those files.
func withoutUnreadable(s snapshot, unreadable []error) snapshot {
	if len(unreadable) == 0 {
		return s
	}
	out := snapshot{notes: s.notes, candidates: make(map[string]bool, len(s.candidates))}
	for id := range s.candidates {
		out.candidates[id] = true
	}
	for _, err := range unreadable {
		var bad *memory.UnreadableCandidateError
		if errors.As(err, &bad) {
			delete(out.candidates, strings.TrimSuffix(filepath.Base(bad.File), memory.NoteExt))
		}
	}
	return out
}

// unreadableErr is the error a run that ends with unreadable candidates
// returns. It names each file but not its parse error: the caller prints
// Result.Unreadable in full, and `agtk memory lint` reports the same errors.
func unreadableErr(unreadable []error) error {
	names := make([]string, 0, len(unreadable))
	for _, err := range unreadable {
		var bad *memory.UnreadableCandidateError
		if errors.As(err, &bad) {
			names = append(names, filepath.Base(bad.File))
			continue
		}
		names = append(names, err.Error())
	}
	return fmt.Errorf(
		"curator: candidates/ holds %s the curator cannot repair (%s); "+
			"fix the frontmatter `agtk memory lint` reports for each, then re-run curate",
		countCandidates(len(unreadable), "unreadable"), strings.Join(names, ", "))
}

// countCandidates spells n candidates, described by adj, with the noun
// agreeing with the count.
func countCandidates(n int, adj string) string {
	if n == 1 {
		return "1 " + adj + " candidate"
	}
	return strconv.Itoa(n) + " " + adj + " candidates"
}

// task is the instruction the run itself receives. It says which of the two
// jobs to do and which binary to do it with, and carries the curator's whole
// content policy: the embedded prompt is prepended ahead of the job on every
// provider. It cannot simply be dropped: a run given the job and none of the
// rules would promote candidates without the quality bar, the anchoring rule
// or the single-writer discipline that make it curation rather than filing.
//
// The path is spelled out because the prompt speaks of `agtk` generically while
// the grant permits exactly one executable. A curator that reached for the bare
// name would be denied by its own grant, and — worse — the `agtk` on PATH may
// predate the memory subsystem entirely, so the reach would fail even if it
// were allowed.
//
// store is read only to resolve Limit to the ids it names — the job text names
// them explicitly rather than pointing the model at the backlog generically.
func task(opts Options, store *memory.Store) string {
	agtk := opts.AgtkPath
	if agtk == "" {
		agtk = "agtk"
	}
	preamble := prompt + "\n\n---\n\nThose are your instructions. "
	preamble += "Use `" + agtk +
		"` for every agtk command — that exact path, never the bare name `agtk`, which may " +
		"resolve to an older build without the `memory` subcommand and is not in your tool grant. "

	var job string
	switch {
	case opts.Stale:
		job = "Sweep the memory store's stale notes: run `" + agtk +
			" memory audit --json` for the list, then re-check each stale note's claim against " +
			"the code its pointers name and update, re-stamp or reject it. "
	case opts.Limit > 0:
		ids, unreadable := limitedCandidateIDs(store, opts.Limit)
		if len(ids) == 0 {
			job = "The backlog has no candidate you can curate. There is nothing to curate this run. "
		} else {
			job = "Curate exactly these " + strconv.Itoa(len(ids)) + " staged candidates, the oldest in the " +
				"backlog: " + strings.Join(ids, ", ") + ". Leave every other candidate alone. "
		}
		if len(unreadable) > 0 {
			job += "The backlog also holds " + countCandidates(len(unreadable), "unreadable") +
				", not counted among these; leave them alone, since agtk reports them after your run. "
		}
	default:
		job = "Curate the memory store's staged candidates: run `" + agtk +
			" memory candidates --json` for the backlog. "
	}

	if len(opts.Notes) > 0 {
		job += "Consider only these notes and the candidates targeting them: " +
			strings.Join(opts.Notes, ", ") + ". Leave every other note and candidate alone. "
	}

	if opts.DryRun {
		// The confinement already makes this true, so the sentence is not what
		// makes the run safe. It is what stops the curator spending its budget
		// discovering that one refusal at a time, and reporting a denial where
		// a preview was asked for. Phrased without naming a mechanism because
		// there are two: a withheld tool grant, or a read-only sandbox.
		job += "This is a dry run: report what you would promote, merge, reject or " +
			"re-stamp, and why, but write nothing. Writing is not available to you. " +
			"Do not stamp anchors, regenerate the index or delete candidates. "
	}

	return preamble + job
}

// limitedCandidateIDs names the oldest at most n staged candidates by id,
// ascending by filename — the store's candidate filenames are date-prefixed,
// so filename order is age order. A candidate that fails to parse is never
// named and never counts towards n, since the curator cannot rule on it; it is
// returned in unreadable instead, as LoadCandidates reported it. Fewer than n
// staged candidates names however many exist; it never pads.
func limitedCandidateIDs(store *memory.Store, n int) (ids []string, unreadable []error) {
	candidates, unreadable := store.LoadCandidates()
	if n > len(candidates) { // [lydite:exclude_from_mutation][n == len(candidates) reassigns n to the value it already holds, so > and >= clamp identically; no observable output differs]
		n = len(candidates)
	}
	ids = make([]string, 0, n)
	for _, c := range candidates[:n] {
		ids = append(ids, c.Stem())
	}
	return ids, unreadable
}

// newProvider resolves `memory.agent` to a provider, naming the setting in its
// refusal so the fix is where the reader is looking.
func newProvider(name string, session provider.Session) (agentic.Provider, error) {
	if name == "" {
		return nil, ErrNoProvider
	}
	p, err := provider.New(name, session)
	if err != nil {
		return nil, fmt.Errorf("memory.agent %v", err)
	}
	return p, nil
}
