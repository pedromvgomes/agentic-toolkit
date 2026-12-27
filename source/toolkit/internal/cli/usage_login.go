package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"strings"
	"syscall"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/monitor"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

const (
	usageLoginSummary = "Log in to an ingest endpoint and store the ingest token"
	usageLoginLong    = "Starts a device-flow login at the endpoint: prints on stderr the page to\n" +
		"open and the code to enter there, then waits until the login is approved,\n" +
		"denied or expires. The token the endpoint mints is stored in the token\n" +
		"file in the usage state directory at mode 0600, replacing any token\n" +
		"stored before. It is printed once on stdout when stdout is a terminal or\n" +
		"--print is given, and never otherwise; stderr says where it is stored.\n" +
		"The token is a secret: anyone holding it can send usage rows as you.\n" +
		"\n" +
		"--name labels the token at the endpoint; without it the label is the\n" +
		"machine's host name.\n" +
		"\n" +
		"--token-stdin stores a token issued elsewhere instead: it reads one\n" +
		"token from stdin, checks its format and checksum offline, stores it and\n" +
		"prints nothing. It takes no endpoint, since the token names its own.\n" +
		"Stdin must be a pipe or a file, as in\n" +
		"\n" +
		"  agtk usage login --token-stdin < file\n" +
		"\n" +
		"A terminal is refused: it echoes the token as it is typed. Stdin is read\n" +
		"until it is closed, so whatever writes the token must close stdin after\n" +
		"it; a writer that holds stdin open holds the login with it.\n" +
		"\n" +
		usagetoken.EnvVar + ", when set, wins over the token file; login stores the\n" +
		"file all the same and warns. config.yaml is neither read nor written.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  the token is stored\n" +
		"  1  the login failed, was denied or expired, the token does not parse,\n" +
		"     the token file cannot be written, stdin is a terminal under\n" +
		"     --token-stdin, or a token to be printed could not be written to\n" +
		"     stdout (it is stored all the same)\n" +
		"  2  usage error: an endpoint together with --token-stdin, neither of\n" +
		"     them, or --name or --print with --token-stdin"
	usageLoginNameUsage       = "label the token is given at the endpoint (default: the host name)"
	usageLoginPrintUsage      = "print the token on stdout even when stdout is not a terminal"
	usageLoginTokenStdinUsage = "store one token read from stdin instead of logging in"

	usageLogoutSummary = "Remove the stored ingest token"
	usageLogoutLong    = "Removes the token file from the usage state directory. Nothing is printed\n" +
		"when it is removed; when there is none, stderr says so and the exit code\n" +
		"is still 0. The token is not revoked at the endpoint. " + usagetoken.EnvVar + ",\n" +
		"when set, still supplies a token afterwards, and logout warns. A running\n" +
		"collector keeps sending with the token it loaded until `agtk monitor stop`,\n" +
		"and logout warns when one answers on the port its pid file records, or on\n" +
		"the default port, 43180, when there is none. config.yaml is neither read\n" +
		"nor written."
)

// maxTokenInput bounds what --token-stdin reads. A v1 token is a few hundred
// bytes; input far larger is not one token.
const maxTokenInput = 64 << 10

// loginOptions are the flags and argument of `agtk usage login`.
type loginOptions struct {
	endpoint   string
	name       string
	print      bool
	tokenStdin bool
}

func newUsageLoginSpec() *spec.Command {
	name := spec.StringFlag("name", usageLoginNameUsage)
	printFlag := spec.BoolFlag("print", usageLoginPrintUsage)
	tokenStdin := spec.BoolFlag("token-stdin", usageLoginTokenStdinUsage)
	return &spec.Command{
		Name:        "login",
		Summary:     usageLoginSummary,
		Description: synopsis("agtk usage login <endpoint> [--name <label>] [--print]\n       agtk usage login --token-stdin", usageLoginLong),
		Args:        spec.RangeArgs(0, 1),
		Flags:       []spec.Flag{name, printFlag, tokenStdin},
		Annotations: map[string]string{
			spec.SkipConfig:      "",
			spec.SkipUpdateCheck: "",
		},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			opts := loginOptions{name: name.Get(inv), print: printFlag.Get(inv), tokenStdin: tokenStdin.Get(inv)}
			if len(inv.Args) == 1 {
				opts.endpoint = inv.Args[0]
			}
			switch {
			case opts.tokenStdin && len(inv.Args) > 0:
				return &flagUsageError{msg: "agtk usage login takes an endpoint or --token-stdin, not both"}
			case !opts.tokenStdin && len(inv.Args) == 0:
				return &flagUsageError{msg: "agtk usage login needs an endpoint or --token-stdin"}
			case opts.tokenStdin && (name.IsSet(inv) || opts.print):
				return &flagUsageError{msg: "--name and --print apply to a device-flow login, not to --token-stdin"}
			}
			env := invocationEnv(inv)
			if opts.tokenStdin {
				if inv.Env.IsTerminal(spec.Stdin) {
					return errors.New("--token-stdin does not read a terminal, which echoes the token; pipe or redirect it, as in `agtk usage login --token-stdin < file`")
				}
				return loginFromStdin(ctx, env)
			}
			return loginWithDeviceFlow(ctx, env, opts, inv.Env.IsTerminal(spec.Stdout))
		},
	}
}

// loginWithDeviceFlow runs a device flow at opts.endpoint and stores the
// token it ends with. The token reaches stdout only when stdoutIsTerminal or
// --print; every other line goes to stderr, so a redirected stdout holds the
// token or nothing. The state directory is checked before the endpoint is
// asked for anything: a login that ended with a token Save refuses would leave
// a minted key the user cannot reach.
func loginWithDeviceFlow(ctx context.Context, env *Env, opts loginOptions, stdoutIsTerminal bool) error {
	if err := usagetoken.CheckDestination(); err != nil {
		return err
	}
	login, err := usageingest.StartLogin(ctx, opts.endpoint, opts.name, usageingest.LoginOptions{})
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stderr, "To log in to %s, open\n\n  %s\n\nand enter the code\n\n  %s\n\n", opts.endpoint, login.VerificationURI, login.UserCode)
	if login.VerificationURIComplete != "" {
		fmt.Fprintf(env.Stderr, "or open %s, which fills the code in.\n", login.VerificationURIComplete)
	}
	fmt.Fprintf(env.Stderr, "Waiting for the login to be approved; the code expires in %s.\n", login.ExpiresIn)

	tok, err := login.Wait(ctx)
	if err != nil {
		return err
	}
	path, err := usagetoken.Save(tok)
	if err != nil {
		return err
	}
	show := stdoutIsTerminal || opts.print
	// opts.endpoint passed CheckEndpoint's printable check and names the same
	// endpoint as the token. The token's own spelling of it is checked by
	// SameEndpoint only, which compares escaped forms, so it may hold a literal
	// control or format character and is never printed.
	fmt.Fprintf(env.Stderr, "Logged in to %s with key id %s. The token is stored in %s.\n", opts.endpoint, tok.KeyID(), path)
	if show {
		fmt.Fprintln(env.Stderr, "It is a secret, printed on stdout this once: anyone holding it can send usage rows as you.")
	} else {
		fmt.Fprintln(env.Stderr, "It is a secret: anyone holding it can send usage rows as you. It is not printed; --print prints it.")
	}
	warnIfEnvironmentWins(env)
	if show {
		// A write to a closed pipe on stdout kills the process by SIGPIPE unless
		// the signal is ignored, and the token is already stored by then: ignored,
		// the write fails with EPIPE and the error below says where the token is.
		signal.Ignore(syscall.SIGPIPE)
		// The error wraps the write's own error, which names the stream and
		// never the data, so the token stays out of the message.
		if _, err := fmt.Fprintln(env.Stdout, tok.String()); err != nil {
			return fmt.Errorf("the token is stored in %s but could not be printed on stdout: %w", path, err)
		}
	}
	return nil
}

// loginFromStdin stores the one token stdin holds. No error names the input,
// which may be a token with a typo in it. The state directory is checked
// before stdin is read, so a destination Save refuses fails the login before
// the token is consumed.
func loginFromStdin(ctx context.Context, env *Env) error {
	if err := usagetoken.CheckDestination(); err != nil {
		return err
	}
	if env.Stdin == nil {
		return errors.New("no token on stdin")
	}
	raw, err := readUntilDone(ctx, env.Stdin, maxTokenInput+1)
	if err != nil {
		return fmt.Errorf("read the token from stdin: %w", err)
	}
	if len(raw) > maxTokenInput {
		return errors.New("stdin holds more than one token")
	}
	fields := strings.Fields(string(raw))
	switch len(fields) {
	case 0:
		return errors.New("no token on stdin")
	case 1:
	default:
		return errors.New("stdin holds more than one token")
	}
	tok, err := usagetoken.Parse(fields[0])
	if err != nil {
		return err
	}
	if _, err := usagetoken.Save(tok); err != nil {
		return err
	}
	warnIfEnvironmentWins(env)
	return nil
}

func newUsageLogoutSpec() *spec.Command {
	return &spec.Command{
		Name:        "logout",
		Summary:     usageLogoutSummary,
		Description: synopsis("agtk usage logout", usageLogoutLong),
		Annotations: map[string]string{
			spec.SkipConfig:      "",
			spec.SkipUpdateCheck: "",
		},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return logout(ctx, invocationEnv(inv), config.Default().Usage.CollectorPort)
		},
	}
}

// logout removes the token file through usagetoken.Remove, which refuses a
// symlinked state directory and a directory at the token's path. A token file
// already absent is reported on stderr and is not a failure. A Collector
// answering keeps the token it loaded at startup, so logout warns. The port
// probed is the one the collector's pid file records, else defaultPort.
func logout(ctx context.Context, env *Env, defaultPort int) error {
	path, err := usagetoken.File()
	if err != nil {
		return err
	}
	removed, err := usagetoken.Remove()
	if err != nil {
		return err
	}
	if !removed {
		fmt.Fprintf(env.Stderr, "No token file at %s; nothing to remove.\n", path)
	}
	warnIfEnvironmentWins(env)
	port := defaultPort
	if dir, err := usagestate.Dir(); err == nil {
		if _, recorded, err := monitor.ReadPid(dir); err == nil && recorded != 0 {
			port = recorded
		}
	}
	if sessionreg.Probe(ctx, port).Kind == sessionreg.Daemon {
		fmt.Fprintln(env.Stderr, "warning: a running collector keeps sending with the token it loaded; run `agtk monitor stop` to end it")
	}
	return nil
}

// warnIfEnvironmentWins warns on stderr when the environment supplies the
// token, so the token file is not the one a push sends. Only usagetoken
// reads the variable; the source Resolve reports says whether it is set.
func warnIfEnvironmentWins(env *Env) {
	if _, source, _ := usagetoken.Resolve(); source == usagetoken.SourceEnv {
		fmt.Fprintf(env.Stderr, "warning: %s is set and wins over the token file\n", usagetoken.EnvVar)
	}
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
