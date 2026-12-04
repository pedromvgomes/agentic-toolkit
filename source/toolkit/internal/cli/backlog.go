package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

func newBacklogCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backlog",
		Short: "Read a repository's backlog items from its GitHub issues, and sync its agtk: labels",
		Long: "Reads backlog items: the open GitHub issues carrying an agtk: label.\n" +
			"\n" +
			"Every subcommand only reads, except `labels sync`, which writes the\n" +
			"repository's agtk:* labels (ADR 0034). Nothing here posts, comments on,\n" +
			"labels or edits an issue.",
		// Without a RunE, cobra takes an unknown subcommand as an argument,
		// prints help and exits 0, so a factory naming a subcommand this
		// binary lacks would read as having succeeded.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	seam := clientSeam{}
	cmd.AddCommand(newBacklogListCmd(env, seam), newBacklogVerifyCmd(env, seam), newBacklogLabelsCmd(env, seam))
	return cmd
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

func newBacklogListCmd(env *Env, seam clientSeam) *cobra.Command {
	var (
		repoFlag string
		jsonOut  bool
	)
	cmd := &cobra.Command{
		Use:   "list --repo owner/repo",
		Short: "List the open backlog items of a repository, with their states, predecessors and Feature",
		Long: "Lists every open issue carrying an agtk: label, in issue-number order.\n" +
			"\n" +
			"An item is shown in each state label it carries and in no other, so an\n" +
			"item is queued here only when it carries agtk:queued. Listing says nothing\n" +
			"about whether an item is trusted: that is `agtk backlog verify`, which\n" +
			"this command never runs.\n" +
			"\n" +
			"Titles are printed quoted, since anybody who can open an issue writes\n" +
			"them. With --json, stdout is a JSON array of items.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			repo, err := parseBacklogRepo(repoFlag)
			if err != nil {
				return fmt.Errorf("--repo: %w", err)
			}
			reader, variable, err := backlogReader(seam, repo)
			if err != nil {
				return err
			}
			items, err := backlog.List(cmd.Context(), reader, repo)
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
		},
	}
	cmd.Flags().StringVar(&repoFlag, "repo", "", "the repository to read, as owner/repo")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit a JSON array of items")
	_ = cmd.MarkFlagRequired("repo")
	return cmd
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

func newBacklogVerifyCmd(env *Env, seam clientSeam) *cobra.Command {
	var (
		trustedApp string
		jsonOut    bool
	)
	cmd := &cobra.Command{
		Use:   "verify owner/repo#N",
		Short: "Decide whether a backlog item may be acted on, and print its body and SHA-256 when it may",
		Long: "Reads GitHub's record of a backlog item and answers whether it is trusted\n" +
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
			"\"not-trusted\" or \"could-not-determine\".",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			repo, number, err := parseBacklogItem(args[0])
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
			verified, refusal := backlog.Verify(cmd.Context(), reader, repo, number, trustedApp)
			if refusal != nil {
				return refuseBacklogItem(env, repo, number, refusal, jsonOut)
			}
			if jsonOut {
				return writeJSON(env, backlogVerifiedJSON{Repo: repo, Number: number, SHA256: verified.SHA256, Body: verified.Body})
			}
			// The body is the payload, consumed byte for byte and compared
			// against the hash, so it is written raw and nothing follows it.
			if _, err := fmt.Fprintf(env.Stdout, "sha256 %s\n", verified.SHA256); err != nil {
				return err
			}
			_, err = io.WriteString(env.Stdout, verified.Body)
			return err
		},
	}
	cmd.Flags().StringVar(&trustedApp, "trusted-app", "", "the slug of the App whose agtk:queued label is trusted; without it, only accounts with write access are")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the answer, trusted or refused, as JSON on stdout")
	return cmd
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

func newBacklogLabelsCmd(env *Env, seam clientSeam) *cobra.Command {
	var jsonOut, retired bool
	cmd := &cobra.Command{
		Use:   "labels",
		Short: "Print the canonical backlog label set: name, colour and description",
		Long: "Prints the agtk: labels a backlog uses, in order, each with its colour as\n" +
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
			"{\"name\",\"replaced_by\"}, `[]` when there are none.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit a JSON array of labels")
	cmd.Flags().BoolVar(&retired, "retired", false, "print the retired labels instead of the canonical set")
	cmd.AddCommand(newBacklogLabelsSyncCmd(env, seam))
	return cmd
}

func newBacklogLabelsSyncCmd(env *Env, seam clientSeam) *cobra.Command {
	var repoFlag string
	cmd := &cobra.Command{
		Use:   "sync [--repo owner/repo]",
		Short: "Create or update the repository's canonical agtk: labels",
		Long: "Reads the repository's labels once and creates or updates every canonical\n" +
			"agtk: label that is missing or differs in colour or description (ADR 0034).\n" +
			"It deletes no label and edits no issue, and every label outside the\n" +
			"canonical set is left as it is.\n" +
			"\n" +
			"It writes with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
			"for github.com (`gh auth token`), and never as an App registration.\n" +
			"Without --repo, it syncs the repository the checkout's origin names.\n" +
			"\n" +
			"Nothing is printed when the labels already match. Each label written is\n" +
			"one line on stdout, `created <name>` or `updated <name>`. It goes on past\n" +
			"a label it fails to write; each such label is one line on stderr naming\n" +
			"it and what GitHub answered, and the command exits non-zero. A failed\n" +
			"read writes nothing and exits non-zero.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			res, err := backlog.Sync(cmd.Context(), labelStore{reader: reader, writer: writer})
			// What was written is printed before any failure is reported, so a
			// partly failed sync still says which labels it changed.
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
				return fmt.Errorf("sync the labels of %s with the token in %s: %w", repo, source, err)
			}
			// Each message is quoted as a whole: it carries what GitHub
			// answered, and nothing in it may start a line of its own.
			for _, failure := range res.Failed {
				fmt.Fprintf(env.Stderr, "failed %s: %q\n", failure.Name, failure.Err.Error())
			}
			return &exitCodeError{code: 1, err: fmt.Errorf("%d of %d canonical labels on %s were not written with the token in %s",
				len(res.Failed), len(backlog.Labels()), repo, source)}
		},
	}
	cmd.Flags().StringVar(&repoFlag, "repo", "", "the repository to sync, as owner/repo; defaults to the one the checkout's origin names")
	return cmd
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
	read, err := s.reader.ReadLabels(ctx)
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
