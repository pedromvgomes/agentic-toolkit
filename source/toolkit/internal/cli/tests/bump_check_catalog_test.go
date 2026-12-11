package tests

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

const catalogSetting = "bump:\n  catalog: .agentic-toolkit/catalog\n"

// catalogConsumer writes a consumer whose entry manifest extends base's
// locked v1.0.0, with extra after its stacks and the published stack files
// in files. The Catalog, .agentic-toolkit/catalog, holds one Definition that makes no
// remote reference.
func catalogConsumer(t *testing.T, base bumpRemote, extra string, files map[string]string, rows ...lockfile.ResolvedSource) string {
	t.Helper()
	files[".agentic-toolkit/catalog/skills/local/SKILL.md"] = bumpSkill("local", "mine")
	return bumpConsumer(t, []string{base.stackRef("v1.0.0")}, extra, files, append([]lockfile.ResolvedSource{base.row()}, rows...)...)
}

// skillRef is a published stack's entry naming skill foo at ref of r.
func skillRef(r *gitfixture.Repo, ref string) string {
	return r.URL() + "/.agentic-toolkit/catalog/skills/foo@" + ref
}

func pinByID(t *testing.T, rep bumpReport, id string) int {
	t.Helper()
	for i, p := range rep.Pins {
		if p.ID == id {
			return i
		}
	}
	var ids []string
	for _, p := range rep.Pins {
		ids = append(ids, p.ID)
	}
	t.Fatalf("no pin %s among %v", id, ids)
	return -1
}

func TestBumpCheckCatalogProposesAnUnlockedTagInAPublishedStack(t *testing.T) {
	base := fooRemote(t)
	r := fooRemote(t)
	cand := r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(r.repo, "v1.0.0") + "\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	if len(rep.Pins) != 2 {
		t.Fatalf("pins = %+v, want the locked base and the unlocked tag", rep.Pins)
	}
	p := rep.Pins[pinByID(t, rep, r.id())]
	if p.Status != "proposed" || p.URL != r.repo.URL() || p.LockedSHA != r.locked || p.CandidateRef != "v1.1.0" || p.CandidateSHA != cand {
		t.Errorf("pin = %+v, want v1.0.0 at %s proposed to v1.1.0 at %s", p, r.locked, cand)
	}
	if !slices.Equal(p.Origins, []string{".agentic-toolkit/catalog/stacks/pub.yaml"}) {
		t.Errorf("origins = %q, want the published stack", p.Origins)
	}

	res := runBumpCheck(t, dir)
	if !strings.Contains(res.stdout, r.id()+": proposed v1.1.0 ("+cand[:12]+")") || !strings.Contains(res.stdout, "2 pins: 1 proposed, 1 unchanged") {
		t.Errorf("the human report does not list the unlocked pin:\n%s", res.stdout)
	}
}

func TestBumpCheckCatalogReportsAnUnlockedBranchInAPublishedStackFloating(t *testing.T) {
	base := fooRemote(t)
	r := gitfixture.New(t)
	r.Commit(bumpAgo(60), "head", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one")})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(r, "main") + "\n",
	})

	rep := bumpCheckJSON(t, dir, 0)
	if p := rep.Pins[pinByID(t, rep, "git:"+r.URL()+"@main")]; p.Status != "floating" {
		t.Errorf("status = %s, want floating", p.Status)
	}
}

func TestBumpCheckCatalogReportsATagInAnotherRepositorysStackUpstreamOnly(t *testing.T) {
	base := fooRemote(t)
	inner := fooRemote(t)
	inner.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	outer := newBumpRemote(t, map[string]string{".agentic-toolkit/catalog/stacks/o.yaml": "extends:\n  - " + inner.stackRef("v1.0.0") + "\n"})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "extends:\n  - " + outer.repo.URL() + "/.agentic-toolkit/catalog/stacks/o.yaml@v1.0.0\n",
	})

	rep := bumpCheckJSON(t, dir, 0)
	p := rep.Pins[pinByID(t, rep, inner.id())]
	if p.Status != "upstream-only" || !hasFlag(p.Flags, "upstream-only") {
		t.Errorf("pin = %s %q, want upstream-only", p.Status, p.Flags)
	}
	if want := outer.repo.URL() + "/.agentic-toolkit/catalog/stacks/o.yaml@v1.0.0"; !slices.Equal(p.Origins, []string{want}) {
		t.Errorf("origins = %q, want %s", p.Origins, want)
	}
	if o := rep.Pins[pinByID(t, rep, outer.id())]; o.Status != "unchanged" {
		t.Errorf("the stack the published one extends = %s, want unchanged", o.Status)
	}
}

func TestBumpCheckCatalogDoesNotReportALockedPinTwice(t *testing.T) {
	base := fooRemote(t)
	base.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(base.repo, "v1.0.0") + "\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	if len(rep.Pins) != 1 || rep.Pins[0].ID != base.id() {
		t.Errorf("pins = %+v, want the locked pin once", rep.Pins)
	}
}

func TestBumpCheckCatalogComparesALockedPinAgainstThePublishedStacksThatReachIt(t *testing.T) {
	r := newBumpRemote(t, map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml":       bumpFooStack,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "one"),
	})
	cand := r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "two")})
	dir := catalogConsumer(t, r, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + r.repo.URL() + "/.agentic-toolkit/catalog/skills/bar@v1.0.0\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	if len(rep.Pins) != 1 {
		t.Fatalf("pins = %+v, want the locked pin once", rep.Pins)
	}
	if p := rep.Pins[0]; p.Status != "proposed" || p.CandidateSHA != cand {
		t.Errorf("pin = %s to %s, want proposed to %s: the published stack's skill changed", p.Status, p.CandidateSHA, cand)
	}
}

func TestBumpCheckCatalogReportsARefLessReferenceFloatingBesideTheUrlsOnlyLockRow(t *testing.T) {
	base := fooRemote(t)
	base.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + base.repo.URL() + "/.agentic-toolkit/catalog/skills/foo\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	p := rep.Pins[pinByID(t, rep, "git:"+base.repo.URL()+"@main")]
	if p.Status != "floating" {
		t.Errorf("ref-less pin = %s, want floating on the default branch", p.Status)
	}
}

func TestBumpCheckCatalogFoldsAPinEveryPublishedStackNames(t *testing.T) {
	base := fooRemote(t)
	r := fooRemote(t)
	r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	entry := "skills:\n  - " + skillRef(r.repo, "v1.0.0") + "\n"
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{".agentic-toolkit/catalog/stacks/a.yaml": entry, ".agentic-toolkit/catalog/stacks/b.yaml": entry})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	if len(rep.Pins) != 2 {
		t.Fatalf("pins = %+v, want the unlocked tag once beside the locked base", rep.Pins)
	}
	p := rep.Pins[pinByID(t, rep, r.id())]
	if p.Status != "proposed" || !slices.Equal(p.Origins, []string{".agentic-toolkit/catalog/stacks/a.yaml", ".agentic-toolkit/catalog/stacks/b.yaml"}) {
		t.Errorf("pin = %s from %q, want proposed from both stacks", p.Status, p.Origins)
	}
}

func TestBumpCheckCatalogReportsAnUnresolvablePinAsAnErrorAndStillReportsTheRest(t *testing.T) {
	base := fooRemote(t)
	r := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(r.repo, "v9.9.9") + "\n",
	})

	rep := bumpCheckJSON(t, dir, 1)
	if p := rep.Pins[pinByID(t, rep, "git:"+r.repo.URL()+"@v9.9.9")]; p.Status != "error" || p.Error == "" {
		t.Errorf("pin = %+v, want an error carrying its cause", p)
	}
	if p := rep.Pins[pinByID(t, rep, base.id())]; p.Status != "unchanged" {
		t.Errorf("the locked pin = %s, want unchanged", p.Status)
	}
}

func TestBumpCheckCatalogReportsAnUnreachableSourceOnlyARemoteStackExtends(t *testing.T) {
	base := fooRemote(t)
	broken := "file://" + filepath.Join(t.TempDir(), "missing.git")
	outer := newBumpRemote(t, map[string]string{".agentic-toolkit/catalog/stacks/o.yaml": "extends:\n  - " + broken + "/.agentic-toolkit/catalog/stacks/x.yaml@v1.0.0\n"})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "extends:\n  - " + outer.repo.URL() + "/.agentic-toolkit/catalog/stacks/o.yaml@v1.0.0\n",
	})

	res := runBumpCheck(t, dir)
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\n%s%s", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout+res.stderr, broken) {
		t.Errorf("the report does not name %s\n%s%s", broken, res.stdout, res.stderr)
	}
}

func TestBumpCheckCatalogFailsWhenAStacksRootIsNotTheCatalog(t *testing.T) {
	base := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "root: lib\nskills:\n  - foo\n",
		"lib/skills/foo/SKILL.md":                  bumpSkill("foo", "one"),
	})

	res := runBumpCheck(t, dir)
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\n%s%s", res.code, res.stdout, res.stderr)
	}
	for _, s := range []string{".agentic-toolkit/catalog/stacks/pub.yaml", `"lib"`, `".agentic-toolkit/catalog"`} {
		if !strings.Contains(res.stderr, s) {
			t.Errorf("stderr does not name %s: %q", s, res.stderr)
		}
	}
}

func TestBumpCheckCatalogSaysWhenTheCatalogContributesNothing(t *testing.T) {
	base := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{})

	res := runBumpCheck(t, dir)
	if res.code != 0 || !strings.Contains(res.stdout, "catalog .agentic-toolkit/catalog: no definition carries a pin (1 scanned)") {
		t.Errorf("exit %d, the report does not say the catalog contributes nothing:\n%s", res.code, res.stdout)
	}
	if json := runBumpCheck(t, dir, "--json"); !strings.Contains(json.stderr, "contributes nothing") {
		t.Errorf("--json does not say the catalog contributes nothing on stderr: %q", json.stderr)
	}
}

func TestBumpCheckCatalogNamesARootStacksFileItSkipped(t *testing.T) {
	base := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		"stacks/deploy.yaml": "{{- if .Values.enabled }}\napiVersion: v1\n{{- end }}\n",
	})

	const want = "stacks/deploy.yaml: skipped (not valid YAML"
	res := runBumpCheck(t, dir)
	if res.code != 0 || !strings.Contains(res.stdout, want) || !strings.Contains(res.stdout, "contributes nothing") {
		t.Errorf("exit %d, the report does not name the skipped file beside the catalog note:\n%s%s", res.code, res.stdout, res.stderr)
	}
	if json := runBumpCheck(t, dir, "--json"); !strings.Contains(json.stderr, want) {
		t.Errorf("--json does not name the skipped file on stderr: %q", json.stderr)
	}
}

func TestBumpCheckCatalogListsARootStacksFileItSkippedInTheJSONBody(t *testing.T) {
	base := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		"stacks/deploy.yaml": "{{- if .Values.enabled }}\napiVersion: v1\n{{- end }}\n",
	})

	res := runBumpCheck(t, dir, "--json")
	var body struct {
		Skipped []struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &body); err != nil {
		t.Fatalf("exit %d, stdout is not one JSON object: %v\n%s", res.code, err, res.stdout)
	}
	if res.code != 0 || len(body.Skipped) != 1 || body.Skipped[0].Path != "stacks/deploy.yaml" ||
		!strings.Contains(body.Skipped[0].Reason, "not valid YAML") {
		t.Errorf("exit %d, skipped = %+v, want stacks/deploy.yaml skipped as not valid YAML\n%s", res.code, body.Skipped, res.stdout)
	}
}

func TestBumpCheckCatalogListsAShadowedRootStacksFileInTheJSONBody(t *testing.T) {
	base := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/new.yaml": "skills:\n  - " + skillRef(base.repo, "v1.0.0") + "\n",
		"stacks/pub.yaml":                          "skills:\n  - " + skillRef(base.repo, "v9.9.9") + "\n",
	})

	res := runBumpCheck(t, dir, "--json")
	var body struct {
		Pins []struct {
			Ref string `json:"ref"`
		} `json:"pins"`
		Skipped []struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &body); err != nil {
		t.Fatalf("exit %d, stdout is not one JSON object: %v\n%s", res.code, err, res.stdout)
	}
	if res.code != 0 || len(body.Skipped) != 1 || body.Skipped[0].Path != "stacks/pub.yaml" ||
		!strings.Contains(body.Skipped[0].Reason, "shadowed by .agentic-toolkit/catalog/stacks") {
		t.Errorf("exit %d, skipped = %+v, want stacks/pub.yaml shadowed\n%s", res.code, body.Skipped, res.stdout)
	}
	if len(body.Pins) != 1 || body.Pins[0].Ref != "v1.0.0" {
		t.Errorf("pins = %+v, want only the namespace stack's Pin at v1.0.0\n%s", body.Pins, res.stdout)
	}
}

func TestBumpCheckWritesAnEmptySkippedListWhenNothingIsSkipped(t *testing.T) {
	base := fooRemote(t)
	for name, extra := range map[string]string{"catalog": catalogSetting, "no catalog": ""} {
		res := runBumpCheck(t, catalogConsumer(t, base, extra, map[string]string{}), "--json")
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(res.stdout), &body); err != nil {
			t.Fatalf("%s: stdout is not one JSON object: %v\n%s", name, err, res.stdout)
		}
		if got := string(body["skipped"]); got != "[]" {
			t.Errorf("%s: skipped = %q, want []", name, got)
		}
	}
}

func TestBumpCheckWithoutACatalogReportsOnlyTheLockfileUnchanged(t *testing.T) {
	base := fooRemote(t)
	r := fooRemote(t)
	r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	published := map[string]string{".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(r.repo, "v1.0.0") + "\n"}
	withStacks := catalogConsumer(t, base, "", published)
	without := catalogConsumer(t, base, "", map[string]string{})

	for _, args := range [][]string{nil, {"--json"}} {
		got, want := runBumpCheck(t, withStacks, args...), runBumpCheck(t, without, args...)
		if got.code != 0 || got != want {
			t.Errorf("args %q: with unlocked pins in .agentic-toolkit/catalog/stacks/ = %+v, want the lockfile-only report %+v", args, got, want)
		}
	}
	if raw := runBumpCheck(t, withStacks).stdout; strings.Contains(raw, r.repo.URL()) || strings.Contains(raw, "catalog") {
		t.Errorf("the report mentions the catalog or its pins:\n%s", raw)
	}
}

func TestBumpCheckCatalogComparesALockedPinReachedOnlyThroughAStackAPublishedStackExtends(t *testing.T) {
	r := newBumpRemote(t, map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml":       bumpFooStack,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "one"),
	})
	cand := r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "two")})
	y := newBumpRemote(t, map[string]string{
		".agentic-toolkit/catalog/stacks/y.yaml": "skills:\n  - " + r.repo.URL() + "/.agentic-toolkit/catalog/skills/bar@v1.0.0\n",
	})
	dir := catalogConsumer(t, r, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "extends:\n  - " + y.repo.URL() + "/.agentic-toolkit/catalog/stacks/y.yaml@v1.0.0" + "\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	p := rep.Pins[pinByID(t, rep, r.id())]
	if p.Status != "proposed" || p.CandidateSHA != cand {
		t.Errorf("pin = %s to %s, want proposed to %s: the extended stack's skill changed", p.Status, p.CandidateSHA, cand)
	}
}

func TestBumpCheckCatalogEscapesControlCharactersInAnUnresolvedRootError(t *testing.T) {
	base := fooRemote(t)
	broken := "file://" + filepath.Join(t.TempDir(), "never\x1b[2K.git")
	outer := newBumpRemote(t, map[string]string{".agentic-toolkit/catalog/stacks/o.yaml": "extends:\n  - \"" + strings.ReplaceAll(broken, "\x1b", "\\e") + "/.agentic-toolkit/catalog/stacks/x.yaml@v1.0.0\"\n"})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "extends:\n  - " + outer.repo.URL() + "/.agentic-toolkit/catalog/stacks/o.yaml@v1.0.0\n",
	})

	res := runBumpCheck(t, dir)
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\n%s%s", res.code, res.stdout, res.stderr)
	}
	if strings.Contains(res.stderr, "\x1b") {
		t.Errorf("stderr carries a raw escape:\n%q", res.stderr)
	}
	if !strings.Contains(res.stderr, "\\x1b[2K") {
		t.Errorf("the escape is not shown escaped:\n%q", res.stderr)
	}
}

func TestBumpCheckCatalogCreditsARefLessExtendOfAPinLockedOnceDespiteAnotherUnlockedRefOfTheRepository(t *testing.T) {
	base := fooRemote(t)
	cand := base.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	base.repo.Tag("v0.9.0", base.locked)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "extends:\n  - " + base.repo.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml\n" +
			"skills:\n  - " + skillRef(base.repo, "v0.9.0") + "\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	p := rep.Pins[pinByID(t, rep, base.id())]
	if p.Status != "proposed" || p.CandidateSHA != cand {
		t.Errorf("pin = %s to %s, want proposed to %s", p.Status, p.CandidateSHA, cand)
	}
	if !slices.Contains(p.Origins, ".agentic-toolkit/catalog/stacks/pub.yaml") {
		t.Errorf("origins = %q, want the published stack that extends the repository without a ref", p.Origins)
	}
}

func TestBumpCheckCatalogProposesALockedPinWhenOnlyARefLessReferenceInAPublishedStackReachesTheChange(t *testing.T) {
	r := newBumpRemote(t, map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml":       bumpFooStack,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "one"),
	})
	cand := r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "two")})
	dir := catalogConsumer(t, r, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + r.repo.URL() + "/.agentic-toolkit/catalog/skills/bar\n",
	})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	p := rep.Pins[pinByID(t, rep, r.id())]
	if p.Status != "proposed" || p.CandidateSHA != cand {
		t.Errorf("pin = %s to %s, want proposed to %s: the published stack's ref-less skill changed", p.Status, p.CandidateSHA, cand)
	}
}

func TestBumpCheckCatalogComparesALockedPinOnTheEntryWhenAPublishedStackDoesNotResolve(t *testing.T) {
	base := fooRemote(t)
	cand := base.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	broken := "file://" + filepath.Join(t.TempDir(), "missing.git")
	outer := newBumpRemote(t, map[string]string{".agentic-toolkit/catalog/stacks/o.yaml": "extends:\n  - " + broken + "/.agentic-toolkit/catalog/stacks/x.yaml@v1.0.0\n"})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "extends:\n  - " + outer.repo.URL() + "/.agentic-toolkit/catalog/stacks/o.yaml@v1.0.0\nskills:\n  - " + skillRef(base.repo, "v1.0.0") + "\n",
	})

	res := runBumpCheck(t, dir, "--json")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1: the stack that did not resolve is unchecked\n%s%s", res.code, res.stdout, res.stderr)
	}
	var rep bumpReport
	if err := json.Unmarshal([]byte(res.stdout), &rep); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, res.stdout)
	}
	if p := rep.Pins[pinByID(t, rep, base.id())]; p.Status != "proposed" || p.CandidateSHA != cand {
		t.Errorf("pin = %s to %s (error %q), want proposed to %s", p.Status, p.CandidateSHA, p.Error, cand)
	}
	if !strings.Contains(res.stderr, ".agentic-toolkit/catalog/stacks/pub.yaml") || !strings.Contains(res.stderr, broken) {
		t.Errorf("stderr does not name the unchecked stack and its failure: %q", res.stderr)
	}
}

func TestBumpCheckCatalogReportsALockedPinAsAnErrorWhenTheEntrySideDoesNotCompare(t *testing.T) {
	base := fooRemote(t)
	base.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/stacks/s.yaml": "no_such_field: 1\n" + bumpFooStack})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(base.repo, "v1.0.0") + "\n",
	})

	rep := bumpCheckJSON(t, dir, 1)
	if p := rep.Pins[pinByID(t, rep, base.id())]; p.Status != "error" || p.Error == "" {
		t.Errorf("pin = %s (error %q), want an error carrying its cause", p.Status, p.Error)
	}
}

func TestBumpCheckCatalogReportsAPublishedStackThatDoesNotCompareAtTheCandidate(t *testing.T) {
	r := newBumpRemote(t, map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml":       bumpFooStack,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "one"),
	})
	cand := r.release(30, "v1.1.0", map[string]string{
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": "---\nname: [unterminated\n---\n",
	})
	dir := catalogConsumer(t, r, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + r.repo.URL() + "/.agentic-toolkit/catalog/skills/bar@v1.0.0\n",
	})

	res := runBumpCheck(t, dir, "--json")
	if res.code != 1 {
		t.Fatalf("exit %d, want 1: the published stack breaks at the candidate\n%s%s", res.code, res.stdout, res.stderr)
	}
	var rep bumpReport
	if err := json.Unmarshal([]byte(res.stdout), &rep); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, res.stdout)
	}
	if p := rep.Pins[pinByID(t, rep, r.id())]; p.Status != "proposed" || p.CandidateSHA != cand {
		t.Errorf("pin = %s to %s, want the entry's own comparison kept: proposed to %s", p.Status, p.CandidateSHA, cand)
	}
	for _, want := range []string{".agentic-toolkit/catalog/stacks/pub.yaml", r.id(), "v1.1.0", "sequence end token"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr does not carry %q: %q", want, res.stderr)
		}
	}
}

func TestBumpCheckCatalogReportsTheNoteOnStderrBesideJSON(t *testing.T) {
	base := fooRemote(t)
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{})
	res := runBumpCheck(t, dir, "--json")
	if res.code != 0 {
		t.Fatalf("exit %d, want 0\n%s%s", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stderr, "the catalog contributes nothing") || strings.Contains(res.stdout, "contributes nothing") {
		t.Errorf("the note is not on stderr alone:\nstdout: %s\nstderr: %s", res.stdout, res.stderr)
	}
}

func TestBumpCheckCatalogReportsEveryKindOfFailureTogether(t *testing.T) {
	base := fooRemote(t)
	missing := "file://" + filepath.Join(t.TempDir(), "missing.git")
	broken := "file://" + filepath.Join(t.TempDir(), "never.git")
	outer := newBumpRemote(t, map[string]string{".agentic-toolkit/catalog/stacks/o.yaml": "extends:\n  - " + broken + "/.agentic-toolkit/catalog/stacks/x.yaml@v1.0.0\n"})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "extends:\n  - " + outer.repo.URL() + "/.agentic-toolkit/catalog/stacks/o.yaml@v1.0.0\n",
		".agentic-toolkit/catalog/stacks/b.yaml": "skills:\n  - " + missing + "/.agentic-toolkit/catalog/skills/foo@v1.0.0\n",
	})
	res := runBumpCheck(t, dir)
	if res.code != 1 {
		t.Fatalf("exit %d, want 1\n%s%s", res.code, res.stdout, res.stderr)
	}
	for _, want := range []string{"pins could not be checked", "a scanned root could not be resolved", ".agentic-toolkit/catalog/stacks/a.yaml"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr does not carry %q: %q", want, res.stderr)
		}
	}
}

func TestBumpCheckCatalogWithNothingLockedReportsNoPins(t *testing.T) {
	dir := bumpConsumer(t, nil, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/skills/local/SKILL.md": bumpSkill("local", "mine"),
	}, []lockfile.ResolvedSource{}...)
	res := runBumpCheck(t, dir)
	if res.code != 0 || !strings.Contains(res.stdout, "no pins") || !strings.Contains(res.stdout, "the catalog contributes nothing") {
		t.Errorf("exit %d, want 0 and a report of no pins with the catalog note\n%s%s", res.code, res.stdout, res.stderr)
	}
}
