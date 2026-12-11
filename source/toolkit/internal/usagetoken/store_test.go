//go:build unix

package usagetoken_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// isolate points the usage state directory at a fresh temporary root and
// clears AGTK_USAGE_TOKEN, returning the token file's path.
func isolate(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(usagetoken.EnvVar, "")
	path, err := usagetoken.File()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// writeTokenFile writes content to the token file at mode, creating its
// directory.
func writeTokenFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestTheTokenFileIsInTheUsageStateDirectory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	got, err := usagetoken.File()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "agentic-toolkit", "usage", "token"); got != want {
		t.Errorf("File = %q, want %q", got, want)
	}
}

func TestResolveReadsTheEnvironmentFirst(t *testing.T) {
	path := isolate(t)
	fromFile := mint("https://file.example.com", "file")
	fromEnv := mint("https://env.example.com", "env")
	writeTokenFile(t, path, fromFile, 0o600)
	t.Setenv(usagetoken.EnvVar, fromEnv)

	tok, src, err := usagetoken.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if src != usagetoken.SourceEnv || tok.String() != fromEnv {
		t.Errorf("Resolve = (%s, %s), want the environment's token", tok.Redacted(), src)
	}
}

func TestResolveReadsTheFileWhenTheEnvironmentIsUnsetOrEmpty(t *testing.T) {
	for _, env := range []string{"", "  \n"} {
		path := isolate(t)
		raw := mint("https://usage.example.com", "k1")
		writeTokenFile(t, path, raw+"\n", 0o600)
		t.Setenv(usagetoken.EnvVar, env)

		tok, src, err := usagetoken.Resolve()
		if err != nil {
			t.Fatalf("env %q: %v", env, err)
		}
		if src != usagetoken.SourceFile || tok.String() != raw {
			t.Errorf("env %q: Resolve = (%s, %s), want the file's token", env, tok.Redacted(), src)
		}
	}
}

func TestResolveTrimsWhitespaceAroundTheEnvironmentsToken(t *testing.T) {
	isolate(t)
	raw := mint("https://usage.example.com", "k1")
	t.Setenv(usagetoken.EnvVar, " "+raw+"\n")

	tok, _, err := usagetoken.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if tok.String() != raw {
		t.Errorf("token = %q, want %q", tok.String(), raw)
	}
}

func TestResolveAcceptsAFileNarrowerThan0600(t *testing.T) {
	path := isolate(t)
	writeTokenFile(t, path, mint("https://usage.example.com", "k1"), 0o400)
	if _, _, err := usagetoken.Resolve(); err != nil {
		t.Errorf("a 0400 token file was refused: %v", err)
	}
}

func TestResolveRefusesATokenFileWiderThan0600(t *testing.T) {
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o660, 0o700, 0o666} {
		path := isolate(t)
		writeTokenFile(t, path, mint("https://usage.example.com", "k1"), mode)

		tok, src, err := usagetoken.Resolve()
		if !errors.Is(err, usagetoken.ErrInsecureFile) {
			t.Errorf("mode %o: err = %v, want ErrInsecureFile", mode, err)
		}
		if !tok.IsZero() || src != usagetoken.SourceFile {
			t.Errorf("mode %o: Resolve = (%s, %s), want no token from the file", mode, tok.Redacted(), src)
		}
	}
}

func TestResolveDoesNotFollowASymlinkOutOfTheStateDirectory(t *testing.T) {
	path := isolate(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeTokenFile(t, target, mint("https://usage.example.com", "k1"), 0o600)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	tok, _, err := usagetoken.Resolve()
	if err == nil || errors.Is(err, usagetoken.ErrNoToken) || !tok.IsZero() {
		t.Errorf("Resolve = (%s, %v), want an error and no token", tok.Redacted(), err)
	}
}

func TestResolveRefusesATokenFileThatIsAFIFOWithoutBlocking(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := usagetoken.Resolve()
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, usagetoken.ErrInsecureFile) {
			t.Errorf("err = %v, want ErrInsecureFile", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Resolve blocked on a FIFO")
	}
}

func TestResolveReportsAStateDirectoryThatIsNotADirectory(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(path), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := usagetoken.Resolve(); err == nil || errors.Is(err, usagetoken.ErrNoToken) {
		t.Errorf("err = %v, want a read error", err)
	}
}

func TestResolveRefusesATokenFileThatIsADirectory(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	if _, _, err := usagetoken.Resolve(); !errors.Is(err, usagetoken.ErrInsecureFile) {
		t.Errorf("err = %v, want ErrInsecureFile", err)
	}
}

func TestResolveReportsNoTokenWhenThereIsNone(t *testing.T) {
	isolate(t)
	tok, src, err := usagetoken.Resolve()
	if !errors.Is(err, usagetoken.ErrNoToken) {
		t.Errorf("err = %v, want ErrNoToken", err)
	}
	if !tok.IsZero() || src != usagetoken.SourceFile {
		t.Errorf("Resolve = (%s, %s), want no token", tok.Redacted(), src)
	}
}

func TestResolveRefusesPlainHTTPToARemoteHostFromEitherSource(t *testing.T) {
	raw := mint("http://usage.example.com", "k1")

	isolate(t)
	t.Setenv(usagetoken.EnvVar, raw)
	_, src, err := usagetoken.Resolve()
	if src != usagetoken.SourceEnv || reasonOf(t, err) != usagetoken.ReasonEndpoint {
		t.Errorf("env: (%s, %v), want an endpoint refusal from the environment", src, err)
	}

	path := isolate(t)
	writeTokenFile(t, path, raw, 0o600)
	_, src, err = usagetoken.Resolve()
	if src != usagetoken.SourceFile || reasonOf(t, err) != usagetoken.ReasonEndpoint {
		t.Errorf("file: (%s, %v), want an endpoint refusal from the file", src, err)
	}
}

func TestResolveRefusesAMalformedTokenWithoutEchoingIt(t *testing.T) {
	raw := mint("https://usage.example.com", "k1")
	broken := raw[:len(raw)-1] + "x"
	if broken == raw {
		broken = raw[:len(raw)-1] + "y"
	}

	isolate(t)
	t.Setenv(usagetoken.EnvVar, broken)
	_, _, err := usagetoken.Resolve()
	if reasonOf(t, err) != usagetoken.ReasonChecksum {
		t.Errorf("env: err = %v, want a checksum refusal", err)
	}
	if strings.Contains(err.Error(), secretOf(raw)) {
		t.Errorf("env: error %q echoes the secret", err)
	}

	path := isolate(t)
	writeTokenFile(t, path, broken, 0o600)
	_, _, err = usagetoken.Resolve()
	if reasonOf(t, err) != usagetoken.ReasonChecksum {
		t.Errorf("file: err = %v, want a checksum refusal", err)
	}
	if strings.Contains(err.Error(), secretOf(raw)) {
		t.Errorf("file: error %q echoes the secret", err)
	}
}

func TestSaveWritesAnOwnerOnlyFileResolveReadsBack(t *testing.T) {
	path := isolate(t)
	tok, err := usagetoken.Parse(mint("https://usage.example.com/agtk", "k1"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := usagetoken.Save(tok)
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Errorf("Save wrote %q, want %q", got, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("token file mode %o, want 600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("state directory mode %o, want 700", dirInfo.Mode().Perm())
	}

	back, src, err := usagetoken.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if src != usagetoken.SourceFile || back != tok {
		t.Errorf("Resolve = (%s, %s), want the saved token from the file", back.Redacted(), src)
	}
}

func TestSaveReplacesTheTokenAndLeavesNoTemporaryFile(t *testing.T) {
	path := isolate(t)
	writeTokenFile(t, path, "stale", 0o644)
	tok, err := usagetoken.Parse(mint("https://usage.example.com", "k2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usagetoken.Save(tok); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != tok.String() {
		t.Errorf("token file holds %q, want the saved token", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("replaced token file mode %o, want 600", info.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("state directory holds %v, want only the token file", names)
	}
}

func TestSaveRefusesTheZeroToken(t *testing.T) {
	path := isolate(t)
	if _, err := usagetoken.Save(usagetoken.Token{}); err == nil {
		t.Error("Save accepted the zero Token")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a token file exists after a refused Save: %v", err)
	}
}

func TestSaveLeavesTheOldTokenWhenTheWriteFails(t *testing.T) {
	path := isolate(t)
	old, err := usagetoken.Parse(mint("https://usage.example.com", "old"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usagetoken.Save(old); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	next, err := usagetoken.Parse(mint("https://usage.example.com", "new"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usagetoken.Save(next); err == nil {
		t.Skip("the directory stayed writable; running as root")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	back, _, err := usagetoken.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if back != old {
		t.Errorf("token after a failed Save is %s, want the old one", back.Redacted())
	}
}

func TestWithholdRemovesTheTokenFromTheEnvironment(t *testing.T) {
	t.Setenv(usagetoken.EnvVar, "secret-token")
	usagetoken.Withhold()
	if _, ok := os.LookupEnv(usagetoken.EnvVar); ok {
		t.Errorf("%s is still set after Withhold", usagetoken.EnvVar)
	}
}

func TestDenyToolsCoverTheTokenFile(t *testing.T) {
	path := isolate(t)
	got, err := usagetoken.DenyTools()
	if err != nil {
		t.Fatal(err)
	}
	dir := "/" + filepath.ToSlash(filepath.Dir(path)) + "/**"
	for _, tool := range []string{"Read", "Grep", "Glob"} {
		want := tool + "(" + dir + ")"
		found := false
		for _, g := range got {
			found = found || g == want
		}
		if !found {
			t.Errorf("DenyTools = %v, want %q", got, want)
		}
	}
}
