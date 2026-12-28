package sourcestore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitenv"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

// gitResolveRef runs `git ls-remote --symref` against repoURL to map ref
// to (sha, resolvedRef). A ref that is a full commit SHA is resolved already,
// and the remote is not asked. An empty ref is HEAD, whose symref line names
// the default branch.
//
// `ls-remote` matches a pattern against the trailing components of every ref
// name, so the line is chosen by its full name, in the order `git fetch` looks
// one up: ref as given, then under refs/, refs/tags/ and refs/heads/.
//
// The returned sha is always a commit. An annotated tag is an object in
// its own right, and ls-remote reports that object's SHA on the tag's own
// line; the commit it points at appears only on the peeled `<ref>^{}`
// line, which git emits when the pattern asks for it. Fetching the ref
// checks out the commit, so pinning the tag object would guarantee a
// mismatch against every later fetch.
//
// The returned resolvedRef is the human-readable name the caller should
// record in the lockfile: the input ref unchanged, or for HEAD/empty,
// the default branch with the `refs/heads/` prefix stripped. A tag can carry
// the default branch's name, so fullName tells the two apart: it is what the
// remote calls the ref that was chosen.
func gitResolveRef(ctx context.Context, repoURL, ref string) (sha, resolvedRef, fullName string, err error) {
	if err := checkRemoteURL(repoURL); err != nil {
		return "", "", "", err
	}
	if lockfile.IsCommitSHA(ref) {
		return ref, ref, ref, nil
	}
	probe := cmp.Or(ref, "HEAD")
	out, err := runProbeGit(ctx, "", "ls-remote", "--symref", "--", gitTransportURL(repoURL), probe, probe+"^{}")
	if err != nil {
		return "", "", "", err
	}
	symref, shas := parseResolution(out)
	for _, name := range fullNames(probe) {
		sha, ok := shas[name]
		if !ok {
			continue
		}
		resolvedRef = ref
		if symref != "" {
			resolvedRef, name = strings.TrimPrefix(symref, "refs/heads/"), symref
		}
		return cmp.Or(shas[name+"^{}"], sha), resolvedRef, name, nil
	}
	return "", "", "", fmt.Errorf("ref %q not found at %s", probe, repoURL)
}

// parseResolution reads `ls-remote --symref` output into the ref HEAD points
// at, "" when the output names none, and the SHA of each full ref name.
func parseResolution(out string) (symref string, shas map[string]string) {
	shas = map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if target, ok := strings.CutPrefix(line, "ref: "); ok {
			// A clone's refs/remotes/origin/HEAD is a symref too.
			if head, ok := strings.CutSuffix(target, "\tHEAD"); ok {
				symref = head
			}
			continue
		}
		if sha, name, ok := strings.Cut(line, "\t"); ok {
			shas[name] = sha
		}
	}
	return symref, shas
}

// fullNames lists the full names probe can stand for, the preferred one first.
func fullNames(probe string) []string {
	if probe == "HEAD" {
		return []string{probe}
	}
	return []string{probe, "refs/" + probe, "refs/tags/" + probe, "refs/heads/" + probe}
}

// gitFetch fetches ref from repoURL into a fresh worktree at dest, then
// verifies the checked-out commit equals expectedSHA. dest must not yet
// exist; the function creates it atomically via tmp+rename.
func gitFetch(ctx context.Context, repoURL, ref, expectedSHA, dest string) error {
	if err := checkRemoteURL(repoURL); err != nil {
		return err
	}
	if ref == "" {
		ref = "HEAD"
	}
	parent := filepath.Dir(dest)
	// 0700: this is agtk's own source cache under XDG_CACHE_HOME, the single
	// place the tree is created. Nothing outside agtk reads it, so nothing
	// outside agtk should be able to.
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", parent, err)
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-fetch-*")
	if err != nil {
		return fmt.Errorf("mkdir tmp under %s: %w", parent, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(tmp) // #nosec G104 -- best-effort removal of a temp dir we are abandoning anyway
		}
	}()
	if _, err := runGit(ctx, tmp, "init", "--quiet"); err != nil {
		return err
	}
	if err := fetchPinned(ctx, tmp, repoURL, ref, expectedSHA); err != nil {
		// A fallback that was interrupted looks like a commit that is not
		// there, since checkoutFetched keeps no error.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		// Another process filled dest first. Its tree was verified against
		// the same SHA before its own rename.
		if isDir(dest) {
			return nil
		}
		return fmt.Errorf("rename %s -> %s: %w", tmp, dest, err)
	}
	cleanup = false
	return nil
}

// fullHistoryDepth is the depth git documents for deepening a shallow clone to
// its full history; unlike --unshallow it is accepted by a complete clone.
const fullHistoryDepth = "2147483647"

// fetchPinned leaves dir checked out at expectedSHA, or returns an error.
//
// The shallow fetch of ref is tried first because it is the cheapest thing
// that works and it is what succeeds whenever the ref still points at the pin.
// When it does not, the commit is not gone — the ref has moved past it, which
// an empty `ref:` guarantees will happen, since that records a branch name and
// the next upstream push advances it, or the ref has been renamed or deleted.
// Failing there would make a lockfile row unfetchable on every machine that has
// not already cached it, so the commit is asked for by SHA, and then looked for
// in history: that of the ref when it still exists, and that of every branch
// and tag when there is no ref to follow.
//
// A ref that cannot be fetched at all is recovered from only when the failure
// shows the remote answering (see refIsRefused). Any other failure, such as an
// unreachable host, is returned at once rather than waited for again.
func fetchPinned(ctx context.Context, dir, repoURL, ref, expectedSHA string) error {
	url := gitTransportURL(repoURL)
	byCommit := []string{"--depth", "1", "--", url, expectedSHA}

	if _, err := runGit(ctx, dir, "fetch", "--quiet", "--depth", "1", "--", url, ref); err != nil {
		if refIsRefused(err) && (checkoutFetched(ctx, dir, expectedSHA, byCommit...) ||
			checkoutFetched(ctx, dir, expectedSHA, "--", url, "+refs/heads/*:refs/remotes/origin/*", "+refs/tags/*:refs/tags/*")) {
			return nil
		}
		return fmt.Errorf("fetch %s ref %q: %w", repoURL, ref, err)
	}
	got, err := checkout(ctx, dir, "FETCH_HEAD")
	if err != nil {
		return err
	}
	if got == expectedSHA {
		return nil
	}

	// Asking the remote for the commit itself. One round trip and still
	// depth 1, but it needs the server to serve a sha nobody advertises —
	// `uploadpack.allowReachableSHA1InWant`, which many forges leave off.
	//
	// Failing that, the ref's history and the pin from it. This works against
	// any server, and pays for that with the full history of one ref. The
	// depth is raised explicitly because dir is already shallow from the
	// fetches above, and a plain fetch adds nothing to a shallow clone whose
	// tip it already has.
	if checkoutFetched(ctx, dir, expectedSHA, byCommit...) ||
		checkoutFetched(ctx, dir, expectedSHA, "--depth", fullHistoryDepth, "--", url, ref) {
		return nil
	}

	return fmt.Errorf("%w: %s@%s now points at %s, and the pinned commit %s is not reachable from it — "+
		"the ref moved past the pin or the history was rewritten; re-run `agtk lock` to repin",
		ErrSHAMismatch, repoURL, ref, got, expectedSHA)
}

// refIsRefused reports whether a failed fetch of a ref was refused by a remote
// that answered: it has no ref of that name, or, for a ref that is a commit
// SHA, it serves no commit nobody advertises.
func refIsRefused(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "couldn't find remote ref") || strings.Contains(msg, "unadvertised object")
}

// checkoutFetched fetches into dir with args and reports whether dir then
// checks out exactly sha. A fetch that fails leaves no sha to check out.
func checkoutFetched(ctx context.Context, dir, sha string, args ...string) bool {
	_, _ = runGit(ctx, dir, append([]string{"fetch", "--quiet"}, args...)...)
	got, _ := checkout(ctx, dir, sha)
	return got == sha
}

// fetchBlobless fetches refspecs from the origin remote of the repository at
// dir without blobs or tags; args go before the refspecs. A host that ignores
// the filter sends blobs anyway and git warns; a host that refuses it fails
// the fetch, and the same fetch is retried without the filter, so a probe
// costs more against such a host but still answers.
func fetchBlobless(ctx context.Context, dir string, args ...string) error {
	filtered := append([]string{"fetch", "--quiet", "--no-tags", "--filter=blob:none", "origin"}, args...)
	if _, err := runProbeGit(ctx, dir, filtered...); err == nil {
		return nil
	}
	_, err := runProbeGit(ctx, dir, append([]string{"fetch", "--quiet", "--no-tags", "origin"}, args...)...)
	return err
}

// checkout checks out rev and reports the commit landed on.
func checkout(ctx context.Context, dir, rev string) (string, error) {
	if _, err := runGit(ctx, dir, "checkout", "--quiet", rev); err != nil {
		return "", err
	}
	out, err := runGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// GitTimeoutEnv overrides the per-call deadline of every probe git invocation
// (ls-remote, ref resolution, tag and branch dating), as a Go duration
// ("30s"). An unset, malformed or non-positive value leaves the default.
// Content fetches (the pinned fetch behind render, lock, sync and bump) run
// under the longer GitFetchTimeoutEnv deadline: a large repository
// legitimately takes longer than a probe.
const GitTimeoutEnv = "AGTK_GIT_TIMEOUT"

// GitFetchTimeoutEnv overrides the per-call deadline of every content-fetch
// git invocation, as a Go duration ("45m"). An unset, malformed or
// non-positive value leaves the default.
const GitFetchTimeoutEnv = "AGTK_GIT_FETCH_TIMEOUT"

const (
	defaultGitTimeout      = 5 * time.Minute
	defaultGitFetchTimeout = 30 * time.Minute
)

func gitFetchTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv(GitFetchTimeoutEnv)); err == nil && d > 0 {
		return d
	}
	return defaultGitFetchTimeout
}

func gitTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv(GitTimeoutEnv)); err == nil && d > 0 {
		return d
	}
	return defaultGitTimeout
}

// runGit invokes `git <args...>`, optionally inside dir, until ctx is done or the
// content-fetch deadline (gitFetchTimeout) passes. It is for content fetches, which move as much
// data as the repository holds; a remote that stops answering still fails the
// call that contacted it instead of hanging the run.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitWithin(ctx, gitFetchTimeout(), dir, args...)
}

// runProbeGit is runGit under the probe deadline (gitTimeout), so a remote
// that stops answering fails the one call that contacted it instead of
// hanging the run.
func runProbeGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitWithin(ctx, gitTimeout(), dir, args...)
}

// runGitWithin is runGitContext with a deadline. A git ended by ctx, rather than
// by the deadline, reports ctx's error: git's own names only the signal that
// killed it, and a caller could not tell an interrupted run from a failed one.
func runGitWithin(ctx context.Context, limit time.Duration, dir string, args ...string) (string, error) {
	timed, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := runGitContext(timed, dir, args...)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return out, err
}

// runGitContext invokes `git <args...>` under ctx. Stdout is returned
// (untrimmed); on failure stderr is wrapped as its own layer (via
// errors.Join) so the multi-line CLI renderer surfaces it on its own row
// instead of folding it into the wrapper's line.
//
// git answers for the repository it finds from dir: the variables that would
// name another one, which a hook exports, are not passed on. It runs in the C
// locale, since refIsRefused reads its messages.
func runGitContext(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- args are built by this package, never interpolated from user input; git is resolved via PATH deliberately
	cmd.WaitDelay = time.Second
	endHelpersToo(cmd)
	cmd.Env = append(gitenv.Without(os.Environ()), "LC_ALL=C")
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		wrapped := fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return "", wrapped
		}
		return "", errors.Join(wrapped, errors.New(msg))
	}
	return stdout.String(), nil
}

// endHelpersToo has the end of cmd's context reach the helpers git starts, such
// as git-remote-https, which outlive a git that is killed and wait on a silent
// remote for as long as it holds the connection.
//
// It does so only without a terminal. At one, git asks for a password there,
// which a process outside the foreground group cannot do, and Ctrl-C reaches the
// helpers by itself; a deadline or a signal sent to agtk alone leaves them.
func endHelpersToo(cmd *exec.Cmd) {
	if tty, err := os.Open("/dev/tty"); err == nil {
		_ = tty.Close()
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// ErrSHAMismatch indicates the SHA recorded in the lockfile does not
// match the commit that the remote returned for the same ref. This is
// a hard failure: the caller should not silently proceed because the
// upstream history has been rewritten or the ref points elsewhere.
var ErrSHAMismatch = errors.New("sha mismatch")

// checkRemoteURL refuses a repository URL git would read as an option. A URL
// taken from stack YAML that begins with '-' (`--upload-pack=...`) would
// otherwise run a command of the author's choosing.
func checkRemoteURL(repoURL string) error {
	if strings.HasPrefix(repoURL, "-") {
		return fmt.Errorf("source URL %q begins with '-' and is not a repository URL", repoURL)
	}
	return nil
}

// gitTransportURL returns repoURL with a transport scheme suitable for
// `git ls-remote` / `git fetch`. The canonical form stored in
// EntryRef.URL and the cache key (`github.com/owner/repo.git`) is
// scheme-less so it round-trips cleanly through YAML and lockfiles, but
// git itself needs an explicit transport — without a scheme it
// interprets the input as a filesystem path and fails with the
// misleading "does not appear to be a git repository".
//
// Detection: any input that already specifies a transport — a URI
// scheme like `https://`/`http://`/`ssh://`/`git://`/`file://`, or the
// scp-like SSH form `user@host:path` — is returned unchanged. Anything
// else is prefixed with `https://`, which works for github, bitbucket,
// codeberg, gitlab, and the great majority of self-hosted forges.
//
// Users who need a different transport (private SSH-only forges, etc.)
// can supply the explicit form in their stack manifest; the parser
// preserves the raw string verbatim.
func gitTransportURL(repoURL string) string {
	if strings.Contains(repoURL, "://") {
		return repoURL
	}
	// scp-like SSH: `user@host:path`. Detect by '@' before any '/'.
	if at := strings.IndexByte(repoURL, '@'); at > 0 {
		if slash := strings.IndexByte(repoURL, '/'); slash < 0 || at < slash {
			return repoURL
		}
	}
	return "https://" + repoURL
}
