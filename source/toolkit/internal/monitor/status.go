package monitor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// StatusConfig is what ReadStatus needs.
type StatusConfig struct {
	// Dir is the usage state directory. It need not exist.
	Dir string
	// Port is usage.collector_port.
	Port int
	// RequestTimeout is usage.request_timeout. It bounds asking the ingest
	// service, retries included. Zero is usageingest.DefaultRequestTimeout.
	RequestTimeout time.Duration
	// OutboxMaxBytes is the configured usage.outbox_max_bytes.
	OutboxMaxBytes int64
	// Version is this binary's agtk version.
	Version string
	// ResolveToken returns this process's ingest token. Nil is
	// usagetoken.Resolve.
	ResolveToken func() (usagetoken.Token, usagetoken.Source, error)
}

// DaemonState says what answers on the collector's port.
type DaemonState string

// The states of the collector's port.
const (
	DaemonNotListening DaemonState = "not listening"
	DaemonRunning      DaemonState = "running"
	DaemonForeign      DaemonState = "held by another program"
)

// TokenStatus says what is known of the ingest token.
type TokenStatus string

// The states of the ingest token.
const (
	TokenMissing TokenStatus = "none"
	TokenInvalid TokenStatus = "unusable"
	// TokenNotChecked: this process has no token and the daemon, which has
	// one, is not asked about it.
	TokenNotChecked TokenStatus = "not checked here"
	TokenActive     TokenStatus = usageingest.TokenActive
	TokenExpiring   TokenStatus = usageingest.TokenExpiring
	TokenRevoked    TokenStatus = usageingest.TokenRevoked
	TokenRefused    TokenStatus = "refused"
	// TokenUnknown: the service did not say.
	TokenUnknown TokenStatus = "unknown"
)

// TokenInfo is the token of this process. It holds nothing secret.
type TokenInfo struct {
	// KeyID is "" when this process has no usable token.
	KeyID     string
	State     TokenStatus
	ExpiresAt *time.Time
}

// Severity says whether a finding needs a person.
type Severity string

// A problem means collection does not work; a warning does not.
const (
	Problem Severity = "problem"
	Warning Severity = "warning"
)

// Finding is one thing wrong and what to do about it.
type Finding struct {
	Severity Severity
	Text     string
	Next     string
}

// SilentSession is a registered Claude Code session that sent no telemetry.
type SilentSession struct {
	ID      string
	Project string
}

// Status is the collector as ReadStatus found it. Every string in it is safe
// to print: text from a file, the daemon or the service is passed through
// termsafe.Visible and kept to one line. It holds no credential, email,
// account id or working directory.
type Status struct {
	Daemon DaemonState
	Port   int
	// Version and OutboxMaxBytes are the running daemon's. OutboxMaxBytes is
	// nil when no daemon reports one.
	Version        string
	OutboxMaxBytes *int64

	PendingBatches int
	PendingRows    int
	PendingBytes   int64
	Counters       usagestate.Counters
	// Sessions counts those seen within usagestate.SessionIdle.
	Sessions int
	// Silent is ordered by id.
	Silent []SilentSession

	// LastFlush, LastFailure and FailureReason are of the running daemon's
	// destination, or of this process's token when no daemon runs, and are zero
	// when the recorded ones are of another. A zero time means it has not
	// happened. When that destination or the recorded ones' is unknown they are
	// as recorded. They are zero too when Dir does not record the running daemon.
	LastFlush     time.Time
	LastFailure   time.Time
	FailureReason string

	Token TokenInfo
	// Findings holds the problems before the warnings.
	Findings []Finding
}

// Healthy reports whether no finding is a Problem.
func (s Status) Healthy() bool {
	return !slices.ContainsFunc(s.Findings, func(f Finding) bool { return f.Severity == Problem })
}

func (s *Status) problem(text, next string) {
	s.Findings = append(s.Findings, Finding{Problem, text, next})
}

func (s *Status) warning(text, next string) {
	s.Findings = append(s.Findings, Finding{Warning, text, next})
}

// oneLine is termsafe.Visible with newlines escaped too, so a value cannot
// start a line of its own.
func oneLine(s string) string {
	return strings.ReplaceAll(termsafe.Visible(s), "\n", `\n`)
}

// ReadStatus reads the state directory, asks the port who listens and asks the
// ingest service whether this process's token is accepted, and judges what it
// finds. It changes nothing on disk and takes no lock. An error means the
// status could not be worked out, which a ctx that ends is: everything else
// that is wrong is a Finding.
func ReadStatus(ctx context.Context, cfg StatusConfig) (Status, error) {
	resolve := cfg.ResolveToken
	if resolve == nil {
		resolve = usagetoken.Resolve
	}
	report, err := usagestate.ReadReport(cfg.Dir, time.Now())
	if err != nil {
		return Status{}, fmt.Errorf("monitor: %w", err)
	}
	daemon := sessionreg.Probe(ctx, cfg.Port)
	st := newStatus(cfg, report, daemon)

	tok, source, tokenErr := resolve()
	// The token file is what `agtk usage login` writes, and a token set in the
	// environment wins over it.
	login := "`agtk usage login`"
	if source == usagetoken.SourceEnv {
		login = "`agtk usage login`, and unset the token this shell's environment holds, which wins over the saved one"
	}
	running := st.Daemon == DaemonRunning
	// unrecorded: another state directory's daemon answers, so nothing in Dir
	// is judged as its own.
	unrecorded := running && st.judgeUnrecorded(cfg, daemon.PID)
	destination := tok.Destination()
	if running {
		destination = daemon.Destination
	}
	if !unrecorded && (destination == "" || report.Flush.Destination == "" || report.Flush.Destination == destination) {
		st.LastFlush = report.Flush.LastFlush
		st.LastFailure = report.Flush.LastFailure
		st.FailureReason = oneLine(report.Flush.FailureReason)
	}
	if tokenErr != nil {
		st.judgeTokenError(tokenErr, login)
	} else if err := st.askService(ctx, tok, cfg.RequestTimeout, login); err != nil {
		return Status{}, err
	}
	// Judged here: a context that ended makes the probe read a listener that
	// is not there.
	if err := ctx.Err(); err != nil {
		return Status{}, fmt.Errorf("monitor: %w", err)
	}

	st.judgePort(cfg.Port, daemon.TimedOut)
	if running {
		st.judgeDaemon(cfg, daemon, tok, unrecorded)
	}
	switch {
	case unrecorded:
	case running:
		st.judgeSessions(report.Sessions, daemon.Destination)
		st.judgeHeld(cfg, report.PendingByDestination, daemon.Destination, "the collector's")
	default:
		st.judgeHeld(cfg, report.PendingByDestination, tok.Destination(), "this one")
	}
	st.judgeForward(cfg)
	if !unrecorded {
		st.judgeCounters()
	}
	st.judgeUnreadable(report.Unreadable)
	st.judgeQuarantined(report.Quarantined)

	slices.SortStableFunc(st.Findings, func(a, b Finding) int {
		// "problem" sorts before "warning".
		return strings.Compare(string(a.Severity), string(b.Severity))
	})
	return st, nil
}

// newStatus is what the state directory and the port say, before anything is
// judged.
func newStatus(cfg StatusConfig, report usagestate.Report, daemon sessionreg.Result) Status {
	st := Status{
		Daemon:         DaemonNotListening,
		Port:           cfg.Port,
		PendingBatches: report.PendingBatches,
		PendingRows:    report.PendingRows,
		PendingBytes:   report.PendingBytes,
		Counters:       report.Counters,
		Sessions:       len(report.Sessions),
	}
	switch daemon.Kind {
	case sessionreg.Daemon:
		st.Daemon = DaemonRunning
		st.Version = oneLine(daemon.Version)
		st.OutboxMaxBytes = daemon.OutboxMaxBytes
	case sessionreg.Foreign:
		st.Daemon = DaemonForeign
	}
	return st
}

// judgeUnrecorded reports whether the running daemon, whose pid is daemonPID,
// is another than the one cfg.Dir records, and makes that a problem.
func (st *Status) judgeUnrecorded(cfg StatusConfig, daemonPID int) bool {
	// Read after the probe: a collector records its pid before it serves.
	pid, port, err := ReadPid(cfg.Dir)
	if err == nil && pid == daemonPID && port == cfg.Port {
		return false
	}
	st.problem(fmt.Sprintf("port %d is served by pid %d, which is not the collector %s records, so the figures here are not its own",
		cfg.Port, daemonPID, oneLine(PidPath(cfg.Dir))),
		"run `agtk monitor status` from the shell whose state directory started that collector, or set usage.collector_port to another port, then `agtk monitor start`")
	return true
}

// judgeTokenError judges why this process has no usable token. It reads the
// last forward, which must be set already.
func (st *Status) judgeTokenError(tokenErr error, login string) {
	var parseErr *usagetoken.ParseError
	switch {
	case errors.Is(tokenErr, usagetoken.ErrNoToken) && st.Daemon == DaemonRunning:
		st.Token.State = TokenNotChecked
		if st.LastFailure.After(st.LastFlush) {
			st.problem("the collector's last forward failed: "+st.FailureReason,
				"fix what the reason says; for a refused token, "+login+", then `agtk monitor start`")
		}
	case errors.Is(tokenErr, usagetoken.ErrNoToken):
		st.Token.State = TokenMissing
		st.problem("there is no ingest token here and no collector is running", login+", then `agtk monitor start`")
	case errors.As(tokenErr, &parseErr):
		st.Token.State = TokenInvalid
		st.problem("the ingest token is malformed: "+oneLine(parseErr.Error()), login)
	case errors.Is(tokenErr, usagetoken.ErrInsecureFile):
		st.Token.State = TokenInvalid
		st.problem("the token file is readable by others or is not a regular file", login)
	default:
		st.Token.State = TokenInvalid
		st.problem("the ingest token cannot be read: "+oneLine(tokenErr.Error()), login)
	}
}

// judgePort judges a port no collector answers on. timedOut says its listener
// did not answer in time. It reads the token's state, which must be set
// already.
func (st *Status) judgePort(port int, timedOut bool) {
	switch {
	case st.Daemon == DaemonForeign && timedOut:
		st.problem(fmt.Sprintf("whatever listens on port %d did not identify itself in time", port),
			"run `agtk monitor status` again; if it stays so, set usage.collector_port to another port")
	case st.Daemon == DaemonForeign:
		st.problem(fmt.Sprintf("port %d is held by a program that is not the collector", port),
			"set usage.collector_port to another port, then `agtk monitor start`")
	// With no token either, the one finding about both is already made.
	case st.Daemon == DaemonNotListening && st.Token.State != TokenMissing:
		st.problem(fmt.Sprintf("no collector listens on port %d", port), "`agtk monitor start`")
	}
}

// askService asks the ingest service about tok and records the answer.
func (st *Status) askService(ctx context.Context, tok usagetoken.Token, timeout time.Duration, login string) error {
	if timeout <= 0 {
		timeout = usageingest.DefaultRequestTimeout
	}
	sender, err := usageingest.NewSender(tok, usageingest.Options{RequestTimeout: timeout})
	if err != nil {
		return fmt.Errorf("monitor: %w", err)
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, err := sender.Probe(bounded)
	if ctx.Err() != nil {
		return fmt.Errorf("monitor: %w", ctx.Err())
	}
	st.Token = TokenInfo{KeyID: tok.KeyID(), State: TokenUnknown}
	var sendErr *usageingest.Error
	switch {
	case err == nil:
		st.Token.State = TokenStatus(answer.State)
		st.Token.ExpiresAt = answer.ExpiresAt
		if answer.State == usageingest.TokenExpiring {
			expiry := "soon"
			if answer.ExpiresAt != nil {
				expiry = "at " + answer.ExpiresAt.UTC().Format(time.RFC3339)
			}
			st.warning("the ingest token expires "+expiry, login+", then `agtk monitor start`")
		}
	case errors.As(err, &sendErr) && sendErr.Kind == usageingest.KindAuth:
		st.Token.State = TokenRefused
		if sendErr.Token != nil {
			st.Token.State = TokenRevoked
		}
		st.problem("the ingest service refuses the token: "+oneLine(err.Error()), login+", then `agtk monitor start`")
	case errors.As(err, &sendErr) && sendErr.Kind == usageingest.KindMisconfigured:
		st.problem("the ingest endpoint is wrong: "+oneLine(err.Error()),
			"check the address in the reason; a token for the right service comes from "+login)
	default:
		st.problem("the ingest service cannot be reached or does not answer: "+oneLine(err.Error()),
			"check the network and the service, then run `agtk monitor status` again")
	}
	return nil
}

// judgeDaemon compares the running daemon with this process's token, binary and
// configuration. It reads the token's state, which must be set already.
func (st *Status) judgeDaemon(cfg StatusConfig, daemon sessionreg.Result, tok usagetoken.Token, unrecorded bool) {
	// from starts the advice that needs a token.
	from, replace := "", "`agtk monitor start`"
	switch {
	case unrecorded:
		// Start and Stop signal only the collector their own state
		// directory records.
		from = "from the shell whose state directory started that collector, with an ingest token, "
		replace = "from the shell whose state directory started that collector, with this token, `agtk monitor start`"
	case tok.IsZero():
		// `agtk monitor start` needs a token.
		from = "from a shell that holds the ingest token, "
	}
	// refused: starting a collector with this token cannot work.
	refused := st.Token.State == TokenRefused || st.Token.State == TokenRevoked
	if !tok.IsZero() && !refused && (daemon.KeyID != tok.KeyID() || daemon.Destination != tok.Destination()) {
		st.problem("the collector sends with another ingest token than this one", replace)
	}
	if st.Version != oneLine(cfg.Version) {
		st.warning(fmt.Sprintf("the collector is agtk %s and this is %s", st.Version, oneLine(cfg.Version)),
			from+"`agtk monitor start` replaces it")
	}
	// Start leaves a collector that differs only in its bound running.
	if b := st.OutboxMaxBytes; b != nil && *b != cfg.OutboxMaxBytes {
		st.warning(fmt.Sprintf("the collector runs with an outbox bound of %d bytes, not the configured %d", *b, cfg.OutboxMaxBytes),
			from+"`agtk monitor stop`, then `agtk monitor start`")
	}
}

// judgeSessions finds the sessions of a daemon sending to destination that sent
// no telemetry, and those registered under another token, whose telemetry it
// drops.
func (st *Status) judgeSessions(sessions map[string]usagestate.Session, destination string) {
	if destination == "" {
		return
	}
	var silent, elsewhere []string
	for _, id := range slices.Sorted(maps.Keys(sessions)) {
		sess := sessions[id]
		s := SilentSession{ID: oneLine(id), Project: oneLine(sess.Project)}
		named := fmt.Sprintf("%s (project %s)", s.ID, s.Project)
		switch {
		case sess.Destination != destination:
			elsewhere = append(elsewhere, named)
		case sess.Source == "CLAUDE" && sess.LastEvent.IsZero():
			st.Silent = append(st.Silent, s)
			silent = append(silent, named)
		}
	}
	if len(silent) > 0 {
		st.warning("no telemetry yet from session "+strings.Join(silent, ", "),
			"`agtk monitor init` turns telemetry on; a session before its first prompt looks the same")
	}
	if len(elsewhere) > 0 {
		st.warning("registered under another ingest token than the collector's: session "+strings.Join(elsewhere, ", "),
			"resume it or run /clear, which registers it again")
	}
}

// outboxBound is the running daemon's outbox bound, or the configured one when
// no daemon reports one.
func (st *Status) outboxBound(cfg StatusConfig) int64 {
	if st.OutboxMaxBytes != nil {
		return *st.OutboxMaxBytes
	}
	return cfg.OutboxMaxBytes
}

// judgeHeld warns of rows held for another destination than destination, which
// is that of the token than names. An empty destination is unknown.
func (st *Status) judgeHeld(cfg StatusConfig, pending map[string]int, destination, than string) {
	if destination == "" {
		return
	}
	held := 0
	for dest, rows := range pending {
		if dest != destination {
			held += rows
		}
	}
	if held == 0 {
		return
	}
	otherwise := "otherwise they stay until the outbox bound displaces them"
	if st.outboxBound(cfg) == 0 {
		otherwise = "nothing displaces them, as the outbox bound is 0, so they stay until such a collector runs"
	}
	st.warning(fmt.Sprintf("%d rows are held for another ingest token than %s", held, than),
		"only a collector whose token has the same key id and endpoint sends them; "+otherwise)
}

// judgeForward warns of a failed forward while the service accepts the token.
// An accepted token shows that this process reaches the service, not that the
// collector does. The last failure stays recorded after later successes, so the
// times decide.
func (st *Status) judgeForward(cfg StatusConfig) {
	accepted := st.Token.State == TokenActive || st.Token.State == TokenExpiring
	if !accepted || !st.LastFailure.After(st.LastFlush) {
		return
	}
	next := "the rows held for this token are sent again once a forward succeeds"
	if st.outboxBound(cfg) == 0 {
		next = "rows exported at an outbox bound of 0 are not sent again; any still held are, once a forward succeeds"
	}
	if st.Daemon == DaemonRunning {
		next += "; if it keeps failing, run `agtk monitor stop`, then `agtk monitor start` from this shell, " +
			"as the collector keeps the proxy and CA settings of the shell that started it"
	}
	st.warning("the last forward failed: "+st.FailureReason, next)
}

// judgeCounters warns of what was let go.
func (st *Status) judgeCounters() {
	c := st.Counters
	if c.OverflowDrops > 0 {
		st.warning(fmt.Sprintf("%d rows were dropped because the outbox was full", c.OverflowDrops),
			"they are not sent; usage.outbox_max_bytes sets how much is held")
	}
	if c.LostRows > 0 {
		st.warning(fmt.Sprintf("%d rows were lost: neither held nor answered by the service", c.LostRows),
			"they are not sent again")
	}
	if c.RejectedRows > 0 {
		st.warning(fmt.Sprintf("the ingest service refused %d rows", c.RejectedRows),
			"they are not sent again; the reasons are in rejected.log in the usage state directory")
	}
	if c.UnregisteredDrops > 0 {
		st.warning(fmt.Sprintf("%d events were dropped as their session was not registered", c.UnregisteredDrops),
			"`agtk session init` registers a session; resume it or run /clear")
	}
}

// judgeUnreadable warns of state files that cannot be read.
func (st *Status) judgeUnreadable(unreadable []string) {
	for _, path := range unreadable {
		st.warning("unreadable state file "+oneLine(path),
			"what it held is missing from this report; the collector moves it aside when it next reads it")
	}
}

// judgeQuarantined warns of corrupt state files that were moved aside.
func (st *Status) judgeQuarantined(quarantined []string) {
	for _, path := range quarantined {
		st.warning("a state file could not be read and was moved aside: "+oneLine(path),
			"what it held is missing from this report, and rows in an outbox batch are not sent; delete the file to clear this warning")
	}
}
