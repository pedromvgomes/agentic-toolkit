package tests

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

type toleoModule struct {
	Path         string `yaml:"path"`
	Language     string `yaml:"language"`
	TagPrefix    string `yaml:"tag_prefix"`
	Distribution string `yaml:"distribution"`
	// Latest is nil when the key is absent, which leaves the module free to take "Latest".
	Latest *bool `yaml:"latest"`
}

type toleoConfig struct {
	Pipeline struct {
		Stages map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
		} `yaml:"stages"`
	} `yaml:"pipeline"`
	Modules []toleoModule `yaml:"modules"`
}

type workflowStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
}

type workflowJob struct {
	Environment string            `yaml:"environment"`
	Permissions any               `yaml:"permissions"`
	Steps       []workflowStep    `yaml:"steps"`
	With        map[string]string `yaml:"with"`
	Uses        string            `yaml:"uses"`
	Secrets     any               `yaml:"secrets"`
}

type workflow struct {
	Permissions any                    `yaml:"permissions"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
}

type goreleaserSigns struct {
	Signs []map[string]any `yaml:"signs"`
}

func loadToleoConfig(t *testing.T) toleoConfig {
	t.Helper()
	raw := readFile(t, filepath.Join(repoRoot(t), ".toleo.yaml"))
	var cfg toleoConfig
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal .toleo.yaml: %v", err)
	}
	return cfg
}

func loadWorkflow(t *testing.T, name string) workflow {
	t.Helper()
	raw := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", name))
	var wf workflow
	if err := yaml.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatalf("unmarshal %s: %v", name, err)
	}
	return wf
}

// stepIndex returns the index of the first step whose run script contains every one of want,
// or -1.
func stepIndex(steps []workflowStep, want ...string) int {
	for i, s := range steps {
		all := true
		for _, w := range want {
			if !strings.Contains(s.Run, w) {
				all = false
				break
			}
		}
		if all {
			return i
		}
	}
	return -1
}

// `agtk update` and install.sh take the Release GitHub marks "Latest" for agtk's, so a library
// release that could take the mark breaks both.
func TestToleo_ReleasesTheToolkitAsAssetsAndNeverMarksTheLibraryLatest(t *testing.T) {
	modules := loadToleoConfig(t).Modules
	never := false
	want := []toleoModule{
		{Path: "source/toolkit", Language: "go", TagPrefix: "", Distribution: "assets"},
		{Path: "source/agentic-toolkit", Language: "go", Distribution: "registry", Latest: &never},
	}
	if !reflect.DeepEqual(modules, want) {
		t.Errorf("modules = %+v, want %+v", modules, want)
	}
}

func TestToleo_CallsTheBuildAndShipStagesForEveryModule(t *testing.T) {
	jobs := loadWorkflow(t, "toleo.yml").Jobs
	for _, m := range loadToleoConfig(t).Modules {
		id := strings.ReplaceAll(m.Path, "/", "-")
		for stage, file := range map[string]string{"build": "toleo-build.yml", "ship": "toleo-ship.yml"} {
			job := jobs[stage+"-"+id]
			if want := "./.github/workflows/" + file; job.Uses != want {
				t.Errorf("toleo.yml %s-%s uses %q, want %q", stage, id, job.Uses, want)
			}
			if job.With["module"] != m.Path {
				t.Errorf("toleo.yml %s-%s module = %q, want %q", stage, id, job.With["module"], m.Path)
			}
		}
		for _, stage := range []string{"tag", "announce"} {
			if _, ok := jobs[stage+"-"+id]; !ok {
				t.Errorf("toleo.yml has no %s-%s job", stage, id)
			}
		}
	}
}

// onlyToolkit is the condition of a step that runs for agtk's releases alone.
const onlyToolkit = "inputs.module == 'source/toolkit'"

// toleo.yml calls both stages for the library too, and stops its release unless each succeeds.
func TestToleoStages_AcceptTheLibraryAndShipNoFileForIt(t *testing.T) {
	build := loadWorkflow(t, "toleo-build.yml").Jobs["build"].Steps
	ship := loadWorkflow(t, "toleo-ship.yml").Jobs["ship"].Steps

	for name, steps := range map[string][]workflowStep{"toleo-build.yml": build, "toleo-ship.yml": ship} {
		i := stepIndex(steps, `source/toolkit)         tag_prefix="" ;;`,
			`source/agentic-toolkit) tag_prefix="source/agentic-toolkit/" ;;`, "*)", "exit 1")
		if i < 0 {
			t.Errorf("%s does not choose the tag prefix by module and refuse an unknown one", name)
			continue
		}
		if steps[i].If != "" {
			t.Errorf("%s checks the tags only if %q; it must check every module's", name, steps[i].If)
		}
		if got := steps[i].Env["MODULE"]; got != "${{ inputs.module }}" {
			t.Errorf("%s MODULE = %q, want ${{ inputs.module }}", name, got)
		}
		for _, s := range steps {
			if strings.Contains(s.Run, "${{") {
				t.Errorf("%s step %q expands an expression into its script", name, s.Name)
			}
		}
	}

	for _, s := range build {
		if strings.HasPrefix(s.Uses, "actions/upload-artifact@") && s.If != "steps.stage.outputs.assets != '[]'" {
			t.Errorf("the upload step runs if %q; a build of no files fails on it", s.If)
		}
	}
	for i, s := range ship {
		if i > 0 && s.If != onlyToolkit {
			t.Errorf("toleo-ship.yml step %d (%s%s) runs if %q, want %q", i, s.Name, s.Uses, s.If, onlyToolkit)
		}
	}
}

func TestToleoBuild_RunsGoreleaserWithoutPublishingFromTheModuleDirectory(t *testing.T) {
	raw := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", "toleo-build.yml"))
	for _, want := range []string{
		"GORELEASER_SHA256: ",
		`"$got" != "$GORELEASER_SHA256"`,
		`release --clean --skip=publish`,
		"go-version-file: source/toolkit/go.mod",
		`dist="${worktree}/source/toolkit/dist"`,
		"${dist}/checksums.txt",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("toleo-build.yml does not contain %q", want)
		}
	}
	if strings.Contains(raw, "goreleaser-action") {
		t.Errorf("toleo-build.yml installs goreleaser through an action instead of a pinned digest")
	}

	steps := loadWorkflow(t, "toleo-build.yml").Jobs["build"].Steps
	install := stepIndex(steps, `"$got" != "$GORELEASER_SHA256"`)
	build := stepIndex(steps, "release --clean --skip=publish")
	if install < 0 || build < 0 || install > build {
		t.Fatalf("toleo-build.yml must install goreleaser, digest-checked, before running it: install %d, goreleaser %d", install, build)
	}
	script := steps[build].Run
	test := strings.Index(script, "test ./...")
	run := strings.Index(script, "release --clean --skip=publish")
	if test < 0 || test > run {
		t.Errorf("toleo-build.yml must run the Go suite before goreleaser in the build loop")
	}
	toleo := slices.IndexFunc(steps, func(s workflowStep) bool { return s.Uses == "./.github/actions/toleo" })
	if toleo < 0 || toleo > build || steps[toleo].If != "" {
		t.Errorf("toleo-build.yml must install toleo for every module before the build step: toleo %d, build %d", toleo, build)
	}
	env := strings.Index(script, `release_env="$(cd "$worktree" && env -u GITHUB_ENV toleo init --release)"`)
	eval := strings.Index(script, `eval "$release_env"`)
	if env < 0 || eval < env || eval > test {
		t.Errorf("toleo-build.yml must take the release environment of each worktree before its tests: init %d, eval %d, test %d", env, eval, test)
	}
	for _, want := range []string{
		"git config --global init.defaultBranch main",
		`go -C "${worktree}/${MODULE}" test ./...`,
		`cd "${worktree}/source/toolkit" && GORELEASER_CURRENT_TAG="$tag"`,
		"git worktree add --detach",
		`cp "${dist}"/agtk_*.tar.gz "${dist}/checksums.txt" "${root}/${tag}/"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("toleo-build.yml build step does not contain %q", want)
		}
	}
	if strings.Contains(script, "-ne 1") {
		t.Errorf("toleo-build.yml must build every entry of the plan, not exactly one")
	}
}

// The checksum signature is made by the ship stage, so a goreleaser `signs` block would
// sign a second time and attach a file the release already has.
func TestGoreleaser_HasNoSignsBlock(t *testing.T) {
	raw := readFile(t, filepath.Join(repoRoot(t), "source", "toolkit", ".goreleaser.yaml"))
	var cfg goreleaserSigns
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal .goreleaser.yaml: %v", err)
	}
	if len(cfg.Signs) != 0 {
		t.Errorf(".goreleaser.yaml has a signs block: %+v", cfg.Signs)
	}
}

// Uploading the signature to a draft Release takes contents: write, and toleo.yml grants the ship
// stage only what .toleo.yaml adds to contents: read.
func TestToleo_GrantsTheShipStageContentsWrite(t *testing.T) {
	cfg := loadToleoConfig(t)
	if got := cfg.Pipeline.Stages["ship"].Permissions["contents"]; got != "write" {
		t.Errorf(".toleo.yaml pipeline.stages.ship.permissions.contents = %q, want write", got)
	}
	ship := loadWorkflow(t, "toleo.yml").Jobs["ship-source-toolkit"]
	if ship.Uses != "./.github/workflows/toleo-ship.yml" {
		t.Fatalf("toleo.yml ship-source-toolkit uses %q, want ./.github/workflows/toleo-ship.yml", ship.Uses)
	}
	if ship.Secrets != "inherit" {
		t.Errorf("toleo.yml ship-source-toolkit secrets = %v, want inherit", ship.Secrets)
	}
	if perms, _ := ship.Permissions.(map[string]any); perms["contents"] != "write" {
		t.Errorf("toleo.yml ship-source-toolkit permissions = %v, want contents: write", ship.Permissions)
	}
}

// MINISIGN_KEY is a secret of the `release` environment: a ship job outside it reads the secret
// as empty, and a signature no one verified could be made by a key agtk does not trust. Both
// fail only at a real release, after the tag exists.
func TestToleoShip_SignsInTheReleaseEnvironmentAndVerifiesBeforeUploading(t *testing.T) {
	wf := loadWorkflow(t, "toleo-ship.yml")
	if wf.Permissions != nil {
		t.Errorf("toleo-ship.yml declares permissions %v; its grant comes from .toleo.yaml", wf.Permissions)
	}
	job, ok := wf.Jobs["ship"]
	if !ok {
		t.Fatalf("toleo-ship.yml has no ship job: %v", wf.Jobs)
	}
	if job.Environment != "release" {
		t.Errorf("ship job environment = %q, want release", job.Environment)
	}
	if job.Permissions != nil {
		t.Errorf("ship job declares permissions %v; its grant comes from .toleo.yaml", job.Permissions)
	}

	steps := job.Steps
	guard := stepIndex(steps, `[[ -z "$MINISIGN_KEY" ]]`, "::error::", "exit 1")
	writeKey := stepIndex(steps, `"$MINISIGN_KEY" > "$key"`)
	sign := stepIndex(steps, `"$MINISIGN" -S `, "checksums.txt.minisig")
	verify := stepIndex(steps, `"$MINISIGN" -V `, "-p source/toolkit/internal/selfupdate/minisign.pub", "checksums.txt.minisig")
	upload := stepIndex(steps, "gh release upload", "checksums.txt.minisig")
	for name, i := range map[string]int{"empty-key guard": guard, "key write": writeKey, "sign": sign, "verify": verify, "upload": upload} {
		if i < 0 {
			t.Errorf("toleo-ship.yml has no %s step", name)
		}
	}
	if t.Failed() {
		return
	}

	if sign != guard || writeKey != guard {
		t.Errorf("the empty-key guard (step %d), key write (step %d) and sign (step %d) are not one step", guard, writeKey, sign)
	}
	run := steps[sign].Run
	if g, w, s := strings.Index(run, `[[ -z "$MINISIGN_KEY" ]]`), strings.Index(run, `"$MINISIGN_KEY" > "$key"`), strings.Index(run, `"$MINISIGN" -S `); g >= w || w >= s {
		t.Errorf("the sign step does not refuse an empty key before writing and using it: guard %d, write %d, sign %d", g, w, s)
	}
	if got := steps[sign].Env["MINISIGN_KEY"]; got != "${{ secrets.MINISIGN_KEY }}" {
		t.Errorf("the sign step's MINISIGN_KEY = %q, want ${{ secrets.MINISIGN_KEY }}", got)
	}
	for i, s := range steps {
		if i != sign && strings.Contains(s.Env["MINISIGN_KEY"]+s.Run, "secrets.MINISIGN_KEY") {
			t.Errorf("step %d (%s) reads MINISIGN_KEY; only the sign step may", i, s.Name)
		}
		if strings.Contains(s.Run, "secrets.") {
			t.Errorf("step %d (%s) expands a secret into its script", i, s.Name)
		}
	}
	if sign >= verify || verify >= upload {
		t.Errorf("steps are not sign < verify < upload: sign %d, verify %d, upload %d", sign, verify, upload)
	}

	checkout := -1
	for i, s := range steps {
		if strings.HasPrefix(s.Uses, "actions/checkout@") {
			checkout = i
		}
	}
	if checkout < 0 || checkout > verify {
		t.Errorf("no checkout before the verify step puts minisign.pub on disk: checkout %d, verify %d", checkout, verify)
	}
}
