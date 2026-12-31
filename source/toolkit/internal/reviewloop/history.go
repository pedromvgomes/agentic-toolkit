package reviewloop

// history is what deciding what a phase does next asks of the repository's
// commits. reviewgit.Repo answers it from git.
//
// Only the calls that return an error can fail. IsAncestor and ResolveCommit
// answer false and "" for a commit the repository does not hold, which the rules
// read as one that left the branch's history.
type history interface {
	// Head is the commit HEAD names.
	Head() (string, error)
	// IsAncestor reports whether commit a is in the history of commit b.
	IsAncestor(a, b string) bool
	// CommitsBetween is the commits after before up to after, oldest first.
	CommitsBetween(before, after string) ([]string, error)
	// ResolveCommit is the full sha of the commit ref names, or "" when it names
	// none.
	ResolveCommit(ref string) string
	// RemoteRef is the commit the ref named in full is at on remote, and "" when
	// remote has no such ref.
	RemoteRef(remote, ref string) (string, error)
}
