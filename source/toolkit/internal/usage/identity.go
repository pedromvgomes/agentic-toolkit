package usage

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
)

// Environment variables the identity is read from.
const (
	// ProjectEnv names the Project explicitly, overriding the one derived
	// from the repository.
	ProjectEnv = "AGTK_PROJECT"
	// RemoteEnv is non-empty when Claude Code runs in a cloud session.
	RemoteEnv = "CLAUDE_CODE_REMOTE"
	// AccountUUIDEnv, OrganizationUUIDEnv and UserEmailEnv carry the Claude
	// account the Claude Code process runs under.
	AccountUUIDEnv      = "CLAUDE_CODE_ACCOUNT_UUID"
	OrganizationUUIDEnv = "CLAUDE_CODE_ORGANIZATION_UUID"
	UserEmailEnv        = "CLAUDE_CODE_USER_EMAIL"
	// ConfigDirEnv names the Claude Code process's own root folder; unset or
	// empty, the root is .claude in HomeEnv.
	ConfigDirEnv = "CLAUDE_CONFIG_DIR"
	// HomeEnv is the home directory the default root folder is under.
	HomeEnv = "HOME"
	// SessionIDEnv is the id of the session the Claude Code process runs.
	SessionIDEnv = "CLAUDE_CODE_SESSION_ID"
)

// projectsDir is the directory under a root folder that holds its
// transcripts, one subdirectory per project.
const projectsDir = "projects"

// TranscriptsDir is the directory under root that holds its transcripts.
func TranscriptsDir(root string) string { return filepath.Join(root, projectsDir) }

// Values of Identity.Host.
const (
	HostCloud = "cloud"
	HostLocal = "local"
)

// Identity is who and where a session's rows belong to. A field that cannot
// be determined is nil and serialises as null, never as an empty string.
type Identity struct {
	// Project is the grouping the rows are costed under.
	Project *string `json:"project"`
	// Repo is the origin remote's owner/name.
	Repo *string `json:"repo"`
	// AccountUUID, OrganizationUUID and UserEmail are the Claude account.
	// The transcript records none: ResolveIdentity takes the process
	// environment's, and ParseSession replaces it with ResolveAccount's for
	// the transcript's root folder.
	AccountUUID      *string `json:"account_uuid"`
	OrganizationUUID *string `json:"organization_uuid"`
	UserEmail        *string `json:"user_email"`
	// Host is HostCloud or HostLocal, and is always set.
	Host string `json:"host"`
}

// LookupEnv reads one environment variable, reporting whether it is set. It
// has the shape of os.LookupEnv.
type LookupEnv func(key string) (string, bool)

// ResolveIdentity resolves the identity of a session that ran in cwd, reading
// the environment only through lookup, which must be non-nil.
//
// Repo is the origin remote's owner/name as gitremote.RemoteSlugContext reads
// it under ctx, and nil when cwd is empty, is not a git checkout, has no
// origin, has an origin RemoteSlug refuses, or ctx ends before git answers. RemoteSlug accepts only a two-segment
// owner/repository address, so a GitLab subgroup, a nested GitHub Enterprise
// organisation, a local path and Claude Code's cloud proxy form
// http://local_proxy@127.0.0.1:PORT/git/owner/repo all give a nil Repo.
//
// Project is ProjectEnv trimmed of surrounding whitespace when that leaves
// anything, else Repo, else the base name of cwd, else nil. A refused remote
// therefore names the Project after the checkout's directory rather than
// after the repository it was cloned from.
//
// Host is HostCloud when RemoteEnv is non-empty and HostLocal otherwise. The
// Claude account fields are the values of AccountUUIDEnv,
// OrganizationUUIDEnv and UserEmailEnv, each nil when unset or empty.
func ResolveIdentity(ctx context.Context, cwd string, lookup LookupEnv) Identity {
	id := Identity{
		Repo:             repoOf(ctx, cwd),
		AccountUUID:      envValue(lookup, AccountUUIDEnv),
		OrganizationUUID: envValue(lookup, OrganizationUUIDEnv),
		UserEmail:        envValue(lookup, UserEmailEnv),
		Host:             HostLocal,
	}
	if envValue(lookup, RemoteEnv) != nil {
		id.Host = HostCloud
	}
	id.Project = projectOf(cwd, id.Repo, lookup)
	return id
}

// repoOf reads the origin remote of the checkout at cwd. An empty cwd is not
// looked up: git would run in this process's own directory and report a
// repository the session never ran in.
func repoOf(ctx context.Context, cwd string) *string {
	if cwd == "" {
		return nil
	}
	slug, err := gitremote.RemoteSlugContext(ctx, cwd, gitremote.DefaultRemote)
	if err != nil {
		return nil
	}
	s := slug.String()
	return &s
}

// projectOf applies the Project precedence: the explicit variable, then the
// repo, then the directory name.
func projectOf(cwd string, repo *string, lookup LookupEnv) *string {
	if v, _ := lookup(ProjectEnv); strings.TrimSpace(v) != "" {
		p := strings.TrimSpace(v)
		return &p
	}
	if repo != nil {
		p := *repo
		return &p
	}
	if cwd == "" {
		return nil
	}
	// filepath.Base reduces a root directory to a lone separator, which
	// names no project.
	name := filepath.Base(cwd)
	if name == string(filepath.Separator) {
		return nil
	}
	return &name
}

// envValue is the value of key, or nil when it is unset or empty.
func envValue(lookup LookupEnv, key string) *string {
	v, _ := lookup(key)
	if v == "" {
		return nil
	}
	return &v
}

// Account is a Claude account. A nil field is a value nobody named, and
// serialises as null on a row.
type Account struct {
	AccountUUID      *string
	OrganizationUUID *string
	UserEmail        *string
}

// NewAccount is the Account of three configured values, each nil when empty.
func NewAccount(accountUUID, organizationUUID, userEmail string) Account {
	return Account{
		AccountUUID:      nonEmpty(accountUUID),
		OrganizationUUID: nonEmpty(organizationUUID),
		UserEmail:        nonEmpty(userEmail),
	}
}

// named reports whether any field of a holds a value.
func (a Account) named() bool {
	return a.AccountUUID != nil || a.OrganizationUUID != nil || a.UserEmail != nil
}

// AccountMap is the Account map: a root folder, absolute, to the account
// that signs in there. Keys are compared after filepath.Clean.
type AccountMap map[string]Account

// at is the account m holds for root, which is already clean.
func (m AccountMap) at(root string) (Account, bool) {
	for k, a := range m {
		if filepath.Clean(k) == root {
			return a, true
		}
	}
	return Account{}, false
}

// ResolveAccount is the account of the transcript at path, reading the
// environment only through lookup, which must be non-nil.
//
// The transcript's root folder is the parent of the nearest directory named
// projects that holds it. The process's own root is ConfigDirEnv, else
// .claude in HomeEnv. The environment's account (AccountUUIDEnv,
// OrganizationUUIDEnv, UserEmailEnv) is true of the own root only, so:
//
//   - a transcript under the own root takes the environment's account when it
//     names any of the three values;
//   - otherwise, a transcript under a root accounts holds takes that entry;
//   - otherwise every field is nil.
//
// A transcript outside any projects directory, or under one whose root is
// neither the own root nor held by accounts, has no root. It takes the
// environment's account when its file name, less .jsonl, is SessionIDEnv,
// which makes it the session this process runs, and nil fields otherwise.
func ResolveAccount(path string, accounts AccountMap, lookup LookupEnv) Account {
	env := Account{
		AccountUUID:      envValue(lookup, AccountUUIDEnv),
		OrganizationUUID: envValue(lookup, OrganizationUUIDEnv),
		UserEmail:        envValue(lookup, UserEmailEnv),
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Account{}
	}
	root, ok := transcriptRoot(abs)
	own, ownOK := OwnRoot(lookup)
	_, held := accounts.at(root)
	if !ok || (!(ownOK && own == root) && !held) {
		if id := envValue(lookup, SessionIDEnv); id != nil && strings.TrimSuffix(filepath.Base(abs), ".jsonl") == *id {
			return env
		}
		return Account{}
	}
	if ownOK && own == root && env.named() {
		return env
	}
	if a, ok := accounts.at(root); ok {
		return a
	}
	return Account{}
}

// transcriptRoot is the parent of the nearest ancestor of the absolute path
// named projectsDir, and false when no ancestor has that name.
func transcriptRoot(path string) (string, bool) {
	dir := filepath.Dir(path)
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false // [lydite:exclude_from_mutation][callers read the root only when the second result is true]
		}
		if filepath.Base(dir) == projectsDir {
			return parent, true
		}
		dir = parent
	}
}

// OwnRoot is the process's own root folder, absolute and clean, and false
// when neither ConfigDirEnv nor HomeEnv names one or the one named is
// relative: a relative root depends on the working directory.
func OwnRoot(lookup LookupEnv) (string, bool) {
	dir := ""
	if v := envValue(lookup, ConfigDirEnv); v != nil {
		dir = *v
	} else if home := envValue(lookup, HomeEnv); home != nil {
		dir = filepath.Join(*home, ".claude")
	} else {
		return "", false // [lydite:exclude_from_mutation][callers read the root only when the second result is true]
	}
	if !filepath.IsAbs(dir) {
		return "", false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	return abs, true
}

// nonEmpty is a pointer to s, or nil when s is empty.
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
