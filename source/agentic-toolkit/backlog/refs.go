package backlog

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ownerRE and repoRE are the characters GitHub allows in an owner and a
// repository name. Both end up in a request path, so anything else is refused
// rather than escaped.
var (
	ownerRE  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	repoRE   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	numberRE = regexp.MustCompile(`^[1-9][0-9]*$`)
	appRE    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ParseRepo reads "owner/repo", and refuses anything with a missing part, an
// extra segment or a character GitHub does not allow. A caller that builds its
// GitHub client from text it was given parses the text first: the client puts
// the slug into request paths as it is.
func ParseRepo(s string) (string, error) {
	owner, repo, ok := strings.Cut(s, "/")
	if !ok || !ownerRE.MatchString(owner) || !repoRE.MatchString(repo) || repo == "." || repo == ".." {
		return "", fmt.Errorf("%q is not a repository: want owner/repo", s)
	}
	return owner + "/" + repo, nil
}

// ParseItem reads "owner/repo#N", where N is a positive issue number written
// in plain decimal.
func ParseItem(s string) (repo string, number int, err error) {
	slug, num, ok := strings.Cut(s, "#")
	if !ok {
		return "", 0, fmt.Errorf("%q is not a backlog item: want owner/repo#N", s)
	}
	repo, err = ParseRepo(slug)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a backlog item: want owner/repo#N", s)
	}
	if !numberRE.MatchString(num) {
		return "", 0, fmt.Errorf("%q is not a backlog item: the issue number must be a positive integer", s)
	}
	number, err = strconv.Atoi(num)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a backlog item: the issue number is out of range", s)
	}
	return repo, number, nil
}

// CheckAppSlug refuses anything that is not an App's slug, the empty string
// included.
func CheckAppSlug(s string) error {
	if !appRE.MatchString(s) {
		return fmt.Errorf("%q is not an App slug: name the App as it appears in its URL, without \"[bot]\"", s)
	}
	return nil
}

// CheckSHA256 refuses anything that is not a SHA-256 as Verified carries it,
// the empty string included.
func CheckSHA256(s string) error {
	if !sha256RE.MatchString(s) {
		return fmt.Errorf("%q is not a SHA-256: want 64 lower-case hex digits", s)
	}
	return nil
}

// checkItem refuses a repository or an issue number that names no item.
func checkItem(repo string, number int) error {
	if _, err := ParseRepo(repo); err != nil {
		return err
	}
	if number <= 0 {
		return errors.New("the issue number must be a positive integer")
	}
	return nil
}
