//go:build unix

package usagetoken_test

import (
	"os"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

func TestSaveRefusesATokenLongerThanTheFileReadsBackAndKeepsTheStoredOne(t *testing.T) {
	path := isolate(t)
	if _, err := usagetoken.Save(parsedToken(t)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	huge, err := usagetoken.Parse(mint("https://usage.example.com/"+strings.Repeat("a", 64<<10), "k1"))
	if err != nil {
		t.Fatalf("the oversized token does not parse: %v", err)
	}

	if _, err := usagetoken.Save(huge); err == nil {
		t.Error("Save accepted a token longer than the token file reads back")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Errorf("the stored token file changed: %v", err)
	}
}
