package tests

import (
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

// A long history is there to open, and does not push the options out of sight.
func TestAQuestionFoldsALongHistory(t *testing.T) {
	for tried, folded := range map[int]bool{1: false, 3: false, 4: true} {
		body := reviewpost.QuestionBody(reviewanswers.Question{QuestionRef: reviewanswers.QuestionRef{ID: "x",
			Finding: "0123456789ab", Options: []string{"defer"}}, About: reviewanswers.AskBug, Tried: make([]reviewanswers.Attempt, tried)})
		end, options := strings.Index(body, "</details>"), strings.Index(body, "To decide, reply")
		if !strings.Contains(body, "What was tried:") || strings.Contains(body, "<details>") != folded || (end >= 0) != folded || end > options {
			t.Errorf("%d attempts, folded %v:\n%s", tried, folded, body)
		}
	}
}
