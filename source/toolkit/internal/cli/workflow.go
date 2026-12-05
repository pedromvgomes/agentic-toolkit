package cli

import (
	"context"
	_ "embed"
	"fmt"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// workflowShowSchema is the JSON Schema (draft 2020-12) of `workflow show
// --json`. It is embedded verbatim so `workflow schema` prints the same bytes
// on every run.
//
//go:embed workflow_show.schema.json
var workflowShowSchema string

const (
	workflowLong = "Reads Workflow Definitions. A Workflow Definition renders nothing: it is\n" +
		"read from the repository by whatever executes it, so these commands only\n" +
		"resolve and print, and write nothing to disk."
	workflowShowLong = "Reads " + ConfigFileName + " and " + LockFileName + ", resolves the plan the way\n" +
		"`agtk render` does (stack layering, dedupe, lockfile pins), and prints\n" +
		"the winning Workflow Definition's YAML source byte for byte.\n" +
		"\n" +
		"--json prints an object with version, id, name, source (the raw YAML) and\n" +
		"definition (the same document as generic JSON); `agtk workflow schema`\n" +
		"prints its JSON Schema."
	workflowShowSummary   = "Print the Workflow Definition that wins for an id"
	workflowSchemaSummary = "Print the JSON Schema of `workflow show --json`"
)

func newWorkflowSpec() *spec.Command {
	manifest := NewManifestFlags()
	cache := spec.StringFlag("cache", cacheFlagUsage)
	jsonOut := spec.BoolFlag("json", jsonFlagUsage)
	return &spec.Command{
		Name:        "workflow",
		Summary:     "Read the Workflow Definitions a repository resolves to",
		Description: workflowLong,
		Flags:       manifest.Flags(),
		Commands: []*spec.Command{
			{
				Name:        "show",
				Summary:     workflowShowSummary,
				Description: workflowShowLong,
				Args:        spec.ExactArgs(1),
				Flags:       []spec.Flag{cache, jsonOut},
				FlagGroups:  []spec.FlagGroup{manifest.Group()},
				Run: func(_ context.Context, inv *spec.Invocation) error {
					env, err := manifest.Env(inv)
					if err != nil {
						return err
					}
					return runWorkflowShow(env, cache.Get(inv), inv.Args[0], jsonOut.Get(inv))
				},
			},
			{
				Name:       "schema",
				Summary:    workflowSchemaSummary,
				FlagGroups: []spec.FlagGroup{manifest.Group()},
				Run: func(_ context.Context, inv *spec.Invocation) error {
					env, err := manifest.Env(inv)
					if err != nil {
						return err
					}
					return runWorkflowSchema(env)
				},
			},
		},
	}
}

func runWorkflowSchema(env *Env) error {
	_, err := fmt.Fprint(env.Stdout, workflowShowSchema)
	return err
}

func newWorkflowCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workflow",
		Short: "Read the Workflow Definitions a repository resolves to",
		Long:  workflowLong,
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newWorkflowShowCmd(env), newWorkflowSchemaCmd(env))
	return cmd
}

func newWorkflowShowCmd(env *Env) *cobra.Command {
	var (
		cacheRoot string
		jsonOut   bool
	)
	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: workflowShowSummary,
		Long:  workflowShowLong,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runWorkflowShow(env, cacheRoot, args[0], jsonOut)
		},
	}
	cmd.Flags().StringVar(&cacheRoot, "cache", "", cacheFlagUsage)
	cmd.Flags().BoolVar(&jsonOut, "json", false, jsonFlagUsage)
	return cmd
}

func newWorkflowSchemaCmd(env *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "schema",
		Short: workflowSchemaSummary,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runWorkflowSchema(env)
		},
	}
}

// workflowShowJSON is the `workflow show --json` shape. Definition is the
// source document decoded to generic JSON: hatua's Definition type carries no
// json tags, so marshalling it would not reproduce the file's field names.
type workflowShowJSON struct {
	Version    int            `json:"version"`
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Source     string         `json:"source"`
	Definition map[string]any `json:"definition"`
}

func runWorkflowShow(env *Env, cacheRoot, id string, jsonOut bool) error {
	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	lock, err := loadLockfile(env)
	if err != nil {
		return err
	}
	cache, err := buildCache(cacheRoot)
	if err != nil {
		return err
	}
	plan, err := target.resolve(sourcestore.NewFrozenProvider(cache, lock))
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	w, err := winningWorkflow(plan, id)
	if err != nil {
		return err
	}
	if !jsonOut {
		_, err := env.Stdout.Write(w.Source)
		return err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(w.Source, &doc); err != nil {
		return fmt.Errorf("workflow %q: convert source to JSON: %w", id, err)
	}
	return writeJSON(env, workflowShowJSON{
		Version:    jsonVersion,
		ID:         w.ID,
		Name:       w.Title,
		Source:     string(w.Source),
		Definition: doc,
	})
}

// winningWorkflow finds the Workflow Definition the plan resolved for id.
// The plan holds one definition per (category, name), so the one found is the
// one layering left standing.
func winningWorkflow(plan *resolver.Plan, id string) (*definitions.Workflow, error) {
	var ids []string
	for _, d := range plan.Definitions {
		if d.Category != definitions.CategoryWorkflow {
			continue
		}
		w, ok := d.Definition.(*definitions.Workflow)
		if !ok {
			continue
		}
		if d.Name == id {
			return w, nil
		}
		ids = append(ids, d.Name)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil, fmt.Errorf("no workflow %q: the resolved plan has no Workflow Definitions", id)
	}
	return nil, fmt.Errorf("no workflow %q; available: %s", id, strings.Join(ids, ", "))
}
