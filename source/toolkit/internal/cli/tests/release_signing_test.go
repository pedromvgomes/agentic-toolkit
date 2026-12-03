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
	Jobs map[string]releaseJob `yaml:"jobs"`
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
