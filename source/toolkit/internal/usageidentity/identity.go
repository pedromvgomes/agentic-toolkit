// Package usageidentity resolves which Project and repository a session's
// Usage rows belong to, from the session's working directory and AGTK_PROJECT.
// It reads no Claude account and no monitoring environment.
package usageidentity

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
)

// ProjectEnv names the Project explicitly, overriding the one derived from
// the repository.
const ProjectEnv = "AGTK_PROJECT"

// Identity is where a session's rows belong. A field that cannot be
// determined is nil and serialises as null, never as an empty string.
type Identity struct {
	// Project is the grouping the rows are costed under.
	Project *string `json:"project"`
	// Repo is the origin remote's owner/name.
	Repo *string `json:"repo"`
}

// LookupEnv reads one environment variable, reporting whether it is set. It
// has the shape of os.LookupEnv.
type LookupEnv func(key string) (string, bool)

// ResolveIdentity resolves the identity of a session that ran in cwd, reading
// the environment only through lookup, which must be non-nil.
//
// Repo is the origin remote's owner/name as gitremote.RemoteSlugContext reads
// it under ctx, and nil when cwd is empty, is not a git checkout, has no
// origin, has an origin RemoteSlug refuses, or ctx ends before git answers.
// ResolveIdentity returns when ctx ends even if git itself does not.
// RemoteSlug accepts only a two-segment owner/repository address, so a GitLab
// subgroup, a nested GitHub Enterprise organisation, a local path and Claude
// Code's cloud proxy form http://local_proxy@127.0.0.1:PORT/git/owner/repo all
// give a nil Repo.
//
// Project is ProjectEnv trimmed of surrounding whitespace when that leaves
// anything, else Repo, else the base name of cwd, else nil. A refused remote
// therefore names the Project after the checkout's directory rather than
// after the repository it was cloned from.
func ResolveIdentity(ctx context.Context, cwd string, lookup LookupEnv) Identity {
	id := Identity{Repo: repoOf(ctx, cwd)}
	id.Project = projectOf(cwd, id.Repo, lookup)
	return id
}

// repoOf reads the origin remote of the checkout at cwd. An empty cwd is not
// looked up: git would run in this process's own directory and report a
// repository the session never ran in.
//
// The lookup runs on its own goroutine because cancelling its context does not
// bound it: a process on a stalled mount may never start or be reaped, and a
// child of git can hold its output pipes open.
func repoOf(ctx context.Context, cwd string) *string {
	if cwd == "" {
		return nil
	}
	found := make(chan *string, 1)
	go func() {
		slug, err := gitremote.RemoteSlugContext(ctx, cwd, gitremote.DefaultRemote)
		if err != nil {
			found <- nil
			return
		}
		s := slug.String()
		found <- &s
	}()
	select {
	case repo := <-found:
		return repo
	case <-ctx.Done():
		return nil
	}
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
