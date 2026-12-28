package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/memory"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

// jsonVersion is the schema version emitted by every --json output of
// the agtk CLI. Increment when shapes change in a non-additive way.
const jsonVersion = 1

// writeJSON pretty-prints v to env.Stdout with a trailing newline.
func writeJSON(env *Env, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	if _, err := fmt.Fprintln(env.Stdout, string(raw)); err != nil {
		return err
	}
	return nil
}

// writeSafeJSON is writeJSON for a report that quotes content nobody has
// reviewed. encoding/json leaves DEL and the C1 controls raw, and a terminal
// showing the output could act on them, so they are written as \u escapes.
func writeSafeJSON(env *Env, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	_, err = fmt.Fprintln(env.Stdout, termsafe.JSONControls(string(raw)))
	return err
}

// ===== plan =====

type planJSON struct {
	Version     int          `json:"version"`
	Sources     []sourceJSON `json:"sources"`
	Definitions []defJSON    `json:"definitions"`
	Diagnostics []diagJSON   `json:"diagnostics"`
}

type sourceJSON struct {
	URL  string `json:"url"`
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Kind string `json:"kind"`
	// Default is set by a lockfile row only.
	Default bool `json:"default,omitempty"`
}

type defJSON struct {
	Category  string `json:"category"`
	Name      string `json:"name"`
	Stack     string `json:"stack"`
	SourceURL string `json:"source_url"`
	SourceRef string `json:"source_ref"`
	EntryPath string `json:"entry_path"`
}

type diagJSON struct {
	Kind      string `json:"kind"`
	Message   string `json:"message"`
	Category  string `json:"category,omitempty"`
	Name      string `json:"name,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
	StackName string `json:"stack_name,omitempty"`
}

func planToJSON(p *resolver.Plan) planJSON {
	out := planJSON{Version: jsonVersion}
	for _, s := range p.Sources {
		out.Sources = append(out.Sources, sourceJSON{
			URL: s.URL, Ref: s.Ref, SHA: s.SHA, Kind: s.Kind.String(),
		})
	}
	for _, d := range p.Definitions {
		out.Definitions = append(out.Definitions, defJSON{
			Category:  string(d.Category),
			Name:      d.Name,
			Stack:     d.StackName,
			SourceURL: d.SourceURL,
			SourceRef: d.SourceRef,
			EntryPath: d.EntryPath,
		})
	}
	for _, d := range p.Diagnostics {
		out.Diagnostics = append(out.Diagnostics, diagJSON{
			Kind:      d.Kind.String(),
			Message:   d.Message,
			Category:  string(d.Category),
			Name:      d.Name,
			SourceURL: d.SourceURL,
			StackName: d.StackName,
		})
	}
	return out
}

// ===== lock =====

type lockJSON struct {
	Version  int            `json:"version"`
	Action   string         `json:"action"` // wrote | unchanged | drift
	Path     string         `json:"path"`
	Lockfile *lockfileJSONT `json:"lockfile,omitempty"`
	Drift    string         `json:"drift,omitempty"`
}

type lockfileJSONT struct {
	Version int          `json:"version"`
	Sources []sourceJSON `json:"sources"`
}

func lockfileJSON(lf *lockfile.Lockfile) *lockfileJSONT {
	out := &lockfileJSONT{Version: lf.Version}
	for _, s := range lf.Sources {
		out.Sources = append(out.Sources, sourceJSON{
			URL: s.URL, Ref: s.Ref, SHA: s.SHA, Default: s.Default,
		})
	}
	return out
}

func writeLockJSON(env *Env, v lockJSON) error {
	return writeJSON(env, v)
}

// ===== status =====

type statusJSON struct {
	Version int       `json:"version"`
	Clean   bool      `json:"clean"`
	Drift   driftJSON `json:"drift"`
}

type driftJSON struct {
	ConfigVsLockfile []string `json:"config_vs_lockfile"`
	LockfileVsCache  []string `json:"lockfile_vs_cache"`
	Render           []string `json:"render"`
}

// ===== memory =====

type memoryIndexJSON struct {
	Version int    `json:"version"`
	Path    string `json:"path"`
	Notes   int    `json:"notes"`
	Changed bool   `json:"changed"`
}

type memoryCurateCheckJSON struct {
	Version         int      `json:"version"`
	Provider        string   `json:"provider"`
	Binary          string   `json:"binary"`
	Mode            string   `json:"mode"`
	Tools           []string `json:"tools"`
	DisallowedTools []string `json:"disallowed_tools"`
}

type memoryCurateJSON struct {
	Version int  `json:"version"`
	Stale   bool `json:"stale"`
	// Failed is true for the curator's own verdict on its turn and for a
	// verification failure the store caught after the fact; either way the
	// report is populated and carries the reason.
	Failed  bool    `json:"failed"`
	Model   string  `json:"model,omitempty"`
	CostUSD float64 `json:"cost_usd,omitempty"`
	Report  string  `json:"report"`
}

type memoryCandidatesJSON struct {
	Version int    `json:"version"`
	Path    string `json:"path"`
	// Staged counts every file in the directory, readable or not, the same
	// way `stats` counts them. A curator comparing it against len(candidates)
	// can tell "the backlog is empty" from "I could not read three of them".
	Staged int `json:"staged"`
	// Candidates is never null: a curator reading this iterates it, and an
	// empty backlog is the ordinary case rather than an absent field.
	Candidates []memoryCandidateJSON `json:"candidates"`
	// Unreadable is never null for the same reason. A candidate that does not
	// parse is still a finding somebody staged, and dropping it silently is
	// the loss this command exists to surface.
	Unreadable []string `json:"unreadable"`
}

func unreadableJSONEntries(errs []error) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Error())
	}
	return out
}

type memoryCandidateJSON struct {
	Name  string   `json:"name"`
	File  string   `json:"file"`
	About string   `json:"about"`
	Saw   []string `json:"saw,omitempty"`
	// Targets and Verdict travel together: a verdict is a statement about the
	// note named here, never about the finding itself.
	Targets string   `json:"targets,omitempty"`
	Verdict string   `json:"verdict,omitempty"`
	Body    string   `json:"body"`
	Issues  []string `json:"issues,omitempty"`
}

func candidateJSONEntries(env *Env, candidates []*memory.Candidate) []memoryCandidateJSON {
	out := make([]memoryCandidateJSON, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, memoryCandidateJSON{
			Name:    c.Stem(),
			File:    relToWork(env, c.File),
			About:   c.About,
			Saw:     c.Saw,
			Targets: c.Targets,
			Verdict: string(c.Verdict),
			Body:    strings.TrimSpace(c.Body),
			Issues:  c.CandidateIssues(),
		})
	}
	return out
}

type memoryAnchorJSON struct {
	Version int                    `json:"version"`
	Notes   []memoryAnchorNoteJSON `json:"notes"`
}

type memoryAnchorNoteJSON struct {
	Name    string                `json:"name"`
	Changed bool                  `json:"changed"`
	Anchors []memoryAnchorRowJSON `json:"anchors"`
	Missing []string              `json:"missing,omitempty"`
}

type memoryAnchorRowJSON struct {
	Path string `json:"path"`
	Glob bool   `json:"glob"`
	Blob string `json:"blob,omitempty"`
	// Missing marks an anchor whose path resolved to nothing; Blob and
	// Matches then carry the values kept from the previous stamp.
	Missing bool `json:"missing,omitempty"`
	Matches int  `json:"matches,omitempty"`
}

type memoryAuditJSON struct {
	Version int                   `json:"version"`
	Notes   int                   `json:"notes"`
	Stale   []memoryAuditNoteJSON `json:"stale"`
}

type memoryAuditNoteJSON struct {
	Name   string            `json:"name"`
	Drifts []memoryDriftJSON `json:"drifts"`
}

type memoryDriftJSON struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Pattern string `json:"pattern,omitempty"`
	// Was and Now are blob hashes and nothing else; a reason an anchor
	// could not be evaluated goes in Detail, so consumers never have to
	// tell a hash from an error message.
	Was    string `json:"was,omitempty"`
	Now    string `json:"now,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type memoryLintJSON struct {
	Version int               `json:"version"`
	Notes   int               `json:"notes"`
	Issues  []memoryIssueJSON `json:"issues"`
}

type memoryIssueJSON struct {
	File    string `json:"file,omitempty"`
	Note    string `json:"note,omitempty"`
	Message string `json:"message"`
}

type memoryShowJSON struct {
	Version     int      `json:"version"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Confidence  string   `json:"confidence"`
	Description string   `json:"description"`
	Stale       bool     `json:"stale"`
	Anchors     []string `json:"anchors"`
	Body        string   `json:"body"`
}

type memoryStatsJSON struct {
	Version int `json:"version"`
	// Root and ProjectRoot are reported so an agent does not have to
	// re-derive store resolution from the manifest: `memory.root` set in a
	// stack reached through extends: is deliberately ignored, so a grep over
	// YAML gets a different answer than agtk does.
	//
	// Root is the store; ProjectRoot is what anchor paths resolve against.
	// They are normally different directories — `memory.root: .` is the case
	// that collapses them — so an anchor resolves against ProjectRoot either
	// way. --source changes where each is derived from, not whether they
	// differ. Both go through relToWork, which falls back to an absolute
	// path when the target is not below WorkDir.
	Root         string         `json:"root"`
	ProjectRoot  string         `json:"project_root"`
	Notes        int            `json:"notes"`
	ByKind       map[string]int `json:"by_kind"`
	ByConfidence map[string]int `json:"by_confidence"`
	Anchors      int            `json:"anchors"`
	AnchoredFile int            `json:"anchored_files"`
	Stale        int            `json:"stale"`
	Candidates   int            `json:"candidates"`
	// IndexBytes is the tax: what an explorer loads before it has decided any
	// note is relevant. Reported beside HitRate so a consumer reading this
	// has both halves of the ledger without a second call.
	IndexBytes int64 `json:"index_bytes"`
	Hits       int   `json:"hits"`
	NotesHit   int   `json:"notes_hit"`
	// HitRate is computed over the compacted file, the shards and the local
	// log together. With Shards zero and Compacted false every hit comes
	// from the gitignored log, so the rate covers this checkout alone: a
	// fresh clone reports zero reads over a store that is heavily used
	// elsewhere, and a consumer that treats that as a property of the store
	// reads it as evidence to prune.
	HitRate float64 `json:"hit_rate"`
	// Cold names the notes with no recorded hit, sorted. It is the actionable
	// form of a low HitRate, and carries the same scope.
	Cold     []string `json:"cold"`
	FirstHit string   `json:"first_hit,omitempty"`
	LastHit  string   `json:"last_hit,omitempty"`
	// LocalHits is the part of Hits still in the gitignored log, seen by no
	// other checkout until `agtk memory hits fold` writes it to a shard.
	LocalHits int `json:"local_hits"`
	// Shards and Compacted say which committed hit records were read.
	Shards    int  `json:"shards"`
	Compacted bool `json:"compacted"`
	// UnreadableHits names each committed hit record, a shard or the compacted
	// file, that could not be read. Hits, NotesHit, HitRate and Cold exclude
	// its reads, so a note read only there appears cold and looks prunable
	// while the counts look complete. Never null: an empty array says every
	// record was read.
	UnreadableHits []string `json:"unreadable_hits"`
}

func anchorJSONNotes(results []memory.StampResult) []memoryAnchorNoteJSON {
	out := make([]memoryAnchorNoteJSON, 0, len(results))
	for _, r := range results {
		rows := make([]memoryAnchorRowJSON, 0, len(r.Anchors))
		for _, a := range r.Anchors {
			rows = append(rows, memoryAnchorRowJSON{
				Path: a.Path, Glob: a.IsGlob, Blob: a.Blob, Missing: a.Missing, Matches: a.Matches,
			})
		}
		out = append(out, memoryAnchorNoteJSON{Name: r.Name, Changed: r.Changed, Anchors: rows, Missing: r.Missing})
	}
	return out
}

func auditJSONNotes(audits []memory.NoteAudit) []memoryAuditNoteJSON {
	out := make([]memoryAuditNoteJSON, 0, len(audits))
	for _, a := range audits {
		drifts := make([]memoryDriftJSON, 0, len(a.Drifts))
		for _, d := range a.Drifts {
			drifts = append(drifts, memoryDriftJSON{
				Kind: string(d.Kind), Path: d.Path, Pattern: d.Pattern,
				Was: d.Was, Now: d.Now, Detail: d.Detail,
			})
		}
		out = append(out, memoryAuditNoteJSON{Name: a.Name, Drifts: drifts})
	}
	return out
}

func lintJSONIssues(env *Env, issues []memory.Issue) []memoryIssueJSON {
	out := make([]memoryIssueJSON, 0, len(issues))
	for _, i := range issues {
		file := ""
		if i.File != "" {
			file = relToWork(env, i.File)
		}
		out = append(out, memoryIssueJSON{File: file, Note: i.Note, Message: i.Message})
	}
	return out
}

func statsJSON(env *Env, store *memory.Store, st memory.Stats) memoryStatsJSON {
	out := memoryStatsJSON{
		Version:      jsonVersion,
		Root:         relToWork(env, store.Root),
		ProjectRoot:  relToWork(env, store.ProjectRoot),
		Notes:        st.Notes,
		ByKind:       map[string]int{},
		ByConfidence: map[string]int{},
		Anchors:      st.Anchors,
		AnchoredFile: st.AnchoredFile,
		Stale:        st.Stale,
		Candidates:   st.Candidates,
		IndexBytes:   st.IndexBytes,
		Hits:         st.Hits,
		NotesHit:     st.NotesHit,
		HitRate:      st.HitRate,
		Cold:         st.Cold,
		LocalHits:    st.LocalHits,
		Shards:       st.Shards,
		Compacted:    st.Compacted,

		UnreadableHits: unreadableJSONEntries(st.UnreadableHits),
	}
	if out.Cold == nil {
		// A JSON consumer branching on this must not have to distinguish null
		// from empty to learn that every note has been read.
		out.Cold = []string{}
	}
	for k, n := range st.ByKind {
		out.ByKind[string(k)] = n
	}
	for c, n := range st.ByConfidence {
		out.ByConfidence[string(c)] = n
	}
	if !st.FirstHit.IsZero() {
		out.FirstHit = st.FirstHit.Format(time.RFC3339)
		out.LastHit = st.LastHit.Format(time.RFC3339)
	}
	return out
}

// ===== code review =====

type reviewOutJSON struct {
	Version    int    `json:"version"`
	Manifest   string `json:"manifest"`
	Range      string `json:"range"`
	Base       string `json:"base"`
	OriginBase string `json:"origin_base"`
	// RulesBase is the commit the rules were read at when the change is compared
	// with an unmerged branch.
	RulesBase    string          `json:"rules_base,omitempty"`
	Panel        string          `json:"panel"`
	Available    bool            `json:"available"`
	Reason       string          `json:"reason,omitempty"`
	Blocked      bool            `json:"blocked,omitempty"`
	FallbackFrom string          `json:"fallback_from,omitempty"`
	Partial      bool            `json:"partial"`
	Findings     []findingJSON   `json:"findings"`
	Good         []string        `json:"good,omitempty"`
	Runs         []runReportJSON `json:"runs"`
	Skipped      []skippedJSON   `json:"skipped,omitempty"`
	Notes        []string        `json:"notes,omitempty"`
	// StackNotes are the Stacks' notes among Notes, each with the Stack it
	// came from and the commit that Stack is pinned at.
	StackNotes []stackNoteJSON `json:"stack_notes,omitempty"`
	// MissingIncludes are documents an applied note includes that the origin
	// base does not hold, each naming the note.
	MissingIncludes []string `json:"missing_includes,omitempty"`
	Discarded       []string `json:"discarded_judge_ids,omitempty"`
	Reattached      []string `json:"reattached_injection_ids,omitempty"`
	// ReattachedUnverified are unverified findings the judge dropped without
	// naming a finding it merged them into, which agtk put back as they stood.
	ReattachedUnverified []string `json:"reattached_unverified_ids,omitempty"`
	Dropped              int      `json:"dropped_by_validator"`
	// Rejected are the findings Dropped counts, each with the validator's
	// disproof. Never omitted, so a consumer reads an empty list rather than
	// telling absent from none.
	Rejected []rejectedJSON `json:"rejected"`
	// Validates reports whether the panel asked for its findings to be
	// validated in this context. Validated false beside Validates true is a
	// validator that did not answer; beside Validates false it is the panel's
	// own choice.
	Validates bool `json:"validates"`
	// Validated is false when nothing checked the findings: the panel does not
	// validate, or no validator run answered.
	Validated bool `json:"validated"`
	// Refused counts the findings refused for stating no failure scenario or
	// quoting no evidence.
	Refused  int          `json:"refused"`
	Reported reportedJSON `json:"reported"`
	CostUSD  float64      `json:"cost_usd"`
}

// reportedJSON is every finding the review still reports, the ones no other
// list carries included. A fingerprint absent from Findings says something
// only when Vouched is true; Reason says why it is not.
type reportedJSON struct {
	Vouched  bool                  `json:"vouched"`
	Reason   string                `json:"reason,omitempty"`
	Findings []reportedFindingJSON `json:"findings"`
}

type reportedFindingJSON struct {
	Fingerprint string `json:"fingerprint"`
	Severity    string `json:"severity"`
}

func reportedRow(r reviewrun.Reported) reportedJSON {
	out := reportedJSON{Vouched: r.Vouched, Reason: r.Reason, Findings: []reportedFindingJSON{}}
	for _, f := range r.Findings {
		out.Findings = append(out.Findings, reportedFindingJSON{Fingerprint: f.Fingerprint, Severity: string(f.Severity)})
	}
	return out
}

// rejectedJSON is one finding a validator rejected, beside the disproof that
// rejected it.
type rejectedJSON struct {
	findingJSON
	Disproof string `json:"disproof"`
}

type findingJSON struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Reviewer    string `json:"reviewer"`
	Path        string `json:"path"`
	StartLine   *int   `json:"start_line"`
	EndLine     *int   `json:"end_line"`
	Category    string `json:"category"`
	Severity    string `json:"severity"`
	// FiledSeverity is the severity an unverified finding was filed at,
	// before it was lowered one step to Severity.
	FiledSeverity string `json:"filed_severity,omitempty"`
	Confidence    string `json:"confidence,omitempty"`
	// Origin is introduced or preexisting, judged against the review's
	// origin base.
	Origin          string `json:"origin"`
	Issue           string `json:"issue"`
	FailureScenario string `json:"failure_scenario"`
	Evidence        string `json:"evidence"`
	Suggestion      string `json:"suggestion,omitempty"`
	Corroboration   int    `json:"corroboration"`
	Verdict         string `json:"verdict,omitempty"`
	VerdictReason   string `json:"verdict_reason,omitempty"`
	// Unverified is never omitted: a consumer counting what a validator
	// confirmed must not have to tell absent from false.
	Unverified bool `json:"unverified"`
	// NotValidated means a validator was asked and gave no usable answer.
	NotValidated bool `json:"not_validated,omitempty"`
}

// findingRow renders one finding. Shared by every command that emits findings,
// so a consumer reads the same shape whether the review was printed or posted.
func findingRow(f reviewrun.Finding) findingJSON {
	row := findingJSON{
		ID: f.ID, Fingerprint: f.Fingerprint(), Reviewer: f.Reviewer,
		Path: f.Path, StartLine: f.StartLine, EndLine: f.EndLine,
		Category: f.Category, Severity: string(f.Severity), Confidence: f.Confidence,
		Origin: string(f.Origin),
		Issue:  f.Issue, FailureScenario: f.FailureScenario,
		Evidence: f.Evidence, Suggestion: f.Suggestion,
		Corroboration: f.Corroboration,
		Unverified:    f.Unverified(), NotValidated: f.NotValidated,
	}
	if f.Verdict != nil {
		row.Verdict = f.Verdict.Verdict
		row.VerdictReason = f.Verdict.Reason
	}
	if f.Unverified() {
		row.FiledSeverity = string(f.FiledSeverity)
	}
	return row
}

type runReportJSON struct {
	Label     string `json:"label"`
	Role      string `json:"role"`
	Provider  string `json:"provider"`
	Model     string `json:"model,omitempty"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Findings  int    `json:"findings"`
	// Refused counts the findings this run filed and agtk refused for stating
	// no failure scenario or quoting no evidence.
	Refused int `json:"refused,omitempty"`
	// Attacks are what the run says it tried, and how each ended.
	Attacks []string `json:"attacks,omitempty"`
	CostUSD float64  `json:"cost_usd"`
}

type skippedJSON struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// reviewJSON renders a finished review.
//
// The fingerprint is emitted alongside the id because they answer different
// questions: the id is what the judge was asked about in this run and means
// nothing outside it, and the fingerprint is what identifies the finding on a
// later review of the same change.
func reviewJSON(r *reviewrun.Review) reviewOutJSON {
	out := reviewOutJSON{
		Version:         jsonVersion,
		Manifest:        r.Manifest,
		Range:           r.Range,
		Base:            r.Base,
		OriginBase:      r.OriginBase,
		RulesBase:       r.RulesBase,
		Panel:           r.Panel,
		Available:       r.Available,
		Reason:          r.Reason,
		Blocked:         r.Blocked,
		FallbackFrom:    r.FallbackFrom,
		Partial:         r.Partial(),
		Findings:        []findingJSON{},
		Runs:            []runReportJSON{},
		Good:            r.Good,
		Notes:           r.Notes,
		StackNotes:      stackNotesJSON(r.StackNotes),
		MissingIncludes: r.MissingIncludes,
		Discarded:       r.DiscardedIDs,
		Reattached:      r.ReattachedIDs,
		Dropped:         r.DroppedByValidator,
		CostUSD:         r.CostUSD,

		ReattachedUnverified: r.ReattachedUnverifiedIDs,
		Rejected:             []rejectedJSON{},
		Validates:            r.Validates,
		Validated:            r.Validated,
		Refused:              r.Refused(),
		Reported:             reportedRow(r.Reported),
	}
	for _, f := range r.Rejected {
		row := rejectedJSON{findingJSON: findingRow(f)}
		if f.Verdict != nil {
			row.Disproof = f.Verdict.Reason
		}
		out.Rejected = append(out.Rejected, row)
	}
	for _, f := range r.Findings {
		out.Findings = append(out.Findings, findingRow(f))
	}
	for _, run := range r.Reports {
		out.Runs = append(out.Runs, runReportJSON{
			Label: run.Label, Role: run.Role, Provider: run.Provider, Model: run.Model,
			Available: run.Report.Available, Reason: run.Report.Reason,
			Findings: run.Report.Count(), CostUSD: run.CostUSD,
			Refused: run.Report.Refused, Attacks: run.Report.Attacks,
		})
	}
	for _, s := range r.Skipped {
		out.Skipped = append(out.Skipped, skippedJSON{Path: s.Path, Reason: s.Reason})
	}
	return out
}

type reviewPlanJSON struct {
	Version         int              `json:"version"`
	Manifest        string           `json:"manifest"`
	Range           string           `json:"range"`
	Base            string           `json:"base"`
	OriginBase      string           `json:"origin_base"`
	RulesBase       string           `json:"rules_base,omitempty"`
	Panel           string           `json:"panel"`
	Root            string           `json:"review_root"`
	WorkDir         string           `json:"review_workdir"`
	Notes           []string         `json:"notes,omitempty"`
	StackNotes      []stackNoteJSON  `json:"stack_notes,omitempty"`
	MissingIncludes []string         `json:"missing_includes,omitempty"`
	Runs            []plannedRunJSON `json:"runs"`
}

// stackNoteJSON is one Stack's note that applied. StackURL and StackSHA are
// empty for a Stack in the repo's own tree, which is read at the origin base.
type stackNoteJSON struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	StackURL  string `json:"stack_url,omitempty"`
	StackPath string `json:"stack_path"`
	StackSHA  string `json:"stack_sha,omitempty"`
}

func stackNotesJSON(notes []reviewrun.AppliedStackNote) []stackNoteJSON {
	var out []stackNoteJSON
	for _, n := range notes {
		out = append(out, stackNoteJSON{
			Name: n.Name, Path: n.Path,
			StackURL: n.Stack.URL, StackPath: n.Stack.Path, StackSHA: n.Stack.SHA,
		})
	}
	return out
}

type plannedRunJSON struct {
	Label    string `json:"label"`
	Role     string `json:"role"`
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Prompt   string `json:"prompt"`
}

// planRunJSON renders what a review would do, prompts included: a preview that
// withheld them would not be a preview of what gets sent.
func planRunJSON(p *reviewrun.Plan) reviewPlanJSON {
	out := reviewPlanJSON{
		Version:         jsonVersion,
		Manifest:        p.Manifest,
		Range:           p.Range,
		Base:            p.Base,
		OriginBase:      p.OriginBase,
		RulesBase:       p.RulesBase,
		Panel:           p.Panel,
		Root:            p.Material.Root.Code,
		WorkDir:         p.Material.Root.Work,
		Notes:           p.Material.NotePaths(),
		StackNotes:      stackNotesJSON(p.Material.AppliedStackNotes()),
		MissingIncludes: p.MissingIncludes,
		Runs:            []plannedRunJSON{},
	}
	for _, r := range p.Runs {
		out.Runs = append(out.Runs, plannedRunJSON{
			Label: r.Label, Role: r.Role, Provider: r.Provider, Model: r.Model, Prompt: r.Prompt,
		})
	}
	return out
}

// ===== code review: panels and explain =====

// panelJSON is one panel as a caller choosing a depth needs to see it: what
// it is for and what it spends, under the name --panel accepts.
type panelJSON struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Reviewers   []string `json:"reviewers"`
	Quorum      int      `json:"quorum"`
	// Solo names the reviewers that run once whatever the quorum, so Runs
	// is not Reviewers × Quorum whenever it is non-empty.
	Solo []string `json:"solo"`
	Runs int      `json:"runs"`
	// DefaultFor names the contexts that start from this panel.
	DefaultFor []string `json:"default_for"`
}

type panelsOutJSON struct {
	Version  int         `json:"version"`
	Manifest string      `json:"manifest"`
	Context  string      `json:"context"`
	Panels   []panelJSON `json:"panels"`
	// RulesBase is the commit the manifest was read at when the caller named
	// one.
	RulesBase string `json:"rules_base,omitempty"`
}

// panelsJSON lists the panels a manifest declares, shallowest first.
func panelsJSON(manifest string, ctx review.Context, m *review.Manifest) panelsOutJSON {
	out := panelsOutJSON{
		Version:  jsonVersion,
		Manifest: manifest,
		Context:  string(ctx),
		Panels:   []panelJSON{},
	}
	for _, name := range panelsByDepth(m) {
		out.Panels = append(out.Panels, panelToJSON(m, name))
	}
	return out
}

func panelToJSON(m *review.Manifest, name string) panelJSON {
	panel := m.Panels[name]
	reviewers := panel.Reviewers
	if reviewers == nil {
		reviewers = []string{}
	}
	solo := panel.Solo
	if solo == nil {
		solo = []string{}
	}
	return panelJSON{
		Name:        name,
		Description: panel.Description,
		Reviewers:   reviewers,
		Quorum:      panel.EffectiveQuorum(),
		Solo:        solo,
		Runs:        panel.Cost(),
		DefaultFor:  defaultFor(m, name),
	}
}

// explainOutJSON is the panel decision, structured: everything the prose form
// prints, in the same order it prints it.
//
// The default and the resulting panel are whole panels rather than names,
// because a caller reading this is deciding whether to run something else,
// and that choice is made on what a panel is for and what it spends.
type explainOutJSON struct {
	Version    int               `json:"version"`
	Manifest   string            `json:"manifest"`
	Range      string            `json:"range"`
	Change     changeJSON        `json:"change"`
	Context    string            `json:"context"`
	Default    panelJSON         `json:"default"`
	Fired      []firedRuleJSON   `json:"fired"`
	Skipped    []skippedRuleJSON `json:"skipped"`
	Panel      panelJSON         `json:"panel"`
	Overridden bool              `json:"overridden"`
	Validates  bool              `json:"validates"`
	// ValidationReason says which of the context or the panel asked for
	// validation, and is empty when nothing did. Always present, like every
	// other field here: a consumer reading it must not have to tell a missing
	// key apart from a review that validates for no stated reason.
	ValidationReason string `json:"validation_reason"`
	// Scope is how much of a pull request a review would read. Absent for a
	// local target, which always reads the range it was given.
	Scope *scopeJSON `json:"scope,omitempty"`
	// RulesBase is pullRequestJSON's.
	RulesBase string `json:"rules_base,omitempty"`
}

// scopeJSON is how much of a pull request a review reads.
type scopeJSON struct {
	// Kind is "delta" or "full".
	Kind string `json:"kind"`
	// Since is the head of the review a delta reads on from.
	Since string `json:"since,omitempty"`
	// Reason says why the whole change is read, and is empty for a delta.
	Reason string `json:"reason,omitempty"`
}

func scopeRow(s reviewScope) *scopeJSON {
	return &scopeJSON{Kind: s.kind(), Since: s.since, Reason: s.reason}
}

// changeJSON is the change's profile: what selection was decided on.
type changeJSON struct {
	Files     int      `json:"files"`
	Lines     int      `json:"lines"`
	Languages []string `json:"languages"`
	Symbols   []string `json:"symbols"`
	Signals   []string `json:"signals"`
	// Undetermined lists the signals the change could not be read for. A
	// signal that could not be read is not a signal the change does not
	// carry, and a consumer must be able to tell the two apart.
	Undetermined     []undeterminedSignalJSON `json:"undetermined_signals"`
	ReferencingFiles countJSON                `json:"referencing_files"`
	Excluded         []excludedFileJSON       `json:"excluded"`
}

type undeterminedSignalJSON struct {
	Signal string `json:"signal"`
	Reason string `json:"reason"`
}

// countJSON is a number that may not exist. Value is null rather than zero
// when it does not: unavailable is never low.
type countJSON struct {
	Value  *int   `json:"value"`
	Reason string `json:"reason,omitempty"`
}

type excludedFileJSON struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type firedRuleJSON struct {
	Index      int             `json:"index"`
	To         string          `json:"to"`
	Combinator string          `json:"combinator"`
	Conditions []conditionJSON `json:"conditions"`
}

type conditionJSON struct {
	Condition string `json:"condition"`
	Held      bool   `json:"held"`
}

type skippedRuleJSON struct {
	Index  int    `json:"index"`
	To     string `json:"to"`
	Reason string `json:"reason"`
}

func explainJSON(manifest, rangeLabel string, m *review.Manifest, p *review.Profile, sel *review.Selection) explainOutJSON {
	out := explainOutJSON{
		Version:          jsonVersion,
		Manifest:         manifest,
		Range:            rangeLabel,
		Change:           changeToJSON(p),
		Context:          string(sel.Context),
		Default:          panelToJSON(m, sel.Default),
		Fired:            []firedRuleJSON{},
		Skipped:          []skippedRuleJSON{},
		Panel:            panelToJSON(m, sel.Panel),
		Overridden:       sel.Overridden,
		Validates:        sel.Validates,
		ValidationReason: sel.ValidationReason(),
	}
	for _, rule := range sel.Fired {
		row := firedRuleJSON{Index: rule.Index, To: rule.To, Combinator: "any", Conditions: []conditionJSON{}}
		if rule.All {
			row.Combinator = "all"
		}
		for _, c := range rule.Conditions {
			row.Conditions = append(row.Conditions, conditionJSON{Condition: c.Condition.String(), Held: c.Held})
		}
		out.Fired = append(out.Fired, row)
	}
	for _, rule := range sel.Skipped {
		out.Skipped = append(out.Skipped, skippedRuleJSON{Index: rule.Index, To: rule.To, Reason: rule.Reason})
	}
	return out
}

func changeToJSON(p *review.Profile) changeJSON {
	out := changeJSON{
		Files:        p.ChangedFiles,
		Lines:        p.ChangedLines,
		Languages:    []string{},
		Symbols:      []string{},
		Signals:      []string{},
		Undetermined: []undeterminedSignalJSON{},
		Excluded:     []excludedFileJSON{},
	}
	for _, lang := range p.Languages() {
		out.Languages = append(out.Languages, string(lang))
	}
	out.Symbols = append(out.Symbols, p.Symbols...)
	if p.Signals != nil {
		for _, sig := range p.Signals.Present() {
			out.Signals = append(out.Signals, string(sig))
		}
		for _, sig := range review.Signals {
			if _, known := p.Signals.Has(sig); !known {
				out.Undetermined = append(out.Undetermined, undeterminedSignalJSON{
					Signal: string(sig), Reason: p.Signals.Undetermined(sig),
				})
			}
		}
	}
	if n, ok := p.ReferencingFiles.Value(); ok {
		out.ReferencingFiles.Value = &n
	} else {
		out.ReferencingFiles.Reason = p.ReferencingFiles.Reason
	}
	for _, f := range p.ExcludedFiles() {
		out.Excluded = append(out.Excluded, excludedFileJSON{Path: f.Path, Reason: f.Excluded.Reason()})
	}
	return out
}

// ===== code review, posted =====

type pullRequestJSON struct {
	Slug    string `json:"slug"`
	Number  int    `json:"number"`
	BaseRef string `json:"base_ref"`
	BaseSHA string `json:"base_sha"`
	// RulesBase is the commit the rules are read at for a pull request above the
	// lowest of a stack: where its head left the branch the stack lands on.
	RulesBase string `json:"rules_base,omitempty"`
	HeadRef   string `json:"head_ref"`
	HeadSHA   string `json:"head_sha"`
	Draft     bool   `json:"draft"`
	State     string `json:"state"`
	Reviewed  string `json:"reviewed_range"`
	// Scope says whether Reviewed is the whole change or what changed since
	// an earlier complete review, and why.
	Scope *scopeJSON `json:"scope"`
}

type reviewPRPlanJSON struct {
	Version     int              `json:"version"`
	PullRequest pullRequestJSON  `json:"pull_request"`
	Manifest    string           `json:"manifest"`
	Range       string           `json:"range"`
	Panel       string           `json:"panel"`
	Notes       []string         `json:"notes,omitempty"`
	StackNotes  []stackNoteJSON  `json:"stack_notes,omitempty"`
	Runs        []plannedRunJSON `json:"runs"`
	// Posted is false and the payload is absent: a plan spends nothing, so no
	// finding exists to comment on yet.
	Posted bool `json:"posted"`
	// Threads is what the pull request already carries. A preview that omitted
	// a read that failed would show the request a run would make while
	// withholding the one thing that changes what is in it.
	Threads threadsJSON `json:"threads"`
}

func pullRequestPlanJSON(t *pullRequestTarget, p *reviewrun.Plan, threads reviewrun.Threads) reviewPRPlanJSON {
	out := reviewPRPlanJSON{
		Version:     jsonVersion,
		PullRequest: pullRequestRow(t),
		Manifest:    p.Manifest,
		Range:       p.Range,
		Panel:       p.Panel,
		Notes:       p.Material.NotePaths(),
		StackNotes:  stackNotesJSON(p.Material.AppliedStackNotes()),
		Runs:        []plannedRunJSON{},
		Threads:     threadsRow(&reviewrun.Review{Threads: threads}),
	}
	for _, r := range p.Runs {
		out.Runs = append(out.Runs, plannedRunJSON{
			Label: r.Label, Role: r.Role, Provider: r.Provider, Model: r.Model, Prompt: r.Prompt,
		})
	}
	return out
}

type reviewPostJSON struct {
	Version     int             `json:"version"`
	PullRequest pullRequestJSON `json:"pull_request"`
	// Available reports whether the review reached a verdict, and Reason says
	// why it did not. Both travel with the payload because a review that
	// reached no verdict and one that found nothing produce the same empty
	// comment list, and a consumer must not have to read the body prose to
	// tell them apart.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Blocked reports that Available is false because every provider this
	// review could try declined to serve the credential — the one
	// unavailable reason Posted is always false for by design, rather than
	// because posting itself failed.
	Blocked bool `json:"blocked,omitempty"`
	// FallbackFrom names the panel this review's Panel was tried in place
	// of, after its unanswered runs were all blocked or found their provider
	// missing. Empty when no fallback was attempted.
	FallbackFrom string `json:"fallback_from,omitempty"`
	// Partial reports that some run could not answer, so what it would have
	// found is unknown rather than absent.
	Partial bool `json:"partial"`
	// Notes names the Review notes that applied, and StackNotes each Stack's
	// note among them with its Stack and that Stack's pinned commit.
	Notes      []string        `json:"notes,omitempty"`
	StackNotes []stackNoteJSON `json:"stack_notes,omitempty"`
	// Posted says whether the request was actually made. A consumer that reads
	// the payload without it cannot tell a preview from a post.
	Posted  bool              `json:"posted"`
	URL     string            `json:"url,omitempty"`
	Payload reviewPayloadJSON `json:"payload"`
	// Placement is where each surviving finding ended up.
	Placement placementJSON `json:"placement"`
	// Threads is what the pull request already carried, and what that
	// withheld.
	Threads  threadsJSON  `json:"threads"`
	Reported reportedJSON `json:"reported"`
}

// threadsJSON is what the pull request already carried when this review ran.
//
// Available travels with the counts for the reason Available travels with a
// review's findings: an empty `suppressed` is what a pull request with nothing
// to withhold produces, and it is also what a thread read that failed
// produces. A consumer branching on the list alone cannot tell them apart, and
// the second one means this review may be reposting what somebody already
// answered.
type threadsJSON struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Read, Open and OtherVersion are never omitted, so a consumer does not
	// have to tell absent from zero.
	Read int `json:"read"`
	Open int `json:"open"`
	// Identified counts the threads carrying a fingerprint this run can match
	// a finding against. Never omitted: `read` above zero with this at zero is
	// a pull request nothing can be withheld against, which reads exactly like
	// one that had nothing to withhold.
	Identified int `json:"identified"`
	// OtherVersion counts threads carrying a fingerprint from a scheme this
	// build does not compute, each of which is a finding that will be posted
	// again.
	OtherVersion int              `json:"other_version"`
	Suppressed   []suppressedJSON `json:"suppressed"`
}

type suppressedJSON struct {
	Finding findingJSON `json:"finding"`
	Reason  string      `json:"reason"`
}

// threadsRow renders what a review found already on the pull request.
func threadsRow(r *reviewrun.Review) threadsJSON {
	out := threadsJSON{
		Available:    r.Threads.Available,
		Reason:       r.Threads.Reason,
		Read:         r.Threads.Count(),
		Open:         len(r.Threads.Open()),
		Identified:   len(r.Threads.Identified()),
		OtherVersion: len(r.Threads.AtOtherVersion()),
		Suppressed:   []suppressedJSON{},
	}
	for _, s := range r.Suppressed {
		out.Suppressed = append(out.Suppressed, suppressedJSON{Finding: findingRow(s.Finding), Reason: s.Reason})
	}
	return out
}

// reviewUnchangedJSON is what a run against an already-reviewed head emits.
//
// It carries the same pull_request row and the same `posted` field as a real
// post, so one consumer reads both: the difference between "this review posted
// nothing" and "no review ran" is a field rather than a different document.
type reviewUnchangedJSON struct {
	Version     int             `json:"version"`
	PullRequest pullRequestJSON `json:"pull_request"`
	Posted      bool            `json:"posted"`
	// Ran reports that no panel was started, which is why there is no review
	// here to read.
	Ran    bool   `json:"ran"`
	Reason string `json:"reason"`
}

func unchangedHeadJSON(t *pullRequestTarget) reviewUnchangedJSON {
	return reviewUnchangedJSON{
		Version:     jsonVersion,
		PullRequest: pullRequestRow(t),
		Reason: fmt.Sprintf("%s#%d already carries a completed review of %s; pass --force to review it again",
			t.slug, t.pr.Number, t.pr.HeadSHA),
	}
}

type reviewPayloadJSON struct {
	CommitID string              `json:"commit_id"`
	Event    string              `json:"event"`
	Body     string              `json:"body"`
	Comments []reviewCommentJSON `json:"comments"`
}

type reviewCommentJSON struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	StartLine *int   `json:"start_line,omitempty"`
	Side      string `json:"side"`
	Body      string `json:"body"`
}

type placementJSON struct {
	Inline int `json:"inline"`
	// FileLevel and Unattachable are never omitted: a consumer branching on
	// whether a finding got a thread must not have to tell absent from zero.
	FileLevel    int `json:"file_level"`
	Unattachable int `json:"unattachable"`
	// Deadlocked counts the unattachable findings that quote an instruction
	// addressed at the reviewer. Approval is closed while any is present, and
	// nothing but a change to the code opens it.
	Deadlocked int           `json:"deadlocked"`
	Moved      []findingJSON `json:"moved_to_body"`
	// Unthreaded are the file-level comments GitHub refused. Their findings
	// are stated in the review body and carry no thread, so nobody can answer
	// them and the head cannot be approved until they are posted again.
	Unthreaded []unthreadedJSON `json:"unthreaded,omitempty"`
}

// unthreadedJSON is one file-level comment that did not land.
type unthreadedJSON struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func pullRequestPostJSON(t *pullRequestTarget, r *reviewrun.Review, payload githubapp.ReviewPayload, place reviewpost.Placement, posted *githubapp.PostedReview, failures []fileCommentFailure) reviewPostJSON {
	out := reviewPostJSON{
		Version:      jsonVersion,
		PullRequest:  pullRequestRow(t),
		Available:    r.Available,
		Reason:       r.Reason,
		Blocked:      r.Blocked,
		FallbackFrom: r.FallbackFrom,
		Partial:      r.Partial(),
		Notes:        r.Notes,
		StackNotes:   stackNotesJSON(r.StackNotes),
		Payload: reviewPayloadJSON{
			CommitID: payload.CommitID,
			Event:    payload.Event,
			Body:     payload.Body,
			Comments: []reviewCommentJSON{},
		},
		Placement: placementJSON{
			Inline:       len(place.Inline),
			FileLevel:    len(place.FileLevel),
			Unattachable: len(place.Unattachable),
			Deadlocked:   len(place.Deadlocked()),
			Moved:        []findingJSON{},
		},
		Threads:  threadsRow(r),
		Reported: reportedRow(r.Reported),
	}
	for _, c := range payload.Comments {
		out.Payload.Comments = append(out.Payload.Comments, reviewCommentJSON{
			Path: c.Path, Line: c.Line, StartLine: c.StartLine, Side: c.Side, Body: c.Body,
		})
	}
	for _, f := range place.Unattachable {
		out.Placement.Moved = append(out.Placement.Moved, findingRow(f))
	}
	for _, f := range failures {
		out.Placement.Unthreaded = append(out.Placement.Unthreaded, unthreadedJSON{Path: f.Path, Reason: f.Reason})
	}
	if posted != nil {
		out.Posted = true
		out.URL = posted.HTMLURL
	}
	return out
}

func pullRequestRow(t *pullRequestTarget) pullRequestJSON {
	return pullRequestJSON{
		Slug:      t.slug.String(),
		Number:    t.pr.Number,
		BaseRef:   t.pr.BaseRef,
		BaseSHA:   t.pr.BaseSHA,
		RulesBase: t.rulesBase,
		HeadRef:   t.pr.HeadRef,
		HeadSHA:   t.pr.HeadSHA,
		Draft:     t.pr.Draft,
		State:     t.pr.State,
		Reviewed:  t.diffBase() + ".." + t.pr.HeadSHA,
		Scope:     scopeRow(t.scope),
	}
}
