package tests

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

// env is an environment lookup over a fixed map, so no test reads or writes
// the process environment.
func env(vars map[string]string) usage.LookupEnv {
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}

// checkout is a git repository in a fresh directory whose base name is name,
// with origin set to url when url is non-empty.
func checkout(t *testing.T, name, url string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	run(t, "", "init", "-b", "main", dir)
	if url != "" {
		run(t, dir, "remote", "add", "origin", url)
	}
	return dir
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// wantPtr fails unless got is nil when want is nil, and points at *want
// otherwise. A pointer to an empty string is never an absent value.
func wantPtr(t *testing.T, field string, got, want *string) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("%s = %q, want nil", field, *got)
	case want != nil && got == nil:
		t.Errorf("%s = nil, want %q", field, *want)
	case want != nil && *got != *want:
		t.Errorf("%s = %q, want %q", field, *got, *want)
	}
}

func ptr(s string) *string { return &s }

const slug = "pedromvgomes/agentic-toolkit"

func TestTheProjectIsTheVariableTrimmedWhenItHoldsAnything(t *testing.T) {
	dir := checkout(t, "work", "https://github.com/"+slug)
	for _, tc := range []struct {
		name  string
		vars  map[string]string
		want  string
		repoW string
	}{
		{"set", map[string]string{"AGTK_PROJECT": "billing"}, "billing", slug},
		{"padded", map[string]string{"AGTK_PROJECT": "  billing\t\n"}, "billing", slug},
		{"unset", map[string]string{}, slug, slug},
		{"empty", map[string]string{"AGTK_PROJECT": ""}, slug, slug},
		{"whitespace", map[string]string{"AGTK_PROJECT": " \t\n"}, slug, slug},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := usage.ResolveIdentity(context.Background(), dir, env(tc.vars))
			wantPtr(t, "Project", id.Project, ptr(tc.want))
			wantPtr(t, "Repo", id.Repo, ptr(tc.repoW))
		})
	}
}

func TestTheVariableNamesTheProjectWithoutARepoOrADirectory(t *testing.T) {
	id := usage.ResolveIdentity(context.Background(), "", env(map[string]string{"AGTK_PROJECT": "billing"}))
	wantPtr(t, "Project", id.Project, ptr("billing"))
	wantPtr(t, "Repo", id.Repo, nil)
}

func TestTheRepoIsTheOriginRemotesOwnerAndName(t *testing.T) {
	for _, url := range []string{
		"git@github.com:" + slug + ".git",
		"https://github.com/" + slug + ".git",
		"https://github.com/" + slug,
	} {
		dir := checkout(t, "work", url)
		id := usage.ResolveIdentity(context.Background(), dir, env(nil))
		wantPtr(t, url+" Repo", id.Repo, ptr(slug))
		wantPtr(t, url+" Project", id.Project, ptr(slug))
	}
}

// Only origin is read: a checkout whose one remote has another name has no
// Repo, and the Project falls back to the directory.
func TestARemoteOtherThanOriginIsNotTheRepo(t *testing.T) {
	dir := checkout(t, "work", "")
	run(t, dir, "remote", "add", "upstream", "https://github.com/"+slug)
	id := usage.ResolveIdentity(context.Background(), dir, env(nil))
	wantPtr(t, "Repo", id.Repo, nil)
	wantPtr(t, "Project", id.Project, ptr("work"))
}

// The remote parser accepts only an owner/repository address. A remote it
// refuses has no Repo, and the Project is the checkout's directory name.
func TestARefusedRemoteFallsBackToTheDirectoryName(t *testing.T) {
	for _, url := range []string{
		"https://gitlab.example.com/group/subgroup/project.git",
		"/srv/git/bare-repo.git",
		"http://local_proxy@127.0.0.1:41234/git/pedromvgomes/agentic-toolkit",
	} {
		dir := checkout(t, "my-checkout", url)
		id := usage.ResolveIdentity(context.Background(), dir, env(nil))
		wantPtr(t, url+" Repo", id.Repo, nil)
		wantPtr(t, url+" Project", id.Project, ptr("my-checkout"))
	}
}

func TestACheckoutWithoutOriginFallsBackToTheDirectoryName(t *testing.T) {
	dir := checkout(t, "no-origin", "")
	id := usage.ResolveIdentity(context.Background(), dir, env(nil))
	wantPtr(t, "Repo", id.Repo, nil)
	wantPtr(t, "Project", id.Project, ptr("no-origin"))
}

func TestADirectoryThatIsNotACheckoutFallsBackToItsName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plain")
	id := usage.ResolveIdentity(context.Background(), dir, env(nil))
	wantPtr(t, "Repo", id.Repo, nil)
	wantPtr(t, "Project", id.Project, ptr("plain"))
}

// An empty cwd is not resolved against the process's own directory, which is
// itself a checkout with an origin while these tests run.
func TestAnEmptyCwdHasNoRepoAndNoProject(t *testing.T) {
	id := usage.ResolveIdentity(context.Background(), "", env(nil))
	wantPtr(t, "Repo", id.Repo, nil)
	wantPtr(t, "Project", id.Project, nil)
}

func TestTheRootDirectoryNamesNoProject(t *testing.T) {
	id := usage.ResolveIdentity(context.Background(), string(filepath.Separator), env(nil))
	wantPtr(t, "Repo", id.Repo, nil)
	wantPtr(t, "Project", id.Project, nil)
}

func TestTheHostIsCloudOnlyWhenTheRemoteVariableHoldsAValue(t *testing.T) {
	for _, tc := range []struct {
		name string
		vars map[string]string
		want string
	}{
		{"set", map[string]string{"CLAUDE_CODE_REMOTE": "true"}, usage.HostCloud},
		{"empty", map[string]string{"CLAUDE_CODE_REMOTE": ""}, usage.HostLocal},
		{"unset", map[string]string{}, usage.HostLocal},
	} {
		if got := usage.ResolveIdentity(context.Background(), "", env(tc.vars)).Host; got != tc.want {
			t.Errorf("%s: Host = %q, want %q", tc.name, got, tc.want)
		}
	}
	if usage.HostCloud != "cloud" || usage.HostLocal != "local" {
		t.Errorf("hosts are %q and %q, want cloud and local", usage.HostCloud, usage.HostLocal)
	}
}

func TestEachAccountValueComesFromItsOwnVariable(t *testing.T) {
	all := map[string]string{
		"CLAUDE_CODE_ACCOUNT_UUID":      "acct-1",
		"CLAUDE_CODE_ORGANIZATION_UUID": "org-1",
		"CLAUDE_CODE_USER_EMAIL":        "someone@example.com",
	}
	id := usage.ResolveIdentity(context.Background(), "", env(all))
	wantPtr(t, "AccountUUID", id.AccountUUID, ptr("acct-1"))
	wantPtr(t, "OrganizationUUID", id.OrganizationUUID, ptr("org-1"))
	wantPtr(t, "UserEmail", id.UserEmail, ptr("someone@example.com"))

	for key := range all {
		for _, absent := range []string{"unset", "empty"} {
			vars := map[string]string{}
			for k, v := range all {
				vars[k] = v
			}
			if absent == "unset" {
				delete(vars, key)
			} else {
				vars[key] = ""
			}
			id := usage.ResolveIdentity(context.Background(), "", env(vars))
			want := func(k string) *string {
				if k == key {
					return nil
				}
				return ptr(all[k])
			}
			wantPtr(t, key+" "+absent+" AccountUUID", id.AccountUUID, want("CLAUDE_CODE_ACCOUNT_UUID"))
			wantPtr(t, key+" "+absent+" OrganizationUUID", id.OrganizationUUID, want("CLAUDE_CODE_ORGANIZATION_UUID"))
			wantPtr(t, key+" "+absent+" UserEmail", id.UserEmail, want("CLAUDE_CODE_USER_EMAIL"))
		}
	}
}

func TestAnAbsentValueSerialisesAsNull(t *testing.T) {
	b, err := json.Marshal(usage.ResolveIdentity(context.Background(), "", env(nil)))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"project":null,"repo":null,"account_uuid":null,"organization_uuid":null,"user_email":null,"host":"local"}`
	if string(b) != want {
		t.Errorf("got %s, want %s", b, want)
	}
}

// accountEnv is a full environment account under the own root own, with
// extra variables laid over it.
func accountEnv(own string, extra map[string]string) map[string]string {
	vars := map[string]string{
		"CLAUDE_CODE_ACCOUNT_UUID":      "env-acct",
		"CLAUDE_CODE_ORGANIZATION_UUID": "env-org",
		"CLAUDE_CODE_USER_EMAIL":        "env@example.com",
		"CLAUDE_CONFIG_DIR":             own,
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

func wantAccount(t *testing.T, name string, got usage.Account, acct, org, email *string) {
	t.Helper()
	wantPtr(t, name+" AccountUUID", got.AccountUUID, acct)
	wantPtr(t, name+" OrganizationUUID", got.OrganizationUUID, org)
	wantPtr(t, name+" UserEmail", got.UserEmail, email)
}

const (
	ownRoot   = "/home/dev/.claude"
	otherRoot = "/home/dev/.claude-work"
)

func underRoot(root string) string {
	return filepath.Join(root, "projects", "-work-example", "sess-1.jsonl")
}

var mapped = usage.AccountMap{
	ownRoot:   usage.NewAccount("own-map-acct", "own-map-org", "own-map@example.com"),
	otherRoot: usage.NewAccount("work-acct", "work-org", "work@example.com"),
}

func TestTheOwnRootTakesTheEnvironmentsAccountOverTheMap(t *testing.T) {
	got := usage.ResolveAccount(underRoot(ownRoot), mapped, env(accountEnv(ownRoot, nil)))
	wantAccount(t, "own root", got, ptr("env-acct"), ptr("env-org"), ptr("env@example.com"))
}

func TestTheOwnRootWithoutAnEnvironmentAccountOrAMapEntryIsNull(t *testing.T) {
	vars := map[string]string{"CLAUDE_CONFIG_DIR": ownRoot}
	got := usage.ResolveAccount(underRoot(ownRoot), nil, env(vars))
	wantAccount(t, "own root", got, nil, nil, nil)
}

func TestTheOwnRootWithoutAnEnvironmentAccountTakesItsMapEntry(t *testing.T) {
	vars := map[string]string{"CLAUDE_CONFIG_DIR": ownRoot, "CLAUDE_CODE_USER_EMAIL": ""}
	got := usage.ResolveAccount(underRoot(ownRoot), mapped, env(vars))
	wantAccount(t, "own root", got, ptr("own-map-acct"), ptr("own-map-org"), ptr("own-map@example.com"))
}

func TestTheOwnRootIsDotClaudeInHomeWhenTheConfigDirIsUnset(t *testing.T) {
	vars := accountEnv("", map[string]string{"HOME": "/home/dev"})
	got := usage.ResolveAccount(underRoot(ownRoot), nil, env(vars))
	wantAccount(t, "home root", got, ptr("env-acct"), ptr("env-org"), ptr("env@example.com"))

	got = usage.ResolveAccount(underRoot(otherRoot), nil, env(vars))
	wantAccount(t, "another root", got, nil, nil, nil)
}

func TestTheOwnRootIsNoneWhenTheConfigDirOrHomeIsRelative(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"relative config dir": {"CLAUDE_CONFIG_DIR": "rel/.claude"},
		"relative home":       {"HOME": "rel/home"},
	} {
		if root, ok := usage.OwnRoot(env(vars)); ok || root != "" {
			t.Errorf("%s: OwnRoot = %q, %v; want none", name, root, ok)
		}
	}
}

func TestAnotherRootTakesItsMapEntryAndNeverTheEnvironment(t *testing.T) {
	got := usage.ResolveAccount(underRoot(otherRoot), mapped, env(accountEnv(ownRoot, nil)))
	wantAccount(t, "mapped root", got, ptr("work-acct"), ptr("work-org"), ptr("work@example.com"))
}

func TestAnotherRootWithoutAMapEntryIsNull(t *testing.T) {
	got := usage.ResolveAccount(underRoot("/home/dev/.claude-unmapped"), mapped, env(accountEnv(ownRoot, nil)))
	wantAccount(t, "unmapped root", got, nil, nil, nil)
}

func TestAMapKeyMatchesItsRootOnceCleaned(t *testing.T) {
	accounts := usage.AccountMap{otherRoot + "/": usage.NewAccount("work-acct", "", "")}
	got := usage.ResolveAccount(underRoot(otherRoot), accounts, env(nil))
	wantAccount(t, "trailing slash key", got, ptr("work-acct"), nil, nil)
}

// The root is the parent of the nearest projects directory, so a root whose
// own path passes through a directory named projects is still found.
func TestTheRootIsTheParentOfTheNearestProjectsDirectory(t *testing.T) {
	root := "/srv/projects/.claude-work"
	accounts := usage.AccountMap{root: usage.NewAccount("work-acct", "", "")}
	got := usage.ResolveAccount(underRoot(root), accounts, env(nil))
	wantAccount(t, "nested root", got, ptr("work-acct"), nil, nil)
}

// A transcript outside any projects directory has no root: no map entry
// applies, and the environment's account only when it is the running session.
func TestATranscriptOutsideAnyProjectsDirectoryIsTheEnvironmentsOnlyWhenRunning(t *testing.T) {
	path := "/tmp/loose/sess-1.jsonl"
	accounts := usage.AccountMap{"/tmp": usage.NewAccount("map-acct", "", ""), "/tmp/loose": usage.NewAccount("map-acct", "", "")}

	running := env(accountEnv("/tmp", map[string]string{"CLAUDE_CODE_SESSION_ID": "sess-1"}))
	wantAccount(t, "running", usage.ResolveAccount(path, accounts, running), ptr("env-acct"), ptr("env-org"), ptr("env@example.com"))

	other := env(accountEnv("/tmp", map[string]string{"CLAUDE_CODE_SESSION_ID": "sess-2"}))
	wantAccount(t, "another session", usage.ResolveAccount(path, accounts, other), nil, nil, nil)

	unset := env(accountEnv("/tmp", nil))
	wantAccount(t, "no session variable", usage.ResolveAccount(path, accounts, unset), nil, nil, nil)
}

func TestNewAccountLeavesAnEmptyValueNil(t *testing.T) {
	wantAccount(t, "partial", usage.NewAccount("a", "", "e"), ptr("a"), nil, ptr("e"))
}

func TestResolveAccountGivesTheRunningSessionTheEnvironmentWhenItsRootIsNeitherOwnNorHeld(t *testing.T) {
	email := "env@example.com"
	got := usage.ResolveAccount("/elsewhere/projects/p/sess-9.jsonl", usage.AccountMap{},
		env(map[string]string{
			usage.HomeEnv:      "/home/me",
			usage.UserEmailEnv: email,
			usage.SessionIDEnv: "sess-9",
		}))

	if got.UserEmail == nil || *got.UserEmail != email {
		t.Errorf("account = %+v, want the environment's email", got)
	}
}

// git is not waited on once the caller's context has ended: the Repo is nil
// and the Project falls back to the directory name.
func TestAnEndedContextResolvesNoRepo(t *testing.T) {
	dir := checkout(t, "work", "https://github.com/"+slug)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	id := usage.ResolveIdentity(ctx, dir, env(nil))
	wantPtr(t, "Repo", id.Repo, nil)
	wantPtr(t, "Project", id.Project, ptr("work"))
}
