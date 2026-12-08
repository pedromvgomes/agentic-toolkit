package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// The default is held to the same validation every consumer's manifest is. A
// default that could not itself pass would be a rule the toolkit does not
// follow.
func TestTheEmbeddedDefaultParses(t *testing.T) {
	m, err := review.DefaultManifest()
	if err != nil {
		t.Fatalf("DefaultManifest: %v", err)
	}
	if err := review.CheckCapabilities("<built-in default>", m); err != nil {
		t.Errorf("CheckCapabilities: %v", err)
	}
}

// The default escalates from one reviewer to that reviewer with a security
// reviewer beside it, on either provider. Escalation picks the costlier
// target, so the secured panels have to cost more than the defaults they
// raise from, or "rules only raise" is a sentence rather than a property.
func TestTheDefaultPanelsAreOrderedByCost(t *testing.T) {
	m, err := review.DefaultManifest()
	if err != nil {
		t.Fatalf("DefaultManifest: %v", err)
	}
	want := map[string]int{"default": 1, "secured": 2}
	if len(m.Panels) != 2*len(want) {
		t.Errorf("the default declares %d panels, want %d", len(m.Panels), 2*len(want))
	}
	for name, cost := range want {
		for _, panel := range []string{name, name + "-codex"} {
			if got := m.Panels[panel].Cost(); got != cost {
				t.Errorf("%s costs %d, want %d", panel, got, cost)
			}
		}
	}
}

// The default review is its reviewers' findings, unweighed: weighing them is
// the fixer's job. The manifest declares no judge and no validator, no panel
// declares either or validates, and none runs an attacker, a quorum or a solo
// reviewer.
func TestTheDefaultReviewHasNoJudgeValidatorOrAttacker(t *testing.T) {
	m, err := review.DefaultManifest()
	if err != nil {
		t.Fatalf("DefaultManifest: %v", err)
	}
	if m.Judge != nil || m.Validator != nil {
		t.Errorf("the default declares judge %+v and validator %+v, want neither", m.Judge, m.Validator)
	}
	for name, panel := range m.Panels {
		if m.EffectiveJudge(name) != nil || m.EffectiveValidator(name) != nil {
			t.Errorf("%s resolves a judge or a validator", name)
		}
		if !panel.OptsOutOfValidation() {
			t.Errorf("%s does not set validate: false", name)
		}
		for _, ctx := range review.Contexts {
			if panel.ValidatesIn(ctx) {
				t.Errorf("%s validates in the %s context", name, ctx)
			}
		}
		if panel.EffectiveQuorum() != 1 || len(panel.Solo) != 0 {
			t.Errorf("%s runs quorum %d with solo %v, want one instance of each reviewer", name, panel.EffectiveQuorum(), panel.Solo)
		}
		for _, reviewer := range panel.Reviewers {
			if m.Reviewers[reviewer].Prompt.Name == "attacker" {
				t.Errorf("%s runs the attacker %s", name, reviewer)
			}
		}
	}
}

// A fallback exists for a provider that blocks a run, so a fallback sharing
// any provider with the panel it stands in for would only meet the block
// again. Every default panel falls back to its twin on the other provider.
func TestEveryDefaultPanelFallsBackToAnotherProvider(t *testing.T) {
	m, err := review.DefaultManifest()
	if err != nil {
		t.Fatalf("DefaultManifest: %v", err)
	}
	providers := func(panel review.Panel) map[string]bool {
		seen := map[string]bool{}
		for _, reviewer := range panel.Reviewers {
			seen[m.Reviewers[reviewer].Provider] = true
		}
		return seen
	}
	for name, panel := range m.Panels {
		fallback, ok := m.Panels[panel.Fallback]
		if !ok {
			t.Errorf("%s falls back to %q, which the default does not declare", name, panel.Fallback)
			continue
		}
		if fallback.Fallback != name {
			t.Errorf("%s falls back to %s, which falls back to %s rather than to %s", name, panel.Fallback, fallback.Fallback, name)
		}
		theirs := providers(fallback)
		for provider := range providers(panel) {
			if theirs[provider] {
				t.Errorf("%s and its fallback %s both run on %s", name, panel.Fallback, provider)
			}
		}
	}
}

// The codex CLI refuses a bare family name such as `sol` on a ChatGPT account,
// so a default codex reviewer named that way never runs. Each one is named by
// its full `gpt-` id, and runs at the tier of its Claude twin, the reviewer
// whose name it carries without `-codex`: Fable pairs with astra, Opus with
// sol, Sonnet with terra and Haiku with luna.
func TestEveryDefaultCodexReviewerIsAFullIDAtItsClaudeTwinsTier(t *testing.T) {
	m, err := review.DefaultManifest()
	if err != nil {
		t.Fatalf("DefaultManifest: %v", err)
	}
	pairing := map[string]string{"fable": "astra", "opus": "sol", "sonnet": "terra", "haiku": "luna"}
	fullID := regexp.MustCompile(`^gpt-[0-9][0-9.]*-([a-z]+)$`)
	codex := 0
	for name, reviewer := range m.Reviewers {
		if reviewer.Provider != "codex" {
			continue
		}
		codex++
		match := fullID.FindStringSubmatch(reviewer.Model)
		if match == nil {
			t.Errorf("%s names codex model %q, want a full gpt-<version>-<family> id", name, reviewer.Model)
			continue
		}
		twinName, ok := strings.CutSuffix(name, "-codex")
		twin, declared := m.Reviewers[twinName]
		if !ok || !declared || twin.Provider != "claudecode" {
			t.Errorf("%s has no Claude twin named %q", name, twinName)
			continue
		}
		tier := ""
		for claude := range pairing {
			if strings.Contains(twin.Model, claude) {
				tier = claude
			}
		}
		if tier == "" {
			t.Errorf("%s's twin %s runs %q, which names no tier in the pairing", name, twinName, twin.Model)
			continue
		}
		if match[1] != pairing[tier] {
			t.Errorf("%s runs the %s family beside its %s twin %s, want %s", name, match[1], tier, twinName, pairing[tier])
		}
	}
	if codex == 0 {
		t.Error("the default declares no codex reviewer")
	}
}

// This repository's own manifest replaces the default whole, so the panels it
// runs are the built-in ones only as long as it says so. It parses, and every
// panel it declares staffs the same reviewers at the same quorum, solo and
// fallback as the built-in panel of the same name.
func TestTheRepositorysOwnManifestRunsTheBuiltInPanels(t *testing.T) {
	builtin, err := review.DefaultManifest()
	if err != nil {
		t.Fatalf("DefaultManifest: %v", err)
	}
	own, err := review.ParseFile(filepath.Join("..", "..", "..", "..", "..", review.ManifestRelPath))
	if err != nil {
		t.Fatalf("the repository's own manifest does not parse: %v", err)
	}
	if len(own.Panels) != len(builtin.Panels) {
		t.Errorf("the repository declares %d panels, the built-in default %d", len(own.Panels), len(builtin.Panels))
	}
	for name, want := range builtin.Panels {
		got, ok := own.Panels[name]
		if !ok {
			t.Errorf("the repository's manifest has no %s panel", name)
			continue
		}
		if strings.Join(got.Reviewers, ",") != strings.Join(want.Reviewers, ",") ||
			strings.Join(got.Solo, ",") != strings.Join(want.Solo, ",") ||
			got.EffectiveQuorum() != want.EffectiveQuorum() || got.Fallback != want.Fallback {
			t.Errorf("%s: the repository runs %+v, the built-in default %+v", name, got, want)
		}
		for _, reviewer := range want.Reviewers {
			if own.Reviewers[reviewer] != builtin.Reviewers[reviewer] {
				t.Errorf("%s: reviewer %s is %+v here and %+v in the built-in default",
					name, reviewer, own.Reviewers[reviewer], builtin.Reviewers[reviewer])
			}
		}
	}
}

// A misspelled builtin prompt is a reviewer that would start with no
// instructions and answer anyway, so it is refused when the manifest is read.
func TestAMisspelledBuiltinPromptIsRefused(t *testing.T) {
	err := refuse(t, strings.Replace(complete, "builtin:correctness", "builtin:corectness", 1))

	if !review.IsKind(err, review.ErrInvalidPrompt) {
		t.Fatalf("kind = %v, want invalid_prompt", err)
	}
	for _, want := range []string{"corectness", "unified, correctness, security"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
}

// A repo-local prompt is resolved against the manifest's own directory, so a
// manifest and the prompts it names travel as one tree — which is what lets
// agtk read both from the base ref and a branch rewrite neither.
func TestARepoPromptStaysInsideTheManifestDirectory(t *testing.T) {
	for _, bad := range []string{"./../../etc/passwd", "./prompts/../../../x.md"} {
		t.Run(bad, func(t *testing.T) {
			err := refuse(t, strings.Replace(complete, "./prompts/perf.md", bad, 1))
			if !strings.Contains(err.Error(), ".agentic-toolkit/code-review") {
				t.Errorf("error = %q, want it to name the directory the path must stay inside", err)
			}
		})
	}
}

// Two forms and no third: a bare name would have to be resolved against
// something, and the lookup order would silently decide which body a reviewer
// got.
func TestABarePromptNameIsRefused(t *testing.T) {
	err := refuse(t, strings.Replace(complete, "builtin:correctness", "correctness", 1))

	if !strings.Contains(err.Error(), "neither `builtin:<name>` nor a path starting with `./`") {
		t.Errorf("error = %q", err)
	}
}

// A base ref that declares no manifest is the embedded default's case.
func TestLoadAtRefFallsBackWhenTheRefDeclaresNoManifest(t *testing.T) {
	r := newRepo(t)
	r.write("seed.txt", "x\n")
	rev := r.commit("base")

	m, path, builtin, err := review.LoadAtRef(r.dir, rev)
	if err != nil {
		t.Fatalf("LoadAtRef: %v", err)
	}
	if !builtin || path != "" {
		t.Errorf("LoadAtRef = (path %q, builtin %v), want the embedded default", path, builtin)
	}
	if m == nil || !m.Builtin {
		t.Error("the fallback manifest should be marked built-in")
	}
}

// A ref that does not resolve is a failure, not a repo declaring no manifest.
// Collapsing the two would quietly review an unfetched base under the default
// instead of the repo's own rules.
func TestLoadAtRefRefusesARefThatDoesNotResolve(t *testing.T) {
	r := newRepo(t)
	r.write("seed.txt", "x\n")
	r.commit("base")

	_, _, builtin, err := review.LoadAtRef(r.dir, "0000000000000000000000000000000000000001")
	if err == nil {
		t.Fatalf("LoadAtRef accepted a ref that does not exist (builtin=%v)", builtin)
	}
	if !strings.Contains(err.Error(), "resolve") {
		t.Errorf("error = %q, want it to say the ref could not be resolved", err)
	}
}

// A manifest at the path ManifestDir replaced is a refusal, not a repo
// declaring none. Reviewing it under the embedded default would swap the
// panels, the judge and the approval floor for the toolkit's own, and the
// only outward sign would be a `builtin` flag nothing reads as an error.
func TestLoadRefusesAManifestLeftAtTheLegacyPath(t *testing.T) {
	r := newRepo(t)
	r.write(review.LegacyManifestDir+"/manifest.yaml", complete)

	_, _, builtin, err := review.Load(r.dir)
	if err == nil {
		t.Fatalf("Load accepted a repo whose only manifest is at the legacy path (builtin=%v)", builtin)
	}
	if !review.IsKind(err, review.ErrLegacyManifestDir) {
		t.Errorf("error kind = %v, want ErrLegacyManifestDir (%q)", err, err)
	}
	if !strings.Contains(err.Error(), review.ManifestDir) {
		t.Errorf("error = %q, want it to name where the manifest belongs", err)
	}
}

// At a ref the older path is read rather than refused. A ref is history and
// `git mv` cannot reach it, so a refusal would name a remedy that does not
// exist — and the base of the very change that moves the manifest is always
// the older layout, which would make that change unreviewable.
func TestLoadAtRefReadsAManifestAtTheLegacyPath(t *testing.T) {
	r := newRepo(t)
	r.write(review.LegacyManifestDir+"/manifest.yaml", complete)
	rev := r.commit("base")

	m, path, builtin, err := review.LoadAtRef(r.dir, rev)
	if err != nil {
		t.Fatalf("LoadAtRef: %v", err)
	}
	if builtin || m == nil {
		t.Fatalf("LoadAtRef = (builtin %v), want the manifest the ref declares", builtin)
	}
	if !strings.Contains(path, review.LegacyManifestRelPath) {
		t.Errorf("path = %q, want the legacy manifest", path)
	}
	// Prompt bodies sit beside the manifest that names them, so the directory
	// travels with it.
	if m.Dir != review.LegacyManifestDir {
		t.Errorf("Dir = %q, want %q", m.Dir, review.LegacyManifestDir)
	}
}

// A repo that has moved its manifest and left the old copy behind is reviewed
// by the one agtk reads, not refused: the legacy path is consulted only when
// the current one holds nothing.
func TestTheCurrentPathWinsOverALeftoverLegacyCopy(t *testing.T) {
	r := newRepo(t)
	r.write(review.ManifestDir+"/manifest.yaml", complete)
	r.write(review.LegacyManifestDir+"/manifest.yaml", "version: 1\npanels: [not, a, map]\n")
	rev := r.commit("base")

	for _, tc := range []struct {
		name string
		load func() (*review.Manifest, string, bool, error)
	}{
		{"worktree", func() (*review.Manifest, string, bool, error) { return review.Load(r.dir) }},
		{"ref", func() (*review.Manifest, string, bool, error) { return review.LoadAtRef(r.dir, rev) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, path, builtin, err := tc.load()
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if builtin || m == nil {
				t.Errorf("load = (builtin %v), want the repo's own manifest", builtin)
			}
			if !strings.Contains(path, review.ManifestDir) {
				t.Errorf("path = %q, want the current manifest directory", path)
			}
			if m.Dir != review.ManifestDir {
				t.Errorf("Dir = %q, want %q", m.Dir, review.ManifestDir)
			}
		})
	}
}

// A manifest that is git-ignored is absent at every ref, so the fallback would
// review the repo under the toolkit's panels, judge and approval floor forever
// while a manifest sits in the tree saying otherwise. Nothing else in a posted
// review says which roster ran, so the repo has no way to notice.
func TestLoadAtRefRefusesAManifestGitIgnoreKeepsOutOfEveryRef(t *testing.T) {
	r := newRepo(t)
	r.write(".gitignore", "/.agentic-toolkit/\n")
	r.write(review.ManifestRelPath, complete)
	rev := r.commit("base")

	_, _, builtin, err := review.LoadAtRef(r.dir, rev)
	if err == nil {
		t.Fatalf("LoadAtRef accepted an ignored manifest (builtin=%v)", builtin)
	}
	if !review.IsKind(err, review.ErrIgnoredManifest) {
		t.Fatalf("kind = %v, want ignored_manifest", err)
	}
	for _, want := range []string{review.ManifestRelPath, "ignored"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
}

// The branch that writes a repo's first manifest has it on disk and absent
// from the base, which is indistinguishable from the ignored case by presence
// alone. Only the ignore rule separates a mistake from this, and refusing here
// would make adopting a manifest impossible.
func TestLoadAtRefFallsBackForAManifestMerelyAbsentFromTheBase(t *testing.T) {
	r := newRepo(t)
	r.write("seed.txt", "x\n")
	rev := r.commit("base")
	r.write(review.ManifestRelPath, complete)

	_, path, builtin, err := review.LoadAtRef(r.dir, rev)
	if err != nil {
		t.Fatalf("LoadAtRef: %v", err)
	}
	if !builtin || path != "" {
		t.Errorf("LoadAtRef = (path %q, builtin %v), want the embedded default", path, builtin)
	}
}

// GIT_LITERAL_PATHSPECS is inherited from whoever ran agtk, and check-ignore
// rejects it outright rather than ignoring it. A machine that exports it would
// otherwise make every ignore check unanswerable, and the answer that costs
// nothing to produce is the one that reviews under the wrong roster.
func TestAnIgnoredManifestIsStillRefusedUnderLiteralPathspecs(t *testing.T) {
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")

	r := newRepo(t)
	r.write(".gitignore", "/.agentic-toolkit/\n")
	r.write(review.ManifestRelPath, complete)
	rev := r.commit("base")

	_, _, builtin, err := review.LoadAtRef(r.dir, rev)
	if err == nil {
		t.Fatalf("LoadAtRef accepted an ignored manifest (builtin=%v)", builtin)
	}
	// Both refusals carry ErrIgnoredManifest, so only the message separates
	// "this manifest is ignored" from "git could not say" — and it is the
	// second that an unscrubbed variable would produce here.
	if !strings.Contains(err.Error(), "is ignored by git") {
		t.Errorf("error = %q, want the refusal that identified the manifest as ignored", err)
	}
}

// An ignore status git could not report is not "not ignored". Collapsing the
// two puts the unknown answer on the path that stays silent, which is the
// failure the whole check exists to close.
func TestLoadAtRefRefusesWhenTheIgnoreStatusCannotBeDetermined(t *testing.T) {
	r := newRepo(t)
	r.write("seed.txt", "x\n")
	rev := r.commit("base")
	// Absent from the base and present on disk: the shape a branch adopting
	// its first manifest has, which is the one case the ignore rule is what
	// tells apart. Without an answer, it cannot be told apart.
	r.write(review.ManifestRelPath, complete)

	stubGitThatCannotAnswerCheckIgnore(t)

	_, _, builtin, err := review.LoadAtRef(r.dir, rev)
	if err == nil {
		t.Fatalf("LoadAtRef fell back to the default on an unknown ignore status (builtin=%v)", builtin)
	}
	if !review.IsKind(err, review.ErrIgnoredManifest) {
		t.Fatalf("kind = %v, want ignored_manifest", err)
	}
}

// stubGitThatCannotAnswerCheckIgnore puts a git on PATH that fails only
// check-ignore and delegates everything else, so the one answer under test is
// unavailable while the rest of the loader still works.
func stubGitThatCannotAnswerCheckIgnore(t *testing.T) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git on PATH")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "git")
	body := "#!/bin/sh\nif [ \"$1\" = check-ignore ]; then exit 128; fi\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(stub, []byte(body), 0o700); err != nil { // #nosec G306 -- test stub must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A repo part-way through the move has a manifest at the current path and a
// leftover under the old one, which the rendered tree's blanket rule ignores.
// The reachable manifest is what governs: refusing over the leftover would
// name the move as the remedy to a repo that has already made it.
func TestLoadAtRefIgnoresALegacyLeftoverBesideAReachableManifest(t *testing.T) {
	r := newRepo(t)
	r.write("seed.txt", "x\n")
	rev := r.commit("base")
	r.write(".gitignore", "/.agents/\n")
	r.write(review.ManifestRelPath, complete)
	r.write(review.LegacyManifestRelPath, complete)

	_, path, builtin, err := review.LoadAtRef(r.dir, rev)
	if err != nil {
		t.Fatalf("LoadAtRef refused a repo whose current manifest is reachable: %v", err)
	}
	if !builtin || path != "" {
		t.Errorf("LoadAtRef = (path %q, builtin %v), want the embedded default", path, builtin)
	}
}

// A manifest path that cannot be stat'd is not a path that is not there.
// Treating the two alike puts one more unanswerable question on the silent
// path, which is the failure the ignore check exists to close.
func TestLoadAtRefRefusesAManifestPathItCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	r := newRepo(t)
	r.write("seed.txt", "x\n")
	rev := r.commit("base")
	r.write(review.ManifestRelPath, complete)

	// Unreadable parent: stat on the manifest fails with a permission error
	// rather than with "not there".
	parent := filepath.Join(r.dir, filepath.FromSlash(review.ManifestDir))
	if err := os.Chmod(parent, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o750) })

	_, _, builtin, err := review.LoadAtRef(r.dir, rev)
	if err == nil {
		t.Fatalf("LoadAtRef fell back to the default on an unreadable manifest path (builtin=%v)", builtin)
	}
	if !review.IsKind(err, review.ErrIO) {
		t.Fatalf("kind = %v, want io", err)
	}
}

// The blanket rule covering a rendered tree makes this the likeliest shape of
// the mistake: a manifest never moved out of `.agents/`, ignored by a rule
// aimed at the adapter's output. Its remedy is the move rather than an
// ignore-rule edit, so the refusal has to say so.
func TestLoadAtRefRefusesAnIgnoredManifestAtTheLegacyPath(t *testing.T) {
	r := newRepo(t)
	r.write(".gitignore", "/.agents/\n")
	r.write(review.LegacyManifestRelPath, complete)
	rev := r.commit("base")

	_, _, builtin, err := review.LoadAtRef(r.dir, rev)
	if err == nil {
		t.Fatalf("LoadAtRef accepted an ignored legacy manifest (builtin=%v)", builtin)
	}
	if !review.IsKind(err, review.ErrIgnoredManifest) {
		t.Fatalf("kind = %v, want ignored_manifest", err)
	}
	for _, want := range []string{
		review.LegacyManifestRelPath,
		"git mv " + review.LegacyManifestDir + " " + review.ManifestDir,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to name %q", err, want)
		}
	}
}

// A manifest that names `conventions:` is refused rather than read past, and
// the refusal names where a review's rules live. Read past, the repo's reviews
// would run with none of the rules it believes it named.
func TestLoadRefusesAManifestNamingConventions(t *testing.T) {
	r := newRepo(t)
	r.write(review.ManifestRelPath, complete+"conventions: [\"docs/RULES.md\"]\n")

	_, _, _, err := review.Load(r.dir)
	assertConventionsRefused(t, err)
}

// The refusal holds at a ref too: a base ref whose manifest names
// `conventions:` would otherwise review the change with none of the rules it
// lists.
func TestLoadAtRefRefusesAManifestNamingConventions(t *testing.T) {
	r := newRepo(t)
	r.write(review.ManifestRelPath, complete+"conventions: [\"docs/RULES.md\"]\n")
	rev := r.commit("base")

	_, _, _, err := review.LoadAtRef(r.dir, rev)
	assertConventionsRefused(t, err)
}

func assertConventionsRefused(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("a manifest naming conventions: was accepted")
	}
	if !review.IsKind(err, review.ErrRetiredField) {
		t.Errorf("error kind = %v, want ErrRetiredField", err)
	}
	if !strings.Contains(err.Error(), review.NotesDir) || !strings.Contains(err.Error(), "include:") {
		t.Errorf("error = %q, want it to name the notes directory and include:", err)
	}
}
