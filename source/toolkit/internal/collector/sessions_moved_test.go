package collector

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
)

func TestASessionResumedInAnotherRepositoryIsNotCostedToTheFirstWhenTheLookupTimesOut(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, dir := range []string{a, b} {
		for _, args := range [][]string{
			{"init", "-q", dir},
			{"-C", dir, "remote", "add", "origin", "https://github.com/example/repo-" + filepath.Base(dir) + ".git"},
		} {
			if out, err := exec.Command(git, args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v: %s", args, err, out)
			}
		}
	}
	// This git answers for a and outlasts the lookup's bound for b, as one on
	// a stalled mount does.
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$PWD $*\" in *'" + b + "'*) exec sleep 30;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	r := newRig(t, rigOpts{resolve: usageidentity.ResolveIdentity})
	for _, dir := range []string{a, b} {
		want(t, register(t, r.base, `{"session_id":"s","monitoring_environment":"LOCAL","cwd":"`+dir+`"}`), 204)
	}

	want(t, postLogs(t, r.base, api("r1", "s")), 200)
	sess, ok, err := r.store.GetSession("s")
	if err != nil || !ok || sess.CwdDigest == "" {
		t.Fatalf("session s = %+v, %v, %v, want one with a digest", sess, ok, err)
	}
	rows := r.wire.rows()
	if len(rows) != 1 {
		t.Fatalf("sent %+v, want one row", rows)
	}
	if rows[0]["repo"] == "example/repo-a" || rows[0]["project"] == "example/repo-a" {
		t.Errorf("a row of the session in %s was sent with repo %v and project %v, want neither to name example/repo-a", b, rows[0]["repo"], rows[0]["project"])
	}
	for key, v := range rows[0] {
		if v == sess.CwdDigest {
			t.Errorf("the row sends the working directory's digest as %s", key)
		}
	}
}
