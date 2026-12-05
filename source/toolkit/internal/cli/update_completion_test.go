package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"
)

func TestRefreshCompletionPrintsTheShellsNoteWhenVerbose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binary is a shell script")
	}
	home := t.TempDir()
	exe := filepath.Join(t.TempDir(), "agtk")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho '# completion'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"HOME": home, "SHELL": "/bin/bash"}
	var stderr bytes.Buffer
	inv := spec.NewInvocation(&spec.Env{
		Stderr: &stderr,
		LookupEnv: func(key string) (string, bool) {
			v, ok := vars[key]
			return v, ok
		},
	}, nil, nil)
	inv.Output = spec.NewOutput(spec.OutputOptions{Verbose: true, NoColorStderr: true})

	refreshCompletion(inv, exe, false)

	script := filepath.Join(home, ".local", "share", "bash-completion", "completions", "agtk")
	for _, want := range []string{
		"installed bash completion → " + script,
		"ensure the bash-completion package is installed; restart your shell to load",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("the completion refresh did not print %q: %s", want, stderr.String())
		}
	}
}
