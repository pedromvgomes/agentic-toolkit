package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/core/buildinfo"
	vconfigcmd "go.vipengele.org/cli/core/command/config"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/paths"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

const (
	usagePushSummary = "Send unsent usage rows to the ingest endpoint"
	usagePushLong    = "Stages the rows of the chosen transcripts that the Ledger has not recorded\n" +
		"into the Outbox, then sends every pending Outbox batch to the endpoint the\n" +
		"ingest token names. The token is " + usagetoken.EnvVar + ", else the token file\n" +
		"in the usage state directory. With nothing pending, nothing is sent.\n" +
		"\n" +
		"--session stages one session: the main transcript it names and the\n" +
		"subagent transcripts beside it. --all stages the transcripts under\n" +
		"projects/ of the process's own root (CLAUDE_CONFIG_DIR, else ~/.claude) and\n" +
		"of every usage.accounts root that were modified in the last 7 days, newest\n" +
		"first, at most 50 per run, skipping one unchanged since its rows were last\n" +
		"staged. Older history is not sent. Each row carries the account its\n" +
		"transcript's root resolves to, as `agtk usage account list` shows it.\n" +
		"\n" +
		"A message still being written is held back and sent by a later flush, so\n" +
		"a Stop hook's transcript that lacks its final message loses nothing.\n" +
		"\n" +
		"--hook runs as a Claude Code hook. The session is the transcript_path of\n" +
		"the hook payload on stdin, the exit code is always 0, nothing is printed,\n" +
		"and what happened is logged to hook.log in the usage state directory. A\n" +
		"run that finds another holding the usage state skips. The whole run is\n" +
		"bounded to 20s, and a flush that fails starts a 5 minute cool-down during\n" +
		"which a hook run returns at once. A config.yaml that cannot be read does\n" +
		"not stop a hook: it stages the own root alone, and only when the\n" +
		"environment names its account.\n" +
		"\n" +
		"--min-interval returns at once when the last flush that delivered every\n" +
		"pending batch is more recent than the interval.\n" +
		"\n" +
		"Each batch is bound when staged to the destination of the token the run\n" +
		"resolved: its endpoint and key id, never its secret. A batch is sent only\n" +
		"to that destination; one bound to another, after the token or its endpoint\n" +
		"changed, stays pending and the run warns. --rebind-pending binds every such\n" +
		"batch to the current token's destination and sends it, for a deliberate\n" +
		"rotation; given alone, it stages nothing and sends the Outbox as it is. A\n" +
		"batch staged with no destination recorded is bound to the current\n" +
		"destination as it is sent, so a run that stops at a failed batch leaves\n" +
		"the batches after it unbound.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  done, or nothing to send\n" +
		"  1  did not start: another run holds the usage state, config.yaml\n" +
		"     cannot be read, or the usage state cannot be read or written\n" +
		"  2  usage error: none of --session, --all, --hook and --rebind-pending,\n" +
		"     or a bad flag\n" +
		"  3  misconfigured: no ingest token, a token that does not parse, an http\n" +
		"     endpoint other than loopback, a token file wider than 0600, or an\n" +
		"     endpoint that answers 404 or 405\n" +
		"  4  the endpoint refused the token (401 or 403); the batches stay\n" +
		"  5  some rows were rejected; they are logged to rejected.log and not\n" +
		"     sent again\n" +
		"  6  delivery failed after retries, the Outbox is full, the answer was\n" +
		"     not a valid response, or batches bound to another destination were\n" +
		"     held back; the batches stay\n" +
		"When several apply the first of 3, 4, 6 and 5 is the code. With --hook\n" +
		"the code is always 0."
	usagePushSessionUsage     = "stage the session whose main transcript is at this path"
	usagePushAllUsage         = "stage every transcript modified in the last 7 days under the own root and each usage.accounts root"
	usagePushHookUsage        = "run as a Claude Code hook: read the session from the payload on stdin, print nothing, always exit 0"
	usagePushMinIntervalUsage = "return at once when the last complete flush is more recent than this"
	usagePushRebindUsage      = "bind pending batches staged for another endpoint or key id to the current token's and send them"
)

// Exit codes of `agtk usage push`. 2 is the App's own, for a usage error.
const (
	pushExitNotStarted    = 1
	pushExitMisconfigured = 3
	pushExitAuth          = 4
	pushExitRejected      = 5
	pushExitDelivery      = 6
)

// pushExitRank orders the codes a run can end with when several apply: 3,
// then 4, then 6, then 5.
var pushExitRank = map[int]int{
	0:                     0,
	pushExitRejected:      1,
	pushExitDelivery:      2,
	pushExitAuth:          3,
	pushExitMisconfigured: 4,
}

const (
	// pushRecent is how far back --all looks. A transcript last modified
	// before it is not sent.
	pushRecent = 7 * 24 * time.Hour
	// pushMaxSessions bounds the sessions one --all run stages.
	pushMaxSessions = 50
	// pushHookBudget bounds a whole hook-mode run.
	pushHookBudget = 20 * time.Second
	// pushCoolDown is how long after a failed flush a hook-mode run returns
	// at once.
	pushCoolDown = 5 * time.Minute
	// maxHookPayload bounds the hook payload read from stdin.
	maxHookPayload = 1 << 20
	// subagentsDir holds a session's subagent transcripts, beside its main
	// transcript.
	subagentsDir = "subagents"
)

// pushOptions are the flags of `agtk usage push`.
type pushOptions struct {
	session     string
	all         bool
	hook        bool
	minInterval time.Duration
	rebind      bool
}

// stages reports whether the run stages anything: --session, --all or
// --hook. A run with --rebind-pending alone only sends the Outbox.
func (o pushOptions) stages() bool {
	return o.session != "" || o.all || o.hook
}

func newUsagePushSpec() *spec.Command {
	session := spec.StringFlag("session", usagePushSessionUsage)
	all := spec.BoolFlag("all", usagePushAllUsage)
	hook := spec.BoolFlag("hook", usagePushHookUsage)
	minInterval := spec.DurationFlag("min-interval", usagePushMinIntervalUsage)
	rebind := spec.BoolFlag("rebind-pending", usagePushRebindUsage)
	return &spec.Command{
		Name:        "push",
		Summary:     usagePushSummary,
		Description: synopsis("agtk usage push (--session <transcript> | --all | --hook) [--min-interval <duration>] [--rebind-pending]\n       agtk usage push --rebind-pending [--min-interval <duration>]", usagePushLong),
		Flags:       []spec.Flag{session, all, hook, minInterval, rebind},
		// A config.yaml that does not load must not stop a hook, so the
		// command reads the configuration itself.
		Annotations: map[string]string{
			spec.SkipConfig:      "",
			spec.SkipUpdateCheck: "",
		},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			opts := pushOptions{
				session: session.Get(inv), all: all.Get(inv), hook: hook.Get(inv), minInterval: minInterval.Get(inv),
				rebind: rebind.Get(inv),
			}
			if !opts.stages() && !opts.rebind {
				return &flagUsageError{msg: "agtk usage push needs --session, --all, --hook or --rebind-pending"}
			}
			if opts.minInterval < 0 {
				return &flagUsageError{msg: fmt.Sprintf("--min-interval must not be negative, got %s", opts.minInterval)}
			}
			return codedExit(runUsagePush(ctx, inv, opts))
		},
	}
}

// runUsagePush runs one push. In hook mode it returns nil whatever happened,
// having logged it to hook.log; otherwise a run ending with a code other than
// 0 returns an exitCodeError carrying it.
func runUsagePush(ctx context.Context, inv *spec.Invocation, opts pushOptions) error {
	env := invocationEnv(inv)
	p := &pusher{
		opts:   opts,
		lookup: inv.Env.LookupEnv,
		home:   homeOf(inv.Env),
		now:    time.Now,
		env:    env,
	}
	if opts.hook {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, pushHookBudget)
		defer cancel()
		p.readHookPayload(ctx, inv)
	}
	p.loadConfig = func() (config.Usage, error) { return loadUsageConfig(ctx, inv) }
	res := p.run(ctx)
	if opts.hook {
		if res.err != nil {
			p.log(res.err.Error())
		}
		return nil
	}
	if res.code != 0 {
		return &exitCodeError{code: res.code, err: res.err}
	}
	return nil
}

// loadUsageConfig loads config.yaml the way the App loads it for a command
// without spec.SkipConfig, and checks its usage.accounts roots.
func loadUsageConfig(ctx context.Context, inv *spec.Invocation) (config.Usage, error) {
	id := identity.Agtk()
	dirs, err := paths.Resolve(id, paths.Options{
		Layout:      vcli.PathsLayoutFrom(ctx),
		LookupEnv:   inv.Env.LookupEnv,
		UserHomeDir: homeOf(inv.Env),
	}, paths.Config)
	if err != nil {
		return config.Usage{}, fmt.Errorf("config: %w", err)
	}
	res, err := vconfigcmd.Options[config.Config]{
		Path:      filepath.Join(dirs.Config(), "config.yaml"),
		Defaults:  config.Default(),
		EnvPrefix: id.EnvPrefix,
	}.Load(inv)
	if err != nil {
		return config.Usage{}, fmt.Errorf("load config: %w", err)
	}
	u := res.Value().Usage
	if err := u.CheckRoots(homeOf(inv.Env)); err != nil {
		return config.Usage{}, fmt.Errorf("load config: %w", err)
	}
	return u, nil
}

// pushResult is how a run ended. err says why when code is not 0.
type pushResult struct {
	code int
	err  error
}

// pusher is one run of `agtk usage push`.
type pusher struct {
	opts       pushOptions
	lookup     usage.LookupEnv
	home       func() (string, error)
	now        func() time.Time
	env        *Env
	loadConfig func() (config.Usage, error)

	// hookTranscript and hookSession come from the hook payload.
	hookTranscript string
	hookSession    string
	// deferredNote is a problem found before the state directory was open,
	// logged once it is.
	deferredNote string

	store *usagestate.Store
	// accounts and roots come from usage.accounts; degraded is set when the
	// configuration could not be read in hook mode, which stages the own root
	// alone.
	accounts usage.AccountMap
	roots    []string
	degraded bool
	// requestTimeout is usage.request_timeout; zero is the sender's default.
	requestTimeout time.Duration
}

// hookPayload is the part of a Claude Code hook payload a push reads.
type hookPayload struct {
	TranscriptPath string `json:"transcript_path"`
	SessionID      string `json:"session_id"`
}

// readHookPayload reads the hook payload from stdin. A terminal is not read,
// so a hook-mode run typed by hand does not wait for input. The read ends with
// ctx: a stdin left open must not hold the run past the hook budget.
func (p *pusher) readHookPayload(ctx context.Context, inv *spec.Invocation) {
	if p.env.Stdin == nil || inv.Env.IsTerminal(spec.Stdin) {
		return
	}
	raw, err := readUntilDone(ctx, p.env.Stdin, maxHookPayload)
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return
	}
	var payload hookPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		p.deferredNote = "the hook payload is not JSON; no session is staged from it"
		return
	}
	p.hookTranscript = payload.TranscriptPath
	p.hookSession = payload.SessionID
}

// readUntilDone reads at most limit bytes from r, returning ctx's error when
// ctx ends first. A blocking read cannot be interrupted, so it runs in a
// goroutine that is abandoned on cancellation; the process exits soon after.
func readUntilDone(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	type result struct {
		raw []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		raw, err := io.ReadAll(io.LimitReader(r, limit))
		done <- result{raw, err}
	}()
	select {
	case res := <-done:
		return res.raw, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// say reports what the run did: on stdout, or to hook.log in hook mode.
func (p *pusher) say(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if p.opts.hook {
		p.log(msg)
		return
	}
	fmt.Fprintln(p.env.Stdout, msg)
}

// warn reports a problem the run carries on past: on stderr, or to hook.log
// in hook mode.
func (p *pusher) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if p.opts.hook {
		p.log(msg)
		return
	}
	fmt.Fprintln(p.env.Stderr, "warning: "+msg)
}

// log appends msg to hook.log. A hook has nowhere else to say anything, so a
// log that cannot be written is dropped.
func (p *pusher) log(msg string) {
	if p.store != nil {
		_ = p.store.LogHook("usage push: " + msg)
	}
}

// run stages and sends. Every early return before the token is resolved
// leaves the Outbox as it was.
func (p *pusher) run(ctx context.Context) pushResult {
	dir, err := usagestate.Dir()
	if err != nil {
		return pushResult{code: pushExitNotStarted, err: err}
	}
	if p.store, err = usagestate.Open(dir); err != nil {
		return pushResult{code: pushExitNotStarted, err: err}
	}
	if p.deferredNote != "" {
		p.warn("%s", p.deferredNote)
	}

	// The flush stamps are read without the lock, so a hook that is to
	// return at once does not first wait behind a running flush.
	st, err := p.store.FlushState()
	if err != nil {
		return pushResult{code: pushExitNotStarted, err: err}
	}
	now := p.now()
	if p.opts.hook && st.LastFailure.After(st.LastFlush) && now.Sub(st.LastFailure) < pushCoolDown {
		p.log(fmt.Sprintf("skipped: cooling down after the flush that failed at %s", st.LastFailure.UTC().Format(time.RFC3339)))
		return pushResult{}
	}
	if p.opts.minInterval > 0 && !st.LastFlush.IsZero() && now.Sub(st.LastFlush) < p.opts.minInterval {
		p.say("skipped: the last flush was at %s, within --min-interval %s", st.LastFlush.UTC().Format(time.RFC3339), p.opts.minInterval)
		return pushResult{}
	}

	if res, ok := p.configure(); !ok {
		return res
	}

	tok, _, err := usagetoken.Resolve()
	if err != nil {
		return p.failed(pushResult{code: pushExitMisconfigured, err: err})
	}
	// Every batch this run stages is bound to the token's destination, so a
	// later run holding another token does not send it there.
	p.store = p.store.WithDestination(tok.Destination())

	var staged staging
	if p.opts.stages() {
		var res pushResult
		var ok bool
		if staged, res, ok = p.stage(ctx); !ok {
			return res
		}
	}
	return p.send(ctx, tok, staged)
}

// configure reads usage.accounts. Outside hook mode a configuration that
// cannot be read stops the run; in hook mode the run goes on degraded.
func (p *pusher) configure() (pushResult, bool) {
	u, err := p.loadConfig()
	if err != nil {
		if !p.opts.hook {
			return pushResult{code: pushExitNotStarted, err: err}, false
		}
		p.degraded = true
		p.accounts = usage.AccountMap{}
		if p.envAccount() {
			p.warn("%s; staging the own root alone, with the account the environment names", err)
		} else {
			p.warn("%s, and the environment names no account; staging nothing", err)
		}
		return pushResult{}, true
	}
	p.accounts = usage.AccountMap{}
	for _, a := range u.Accounts {
		root, err := a.ExpandedRoot(p.home)
		if err != nil {
			return pushResult{code: pushExitNotStarted, err: fmt.Errorf("usage.accounts: root %q: %w", a.Root, err)}, false
		}
		root = filepath.Clean(root)
		p.accounts[root] = usage.NewAccount(a.AccountUUID, a.OrganizationUUID, a.UserEmail)
		p.roots = append(p.roots, root)
	}
	p.requestTimeout = u.RequestTimeout
	return pushResult{}, true
}

// envAccount reports whether the environment names any field of the account
// the process runs under.
func (p *pusher) envAccount() bool {
	for _, key := range []string{usage.AccountUUIDEnv, usage.OrganizationUUIDEnv, usage.UserEmailEnv} {
		if v, _ := p.lookup(key); v != "" {
			return true
		}
	}
	return false
}

// sessionLookup is the environment a transcript's account is resolved under.
// A hook payload's session_id stands in for CLAUDE_CODE_SESSION_ID when the
// environment does not set it: the hook runs in the process of that session.
func (p *pusher) sessionLookup() usage.LookupEnv {
	if p.hookSession == "" {
		return p.lookup
	}
	return func(key string) (string, bool) {
		v, ok := p.lookup(key)
		if key == usage.SessionIDEnv && v == "" {
			return p.hookSession, true
		}
		return v, ok
	}
}

// failed records a flush that failed, which starts the hook cool-down, and
// returns res.
func (p *pusher) failed(res pushResult) pushResult {
	reason := ""
	if res.err != nil {
		reason = res.err.Error()
	}
	_ = p.store.RecordFailure(p.now(), reason)
	return res
}

// busy is the result of a run that found another holding the usage state: a
// quiet skip in hook mode, a run that did not start otherwise.
func (p *pusher) busy() pushResult {
	if p.opts.hook {
		p.log("skipped: another run holds the usage state")
		return pushResult{}
	}
	return pushResult{code: pushExitNotStarted, err: errors.New("another agtk usage push holds the usage state; run it again once that one ends")}
}

// staging is what stage did with the sessions it chose.
type staging struct {
	// staged is how many rows went into the Outbox.
	staged int
	// rejected is how many rows were too large for a batch of their own. Each
	// is logged to rejected.log and recorded in the Ledger, so no run offers
	// it again.
	rejected int
	// outboxFull is set when the Outbox could not take every row; the rows
	// left out are offered again by a later run.
	outboxFull bool
	// cut is set when ctx ended before every chosen session was staged, when
	// --all stopped at pushMaxSessions, or when ctx ended before --all finished
	// looking for sessions; a later run stages the rest.
	cut bool
}

// partial reports whether the run left rows it chose unstaged, so it has not
// flushed everything and stamps no complete flush.
func (s staging) partial() bool {
	return s.outboxFull || s.cut
}

// stage stages the chosen sessions. When ok is false the run ends with res.
//
// The sessions --all finds count toward pushMaxSessions only once
// stageSession has read one of their changed files. A session that cannot be
// read is stamped with nothing and is found again by every run, so counting it
// when it is picked would let the newest unreadable sessions take the whole
// budget on every run and starve the readable ones behind them until they age
// out of the window.
func (p *pusher) stage(ctx context.Context) (st staging, res pushResult, ok bool) {
	stamps, err := p.store.ScanRecords()
	if errors.Is(err, usagestate.ErrBusy) {
		return st, p.busy(), false
	}
	if err != nil {
		return st, pushResult{code: pushExitNotStarted, err: err}, false
	}
	sessions, budgeted, cut, res, ok := p.sessions(ctx, stamps)
	if !ok {
		return st, res, false
	}
	st.cut = cut
	opts := usage.Options{AgtkVersion: buildinfo.Read().Version}
	if p.opts.all {
		defer p.pruneStamps()
	}
	picked := 0
	for i, main := range sessions {
		if ctx.Err() != nil {
			p.warn("stopped staging: %s", ctx.Err())
			st.cut = true
			break
		}
		if i >= budgeted && picked == pushMaxSessions {
			p.warn("staged the %d most recent changed sessions that could be read; the rest are staged by a later run", pushMaxSessions)
			st.cut = true
			break
		}
		n, rejected, read, err := p.stageSession(ctx, main, stamps, opts)
		st.staged += n
		st.rejected += rejected
		if i >= budgeted && read {
			picked++
		}
		switch {
		case err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()):
			p.warn("stopped staging %s: %s", main, err)
			st.cut = true
			return st, pushResult{}, true
		case errors.Is(err, usagestate.ErrOutboxFull):
			p.warn("the Outbox is full; the rows left out are staged once it drains")
			st.outboxFull = true
			return st, pushResult{}, true
		case errors.Is(err, usagestate.ErrBusy):
			return st, p.busy(), false
		case err != nil:
			return st, pushResult{code: pushExitNotStarted, err: err}, false
		}
	}
	return st, pushResult{}, true
}

// pruneStamps drops the scan stamps of transcripts that no longer exist. Only
// an --all run prunes: it stats every stamped transcript, a cost that grows
// with the stamps kept and does not belong in a per-session hook. A failure is only warned about: the stamps it would drop cost
// nothing but space.
func (p *pusher) pruneStamps() {
	if _, err := p.store.PruneScanStamps(); err != nil && !errors.Is(err, usagestate.ErrBusy) {
		p.warn("could not prune the scan stamps: %s", err)
	}
}

// sessions lists the main transcripts the run may stage: the named session
// first, then, for --all, every changed session found, newest first. The
// sessions from index budgeted on are the ones --all found, which stage
// bounds by pushMaxSessions. cut is set when ctx ended before --all finished
// looking. When ok is false the run ends with res.
func (p *pusher) sessions(ctx context.Context, stamps map[string]usagestate.ScanRecord) (out []string, budgeted int, cut bool, res pushResult, ok bool) {
	seen := map[string]bool{}
	add := func(path string) {
		if seen[path] || !p.mayStage(path) {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	named := p.opts.session
	if named == "" && p.opts.hook {
		named = p.hookTranscript
	}
	if named != "" {
		path := named
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.env.WorkDir, path)
		}
		path = filepath.Clean(path)
		if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
			err := fmt.Errorf("%s is not a transcript that can be read", path)
			if !p.opts.hook {
				return nil, 0, false, pushResult{code: pushExitNotStarted, err: err}, false
			}
			p.warn("%s", err)
		} else {
			add(path)
		}
	}
	budgeted = len(out)
	if p.opts.all {
		for _, path := range recentTranscripts(ctx, p.allRoots(), p.now().Add(-pushRecent)) {
			if seen[path] || !p.mayStage(path) || !sessionChanged(path, stamps) {
				continue
			}
			add(path)
		}
	}
	if p.opts.all && ctx.Err() != nil {
		p.warn("stopped looking for sessions: %s", ctx.Err())
		cut = true
	}
	return out, budgeted, cut, pushResult{}, true
}

// allRoots are the roots --all walks: the own root, then every
// usage.accounts root. A degraded run walks the own root alone.
func (p *pusher) allRoots() []string {
	var roots []string
	if own, ok := usage.OwnRoot(p.lookup); ok {
		roots = append(roots, own)
	}
	if !p.degraded {
		roots = append(roots, p.roots...)
	}
	return roots
}

// mayStage reports whether a degraded run may stage the session at path: it
// may stage only a transcript under the own root, both as named and with its
// symlinks resolved, and only when the environment names the account. A run
// that read its configuration may stage any.
func (p *pusher) mayStage(path string) bool {
	if !p.degraded {
		return true
	}
	own, ok := usage.OwnRoot(p.lookup)
	if !ok || !p.envAccount() {
		return false
	}
	return strings.HasPrefix(path, usage.TranscriptsDir(own)+string(filepath.Separator)) && p.withinOwnRoot(path)
}

// withinOwnRoot reports whether path, its symlinks resolved, lies under the
// own root's projects directory, its symlinks resolved too. The account a
// degraded run stamps is resolved from the path as named, so a symlink under
// the own root leading to another root's transcript would otherwise stage
// that transcript's rows under the own account.
//
// The check resolves the path and the file is opened by name afterwards, so a
// party able to rename entries inside the own root's projects tree during a run
// can swap a file between the two. That party already writes the transcripts
// the run reads, so the window is accepted.
func (p *pusher) withinOwnRoot(path string) bool {
	own, ok := usage.OwnRoot(p.lookup)
	if !ok {
		return false
	}
	dir, err := filepath.EvalSymlinks(usage.TranscriptsDir(own))
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, resolved)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// recentTranscripts lists the main transcripts under each root's projects
// directory whose session was modified at or after since, newest first. A
// session's time is the newest of its main transcript and its subagent
// transcripts, so a session resumed only through a subagent is listed. Only
// main transcripts are listed: subagent transcripts are staged with their
// session. A path is listed under
// the root as configured, not the target of a projects directory that is a
// symlink, so the account resolved from it is the root's.
//
// A directory's time moves when a transcript is created in it, but not when
// one is appended to in place, so the walk judges each transcript by its own
// time and never prunes a directory by its own. Reading every session's
// subagent directory is the cost of noticing an append to a subagent
// transcript of an old session; it is a stat per file and never reads content.
//
// The walk ends when ctx does and returns what it found by then, so a
// deadline bounds a large projects tree.
func recentTranscripts(ctx context.Context, roots []string, since time.Time) []string {
	type found struct {
		path string
		mod  time.Time
	}
	var all []found
	seen := map[string]bool{}
	for _, root := range roots {
		dir := usage.TranscriptsDir(root)
		walk := dir
		// WalkDir does not follow a symlink passed as its starting point.
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			walk = resolved
		}
		_ = filepath.WalkDir(walk, func(path string, e fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if err != nil {
				return nil
			}
			if e.IsDir() {
				if e.Name() == subagentsDir {
					return fs.SkipDir
				}
				return nil
			}
			if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".jsonl") {
				return nil
			}
			mod := sessionModTime(path)
			if mod.IsZero() || mod.Before(since) {
				return nil
			}
			rel, err := filepath.Rel(walk, path)
			if err != nil {
				return nil
			}
			key := filepath.Join(dir, rel)
			if seen[key] {
				return nil
			}
			seen[key] = true
			all = append(all, found{path: key, mod: mod})
			return nil
		})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = f.path
	}
	return out
}

// sessionModTime is the newest modification time among the session's files,
// or the zero time when the main transcript cannot be read.
func sessionModTime(mainPath string) time.Time {
	var newest time.Time
	for i, f := range sessionFiles(mainPath) {
		fi, err := os.Stat(f)
		if err != nil {
			if i == 0 {
				return time.Time{}
			}
			continue
		}
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}

// sessionFiles is the session's main transcript and then its subagent
// transcripts in filename order, the order usage.ParseSession reads them in.
// A subagents directory that is a symlink is followed: a run that read its
// configuration trusts every path under the roots it names, and only a
// degraded run confines the files to the own root (withinOwnRoot).
func sessionFiles(mainPath string) []string {
	files := []string{mainPath}
	dir := filepath.Join(strings.TrimSuffix(mainPath, ".jsonl"), subagentsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return files
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if ok, _ := filepath.Match("agent-*.jsonl", e.Name()); ok {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files
}

// sessionChanged reports whether any file of the session has a scan stamp
// other than the one recorded for it.
func sessionChanged(mainPath string, stamps map[string]usagestate.ScanRecord) bool {
	for _, f := range sessionFiles(mainPath) {
		fi, err := os.Stat(f)
		if err != nil {
			continue
		}
		if old, ok := stamps[f]; !ok || old.Stamp != usagestate.StampOf(fi) {
			return true
		}
	}
	return false
}

// stageSession stages every file of the session whose scan stamp changed and
// returns how many rows it staged and how many it rejected as too large for a
// batch of their own. read is set once a changed file of the
// session has been parsed, so a session none of whose changed files could be
// read reports read false. Each file is its own Ledger key, so each
// is parsed and staged on its own; every row of the session carries the one
// identity usage.ParseSession would stamp it with: the Project, Repo and Host
// of the cwd usage.SessionCwd gives, and the account of the main transcript's
// root. A changed file is parsed from the resume point recorded beside its
// stamp when usagestate.ScanStamp.GrownFrom judges it the same file grown,
// so a transcript appended to between runs is read once in total rather than
// once per run; a file with another identity, a smaller size, an earlier
// modification time or no recorded identity is parsed whole, and
// usage.ParseFileFrom also checks the bytes at each end of the resumed prefix.
// A file whose stamp matches the recorded one, or that was parsed from a
// resume point, is parsed whole for its first row's cwd only when the main
// transcript names no cwd and no earlier file of the session has a row with
// one. A file that cannot be read is reported and left for a later run. A degraded
// run reports and skips a file that lies outside the own root's projects
// directory once its symlinks are resolved, such as one reached through a
// subagents directory that is a symlink.
//
// ctx bounds the session: each file's parse is abandoned within one line of
// ctx ending, the identity's git read ends with it, and ctx is checked again
// before each file is staged. A session that ctx ends before its identity is
// resolved stages nothing, since an identity whose git read was cut short
// would stamp the rows with the wrong Repo; one that ctx ends while staging
// keeps the files already staged. Either way ctx's error is returned, and a
// file left unstaged keeps its old scan stamp, so a later run resumes it.
func (p *pusher) stageSession(ctx context.Context, mainPath string, stamps map[string]usagestate.ScanRecord, opts usage.Options) (staged, rejected int, read bool, err error) {
	type parsed struct {
		path    string
		stamp   usagestate.ScanStamp
		next    usage.Resume
		rows    []usage.Row
		changed bool
		// whole is set when rows came from a parse of the whole file, so its
		// first row's cwd is the file's.
		whole bool
	}
	var files []parsed
	anyChanged := false
	for _, f := range sessionFiles(mainPath) {
		if p.degraded && !p.withinOwnRoot(f) {
			p.warn("%s: skipped: it lies outside the own root's projects directory once its symlinks are resolved", f)
			continue
		}
		// The stamp is taken before the file is parsed, so rows appended
		// while it parses change the file after the stamp and the next scan
		// parses it again.
		fi, err := os.Stat(f)
		if err != nil {
			p.warn("%s: %s", f, err)
			continue
		}
		stamp := usagestate.StampOf(fi)
		old, seen := stamps[f]
		file := parsed{path: f, stamp: stamp, changed: !seen || old.Stamp != stamp}
		if file.changed {
			var from usage.Resume
			if seen && stamp.GrownFrom(old.Stamp) {
				from = old.Resume
			}
			r, err := usage.ParseFileFrom(ctx, f, opts, from)
			if ctx.Err() != nil {
				return 0, 0, false, ctx.Err()
			}
			if err != nil {
				p.warn("%s: %s", f, err)
				continue
			}
			file.rows, file.next, file.whole = r.Rows, r.Next, r.From == 0
			anyChanged = true
		}
		files = append(files, file)
	}
	if !anyChanged {
		return 0, 0, false, nil
	}

	lookup := p.sessionLookup()
	cwd, err := usage.SessionCwd(ctx, mainPath, func() string {
		for _, f := range files {
			if f.whole {
				if c := usage.FirstRowCwd(f.rows); c != "" {
					return c
				}
				continue
			}
			c, err := firstCwd(ctx, f.path)
			if ctx.Err() != nil {
				return ""
			}
			if err != nil {
				p.warn("%s: %s", f.path, err)
				continue
			}
			if c != "" {
				return c
			}
		}
		return ""
	})
	if ctx.Err() != nil {
		return 0, 0, true, ctx.Err()
	}
	if err != nil {
		p.warn("%s: %s", mainPath, err)
	}
	id := usage.ResolveIdentity(ctx, cwd, lookup)
	if ctx.Err() != nil {
		return 0, 0, true, ctx.Err()
	}
	acct := usage.ResolveAccount(mainPath, p.accounts, lookup)
	id.AccountUUID, id.OrganizationUUID, id.UserEmail = acct.AccountUUID, acct.OrganizationUUID, acct.UserEmail

	var scanned []usagestate.ScannedFile
	for _, f := range files {
		if !f.changed {
			continue
		}
		for i := range f.rows {
			f.rows[i].Identity = id
		}
		scanned = append(scanned, usagestate.ScannedFile{FileKey: f.path, Stamp: f.stamp, Resume: f.next, Rows: f.rows})
	}
	res, err := p.store.StageScannedSession(ctx, scanned)
	for _, q := range res.Quarantined {
		p.warn("moved a corrupt state file aside to %s", q)
	}
	return res.Staged, res.Rejected, true, err
}

// firstCwd returns the cwd of the first row usage.ParseFile emits for the
// transcript that has one, or "" when no row does. It parses the file with
// ParseFile itself: a message split across non-adjacent records takes its
// stop reason from any of them and its cwd from the last, and a reimplemented
// scan would disagree with the rows that are staged. The parse ends with ctx.
func firstCwd(ctx context.Context, path string) (string, error) {
	res, err := usage.ParseFileContext(ctx, path, usage.Options{})
	if err != nil {
		return "", err
	}
	for _, r := range res.Rows {
		if r.Cwd != "" {
			return r.Cwd, nil
		}
	}
	return "", nil
}

// send delivers every pending batch and decides the run's code. It holds the
// delivery lock from reading the Outbox until the outcome is stamped, so no
// other run posts the same batches or stamps its outcome in between. A run
// that finds another delivering skips the send and stamps nothing: the rows
// it staged stay in the Outbox for the next run. Rows st rejected as too
// large end the run with the rejected code whether or not anything is sent,
// as rows the endpoint rejects do.
func (p *pusher) send(ctx context.Context, tok usagetoken.Token, st staging) pushResult {
	if st.staged > 0 {
		p.say("staged %d rows", st.staged)
	}
	outboxFull := st.outboxFull
	release, ok, err := p.store.TryDeliver()
	if err != nil {
		return pushResult{code: pushExitNotStarted, err: err}
	}
	if !ok {
		p.say("skipped sending: another push is delivering")
		return p.outboxFull(rejectedRows(st.rejected), outboxFull)
	}
	defer func() { _ = release() }()
	pending, err := p.store.Pending()
	if errors.Is(err, usagestate.ErrBusy) {
		return p.busy()
	}
	if err != nil {
		return pushResult{code: pushExitNotStarted, err: err}
	}
	pending, held := p.forDestination(pending, tok)
	if len(pending) == 0 {
		if held.code != 0 {
			return p.outboxFull(worsePush(held, rejectedRows(st.rejected)), outboxFull)
		}
		p.say("nothing to send")
		p.recordFlush(st.partial())
		return p.outboxFull(rejectedRows(st.rejected), outboxFull)
	}
	sender, err := usageingest.NewSender(tok, usageingest.Options{RequestTimeout: p.requestTimeout, Hook: p.opts.hook})
	if err != nil {
		return p.failed(pushResult{code: pushExitMisconfigured, err: err})
	}
	fr, stop, ackErr, err := p.deliver(ctx, sender, pending, tok.Destination())
	if fr.Acked > 0 {
		p.say("sent %d of %d batches to %s: %d rows accepted, %d rejected", fr.Acked, len(pending), tok.Redacted(), fr.Accepted, fr.Rejected)
	}
	p.reportToken(fr.Token)
	if stop != nil {
		return *stop
	}

	var res pushResult
	switch {
	case err == nil:
		if held.code == 0 {
			p.recordFlush(st.partial())
		}
		res = rejectedRows(fr.Rejected + st.rejected)
	case ackErr != nil && errors.Is(ackErr, usagestate.ErrBusy):
		return p.busy()
	case ackErr != nil:
		res = p.failed(pushResult{code: pushExitDelivery, err: fmt.Errorf("record a delivered batch: %w", ackErr)})
	default:
		res = p.failed(pushResult{code: sendExitCode(err), err: err})
		var ie *usageingest.Error
		if errors.As(err, &ie) && ie.Token != nil {
			p.reportToken(ie.Token)
		}
	}
	return p.outboxFull(worsePush(worsePush(res, held), rejectedRows(st.rejected)), outboxFull)
}

// rejectedRows is the result of a run that rejected n rows, each logged to
// rejected.log: the rejected code when n is positive, success otherwise.
func rejectedRows(n int) pushResult {
	if n <= 0 {
		return pushResult{}
	}
	return pushResult{code: pushExitRejected, err: fmt.Errorf("%d rows were rejected and are logged to rejected.log in the usage state directory", n)}
}

// forDestination picks the pending batches this run may offer to tok's
// destination: those bound to it, those staged with no destination recorded,
// and, with --rebind-pending, those bound to another. deliver binds each to
// tok's destination only as it offers it. A batch bound to another destination
// is otherwise held back; batches held back are warned about once, naming how
// many, and held is then the delivery code, so the run stamps no complete
// flush.
func (p *pusher) forDestination(pending []usagestate.Batch, tok usagetoken.Token) (send []usagestate.Batch, held pushResult) {
	dest := tok.Destination()
	others := 0
	for _, b := range pending {
		if b.Destination != "" && b.Destination != dest && !p.opts.rebind {
			others++
			continue
		}
		send = append(send, b)
	}
	if others > 0 {
		p.warn("%d pending batches were staged for another ingest endpoint or key id and are not sent to %s; they stay in the Outbox, and `agtk usage push --rebind-pending` sends them with this token", others, tok.Redacted())
		held = pushResult{code: pushExitDelivery, err: fmt.Errorf("%d pending batches bound to another destination were not sent", others)}
	}
	return send, held
}

// deliver offers batches to dest in turn, stopping at the first that fails.
// A batch not yet bound to dest is bound to it immediately before it is
// offered, under the delivery lock the caller holds, so a failed delivery
// leaves bound to dest only the batch that was offered and every later batch
// bound where it was. A batch gone from the Outbox by the time it is bound is
// skipped. err is the delivery's error and ackErr the error recording a
// delivered batch returned. When stop is not nil the run ends with it: a batch
// could not be bound.
func (p *pusher) deliver(ctx context.Context, sender *usageingest.Sender, batches []usagestate.Batch, dest string) (fr usageingest.FlushResult, stop *pushResult, ackErr, err error) {
	ack := func(b usagestate.Batch, rejected []usageingest.Rejection) error {
		rs := make([]usagestate.Rejected, len(rejected))
		for i, r := range rejected {
			rs[i] = usagestate.Rejected{SessionID: r.SessionID, MessageID: r.MessageID, Reason: r.Reason}
		}
		ackErr = p.store.AckRejected(b, rs)
		return ackErr
	}
	for _, b := range batches {
		if b.Destination != dest {
			bound, present, berr := p.store.Bind(b, dest)
			if errors.Is(berr, usagestate.ErrBusy) {
				res := p.busy()
				return fr, &res, nil, nil
			}
			if berr != nil {
				return fr, &pushResult{code: pushExitNotStarted, err: berr}, nil, nil
			}
			if !present {
				continue
			}
			b = bound
		}
		one, ferr := sender.Flush(ctx, []usagestate.Batch{b}, ack)
		fr.Acked += one.Acked
		fr.Accepted += one.Accepted
		fr.Rejected += one.Rejected
		if one.Token != nil {
			fr.Token = one.Token
		}
		if ferr != nil {
			return fr, nil, ackErr, ferr
		}
	}
	return fr, nil, nil, nil
}

// recordFlush stamps a completed drain for --min-interval. A partial run, one
// that left rows unstaged because the Outbox was full, --all stopped at its
// budget or ctx ended before it staged every chosen session, has not flushed
// everything, so it stamps nothing and the next run is not skipped. Nor does a
// run that stages nothing, such as --rebind-pending alone: it read no
// transcript, so changed sessions may wait unstaged. Nor does a run that finds
// a batch in the Outbox when it stamps: staging takes the state lock, not the
// delivery lock, so another push can stage a batch while this one sends its
// snapshot, and a stamp then would let --min-interval skip runs while that
// batch waits.
func (p *pusher) recordFlush(partial bool) {
	if partial || !p.opts.stages() {
		return
	}
	_, _ = p.store.RecordFlushIfDrained(p.now())
}

// outboxFull folds a full Outbox, which ends a run with 6, into res by the
// codes' precedence.
func (p *pusher) outboxFull(res pushResult, full bool) pushResult {
	if !full {
		return res
	}
	return worsePush(res, pushResult{code: pushExitDelivery, err: usagestate.ErrOutboxFull})
}

// worsePush returns whichever of a and b comes first in the precedence 3,
// 4, 6, 5.
func worsePush(a, b pushResult) pushResult {
	if pushExitRank[b.code] > pushExitRank[a.code] {
		return b
	}
	return a
}

// sendExitCode is the code a failed send ends the run with.
func sendExitCode(err error) int {
	var ie *usageingest.Error
	if !errors.As(err, &ie) {
		return pushExitDelivery
	}
	switch ie.Kind {
	case usageingest.KindAuth:
		return pushExitAuth
	case usageingest.KindMisconfigured:
		return pushExitMisconfigured
	}
	return pushExitDelivery
}

// reportToken warns when the endpoint reported the token expiring or
// revoked.
func (p *pusher) reportToken(t *usageingest.TokenState) {
	if t == nil || t.State == usageingest.TokenActive {
		return
	}
	when := "with no expiry given"
	if t.ExpiresAt != nil {
		when = "at " + t.ExpiresAt.UTC().Format(time.RFC3339)
	}
	switch t.State {
	case usageingest.TokenExpiring:
		p.warn("the ingest token expires %s; replace it before then", when)
	case usageingest.TokenRevoked:
		p.warn("the ingest token is revoked; replace it")
	}
}
