//go:build !unix

package reviewloop

import "os"

// tryLock takes nothing on a platform without flock: every run holds the
// lock, so concurrent runs are refused only by RecordReview, after both have
// reviewed.
func tryLock(*os.File) (bool, error) { return true, nil }
