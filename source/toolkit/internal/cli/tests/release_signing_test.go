package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

type releaseJob struct {
	Needs       any    `yaml:"needs"`
	If          string `yaml:"if"`
	Environment any    `yaml:"environment"`
}

type releaseWorkflow struct {
	On   map[string]any        `yaml:"on"`
	Jobs map[string]releaseJob `yaml:"jobs"`
}

type dispatcherJob struct {
	Uses        string            `yaml:"uses"`
	Environment any               `yaml:"environment"`
	Secrets     any               `yaml:"secrets"`
	Permissions map[string]string `yaml:"permissions"`
	Steps       []struct {
		Uses string `yaml:"uses"`
	} `yaml:"steps"`
}

type autoReleaseWorkflow struct {
	Jobs map[string]dispatcherJob `yaml:"jobs"`
}

type goreleaserConfig struct {
	Checksum struct {
		NameTemplate string `yaml:"name_template"`
	} `yaml:"checksum"`
	Signs []struct {
		Artifacts string `yaml:"artifacts"`
		Signature string `yaml:"signature"`
	} `yaml:"signs"`
}

func loadReleaseWorkflow(t *testing.T) (releaseWorkflow, string) {
	t.Helper()
	raw := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", "release.yml"))
	var wf releaseWorkflow
	if err := yaml.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatalf("unmarshal release.yml: %v", err)
	}
	return wf, raw
}

func (j releaseJob) needs() []string {
	switch n := j.Needs.(type) {
	case string:
		return []string{n}
	case []any:
		var out []string
		for _, v := range n {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (j releaseJob) needsJob(name string) bool {
	for _, n := range j.needs() {
		if n == name {
			return true
		}
	}
	return false
}

func environmentName(env any) string {
	switch e := env.(type) {
	case string:
		return e
	case map[string]any:
		if n, ok := e["name"].(string); ok {
			return n
		}
	}
	return ""
}

// jobSource returns the text of one top-level job, from its key to the next
// line indented by two spaces, a comment introducing the next job included.
func jobSource(t *testing.T, raw, name string) string {
	t.Helper()
	start := strings.Index(raw, "\n  "+name+":\n")
	if start < 0 {
		t.Fatalf("job %q not found in release.yml", name)
	}
	body := raw[start+1:]
	lines := strings.Split(body, "\n")
	var out []string
	for i, l := range lines {
		if i > 0 && len(l) > 2 && l[0] == ' ' && l[1] == ' ' && l[2] != ' ' {
			break
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func TestReleaseWorkflow_OnlySigningKeyAndReleaseHoldTheEnvironment(t *testing.T) {
	wf, _ := loadReleaseWorkflow(t)
	for name, job := range wf.Jobs {
		got := environmentName(job.Environment)
		switch name {
		case "signing-key", "release":
			if got != "release" {
				t.Errorf("job %s environment = %q, want release", name, got)
			}
		default:
			if got != "" {
				t.Errorf("job %s holds environment %q, want none", name, got)
			}
		}
	}
}

func TestReleaseWorkflow_UnkeyedJobsReferenceNoSecret(t *testing.T) {
	_, raw := loadReleaseWorkflow(t)
	for _, name := range []string{"verify", "tag"} {
		if strings.Contains(jobSource(t, raw, name), "secrets.") {
			t.Errorf("job %s references a secret", name)
		}
	}
}

func TestReleaseWorkflow_TagAndReleaseNeedTheSigningKeyCheck(t *testing.T) {
	wf, _ := loadReleaseWorkflow(t)
	for _, name := range []string{"tag", "release"} {
		if !wf.Jobs[name].needsJob("signing-key") {
			t.Errorf("job %s does not need signing-key", name)
		}
	}
}

func TestReleaseWorkflow_ReleaseRequiresTheSigningKeyResultExplicitly(t *testing.T) {
	wf, _ := loadReleaseWorkflow(t)
	cond := strings.Join(strings.Fields(wf.Jobs["release"].If), " ")
	if !strings.Contains(cond, "needs.signing-key.result == 'success'") {
		t.Errorf("release's if does not require the signing-key result: %q", cond)
	}
}

func TestReleaseWorkflow_SigningKeyRunsOnADryRun(t *testing.T) {
	wf, _ := loadReleaseWorkflow(t)
	job, ok := wf.Jobs["signing-key"]
	if !ok {
		t.Fatal("release.yml has no signing-key job")
	}
	if strings.Contains(job.If, "dry_run") {
		t.Errorf("signing-key is conditioned on dry_run: %q", job.If)
	}
}

func loadAutoReleaseWorkflow(t *testing.T) (autoReleaseWorkflow, string) {
	t.Helper()
	raw := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", "auto-release.yml"))
	var wf autoReleaseWorkflow
	if err := yaml.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatalf("unmarshal auto-release.yml: %v", err)
	}
	return wf, raw
}

// A called workflow cannot read the release environment's secret, so release.yml
// is run on its own and has no workflow_call trigger.
func TestReleaseWorkflow_IsDispatchedAndNeverCalled(t *testing.T) {
	wf, _ := loadReleaseWorkflow(t)
	if _, ok := wf.On["workflow_call"]; ok {
		t.Error("release.yml declares workflow_call: a called workflow cannot read the release environment's secret")
	}
	dispatch, ok := wf.On["workflow_dispatch"].(map[string]any)
	if !ok {
		t.Fatalf("release.yml has no workflow_dispatch trigger: %v", wf.On)
	}
	inputs, _ := dispatch["inputs"].(map[string]any)
	for _, name := range []string{"version", "mode", "sha", "dry_run"} {
		if _, ok := inputs[name]; !ok {
			t.Errorf("release.yml workflow_dispatch has no input %q", name)
		}
	}
	if _, ok := inputs["tag"]; ok {
		t.Error("release.yml workflow_dispatch still takes a tag input")
	}
}

func TestAutoReleaseWorkflow_DispatchesReleaseWithoutCallingIt(t *testing.T) {
	wf, raw := loadAutoReleaseWorkflow(t)
	for name, job := range wf.Jobs {
		if job.Uses != "" {
			t.Errorf("auto-release job %s calls %q with uses:", name, job.Uses)
		}
	}
	for _, name := range []string{"release", "finish"} {
		if !strings.Contains(jobSource(t, raw, name), "gh workflow run release.yml --ref main") {
			t.Errorf("auto-release job %s does not dispatch release.yml on main", name)
		}
	}
}

func TestAutoReleaseWorkflow_DispatcherJobsHoldNoKeyAndNoWrite(t *testing.T) {
	wf, raw := loadAutoReleaseWorkflow(t)
	for _, name := range []string{"release", "finish"} {
		job, ok := wf.Jobs[name]
		if !ok {
			t.Fatalf("auto-release.yml has no %s job", name)
		}
		if environmentName(job.Environment) != "" {
			t.Errorf("job %s holds an environment", name)
		}
		if job.Secrets != nil || strings.Contains(jobSource(t, raw, name), "secrets.") {
			t.Errorf("job %s references a secret", name)
		}
		if got := job.Permissions["actions"]; got != "write" {
			t.Errorf("job %s actions permission = %q, want write", name, got)
		}
		if got := job.Permissions["contents"]; got != "read" {
			t.Errorf("job %s contents permission = %q, want read", name, got)
		}
		if len(job.Steps) != 1 || job.Steps[0].Uses != "" {
			t.Errorf("job %s is not a single run: step: %+v", name, job.Steps)
		}
	}
}

func TestGoreleaser_SignsTheChecksumFileWithoutRenamingIt(t *testing.T) {
	raw := readFile(t, filepath.Join(repoRoot(t), ".goreleaser.yaml"))
	var cfg goreleaserConfig
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal .goreleaser.yaml: %v", err)
	}
	signed := false
	for _, s := range cfg.Signs {
		if s.Artifacts == "checksum" && strings.HasSuffix(s.Signature, ".minisig") {
			signed = true
		}
	}
	if !signed {
		t.Errorf("no signs entry signs the checksum to a .minisig: %+v", cfg.Signs)
	}
	if cfg.Checksum.NameTemplate != "checksums.txt" {
		t.Errorf("checksum name_template = %q, want checksums.txt", cfg.Checksum.NameTemplate)
	}
}
