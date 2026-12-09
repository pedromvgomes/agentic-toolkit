package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

func TestAllStagesAReadableSessionBehindManyUnreadableOnes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	root := t.TempDir()
	now := time.Now()
	write := func(rel, id string, mod time.Time, perm os.FileMode) string {
		path := filepath.Join(root, "projects", "-p", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(assistantLine(id, root)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, perm); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		return path
	}
	write("readable.jsonl", "readable", now.Add(-2*time.Hour), 0o600)
	for i := 0; i < pushMaxSessions; i++ {
		write(fmt.Sprintf("unreadable-%d.jsonl", i), fmt.Sprintf("u%d", i), now.Add(-time.Minute*time.Duration(i+1)), 0o000)
	}

	store, err := usagestate.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &pusher{
		opts:   pushOptions{all: true},
		lookup: func(string) (string, bool) { return "", false },
		now:    time.Now,
		env:    &Env{Stdout: io.Discard, Stderr: &bytes.Buffer{}},
		store:  store,
		roots:  []string{root},
	}
	for run := 0; run < 2; run++ {
		if _, res, ok := p.stage(context.Background()); !ok {
			t.Fatalf("run %d: stage = %+v", run, res)
		}
	}
	if _, ok := pendingRows(t, p)["readable"]; !ok {
		t.Errorf("the readable session's row is not staged after two --all runs; stderr:\n%s", p.env.Stderr.(*bytes.Buffer).String())
	}
}

func TestAllCountsOnlyReadSessionsTowardTheSessionBudget(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	root := t.TempDir()
	now := time.Now()
	write := func(rel, id string, mod time.Time, perm os.FileMode) {
		path := filepath.Join(root, "projects", "-p", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(assistantLine(id, root)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, perm); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	}
	const unreadable = 5
	for i := 0; i < unreadable; i++ {
		write(fmt.Sprintf("unreadable-%d.jsonl", i), fmt.Sprintf("u%d", i), now.Add(-time.Second*time.Duration(i+1)), 0o000)
	}
	// One readable session more than the budget, each older than every
	// unreadable one; the oldest is the one left over.
	for i := 0; i <= pushMaxSessions; i++ {
		write(fmt.Sprintf("readable-%d.jsonl", i), fmt.Sprintf("r%d", i), now.Add(-time.Minute*time.Duration(i+1)), 0o600)
	}

	store, err := usagestate.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	p := &pusher{
		opts:   pushOptions{all: true},
		lookup: func(string) (string, bool) { return "", false },
		now:    time.Now,
		env:    &Env{Stdout: io.Discard, Stderr: stderr},
		store:  store,
		roots:  []string{root},
	}
	if _, res, ok := p.stage(context.Background()); !ok {
		t.Fatalf("stage = %+v", res)
	}
	rows := pendingRows(t, p)
	for i := 0; i < pushMaxSessions; i++ {
		if _, ok := rows[fmt.Sprintf("r%d", i)]; !ok {
			t.Errorf("readable session r%d is not staged; the unreadable sessions took part of the budget", i)
		}
	}
	if _, ok := rows[fmt.Sprintf("r%d", pushMaxSessions)]; ok {
		t.Errorf("readable session r%d is staged beyond the budget of %d sessions", pushMaxSessions, pushMaxSessions)
	}
	if len(rows) != pushMaxSessions {
		t.Errorf("staged %d rows, want %d", len(rows), pushMaxSessions)
	}
	if !strings.Contains(stderr.String(), fmt.Sprintf("staged the %d most recent changed sessions", pushMaxSessions)) {
		t.Errorf("no warning that the budget was reached; stderr:\n%s", stderr.String())
	}
}

func TestAllStoppedAtTheSessionBudgetStampsNoFlush(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for i := 0; i <= pushMaxSessions; i++ {
		path := filepath.Join(root, "projects", "-p", fmt.Sprintf("readable-%d.jsonl", i))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(assistantLine(fmt.Sprintf("r%d", i), root)), 0o600); err != nil {
			t.Fatal(err)
		}
		mod := now.Add(-time.Minute * time.Duration(i+1))
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	store, err := usagestate.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &pusher{
		opts:   pushOptions{all: true},
		lookup: func(string) (string, bool) { return "", false },
		now:    time.Now,
		env:    &Env{Stdout: io.Discard, Stderr: &bytes.Buffer{}},
		store:  store,
		roots:  []string{root},
	}
	st, res, ok := p.stage(context.Background())
	if !ok {
		t.Fatalf("stage = %+v", res)
	}
	// Every staged batch is delivered, so only the session left unstaged can
	// keep the flush from counting as complete.
	batches, err := store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range batches {
		if err := store.Ack(b); err != nil {
			t.Fatal(err)
		}
	}
	p.recordFlush(st.partial())
	fs, err := store.FlushState()
	if err != nil {
		t.Fatal(err)
	}
	if !fs.LastFlush.IsZero() {
		t.Errorf("LastFlush = %v after an --all run left a session past the budget unstaged, want no flush stamped", fs.LastFlush)
	}
}
