package usage

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ParseSession reads the main transcript at mainPath and every subagent
// transcript beside it, and returns their rows together.
//
// Subagent transcripts are the regular files named agent-*.jsonl in the
// subagents directory of the session, which is mainPath with its .jsonl
// suffix removed. The main transcript's rows come first, then each subagent
// file's in filename order. Held and Skipped are summed across the files. A
// session with no subagents directory is the main transcript alone.
//
// A file that cannot be read does not stop the others: the rows of every file
// that parsed come back beside an error joining one failure per file, each
// naming its path.
//
// Every returned row, main transcript and subagent alike, carries one
// Identity: the Project, Repo and Host ResolveIdentity gives for the
// session's cwd under os.LookupEnv, and the account ResolveAccount gives for
// mainPath under accounts and os.LookupEnv. The session's cwd is the one
// SessionCwd gives.
func ParseSession(mainPath string, opts Options, accounts AccountMap) (Result, error) {
	var res Result
	var errs []error

	paths := []string{mainPath}
	subs, err := subagentPaths(strings.TrimSuffix(mainPath, ".jsonl"))
	if err != nil {
		errs = append(errs, err)
	}
	paths = append(paths, subs...)

	for _, p := range paths {
		r, err := ParseFile(p, opts)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			continue
		}
		res.Rows = append(res.Rows, r.Rows...)
		res.Held = append(res.Held, r.Held...)
		res.Skipped += r.Skipped
	}

	cwd, _ := SessionCwd(context.Background(), mainPath, func() string { return FirstRowCwd(res.Rows) })
	id := ResolveIdentity(context.Background(), cwd, os.LookupEnv)
	acct := ResolveAccount(mainPath, accounts, os.LookupEnv)
	id.AccountUUID, id.OrganizationUUID, id.UserEmail = acct.AccountUUID, acct.OrganizationUUID, acct.UserEmail
	for i := range res.Rows {
		res.Rows[i].Identity = id
	}
	return res, errors.Join(errs...)
}

// SessionCwd is the cwd a session's Identity is resolved for: the cwd of the
// first record of the main transcript at mainPath that carries one, whether or
// not that record has become a row. A transcript only grows, so that cwd is
// fixed from the session's first record on, and rows taken from the session
// at any point, including while the main transcript's only message is still
// streaming and has emitted no row, resolve the same identity. A first row's
// cwd is not fixed that way: a later record can complete an earlier message.
//
// Only when the main transcript names no cwd, or cannot be read, is the
// session's cwd rowCwd's, the first non-empty Row.Cwd of the session's rows in
// the order ParseSession returns them; rowCwd is called only then. An error
// reading mainPath is returned beside that result. ctx is checked before each
// line is read, and its error is returned with "" once it ends.
func SessionCwd(ctx context.Context, mainPath string, rowCwd func() string) (string, error) {
	cwd, err := recordCwd(ctx, mainPath)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if cwd != "" {
		return cwd, nil
	}
	return rowCwd(), err
}

// FirstRowCwd is the first non-empty Cwd among rows, or "" when none has one.
func FirstRowCwd(rows []Row) string {
	for _, r := range rows {
		if r.Cwd != "" {
			return r.Cwd
		}
	}
	return ""
}

// recordCwd returns the cwd of the first record of the transcript at path that
// carries one, or "" when none does. A line that fails to decode is skipped.
func recordCwd(ctx context.Context, path string) (string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line, readErr := r.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return "", readErr
		}
		var rec struct {
			Cwd string `json:"cwd"`
		}
		if len(bytes.TrimSpace(line)) > 0 && json.Unmarshal(line, &rec) == nil && rec.Cwd != "" {
			return rec.Cwd, nil
		}
		if readErr != nil {
			return "", nil
		}
	}
}

// subagentPaths lists the subagent transcripts of the session in sessionDir,
// sorted by filename. A missing subagents directory yields none.
func subagentPaths(sessionDir string) ([]string, error) {
	dir := filepath.Join(sessionDir, "subagents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if ok, _ := filepath.Match("agent-*.jsonl", e.Name()); ok {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	paths := make([]string, len(names))
	for i, n := range names {
		paths[i] = filepath.Join(dir, n)
	}
	return paths, nil
}
