package lockfile

import "errors"

var (
	// ErrNotPinned reports a reference no row answers.
	ErrNotPinned = errors.New("source not pinned in lockfile")
	// ErrSeveralRefs reports a reference naming no ref to a repository that
	// has several rows, none of them marked Default.
	ErrSeveralRefs = errors.New("the repository is pinned at several refs and the reference names none (run `agtk lock`)")
)

// Lookup returns the row that answers a reference to url at ref: the row of
// that url and ref. A reference naming no ref is answered by the url's only
// row, or else by the one marked Default. It fails with ErrNotPinned or
// ErrSeveralRefs. A nil Lockfile has no rows.
func (l *Lockfile) Lookup(url, ref string) (ResolvedSource, error) {
	var ofURL []ResolvedSource
	if l != nil {
		for _, s := range l.Sources {
			if s.URL != url {
				continue
			}
			if s.Ref == ref {
				return s, nil
			}
			ofURL = append(ofURL, s)
		}
	}
	if ref != "" || len(ofURL) == 0 {
		return ResolvedSource{}, ErrNotPinned
	}
	if len(ofURL) == 1 {
		return ofURL[0], nil
	}
	for _, s := range ofURL {
		if s.Default {
			return s, nil
		}
	}
	return ResolvedSource{}, ErrSeveralRefs
}
