package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// graphQLRead matches a gh command that reads through GraphQL and has a REST
// form. A network that refuses GraphQL, a claude.ai cloud session's among
// them, answers each with a 403, and the step that runs it stops.
var graphQLRead = regexp.MustCompile("gh api graphql|gh repo view --|gh pr (list|checks|status) |gh issue (view|list) [^`]*--json")

// The catalog ships to every consumer, so its files are read as they are
// rather than through one stack's render.
func TestNoSkillReadsThroughGraphQLWhatRESTAnswers(t *testing.T) {
	root := filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog")
	read := 0
	for _, category := range []string{"skills", "commands", "instructions", "agents"} {
		err := filepath.WalkDir(filepath.Join(root, category), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read++
			rel, _ := filepath.Rel(root, path)
			for i, line := range strings.Split(string(raw), "\n") {
				if m := graphQLRead.FindString(line); m != "" {
					t.Errorf("%s:%d runs %q, which a network without GraphQL refuses", rel, i+1, m)
				}
				// The activity log pages by cursor only, so no page number reaches its end.
				if strings.Contains(line, "gh api --paginate") && !strings.Contains(line, "--slurp") {
					t.Errorf("%s:%d leaves paging to --paginate rather than asking for each page", rel, i+1)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read == 0 {
		t.Fatal("no catalog file was read")
	}
}
