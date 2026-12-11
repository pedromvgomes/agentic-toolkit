package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

const (
	usageAccountSummary = "Inspect the account each harness root is stamped with"
	usageAccountListSum = "List the configured roots and the account each resolves to"
	usageAccountListLng = "Prints each root in usage.accounts: whether it exists, whether it holds\n" +
		"transcripts, and the account its rows are stamped with. Prints the\n" +
		"process's own root too, with where its account comes from: the\n" +
		"environment, the map, or none. A row keeps the account it was first\n" +
		"staged with, so a wrongly configured map is worth seeing before a flush."
	usageAccountJSONUsage = "print the roots as JSON"
)

// Where an account comes from.
const (
	accountFromEnvironment = "environment"
	accountFromMap         = "map"
	accountFromNone        = "none"
)

// usageAccountJSON is an account as `usage account list` prints it. An unnamed
// field is null.
type usageAccountJSON struct {
	AccountUUID      *string `json:"account_uuid"`
	OrganizationUUID *string `json:"organization_uuid"`
	UserEmail        *string `json:"user_email"`
}

// usageRootJSON is one root and the account it resolves to.
type usageRootJSON struct {
	Root           string           `json:"root"`
	Exists         bool             `json:"exists"`
	HasTranscripts bool             `json:"has_transcripts"`
	Source         string           `json:"source"`
	Account        usageAccountJSON `json:"account"`
}

// usageAccountListJSON is the output of `usage account list --json`. Own is
// null when the process's own root cannot be determined.
type usageAccountListJSON struct {
	Version int             `json:"version"`
	Own     *usageRootJSON  `json:"own"`
	Roots   []usageRootJSON `json:"roots"`
}

func newUsageAccountSpec() *spec.Command {
	return &spec.Command{
		Name:     "account",
		Summary:  usageAccountSummary,
		Commands: []*spec.Command{newUsageAccountListSpec()},
	}
}

func newUsageAccountListSpec() *spec.Command {
	asJSON := spec.BoolFlag("json", usageAccountJSONUsage)
	return &spec.Command{
		Name:        "list",
		Summary:     usageAccountListSum,
		Description: usageAccountListLng,
		Flags:       []spec.Flag{asJSON},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			res, ok := vcli.ConfigFrom[config.Config](ctx)
			if !ok {
				return errors.New("the configuration was not loaded")
			}
			list, err := usageAccountList(res.Value().Usage, inv.Env.LookupEnv, homeOf(inv.Env))
			if err != nil {
				return spec.Coded(1, err)
			}
			env := invocationEnv(inv)
			if asJSON.Get(inv) {
				return writeJSON(env, list)
			}
			writeUsageAccountList(env, list)
			return nil
		},
	}
}

// usageAccountList resolves each configured root, and the process's own, the
// way a flush stamps a row.
func usageAccountList(cfg config.Usage, lookup usage.LookupEnv, home func() (string, error)) (usageAccountListJSON, error) {
	if err := cfg.CheckRoots(home); err != nil {
		return usageAccountListJSON{}, err
	}
	accounts := usage.AccountMap{}
	var roots []string
	for _, a := range cfg.Accounts {
		root, err := a.ExpandedRoot(home)
		if err != nil {
			return usageAccountListJSON{}, fmt.Errorf("usage.accounts: root %q: %w", a.Root, err)
		}
		root = filepath.Clean(root)
		accounts[root] = usage.NewAccount(a.AccountUUID, a.OrganizationUUID, a.UserEmail)
		roots = append(roots, root)
	}
	out := usageAccountListJSON{Version: jsonVersion, Roots: []usageRootJSON{}}
	for _, root := range roots {
		out.Roots = append(out.Roots, describeUsageRoot(root, accounts, lookup))
	}
	if own, ok := usage.OwnRoot(lookup); ok {
		d := describeUsageRoot(own, accounts, lookup)
		out.Own = &d
	}
	return out, nil
}

func describeUsageRoot(root string, accounts usage.AccountMap, lookup usage.LookupEnv) usageRootJSON {
	acct := usage.ResolveAccount(filepath.Join(usage.TranscriptsDir(root), "x.jsonl"), accounts, lookup)
	d := usageRootJSON{
		Root:    root,
		Source:  accountFromNone,
		Account: usageAccountJSON(acct),
	}
	if info, err := os.Stat(root); err == nil && info.IsDir() {
		d.Exists = true
		d.HasTranscripts = holdsTranscripts(usage.TranscriptsDir(root))
	}
	// An entry that sets only harness and root resolves to the zero Account, so
	// the map is asked whether the root has an entry rather than inferring it.
	if _, inMap := accounts[root]; !inMap && acct == (usage.Account{}) {
		return d
	}
	if own, ok := usage.OwnRoot(lookup); ok && own == root {
		if env := (usage.ResolveIdentity(context.Background(), "", lookup)); env.AccountUUID != nil || env.OrganizationUUID != nil || env.UserEmail != nil {
			d.Source = accountFromEnvironment
			return d
		}
	}
	d.Source = accountFromMap
	return d
}

// holdsTranscripts reports whether dir holds a .jsonl file at any depth.
func holdsTranscripts(dir string) bool {
	// WalkDir does not follow a symlink passed as its starting point, so a
	// projects directory that is itself a link is resolved first.
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	found := false
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !e.IsDir() && strings.HasSuffix(p, ".jsonl") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func writeUsageAccountList(env *Env, l usageAccountListJSON) {
	if l.Own != nil {
		fmt.Fprintln(env.Stdout, "own root:")
		writeUsageRoot(env, *l.Own)
	}
	if len(l.Roots) == 0 {
		fmt.Fprintln(env.Stdout, "no roots configured in usage.accounts")
		return
	}
	fmt.Fprintln(env.Stdout, "configured roots:")
	for _, r := range l.Roots {
		writeUsageRoot(env, r)
	}
}

func writeUsageRoot(env *Env, r usageRootJSON) {
	state := "missing"
	switch {
	case r.Exists && r.HasTranscripts:
		state = "has transcripts"
	case r.Exists:
		state = "no transcripts"
	}
	fmt.Fprintf(env.Stdout, "  %s (%s)\n    account: %s (from %s)\n",
		r.Root, state, describeUsageAccount(r.Account), r.Source)
}

func describeUsageAccount(a usageAccountJSON) string {
	var parts []string
	for _, v := range []*string{a.UserEmail, a.AccountUUID, a.OrganizationUUID} {
		if v != nil {
			parts = append(parts, *v)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}
