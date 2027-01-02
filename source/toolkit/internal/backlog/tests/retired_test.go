package tests

import (
	"encoding/json"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"

	agtkbacklog "github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

func TestNoRetiredLabelIsCanonical(t *testing.T) {
	canonical := map[string]bool{}
	for _, label := range backlog.Labels() {
		canonical[label.Name] = true
	}
	for _, r := range agtkbacklog.Retired() {
		if canonical[r.Name] {
			t.Errorf("%s is both retired and canonical", r.Name)
		}
	}
}

func TestEveryRetiredReplacementIsCanonicalAndNeverQueued(t *testing.T) {
	canonical := map[string]bool{}
	for _, label := range backlog.Labels() {
		canonical[label.Name] = true
	}
	for _, r := range agtkbacklog.Retired() {
		if r.ReplacedBy == nil {
			continue
		}
		if !canonical[*r.ReplacedBy] {
			t.Errorf("%s is replaced by %s, which is not canonical", r.Name, *r.ReplacedBy)
		}
		if *r.ReplacedBy == backlog.LabelQueued {
			t.Errorf("%s is replaced by %s, which would queue its issues", r.Name, backlog.LabelQueued)
		}
	}
}

func TestNoRetiredNameContainsAComma(t *testing.T) {
	for _, r := range agtkbacklog.Retired() {
		if strings.Contains(r.Name, ",") {
			t.Errorf("%q contains a comma", r.Name)
		}
	}
}

func TestRetiredReturnsACopy(t *testing.T) {
	first := agtkbacklog.Retired()
	*first[0].ReplacedBy = "changed"
	first[0].Name = "changed"
	if got := agtkbacklog.Retired()[0]; got.Name == "changed" || *got.ReplacedBy == "changed" {
		t.Errorf("a caller's change reached the retired set: %+v", got)
	}
}

func TestARetiredLabelWithNoReplacementMarshalsNull(t *testing.T) {
	out, err := json.Marshal(agtkbacklog.RetiredLabel{Name: "agtk:gone"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"agtk:gone","replaced_by":null}`; string(out) != want {
		t.Errorf("marshalled = %s, want %s", out, want)
	}
}
