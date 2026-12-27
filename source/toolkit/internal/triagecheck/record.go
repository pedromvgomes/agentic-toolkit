package triagecheck

import (
	"bytes"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

var (
	// issueRef is a deferral's issue: owner/repo#N, a bare #N, or an issue URL.
	issueRef = regexp.MustCompile(`^(?:(?P<repo>[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#(?P<number>[0-9]+)$` +
		`|^https://github\.com/(?P<urlrepo>[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/issues/(?P<urlnumber>[0-9]+)$`)
	// repoName is an owner/repo as gh names a repository.
	repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	// citation is a dismissal's evidence: path:line or path:start-end. A single
	// trailing newline is tolerated and is not part of the end.
	citation = regexp.MustCompile(`^(?P<path>[^:]+):(?P<start>[0-9]+)(?:-(?P<end>[0-9]+))?\n?$`)
)

func group(re *regexp.Regexp, m []string, name string) string {
	return m[re.SubexpIndex(name)]
}

// field is one field a record reads from a document's items, and the kinds it
// may hold. fingerprint is required; every other field may be absent.
type field struct {
	key   string
	kinds []string
}

var (
	findingFields = []field{{"fingerprint", []string{ledgerdoc.KindStr}}, {"severity", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"category", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"path", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"start_line", []string{ledgerdoc.KindInt, ledgerdoc.KindNone}}, {"end_line", []string{ledgerdoc.KindInt, ledgerdoc.KindNone}}, {"origin", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}}
	decisionFields = []field{{"fingerprint", []string{ledgerdoc.KindStr}}, {"decision", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"outcome", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"escalation", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"evidence", []string{ledgerdoc.KindList, ledgerdoc.KindNone}}, {"reason", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"reachable_by", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"loses", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"not_worth_fixing", []string{ledgerdoc.KindBool, ledgerdoc.KindNone}}, {"not_worth_because", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"no_gain", []string{ledgerdoc.KindBool, ledgerdoc.KindNone}}, {"no_gain_because", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"gap_because", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"harm", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"commit", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"test", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"fix_files", []string{ledgerdoc.KindList, ledgerdoc.KindNone}},
		{"issue", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"accepted_by", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"risk", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"tracked", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"redesign", []string{ledgerdoc.KindBool, ledgerdoc.KindNone}}, {"same_as", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}}
	verdictFields = []field{{"fingerprint", []string{ledgerdoc.KindStr}}, {"verdict", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"reason", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}}
	checkFixFields = []field{{"fingerprint", []string{ledgerdoc.KindStr}}, {"outcome", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"commit", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"test", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}},
		{"fix_files", []string{ledgerdoc.KindList, ledgerdoc.KindNone}}, {"redesign", []string{ledgerdoc.KindBool, ledgerdoc.KindNone}}}
	otherCommitFields = []field{{"commit", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}, {"reason", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}}}
)

// shaped appends to errs every way items is not a list of objects whose fields
// hold the kinds fields names, and returns the objects when it is. A document
// of the wrong shape is a violation of the step, not a crash: the record
// rejects the report as for any other violation.
func shaped(items any, name string, fields []field, errs *[]string) ([]obj, bool) {
	list, ok := items.([]any)
	if !ok {
		*errs = append(*errs, fmt.Sprintf("the %s are a %s, not a list", name, ledgerdoc.KindOf(items)))
		return nil, false
	}
	out := make([]obj, 0, len(list))
	whole := true
	for n, raw := range list {
		where := fmt.Sprintf("%s %d", name, n)
		item, isObj := raw.(obj)
		if !isObj {
			*errs = append(*errs, fmt.Sprintf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw)))
			whole = false
			continue
		}
		for _, f := range fields {
			value, err := ledgerdoc.Require(item, f.key, f.kinds, where, f.key != "fingerprint")
			if err == nil && f.key == "evidence" && value != nil {
				err = ledgerdoc.RequireStrings(item, f.key, where)
			}
			if err != nil {
				*errs = append(*errs, err.Error())
				whole = false
			}
		}
		out = append(out, item)
	}
	return out, whole
}

// isInjected reports whether a finding is a prompt-injection finding, matched
// as the review pipeline matches it, case and surrounding whitespace set
// aside: the category itself, or the category followed by a colon and a
// qualifier. A prefix alone is not enough, so a category such as
// security:prompt-injectionX is not one.
//
// The category is a model's text: a refusal keyed on its exact spelling lets
// Security or a trailing space walk past it. A finding with no category is
// not one.
func isInjected(f obj) bool {
	category := categoryOf(f)
	return category == promptInjection || strings.HasPrefix(category, promptInjection+":")
}

// categoryOf is a finding's category with surrounding whitespace stripped and
// lower-cased, and empty when it has none.
func categoryOf(f obj) string {
	s, _ := f["category"].(string)
	return strings.ToLower(strings.TrimSpace(s))
}

// severityOf is a finding's severity with surrounding whitespace stripped and
// upper-cased, or nil when it has none. The severity is a model's text: a
// filter keyed on its exact spelling lets Red or a trailing space drop a
// defect unseen.
func severityOf(f obj) any {
	s, ok := f["severity"].(string)
	if !ok {
		return nil
	}
	return strings.ToUpper(strings.TrimSpace(s))
}

// originOf is a finding's origin with surrounding whitespace stripped and
// lower-cased, introduced when it has none. A value that is then neither
// origin is returned as it is, for the record to refuse.
func originOf(f obj) string {
	s, ok := f["origin"].(string)
	if !ok {
		return "introduced"
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// needsDecision reports whether a pass must decide a finding. RED and AMBER
// do; GREEN is a remark and does not. A severity that is none of the three
// counts as AMBER, so a spelling nobody anticipated never turns a defect into a
// remark. A prompt-injection finding needs a decision whatever its severity:
// GREEN on one is no reason to leave it out of what only a person may settle.
func needsDecision(f obj) bool {
	return isInjected(f) || severityOf(f) != "GREEN"
}

// NeedsDecision reports whether a pass must decide a finding of the given
// severity and category.
func NeedsDecision(severity, category string) bool {
	return needsDecision(obj{"severity": severity, "category": category})
}

func (c *checker) checkCitations(fp string, evidence any, errs *[]string, what string) {
	list, ok := evidence.([]any)
	if !ok || len(list) == 0 {
		*errs = append(*errs, fmt.Sprintf("%s: a %s cites no code", fp, what))
		return
	}
	for _, cite := range list {
		c.checkCitation(fp, "evidence", cite, errs)
	}
}

// checkCitation fails the step unless cite, which the entry gives as what, is
// a path:line or path:start-end that exists at HEAD.
func (c *checker) checkCitation(fp, what string, cite any, errs *[]string) {
	if problem := c.citationProblem(cite, "HEAD"); problem != "" {
		*errs = append(*errs, fmt.Sprintf("%s: %s %s %s", fp, what, ledgerdoc.Repr(cite), problem))
	}
}

// citationProblem is why cite is not a path:line or path:start-end that exists
// at commit, or "" when it is one.
func (c *checker) citationProblem(cite any, commit string) string {
	m := citation.FindStringSubmatch(ledgerdoc.Str(cite))
	if m == nil {
		return "is not path:line or path:start-end"
	}
	file := group(citation, m, "path")
	// The file lookup and the changed-file lookup key on the same string only
	// when it is canonical: ./a.go reads at HEAD and is never a changed name.
	if path.Clean(file) != file || file == "." || file == ".." || strings.HasPrefix(file, "../") || strings.HasPrefix(file, "/") {
		return "is not a repo-relative path"
	}
	body, ok := c.git.FileAt(commit, file)
	if !ok {
		return "names a file absent at " + commit
	}
	count := countLines(body)
	// A line number too large to hold reads as the largest int64, which
	// is past any file's end.
	start, _ := strconv.ParseInt(group(citation, m, "start"), 10, 64)
	end := start
	if e := group(citation, m, "end"); e != "" {
		end, _ = strconv.ParseInt(e, 10, 64)
	}
	if start < 1 || end < start || end > count {
		return fmt.Sprintf("is outside %s's %d lines at %s", file, count, commit)
	}
	return ""
}

// deferralLabels are the labels the issue a finding is deferred to must
// carry: agtk:deferred and the severity label of the finding. A severity that
// is none of the three counts as AMBER, as it does for whether the finding
// needs a decision.
func deferralLabels(f obj) []string {
	severity, _ := severityOf(f).(string)
	if !slices.Contains(severities, severity) {
		severity = "AMBER"
	}
	return []string{deferredLabel, severityLabel(severity)}
}

// currentRepository is the owner/repo of the checkout's repository as GitHub
// names it, or "" and why it could not be resolved. gh fills {owner}/{repo}
// from the checkout's remote; the answer is read once per run.
func (c *checker) currentRepository() (string, string) {
	if !c.repoRead {
		c.repoRead = true
		res, err := c.gh("api", "repos/{owner}/{repo}", "--jq", ".full_name")
		name := strings.TrimSpace(res.stdout)
		switch {
		case err != nil:
			c.repoErr = err.Error()
		case res.code != 0:
			c.repoErr = res.complaint()
		case !repoName.MatchString(name):
			c.repoErr = "gh did not answer with an owner/repo"
		default:
			c.repo = name
		}
	}
	return c.repo, c.repoErr
}

// checkIssue requires a deferral to name an issue in the repository under
// review that exists, is open, and carries agtk:deferred and the label of the
// finding's severity and no other severity's. An issue in any other
// repository is refused: the reviewed repository's deferrals are read off its
// own labels, so a finding deferred elsewhere drops out of that record. The
// lookups go through gh's REST calls, so a deferral recorded where gh cannot
// answer, or cannot name the current repository, is refused and can be
// recorded again, never accepted on faith.
//
// A bare #N is refused. gh issue create and edit pick their repository with
// gh's own resolver, which honours gh repo set-default, while the current
// repository here comes from the checkout's remotes; in a fork checkout the two
// differ, and a bare number would be read from a repository the issue was
// never created in, where an unrelated issue with the same number and labels
// would pass. A reference that names its repository is checked against the
// repository under review instead.
func (c *checker) checkIssue(fp string, f obj, ref any, errs *[]string) {
	refStr, _ := ref.(string)
	repo, number, issue, ok := c.openIssueUnderReview(fp, ref, "a deferral", "", errs)
	if !ok {
		return
	}
	c.checkIssueLabels(fp, f, refStr, repo, number, issue, errs)
}

// openIssueUnderReview reads the issue ref names, and fails, as a form error,
// unless it names its repository, that repository is the one under review,
// and gh answers with an open issue there. who names the record the issue
// belongs to in the messages, and alt any reference it accepts besides an
// issue. It returns the repository, the issue's number and the issue.
func (c *checker) openIssueUnderReview(fp string, ref any, who, alt string, errs *[]string) (string, string, obj, bool) {
	refStr, _ := ref.(string)
	named, number, ok := c.parseIssueRef(fp, ref, who, alt, errs)
	if !ok {
		return "", "", nil, false
	}
	repo, why := c.currentRepository()
	if repo == "" {
		c.form(errs, "%s: could not confirm issue %s is in the repository under review: "+
			"the current repository could not be resolved: %s", fp, refStr, why)
		return "", "", nil, false
	}
	if !strings.EqualFold(named, repo) {
		c.form(errs, "%s: issue %s is in %s, not %s, the repository under review; %s's issue is "+
			"in the repository under review", fp, refStr, named, repo, who)
		return "", "", nil, false
	}
	issue, ok := c.readOpenIssue(fp, refStr, repo, number, errs)
	if !ok {
		return "", "", nil, false
	}
	return repo, number, issue, true
}

// parseIssueRef reads an issue reference as the repository it names and the
// issue's number. A reference that is not one, names a repository with a dot
// segment, or names no repository is a form error; who and alt word the
// messages as openIssueUnderReview's do.
func (c *checker) parseIssueRef(fp string, ref any, who, alt string, errs *[]string) (string, string, bool) {
	refStr, isStr := ref.(string)
	var m []string
	if isStr {
		m = issueRef.FindStringSubmatch(strings.TrimSpace(refStr))
	}
	named := ""
	if m != nil {
		named = group(issueRef, m, "repo")
		if named == "" {
			named = group(issueRef, m, "urlrepo")
		}
	}
	if m == nil || hasDotSegment(named) {
		c.form(errs, "%s: %s names an issue as owner/repo#N or an issue URL%s, not %s", fp, who, alt, ledgerdoc.Repr(ref))
		return "", "", false // [lydite:exclude_from_mutation][callers read the repository and number only when ok is true]
	}
	if named == "" {
		c.form(errs, "%s: %s names its issue with its repository, not as a bare %s: record the URL "+
			"gh issue create printed, or owner/repo#N", fp, who, strings.TrimSpace(refStr))
		return "", "", false // [lydite:exclude_from_mutation][callers read the repository and number only when ok is true]
	}
	number := group(issueRef, m, "number")
	if number == "" {
		number = group(issueRef, m, "urlnumber")
	}
	return named, number, true
}

// hasDotSegment reports whether the owner/repo named has a . or .. segment,
// which would make the API path it is put in name another resource.
func hasDotSegment(named string) bool {
	if named == "" {
		return false
	}
	for _, seg := range strings.Split(named, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// issueRead is what one read of an issue came to: the open issue, or the form
// error to report, worded for the record and reference that asked.
type issueRead struct {
	issue obj
	fail  func(fp, refStr string) string
}

// readOpenIssue reads issue number of repo through gh, and fails, as a form
// error, unless gh answers with an open issue that is not a pull request. An
// issue is read once per run, however many records name it, so the calls made
// under the ledger lock are one per distinct issue.
func (c *checker) readOpenIssue(fp, refStr, repo, number string, errs *[]string) (obj, bool) {
	key := strings.ToLower(repo) + "#" + number
	read, ok := c.issues[key]
	if !ok {
		read = c.fetchOpenIssue(repo, number)
		if c.issues == nil {
			c.issues = map[string]issueRead{}
		}
		c.issues[key] = read
	}
	if read.fail != nil {
		c.form(errs, "%s", read.fail(fp, refStr))
		return nil, false
	}
	return read.issue, true
}

// fetchOpenIssue makes the gh call readOpenIssue caches.
func (c *checker) fetchOpenIssue(repo, number string) issueRead {
	failure := func(format string, args ...any) issueRead {
		return issueRead{fail: func(fp, refStr string) string {
			return fmt.Sprintf("%s: "+format, append([]any{fp, refStr}, args...)...)
		}}
	}
	res, err := c.gh("api", fmt.Sprintf("repos/%s/issues/%s", repo, number))
	if err != nil {
		return failure("could not confirm issue %[2]s exists: %[3]v", err)
	}
	if res.code != 0 {
		return failure("could not confirm issue %[2]s exists: %[3]s", res.complaint())
	}
	doc, _ := ledgerdoc.ParseJSON([]byte(res.stdout))
	issue, ok := doc.(obj)
	if !ok {
		return failure("could not confirm issue %[2]s exists: gh did not answer with an issue")
	}
	if ledgerdoc.Truthy(issue["pull_request"]) {
		return failure("%[2]s is a pull request, not an issue")
	}
	state, isState := issue["state"].(string)
	if !isState || strings.ToUpper(strings.TrimSpace(state)) != "OPEN" {
		shown := "in no known state"
		if ledgerdoc.Truthy(issue["state"]) {
			shown = ledgerdoc.Str(issue["state"])
		}
		return failure("issue %[2]s is %[3]s, not open", shown)
	}
	return issueRead{issue: issue}
}

// checkIssueLabels requires issue to carry agtk:deferred and the label of
// f's severity, and no other severity's.
func (c *checker) checkIssueLabels(fp string, f obj, refStr, repo, number string, issue obj, errs *[]string) {
	carried := map[string]bool{}
	for _, raw := range ledgerdoc.AsList(issue["labels"]) {
		if label, ok := raw.(obj); ok {
			if name, ok := label["name"].(string); ok {
				carried[name] = true
			}
		}
	}
	want := deferralLabels(f)
	var missing, others []string
	for _, name := range want {
		if !carried[name] {
			missing = append(missing, name)
		}
	}
	for _, sev := range severities {
		if label := severityLabel(sev); carried[label] && !slices.Contains(want, label) {
			others = append(others, label)
		}
	}
	sort.Strings(others)
	if len(others) > 0 {
		c.form(errs, "%s: issue %s carries %s, the label of a finding of another severity; an issue carries one "+
			"severity label, so defer this finding to an issue of its own", fp, refStr, strings.Join(others, ", "))
		return
	}
	if len(missing) > 0 {
		adds := make([]string, len(want))
		for i, name := range want {
			adds[i] = "--add-label " + name
		}
		c.form(errs, "%s: issue %s does not carry %s; every deferral's issue carries %s. Label it with "+
			"gh issue edit %s --repo %s %s (run agtk backlog labels sync --repo %s first "+
			"when the repository lacks the labels)",
			fp, refStr, strings.Join(missing, ", "), strings.Join(want, " and "), number, repo,
			strings.Join(adds, " "), repo)
	}
}

// fix is one finding a step reports fixed: the commit it names, and the files
// a fix of it is expected to touch.
type fix struct {
	fingerprint string
	ref         any
	paths       []any
}

// otherCommits is the commits a report names under other_commits, and whether
// they are well shaped. A report without the key names none.
func otherCommits(report obj, errs *[]string) ([]obj, bool) {
	if report["other_commits"] == nil {
		return nil, true
	}
	return shaped(report["other_commits"], "other_commits", otherCommitFields, errs)
}

// checkOtherCommits requires each of others to be a commit among landed and to
// say why it is there, and adds it to named. They are the commits of a step
// that no fix names: one of several that fix a finding, or a change that fixes
// none, such as a test that kills a surviving mutant.
func (c *checker) checkOtherCommits(landed []string, others []obj, named map[string]bool, errs *[]string) []reviewloop.OtherCommit {
	var out []reviewloop.OtherCommit
	for _, o := range others {
		sha := ""
		if ref := ledgerdoc.AsString(o["commit"]); ref != "" {
			sha = c.git.ResolveCommit(ref)
		}
		if sha == "" {
			*errs = append(*errs, fmt.Sprintf("other_commits: names no commit that exists (%s)", ledgerdoc.Repr(o["commit"])))
			continue
		}
		if !slices.Contains(landed, sha) {
			*errs = append(*errs, fmt.Sprintf("other_commits: %s is not in this step's range", ledgerdoc.Prefix(sha, 12)))
			continue
		}
		named[sha] = true
		reason := strings.TrimSpace(ledgerdoc.AsString(o["reason"]))
		if reason == "" {
			c.form(errs, "other_commits: %s gives no reason it is in this step", ledgerdoc.Prefix(sha, 12))
		}
		out = append(out, reviewloop.OtherCommit{Commit: sha, Reason: reason})
	}
	return out
}

// checkCommits holds a step's fixes, and the other commits its report names,
// against the commits it landed. A commit
// that touches none of a fix's expected files is recorded with a warning,
// since the change that closes a finding can live elsewhere. It returns HEAD
// and the commits the step landed, as the step records them.
func (c *checker) checkCommits(open reviewloop.OpenStep, fixes []fix, others []obj, errs *[]string) (reviewloop.Step, error) {
	var none reviewloop.Step
	after, err := c.git.Head()
	if err != nil {
		return none, err
	}
	start := open.Head
	if !c.git.IsAncestor(start, after) {
		*errs = append(*errs, fmt.Sprintf("HEAD %s does not descend from the step's start %s", ledgerdoc.Prefix(after, 12), ledgerdoc.Prefix(start, 12)))
		return none, nil // [lydite:exclude_from_mutation][callers read HEAD only when the step recorded no violation]
	}
	landed, err := c.git.CommitsBetween(start, after)
	if err != nil {
		return none, err
	}
	named, err := c.checkFixCommits(landed, fixes, errs)
	if err != nil {
		return none, err
	}
	other := c.checkOtherCommits(landed, others, named, errs)
	for _, sha := range landed {
		if !named[sha] {
			*errs = append(*errs, fmt.Sprintf("commit %s is in this step's range and neither a reported fix nor other_commits names it", ledgerdoc.Prefix(sha, 12)))
		}
	}
	if err := c.checkStray(open, errs); err != nil {
		return none, err
	}
	return reviewloop.Step{HeadAfter: after, Commits: landed, OtherCommits: other}, nil
}

// checkFixCommits requires each fix to name a commit among landed, warns of
// one that touches none of its expected files, and returns the commits the
// fixes name.
func (c *checker) checkFixCommits(landed []string, fixes []fix, errs *[]string) (map[string]bool, error) {
	inRange := map[string]bool{}
	for _, sha := range landed {
		inRange[sha] = true
	}
	named := map[string]bool{}
	for _, f := range fixes {
		sha := ""
		if ref, _ := f.ref.(string); ref != "" {
			sha = c.git.ResolveCommit(ref)
		}
		switch {
		case sha == "":
			*errs = append(*errs, fmt.Sprintf("%s: fixed, but names no commit that exists (%s)", f.fingerprint, ledgerdoc.Repr(f.ref)))
		case !inRange[sha]:
			*errs = append(*errs, fmt.Sprintf("%s: fixed by %s, which is not in this step's range", f.fingerprint, ledgerdoc.Prefix(sha, 12)))
		default:
			named[sha] = true
			if err := c.warnIfElsewhere(f, sha); err != nil {
				return nil, err
			}
		}
	}
	return named, nil
}

// warnIfElsewhere warns when sha touches none of the files f expects a fix of
// it to touch. A fix that expects none is not judged.
func (c *checker) warnIfElsewhere(f fix, sha string) error {
	expected := map[string]bool{}
	for _, p := range f.paths {
		if s, _ := p.(string); s != "" {
			expected[s] = true
		}
	}
	if len(expected) == 0 {
		return nil
	}
	files, err := c.git.Touched(sha)
	if err != nil {
		return err
	}
	for p := range expected {
		if files[p] {
			return nil
		}
	}
	c.warnings = append(c.warnings, fmt.Sprintf("%s: fixed by %s, which touches none of %s",
		f.fingerprint, ledgerdoc.Prefix(sha, 12), strings.Join(ledgerdoc.SortedKeys(expected), ", ")))
	return nil
}

// checkStray fails the step when the worktree holds a tracked change, or an
// untracked file that was not there when the step began. The step of a ledger every
// clone reads does not say which were there, so its untracked files are warned of.
func (c *checker) checkStray(open reviewloop.OpenStep, errs *[]string) error {
	changed, untracked, err := c.git.Worktree()
	if err != nil {
		return err
	}
	stray := append([]string{}, changed...)
	if c.ledger.Shared() {
		if len(untracked) > 0 {
			c.strays = []string{"no commit holds these untracked files: " + strings.Join(untracked, ", ")}
		}
		untracked = nil
	}
	for _, p := range untracked {
		if !slices.Contains(open.Untracked, p) {
			stray = append(stray, "?? "+p)
		}
	}
	if len(stray) > 0 {
		*errs = append(*errs, "the worktree holds changes no commit accounts for: "+strings.Join(stray, ", "))
	}
	return nil
}

// orderedFindings is the findings a pass must decide, by fingerprint, in the
// order the review first reported each.
type orderedFindings struct {
	order []string
	byFP  map[string]obj
}

func (o *orderedFindings) set(fp string, v obj) {
	if _, ok := o.byFP[fp]; !ok {
		o.order = append(o.order, fp)
	}
	o.byFP[fp] = v
}

func (c *checker) recordPass(ledger *reviewloop.Ledger, open reviewloop.OpenStep, r RecordOptions) ([]string, error) {
	review, err := c.readDoc(r.Findings)
	if err != nil {
		return nil, err
	}
	var rawFindings any
	if m, ok := review.(obj); ok {
		rawFindings = m["findings"]
	}
	report, err := c.readObj(r.Report)
	if err != nil {
		return nil, err
	}
	rulesBase, err := c.rulesBase(ledger, review, open)
	if err != nil {
		return nil, err
	}
	rawEntries := report["entries"]
	c.acceptances, c.open, c.answered = ledger.Acceptances(), open, ledger.DueAnswers()
	c.locks = c.passLocks(rawFindings, rawEntries)
	reported, _ := splitFindings(named(rawFindings))
	c.findings = reported.byFP
	if open.ReviewedFingerprints {
		maps.DeleteFunc(c.findings, func(fp string, _ obj) bool { return !slices.Contains(open.Reviewed, fp) })
	}
	var errs []string
	// Both documents are judged, so the report names every ill-shaped item.
	findings, okF := shaped(rawFindings, "findings", findingFields, &errs)
	entries, okE := shaped(rawEntries, "report entries", decisionFields, &errs)
	others, okO := otherCommits(report, &errs)
	if !okF || !okE || !okO {
		return errs, nil
	}
	want, seen, remarks := c.matchDecisions(findings, entries, &errs)
	c.checkReviewed(open, want, &errs)
	c.checkAnswered(want, &errs)
	c.checkPassLocks(ledger.Locks(), want, seen, remarks.found, &errs)
	lands := c.landings(open, want)
	var fixes []fix
	for _, fp := range seen.order {
		if f := c.judgeDecision(fp, seen.byFP[fp], want.byFP[fp], lands[fp], &errs); f != nil {
			fixes = append(fixes, *f)
		}
	}
	for _, fp := range remarks.reported.order {
		if f := c.judgeRemark(fp, remarks.reported.byFP[fp], remarks.found.byFP[fp], &errs); f != nil {
			fixes = append(fixes, *f)
		}
	}
	if err := c.checkOutsideEvidence(ledger, review, rulesBase, open, want, seen, &errs); err != nil {
		return nil, err
	}

	if c.allForm(errs) {
		return errs, nil
	}
	step, err := c.checkCommits(open, fixes, others, &errs)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return errs, nil
	}

	entriesOut, unfixed := c.passEntries(open.Pass, want, seen, lands)
	entriesOut = append(entriesOut, c.remarkEntries(open.Pass, remarks)...)
	// The first pass reviews the whole change, so its origin base is the
	// phase's; a later pass's is whatever it was handed, and records nothing.
	// A review document without one, or whose one names no commit, records
	// nothing either. The ledger holds only full commit ids, so a shorter name
	// is recorded as the commit it names.
	originBase := ""
	if base, ok := review.(obj)["origin_base"].(string); ok && open.Pass == 1 {
		originBase = c.git.ResolveCommit(strings.TrimSpace(base))
	}
	step.Fingerprints, step.Unfixed, step.Warnings = sortedOrder(want.order), unfixed, c.warnings
	ledger.AppendPass(step, entriesOut, originBase)
	if rulesBase != "" {
		ledger.SetRulesBase(rulesBase)
	}
	supersede(ledger)
	return nil, nil
}

// rulesBase is the commit the phase's rules are read at, "" when the change is
// compared with the branch it lands on. On every pass it is, in order: the
// ledger's once it holds one; the one the pass's `loop run` review recorded; the
// review document's rules_base, or pull_request.rules_base where a pull request's
// review states it. A pull request can join a stack after its first pass, and a
// document built by hand may leave the base out or name another. One that names
// no commit is refused: without it, the unmerged branches below would count as
// outside the change.
func (c *checker) rulesBase(ledger *reviewloop.Ledger, review any, open reviewloop.OpenStep) (string, error) {
	if recorded := ledger.RulesBase(); recorded != "" {
		return recorded, nil
	}
	if open.RulesBase != "" {
		return open.RulesBase, nil
	}
	doc, _ := review.(obj)
	named := doc["rules_base"]
	if named == nil {
		pr, _ := doc["pull_request"].(obj)
		named = pr["rules_base"]
	}
	if named == nil {
		return "", nil
	}
	base := c.git.ResolveCommit(strings.TrimSpace(ledgerdoc.AsString(named)))
	if base == "" {
		return "", ledgerdoc.Refuse("the review document's rules_base %s names no commit", ledgerdoc.Repr(named))
	}
	return base, nil
}

// landings is the earlier fix each finding of want lands on, by fingerprint:
// the one the pass's review recorded, and for a pass that holds none, as one
// opened by begin does, the one that wrote the finding's lines where the pass
// began.
func (c *checker) landings(open reviewloop.OpenStep, want orderedFindings) map[string]reviewloop.Landing {
	out := map[string]reviewloop.Landing{}
	for _, fp := range want.order {
		f := want.byFP[fp]
		landing, ok := open.LandsOn[fp]
		if !ok {
			landing, ok = c.ledger.LandsOn(reviewloop.LinesOf(f), open.Head)
		}
		if ok {
			out[fp] = landing
		}
	}
	return out
}

// checkFixDue holds the outcome of a finding worth fixing to what the fix it
// lands on allows: a plain fix corrects it once, a redesign replaces it, and
// after that the finding is handed on. from is the chain a finding was carried
// here from after a redesign, which one more redesign replaces. Each error is a
// form error, so the redesign it asks for is still run and reported in the same
// step.
func (c *checker) checkFixDue(fp string, e obj, landing reviewloop.Landing, from string, errs *[]string) {
	outcome, redesign := e["outcome"], ledgerdoc.Truthy(e["redesign"])
	commit := ledgerdoc.Prefix(landing.Commit, 12)
	due := fmt.Sprintf("lands on %s, in a chain whose fix was already corrected once: a redesign", commit)
	spent := fmt.Sprintf("lands on %s, in a chain already redesigned", commit)
	if from != "" {
		due = "was carried here after a redesign: one more redesign"
		spent = "was carried here, and its chain was redesigned again"
	}
	switch c.ledger.NextFix(landing, from) {
	case reviewloop.Correction:
		if outcome == c.handedOn {
			c.form(errs, "%s: %s, and no redesign is due: only a finding whose redesign failed, or that lands on one, is handed on", fp, c.handedOn)
		}
	case reviewloop.Redesign:
		if !redesign || outcome == "unfixed" {
			c.form(errs, "%s: %s fixes it (redesign: true), and it ends %s when the redesign fails", fp, due, c.handedOn)
		}
	case reviewloop.NoFix:
		if outcome != c.handedOn {
			c.form(errs, "%s: %s: no further fix is tried on it, and it ends %s", fp, spent, c.handedOn)
		}
	}
}

// checkReviewed fails the pass when the review `loop run` recorded in it
// reported a finding the findings document leaves out: a pass recorded
// against fewer findings than its review posted would be accounted triaged
// with the rest undecided. A document may carry more, such as threads a
// pull request already held.
func (c *checker) checkReviewed(open reviewloop.OpenStep, want orderedFindings, errs *[]string) {
	if !open.ReviewedFingerprints {
		return
	}
	var missing []string
	for _, fp := range open.Reviewed {
		if _, ok := want.byFP[fp]; !ok {
			missing = append(missing, fp)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		*errs = append(*errs, "the findings document leaves out findings the pass's review reported: "+strings.Join(missing, ", "))
	}
}

// checkAnswered fails the pass when the findings document leaves out a finding
// whose owner answered what happens to it: the answer is due in this pass, and
// one left out would never be carried out.
func (c *checker) checkAnswered(want orderedFindings, errs *[]string) {
	for _, fp := range slices.Sorted(maps.Keys(c.answered)) {
		if _, ok := want.byFP[fp]; !ok {
			c.form(errs, "%s: the owner answered %s, and the findings document leaves it out; this pass carries the answer out", fp, c.answered[fp].Option)
		}
	}
}

// answeredOutcomes is how a finding may end in the pass that carries out the
// owner's answer.
func (c *checker) answeredOutcomes(option string) []string {
	if option == reviewloop.AnswerDefer {
		return []string{"deferred", "accepted"}
	}
	return []string{"fixed", "unfixed", c.handedOn, "accepted"}
}

// remarks is the GREEN remarks a pass's review reported, by fingerprint, in
// the order the review first reported each, and the report entry the report
// gave for each it named. A remark needs no report entry.
type remarks struct {
	found, reported orderedFindings
}

// matchDecisions pairs a pass's decisions with the findings that need one:
// want is every finding the review reported as needing a decision, seen the
// one decision for each that the report gave, and remarks the findings that
// need none with the report entries that name them. A finding whose origin is
// neither origin, a decision for no such finding, a finding decided twice, one
// left undecided and a remark reported twice are each a form error. A
// fingerprint the review reported both as needing a decision and as a remark
// needs a decision.
func (c *checker) matchDecisions(findings, entries []obj, errs *[]string) (orderedFindings, orderedFindings, remarks) {
	for _, f := range findings {
		if !slices.Contains(origins, originOf(f)) {
			c.form(errs, "%s: origin %s is not one of %s", ledgerdoc.Str(f["fingerprint"]), ledgerdoc.Repr(f["origin"]), strings.Join(origins, "|"))
		}
	}
	want, found := splitFindings(findings)
	rem := remarks{found: found, reported: orderedFindings{byFP: map[string]obj{}}}
	seen := orderedFindings{byFP: map[string]obj{}}
	for _, e := range entries {
		fp := ledgerdoc.AsString(e["fingerprint"])
		if _, ok := rem.found.byFP[fp]; ok {
			if _, ok := rem.reported.byFP[fp]; ok {
				c.form(errs, "%s: reported more than once", fp)
				continue
			}
			rem.reported.set(fp, e)
			continue
		}
		if _, ok := want.byFP[fp]; !ok {
			c.form(errs, "%s: a decision for a finding this pass's review did not report as needing one", ledgerdoc.Repr(fp))
			continue
		}
		if _, ok := seen.byFP[fp]; ok {
			c.form(errs, "%s: decided more than once", fp)
			continue
		}
		seen.set(fp, e)
	}
	for _, fp := range want.order {
		if _, ok := seen.byFP[fp]; !ok {
			c.form(errs, "%s: received no decision", fp)
		}
	}
	return want, seen, rem
}

// splitFindings is the findings that need a decision and the GREEN remarks,
// each by fingerprint. A fingerprint reported as both needs a decision.
func splitFindings(findings []obj) (want, found orderedFindings) {
	want, found = orderedFindings{byFP: map[string]obj{}}, orderedFindings{byFP: map[string]obj{}}
	for _, f := range findings {
		if fp := ledgerdoc.AsString(f["fingerprint"]); needsDecision(f) && fp != "" {
			want.set(fp, f)
		}
	}
	for _, f := range findings {
		fp := ledgerdoc.AsString(f["fingerprint"])
		if _, decided := want.byFP[fp]; !needsDecision(f) && fp != "" && !decided {
			found.set(fp, f)
		}
	}
	return want, found
}

// named is the objects of raw that name a fingerprint, whatever else is wrong
// with raw: a document of the wrong shape still holds valid judgements.
func named(raw any) []obj {
	var out []obj
	for _, item := range ledgerdoc.AsList(raw) {
		if o, ok := item.(obj); ok && ledgerdoc.AsString(o["fingerprint"]) != "" {
			out = append(out, o)
		}
	}
	return out
}

// passLocks is what a pass's documents fix when the report is rejected: each
// finding, its severity, category and origin, each harm other than none, the
// unlikely conditions a decision rests on, and that a finding decided otherwise
// was not dismissed. A harm of none is fixed beside several conditions, which
// decide the finding together with it. A value that is not one
// the contract knows is not locked, so it can be corrected, and neither is a
// decision that holds a finding worth fixing on no valid reach or loss.
//
// That a finding stays in the document is locked only when the pass's review did
// not record what it reported. When it did, checkReviewed requires those
// findings of every report, and any other the document names may be left out: it
// is a thread that still waits on the pull request, or another review's.
func (c *checker) passLocks(rawFindings, rawEntries any) reviewloop.Locks {
	locks := reviewloop.Locks{}
	want, found := splitFindings(named(rawFindings))
	reviewed := func(fp string) bool { return c.open.ReviewedFingerprints && slices.Contains(c.open.Reviewed, fp) }
	for _, findings := range []orderedFindings{want, found} {
		for fp, f := range findings.byFP {
			if !c.open.ReviewedFingerprints {
				locks.Set(fp, reviewloop.LockFinding, reviewloop.LockSet)
			}
			severity, isStr := severityOf(f).(string)
			switch {
			case reviewed(fp) && found.byFP[fp] != nil:
				// The review recorded it as a finding to decide, so a remark's
				// severity on it is a mistake, and checkReviewed refuses it.
			case slices.Contains(severities, severity):
				locks.Set(fp, reviewloop.LockSeverity, severity)
			case isStr || f["severity"] == nil:
				locks.Set(fp, reviewloop.LockDecisionDue, reviewloop.LockSet)
			}
			if category := categoryOf(f); category != "" {
				locks.Set(fp, reviewloop.LockCategory, category)
			}
			// A finding with no origin is introduced, and is locked as that.
			_, isStr = f["origin"].(string)
			if origin := originOf(f); (isStr || f["origin"] == nil) && slices.Contains(origins, origin) {
				locks.Set(fp, reviewloop.LockOrigin, origin)
			}
		}
	}
	for _, e := range named(rawEntries) {
		fp := ledgerdoc.AsString(e["fingerprint"])
		needs, valid := c.validNeeds(fp, e)
		if valid {
			locks.Set(fp, reviewloop.LockNeeds, needsText(needs))
		}
		if harm := ledgerdoc.AsString(e["harm"]); slices.Contains(harms, harm) && (harm != "none" || len(needs) >= severalNeeds) {
			locks.Set(fp, reviewloop.LockHarm, harm)
		}
		var unfounded []string
		if worthFixing(e) {
			unfounded = c.worthFixingErrors(fp, e)
		}
		// A match the checker refuses is decided again as if nothing had been
		// accepted, so it holds that decision to nothing.
		if decidedOtherwise(e) && sameAs(e) == "" && len(unfounded) == 0 {
			held := reviewloop.LockSet
			if c.tooUnlikely(fp, e) {
				held = reviewloop.LockUnlessNeeds
			}
			locks.Set(fp, reviewloop.LockNotDismissed, held)
		}
	}
	return locks
}

// dismisses reports whether e's decision is a dismissal: dismiss, or an
// escalation settled as no-repro.
func dismisses(e obj) bool {
	return e["decision"] == "dismiss" || (e["decision"] == "escalate" && e["escalation"] == "no-repro")
}

// decidedOtherwise reports whether e gives a decision that is not a dismissal.
// An escalation with no known settlement has not been decided yet.
func decidedOtherwise(e obj) bool {
	if dismisses(e) || !slices.Contains(decisions, ledgerdoc.AsString(e["decision"])) {
		return false
	}
	return e["decision"] != "escalate" || slices.Contains(escalations, ledgerdoc.AsString(e["escalation"]))
}

// checkPassLocks holds a pass to what the rejected reports of its step fixed: no
// finding locked with LockFinding is left out, and of the findings the document
// names, none held as one to decide becomes a remark, a locked value keeps its
// value, and only one whose dismissal was rejected, or whose fix its unlikely
// conditions refused, may be dismissed.
func (c *checker) checkPassLocks(locks reviewloop.Locks, want, seen, found orderedFindings, errs *[]string) {
	var missing []string
	for _, fp := range slices.Sorted(maps.Keys(locks)) {
		lock := locks[fp]
		f, decided := want.byFP[fp]
		if !decided {
			f = found.byFP[fp]
		}
		if f == nil {
			if lock[reviewloop.LockFinding] != "" {
				missing = append(missing, fp)
			}
			continue
		}
		if lock[reviewloop.LockDecisionDue] != "" && !decided {
			*errs = append(*errs, fp+": a remark now, and a rejected report held it as a finding to decide")
		}
		severity, _ := severityOf(f).(string)
		held(fp, reviewloop.LockSeverity, severity, lock, errs)
		held(fp, reviewloop.LockCategory, categoryOf(f), lock, errs)
		held(fp, reviewloop.LockOrigin, originOf(f), lock, errs)
		e, ok := seen.byFP[fp]
		if !ok {
			continue
		}
		held(fp, reviewloop.LockHarm, ledgerdoc.AsString(e["harm"]), lock, errs)
		if needs, valid := c.validNeeds(fp, e); valid {
			held(fp, reviewloop.LockNeeds, needsText(needs), lock, errs)
		}
		dismissed, only := dismisses(e) || e["outcome"] == "dismissed", lock[reviewloop.LockNotDismissed]
		if dismissed && only == reviewloop.LockUnlessNeeds && !restsOnNeeds(e) {
			*errs = append(*errs, fp+": dismissed on another ground than its needs, and a rejected report held that something reaches it")
		}
		if dismissed && only == reviewloop.LockSet {
			*errs = append(*errs, fp+": dismissed, and a rejected report decided it otherwise; a decision may move to fix or defer, never to a new dismissal")
		}
	}
	if len(missing) > 0 {
		*errs = append(*errs, "the findings document leaves out findings a rejected report held: "+strings.Join(missing, ", "))
	}
}

// held fails the step when name is locked for fp at a value other than value.
func held(fp, name, value string, lock map[string]string, errs *[]string) {
	if locked, ok := lock[name]; ok && value != locked {
		*errs = append(*errs, fmt.Sprintf("%s: %s is %s, and a rejected report gave %s; it stays as first given",
			fp, name, ledgerdoc.Repr(value), ledgerdoc.Repr(locked)))
	}
}

// checkLocks is what a Dismissal check's verdicts fix when its report is
// rejected: the first agree or overturn given on each fingerprint awaiting it.
func checkLocks(rawVerdicts any, pending pendingChecks) reviewloop.Locks {
	locks := reviewloop.Locks{}
	for _, v := range named(rawVerdicts) {
		fp, verdict := ledgerdoc.AsString(v["fingerprint"]), ledgerdoc.AsString(v["verdict"])
		if pending.byFP[fp] != nil && (verdict == "agree" || verdict == "overturn") {
			locks.Set(fp, reviewloop.LockVerdict, verdict)
		}
	}
	return locks
}

// remarkOutcomes are the outcomes a report may give a GREEN remark: swept by a
// commit of the step, left, or noted. A remark the report does not name is
// left.
var remarkOutcomes = []string{"fixed", "left", "noted"}

// judgeRemark checks the report entry e a pass gave the GREEN remark f, and
// returns the fix it reports when it ends fixed. A remark is not triaged, so an
// entry that gives it a decision or an escalation is a form error, as is an
// outcome a remark cannot end in.
func (c *checker) judgeRemark(fp string, e, f obj, errs *[]string) *fix {
	if e["decision"] != nil || e["escalation"] != nil {
		c.form(errs, "%s: a decision for a finding this pass's review did not report as needing one", ledgerdoc.Repr(fp))
		return nil
	}
	outcome := remarkOutcome(e)
	if !slices.Contains(remarkOutcomes, outcome) {
		c.form(errs, "%s: a GREEN remark is not triaged and ends %s, not %s", fp, strings.Join(remarkOutcomes, "|"),
			ledgerdoc.Repr(e["outcome"]))
		return nil
	}
	if outcome != "fixed" {
		return nil
	}
	paths := append([]any{f["path"]}, ledgerdoc.AsList(e["fix_files"])...)
	return &fix{fingerprint: fp, ref: e["commit"], paths: paths}
}

// remarkOutcome is the outcome a report entry gives a remark, left when it
// gives none. An entry of another type is returned as "", for judgeRemark to
// refuse.
func remarkOutcome(e obj) string {
	if e == nil || e["outcome"] == nil {
		return "left"
	}
	return ledgerdoc.AsString(e["outcome"])
}

// remarkEntries is the ledger entry of each GREEN remark a pass's review
// reported, once per fingerprint, in the order the review first reported each:
// the outcome and reason its report entry gave, or left with no reason. It
// carries no decision, which is what marks it a remark in the ledger.
func (c *checker) remarkEntries(pass int64, rem remarks) []obj {
	var out []obj
	for _, fp := range rem.found.order {
		f, e := rem.found.byFP[fp], rem.reported.byFP[fp]
		outcome := remarkOutcome(e)
		var commit any
		if outcome == "fixed" {
			commit = c.git.ResolveCommit(ledgerdoc.AsString(e["commit"]))
		}
		reason, present := e["reason"]
		if !present {
			reason = ""
		}
		out = append(out, obj{
			"pass":            pass,
			"fingerprint":     fp,
			"path":            f["path"],
			"line":            f["start_line"],
			"severity":        severityOf(f),
			"category":        f["category"],
			"origin":          originOf(f),
			"decision":        nil,
			"escalation":      nil,
			"outcome":         outcome,
			"reason":          reason,
			"commit":          commit,
			"fix_files":       ledgerdoc.ListOrEmpty(e["fix_files"]),
			"dismissal_check": nil,
		})
	}
	return out
}

// judgeDecision checks one finding's decision e against the contract, and
// returns the fix it reports when it ends fixed. A decision that names no
// known decision or outcome, or whose outcome its decision cannot follow, is
// judged no further.
func (c *checker) judgeDecision(fp string, e, f obj, landing reviewloop.Landing, errs *[]string) *fix {
	decision, outcome := e["decision"], e["outcome"]
	if !slices.Contains(decisions, ledgerdoc.AsString(decision)) {
		c.form(errs, "%s: decision %s is not one of %s", fp, ledgerdoc.Repr(decision), strings.Join(decisions, "|"))
		return nil
	}
	if !slices.Contains(outcomes, ledgerdoc.AsString(outcome)) {
		c.form(errs, "%s: outcome %s is not one of %s", fp, ledgerdoc.Repr(outcome), strings.Join(outcomes, "|"))
		return nil
	}
	allowed := c.allowedOutcomes(fp, e, isInjected(f), errs)
	if allowed == nil {
		return nil
	}
	if !slices.Contains(allowed, outcome.(string)) {
		c.form(errs, "%s: %s/%s cannot end %s", fp, ledgerdoc.Str(decision), ledgerdoc.Str(e["escalation"]), ledgerdoc.Str(outcome))
		return nil
	}
	answer, answered := c.answered[fp]
	if ends := c.answeredOutcomes(answer.Option); answered && !slices.Contains(ends, outcome.(string)) {
		c.form(errs, "%s: the owner answered %s, so it ends %s, not %s", fp, answer.Option, strings.Join(ends, "|"), ledgerdoc.Str(outcome))
		return nil
	}
	var found *fix
	switch outcome {
	case "fixed":
		paths := append([]any{f["path"]}, ledgerdoc.AsList(e["fix_files"])...)
		found = &fix{fingerprint: fp, ref: e["commit"], paths: paths}
	case "dismissed":
		c.checkCitations(fp, e["evidence"], errs, "dismissal")
	case "deferred":
		c.checkDeferral(fp, e, f, errs)
	case "accepted":
		c.checkAcceptance(fp, e, f, errs)
	}
	if worthFixing(e) {
		for _, problem := range c.worthFixingErrors(fp, e) {
			c.form(errs, "%s", problem)
		}
		if c.tooUnlikely(fp, e) {
			*errs = append(*errs, fmt.Sprintf("%s: held worth fixing, and its scenario needs %d unlikely conditions with harm %s; "+
				"with two or more, only harm security or data is fixed: dismiss it with not_worth_fixing and the same needs",
				fp, len(reviewloop.NeedsOf(e)), ledgerdoc.Repr(e["harm"])))
		} else if e["decision"] != "defer" && !answered {
			c.checkFixDue(fp, e, landing, c.ledger.CarriedFrom(fp), errs)
		}
	}
	c.checkNotWorthFixing(fp, e, errs)
	checkHarm(fp, e, errs)
	return found
}

// worthFixing reports whether e's decision holds that the finding is worth
// fixing: a fix, a deferral, or an escalation settled by a fix.
func worthFixing(e obj) bool {
	switch e["decision"] {
	case "fix", "defer":
		return true
	case "escalate":
		return e["escalation"] == "local-fix" || e["escalation"] == "reproduced"
	}
	return false
}

// worthFixingErrors is what is wrong with how a finding held worth fixing says
// what reaches its scenario, who loses what by it and which unlikely conditions
// it depends on. Each is a form error: it says the citation is wrong, not
// the decision, so it neither counts towards rejection nor locks the finding.
func (c *checker) worthFixingErrors(fp string, e obj) []string {
	var errs []string
	if by := ledgerdoc.AsString(e["reachable_by"]); strings.TrimSpace(by) == "" {
		errs = append(errs, fp+": worth fixing with no reachable_by: the path:line of the caller, the entry point or the documentation that triggers it")
	} else if problem := c.reachProblem(by); problem != "" {
		errs = append(errs, fmt.Sprintf("%s: reachable_by %s %s", fp, ledgerdoc.Repr(by), problem))
	}
	if strings.TrimSpace(ledgerdoc.AsString(e["loses"])) == "" {
		errs = append(errs, fp+": worth fixing with no loses: who loses what by it")
	}
	return append(errs, c.needsErrors(fp, e)...)
}

// reachProblem is why cite is not a line that exists at HEAD or where the step
// began, or "" when it is one. A fix can move or delete the code that reached
// the scenario.
func (c *checker) reachProblem(cite any) string {
	problem := c.citationProblem(cite, "HEAD")
	if problem != "" && c.open.Head != "" && c.citationProblem(cite, c.open.Head) == "" {
		return ""
	}
	return problem
}

// needsErrors is what is wrong with e's needs. Each is a form error, as
// worthFixingErrors' are.
func (c *checker) needsErrors(fp string, e obj) []string {
	list, ok := e["needs"].([]any)
	for _, raw := range list {
		need, _ := raw.(obj)
		ok = ok && strings.TrimSpace(ledgerdoc.AsString(need["condition"])) != ""
	}
	if !ok {
		return []string{fp + ": needs is not a list of the unlikely conditions its scenario depends on, each {condition, line}, empty for normal use"}
	}
	var errs []string
	for _, raw := range list {
		if line := raw.(obj)["line"]; c.reachProblem(line) != "" {
			errs = append(errs, fmt.Sprintf("%s: needs line %s %s", fp, ledgerdoc.Repr(line), c.reachProblem(line)))
		}
	}
	return errs
}

// restsOnNeeds reports whether e dismisses its finding on the unlikely
// conditions it lists. A dismissal as not worth fixing that lists none says that
// nothing reaches the scenario, or that nobody loses by it.
func restsOnNeeds(e obj) bool {
	return e["decision"] == "dismiss" && ledgerdoc.Truthy(e["not_worth_fixing"]) && ledgerdoc.Truthy(e["needs"])
}

// validNeeds is the unlikely conditions e's decision rests on, and false when it
// rests on none or they are not well formed.
func (c *checker) validNeeds(fp string, e obj) ([]reviewloop.Need, bool) {
	if !worthFixing(e) && !restsOnNeeds(e) || len(c.needsErrors(fp, e)) > 0 {
		return nil, false
	}
	return reviewloop.NeedsOf(e), true
}

// needsText is needs as a lock holds them.
func needsText(needs []reviewloop.Need) string {
	out := make([]string, len(needs))
	for i, n := range needs {
		out[i] = n.Condition + " (" + n.Line + ")"
	}
	return strings.Join(out, "; ")
}

// tooUnlikely reports whether e holds worth fixing a finding whose scenario
// needs several unlikely conditions at once and does no grave harm. A finding
// its owner answered about never is: they decided what happens to it.
func (c *checker) tooUnlikely(fp string, e obj) bool {
	if _, answered := c.ledger.OwnerAnswer(fp); answered || !worthFixing(e) {
		return false
	}
	needs, _ := c.validNeeds(fp, e)
	return len(needs) >= severalNeeds && !slices.Contains(graveHarms, ledgerdoc.AsString(e["harm"]))
}

// checkNotWorthFixing holds not_worth_fixing to the contract: it is a reason
// only to dismiss, and says why. A dismissal on its unlikely conditions gives
// them as the reason, and stands only where they would have refused the fix. The
// harm of any other is not judged, since harm nobody can cause is not harm.
func (c *checker) checkNotWorthFixing(fp string, e obj, errs *[]string) {
	if !ledgerdoc.Truthy(e["not_worth_fixing"]) {
		return
	}
	if e["decision"] != "dismiss" {
		*errs = append(*errs, fp+": not worth fixing is only a reason to dismiss")
	}
	if restsOnNeeds(e) {
		for _, problem := range c.needsErrors(fp, e) {
			c.form(errs, "%s", problem)
		}
		if needs, valid := c.validNeeds(fp, e); valid && len(needs) < severalNeeds {
			*errs = append(*errs, fp+": dismissed on 1 unlikely condition; it takes two or more")
		}
		if !slices.Contains(minorHarms, ledgerdoc.AsString(e["harm"])) {
			*errs = append(*errs, fmt.Sprintf("%s: dismissed on its unlikely conditions with harm %s; only harm none or silent may be",
				fp, ledgerdoc.Repr(e["harm"])))
		}
		return
	}
	if strings.TrimSpace(ledgerdoc.AsString(e["not_worth_because"])) == "" {
		c.form(errs, "%s: dismissed as not worth fixing with no not_worth_because naming what was searched and not found, or why nobody loses anything", fp)
	}
}

// allowedOutcomes is the outcomes e's decision and escalation may end in, and
// nil when the decision is refused before its outcome is read. A
// prompt-injection finding is only ever left for a person.
func (c *checker) allowedOutcomes(fp string, e obj, injected bool, errs *[]string) []string {
	decision, outcome, esc := e["decision"], e["outcome"], e["escalation"]
	if injected && outcome == "dismissed" {
		*errs = append(*errs, fp+": a prompt-injection finding is never dismissed; it is left for a person")
		return nil
	}
	if injected && (decision != "escalate" || esc != "person" || outcome != "left") {
		*errs = append(*errs, fmt.Sprintf("%s: a prompt-injection finding is left for a person (escalate/person/left), not %s/%s/%s",
			fp, ledgerdoc.Str(decision), ledgerdoc.Str(esc), ledgerdoc.Str(outcome)))
		return nil
	}
	if decision == "escalate" {
		return c.escalatedOutcomes(fp, esc, injected, errs)
	}
	if esc != nil {
		c.form(errs, "%s: carries escalation %s but its decision is %s; a finding settled through an escalation keeps decision "+
			"'escalate' and records the settlement in `escalation`", fp, ledgerdoc.Repr(esc), ledgerdoc.Repr(decision))
	}
	if outcome == "left" {
		c.form(errs, "%s: only a prompt-injection finding is left for a person", fp)
		return nil
	}
	switch decision {
	case "dismiss":
		return []string{"dismissed"}
	case "defer":
		return []string{"deferred"}
	case "accept":
		return []string{"accepted"}
	default:
		return []string{"fixed", "unfixed", c.handedOn}
	}
}

// escalatedOutcomes is the outcomes an escalation settled as esc may end in.
// An escalation with no known settlement, and one left for a person that is
// not a prompt-injection finding, is refused.
func (c *checker) escalatedOutcomes(fp string, esc any, injected bool, errs *[]string) []string {
	if !slices.Contains(escalations, ledgerdoc.AsString(esc)) {
		c.form(errs, "%s: escalated with no resolution (%s)", fp, ledgerdoc.Repr(esc))
		return nil
	}
	switch {
	case esc == "person" && !injected:
		c.form(errs, "%s: only a prompt-injection finding is left for a person", fp)
		return nil
	case esc == "no-repro":
		return []string{"dismissed"}
	case esc == "person":
		return []string{"left"}
	default:
		return []string{"fixed", "unfixed", c.handedOn}
	}
}

// ownerDeferral is the owner's answer that defers fp, and false when the last
// answer about it is another or there is none.
func (c *checker) ownerDeferral(fp string) (reviewloop.Answer, bool) {
	a, ok := c.ledger.OwnerAnswer(fp)
	return a, ok && a.Option == reviewloop.AnswerDefer
}

// checkDeferral holds a deferral to the contract: an introduced RED finding
// is deferred only by its owner, and a deferral gives its reason, cites code
// and names an open, labelled issue in the repository under review.
func (c *checker) checkDeferral(fp string, e, f obj, errs *[]string) {
	_, byOwner := c.ownerDeferral(fp)
	if sev, _ := severityOf(f).(string); !byOwner && slices.Contains(deferrableOnlyIfPreexisting, sev) && originOf(f) != "preexisting" {
		c.form(errs, "%s: a %s finding the change introduced is never deferred; it is fixed. "+
			"Only a preexisting one may be, and a finding with no origin is introduced", fp, sev)
	}
	if strings.TrimSpace(ledgerdoc.AsString(e["reason"])) == "" {
		c.form(errs, "%s: a deferral gives no reason it is not fixed here", fp)
	}
	c.checkCitations(fp, e["evidence"], errs, "deferral")
	c.checkIssue(fp, f, e["issue"], errs)
}

// checkAcceptance holds an owner's acceptance to the contract: the owner
// recorded it through `agtk code-review accept` while this step was open, or
// the entry names in same_as the finding of an earlier pass whose accepted
// risk this one repeats, which checkSameRisk judges; and the entry quotes the
// owner's words, gives the decision and the failure scenario that remains,
// and names where the fix is tracked: an open issue in the repository under
// review, or none. The quoted words are the triager's text, so only the
// recorded acceptance stands for the owner's decision: an entry claiming one
// the ledger does not hold refuses the step, which is recorded again once the
// owner has recorded the acceptance, and the claim is noted under
// refused_acceptances. The refusal addresses the owner and carries no command
// to run, so the session reading it is not handed the owner's step. The issue
// carries no label the acceptance depends on, so its labels are not read. An
// acceptance cites no code: the owner's decision is not a claim about it.
func (c *checker) checkAcceptance(fp string, e, f obj, errs *[]string) {
	if same := sameAs(e); same != "" {
		if strings.TrimSpace(ledgerdoc.AsString(e["reason"])) == "" {
			c.form(errs, "%s: accepted as the same risk as %s with no reason: why the two are one risk", fp, ledgerdoc.Repr(same))
		}
		c.checkSameRisk(fp, same, f, errs)
		return
	}
	const ask = "only the owner records one (triage.md, Acceptance by the owner); " +
		"ask the owner, and record this step again once they have"
	if a, ok := c.acceptances[fp]; !ok {
		c.unrecordedAcceptances = append(c.unrecordedAcceptances, fp)
		c.form(errs, "%s: accepted, but the ledger holds no acceptance of it by the owner; "+ask, fp)
	} else if !a.Covers(c.open) {
		c.unrecordedAcceptances = append(c.unrecordedAcceptances, fp)
		c.form(errs, "%s: accepted, but the owner's acceptance of it was recorded in another step; "+ask, fp)
	}
	if strings.TrimSpace(ledgerdoc.AsString(e["accepted_by"])) == "" {
		c.form(errs, "%s: an acceptance quotes no accepted_by: the owner's own words accepting the finding", fp)
	}
	if strings.TrimSpace(ledgerdoc.AsString(e["reason"])) == "" {
		c.form(errs, "%s: an acceptance gives no reason: what the owner decided", fp)
	}
	if strings.TrimSpace(ledgerdoc.AsString(e["risk"])) == "" {
		c.form(errs, "%s: an acceptance gives no risk: the failure scenario that remains", fp)
	}
	tracked := strings.TrimSpace(ledgerdoc.AsString(e["tracked"]))
	switch tracked {
	case "":
		c.form(errs, "%s: an acceptance names no tracked: an open issue that carries the fix, or %s", fp, trackedByNone)
	case trackedByNone:
	default:
		c.openIssueUnderReview(fp, e["tracked"], "an acceptance", ", or "+trackedByNone, errs)
	}
}

// sameAs is the accepted finding e says its own repeats the risk of, or "".
func sameAs(e obj) string { return strings.TrimSpace(ledgerdoc.AsString(e["same_as"])) }

// checkSameRisk holds a finding accepted as the same risk as same to what git and
// the ledger show: the owner accepted same itself in an earlier pass and it still
// stands accepted, the owner has answered nothing about the finding since, the finding is
// no more severe, it lies within the lines the owner accepted, and those lines are
// unchanged and stand once in the file. That the two describe one risk is the
// triager's judgement, which the Dismissal check reads: nothing here reads their
// words. A finding whose match fails is triaged again without the acceptance.
func (c *checker) checkSameRisk(fp, same string, f obj, errs *[]string) {
	accepted, ok := c.ledger.StandingAcceptance(same)
	problem := ""
	switch {
	case !ok:
		problem = "which the owner did not accept in an earlier pass, or which no longer stands accepted"
	case c.answeredSince(fp, accepted):
		problem = "and the owner has answered about it since"
	case severityRank(f) < severityRank(accepted.Entry):
		problem = "which the owner accepted at a lower severity"
	case !c.onAcceptedLines(f, accepted):
		problem = "and it is not shown to be within the lines the owner accepted, unchanged and standing once in the file"
	}
	if problem != "" {
		c.unrecordedAcceptances = append(c.unrecordedAcceptances, fp)
		c.form(errs, "%s: accepted as the same risk as %s, %s; triage it again as if nothing had been accepted, and record this step again",
			fp, ledgerdoc.Repr(same), problem)
		return
	}
	if tracked := accepted.Entry["tracked"]; tracked != trackedByNone {
		c.openIssueUnderReview(fp, tracked, "an acceptance", ", or "+trackedByNone, errs)
	}
}

// answeredSince reports whether the owner answered a question about fp after the
// pass they made the acceptance in: what they said of fp itself is what holds.
func (c *checker) answeredSince(fp string, accepted reviewloop.StandingAcceptance) bool {
	a, ok := c.ledger.OwnerAnswer(fp)
	return ok && a.Passes >= ledgerdoc.AsInt(accepted.Entry["pass"])
}

// severityRank orders a finding's severity most serious first. One that is none
// of the three counts as AMBER.
func severityRank(f obj) int {
	severity, _ := severityOf(f).(string)
	if i := slices.Index(severities, severity); i >= 0 {
		return i
	}
	return slices.Index(severities, "AMBER")
}

// onAcceptedLines reports whether f lies, where the step began, within the same
// text the accepted finding's lines held where its review read them. The lines may
// have moved. Text that stands more than once in the file, then or now, does not
// say which copy the owner accepted, so no finding lies on it. A finding with no
// path or no line lies on none, and neither does one that leaves its end_line out:
// null says it covers one line, and absent says nobody read how far it reaches.
func (c *checker) onAcceptedLines(f obj, accepted reviewloop.StandingAcceptance) bool {
	was, _ := accepted.Entry["finding"].(obj)
	_, ended := f["end_line"]
	_, wasEnded := was["end_line"]
	file := ledgerdoc.AsString(f["path"])
	if !ended || !wasEnded || file == "" || ledgerdoc.AsString(was["path"]) != file {
		return false
	}
	text := c.linesAt(accepted.Head, file)
	start, end := lineRange(was)
	if start < 1 || end > int64(len(text)) {
		return false
	}
	block := text[start-1 : end]
	now := occurrences(c.linesAt(c.open.Head, file), block)
	if len(occurrences(text, block)) != 1 || len(now) != 1 {
		return false
	}
	from, to := lineRange(f)
	return from >= now[0] && to < now[0]+int64(len(block))
}

// occurrences is the line block starts at in text, for each place it stands.
func occurrences(text, block []string) []int64 {
	var at []int64
	for i := 0; i+len(block) <= len(text); i++ {
		if slices.Equal(text[i:i+len(block)], block) {
			at = append(at, int64(i+1))
		}
	}
	return at
}

func (c *checker) linesAt(commit, file string) []string {
	body, _ := c.git.FileAt(commit, file)
	return strings.Split(string(body), "\n")
}

// lineRange is the lines a finding names, 0 and 0 when it names none.
func lineRange(f obj) (start, end int64) {
	lines := reviewloop.LinesOf(f)
	return lines.Start, max(lines.Start, lines.End)
}

// checkHarm holds a decision's harm to the contract: a harm is one of harms,
// and no gain is a reason only to dismiss, only with harm none or security, and
// only with its grounds and why the gap stays named. Lost data and a silent
// failure hurt people other than whoever wrote the input.
func checkHarm(fp string, e obj, errs *[]string) {
	if ledgerdoc.Truthy(e["no_gain"]) {
		if e["decision"] != "dismiss" || e["outcome"] != "dismissed" {
			*errs = append(*errs, fp+": no gain is only a reason to dismiss")
		}
		if e["harm"] != "none" && e["harm"] != "security" {
			*errs = append(*errs, fmt.Sprintf("%s: dismissed as no gain with harm %s; only harm none or security may be", fp, ledgerdoc.Repr(e["harm"])))
		}
		if strings.TrimSpace(ledgerdoc.AsString(e["no_gain_because"])) == "" {
			*errs = append(*errs, fp+": dismissed as no gain with no no_gain_because naming who writes the input and what the failure gives them")
		}
		if strings.TrimSpace(ledgerdoc.AsString(e["gap_because"])) == "" {
			*errs = append(*errs, fp+": dismissed as no gain with no gap_because saying why the gap is not worth closing where it starts")
		}
	}
	if harm := e["harm"]; harm != nil && !slices.Contains(harms, ledgerdoc.AsString(harm)) {
		*errs = append(*errs, fmt.Sprintf("%s: harm %s is not one of %s", fp, ledgerdoc.Repr(harm), strings.Join(harms, "|")))
	}
}

// threatModel is the document whose accepted risks may dismiss a finding.
const threatModel = "docs/THREAT_MODEL.md"

// isSecurity reports whether a finding's category is security or one under it.
func isSecurity(f obj) bool {
	category := categoryOf(f)
	return category == "security" || strings.HasPrefix(category, "security:")
}

// checkOutsideEvidence holds two kinds of dismissal to evidence the change did
// not write, since the change's author writes everything inside it. A no-gain
// dismissal rests on who can write an input, so none of its evidence may be the
// change's. A finding dismissed on the threat model rests on a risk the owner
// accepted, so that file may not be the change's. The one exemption is a finding
// that is not security by category and whose harm is stated as none, such as one
// about the document itself.
//
// The change is every file that differs between the origin base and HEAD, and,
// when the phase has a rules base, every file that differs between that and HEAD:
// the origin base of a stacked branch is the branch below, whose files are
// unmerged work too. A later pass's document can name the rules base, and one at
// or after the change has nothing after it, so the rules base only adds files and
// never stands in for the origin base. That one is what the phase's first pass
// recorded, and only the first pass, which records its document's origin_base,
// may take it from the review document. A dismissal of either kind with no origin
// base to compare against is refused.
//
// The review read the threat model at the tip of the branch the change lands on,
// where the owner may have stopped accepting a risk since the change branched off. A dismissal
// that cites another copy is refused, and is no violation: nothing else tells
// whoever wrote it that the document has moved on.
func (c *checker) checkOutsideEvidence(ledger *reviewloop.Ledger, review any, rulesBase string, open reviewloop.OpenStep, want, seen orderedFindings, errs *[]string) error {
	type held struct {
		fp, kind string
		files    []string
	}
	var all []held
	for _, fp := range seen.order {
		e := seen.byFP[fp]
		files := citedFiles(e)
		if ledgerdoc.Truthy(e["no_gain"]) {
			all = append(all, held{fp, "as no gain", files})
		} else if e["outcome"] == "dismissed" && (isSecurity(want.byFP[fp]) || e["harm"] != "none") && slices.Contains(files, threatModel) {
			all = append(all, held{fp, "as an accepted risk", []string{threatModel}})
		}
	}
	if len(all) == 0 {
		return nil
	}
	originBase := ledger.OriginBase()
	if m, ok := review.(obj); ok && originBase == "" && open.Pass == 1 {
		originBase = strings.TrimSpace(ledgerdoc.AsString(m["origin_base"]))
	}
	if originBase == "" {
		for _, h := range all {
			*errs = append(*errs, fmt.Sprintf("%s: dismissed %s with no origin_base to compare its evidence against; the phase recorded none", h.fp, h.kind))
		}
		return nil
	}
	if open.DocsBase != "" {
		if err := c.git.FetchCommit(gitremote.DefaultRemote, open.DocsBase); err != nil {
			return err
		}
		read, _ := c.git.FileAt(open.DocsBase, threatModel)
		here, _ := c.git.FileAt("HEAD", threatModel)
		for _, h := range all {
			if slices.Contains(h.files, threatModel) && !bytes.Equal(read, here) {
				c.form(errs, "%s: dismissed %s, and %s is not the one the review read, at %s on the branch the change lands on: decide the finding without it",
					h.fp, h.kind, threatModel, ledgerdoc.Prefix(open.DocsBase, 12))
			}
		}
	}
	changed := map[string]bool{}
	for _, base := range []struct{ name, commit string }{{"origin_base", originBase}, {"rules_base", rulesBase}} {
		if base.commit == "" {
			continue
		}
		files, err := c.git.ChangedSince(base.commit)
		if err != nil {
			return ledgerdoc.Refuse("%s %s names no commit to compare a dismissal's evidence against: %v", base.name, ledgerdoc.Repr(base.commit), err)
		}
		maps.Copy(changed, files)
	}
	for _, h := range all {
		for _, file := range h.files {
			if changed[file] {
				*errs = append(*errs, fmt.Sprintf("%s: dismissed %s on evidence the change itself wrote: %s", h.fp, h.kind, file))
			}
		}
	}
	return nil
}

// citedFiles is each file a decision's evidence cites, once, in order.
func citedFiles(e obj) []string {
	var files []string
	for _, cite := range ledgerdoc.AsList(e["evidence"]) {
		m := citation.FindStringSubmatch(ledgerdoc.Str(cite))
		if m == nil {
			continue
		}
		if file := group(citation, m, "path"); !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	return files
}

// passEntries is the ledger entry of each decision a pass recorded, in the
// order the report gave them, and the fingerprints it left unfixed, sorted.
func (c *checker) passEntries(pass int64, want, seen orderedFindings, lands map[string]reviewloop.Landing) ([]obj, []string) {
	var out []obj
	var unfixed []string
	for _, fp := range seen.order {
		e, f := seen.byFP[fp], want.byFP[fp]
		var commit, issue, acceptedBy, risk, tracked, ownerAcceptance any
		switch e["outcome"] {
		case "fixed":
			commit = c.git.ResolveCommit(ledgerdoc.AsString(e["commit"]))
		case "deferred":
			issue = e["issue"]
		case "accepted":
			acceptedBy, risk, tracked = e["accepted_by"], e["risk"], strings.TrimSpace(ledgerdoc.AsString(e["tracked"]))
			a := c.acceptances[fp]
			ownerAcceptance = obj{"head": a.Head, "time": a.Time}
			// What the owner accepted is what they said of the finding they
			// saw, so a match repeats that record and no words of its own.
			if standing, ok := c.ledger.StandingAcceptance(sameAs(e)); ok {
				was := standing.Entry
				acceptedBy, risk, tracked, ownerAcceptance = was["accepted_by"], was["risk"], was["tracked"], was["acceptance"]
			}
		case "unfixed":
			unfixed = append(unfixed, fp)
		}
		reason, present := e["reason"]
		if !present {
			reason = ""
		}
		var needs any
		if _, valid := c.validNeeds(fp, e); valid {
			needs = e["needs"]
		}
		entry := obj{
			"pass":              pass,
			"fingerprint":       fp,
			"path":              f["path"],
			"line":              f["start_line"],
			"severity":          severityOf(f),
			"category":          f["category"],
			"origin":            originOf(f),
			"decision":          e["decision"],
			"escalation":        e["escalation"],
			"outcome":           e["outcome"],
			"evidence":          ledgerdoc.ListOrEmpty(e["evidence"]),
			"reason":            reason,
			"reachable_by":      e["reachable_by"],
			"loses":             e["loses"],
			"needs":             needs,
			"not_worth_fixing":  ledgerdoc.Truthy(e["not_worth_fixing"]),
			"not_worth_because": e["not_worth_because"],
			"no_gain":           ledgerdoc.Truthy(e["no_gain"]),
			"no_gain_because":   e["no_gain_because"],
			"gap_because":       e["gap_because"],
			"harm":              e["harm"],
			"commit":            commit,
			"test":              e["test"],
			"fix_files":         ledgerdoc.ListOrEmpty(e["fix_files"]),
			"issue":             issue,
			"accepted_by":       acceptedBy,
			"acceptance":        ownerAcceptance,
			"risk":              risk,
			"tracked":           tracked,
			"dismissal_check":   nil,
			"finding":           f,
		}
		if from := c.ledger.CarriedFrom(fp); from != "" {
			entry["redesigned_chain"] = from
		}
		if landing, ok := lands[fp]; ok {
			entry["lands_on"] = landing.Doc()
		}
		if ledgerdoc.Truthy(e["redesign"]) && worthFixing(e) {
			entry["redesign"] = true
		}
		if same := sameAs(e); same != "" && e["outcome"] == "accepted" {
			entry["same_as"] = same
		}
		if a, ok := c.ownerDeferral(fp); ok && e["outcome"] == "deferred" {
			entry["owner_answer"] = obj{"question": a.Question, "by": a.By, "url": a.URL}
		}
		out = append(out, entry)
	}
	sort.Strings(unfixed)
	return out, unfixed
}

func sortedOrder(order []string) []string {
	out := append([]string{}, order...)
	sort.Strings(out)
	return out
}

func (c *checker) recordCheck(ledger *reviewloop.Ledger, open reviewloop.OpenStep, r RecordOptions) ([]string, error) {
	document, err := c.readObj(r.Verdicts)
	if err != nil {
		return nil, err
	}
	report, err := c.readObj(r.Report)
	if err != nil {
		return nil, err
	}
	rawVerdicts, rawEntries := document["verdicts"], report["entries"]
	// A later pass can dismiss a fingerprint an earlier pass dismissed too, so
	// several entries can await the check under one fingerprint. The verifier
	// judges the fingerprint once, and its verdict lands on every one of them:
	// an entry left unjudged would send the same fingerprint to a second
	// check. Only standing dismissals are judged: supersede marks one that a
	// later fix of its fingerprint replaced, so it no longer awaits the check.
	supersede(ledger)
	recorded := ledger.Entries()
	awaiting := ledger.AwaitingCheck()
	pending := byFingerprint(recorded, awaiting)
	c.locks = checkLocks(rawVerdicts, pending)
	var errs []string
	verdicts, okV := shaped(rawVerdicts, "verdicts", verdictFields, &errs)
	entries, okE := shaped(rawEntries, "report entries", checkFixFields, &errs)
	others, okO := otherCommits(report, &errs)
	if !okV || !okE || !okO {
		return errs, nil
	}
	got := matchVerdicts(verdicts, pending, &errs)
	locks := ledger.Locks()
	for _, fp := range got.order {
		held(fp, reviewloop.LockVerdict, ledgerdoc.AsString(got.byFP[fp]["verdict"]), locks[fp], &errs)
	}
	done := c.matchCheckFixes(entries, got, &errs)
	for _, fp := range done.order {
		c.checkFixDue(fp, done.byFP[fp], pending.landing(fp), pending.redesignedChain(fp), &errs)
	}
	step, err := c.checkCommits(open, checkFixes(done, pending), others, &errs)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return errs, nil
	}
	ledger.ApplyVerdicts(c.verdictUpdates(recorded, awaiting, got, done))
	var unfixed []string
	for _, fp := range done.order {
		if done.byFP[fp]["outcome"] == "unfixed" {
			unfixed = append(unfixed, fp)
		}
	}
	sort.Strings(unfixed)
	step.Fingerprints, step.Unfixed, step.Warnings = sortedOrder(got.order), unfixed, c.warnings
	ledger.AppendCheck(step)
	return nil, nil
}

// pendingChecks is the entries awaiting the check, by fingerprint, in the
// order each fingerprint first awaits it.
type pendingChecks struct {
	order []string
	byFP  map[string][]obj
}

// landing is the fix fp last landed on, of the entries of it awaiting the
// check, and the zero Landing when none landed on one.
func (p pendingChecks) landing(fp string) reviewloop.Landing {
	for _, e := range slices.Backward(p.byFP[fp]) {
		if landing := reviewloop.EntryLanding(e); landing.Commit != "" {
			return landing
		}
	}
	return reviewloop.Landing{}
}

// redesignedChain is the chain fp was carried here from after a redesign, of
// the entries of it awaiting the check, and "" when it was not.
func (p pendingChecks) redesignedChain(fp string) string {
	for _, e := range slices.Backward(p.byFP[fp]) {
		if from := ledgerdoc.AsString(e["redesigned_chain"]); from != "" {
			return from
		}
	}
	return ""
}

// byFingerprint is the entries at each index of awaiting, by fingerprint.
func byFingerprint(entries []obj, awaiting []int) pendingChecks {
	p := pendingChecks{byFP: map[string][]obj{}}
	for _, n := range awaiting {
		e := entries[n]
		fp := ledgerdoc.AsString(e["fingerprint"])
		if _, ok := p.byFP[fp]; !ok {
			p.order = append(p.order, fp)
		}
		p.byFP[fp] = append(p.byFP[fp], e)
	}
	return p
}

// matchVerdicts is the one verdict on each fingerprint awaiting the check: a
// dismissal, a deferral or a match to an acceptance. A
// verdict on nothing awaiting it, a second verdict, one that is neither agree
// nor overturn, and a fingerprint left without one are each an error.
func matchVerdicts(verdicts []obj, pending pendingChecks, errs *[]string) orderedFindings {
	got := orderedFindings{byFP: map[string]obj{}}
	for _, v := range verdicts {
		fp := ledgerdoc.AsString(v["fingerprint"])
		switch {
		case pending.byFP[fp] == nil:
			*errs = append(*errs, fmt.Sprintf("%s: a verdict on no dismissal awaiting the check", ledgerdoc.Repr(fp)))
		case got.byFP[fp] != nil:
			*errs = append(*errs, fp+": more than one verdict")
		case v["verdict"] != "agree" && v["verdict"] != "overturn":
			*errs = append(*errs, fmt.Sprintf("%s: verdict %s is not agree|overturn", fp, ledgerdoc.Repr(v["verdict"])))
		default:
			got.set(fp, v)
		}
	}
	for _, fp := range pending.order {
		if got.byFP[fp] == nil {
			*errs = append(*errs, fp+": received no verdict")
		}
	}
	return got
}

// matchCheckFixes is the one fix reported for each overturned dismissal. A
// fix for a dismissal the check did not overturn, a second one, one that ends
// neither fixed, unfixed nor handed on, and an overturn left without one are
// each an error.
func (c *checker) matchCheckFixes(entries []obj, got orderedFindings, errs *[]string) orderedFindings {
	overturned := map[string]bool{}
	for fp, v := range got.byFP {
		if v["verdict"] == "overturn" {
			overturned[fp] = true
		}
	}
	done := orderedFindings{byFP: map[string]obj{}}
	for _, e := range entries {
		fp := ledgerdoc.AsString(e["fingerprint"])
		switch {
		case !overturned[fp]:
			*errs = append(*errs, fmt.Sprintf("%s: a fix reported for a dismissal the check did not overturn", ledgerdoc.Repr(fp)))
		case done.byFP[fp] != nil:
			*errs = append(*errs, fp+": reported more than once")
		case e["outcome"] != "fixed" && e["outcome"] != "unfixed" && e["outcome"] != c.handedOn:
			*errs = append(*errs, fmt.Sprintf("%s: an overturned dismissal ends fixed, unfixed or %s, not %s", fp, c.handedOn, ledgerdoc.Repr(e["outcome"])))
		default:
			done.set(fp, e)
		}
	}
	for _, fp := range got.order {
		if overturned[fp] && done.byFP[fp] == nil {
			*errs = append(*errs, fp+": overturned, and no fix is reported for it")
		}
	}
	return done
}

// checkFixes is the fix each overturned dismissal reports fixed, expected to
// touch the file of every entry it overturned or one its fix_files names.
func checkFixes(done orderedFindings, pending pendingChecks) []fix {
	var fixes []fix
	for _, fp := range done.order {
		if done.byFP[fp]["outcome"] != "fixed" {
			continue
		}
		var paths []any
		for _, e := range pending.byFP[fp] {
			paths = append(paths, e["path"])
		}
		paths = append(paths, ledgerdoc.AsList(done.byFP[fp]["fix_files"])...)
		fixes = append(fixes, fix{fingerprint: fp, ref: done.byFP[fp]["commit"], paths: paths})
	}
	return fixes
}

// verdictUpdates lands each fingerprint's verdict, and the fix of an
// overturned one, on every entry of it that awaited the check: the fields to
// set on the entry at each index of awaiting.
func (c *checker) verdictUpdates(recorded []obj, awaiting []int, got, done orderedFindings) map[int]obj {
	updates := map[int]obj{}
	for _, n := range awaiting {
		fp := ledgerdoc.AsString(recorded[n]["fingerprint"])
		v := got.byFP[fp]
		reason, present := v["reason"]
		if !present {
			reason = ""
		}
		update := obj{"dismissal_check": v["verdict"], "check_reason": reason}
		if d := done.byFP[fp]; d != nil {
			update["outcome"] = d["outcome"]
			// A dismissal names no commit, so an overturn left unfixed
			// keeps none.
			if d["outcome"] == "fixed" {
				update["commit"] = c.git.ResolveCommit(ledgerdoc.AsString(d["commit"]))
			}
			update["test"] = d["test"]
			if ledgerdoc.Truthy(d["redesign"]) {
				update["redesign"] = true
			}
		}
		updates[n] = update
	}
	return updates
}

// countLines is how many lines body holds, a last line with no line break
// included.
func countLines(body []byte) int64 {
	n := int64(bytes.Count(body, []byte("\n")))
	if len(body) > 0 && !bytes.HasSuffix(body, []byte("\n")) {
		n++
	}
	return n
}
