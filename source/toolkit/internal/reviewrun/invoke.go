package reviewrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	agentic "go.pedromvgomes.dev/agentic-driver"

	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// invoker is how a run reaches a model.
//
// A seam rather than a direct call, because the orchestration this package
// exists for — a quorum in parallel, a semaphore per provider, a judge over
// what survived — is most of the logic and none of it needs a process to be
// exercised. agentictest.Fake writes one canned stdout and overwrites a single
// recording file, so it can neither script two different answers nor tell two
// concurrent runs apart; it still covers the single-run argv and confinement
// assertions, as it does for the curator.
type invoker interface {
	// Invoke makes one run. It returns an error only when the run could not
	// be carried out at all; a run that was made and did not answer comes
	// back as a Result with IsError set.
	Invoke(ctx context.Context, r review.Runner, req agentic.Request) (agentic.Result, error)
	// Limit reports how many runs may share this runner's provider
	// credential at once, or zero for no limit.
	Limit(r review.Runner) (int, error)
}

// driverInvoker is the production implementation: one driver per runner.
type driverInvoker struct {
	// binary pins the executable instead of resolving a name on PATH.
	binary string
	// monitor gives each run Invoke makes its session.
	monitor provider.Monitor
}

// errMissingProvider marks a run whose provider could not be started on this
// machine at all: its CLI is not on PATH, or the binary it resolved to is
// absent, empty, a directory or not executable. Nothing was attempted, so a
// different provider can fix it and the panel's fallback is worth trying.
//
// Recognised by where the error arises — constructing the driver or its
// readiness check — never by agentic.ErrProviderUnavailable alone. The driver
// wraps timeouts, cancellations, crashes and stream failures in that same
// sentinel, and those come from a provider that started: ordinary failures
// ADR 0015 keeps visible. See ADR 0021.
//
// Its own text is empty and it is joined to the driver's error with no
// separator, so a report's Reason reads as the driver's message, which names
// the binary and how to install it.
var errMissingProvider = errors.New("")

// missingProvider wraps err so it satisfies errors.Is for both
// errMissingProvider and whatever err already wraps.
func missingProvider(err error) error {
	return fmt.Errorf("%w%w", errMissingProvider, err)
}

// build constructs the driver for one runner.
//
// A binary that cannot be found comes back as a missing provider. An unknown
// provider name does not: that is a manifest naming something agtk cannot
// run anywhere, which no other machine or provider fixes.
func (d driverInvoker) build(r review.Runner, timeout time.Duration, workDir string, session provider.Session) (*agentic.Driver, error) {
	p, err := provider.New(r.Provider, session)
	if err != nil {
		return nil, err
	}
	opts := []agentic.Option{
		agentic.WithWorkDir(workDir),
		agentic.WithTimeout(timeout),
	}
	if d.binary != "" {
		opts = append(opts, agentic.WithBinary(d.binary))
	}
	drv, err := agentic.New(p, opts...)
	if errors.Is(err, agentic.ErrProviderUnavailable) {
		return nil, missingProvider(err)
	}
	return drv, err
}

// Limit asks the provider how many of its runs may share one credential.
//
// Asked, never switched on by name. Codex answers one, because its credential
// is a file it rewrites in place and its refresh tokens are effectively
// single-use, so a second concurrent run invalidates the first — see ADR 0012.
// A provider with a static bearer token answers zero and its runs go in
// parallel.
func (d driverInvoker) Limit(r review.Runner) (int, error) {
	drv, err := d.build(r, time.Minute, "", provider.Session{})
	if err != nil {
		return 0, err
	}
	return drv.MaxConcurrentRuns(), nil
}

func (d driverInvoker) Invoke(ctx context.Context, r review.Runner, req agentic.Request) (agentic.Result, error) {
	drv, err := d.build(r, req.Timeout, req.WorkDir, d.monitor.Session(ctx, r.Provider, req.WorkDir))
	if err != nil {
		return agentic.Result{}, err
	}
	// Ready fails only on its stat checks, before anything is started, so
	// every error from it is a missing provider. An error from Run is not,
	// whatever it wraps: the provider started.
	if err := drv.Ready(); err != nil {
		return agentic.Result{}, missingProvider(err)
	}
	return drv.Run(ctx, req)
}

// ruleEscaper makes a path literal inside a permission rule, whose body the CLI
// reads as a pattern in parentheses.
var ruleEscaper = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "!", `\!`)

// readGrant is review.ReadOnlyTools, each scoped to dir, the directory agtk
// made for this review.
//
// A bare tool name grants every file the user can read. The run is steered by
// text the change's author wrote, and what it answers is posted, so a credential
// file it can open is one that text can publish.
//
// The CLI checks a path both as written and with its links resolved, and refuses
// it unless both are granted, so a directory reached through a link is named both
// ways. The temporary directory on macOS is one.
func readGrant(dir string) ([]string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve the review's directory: %w", err)
	}
	dirs := []string{dir}
	if resolved != dir {
		dirs = append(dirs, resolved)
	}
	var grant []string
	for _, d := range dirs {
		for _, tool := range review.ReadOnlyTools {
			grant = append(grant, tool+"(/"+ruleEscaper.Replace(filepath.ToSlash(d))+"/**)")
		}
	}
	return grant, nil
}

// request builds the driver request for one run.
//
// MaxTurns is always zero. Codex refuses a non-zero one outright — it has no
// configuration field for a turn bound, and the nearest-looking spelling is
// accepted and ignored — so a request carrying one would succeed on one
// provider and die at spawn on the other.
//
// Agents is nil and SessionID is empty, which is what makes the instances of a
// quorum independent: two runs that shared a session would agree because they
// were the same conversation, and agreement is the signal quorum exists to
// produce.
func request(r review.Runner, prompt string, schema json.RawMessage, root *Root, timeout time.Duration) (agentic.Request, error) {
	p, err := provider.New(r.Provider, provider.Session{})
	if err != nil {
		return agentic.Request{}, err
	}
	grant, err := readGrant(filepath.Dir(root.Code))
	if err != nil {
		return agentic.Request{}, err
	}
	b, err := provider.ReadOnly(p, grant)
	if err != nil {
		return agentic.Request{}, err
	}
	// A provider that can deny tools is denied the usage state directory, which
	// holds the ingest token file. One that cannot is not asked to: the driver
	// refuses a deny list it cannot apply, and a review would then never run.
	// Such a run can read the token file; usagetoken.DenyTools states what that
	// exposes.
	var denied []string
	if _, ok := p.(agentic.Disallower); ok {
		if denied, err = usagetoken.DenyTools(); err != nil {
			return agentic.Request{}, err
		}
	}
	return agentic.Request{
		Prompt:          prompt,
		Model:           r.Model,
		Schema:          schema,
		AllowedTools:    b.AllowedTools,
		DisallowedTools: denied,
		PermissionMode:  b.Mode,
		WorkDir:         root.Work,
		Timeout:         timeout,
	}, nil
}

// classify turns one driver outcome into a report.
//
// Five outcomes, four of which are "could not answer":
//
//   - an error is an outage: the run could not be carried out. One that
//     marks a missing provider is reported as Missing, which a different
//     provider can fix; any other stays an ordinary outage.
//   - Blocked is a run whose provider declined to serve the credential
//     rather than attempting and failing at it — a quota exhausted or a
//     credential rejected. Checked ahead of IsError, which the driver's
//     contract sets alongside it: this is the one outcome a caller may
//     route around by trying a different provider, and folding it into the
//     ordinary IsError case would lose the one signal that makes that
//     possible.
//   - IsError is a run that was made and did not answer — an unmet schema
//     constraint, a sandbox refusal, or the CLI declaring its own failure.
//     They are indistinguishable at this layer and Text carries whatever
//     account exists.
//   - a populated Structured is an answer.
//   - neither set cannot happen per the driver's contract, and is treated as
//     "could not answer" anyway. The alternative reading is "found nothing",
//     which is the one failure a review must never make silently.
func classify(res agentic.Result, err error, label string) (json.RawMessage, Report) {
	switch {
	case errors.Is(err, errMissingProvider):
		return nil, Missing("%s could not be run: %v", label, err)
	case err != nil:
		return nil, Unavailable("%s could not be run: %v", label, err)
	case res.Blocked != nil:
		return nil, Blocked("%s's provider declined to serve the credential (%s): %s",
			label, res.Blocked.Reason, account(res.Text))
	case res.IsError:
		return nil, Unavailable("%s ran and did not answer: %s", label, account(res.Text))
	case len(res.Structured) == 0:
		return nil, Unavailable(
			"%s reported neither an answer nor a failure, which its driver says cannot happen; "+
				"treating it as unanswered rather than as a clean review", label)
	default:
		return res.Structured, Report{Available: true}
	}
}

// account trims a run's own explanation to something a terminal can hold,
// keeping the head, which is where a CLI puts its reason.
func account(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "it said nothing about why"
	}
	// Trimmed on a rune boundary. A byte slice through UTF-8 leaves an invalid
	// sequence in the reason a person reads and in the --json output, and the
	// text is a CLI's own error message, which is exactly where a non-ASCII
	// path or a localised message turns up.
	if len(text) > accountLimit {
		trimmed := text[:accountLimit]
		for len(trimmed) > 0 && !utf8.ValidString(trimmed) {
			trimmed = trimmed[:len(trimmed)-1]
		}
		return trimmed + "…"
	}
	return text
}

// accountLimit is how much of a failed run's explanation is repeated. Enough
// to name the cause, short enough that a stack trace does not become the
// report.
const accountLimit = 400

// decodeFindings turns a reviewer's structured answer into findings, and
// counts the findings it refused.
//
// A finding that quotes no evidence is refused, prompt-injection ones
// included: it has no identity. So is a finding with no failure scenario:
// nobody can dispute a claim that never says how the change fails, so it can
// only be dismissed by assertion. A prompt-injection finding is exempt from
// that second rule, because the quote is the whole of its claim. Refusals are
// counted rather than dropped silently, so a reviewer whose every finding was
// refused can be told apart from one that found nothing, and no review vouches
// for a list a raised finding is missing from.
func decodeFindings(raw json.RawMessage, reviewer string) ([]Finding, int, error) {
	var answer reviewerAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, 0, fmt.Errorf("read %s's answer: %w", reviewer, err)
	}
	out := make([]Finding, 0, len(answer.Findings))
	refused := 0
	for _, f := range answer.Findings {
		// A finding with no quote has no identity, and the schema compels the
		// quote. One that arrives without it is refused rather than carried
		// with an empty fingerprint that would collide with every other.
		if strings.TrimSpace(f.Evidence) == "" {
			refused++
			continue
		}
		severity := f.Severity
		if !severity.Valid() {
			severity = SeverityAmber
		}
		// An origin the answer omits or misspells is introduced: the reading
		// that can only cost a fix, never defer a defect the change made.
		origin := f.Origin
		if !origin.Valid() {
			origin = OriginIntroduced
		}
		finding := Finding{
			Reviewer:        reviewer,
			Path:            f.Path,
			StartLine:       f.StartLine,
			EndLine:         f.EndLine,
			Category:        f.Category,
			Severity:        severity,
			Confidence:      f.Confidence,
			Origin:          origin,
			Issue:           f.Issue,
			FailureScenario: f.FailureScenario,
			Evidence:        f.Evidence,
			Suggestion:      f.Suggestion,
		}
		if strings.TrimSpace(finding.FailureScenario) == "" && !finding.Injected() {
			refused++
			continue
		}
		out = append(out, finding)
	}
	return out, refused, nil
}

// decodeAttacks reads the attacks a reviewer says it tried, for the Report
// that carries its findings.
//
// Blank entries are dropped, and a list the answer omits reads as empty
// rather than as a refusal: the schema compels the list, and a provider that
// honours it loosely has still answered with its findings.
func decodeAttacks(raw json.RawMessage) ([]string, error) {
	var answer reviewerAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("read the attacks: %w", err)
	}
	out := make([]string, 0, len(answer.Attacks))
	for _, a := range answer.Attacks {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out, nil
}
