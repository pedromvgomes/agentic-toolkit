//go:build darwin || linux

package cli

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// With no StdinIsTerminal seam, stdinIsTerminal asks the terminal question of
// the process's own stdin only when env.Stdin is that stdin. Run with the
// process's stdin swapped for a pseudo-terminal, so a reader that is not it
// answering true would be visible.
func TestStdinIsTerminalTrustsTheProcessStdinOnlyWhenEnvStdinIsIt(t *testing.T) {
	tty := openPseudoTerminal(t)
	if !term.IsTerminal(int(tty.Fd())) {
		t.Skip("the pseudo-terminal does not read as a terminal here")
	}
	processStdin := os.Stdin
	os.Stdin = tty
	t.Cleanup(func() { os.Stdin = processStdin })

	if stdinIsTerminal(&Env{Stdin: strings.NewReader("y\n")}) {
		t.Error("a reader that is not the process's stdin was taken for a terminal")
	}
	if !stdinIsTerminal(&Env{Stdin: os.Stdin}) {
		t.Error("the process's stdin, a terminal, was not taken for one")
	}
}

// openTerminalEnd opens the terminal end of a pseudo-terminal named name
// without making it the process's controlling terminal.
func openTerminalEnd(t *testing.T, name string) *os.File {
	t.Helper()
	tty, err := os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("opening %s: %v", name, err)
	}
	t.Cleanup(func() { tty.Close() })
	return tty
}
