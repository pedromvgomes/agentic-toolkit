package cli

import (
	"path/filepath"
	"testing"
)

func TestPathHelpers_DefaultBehavior(t *testing.T) {
	// No --config: the entry manifest and lockfile sit in the Toolkit
	// namespace under WorkDir, which is the project root.
	env := &Env{WorkDir: "/work"}

	if got, want := configFilePath(env), filepath.Join("/work", ".agentic-toolkit", "manifest.yaml"); got != want {
		t.Errorf("configFilePath = %q, want %q", got, want)
	}
	if got, want := stackDir(env), "/work"; got != want {
		t.Errorf("stackDir = %q, want %q", got, want)
	}
	if got, want := lockfilePath(env), filepath.Join("/work", ".agentic-toolkit", "lock.yaml"); got != want {
		t.Errorf("lockfilePath = %q, want %q", got, want)
	}
	if got, want := entryRelPath(env), ".agentic-toolkit/manifest.yaml"; got != want {
		t.Errorf("entryRelPath = %q, want %q", got, want)
	}
}

func TestPathHelpers_ConfigOverride(t *testing.T) {
	// `agtk --config /elsewhere/team-stack.yaml lock` from cwd=/cwd:
	//   - config read from /elsewhere/team-stack.yaml
	//   - the file sits outside any .agentic-toolkit directory, so its
	//     own directory is the project root
	//   - lockfile written to /elsewhere/team-stack.lock.yaml, named
	//     after the manifest so two manifests in one directory never
	//     share one
	//   - apply dir (WorkDir) is unchanged — render output still
	//     goes to /cwd
	env := &Env{
		WorkDir:    "/cwd",
		ConfigPath: "/elsewhere/team-stack.yaml",
	}

	if got, want := configFilePath(env), "/elsewhere/team-stack.yaml"; got != want {
		t.Errorf("configFilePath = %q, want %q", got, want)
	}
	if got, want := stackDir(env), "/elsewhere"; got != want {
		t.Errorf("stackDir = %q, want %q", got, want)
	}
	if got, want := lockfilePath(env), filepath.Join("/elsewhere", "team-stack.lock.yaml"); got != want {
		t.Errorf("lockfilePath = %q, want %q", got, want)
	}
	if got, want := entryRelPath(env), "team-stack.yaml"; got != want {
		t.Errorf("entryRelPath = %q, want %q", got, want)
	}
	// Critical: WorkDir (apply dir) must stay independent of the
	// config override. This is the bare-repo workflow's point.
	if env.WorkDir != "/cwd" {
		t.Errorf("WorkDir was mutated to %q", env.WorkDir)
	}
}

func TestPathHelpers_SourceDefaultManifest(t *testing.T) {
	// `agtk --source /toolkit render` from cwd=/cwd: apply the source
	// folder as if run there — entry is its .agentic-toolkit/manifest.yaml,
	// FS rooted at /toolkit, but lockfile + output land in /cwd so the
	// source tree stays clean.
	env := &Env{WorkDir: "/cwd", SourceDir: "/toolkit"}

	if got, want := configFilePath(env), filepath.Join("/toolkit", ConfigFileName); got != want {
		t.Errorf("configFilePath = %q, want %q", got, want)
	}
	if got, want := stackDir(env), "/toolkit"; got != want {
		t.Errorf("stackDir = %q, want %q", got, want)
	}
	if got, want := entryRelPath(env), ".agentic-toolkit/manifest.yaml"; got != want {
		t.Errorf("entryRelPath = %q, want %q", got, want)
	}
	if got, want := lockfilePath(env), filepath.Join("/cwd", ".agentic-toolkit", "lock.yaml"); got != want {
		t.Errorf("lockfilePath = %q, want %q", got, want)
	}
}

func TestPathHelpers_SourceNamedStack(t *testing.T) {
	// `agtk --source /toolkit --stack rust render`: entry is the named
	// stack under the source's catalog stacks directory, addressed relative to the
	// FS root at /toolkit.
	env := &Env{WorkDir: "/cwd", SourceDir: "/toolkit", StackName: "rust"}

	if got, want := configFilePath(env), filepath.Join("/toolkit", ".agentic-toolkit", "catalog", "stacks", "rust.yaml"); got != want {
		t.Errorf("configFilePath = %q, want %q", got, want)
	}
	if got, want := stackDir(env), "/toolkit"; got != want {
		t.Errorf("stackDir = %q, want %q", got, want)
	}
	if got, want := entryRelPath(env), ".agentic-toolkit/catalog/stacks/rust.yaml"; got != want {
		t.Errorf("entryRelPath = %q, want %q", got, want)
	}
	if got, want := lockfilePath(env), filepath.Join("/cwd", LockFileName); got != want {
		t.Errorf("lockfilePath = %q, want %q", got, want)
	}
}

func TestPathHelpers_ConfigInsideTheNamespace(t *testing.T) {
	// `agtk --config /wt/.agentic-toolkit/manifest.yaml render` from a
	// bare-repo root: the project root is the namespace's parent, so the
	// paths the manifest names resolve from /wt, not from the namespace.
	env := &Env{WorkDir: "/bare", ConfigPath: "/wt/.agentic-toolkit/manifest.yaml"}

	if got, want := stackDir(env), "/wt"; got != want {
		t.Errorf("stackDir = %q, want %q", got, want)
	}
	if got, want := entryRelPath(env), ".agentic-toolkit/manifest.yaml"; got != want {
		t.Errorf("entryRelPath = %q, want %q", got, want)
	}
	if got, want := lockfilePath(env), filepath.Join("/wt", ".agentic-toolkit", "lock.yaml"); got != want {
		t.Errorf("lockfilePath = %q, want %q", got, want)
	}
}

func TestPathHelpers_ConfigNamedLikeTheRootLevelManifest(t *testing.T) {
	// A --config file called .agentic-toolkit.yaml is just a manifest
	// outside the namespace: its directory is the root and its lockfile is
	// named after its stem.
	env := &Env{WorkDir: "/cwd", ConfigPath: "/foo/.agentic-toolkit.yaml"}

	if got, want := stackDir(env), "/foo"; got != want {
		t.Errorf("stackDir = %q, want %q", got, want)
	}
	if got, want := lockfilePath(env), filepath.Join("/foo", ".agentic-toolkit.lock.yaml"); got != want {
		t.Errorf("lockfilePath = %q, want %q", got, want)
	}
}
