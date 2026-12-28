package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestStatus_FullyClean: config + lockfile + cache + render are all in
// sync. Status reports clean and exits 0.
func TestStatus_FullyClean(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)

	if _, _, err := runCLI(t, work, "fetch", "--cache", cache); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v", err)
	}

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err != nil {
		t.Fatalf("status on clean state: %v", err)
	}
	if !strings.Contains(stdout, "ok") {
		t.Errorf("expected 'ok' in clean status output: %q", stdout)
	}
}

// TestStatus_MissingLockfile: bucket 1 surfaces the missing lockfile;
// status exits non-zero.
func TestStatus_MissingLockfile(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatal("expected non-zero exit when lockfile is missing")
	}
	if !strings.Contains(stdout, "lock") {
		t.Errorf("status output should hint at running `agtk lock`: %q", stdout)
	}
}

// TestStatus_MissingCache: lockfile present but the cache is empty —
// bucket 2 surfaces the missing source.
func TestStatus_MissingCache(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatal("expected non-zero exit when cache is empty")
	}
	if !strings.Contains(stdout, "agtk fetch") {
		t.Errorf("status output should hint at running `agtk fetch`: %q", stdout)
	}
}

// TestStatus_RenderDrift: cache and lockfile are clean, but a tracked
// rendered file has been modified — bucket 3 picks it up.
func TestStatus_RenderDrift(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)

	if _, _, err := runCLI(t, work, "fetch", "--cache", cache); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v", err)
	}

	// Tamper with a rendered file.
	skill := filepath.Join(work, ".claude/skills/foo/SKILL.md")
	if err := os.WriteFile(skill, []byte("user-edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatal("expected non-zero exit on render drift")
	}
	if !strings.Contains(stdout, "would update") && !strings.Contains(stdout, "skills/foo/SKILL.md") {
		t.Errorf("status should call out the modified skill: %q", stdout)
	}
}

// TestStatus_SourceStack_ConfigVsLockfileDrift: with --stack there is no
// entry manifest whose `stacks:` could be checked, so the named stack's own
// external sources are — both the ones it extends and the ones its
// per-category entries name. Either pinned to a ref the lockfile does not
// hold is drift.
func TestStatus_SourceStack_ConfigVsLockfileDrift(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/primary")

	cases := []struct {
		name string
		body string
	}{
		{
			name: "extends",
			body: "description: Extends an external stack.\nextends:\n  - " + url + "/.agentic-toolkit/catalog/stacks/default.yaml@main\n",
		},
		{
			name: "category entry",
			body: "description: Names an external skill.\nskills:\n  - " + url + "/.agentic-toolkit/catalog/skills/foo@main\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := t.TempDir()
			if err := copyTree("testdata/primary", source); err != nil {
				t.Fatalf("copy source tree: %v", err)
			}
			writeFile(t, filepath.Join(source, ".agentic-toolkit", "catalog", "stacks", "drifted.yaml"), tc.body)

			work := t.TempDir()
			cache := t.TempDir()
			// The lockfile pins the same source at a different ref, so the
			// stack's pin is genuinely unresolvable from it.
			writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "other", sha)

			stdout, _, err := runCLI(t, work, "--source", source, "--stack", "drifted", "status", "--cache", cache, "--json")
			if err == nil {
				t.Fatal("expected non-zero exit when the named stack's source is not pinned")
			}
			var got map[string]any
			if jerr := json.Unmarshal([]byte(stdout), &got); jerr != nil {
				t.Fatalf("parse json: %v\n%s", jerr, stdout)
			}
			drift, ok := got["drift"].(map[string]any)
			if !ok {
				t.Fatalf("drift field missing or wrong type: %v", got["drift"])
			}
			lines, ok := drift["config_vs_lockfile"].([]any)
			if !ok || len(lines) == 0 {
				t.Fatalf("config_vs_lockfile = %v, want the unpinned source; output=%s", drift["config_vs_lockfile"], stdout)
			}
			if first, _ := lines[0].(string); !strings.Contains(first, url) || !strings.Contains(first, "not pinned") {
				t.Errorf("drift line = %q, want the unpinned source %s", first, url)
			}
		})
	}
}

// TestStatus_JSON: the --json output has the expected schema.
func TestStatus_JSON(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)
	if _, _, err := runCLI(t, work, "fetch", "--cache", cache); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v", err)
	}

	stdout, _, err := runCLI(t, work, "status", "--cache", cache, "--json")
	if err != nil {
		t.Fatalf("status --json on clean: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("parse json: %v\n%s", err, stdout)
	}
	if got["version"] != float64(1) {
		t.Errorf("version = %v, want 1", got["version"])
	}
	if got["clean"] != true {
		t.Errorf("clean = %v, want true; output=%s", got["clean"], stdout)
	}
	drift, ok := got["drift"].(map[string]any)
	if !ok {
		t.Fatalf("drift field missing or wrong type: %v", got["drift"])
	}
	for _, key := range []string{"config_vs_lockfile", "lockfile_vs_cache", "render"} {
		if _, ok := drift[key]; !ok {
			t.Errorf("drift.%s missing", key)
		}
	}
}

// A render gives each platform only what is meant for it, so status compares
// Claude's files with that: a Codex-only skill is no drift, whether it stands
// alone or displaces one Claude keeps.
func TestStatusIsCleanAfterRenderingACodexOnlySkill(t *testing.T) {
	// The fixture's stack ships a skill named foo for every platform.
	for skill, shared := range map[string]bool{"extra": false, "foo": true} {
		t.Run(skill, func(t *testing.T) {
			work, cache, _, _ := withWorkdir(t)
			writeFile(t, filepath.Join(work, ".agentic-toolkit", "definitions", "skills", skill, "SKILL.md"),
				"---\ndescription: Codex only.\nplatforms: [codex]\n---\n\nCodex body.\n")

			if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
				t.Fatalf("render: %v", err)
			}
			if _, err := os.Stat(filepath.Join(work, ".claude", "skills", skill, "SKILL.md")); (err == nil) != shared {
				t.Fatalf("Claude has the skill = %v, want %v", err == nil, shared)
			}
			if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
				t.Errorf("status after a render: %v\n%s", err, stdout)
			}
		})
	}
}

// Status compares each platform's rendered files with the plan, and says which
// platform a Codex path belongs to.
func TestStatusReportsRenderDriftPerPlatform(t *testing.T) {
	for _, platforms := range [][]string{{"codex"}, {"claude", "codex"}} {
		claude := len(platforms) == 2
		// both pairs the line each platform prints for one definition.
		both := func(claudeLine, codexLine string) []string {
			if claude {
				return []string{claudeLine, codexLine}
			}
			return []string{codexLine}
		}
		for _, c := range []struct {
			name string
			// drift changes a freshly rendered project.
			drift func(t *testing.T, work, cache string)
			want  []string
		}{
			{name: "just rendered", drift: func(*testing.T, string, string) {}, want: []string{}},
			{
				name: "edited",
				drift: func(t *testing.T, work, _ string) {
					writeFile(t, filepath.Join(work, ".agents/skills/foo/SKILL.md"), "edited\n")
				},
				want: []string{"codex: would update .agents/skills/foo/SKILL.md"},
			},
			{
				name: "deleted",
				drift: func(t *testing.T, work, _ string) {
					if err := os.Remove(filepath.Join(work, ".agents/skills/foo/SKILL.md")); err != nil {
						t.Fatal(err)
					}
				},
				want: []string{"codex: tracked file missing on disk: .agents/skills/foo/SKILL.md"},
			},
			{
				name: "not yet rendered",
				drift: func(t *testing.T, work, _ string) {
					writeFile(t, filepath.Join(work, ".agentic-toolkit/definitions/skills/bar/SKILL.md"),
						"---\ndescription: Bar.\n---\n\nBar body.\n")
				},
				want: both("would write skills/bar/SKILL.md", "codex: would write .agents/skills/bar/SKILL.md"),
			},
			{
				name: "stale",
				drift: func(t *testing.T, work, cache string) {
					local := filepath.Join(work, ".agentic-toolkit/definitions/skills/bar")
					writeFile(t, filepath.Join(local, "SKILL.md"), "---\ndescription: Bar.\n---\n\nBar body.\n")
					if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
						t.Fatalf("render: %v", err)
					}
					if err := os.RemoveAll(local); err != nil {
						t.Fatal(err)
					}
				},
				want: both("would remove skills/bar/SKILL.md", "codex: would remove .agents/skills/bar/SKILL.md"),
			},
		} {
			t.Run(strings.Join(platforms, "+")+"/"+c.name, func(t *testing.T) {
				work, cache, url, _ := withWorkdir(t)
				writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
					"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nplatforms: ["+strings.Join(platforms, ", ")+"]\n")
				if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
					t.Fatalf("render: %v", err)
				}
				c.drift(t, work, cache)

				stdout, _, err := runCLI(t, work, "status", "--cache", cache, "--json")
				if (err == nil) != (len(c.want) == 0) {
					t.Errorf("status error = %v with drift %q", err, c.want)
				}
				var got struct {
					Drift struct {
						Render []string `json:"render"`
					} `json:"drift"`
				}
				if err := json.Unmarshal([]byte(stdout), &got); err != nil {
					t.Fatalf("parse status: %v\n%s", err, stdout)
				}
				if !reflect.DeepEqual(got.Drift.Render, c.want) {
					t.Errorf("render drift = %q, want %q", got.Drift.Render, c.want)
				}
			})
		}
	}
}

// Status reads no Codex file through a link that leaves the project, and says
// which path it refused.
func TestStatusReportsACodexPathLinkedOutside(t *testing.T) {
	work, cache := codexOnlyWorkdir(t)
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v", err)
	}
	outside := t.TempDir()
	if err := os.RemoveAll(filepath.Join(work, ".agents/skills")); err != nil {
		t.Fatal(err)
	}
	symlinkAt(t, work, ".agents/skills", outside)

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatalf("status exited 0 over a link leaving the project: %q", stdout)
	}
	want := "- diff: codex: " + filepath.Join(work, ".agents/skills/foo/SKILL.md") + " leads outside the project"
	if !strings.Contains(stdout, want) {
		t.Errorf("status = %q, want %q", stdout, want)
	}
}

// Where CLAUDE.md is a link to AGENTS.md both platforms write one file, and it
// is settled after a render whatever order the manifest names them in.
func TestStatusIsCleanWhereClaudeMDLinksToAgentsMD(t *testing.T) {
	for _, platforms := range []string{"claude, codex", "codex, claude"} {
		t.Run(platforms, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks: []\nplatforms: ["+platforms+"]\n")
			writeFile(t, filepath.Join(work, ".agentic-toolkit", "definitions", "instructions", "x.md"), "---\nname: x\ndescription: d\n---\nbody\n")
			writeFile(t, filepath.Join(work, "AGENTS.md"), "")
			symlinkAt(t, work, "CLAUDE.md", "AGENTS.md")
			cache := t.TempDir()
			if _, _, err := runCLI(t, work, "lock", "--cache", cache); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"render", "--force"}, {"status"}, {"render"}, {"status"}} {
				if out, _, err := runCLI(t, work, append(args, "--cache", cache)...); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, out)
				}
			}
			if got := readFile(t, filepath.Join(work, "AGENTS.md")); !strings.Contains(got, "body") {
				t.Errorf("AGENTS.md = %q", got)
			}
		})
	}
}

// One platform's refusal does not hide what is known of the other.
func TestStatusReportsOnePlatformsDriftBesideTheOthersFailure(t *testing.T) {
	for _, c := range []struct{ broken, edited, drift, failure string }{
		{".agents/skills", ".claude/skills/foo/SKILL.md", "  - would update skills/foo/SKILL.md\n", "  - diff: codex: "},
		{".claude/skills", ".agents/skills/foo/SKILL.md", "  - codex: would update .agents/skills/foo/SKILL.md\n", "  - diff: claude: "},
	} {
		t.Run(c.broken, func(t *testing.T) {
			work, cache, url, _ := withWorkdir(t)
			writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
				"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nplatforms: [claude, codex]\n")
			if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
				t.Fatalf("render: %v", err)
			}
			writeFile(t, filepath.Join(work, filepath.FromSlash(c.edited)), "edited")
			symlinkAt(t, work, c.broken, t.TempDir())

			stdout, _, err := runCLI(t, work, "status", "--cache", cache)
			if err == nil || !strings.Contains(stdout, c.drift) || !strings.Contains(stdout, c.failure) {
				t.Errorf("status = %v, want lines %q and %q:\n%s", err, c.drift, c.failure, stdout)
			}
		})
	}
}

// A sidecar can be committed, so the paths it records cannot drive a terminal
// or add lines to the report.
func TestStatusShowsASidecarPathOnOneLine(t *testing.T) {
	work, cache := codexOnlyWorkdir(t)
	writeFile(t, filepath.Join(work, ".agents", ".agtk-manifest.json"), `{"version": 1, "files": {"x\u001b[2J\nok": "h"}}`)

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if want := `  - codex: would remove x\x1b[2J\nok` + "\n"; err == nil || !strings.Contains(stdout, want) {
		t.Errorf("status = %v, want the line %q:\n%q", err, want, stdout)
	}
}
