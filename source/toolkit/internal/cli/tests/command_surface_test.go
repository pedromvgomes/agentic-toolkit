package tests

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// surfaceCommand is one line of testdata/command-surface.txt.
type surfaceCommand struct {
	path  []string
	flags []string
}

// readCommandSurface parses the golden into its commands and its aliases
// (alias path to canonical path).
func readCommandSurface(t *testing.T) (map[string]surfaceCommand, map[string]string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "command-surface.txt"))
	if err != nil {
		t.Fatal(err)
	}
	commands := map[string]surfaceCommand{}
	aliases := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "alias "); ok {
			alias, canonical, found := strings.Cut(rest, " = ")
			if !found {
				t.Fatalf("malformed alias line %q", line)
			}
			aliases[alias] = canonical
			continue
		}
		path, flags, found := strings.Cut(line, ":")
		if !found {
			t.Fatalf("malformed command line %q", line)
		}
		commands[path] = surfaceCommand{path: strings.Fields(path), flags: strings.Fields(flags)}
	}
	return commands, aliases
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// A command a script or a skill calls must keep existing, and a command added
// without the golden learning of it fails here. The tree is walked through the
// shell-completion protocol, which a caller sees and which does not depend on
// how the root is built.
func TestTheCommandTreeIsExactlyTheGolden(t *testing.T) {
	commands, _ := readCommandSurface(t)

	isGroup := func(path string) bool {
		for other := range commands {
			if path == "" || strings.HasPrefix(other, path+" ") {
				return true
			}
		}
		return false
	}

	var walk func(path string)
	walk = func(path string) {
		args := append([]string{"__complete"}, strings.Fields(path)...)
		args = append(args, "")
		res := runBinary(t, args...)
		if res.Code != 0 {
			t.Fatalf("agtk %s exited %d: %s", strings.Join(args, " "), res.Code, res.Stderr)
		}
		listed := map[string]bool{}
		for _, line := range strings.Split(res.Stdout, "\n") {
			name, _, found := strings.Cut(line, "\t")
			if !found || strings.HasPrefix(name, "-") {
				continue
			}
			listed[name] = true
		}
		for name := range listed {
			child := strings.TrimSpace(path + " " + name)
			if _, ok := commands[child]; !ok {
				t.Errorf("agtk has a command %q the golden does not list", child)
				continue
			}
			if isGroup(child) {
				walk(child)
			}
		}
		for _, child := range sortedKeys(commands) {
			parts := commands[child].path
			parent := strings.Join(parts[:len(parts)-1], " ")
			if parent == path && !listed[parts[len(parts)-1]] {
				t.Errorf("the golden lists %q and agtk does not offer it under %q", child, path)
			}
		}
	}
	walk("")
}

// Every command answers --help on stdout with exit 0 and names each flag the
// golden lists for it.
func TestEveryCommandHelpNamesItsFlags(t *testing.T) {
	commands, aliases := readCommandSurface(t)
	for _, path := range sortedKeys(commands) {
		cmd := commands[path]
		t.Run(path, func(t *testing.T) {
			res := runBinary(t, append(append([]string{}, cmd.path...), "--help")...)
			if res.Code != 0 {
				t.Fatalf("--help exited %d: %s", res.Code, res.Stderr)
			}
			if res.Stdout == "" {
				t.Fatal("--help wrote nothing to stdout")
			}
			for _, flag := range cmd.flags {
				long, short, _ := strings.Cut(flag, "/")
				if !strings.Contains(res.Stdout, long) {
					t.Errorf("--help does not name %s:\n%s", long, res.Stdout)
				}
				if short != "" && !strings.Contains(res.Stdout, short+",") {
					t.Errorf("--help does not name the shorthand %s:\n%s", short, res.Stdout)
				}
			}
		})
	}
	for alias, canonical := range aliases {
		res := runBinary(t, append(strings.Fields(alias), "--help")...)
		if res.Code != 0 {
			t.Errorf("the alias %q exited %d on --help: %s", alias, res.Code, res.Stderr)
		}
		for _, flag := range commands[canonical].flags {
			if !strings.Contains(res.Stdout, flag) {
				t.Errorf("the alias %q does not offer %s of %q", alias, flag, canonical)
			}
		}
	}
}

// The commands that resolve the entry manifest take --config, --source and
// --stack. Other commands are not pinned either way.
func TestTheCommandsThatResolveTheManifestTakeTheManifestFlags(t *testing.T) {
	paths := []string{
		"init", "lock", "fetch", "plan", "render", "sync", "status", "workflow show",
		"memory index", "memory anchor", "memory audit", "memory lint", "memory show",
		"memory search", "memory stats", "memory hits fold", "memory candidates", "memory curate",
	}
	for _, path := range paths {
		res := runBinary(t, append(strings.Fields(path), "--help")...)
		if res.Code != 0 {
			t.Fatalf("%s --help exited %d: %s", path, res.Code, res.Stderr)
		}
		for _, flag := range []string{"--config", "--source", "--stack"} {
			if !strings.Contains(res.Stdout, flag) {
				t.Errorf("%s --help does not name %s:\n%s", path, flag, res.Stdout)
			}
		}
	}
}

// A flag's value kind is observable through what a bad value does: the command
// line is refused, non-zero, before the command runs.
func TestABadFlagValueIsRefused(t *testing.T) {
	for _, args := range [][]string{
		{"pr", "wait", "owner/repo#1", "--poll", "soon"},
		{"pr", "wait", "owner/repo#1", "--cap", "forever"},
		{"code-review", "run", "--timeout", "soon"},
		{"memory", "curate", "--timeout", "soon"},
		{"code-review", "register", "--app-id", "abc"},
	} {
		res := runBinary(t, args...)
		if res.Code == 0 {
			t.Errorf("agtk %s accepted a bad value", strings.Join(args, " "))
		}
		if res.Stderr == "" {
			t.Errorf("agtk %s refused a bad value without saying so", strings.Join(args, " "))
		}
		if res.Stdout != "" {
			t.Errorf("agtk %s wrote to stdout on a bad value: %q", strings.Join(args, " "), res.Stdout)
		}
	}
}

// --files takes a comma-separated list or repeats, and the two name the same query.
func TestMemorySearchFilesSplitsOnCommasThroughTheBinary(t *testing.T) {
	work := searchProject(t)
	graph := "internal/resolver/graph.go"
	types := "internal/lockfile/types.go"

	comma := runBinaryIn(t, work, "", "memory", "search", "--json", "--files", graph+","+types)
	repeated := runBinaryIn(t, work, "", "memory", "search", "--json", "--files", graph, "--files", types)
	if comma.Code != 0 || repeated.Code != 0 {
		t.Fatalf("search failed: %q / %q", comma.Stderr, repeated.Stderr)
	}
	if comma.Stdout != repeated.Stdout {
		t.Errorf("a comma list and repeated --files differ:\n%s\nvs\n%s", comma.Stdout, repeated.Stdout)
	}
	for _, name := range []string{"pins-shas", "never-read"} {
		if !strings.Contains(comma.Stdout, name) {
			t.Errorf("the comma list did not reach %s:\n%s", name, comma.Stdout)
		}
	}
}
