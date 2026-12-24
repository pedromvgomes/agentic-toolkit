package cli

import (
	"context"
	"fmt"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

const (
	prThreadsSummary = "List a pull request's review threads and who wrote each comment, never the text"
	prThreadsLong    = "Lists every review thread on a pull request: its file, whether it is\n" +
		"resolved or outdated, and each comment's id, author and link, the root\n" +
		"first. No comment's text is printed, so a caller can settle whose\n" +
		"comments it may read before it reads any.\n" +
		"\n" +
		"Authors are read over REST, which spells a bot's login with its [bot]\n" +
		"suffix. An empty author is a deleted account, or a comment GitHub lists on\n" +
		"no thread to this token, and vouches for nobody. Where the network\n" +
		"refuses GraphQL, the threads are read over the route that network offers\n" +
		"instead. A list that does not account for every review comment is an\n" +
		"error, never a short answer.\n" +
		"\n" +
		"It only reads, with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's\n" +
		"login for github.com. Every string GitHub supplied is printed quoted.\n" +
		"With --json, stdout is an array of {\"path\",\"line\",\"resolved\",\n" +
		"\"outdated\",\"comments\":[{\"id\",\"author\",\"url\"}]}, where line is 0 when\n" +
		"GitHub names none."
	prThreadsJSONUsage = "emit the threads as a JSON array on stdout"
)

type prThreadJSON struct {
	Path     string            `json:"path"`
	Line     int               `json:"line"`
	Resolved bool              `json:"resolved"`
	Outdated bool              `json:"outdated"`
	Comments []prThreadComment `json:"comments"`
}

type prThreadComment struct {
	ID     int64  `json:"id"`
	Author string `json:"author"`
	URL    string `json:"url"`
}

func newPRThreadsSpec(seam clientSeam) *spec.Command {
	jsonOut := spec.BoolFlag("json", prThreadsJSONUsage)
	return &spec.Command{
		Name:        "threads",
		Summary:     prThreadsSummary,
		Description: synopsis("agtk pr threads owner/repo#N", prThreadsLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runPRThreads(ctx, invocationEnv(inv), seam, inv.Args[0], jsonOut.Get(inv))
		},
	}
}

func runPRThreads(ctx context.Context, env *Env, seam clientSeam, ref string, jsonOut bool) error {
	repo, number, err := parsePullRequestRef(ref)
	if err != nil {
		return err
	}
	token, source, err := backlogToken(seam, repo, "read the threads of", "read its pull requests")
	if err != nil {
		return err
	}
	reader, err := githubapp.NewReadClient(token, repo, seam.options()...)
	if err != nil {
		return err
	}
	threads, err := reader.ReadThreadComments(ctx, number)
	if err != nil {
		return fmt.Errorf("read the threads of %s#%d with the token in %s: %w", repo, number, source, err)
	}
	if jsonOut {
		out := make([]prThreadJSON, 0, len(threads))
		for _, t := range threads {
			thread := prThreadJSON{Path: t.Path, Line: t.Line, Resolved: t.Resolved, Outdated: t.Outdated, Comments: []prThreadComment{}}
			for _, c := range t.Comments {
				thread.Comments = append(thread.Comments, prThreadComment(c))
			}
			out = append(out, thread)
		}
		return writeJSON(env, out)
	}
	for _, t := range threads {
		state := "unresolved"
		if t.Resolved {
			state = "resolved"
		}
		if t.Outdated {
			state += ", outdated"
		}
		fmt.Fprintf(env.Stdout, "%q line %d: %s\n", t.Path, t.Line, state)
		for _, c := range t.Comments {
			fmt.Fprintf(env.Stdout, "  %d by %q %q\n", c.ID, c.Author, c.URL)
		}
	}
	return nil
}
