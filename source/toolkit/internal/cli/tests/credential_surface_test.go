package tests

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewapprove"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// credentialPackage is where the GitHub App key and the installation tokens
// minted from it live. Nothing else in the binary holds either.
const credentialPackage = "github.com/pedromvgomes/agentic-toolkit/internal/githubapp"

// githubAccess are the packages a credential for GitHub is spent through: the one
// that holds the App's, and the library's client, which spends any token. A
// package kept away from one is kept away from both.
var githubAccess = []string{credentialPackage, clientImportPath}

// credentialSurface are the packages a credential passes through: the one that
// holds it, the one that sends it, and the ones that build what it is spent on.
// Each is walked whole, so a guard keeps covering a package as files are added
// to it.
var credentialSurface = []string{
	clientPackage,
	"source/toolkit/internal/githubapp",
	"source/toolkit/internal/reviewpost",
	reviewAnswersPackage,
	libraryDir + "/posttext",
	githubHistoryPackage,
	"source/toolkit/internal/reviewapprove",
}

// environmentSurface is every package a secret passes through: the credential
// surface, the command layer, which reads a token from GH_TOKEN, GITHUB_TOKEN
// or `gh auth token` on a machine holding no App registration, the relay,
// which that token dispatches, cloud init, which reads an SSH signing key
// from AGTK_SIGNING_KEY_B64, identity, which names the AGTK_ prefix the
// command-line libraries read the environment under, selfupdate, whose update
// library reads GH_TOKEN or GITHUB_TOKEN for its release requests, config,
// whose library reads the AGTK_ variables over config.yaml, usagetoken, which
// reads the ingest token, usageingest, which sends it, and monitor, which
// resolves it to refuse a start without one and to build the Sender.
var environmentSurface = append(append([]string{}, credentialSurface...),
	"source/toolkit/internal/cli",
	"source/toolkit/internal/relay",
	"source/toolkit/internal/identity",
	"source/toolkit/internal/selfupdate",
	"source/toolkit/internal/config",
	cloudInitPackage,
	usageTokenPackage,
	usageIngestPackage,
	monitorPackage,
)

// cloudInitPackage writes the SSH signing key commits are signed with, as a
// path from the repo root.
const cloudInitPackage = "source/toolkit/internal/cloudinit"

// cloudInitImportPath is the same package as an import path. Spelled out for
// the reason approvalImportPath is: the module root is source/toolkit.
const cloudInitImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/cloudinit"

// mustResolve fails the calling test unless importPath names a package that
// resolves.
//
// Both guards below assert that a package is absent from another package's
// dependencies. An import path that names nothing is absent from every
// dependency list, so a stale or mistyped constant does not fail the guard — it
// empties it, and the test goes on passing while asserting nothing. Resolving
// the target first is what separates "this boundary holds" from "this test no
// longer looks".
func mustResolve(t *testing.T, importPath string) {
	t.Helper()
	if _, err := exec.Command("go", "list", importPath).Output(); err != nil {
		t.Fatalf("go list %s: %v — the package this test guards does not resolve, so the guard is empty", importPath, err)
	}
}

// The App installation token reaches every repository the App is installed on,
// and a review run is driven by a model reading a diff somebody else wrote.
// Handing that process the credential widens a grant across an entire account.
//
// ADR 0006 says the credential never enters a model's process. This is what
// makes that a property rather than a sentence: the package that invokes a
// model cannot reach the package that holds the credential, so passing the
// token would require adding an import rather than forgetting to remove one.
func TestTheModelInvokingPackagesCannotReachTheCredential(t *testing.T) {
	for _, pkg := range githubAccess {
		mustResolve(t, pkg)
	}
	for _, pkg := range []string{
		"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun",
		"github.com/pedromvgomes/agentic-toolkit/internal/curator",
		"github.com/pedromvgomes/agentic-toolkit/internal/review",
	} {
		out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if slices.Contains(githubAccess, dep) {
				t.Errorf("%s depends on %s, so a run that reads someone else's diff can reach GitHub, or this machine's App key", pkg, dep)
			}
		}
	}
}

// relayImportPath is the package that carries a caller's own token to the
// relay repository.
const relayImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/relay"

// The relay carries a caller's own token and never the App's credential: the
// key is held by the relay's runner, not by the machine dispatching to it.
// Keeping the relay out of reach of the package holding the key makes that a
// property of the import graph, so handing the relay the App's credential
// would take adding an import rather than forgetting to remove one.
func TestTheRelayCannotReachTheCredential(t *testing.T) {
	for _, pkg := range githubAccess {
		mustResolve(t, pkg)
	}
	mustResolve(t, relayImportPath)
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", relayImportPath).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", relayImportPath, err)
	}
	for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if slices.Contains(githubAccess, dep) {
			t.Errorf("%s depends on %s, so the package carrying a caller's token can reach another way to GitHub, or the App's key", relayImportPath, dep)
		}
	}
}

// backlogRulesPackage is the library's backlog package, which reads backlog
// items with a caller's token, as a path from the repo root.
const backlogRulesPackage = libraryDir + "/backlog"

// backlogRulesImportPath is the same package as an import path.
const backlogRulesImportPath = libraryModule + "/backlog"

// backlogPackage is what agtk does with a backlog beside the library's rules,
// with the same token, as a path from the repo root.
const backlogPackage = "source/toolkit/internal/backlog"

// backlogImportPath is the same package as an import path. Spelled out for
// the reason approvalImportPath is: the module root is source/toolkit.
const backlogImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/backlog"

// backlogMayName is everything either backlog package may name from the GitHub
// client package: the read results, the errors that classify a failed read and
// the queued label's name. None of them holds a key or a token, or builds
// anything that mints one.
var backlogMayName = map[string]bool{
	"Issue":                 true,
	"Permission":            true,
	"IssueTrust":            true,
	"Actor":                 true,
	"BodyEdit":              true,
	"LabelEvent":            true,
	"PullRequest":           true,
	"Stack":                 true,
	"StackedPullRequest":    true,
	"ErrNotFound":           true,
	"ErrForbidden":          true,
	"ErrGraphQLUnavailable": true,
	"LabelQueued":           true,
}

// Verify decides whether an unattended session may act on an issue body, and
// reads with a token only (ADR 0028). The Factory App's key has one holder,
// and the review App's installation token reaches every repository it is
// installed on; neither belongs in the package that reads somebody's issue.
//
// Neither backlog package imports a package of agtk's module, so neither can
// reach the one that holds a key. From the client package they name only the
// types and errors their reads return and a label: the Transport and every
// constructor stay out of reach, so a request of their own would take widening
// this list rather than forgetting to remove a call. agtk's package may also
// import the library's, which is held to the same list.
func TestTheBacklogNamesNothingFromTheClientPackageButReadResults(t *testing.T) {
	mustResolve(t, backlogRulesImportPath)
	assertNamesOnlyReadResults(t, backlogRulesPackage, backlogMayName)
	mustResolve(t, backlogImportPath)
	assertNamesOnlyReadResults(t, backlogPackage, backlogMayName, backlogRulesImportPath)
}

// prWaitPackage is the library's prwait package, which watches a pull request with a
// caller's token, as a path from the repo root.
const prWaitPackage = libraryDir + "/prwait"

// prWaitImportPath is the same package as an import path.
const prWaitImportPath = libraryModule + "/prwait"

// prWaitMayName is everything prwait may name from the GitHub client package:
// the results of the reads a poll makes, and ErrForbidden and ErrNotFound, the
// refusals two of those reads may meet. None of them holds a key or a token, or builds
// anything that mints one.
var prWaitMayName = map[string]bool{
	"ErrForbidden":   true,
	"ErrNotFound":    true,
	"PullRequest":    true,
	"CheckRun":       true,
	"WorkflowRun":    true,
	"CombinedStatus": true,
	"CommitStatus":   true,
	"IssueComment":   true,
	"ReviewThread":   true,
}

// A wait reads a pull request with its caller's token and writes nothing, so it has
// no use for the App's key or its installation token. What holds, as for the backlog,
// is that it imports nothing of agtk's module and names only what its reads return:
// reaching a client that posts would take widening this list. From the library it may
// also import reviewloop, which reads the loop's questions out of bytes and cannot
// itself reach the client package.
func TestThePRWaitNamesNothingFromTheClientPackageButReadResults(t *testing.T) {
	mustResolve(t, prWaitImportPath)
	assertNamesOnlyReadResults(t, prWaitPackage, prWaitMayName, reviewLoopRulesImportPath)

	assertCannotReachClient(t, reviewLoopRulesImportPath)
}

// The library's packages that a package held to the client allow-list may import, as
// import paths. None of them may reach the client package.
const (
	reviewLoopRulesImportPath = libraryModule + "/reviewloop"
	ledgerDocImportPath       = libraryModule + "/ledgerdoc"
	postTextImportPath        = libraryModule + "/posttext"
)

// assertCannotReachClient fails when one of pkgs depends on the library's GitHub
// client package, through which a package held to an allow-list of its names would
// reach past it.
func assertCannotReachClient(t *testing.T, pkgs ...string) {
	t.Helper()
	mustResolve(t, clientImportPath)
	for _, pkg := range pkgs {
		mustResolve(t, pkg)
		out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		if slices.Contains(strings.Fields(string(out)), clientImportPath) {
			t.Errorf("%s depends on %s, so its importer can reach past what it names of it", pkg, clientImportPath)
		}
	}
}

// githubHistoryPackage is the library's githubhistory package, which reads a review
// loop's state with a caller's token, as a path from the repo root.
const githubHistoryPackage = libraryDir + "/githubhistory"

// githubHistoryMayName is everything githubhistory may name from the GitHub client
// package: the client that only reads, the pull request it is asked about and the
// error that classifies a missing thing.
var githubHistoryMayName = map[string]bool{
	"ReadClient":  true,
	"PullRequest": true,
	"ErrNotFound": true,
}

// A loop's state decides whether a pull request is merged, and reading it writes
// nothing. The client it is given only reads (TestATokenClientReadsAndNothingElse),
// so naming nothing else from the client package keeps a write or a post out of the
// reader.
func TestTheGitHubHistoryNamesNothingFromTheClientPackageButReads(t *testing.T) {
	mustResolve(t, libraryModule+"/githubhistory")
	assertNamesOnlyReadResults(t, githubHistoryPackage, githubHistoryMayName, reviewLoopRulesImportPath, ledgerDocImportPath)
	assertCannotReachClient(t, reviewLoopRulesImportPath, ledgerDocImportPath)
}

// reviewAnswersPackage is the library's reviewanswers package, which judges who
// answered a loop's question, as a path from the repo root.
const reviewAnswersPackage = libraryDir + "/reviewanswers"

// reviewAnswersMayName is everything reviewanswers may name from the GitHub client
// package: what its reads return, the error that classifies a missing account and
// the comparison of two logins.
var reviewAnswersMayName = map[string]bool{
	"Permission":     true,
	"ErrNotFound":    true,
	"ThreadReply":    true,
	"CommentThread":  true,
	"AnsweredThread": true,
	"SameLogin":      true,
}

// Reading an owner's answer posts nothing and records nothing: its caller hands over
// the threads and the one read of an account's permission.
func TestTheReviewAnswersNameNothingFromTheClientPackageButReadResults(t *testing.T) {
	mustResolve(t, libraryModule+"/reviewanswers")
	assertNamesOnlyReadResults(t, reviewAnswersPackage, reviewAnswersMayName,
		reviewLoopRulesImportPath, ledgerDocImportPath, postTextImportPath)
	assertCannotReachClient(t, reviewLoopRulesImportPath, ledgerDocImportPath, postTextImportPath)
}

// assertNamesOnlyReadResults fails unless every non-test file under dir
// names nothing from the library's GitHub client package outside mayName, and
// imports no other package of either module but those in mayImport. A dir that
// names nothing from it at all fails too, so a guard pointed at the wrong place
// does not pass asserting nothing.
func assertNamesOnlyReadResults(t *testing.T, dir string, mayName map[string]bool, mayImport ...string) {
	t.Helper()
	mustResolve(t, clientImportPath)
	repo := repoRoot(t)
	const modulePrefix = "github.com/pedromvgomes/agentic-toolkit/"
	var offenders []string
	named := 0
	fset := token.NewFileSet()
	err := filepath.Walk(filepath.Join(repo, dir), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		local := ""
		for _, imp := range f.Imports {
			importPath, _ := strconv.Unquote(imp.Path.Value)
			if !strings.HasPrefix(importPath, modulePrefix) && importPath != libraryModule && !strings.HasPrefix(importPath, libraryModule+"/") {
				continue
			}
			if slices.Contains(mayImport, importPath) {
				continue
			}
			if importPath != clientImportPath {
				offenders = append(offenders, rel+" imports "+importPath)
				continue
			}
			local = "github"
			if imp.Name != nil {
				local = imp.Name.Name
			}
			if local == "." || local == "_" {
				offenders = append(offenders, rel+" imports "+clientImportPath+" as "+local)
			}
		}
		if local == "" {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != local {
				return true
			}
			named++
			if !mayName[sel.Sel.Name] {
				offenders = append(offenders, rel+":"+strconv.Itoa(fset.Position(sel.Pos()).Line)+" names github."+sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	if named == 0 {
		t.Fatalf("%s names nothing from %s, so this guard is not where it looks", dir, clientImportPath)
	}
	if len(offenders) > 0 {
		t.Errorf("%s reaches past the read results of %s: %v", dir, clientImportPath, offenders)
	}
}

// A reviewer inherits the operator's environment: agentic.Request carries a
// prompt, a model and a workdir, and nothing that would strip a variable off
// the child.
//
// So a token placed in this process's environment is a token every reviewer
// reads. Holding it in memory and passing it as an argument is what keeps it
// out of theirs, and os.Setenv is the one call that would undo that silently.
func TestTheCredentialIsNeverPutIntoTheProcessEnvironment(t *testing.T) {
	repo := repoRoot(t)
	var offenders []string
	fset := token.NewFileSet()
	for _, dir := range environmentSurface {
		err := filepath.Walk(filepath.Join(repo, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if parseErr != nil {
				return parseErr
			}
			rel := filepath.ToSlash(mustRel(t, repo, path))
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || pkg.Name != "os" {
					return true
				}
				// monitor/start.go reads the environment to filter what the
				// detached collector inherits; it adds nothing to it.
				if sel.Sel.Name == "Environ" && rel == "source/toolkit/internal/monitor/start.go" {
					return true
				}
				if sel.Sel.Name == "Setenv" || sel.Sel.Name == "Environ" {
					offenders = append(offenders, rel+" calls os."+sel.Sel.Name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("the credential packages touch the process environment, which every reviewer inherits: %v", offenders)
	}
}

// registrationWriter is the one file in the credential surface that writes to
// disk. It persists the App registration, which is the point of `register`;
// everything around it handles the minted token, which must never be written.
const registrationWriter = "source/toolkit/internal/githubapp/credential.go"

// A token that reached disk would outlive the command that minted it, and the
// whole point of minting per run is that nothing persists.
//
// The whole credential surface is walked rather than the one file that mints
// tokens. A guard that reads a single file names a property of that file: a
// write added in any sibling — the file that holds the API calls the token is
// spent on, most obviously — satisfies it while making its claim false.
func TestNoInstallationTokenIsWrittenAnywhere(t *testing.T) {
	repo := repoRoot(t)
	banned := []string{"os.WriteFile", "os.Create", "os.OpenFile"}

	var offenders []string
	for _, dir := range credentialSurface {
		err := filepath.Walk(filepath.Join(repo, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel := filepath.ToSlash(mustRel(t, repo, path))
			if rel == registrationWriter {
				return nil
			}
			body, readErr := os.ReadFile(path) // #nosec G304 -- a .go file inside this repository
			if readErr != nil {
				return readErr
			}
			for lineNo, line := range strings.Split(string(body), "\n") {
				for _, call := range banned {
					if strings.Contains(line, call) {
						offenders = append(offenders, rel+":"+strconv.Itoa(lineNo+1)+" calls "+call)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("the credential surface writes to disk outside %s; an installation token that reached disk would outlive the run that minted it: %v",
			registrationWriter, offenders)
	}
}

// signingKeyMode is the permission every file cloud init writes carries. ssh
// refuses a private key that anyone but its owner can read, and a wider mode
// hands the key to every other account on the machine.
const signingKeyMode = 0o600

// Cloud init is the opposite of the credential surface: writing the signing
// key to ~/.ssh is the whole point of the command, so it sits outside
// credentialSurface, whose guard bans every disk write. What holds instead is
// that the write exists and is owner-only.
//
// Every os.OpenFile and os.WriteFile in the package must name signingKeyMode
// as a literal, and os.Create, which always opens at 0666 before the umask, is
// refused outright. At least one os.OpenFile must be found, so a write moved
// behind a helper this walk does not recognise fails the test rather than
// leaving it asserting nothing.
func TestCloudInitWritesTheSigningKeyOwnerOnly(t *testing.T) {
	mustResolve(t, cloudInitImportPath)
	repo := repoRoot(t)
	var offenders []string
	openFiles := 0
	fset := token.NewFileSet()
	err := filepath.Walk(filepath.Join(repo, cloudInitPackage), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if parseErr != nil {
			return parseErr
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "os" {
				return true
			}
			at := rel + ":" + strconv.Itoa(fset.Position(call.Pos()).Line)
			switch sel.Sel.Name {
			case "Create":
				offenders = append(offenders, at+" calls os.Create, which opens at 0666")
			case "OpenFile", "WriteFile":
				if sel.Sel.Name == "OpenFile" {
					openFiles++
				}
				if len(call.Args) != 3 {
					return true
				}
				lit, ok := call.Args[2].(*ast.BasicLit)
				if !ok || lit.Kind != token.INT {
					offenders = append(offenders, at+" calls os."+sel.Sel.Name+" with a mode that is not a literal")
					return true
				}
				mode, parseErr := strconv.ParseInt(lit.Value, 0, 64)
				if parseErr != nil || mode != signingKeyMode {
					offenders = append(offenders, at+" calls os."+sel.Sel.Name+" with mode "+lit.Value)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", cloudInitPackage, err)
	}
	if openFiles == 0 {
		t.Fatalf("%s has no os.OpenFile call, so the signing key write this guard checks is not where it looks", cloudInitPackage)
	}
	if len(offenders) > 0 {
		t.Errorf("cloud init writes a file wider than %#o; a signing key anyone else can read is a key they can sign as you with: %v",
			signingKeyMode, offenders)
	}
}

// approvalPackage owns the approval event and the one call that sends it, as a
// path from the repo root.
const approvalPackage = "source/toolkit/internal/reviewapprove"

// approvalImportPath is the same package as an import path.
//
// Spelled out rather than built from approvalPackage: the module root is
// source/toolkit, so the import path is not the module path joined to the
// repo-relative path, and deriving one from the other yields a package that
// does not exist. Nothing reports that — `go list -deps` simply never emits it,
// and the test below passes without testing anything.
const approvalImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/reviewapprove"

// Approval is a GitHub review with event APPROVE, and one package names it.
//
// The guarantee is that the code does not exist where it must not, rather than
// that a prompt was told not to write it. This is the weaker of the two checks
// that make it so — it holds only until somebody spells the event differently —
// and it is here because a stray literal is the cheap mistake the import graph
// would not notice.
func TestOnlyOnePackageNamesTheApprovalEvent(t *testing.T) {
	repo := repoRoot(t)
	var offenders []string
	err := walkShippedGo(repo, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		if rel == "source/toolkit/internal/cli/tests/credential_surface_test.go" || strings.HasPrefix(rel, approvalPackage+"/") {
			return nil
		}
		body, readErr := os.ReadFile(path) // #nosec G304 -- a .go file inside this repository
		if readErr != nil {
			return readErr
		}
		for lineNo, line := range strings.Split(string(body), "\n") {
			if strings.Contains(line, `"APPROVE"`) {
				offenders = append(offenders, rel+":"+strconv.Itoa(lineNo+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("the approval event is named outside %s: %v", approvalPackage, offenders)
	}
}

// A review run must not be able to approve the code it just reviewed. That is
// the hazard GitHub blocks GITHUB_TOKEN approvals to prevent, and ADR 0006
// makes it a property of the import graph.
//
// The load-bearing half of the pair. A literal ban holds only while the event
// is spelt one way; an import that does not exist cannot be reached however it
// is spelt, and adding one is a deliberate act rather than a forgotten
// deletion.
func TestNoReviewPathCanReachTheApproval(t *testing.T) {
	mustResolve(t, approvalImportPath)
	for _, pkg := range []string{
		"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun",
		"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost",
		"github.com/pedromvgomes/agentic-toolkit/internal/review",
		"github.com/pedromvgomes/agentic-toolkit/internal/curator",
	} {
		out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if dep == approvalImportPath {
				t.Errorf("%s depends on %s, so a review run can reach the code that approves it", pkg, approvalImportPath)
			}
		}
	}
}

// writeEndpoints are the API paths that would change what is in the
// repository, as they appear in a request path.
//
// Matched as path fragments rather than as words. "merge" is a word this
// codebase uses constantly — a merge base is where a change is measured from —
// and a guard that fired on it would be turned off within a week.
var writeEndpoints = []string{
	"/contents/",
	"/git/refs",
	"/git/blobs",
	"/git/trees",
	"/git/commits",
	"/git/tags",
	"/merges",
	"/merge",
}

// fileReader is the one file that may name the contents endpoint, however it is
// spelled, and only to read: the same path written to with another method changes a
// file.
const fileReader = clientPackage + "/files.go"

// The App holds `contents: write` only so that its approvals count.
//
// GitHub weighs a review by whether its author can push, and drops one from an
// author who cannot out of the set it decides from — so without the grant an
// approval reads as APPROVED and satisfies nothing. ADR 0009.
//
// The grant is wider than the use, and this is what keeps the difference
// honest. Removing the permission breaks approval silently; removing this
// guard breaks nothing visibly, which is why the guard rather than a convention
// carries the claim that the permission is held and never spent.
func TestNothingInTheBinaryWritesToARepository(t *testing.T) {
	repo := repoRoot(t)
	var offenders []string
	reads := false
	err := walkShippedGo(repo, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		if rel == "source/toolkit/internal/cli/tests/credential_surface_test.go" {
			return nil
		}
		body, readErr := os.ReadFile(path) // #nosec G304 -- a .go file inside this repository
		if readErr != nil {
			return readErr
		}
		for lineNo, line := range strings.Split(string(body), "\n") {
			for _, endpoint := range writeEndpoints {
				if strings.Contains(line, `"`+endpoint) || strings.Contains(line, endpoint+`"`) {
					offenders = append(offenders, rel+":"+strconv.Itoa(lineNo+1)+" names "+endpoint)
				}
			}
			if strings.Contains(line, "/contents/") && rel != fileReader && !strings.HasSuffix(rel, "_test.go") {
				offenders = append(offenders, rel+":"+strconv.Itoa(lineNo+1)+" names /contents/, which only "+fileReader+" may")
			}
		}
		if rel == fileReader {
			reads = strings.Count(string(body), "http.Method") == 1 && strings.Contains(string(body), "http.MethodGet")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("the binary names an endpoint that writes to a repository; the App holds contents: write only so that its approvals count: %v", offenders)
	}
	if !reads {
		t.Errorf("%s may name the contents endpoint because it only reads with it, and it makes another request than one GET", fileReader)
	}
	if _, app := reflect.TypeFor[*githubapp.Client]().MethodByName("ReadFile"); app {
		t.Error("the App's client can name a file of a repository, which only a token's client may")
	}
}

// A token from the environment belongs to whoever set it, not to the App, and
// a review posted under it is invisible to the reads that decide which head was
// reviewed, which thread is a finding's and what approval may count.
//
// So the read client a token builds reads and does nothing else; labels, the
// one thing a token writes, are written only by LabelClient. The compiler
// already refuses the read client at every call site that posts; this keeps a
// write method from being added to it, which would make that refusal a matter
// of nobody calling it.
func TestATokenClientReadsAndNothingElse(t *testing.T) {
	read := reflect.TypeFor[*github.ReadClient]()
	if read.Implements(reflect.TypeFor[reviewapprove.GitHub]()) {
		t.Errorf("%s satisfies reviewapprove.GitHub, so a token could approve a pull request", read)
	}
	if read.NumMethod() == 0 {
		t.Fatalf("%s has no methods, so this guard asserts nothing", read)
	}
	for i := range read.NumMethod() {
		if name := read.Method(i).Name; !strings.HasPrefix(name, "Read") {
			t.Errorf("%s has %s, and everything a token client does is a read", read, name)
		}
	}
}

// libraryImportPrefix is the path prefix of the libraries that read a token or
// a signing key from the environment on a caller's behalf.
const libraryImportPrefix = "go.vipengele.org/"

// A library that reads the environment hands its package a secret the
// credential guards above never see, unless the package is on the list they
// walk. So a package that imports one has to be on environmentSurface: adding
// the import without adding the package fails here.
//
// While no package imports the prefix the walk finds nothing and the test
// passes by design: it constrains an import graph that has no such edge, and
// fails the moment one appears outside the list.
//
// This repository's library shares the prefix and reads nothing of its own
// (TestTheLibraryReadsStartsAndPrintsNothing), so importing it is not counted.
func TestEveryPackageImportingALibraryIsOnTheEnvironmentSurface(t *testing.T) {
	repo := repoRoot(t)

	onSurface := map[string]bool{}
	for _, dir := range environmentSurface {
		onSurface[dir] = true
	}
	if !onSurface["source/toolkit/internal/cli"] {
		t.Error("source/toolkit/internal/cli, the command layer, is not on environmentSurface")
	}

	fset := token.NewFileSet()
	var offenders []string
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			return parseErr
		}
		for _, imp := range f.Imports {
			importPath, unquoteErr := strconv.Unquote(imp.Path.Value)
			if unquoteErr != nil || !strings.HasPrefix(importPath, libraryImportPrefix) ||
				importPath == libraryModule || strings.HasPrefix(importPath, libraryModule+"/") {
				continue
			}
			rel := filepath.ToSlash(mustRel(t, repo, path))
			if pkg := filepath.ToSlash(filepath.Dir(rel)); !onSurface[pkg] {
				offenders = append(offenders, rel+" imports "+importPath+" outside environmentSurface")
			}
		}
		return nil
	}
	for _, dir := range []string{"source/toolkit", libraryDir} {
		if err := filepath.WalkDir(filepath.Join(repo, dir), walk); err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("a package that imports %s reads the environment and is not on environmentSurface: %v", libraryImportPrefix, offenders)
	}
}

// A repository's labels, and which of them an issue carries, are the one thing
// a token writes (ADR 0034), so each label event names whoever holds the
// token. A label carries no author the ByViewer reads consult, so writing one
// under that identity leaves the review bookkeeping as it was.
//
// The client that writes them creates, updates and deletes labels and labels
// an issue, and does nothing else. Another method on it, or a label write on
// *githubapp.Client, reachable with the App's installation token, would widen
// what is written past what this guard was written to allow.
// TestNoClientHandsOutItsTransport keeps what it wraps out of reach.
func TestALabelClientWritesLabelsAndNothingElse(t *testing.T) {
	label := reflect.TypeFor[*github.LabelClient]()
	if label.Implements(reflect.TypeFor[reviewapprove.GitHub]()) {
		t.Errorf("%s satisfies reviewapprove.GitHub, so a token could approve a pull request", label)
	}
	want := map[string]bool{
		"CreateLabel": true, "UpdateLabel": true, "DeleteLabel": true, "AddLabelToIssue": true, "RemoveLabelFromIssue": true,
	}
	got := map[string]bool{}
	for i := range label.NumMethod() {
		got[label.Method(i).Name] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s has methods %v; a label client creates, updates and deletes labels and labels and unlabels an issue, and does nothing else", label, got)
	}
	client := reflect.TypeFor[*githubapp.Client]()
	for _, name := range []string{"CreateLabel", "UpdateLabel", "DeleteLabel", "AddLabelToIssue", "RemoveLabelFromIssue"} {
		if _, ok := client.MethodByName(name); ok {
			t.Errorf("%s has %s, so a label is written outside the client that exists to write it", client, name)
		}
	}
}

// The ingest token packages, as paths from the repo root and as import paths.
// The import paths are spelled out for the reason approvalImportPath is: the
// module root is source/toolkit.
const (
	usageTokenPackage     = "source/toolkit/internal/usagetoken"
	usageIngestPackage    = "source/toolkit/internal/usageingest"
	usageTokenImportPath  = "github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
	usageIngestImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	collectorImportPath   = "github.com/pedromvgomes/agentic-toolkit/internal/collector"
	sessionInitImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
	monitorPackage        = "source/toolkit/internal/monitor"
	monitorImportPath     = "github.com/pedromvgomes/agentic-toolkit/internal/monitor"
)

// The ingest token is a credential of its own, sent to a host that is not
// GitHub's. A package that holds it and can reach the App's key could send
// that key, or an installation token minted from it, to the same host; keeping
// both out of reach of the credential package makes that a matter of adding an
// import rather than forgetting to remove one. sessioninit holds no token, and
// is held to the same rule because it builds the body posted to the collector.
func TestTheIngestTokenPackagesCannotReachTheCredential(t *testing.T) {
	for _, pkg := range githubAccess {
		mustResolve(t, pkg)
	}
	for _, pkg := range []string{usageTokenImportPath, usageIngestImportPath, collectorImportPath, sessionInitImportPath, monitorImportPath} {
		mustResolve(t, pkg)
		out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if slices.Contains(githubAccess, dep) {
				t.Errorf("%s depends on %s, so a package on the usage ingest path can reach GitHub, or the App's key", pkg, dep)
			}
		}
	}
}

// sessionreg posts to a port any process on the machine can hold, so it sends no
// credential. Keeping the package that holds the App's key, and the ones that
// use the ingest token, out of its dependencies makes reaching one a matter of
// adding an import rather than forgetting to remove one.
func TestTheSessionRegistrationClientCannotReachACredentialHolder(t *testing.T) {
	forbidden := append([]string{usageTokenImportPath, usageIngestImportPath, monitorImportPath, collectorImportPath}, githubAccess...)
	for _, pkg := range forbidden {
		mustResolve(t, pkg)
	}
	const pkg = "github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	mustResolve(t, pkg)
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", pkg).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pkg, err)
	}
	for dep := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if slices.Contains(forbidden, dep) {
			t.Errorf("%s depends on %s", pkg, dep)
		}
	}
}

// usageTokenEnvVar is the variable the ingest token is read from.
const usageTokenEnvVar = "AGTK_USAGE_TOKEN"

// envReaders are the calls that read one environment variable by name.
var envReaders = map[string]bool{"Getenv": true, "LookupEnv": true}

// One package reads the ingest token from the environment, so one package
// decides how it is trimmed, parsed and refused. Anywhere else the name is a
// string literal, or usagetoken.EnvVar is passed to a call that reads a
// variable, is a second reader whose token skips those checks.
func TestOnlyTheTokenPackageReadsTheIngestToken(t *testing.T) {
	if usagetoken.EnvVar != usageTokenEnvVar {
		t.Fatalf("usagetoken.EnvVar is %q, want %q, so this guard looks for the wrong name", usagetoken.EnvVar, usageTokenEnvVar)
	}
	repo := repoRoot(t)
	var offenders []string
	readsInPackage := 0
	fset := token.NewFileSet()
	err := walkShippedGo(repo, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		inPackage := strings.HasPrefix(rel, usageTokenPackage+"/")
		tokenPkg := ""
		for _, imp := range f.Imports {
			if importPath, _ := strconv.Unquote(imp.Path.Value); importPath == usageTokenImportPath {
				tokenPkg = "usagetoken"
				if imp.Name != nil {
					tokenPkg = imp.Name.Name
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			at := rel + ":" + strconv.Itoa(fset.Position(n.Pos()).Line)
			switch n := n.(type) {
			case *ast.BasicLit:
				if n.Kind == token.STRING && strings.Contains(n.Value, usageTokenEnvVar) && !inPackage {
					offenders = append(offenders, at+" names "+usageTokenEnvVar)
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || !envReaders[sel.Sel.Name] {
					return true
				}
				for _, arg := range n.Args {
					if inPackage {
						if id, ok := arg.(*ast.Ident); ok && id.Name == "EnvVar" {
							readsInPackage++
						}
						continue
					}
					if a, ok := arg.(*ast.SelectorExpr); ok && a.Sel.Name == "EnvVar" {
						if x, ok := a.X.(*ast.Ident); ok && tokenPkg != "" && x.Name == tokenPkg {
							offenders = append(offenders, at+" reads usagetoken.EnvVar")
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if readsInPackage == 0 {
		t.Fatalf("%s reads EnvVar nowhere this walk recognises, so the guard is not where it looks", usageTokenPackage)
	}
	if len(offenders) > 0 {
		t.Errorf("the ingest token is read outside %s: %v", usageTokenPackage, offenders)
	}
}

// githubAPI is the one host a GitHub credential is sent to.
const githubAPI = "https://api.github.com"

// authorizationSenders are the packages that set an Authorization header, and
// the host each sends it to: GitHub's API, or for usageingest the endpoint
// its token names, which TestTheIngestTokenGoesToTheHostItNames checks.
var authorizationSenders = map[string]bool{
	clientPackage:                         true,
	"source/toolkit/internal/relay":       true,
	"source/toolkit/internal/usageingest": true,
}

// A credential sent to a host that is not GitHub's leaves GitHub's reach and
// any revocation GitHub offers. One package does that on purpose, with the
// ingest token, to the host the token itself names. Everywhere else a
// credential goes to api.github.com: an Authorization header set in any other
// package, a GitHub client pointed at another origin outside a test, or a
// base URL other than GitHub's in the packages that send one, fails here. The
// ingest sender names no URL of its own, so the host it sends to can only be
// the one it is given.
func TestOnlyTheIngestSenderSendsACredentialOffGitHub(t *testing.T) {
	if github.DefaultBaseURL != githubAPI {
		t.Errorf("github.DefaultBaseURL is %q, want %q", github.DefaultBaseURL, githubAPI)
	}
	repo := repoRoot(t)
	var offenders []string
	setters := map[string]int{}
	relayBase := ""
	fset := token.NewFileSet()
	err := walkShippedGo(repo, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		pkg := filepath.ToSlash(filepath.Dir(rel))
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			at := rel + ":" + strconv.Itoa(fset.Position(n.Pos()).Line)
			switch n := n.(type) {
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "SetBasicAuth":
					offenders = append(offenders, at+" sets basic auth")
				case "Set", "Add":
					if len(n.Args) == 2 {
						if lit, ok := n.Args[0].(*ast.BasicLit); ok && strings.EqualFold(strings.Trim(lit.Value, "\"`"), "Authorization") {
							setters[pkg]++
							if !authorizationSenders[pkg] {
								offenders = append(offenders, at+" sets an Authorization header")
							}
						}
					}
				case "WithBaseURL":
					offenders = append(offenders, at+" points a GitHub client at another origin")
				}
			case *ast.ValueSpec:
				if pkg != "source/toolkit/internal/relay" {
					return true
				}
				for i, name := range n.Names {
					if name.Name == "baseURL" && i < len(n.Values) {
						if lit, ok := n.Values[i].(*ast.BasicLit); ok {
							relayBase, _ = strconv.Unquote(lit.Value)
						}
					}
				}
			case *ast.BasicLit:
				if pkg == usageIngestPackage && n.Kind == token.STRING && strings.Contains(n.Value, "://") {
					offenders = append(offenders, at+" names a URL in the ingest sender, which sends only to its token's endpoint")
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if setters[usageIngestPackage] == 0 {
		t.Fatalf("%s sets no Authorization header this walk recognises, so the guard is not where it looks", usageIngestPackage)
	}
	if relayBase != githubAPI {
		t.Errorf("the relay's baseURL is %q, want %q", relayBase, githubAPI)
	}
	if len(offenders) > 0 {
		t.Errorf("a credential can reach a host other than GitHub's outside %s: %v", usageIngestPackage, offenders)
	}
}

// recordingDoer answers every request with an empty accepted batch and keeps
// the URL and Authorization header of each.
type recordingDoer struct {
	urls  []*url.URL
	auths []string
}

func (d *recordingDoer) Do(req *http.Request) (*http.Response, error) {
	d.urls = append(d.urls, req.URL)
	d.auths = append(d.auths, req.Header.Get("Authorization"))
	n := 0
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		n = strings.Count(string(raw), `"request_id"`)
	}
	body := `{"schema_version":1,"accepted":` + strconv.Itoa(n) + `,"rejected":[],"token":{"state":"active","expires_at":null}}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// ingestToken mints a v1 ingest token naming endpoint, as token.md lays it out.
func ingestToken(t *testing.T, endpoint string) usagetoken.Token {
	t.Helper()
	b64 := base64.RawURLEncoding
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	body := "agtk_v1." + b64.EncodeToString([]byte(endpoint)) + ".k1." + b64.EncodeToString(secret)
	sum := sha256.Sum256([]byte(body))
	check := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))[:6]
	tok, err := usagetoken.Parse(body + "." + check)
	if err != nil {
		t.Fatalf("mint a token for %s: %v", endpoint, err)
	}
	return tok
}

// The ingest token goes to the endpoint it names and to no other: two tokens
// naming two hosts send to two hosts, each with its own token, so the host is
// read from the token and not from anything the sender holds.
func TestTheIngestTokenGoesToTheHostItNames(t *testing.T) {
	row := usagerow.Row{
		RequestID:             "req_1",
		SessionID:             "s",
		Harness:               usagerow.Harness,
		Timestamp:             time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		MonitoringEnvironment: "LOCAL",
	}
	for _, endpoint := range []string{"https://ingest.example.com", "https://usage.example.org/prefix"} {
		tok := ingestToken(t, endpoint)
		doer := &recordingDoer{}
		sender, err := usageingest.NewSender(tok, usageingest.Options{Doer: doer})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sender.Send(context.Background(), []usagerow.Row{row}); err != nil {
			t.Fatalf("send to %s: %v", endpoint, err)
		}
		if len(doer.urls) == 0 {
			t.Fatalf("nothing was sent to %s, so this guard asserts nothing", endpoint)
		}
		want, err := url.Parse(endpoint + usageingest.IngestPath)
		if err != nil {
			t.Fatal(err)
		}
		for i, got := range doer.urls {
			if got.Scheme != want.Scheme || got.Host != want.Host || got.Path != want.Path {
				t.Errorf("the token naming %s was sent to %s", endpoint, got)
			}
			if doer.auths[i] != "Bearer "+tok.String() {
				t.Errorf("the request to %s carried another credential than the token naming it", got)
			}
		}
	}
}
