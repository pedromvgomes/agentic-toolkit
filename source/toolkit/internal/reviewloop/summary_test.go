package reviewloop

import (
	"errors"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

var errNoHistory = errors.New("the history cannot be read")

// unreadable is a history whose head cannot be read.
type unreadable struct{ reviewloop.History }

func (unreadable) Head() (string, error) { return "", errNoHistory }

// An account whose next step is not known is none: printed without it, a phase nobody
// could decide would read as one with nothing left to do.
func TestAnAccountIsNotGivenWhenTheHistoryCannotBeRead(t *testing.T) {
	doc := obj{"max": int64(5), "open": obj{"step": "pass", "pass": int64(1), "head": "h"}}
	l := holding(reviewgit.Repo{}, nil, reviewloop.New(doc, unreadable{}))
	if out, err := l.Summary(obj{"extra": true}); !errors.Is(err, errNoHistory) || out != nil {
		t.Errorf("the account is %v, %v; want an error", out, err)
	}
}

// A remark is not triaged, so it is not handed to the pull request as left open.
func TestARemarkIsNoOpenFinding(t *testing.T) {
	doc := obj{"entries": []any{
		obj{"pass": int64(1), "fingerprint": "remark", "severity": "GREEN", "decision": nil, "outcome": "left"},
		obj{"pass": int64(1), "fingerprint": "kept", "severity": "RED", "decision": "escalate", "outcome": "left"}}}
	got := holding(reviewgit.Repo{}, nil, reviewloop.New(doc, nil)).openFindings()
	if len(got) != 1 || got[0].Fingerprint != "kept" {
		t.Errorf("the open findings are %+v, want kept alone", got)
	}
}

// Outside a repository there is no ledger to read or write, which is not a phase that
// left nothing open.
func TestFindingsAreNotHandedOverOutsideARepository(t *testing.T) {
	dir := t.TempDir()
	if err := HandOver(dir, "feat", "h", 7, []string{"fp"}); err == nil {
		t.Error("findings were handed over")
	}
	if findings, lost, err := OpenFindings(dir, "feat", "h", 7); err == nil {
		t.Errorf("the open findings read as %v, lost %q", findings, lost)
	}
}
