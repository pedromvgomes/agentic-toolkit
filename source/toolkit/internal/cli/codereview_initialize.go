package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// initializeFlags name the registration a machine is being given.
type initializeFlags struct {
	appID  int64
	key    string
	stdin  bool
	dryRun bool
}

const (
	codeReviewRegisterSummary = "Register this machine's GitHub App, so reviews can be posted"
	codeReviewRegisterLong    = "Stores the GitHub App's id and private key under agtk's config directory, so\n" +
		"`code-review run --pr` can post as the App.\n" +
		"\n" +
		"Once per machine, not once per repository: adding a repository is an App\n" +
		"installation rather than a secret ceremony. The key never leaves this\n" +
		"machine and nothing in a repository holds a credential, so a fork, a clone\n" +
		"or a leaked secret scan has nothing to find.\n" +
		"\n" +
		"The key file is written readable by its owner alone, and a key that any\n" +
		"other account can read is refused rather than used."

	codeReviewRegisterAppIDUsage = "the GitHub App's numeric id, from its settings page"
	codeReviewRegisterKeyUsage   = "path to the App's private key, as downloaded from its settings page"
	codeReviewRegisterStdinUsage = "read the private key from standard input instead of a file"
	codeReviewRegisterDryRun     = "report where the registration would be written and write nothing"

	// codeReviewRegisterAlias is the word scripts already hold for register.
	codeReviewRegisterAlias = "initialize"
)

// newCodeReviewInitializeSpec is `code-review register`, which `initialize`
// also selects. The alias is one more word for the one command rather than a
// second command, and help does not list it.
//
// `init` writes a repo's review manifest, and `init` beside `initialize` is
// two near-identical words for unrelated jobs, one of which stores a private
// key, with the shorter a strict prefix of the longer, so a typo would run
// the other. `register` is the name the command goes by.
func newCodeReviewInitializeSpec() *spec.Command {
	appID := spec.Int64Flag("app-id", codeReviewRegisterAppIDUsage)
	key := spec.StringFlag("key-file", codeReviewRegisterKeyUsage, spec.Complete(spec.CompleteFiles()))
	stdin := spec.BoolFlag("key-stdin", codeReviewRegisterStdinUsage)
	dryRun := spec.BoolFlag("dry-run", codeReviewRegisterDryRun)
	return &spec.Command{
		Name:        "register",
		Aliases:     []string{codeReviewRegisterAlias},
		Summary:     codeReviewRegisterSummary,
		Description: codeReviewRegisterLong,
		Flags:       []spec.Flag{appID, key, stdin, dryRun},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codeReviewInitialize(invocationEnv(inv), initializeFlags{
				appID: appID.Get(inv), key: key.Get(inv), stdin: stdin.Get(inv), dryRun: dryRun.Get(inv),
			})
		},
	}
}

func newCodeReviewInitializeCmd(env *Env) *cobra.Command {
	var flags initializeFlags

	cmd := &cobra.Command{
		Use: "register",
		// `initialize` is an alias rather than a second command so there is
		// one implementation, and it is not listed in help so the vocabulary
		// a reader learns is the current one.
		Aliases: []string{codeReviewRegisterAlias},
		Short:   codeReviewRegisterSummary,
		Long:    codeReviewRegisterLong,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.CalledAs() == codeReviewRegisterAlias {
				fmt.Fprintln(env.Stderr, "note: this command is `code-review register`; `initialize` still works and names the same thing.")
			}
			return codeReviewInitialize(env, flags)
		},
	}
	cmd.Flags().Int64Var(&flags.appID, "app-id", 0, codeReviewRegisterAppIDUsage)
	cmd.Flags().StringVar(&flags.key, "key-file", "", codeReviewRegisterKeyUsage)
	cmd.Flags().BoolVar(&flags.stdin, "key-stdin", false, codeReviewRegisterStdinUsage)
	cmd.Flags().BoolVar(&flags.dryRun, "dry-run", false, codeReviewRegisterDryRun)
	return cmd
}

func codeReviewInitialize(env *Env, flags initializeFlags) error {
	dir, err := githubapp.Dir()
	if err != nil {
		return err
	}
	if flags.appID == 0 {
		return errors.New("name the App with --app-id; its numeric id is on the App's settings page")
	}
	if flags.key == "" && !flags.stdin {
		return errors.New("name the App's private key with --key-file, or pass it on standard input with --key-stdin")
	}
	if flags.key != "" && flags.stdin {
		return errors.New("--key-file and --key-stdin both name where the private key comes from; pass one")
	}

	if flags.dryRun {
		fmt.Fprintf(env.Stdout, "app id:  %d\n", flags.appID)
		fmt.Fprintf(env.Stdout, "key:     %s\n", filepath.Join(dir, githubapp.KeyFile))
		fmt.Fprintf(env.Stdout, "id file: %s\n", filepath.Join(dir, githubapp.AppFile))
		fmt.Fprintln(env.Stdout, "\nNothing was written.")
		return nil
	}

	pemBytes, err := readKey(env, flags)
	if err != nil {
		return err
	}
	if err := githubapp.Initialize(dir, flags.appID, pemBytes); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "Registered GitHub App %d. Its private key is at %s, readable by you alone.\n",
		flags.appID, filepath.Join(dir, githubapp.KeyFile))
	fmt.Fprintln(env.Stdout, "Install the App on each repository you want reviewed; nothing further is stored there.")
	return nil
}

// readKey reads the private key from wherever the operator put it.
//
// Standard input exists so a key can arrive from a password manager without
// being written to disk first. A key that passes through a temporary file is a
// key that outlives the command that used it.
func readKey(env *Env, flags initializeFlags) ([]byte, error) {
	if flags.stdin {
		body, err := io.ReadAll(io.LimitReader(env.Stdin, maxKeyBytes))
		if err != nil {
			return nil, fmt.Errorf("read the private key from standard input: %w", err)
		}
		return body, nil
	}
	body, err := os.ReadFile(flags.key) // #nosec G304 -- the operator named this file on their own command line
	if err != nil {
		return nil, fmt.Errorf("read the private key: %w", err)
	}
	return body, nil
}

// maxKeyBytes bounds what is read from standard input. An RSA private key is a
// few kilobytes; anything past this was not one.
const maxKeyBytes = 64 << 10
