package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"
)

const (
	initLong = "Write a starter " + ConfigFileName + " to the working directory.\n\n" +
		"Refuses to overwrite an existing file unless --force is given. The\n" +
		"--stacks flag seeds the first entry in the stacks list; if omitted, the\n" +
		"scaffold is written with a placeholder the user must edit before\n" +
		"running `agtk lock` or `agtk sync`."
	initStacksUsage = "stack URL to seed in the scaffold's stacks list (e.g. github.com/owner/repo.git/stacks/default.yaml@main)"
	initForceUsage  = "overwrite an existing " + ConfigFileName
)

func newInitSpec() *spec.Command {
	manifest := NewManifestFlags()
	stacks := spec.StringFlag("stacks", initStacksUsage)
	force := spec.BoolFlag("force", initForceUsage, spec.Shorthand("f"))
	return &spec.Command{
		Name:        "init",
		Summary:     "Write a starter " + ConfigFileName + " to the working directory",
		Description: initLong,
		Flags:       append(manifest.Flags(), stacks, force),
		FlagGroups:  []spec.FlagGroup{manifest.Group()},
		Run: func(_ context.Context, inv *spec.Invocation) error {
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			return runInit(env, stacks.Get(inv), force.Get(inv))
		},
	}
}

func newInitCmd(env *Env) *cobra.Command {
	var (
		stackURL string
		force    bool
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starter " + ConfigFileName + " to the working directory",
		Long:  initLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInit(env, stackURL, force)
		},
	}
	cmd.Flags().StringVar(&stackURL, "stacks", "", initStacksUsage)
	cmd.Flags().BoolVarP(&force, "force", "f", false, initForceUsage)
	return cmd
}

func runInit(env *Env, stackURL string, force bool) error {
	if env.SourceDir != "" {
		return fmt.Errorf("init does not support --source; it writes a new %s in the working directory", ConfigFileName)
	}
	path := configFilePath(env)
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s already exists; pass --force to overwrite", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", path, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- 0755: the directory for agentic.yaml in the user's repo
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	body := scaffold(stackURL)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil { // #nosec G306 -- 0644: agentic.yaml in the user's repo, meant to be committed
		return fmt.Errorf("write %s: %w", path, err)
	}
	fmt.Fprintln(env.Stdout, "wrote", path)
	return nil
}

// scaffold returns the YAML body for a fresh entry manifest. When stackURL
// is empty, the file carries a TODO placeholder line and a comment
// instructing the user to edit it.
func scaffold(stackURL string) string {
	var b strings.Builder
	b.WriteString("# .agentic-toolkit.yaml — entry manifest for this repo.\n")
	b.WriteString("# Run `agtk sync` to fetch and render in one step, or\n")
	b.WriteString("# `agtk lock && agtk render` for the two-pass workflow.\n\n")
	if stackURL == "" {
		b.WriteString("# TODO: replace the stacks entry below with a real stack URL\n")
		b.WriteString("#       (e.g. github.com/your-org/agentic-toolkit.git/stacks/default.yaml@main),\n")
		b.WriteString("#       then run `agtk lock`.\n\n")
		b.WriteString("stacks:\n")
		b.WriteString("  - TODO/replace-with-stack-url.git/stacks/default.yaml@main\n")
	} else {
		b.WriteString("stacks:\n")
		b.WriteString("  - " + stackURL + "\n")
	}
	b.WriteString("\n")
	b.WriteString("# Local definitions are scanned by convention from root/<category>/\n")
	b.WriteString("# (root defaults to \"agentic\"); see the SCHEMA docs for the layout.\n")
	return b.String()
}
