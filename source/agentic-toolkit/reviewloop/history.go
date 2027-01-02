package reviewloop

// History is what deciding what a phase does next asks of the repository's
// commits, whoever keeps them: a clone, or GitHub.
//
// An error says the question could not be answered, and is returned to whoever
// asked what the phase does. A commit the repository does not hold is an answer,
// false or "", which the rules read as one that left the branch's history: an
// implementation that gives it for a read that failed has a phase lost or rejected
// for a fault of the network.
type History interface {
	// Head is the commit the phase stands at, in full and never "". Read asks for
	// it after it was given the ledger, so an implementation reads it when it is
	// asked: a head read before the ledger can be older than a commit the ledger
	// names. Every later answer is the same commit: a phase judged at two heads is
	// judged at neither.
	Head() (string, error)
	// IsAncestor reports whether commit a is in the history of commit b, or is b.
	IsAncestor(a, b string) (bool, error)
	// CommitsBetween is every commit that is in the history of after and not in that
	// of before, oldest first. One the repository does not hold, and a list that is
	// cut short, are errors.
	CommitsBetween(before, after string) ([]string, error)
	// ResolveCommit is the full sha of the commit ref names, or "" when it names
	// none.
	ResolveCommit(ref string) (string, error)
	// PullRequestHead is the commit the head of pull request number is at, closed
	// or open, and "" when there is no such pull request.
	PullRequestHead(number int) (string, error)
}
