package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

const (
	backlogSummary = "Read a repository's backlog items from its GitHub issues, and sync its agtk: labels"
	backlogLong    = "Reads backlog items: the open GitHub issues carrying an agtk: label.\n" +
		"\n" +
		"Every subcommand only reads, except `labels sync`, which writes the\n" +
		"repository's agtk:* labels and, with --full, adds a retired label's\n" +
		"replacement to the open issues carrying it, and `state`, which moves one\n" +
		"item between state labels (ADR 0034). Nothing here posts, comments on or\n" +
		"edits an issue's body."
)

// newBacklogSpec is the backlog group. It runs nothing itself: bare `agtk
// backlog` prints its help, and a word naming no subcommand is a usage error,
// so a factory naming a subcommand this binary lacks never reads as success.
func newBacklogSpec() *spec.Command {
	seam := clientSeam{}
	return &spec.Command{
		Name:        "backlog",
		Summary:     backlogSummary,
		Description: backlogLong,
		Commands: []*spec.Command{
			newBacklogListSpec(seam), newBacklogVerifySpec(seam), newBacklogLabelsSpec(seam),
			newBacklogStateSpec(seam), newBacklogClosesSpec(seam),
		},
	}
}

func newBacklogCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backlog",
		Short: backlogSummary,
		Long:  backlogLong,
		// Without a RunE, cobra takes an unknown subcommand as an argument,
		// prints help and exits 0, so a factory naming a subcommand this
		// binary lacks would read as having succeeded.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	seam := clientSeam{}
	cmd.AddCommand(newBacklogListCmd(env, seam), newBacklogVerifyCmd(env, seam), newBacklogLabelsCmd(env, seam), newBacklogStateCmd(env, seam), newBacklogClosesCmd(env, seam))
	return cmd
}

// requiredFlag refuses a command line that leaves out a flag the command
// cannot run without, as a usage error.
func requiredFlag[T spec.FlagValue](inv *spec.Invocation, f *spec.FlagOf[T], value string) error {
	if f.IsSet(inv) {
		return nil
	}
	return &flagUsageError{msg: fmt.Sprintf("--%s %s is required", f.Name(), value)}
}

// backlogOwnerRE and backlogRepoRE are the characters GitHub allows in an
// owner and a repository name. Both end up in a request path, so anything
// else is refused rather than escaped.
var (
	backlogOwnerRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	backlogRepoRE  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	backlogNumRE   = regexp.MustCompile(`^[1-9][0-9]*$`)
	backlogAppRE   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
)

// parseBacklogRepo reads "owner/repo", and refuses anything with a missing
// part, an extra segment or a character GitHub does not allow.
func parseBacklogRepo(s string) (string, error) {
	owner, repo, ok := strings.Cut(s, "/")
	if !ok || !backlogOwnerRE.MatchString(owner) || !backlogRepoRE.MatchString(repo) || repo == "." || repo == ".." {
		return "", fmt.Errorf("%q is not a repository: want owner/repo", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	return owner + "/" + repo, nil
}

// parseBacklogItem reads "owner/repo#N", where N is a positive issue number
// written in plain decimal.
func parseBacklogItem(s string) (string, int, error) {
	slug, num, ok := strings.Cut(s, "#")
	if !ok {
		return "", 0, fmt.Errorf("%q is not a backlog item: want owner/repo#N", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	repo, err := parseBacklogRepo(slug)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a backlog item: want owner/repo#N", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	if !backlogNumRE.MatchString(num) {
		return "", 0, fmt.Errorf("%q is not a backlog item: the issue number must be a positive integer", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	number, err := strconv.Atoi(num)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a backlog item: the issue number is out of range", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	return repo, number, nil
}

// backlogToken resolves the token every backlog command reads, and labels
// sync writes, with: the one in GH_TOKEN, GITHUB_TOKEN or gh's login for
// github.com, and nothing else. The App registration is never consulted, even
// on a machine that holds one: the review App may hold no issue permissions on
// the repository, and nothing a backlog command decides depends on acting as
// it (ADR 0028, ADR 0034). Where the token came from is returned for errors to
// name. `what` is the work the token is for and `can` is what it must be able
// to do, both as the missing-token error words them.
func backlogToken(seam clientSeam, repo, what, can string) (token, source string, err error) {
	token, source, lookupErr := seam.token()
	if token == "" {
		return "", "", fmt.Errorf("no GitHub token to %s %s with: set GH_TOKEN or GITHUB_TOKEN to a token that can %s, or run `gh auth login`%s", what, repo, can, ghLookupNote(lookupErr)) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	return token, source, nil
}

// backlogReader builds the client every backlog read goes through, from the
// token backlogToken resolves.
func backlogReader(seam clientSeam, repo string) (*githubapp.ReadClient, string, error) {
	token, source, err := backlogToken(seam, repo, "read", "read its issues")
	if err != nil {
		return nil, "", err
	}
	reader, err := githubapp.NewReadClient(token, repo, seam.options()...)
	if err != nil {
		return nil, "", err
	}
	return reader, source, nil
}

const (
	backlogListSummary = "List the open backlog items of a repository, with their states, predecessors and Feature"
	backlogListLong    = "Lists every open issue carrying an agtk: label, in issue-number order.\n" +
		"\n" +
		"An item is shown in each state label it carries and in no other, so an\n" +
		"item is queued here only when it carries agtk:queued. Listing says nothing\n" +
		"about whether an item is trusted: that is `agtk backlog verify`, which\n" +
		"this command never runs.\n" +
		"\n" +
		"Titles are printed quoted, since anybody who can open an issue writes\n" +
		"them. With --json, stdout is a JSON array of items."
	backlogListRepoUsage = "the repository to read, as owner/repo"
	backlogListJSONUsage = "emit a JSON array of items"
)

func newBacklogListSpec(seam clientSeam) *spec.Command {
	repo := spec.StringFlag("repo", backlogListRepoUsage)
	jsonOut := spec.BoolFlag("json", backlogListJSONUsage)
	return &spec.Command{
		Name:        "list",
		Summary:     backlogListSummary,
		Description: backlogListLong,
		Flags:       []spec.Flag{repo, jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			if err := requiredFlag(inv, repo, "owner/repo"); err != nil {
				return err
			}
			return runBacklogList(ctx, invocationEnv(inv), seam, repo.Get(inv), jsonOut.Get(inv))
		},
	}
}

func newBacklogListCmd(env *Env, seam clientSeam) *cobra.Command {
	var (
		repoFlag string
		jsonOut  bool
	)
	cmd := &cobra.Command{
		Use:   "list --repo owner/repo",
		Short: backlogListSummary,
		Long:  backlogListLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBacklogList(cmd.Context(), env, seam, repoFlag, jsonOut)
		},
	}
	cmd.Flags().StringVar(&repoFlag, "repo", "", backlogListRepoUsage)
	cmd.Flags().BoolVar(&jsonOut, "json", false, backlogListJSONUsage)
	_ = cmd.MarkFlagRequired("repo")
	return cmd
}

func runBacklogList(ctx context.Context, env *Env, seam clientSeam, repoFlag string, jsonOut bool) error {
	repo, err := parseBacklogRepo(repoFlag)
	if err != nil {
		return fmt.Errorf("--repo: %w", err)
	}
	reader, variable, err := backlogReader(seam, repo)
	if err != nil {
		return err
	}
	items, err := backlog.List(ctx, reader, repo)
	if err != nil {
		return fmt.Errorf("list the backlog of %s with the token in %s: %w", repo, variable, err)
	}
	if jsonOut {
		if items == nil {
			items = []backlog.Item{}
		}
		return writeJSON(env, items)
	}
	printBacklogItems(env, repo, items)
	return nil
}

// printBacklogItems writes one line per item.
//
// Every string GitHub supplied is printed with %q: a title is written by
// whoever opened the issue, and a newline in one would otherwise print lines
// of its own into whatever reads this output.
func printBacklogItems(env *Env, repo string, items []backlog.Item) {
	if len(items) == 0 {
		fmt.Fprintf(env.Stdout, "no open backlog items on %s\n", repo)
		return
	}
	for _, item := range items {
		states := "none"
		if len(item.States) > 0 {
			quoted := make([]string, len(item.States))
			for i, state := range item.States {
				quoted[i] = fmt.Sprintf("%q", state)
			}
			states = strings.Join(quoted, " ")
		}
		stub := "no"
		if item.Stub {
			stub = "yes"
		}
		predecessors := "none"
		if len(item.Predecessors) > 0 {
			numbers := make([]string, len(item.Predecessors))
			for i, n := range item.Predecessors {
				numbers[i] = "#" + strconv.Itoa(n)
			}
			done := "all done"
			if !item.PredecessorsDone {
				done = "not all done"
			}
			predecessors = strings.Join(numbers, " ") + ", " + done
		}
		feature := "none"
		if item.Feature != nil {
			feature = fmt.Sprintf("#%d %q", item.Feature.Number, item.Feature.Title)
		}
		fmt.Fprintf(env.Stdout, "#%d %q | states: %s | stub: %s | predecessors: %s | feature: %s\n",
			item.Number, item.Title, states, stub, predecessors, feature)
	}
}

// backlogVerifiedJSON is verify's answer for a trusted item.
type backlogVerifiedJSON struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	SHA256 string `json:"sha256"`
	Body   string `json:"body"`
}

// backlogRefusedJSON is verify's answer for a refused item.
type backlogRefusedJSON struct {
	Repo    string         `json:"repo"`
	Number  int            `json:"number"`
	Kind    backlog.Kind   `json:"kind"`
	Reason  backlog.Reason `json:"reason"`
	Message string         `json:"message"`
}

const (
	backlogVerifySummary = "Decide whether a backlog item may be acted on, and print its body and SHA-256 when it may"
	backlogVerifyLong    = "Reads GitHub's record of a backlog item and answers whether it is trusted\n" +
		"(ADR 0028): the author and every editor of the body have write access, the\n" +
		"latest agtk:queued label came from the trusted App or an account with write\n" +
		"access, and no body edit is at or after that label. Only the body is the\n" +
		"work; no comment is read.\n" +
		"\n" +
		"It reads with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
		"for github.com (`gh auth token`), and never as an App registration, even\n" +
		"on a machine that holds one.\n" +
		"\n" +
		"Trusted, it exits 0. Its text output is one line, `sha256 <hex>`, and\n" +
		"after that line's newline the body byte for byte, with nothing appended.\n" +
		"With --json, stdout is {\"repo\",\"number\",\"sha256\",\"body\"}.\n" +
		"\n" +
		"Refused, it exits 1 and stderr names the kind, the reason and what was\n" +
		"found: \"not trusted\" when GitHub's record fails a condition, and\n" +
		"\"could not determine\" when a read failed and nothing about the item was\n" +
		"learned. With --json, stdout also carries the refusal as\n" +
		"{\"repo\",\"number\",\"kind\",\"reason\",\"message\"}, where kind is\n" +
		"\"not-trusted\" or \"could-not-determine\"."
	backlogVerifyTrustedAppUsage = "the slug of the App whose agtk:queued label is trusted; without it, only accounts with write access are"
	backlogVerifyJSONUsage       = "emit the answer, trusted or refused, as JSON on stdout"
)

func newBacklogVerifySpec(seam clientSeam) *spec.Command {
	trustedApp := spec.StringFlag("trusted-app", backlogVerifyTrustedAppUsage)
	jsonOut := spec.BoolFlag("json", backlogVerifyJSONUsage)
	return &spec.Command{
		Name:        "verify",
		Summary:     backlogVerifySummary,
		Description: backlogVerifyLong,
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{trustedApp, jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runBacklogVerify(ctx, invocationEnv(inv), seam, inv.Args[0], trustedApp.Get(inv), jsonOut.Get(inv))
		},
	}
}

func newBacklogVerifyCmd(env *Env, seam clientSeam) *cobra.Command {
	var (
		trustedApp string
		jsonOut    bool
	)
	cmd := &cobra.Command{
		Use:   "verify owner/repo#N",
		Short: backlogVerifySummary,
		Long:  backlogVerifyLong,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBacklogVerify(cmd.Context(), env, seam, args[0], trustedApp, jsonOut)
		},
	}
	cmd.Flags().StringVar(&trustedApp, "trusted-app", "", backlogVerifyTrustedAppUsage)
	cmd.Flags().BoolVar(&jsonOut, "json", false, backlogVerifyJSONUsage)
	return cmd
}

func runBacklogVerify(ctx context.Context, env *Env, seam clientSeam, ref, trustedApp string, jsonOut bool) error {
	repo, number, err := parseBacklogItem(ref)
	if err != nil {
		return err
	}
	if trustedApp != "" && !backlogAppRE.MatchString(trustedApp) {
		return fmt.Errorf("--trusted-app %q is not an App slug: name the App as it appears in its URL, without \"[bot]\"", trustedApp)
	}
	reader, _, err := backlogReader(seam, repo)
	if err != nil {
		return err
	}
	verified, refusal := backlog.Verify(ctx, reader, repo, number, trustedApp)
	if refusal != nil {
		return refuseBacklogItem(env, repo, number, refusal, jsonOut)
	}
	if jsonOut {
		return writeJSON(env, backlogVerifiedJSON{Repo: repo, Number: number, SHA256: verified.SHA256, Body: verified.Body})
	}
	// The body is the payload, consumed byte for byte and compared against
	// the hash, so it is written raw and nothing follows it.
	if _, err := fmt.Fprintf(env.Stdout, "sha256 %s\n", verified.SHA256); err != nil {
		return err
	}
	_, err = io.WriteString(env.Stdout, verified.Body)
	return err
}

// refuseBacklogItem reports a refusal and returns the error that makes the
// command exit non-zero. The message quotes logins and labels GitHub
// supplied, and is printed with %q as a whole so nothing in it can start a
// line of its own.
func refuseBacklogItem(env *Env, repo string, number int, refusal *backlog.Refusal, jsonOut bool) error {
	if jsonOut {
		if err := writeJSON(env, backlogRefusedJSON{
			Repo: repo, Number: number, Kind: refusal.Kind, Reason: refusal.Reason, Message: refusal.Message,
		}); err != nil {
			return err
		}
	}
	verdict := "could not determine whether it is trusted"
	if refusal.Kind == backlog.Untrusted {
		verdict = "not trusted"
	}
	return fmt.Errorf("%s#%d: %s (%s): %q", repo, number, verdict, refusal.Reason, refusal.Message)
}

const (
	backlogLabelsSummary = "Print the canonical backlog label set: name, colour and description"
	backlogLabelsLong    = "Prints the agtk: labels a backlog uses, in order, each with its colour as\n" +
		"six hex digits (the form `gh label create --color` takes) and its\n" +
		"description. Plain `labels` touches no repository: nothing is read from\n" +
		"or written to GitHub. With --json, stdout is a JSON array of\n" +
		"{\"name\",\"color\",\"description\"}.\n" +
		"\n" +
		"`labels sync` writes them to a repository.\n" +
		"\n" +
		"With --retired, prints the labels the toolkit no longer writes instead,\n" +
		"one per line as `name → replacement`, or the name alone when nothing\n" +
		"replaces it. With --json, stdout is a JSON array of\n" +
		"{\"name\",\"replaced_by\"}, `[]` when there are none."
	backlogLabelsJSONUsage    = "emit a JSON array of labels"
	backlogLabelsRetiredUsage = "print the retired labels instead of the canonical set"

	backlogLabelsSyncSummary = "Create or update the repository's canonical agtk: labels, and with --full retire the retired ones"
	backlogLabelsSyncLong    = "Reads the repository's labels once and creates or updates every canonical\n" +
		"agtk: label that is missing or differs in colour or description (ADR 0034).\n" +
		"Plain `sync` deletes no label and edits no issue, and every label outside\n" +
		"the canonical set is left as it is.\n" +
		"\n" +
		"It writes with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
		"for github.com (`gh auth token`), and never as an App registration.\n" +
		"Without --repo, it syncs the repository the checkout's origin names.\n" +
		"\n" +
		"Nothing is printed when the labels already match. Each label written is\n" +
		"one line on stdout, `created <name>` or `updated <name>`. It goes on past\n" +
		"a label it fails to write; each such label is one line on stderr naming\n" +
		"it and what GitHub answered, and the command exits non-zero. A failed\n" +
		"read writes nothing and exits non-zero.\n" +
		"\n" +
		"With --full, it also retires each retired label the repository has\n" +
		"(`agtk backlog labels --retired`): it adds the label's replacement to\n" +
		"every open issue and pull request carrying it, then deletes it, and with\n" +
		"it every closed issue's use of it. A retired label is deleted only once\n" +
		"every carry-over to its replacement has succeeded, and no other label is\n" +
		"ever deleted. Before writing anything it prints every change it will make\n" +
		"and asks for confirmation on the terminal; only `y` or `yes` goes on, and\n" +
		"no flag skips the question. When standard input is not a terminal it\n" +
		"refuses before reading anything. When a canonical label fails to write,\n" +
		"no retired label is carried over or deleted."
	backlogLabelsSyncRepoUsage = "the repository to sync, as owner/repo; defaults to the one the checkout's origin names"
	backlogLabelsSyncFullUsage = "also carry each retired label's open items over to its replacement and delete it, after confirmation at a terminal"
)

func newBacklogLabelsSpec(seam clientSeam) *spec.Command {
	jsonOut := spec.BoolFlag("json", backlogLabelsJSONUsage)
	retired := spec.BoolFlag("retired", backlogLabelsRetiredUsage)
	return &spec.Command{
		Name:        "labels",
		Summary:     backlogLabelsSummary,
		Description: backlogLabelsLong,
		Flags:       []spec.Flag{jsonOut, retired},
		Run: func(_ context.Context, inv *spec.Invocation) error {
			return runBacklogLabels(invocationEnv(inv), jsonOut.Get(inv), retired.Get(inv))
		},
		Commands: []*spec.Command{newBacklogLabelsSyncSpec(seam)},
	}
}

func newBacklogLabelsCmd(env *Env, seam clientSeam) *cobra.Command {
	var jsonOut, retired bool
	cmd := &cobra.Command{
		Use:   "labels",
		Short: backlogLabelsSummary,
		Long:  backlogLabelsLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBacklogLabels(env, jsonOut, retired)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, backlogLabelsJSONUsage)
	cmd.Flags().BoolVar(&retired, "retired", false, backlogLabelsRetiredUsage)
	cmd.AddCommand(newBacklogLabelsSyncCmd(env, seam))
	return cmd
}

func runBacklogLabels(env *Env, jsonOut, retired bool) error {
	if retired {
		list := backlog.Retired()
		if jsonOut {
			return writeJSON(env, list)
		}
		for _, r := range list {
			if r.ReplacedBy != nil {
				fmt.Fprintf(env.Stdout, "%s → %s\n", r.Name, *r.ReplacedBy)
			} else {
				fmt.Fprintln(env.Stdout, r.Name)
			}
		}
		return nil
	}
	labels := backlog.Labels()
	if jsonOut {
		if labels == nil {
			labels = []backlog.Label{}
		}
		return writeJSON(env, labels)
	}
	for _, label := range labels {
		fmt.Fprintf(env.Stdout, "%q %s %q\n", label.Name, label.Color, label.Description)
	}
	return nil
}

func newBacklogLabelsSyncSpec(seam clientSeam) *spec.Command {
	repo := spec.StringFlag("repo", backlogLabelsSyncRepoUsage)
	full := spec.BoolFlag("full", backlogLabelsSyncFullUsage)
	return &spec.Command{
		Name:        "sync",
		Summary:     backlogLabelsSyncSummary,
		Description: backlogLabelsSyncLong,
		Flags:       []spec.Flag{repo, full},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codedExit(runBacklogLabelsSync(ctx, invocationEnv(inv), seam, repo.Get(inv), full.Get(inv)))
		},
	}
}

func newBacklogLabelsSyncCmd(env *Env, seam clientSeam) *cobra.Command {
	var (
		repoFlag string
		full     bool
	)
	cmd := &cobra.Command{
		Use:   "sync [--repo owner/repo] [--full]",
		Short: backlogLabelsSyncSummary,
		Long:  backlogLabelsSyncLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBacklogLabelsSync(cmd.Context(), env, seam, repoFlag, full)
		},
	}
	cmd.Flags().StringVar(&repoFlag, "repo", "", backlogLabelsSyncRepoUsage)
	cmd.Flags().BoolVar(&full, "full", false, backlogLabelsSyncFullUsage)
	return cmd
}

func runBacklogLabelsSync(ctx context.Context, env *Env, seam clientSeam, repoFlag string, full bool) error {
	// The terminal check and the confirmation make a deletion a deliberate
	// act at a keyboard (ADR 0034): every ordinary non-interactive run is
	// refused before anything is read or written. A wrapper supplying a
	// pseudo-terminal and the `y` passes both; the harness's permission
	// prompt is the backstop for that.
	if full && !stdinIsTerminal(env) {
		return errors.New("--full deletes labels only after a person confirms it at a terminal, and standard input is not one: run it from a terminal, or run plain `sync`, which deletes nothing")
	}
	repo, err := backlogSyncRepo(env, repoFlag)
	if err != nil {
		return err
	}
	token, source, err := backlogToken(seam, repo, "write the labels of", "write its labels")
	if err != nil {
		return err
	}
	reader, err := githubapp.NewReadClient(token, repo, seam.options()...)
	if err != nil {
		return err
	}
	writer, err := githubapp.NewLabelClient(token, repo, seam.options()...)
	if err != nil {
		return err
	}
	if full {
		return syncLabelsFull(ctx, env, repo, source, reader, writer)
	}
	res, err := backlog.Sync(ctx, labelStore{reader: reader, writer: writer})
	return reportLabelsSync(env, repo, source, res, err, "")
}

// reportLabelsSync prints what a sync wrote and returns the error that makes
// the command exit non-zero when it failed. What was written is printed before
// any failure is reported, so a partly failed sync still says which labels it
// changed. after, when set, is appended to the error a failed write ends with.
func reportLabelsSync(env *Env, repo, source string, res backlog.SyncResult, err error, after string) error {
	for _, name := range res.Created {
		fmt.Fprintf(env.Stdout, "created %s\n", name)
	}
	for _, name := range res.Updated {
		fmt.Fprintf(env.Stdout, "updated %s\n", name)
	}
	if err == nil {
		return nil
	}
	if len(res.Failed) == 0 {
		return fmt.Errorf("sync the labels of %s with the token in %s%s: %w", repo, source, after, err)
	}
	// Each message is quoted as a whole: it carries what GitHub
	// answered, and nothing in it may start a line of its own.
	for _, failure := range res.Failed {
		fmt.Fprintf(env.Stderr, "failed %s: %q\n", failure.Name, failure.Err.Error())
	}
	return &exitCodeError{code: 1, err: fmt.Errorf("%d of %d canonical labels on %s were not written with the token in %s%s",
		len(res.Failed), len(backlog.Labels()), repo, source, after)}
}

// syncLabelsFull is `sync --full` once the terminal check has passed: it
// plans, prints the plan, asks, and on a yes syncs the canonical labels and
// then retires the retired ones.
//
// The plan is read once, up front, for the person to judge; Sync and Retire
// each read again when they write, so an item labelled between the plan and
// the answer is carried over too rather than stripped by the delete.
func syncLabelsFull(ctx context.Context, env *Env, repo, source string, reader *githubapp.ReadClient, writer *githubapp.LabelClient) error {
	store := retireStore{reader: reader, writer: writer}
	existing, err := store.ReadLabels(ctx)
	if err != nil {
		return fmt.Errorf("read the labels of %s with the token in %s: %w", repo, source, err)
	}
	changes := backlog.Diff(existing)
	plan, err := backlog.Plan(ctx, plannedLabels{labels: existing, store: store}, backlog.Retired())
	if err != nil {
		return fmt.Errorf("plan the retired labels of %s with the token in %s: %w", repo, source, err)
	}
	if len(changes) == 0 && len(plan) == 0 {
		fmt.Fprintf(env.Stdout, "nothing to change on %s\n", repo)
		return nil
	}
	printLabelsPlan(env, repo, changes, plan)
	if !confirmed(env) {
		return &exitCodeError{code: 1, err: fmt.Errorf("not confirmed: nothing was changed on %s", repo)}
	}

	res, err := backlog.Sync(ctx, labelStore{reader: reader, writer: writer})
	if err != nil {
		return reportLabelsSync(env, repo, source, res, err, "; no retired label was carried over or deleted")
	}
	if err := reportLabelsSync(env, repo, source, res, nil, ""); err != nil {
		return err
	}

	retired, err := backlog.Retire(ctx, store, backlog.Retired())
	// What was carried over and deleted is printed before any failure is
	// reported, so a partly failed run still says what it changed.
	for _, carried := range retired.CarriedOver {
		for _, number := range carried.Items {
			fmt.Fprintf(env.Stdout, "carried over #%d: added %s in place of %s\n", number, carried.ReplacedBy, carried.Label)
		}
	}
	for _, name := range retired.Deleted {
		fmt.Fprintf(env.Stdout, "deleted %s\n", name)
	}
	if err == nil {
		return nil
	}
	if len(retired.Failed) == 0 {
		return fmt.Errorf("retire the labels of %s with the token in %s: %w", repo, source, err)
	}
	// Each message is quoted as a whole, as a failed sync's is.
	for _, failure := range retired.Failed {
		if len(failure.Items) == 0 {
			fmt.Fprintf(env.Stderr, "left %s in place: %q\n", failure.Label, failure.Err.Error())
			continue
		}
		fmt.Fprintf(env.Stderr, "left %s in place: its replacement was not added to %s: %q\n", failure.Label, issueNumbers(failure.Items), failure.Err.Error())
	}
	return &exitCodeError{code: 1, err: fmt.Errorf("%d retired labels on %s were left in place with the token in %s",
		len(retired.Failed), repo, source)}
}

// printLabelsPlan writes every change a --full sync makes, in the order it
// makes them. A title is printed with %q: anybody who can open an issue
// writes one, and a newline in it would otherwise print a line of its own.
func printLabelsPlan(env *Env, repo string, changes []backlog.LabelChange, plan []backlog.Retirement) {
	fmt.Fprintf(env.Stdout, "agtk backlog labels sync --full will change %s:\n", repo)
	for _, change := range changes {
		switch {
		case change.Current == "":
			fmt.Fprintf(env.Stdout, "  create %s\n", change.Label.Name)
		case change.Current != change.Label.Name:
			fmt.Fprintf(env.Stdout, "  update %s (renaming %s)\n", change.Label.Name, change.Current)
		default:
			fmt.Fprintf(env.Stdout, "  update %s\n", change.Label.Name)
		}
	}
	for _, r := range plan {
		if r.ReplacedBy == nil {
			fmt.Fprintf(env.Stdout, "  delete %s, which is retired and replaced by nothing:\n", r.Name)
			printLabelledItems(env, r.Items, func(kind string, item backlog.LabelledItem) {
				fmt.Fprintf(env.Stdout, "    %s #%d %q loses %s with nothing in its place\n", kind, item.Number, item.Title, r.Name)
			})
		} else {
			fmt.Fprintf(env.Stdout, "  retire %s, replaced by %s:\n", r.Name, *r.ReplacedBy)
			printLabelledItems(env, r.Items, func(kind string, item backlog.LabelledItem) {
				fmt.Fprintf(env.Stdout, "    add %s to %s #%d %q\n", *r.ReplacedBy, kind, item.Number, item.Title)
			})
			fmt.Fprintf(env.Stdout, "    then delete %s\n", r.Name)
		}
		fmt.Fprintf(env.Stdout, "    closed issues and pull requests carrying %s lose it when it is deleted\n", r.Name)
		fmt.Fprintf(env.Stdout, "    a Factory that still applies %s by name fails once it is deleted\n", r.Name)
	}
}

// printLabelledItems calls line with the kind, issue or pull request, of each
// open item, and says so when there is none.
func printLabelledItems(env *Env, items []backlog.LabelledItem, line func(kind string, item backlog.LabelledItem)) {
	if len(items) == 0 {
		fmt.Fprintln(env.Stdout, "    no open issue or pull request carries it")
	}
	for _, item := range items {
		kind := "issue"
		if item.PullRequest {
			kind = "pull request"
		}
		line(kind, item)
	}
}

// confirmed asks on stdout and reads one line from stdin. Only `y` or `yes`,
// in any case, is a yes; an empty line, end of input and a failed read are
// all a no.
func confirmed(env *Env) bool {
	fmt.Fprint(env.Stdout, "Proceed? [y/N] ")
	line, err := bufio.NewReader(env.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// issueNumbers writes numbers as `#3, #5`.
func issueNumbers(numbers []int) string {
	out := make([]string, len(numbers))
	for i, n := range numbers {
		out[i] = "#" + strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}

// backlogSyncRepo is the repository --repo names, or, without it, the one the
// checkout's origin remote names.
func backlogSyncRepo(env *Env, repoFlag string) (string, error) {
	if repoFlag != "" {
		repo, err := parseBacklogRepo(repoFlag)
		if err != nil {
			return "", fmt.Errorf("--repo: %w", err)
		}
		return repo, nil
	}
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return "", fmt.Errorf("no --repo, and no checkout to read one from: %w", err)
	}
	slug, err := gitremote.RemoteSlug(root, gitremote.DefaultRemote)
	if err != nil {
		return "", fmt.Errorf("no --repo, and the checkout names no repository: %w", err)
	}
	repo, err := parseBacklogRepo(slug.String())
	if err != nil {
		return "", fmt.Errorf("the checkout's %s remote: %w", gitremote.DefaultRemote, err)
	}
	return repo, nil
}

// labelStore is the backlog.LabelStore one repository's labels are synced
// through: read with a token's ReadClient and written with the same token's
// LabelClient, so the read client stays unable to write.
type labelStore struct {
	reader *githubapp.ReadClient
	writer *githubapp.LabelClient
}

func (s labelStore) ReadLabels(ctx context.Context) ([]backlog.Label, error) {
	return readRepoLabels(ctx, s.reader)
}

// readRepoLabels reads every label the repository defines, as backlog spells
// a label.
func readRepoLabels(ctx context.Context, reader *githubapp.ReadClient) ([]backlog.Label, error) {
	read, err := reader.ReadLabels(ctx)
	if err != nil {
		return nil, err
	}
	labels := make([]backlog.Label, len(read))
	for i, label := range read {
		labels[i] = backlog.Label{Name: label.Name, Color: label.Color, Description: label.Description}
	}
	return labels, nil
}

// CreateLabel creates label, and wraps GitHub's already_exists refusal in
// backlog.ErrLabelExists so Sync retries it as an update. Every other 422 is
// a failure of its own and passes through as one.
func (s labelStore) CreateLabel(ctx context.Context, label backlog.Label) error {
	err := s.writer.CreateLabel(ctx, githubapp.Label{Name: label.Name, Color: label.Color, Description: label.Description})
	var ghErr *githubapp.Error
	if errors.As(err, &ghErr) && ghErr.StatusCode == http.StatusUnprocessableEntity && strings.Contains(ghErr.Message, "already_exists") {
		return fmt.Errorf("%w: %w", backlog.ErrLabelExists, err)
	}
	return err
}

func (s labelStore) UpdateLabel(ctx context.Context, current string, label backlog.Label) error {
	return s.writer.UpdateLabel(ctx, current, githubapp.Label{Name: label.Name, Color: label.Color, Description: label.Description})
}

// retireStore is the backlog.RetireStore a --full sync retires labels
// through: read with a token's ReadClient and written with the same token's
// LabelClient. It is a type of its own so labelStore, which plain sync writes
// through, has no path to a delete.
type retireStore struct {
	reader *githubapp.ReadClient
	writer *githubapp.LabelClient
}

func (s retireStore) ReadLabels(ctx context.Context) ([]backlog.Label, error) {
	return readRepoLabels(ctx, s.reader)
}

func (s retireStore) ReadLabelledItems(ctx context.Context, label string) ([]backlog.LabelledItem, error) {
	issues, err := s.reader.ReadLabelledIssues(ctx, label)
	if err != nil {
		return nil, err
	}
	items := make([]backlog.LabelledItem, len(issues))
	for i, issue := range issues {
		items[i] = backlog.LabelledItem{Number: issue.Number, Title: issue.Title, PullRequest: issue.PullRequest}
	}
	return items, nil
}

func (s retireStore) AddLabel(ctx context.Context, number int, label string) error {
	return s.writer.AddLabelToIssue(ctx, number, label)
}

// DeleteLabel deletes the label named name, and wraps GitHub's 404 in
// backlog.ErrLabelNotFound so Retire counts a label already gone as deleted.
func (s retireStore) DeleteLabel(ctx context.Context, name string) error {
	err := s.writer.DeleteLabel(ctx, name)
	var ghErr *githubapp.Error
	if errors.As(err, &ghErr) && ghErr.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %w", backlog.ErrLabelNotFound, err)
	}
	return err
}

// plannedLabels is the backlog.RetireReader a --full sync plans with: the
// labels already read for the canonical diff, so the plan and the diff the
// person confirms describe the same read, and the store's item reads.
type plannedLabels struct {
	labels []backlog.Label
	store  retireStore
}

func (p plannedLabels) ReadLabels(context.Context) ([]backlog.Label, error) {
	return p.labels, nil
}

func (p plannedLabels) ReadLabelledItems(ctx context.Context, label string) ([]backlog.LabelledItem, error) {
	return p.store.ReadLabelledItems(ctx, label)
}
