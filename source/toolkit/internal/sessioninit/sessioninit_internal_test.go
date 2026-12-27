package sessioninit

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestASourceReturnsNothingBesideAnError(t *testing.T) {
	unset := func(string) string { return "" }
	for name, tc := range map[string]struct {
		source   string
		stdin    io.Reader
		terminal bool
	}{
		"terminal stdin":   {source: SourceClaude, terminal: true},
		"unreadable stdin": {source: SourceClaude, stdin: iotest.ErrReader(errors.New("broken"))},
		"input not JSON":   {source: SourceClaude, stdin: strings.NewReader("not json")},
		"no run id":        {source: SourceGHA},
	} {
		t.Run(name, func(t *testing.T) {
			id, cwd, err := sourceID(tc.source, Options{Stdin: tc.stdin, StdinIsTerminal: tc.terminal, Getenv: unset})
			if err == nil || id != "" || cwd != "" {
				t.Errorf("sourceID = %q, %q, %v; want an error and nothing else", id, cwd, err)
			}
		})
	}
}

func TestOnlyTheHookInputNamesAWorkingDirectory(t *testing.T) {
	set := func(string) string { return "42" }
	for _, source := range []string{SourceGHA, SourceShell} {
		id, cwd, err := sourceID(source, Options{Getenv: set})
		if err != nil || id == "" || cwd != "" {
			t.Errorf("%s: sourceID = %q, %q, %v; want an id and no directory", source, id, cwd, err)
		}
	}
}
