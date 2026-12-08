package triagecheck

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	findingFields = []field{{"fingerprint", []string{kindStr}}, {"severity", []string{kindStr, kindNone}},
		{"category", []string{kindStr, kindNone}}, {"path", []string{kindStr, kindNone}},
		{"start_line", []string{kindInt, kindNone}}, {"origin", []string{kindStr, kindNone}}}
	decisionFields = []field{{"fingerprint", []string{kindStr}}, {"decision", []string{kindStr, kindNone}},
		{"outcome", []string{kindStr, kindNone}}, {"escalation", []string{kindStr, kindNone}},
		{"evidence", []string{kindList, kindNone}}, {"reason", []string{kindStr, kindNone}},
		{"improbable", []string{kindBool, kindNone}}, {"improbable_because", []string{kindStr, kindNone}},
		{"harm", []string{kindStr, kindNone}}, {"commit", []string{kindStr, kindNone}},
		{"test", []string{kindStr, kindNone}}, {"fix_files", []string{kindList, kindNone}},
		{"issue", []string{kindStr, kindNone}}}
	verdictFields = []field{{"fingerprint", []string{kindStr}}, {"verdict", []string{kindStr, kindNone}},
		{"reason", []string{kindStr, kindNone}}}
	checkFixFields = []field{{"fingerprint", []string{kindStr}}, {"outcome", []string{kindStr, kindNone}},
		{"commit", []string{kindStr, kindNone}}, {"test", []string{kindStr, kindNone}},
		{"fix_files", []string{kindList, kindNone}}}
)

// shaped appends to errs every way items is not a list of objects whose fields
// hold the kinds fields names, and returns the objects when it is. A document
// of the wrong shape is a violation of the step, not a crash: the record marks
// the step unreliable as for any other violation.
func shaped(items any, name string, fields []field, errs *[]string) ([]obj, bool) {
	list, ok := items.([]any)
	if !ok {
		*errs = append(*errs, fmt.Sprintf("the %s are a %s, not a list", name, kindOf(items)))
		return nil, false
	}
	out := make([]obj, 0, len(list))
	ok = true
	for n, raw := range list {
		where := fmt.Sprintf("%s %d", name, n)
		item, isObj := raw.(obj)
		if !isObj {
			*errs = append(*errs, fmt.Sprintf("%s is a %s, not an object", where, kindOf(raw)))
			ok = false
			continue
		}
		for _, f := range fields {
			value, err := require(item, f.key, f.kinds, where, f.key != "fingerprint")
			if err == nil && f.key == "evidence" && value != nil {
				err = requireStrings(item, f.key, where)
			}
			if err != nil {
				*errs = append(*errs, err.Error())
				ok = false
			}
		}
		out = append(out, item)
	}
	return out, ok
}

// categoryOf is a finding's category with surrounding whitespace stripped and
// lower-cased, and false when it has none. The category is a model's text: a
// refusal keyed on its exact spelling lets Security or a trailing space walk
// past it.
func categoryOf(f obj) (string, bool) {
	s, ok := f["category"].(string)
	if !ok {
		return "", false
	}
	return strings.ToLower(strings.TrimSpace(s)), true
}

// isInjected reports whether a finding is a prompt-injection finding, matched
// as the review pipeline matches it, case and surrounding whitespace set
// aside: the category itself, or the category followed by a colon and a
// qualifier. A prefix alone is not enough, so a category such as
// security:prompt-injectionX is not one.
func isInjected(f obj) bool {
	category, ok := categoryOf(f)
	return ok && (category == promptInjection || strings.HasPrefix(category, promptInjection+":"))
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

// parseLine reads a cited line number. One too large to hold is past any
// file's end, so it is clamped rather than refused.
func parseLine(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 1<<63 - 1
	}
	return n
}

func (c *checker) checkCitations(fp string, evidence any, errs *[]string, what string) {
	list, ok := evidence.([]any)
	if !ok || len(list) == 0 {
		*errs = append(*errs, fmt.Sprintf("%s: a %s cites no code", fp, what))
		return
	}
	for _, cite := range list {
		m := citation.FindStringSubmatch(str(cite))
		if m == nil {
			*errs = append(*errs, fmt.Sprintf("%s: evidence %s is not path:line or path:start-end", fp, repr(cite)))
			continue
		}
		path := group(citation, m, "path")
		count, ok := c.linesAtHead(path)
		if !ok {
			*errs = append(*errs, fmt.Sprintf("%s: evidence %s names a file absent at HEAD", fp, repr(cite)))
			continue
		}
		start := parseLine(group(citation, m, "start"))
		end := start
		if e := group(citation, m, "end"); e != "" {
			end = parseLine(e)
		}
		if start < 1 || end < start || end > count {
			*errs = append(*errs, fmt.Sprintf("%s: evidence %s is outside %s's %d lines at HEAD", fp, repr(cite), path, count))
		}
	}
}

// deferralLabels are the labels the issue a finding is deferred to must
// carry: agtk:deferred and the severity label of the finding. A severity that
// is none of the three counts as AMBER, as it does for whether the finding
// needs a decision.
func deferralLabels(f obj) []string {
	severity, _ := severityOf(f).(string)
	if !contains(severities, severity) {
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
		stdout, stderr, code, err := c.gh("api", "repos/{owner}/{repo}", "--jq", ".full_name")
		name := strings.TrimSpace(stdout)
		switch {
		case err != nil:
			c.repoErr = err.Error()
		case code != 0:
			c.repoErr = firstLine(stdout, stderr, code)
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
	dotted := false
	for _, seg := range strings.Split(named, "/") {
		if named != "" && (seg == "." || seg == "..") {
			dotted = true
		}
	}
	if m == nil || dotted {
		c.form(errs, "%s: a deferral names an issue as owner/repo#N or an issue URL, not %s", fp, repr(ref))
		return
	}
	if named == "" {
		c.form(errs, "%s: a deferral names its issue with its repository, not as a bare %s: record the URL "+
			"gh issue create printed, or owner/repo#N", fp, strings.TrimSpace(refStr))
		return
	}
	number := group(issueRef, m, "number")
	if number == "" {
		number = group(issueRef, m, "urlnumber")
	}
	repo, why := c.currentRepository()
	if repo == "" {
		c.form(errs, "%s: could not confirm issue %s is in the repository under review: "+
			"the current repository could not be resolved: %s", fp, refStr, why)
		return
	}
	if !strings.EqualFold(named, repo) {
		c.form(errs, "%s: issue %s is in %s, not %s, the repository under review; a deferral's issue is "+
			"in the repository under review", fp, refStr, named, repo)
		return
	}
	stdout, stderr, code, err := c.gh("api", fmt.Sprintf("repos/%s/issues/%s", repo, number))
	if err != nil {
		c.form(errs, "%s: could not confirm issue %s exists: %v", fp, refStr, err)
		return
	}
	if code != 0 {
		c.form(errs, "%s: could not confirm issue %s exists: %s", fp, refStr, firstLine(stdout, stderr, code))
		return
	}
	doc, _ := parseJSON([]byte(stdout))
	issue, ok := doc.(obj)
	if !ok {
		c.form(errs, "%s: could not confirm issue %s exists: gh did not answer with an issue", fp, refStr)
		return
	}
	if truthy(issue["pull_request"]) {
		c.form(errs, "%s: %s is a pull request, not an issue", fp, refStr)
		return
	}
	state, isState := issue["state"].(string)
	if !isState || strings.ToUpper(strings.TrimSpace(state)) != "OPEN" {
		shown := "in no known state"
		if truthy(issue["state"]) {
			shown = str(issue["state"])
		}
		c.form(errs, "%s: issue %s is %s, not open", fp, refStr, shown)
		return
	}
	carried := map[string]bool{}
	for _, raw := range asList(issue["labels"]) {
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
		if label := severityLabel(sev); carried[label] && !contains(want, label) {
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

// checkCommits holds a step's fixes against the commits it landed. A commit
// that touches none of a fix's expected files is recorded with a warning,
// since the change that closes a finding can live elsewhere. It returns HEAD
// and the commits the step landed.
func (c *checker) checkCommits(open obj, fixes []fix, errs *[]string) (string, []string, error) {
	after, err := c.head()
	if err != nil {
		return "", nil, err
	}
	start := asString(open["head"])
	if !c.isAncestor(start, after) {
		*errs = append(*errs, fmt.Sprintf("HEAD %s does not descend from the step's start %s", prefix(after, 12), prefix(start, 12)))
		return after, []string{}, nil
	}
	landed, err := c.commitsBetween(start, after)
	if err != nil {
		return "", nil, err
	}
	inRange := map[string]bool{}
	for _, sha := range landed {
		inRange[sha] = true
	}
	named := map[string]bool{}
	for _, f := range fixes {
		sha := ""
		if ref, ok := f.ref.(string); ok && ref != "" {
			sha = c.resolveCommit(ref)
		}
		if sha == "" {
			*errs = append(*errs, fmt.Sprintf("%s: fixed, but names no commit that exists (%s)", f.fingerprint, repr(f.ref)))
			continue
		}
		if !inRange[sha] {
			*errs = append(*errs, fmt.Sprintf("%s: fixed by %s, which is not in this step's range", f.fingerprint, prefix(sha, 12)))
			continue
		}
		named[sha] = true
		expected := map[string]bool{}
		for _, p := range f.paths {
			if s, ok := p.(string); ok && s != "" {
				expected[s] = true
			}
		}
		if len(expected) == 0 {
			continue
		}
		files, err := c.touched(sha)
		if err != nil {
			return "", nil, err
		}
		hit := false
		for p := range expected {
			if files[p] {
				hit = true
			}
		}
		if !hit {
			c.warnings = append(c.warnings, fmt.Sprintf("%s: fixed by %s, which touches none of %s",
				f.fingerprint, prefix(sha, 12), strings.Join(sortedKeys(expected), ", ")))
		}
	}
	for _, sha := range landed {
		if !named[sha] {
			*errs = append(*errs, fmt.Sprintf("commit %s is in this step's range and no reported fix names it", prefix(sha, 12)))
		}
	}
	changed, untracked, err := c.worktree()
	if err != nil {
		return "", nil, err
	}
	before := map[string]bool{}
	for _, p := range asStrings(open["untracked"]) {
		before[p] = true
	}
	stray := append([]string{}, changed...)
	for _, p := range untracked {
		if !before[p] {
			stray = append(stray, "?? "+p)
		}
	}
	if len(stray) > 0 {
		*errs = append(*errs, "the worktree holds changes no commit accounts for: "+strings.Join(stray, ", "))
	}
	return after, landed, nil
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

func (c *checker) recordPass(ledger obj, r RecordOptions) ([]string, error) {
	open := ledger["open"].(obj)
	review, err := c.readDoc(r.Findings)
	if err != nil {
		return nil, err
	}
	var rawFindings any
	if m, ok := review.(obj); ok {
		rawFindings = m["findings"]
	}
	rawEntries, err := c.readJSON(r.Report, "entries")
	if err != nil {
		return nil, err
	}
	var errs []string
	// Both documents are judged, so the report names every ill-shaped item.
	findings, okF := shaped(rawFindings, "findings", findingFields, &errs)
	entries, okE := shaped(rawEntries, "report entries", decisionFields, &errs)
	if !okF || !okE {
		return errs, nil
	}
	for _, f := range findings {
		if !contains(origins, originOf(f)) {
			c.form(&errs, "%s: origin %s is not one of %s", str(f["fingerprint"]), repr(f["origin"]), strings.Join(origins, "|"))
		}
	}
	want := orderedFindings{byFP: map[string]obj{}}
	for _, f := range findings {
		if fp := asString(f["fingerprint"]); needsDecision(f) && fp != "" {
			want.set(fp, f)
		}
	}
	seen := orderedFindings{byFP: map[string]obj{}}
	for _, e := range entries {
		fp := asString(e["fingerprint"])
		if _, ok := want.byFP[fp]; !ok {
			c.form(&errs, "%s: a decision for a finding this pass's review did not report as needing one", repr(fp))
			continue
		}
		if _, ok := seen.byFP[fp]; ok {
			c.form(&errs, "%s: decided more than once", fp)
			continue
		}
		seen.set(fp, e)
	}
	for _, fp := range want.order {
		if _, ok := seen.byFP[fp]; !ok {
			c.form(&errs, "%s: received no decision", fp)
		}
	}

	var fixes []fix
	for _, fp := range seen.order {
		e, f := seen.byFP[fp], want.byFP[fp]
		decision, outcome, esc := e["decision"], e["outcome"], e["escalation"]
		if !contains(decisions, asString(decision)) {
			c.form(&errs, "%s: decision %s is not one of %s", fp, repr(decision), strings.Join(decisions, "|"))
			continue
		}
		if !contains(outcomes, asString(outcome)) {
			c.form(&errs, "%s: outcome %s is not one of %s", fp, repr(outcome), strings.Join(outcomes, "|"))
			continue
		}
		injected := isInjected(f)
		if injected && outcome == "dismissed" {
			errs = append(errs, fp+": a prompt-injection finding is never dismissed; it is left for a person")
			continue
		}
		if injected && (decision != "escalate" || esc != "person" || outcome != "left") {
			errs = append(errs, fmt.Sprintf("%s: a prompt-injection finding is left for a person (escalate/person/left), not %s/%s/%s",
				fp, str(decision), str(esc), str(outcome)))
			continue
		}
		var allowed []string
		if decision == "escalate" {
			if escS, ok := esc.(string); !ok || !contains(escalations, escS) {
				c.form(&errs, "%s: escalated with no resolution (%s)", fp, repr(esc))
				continue
			}
			if esc == "person" && !injected {
				c.form(&errs, "%s: only a prompt-injection finding is left for a person", fp)
				continue
			}
			switch esc {
			case "no-repro":
				allowed = []string{"dismissed"}
			case "person":
				allowed = []string{"left"}
			default:
				allowed = []string{"fixed", "unfixed"}
			}
		} else {
			if esc != nil {
				c.form(&errs, "%s: carries escalation %s but its decision is %s; a finding settled through an escalation keeps decision "+
					"'escalate' and records the settlement in `escalation`", fp, repr(esc), repr(decision))
			}
			switch decision {
			case "dismiss":
				allowed = []string{"dismissed"}
			case "defer":
				allowed = []string{"deferred"}
			default:
				allowed = []string{"fixed", "unfixed"}
			}
			if outcome == "left" {
				c.form(&errs, "%s: only a prompt-injection finding is left for a person", fp)
				continue
			}
		}
		if !contains(allowed, outcome.(string)) {
			c.form(&errs, "%s: %s/%s cannot end %s", fp, str(decision), str(esc), str(outcome))
			continue
		}
		switch outcome {
		case "fixed":
			paths := append([]any{f["path"]}, asList(e["fix_files"])...)
			fixes = append(fixes, fix{fingerprint: fp, ref: e["commit"], paths: paths})
		case "dismissed":
			c.checkCitations(fp, e["evidence"], &errs, "dismissal")
		case "deferred":
			if sev, _ := severityOf(f).(string); contains(deferrableOnlyIfPreexisting, sev) && originOf(f) != "preexisting" {
				c.form(&errs, "%s: a %s finding the change introduced is never deferred; it is fixed. "+
					"Only a preexisting one may be, and a finding with no origin is introduced", fp, sev)
			}
			if strings.TrimSpace(asString(e["reason"])) == "" {
				c.form(&errs, "%s: a deferral gives no reason it is not fixed here", fp)
			}
			c.checkCitations(fp, e["evidence"], &errs, "deferral")
			c.checkIssue(fp, f, e["issue"], &errs)
		}
		if truthy(e["improbable"]) {
			if decision != "dismiss" || outcome != "dismissed" {
				errs = append(errs, fp+": improbable is only a reason to dismiss")
			}
			if e["harm"] != "none" {
				errs = append(errs, fmt.Sprintf("%s: dismissed as improbable with harm %s; only harm none may be", fp, repr(e["harm"])))
			}
			if strings.TrimSpace(asString(e["improbable_because"])) == "" {
				errs = append(errs, fp+": dismissed as improbable with no improbable_because naming its unlikely preconditions")
			}
		}
		if harm := e["harm"]; harm != nil && !contains(harms, asString(harm)) {
			errs = append(errs, fmt.Sprintf("%s: harm %s is not one of %s", fp, repr(harm), strings.Join(harms, "|")))
		}
	}

	if c.allForm(errs) {
		return errs, nil
	}
	after, landed, err := c.checkCommits(open, fixes, &errs)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return errs, nil
	}

	pass := open["pass"]
	entriesOut := asList(ledger["entries"])
	var unfixed []string
	for _, fp := range seen.order {
		e, f := seen.byFP[fp], want.byFP[fp]
		var commit, issue any
		if e["outcome"] == "fixed" {
			commit = c.resolveCommit(asString(e["commit"]))
		}
		if e["outcome"] == "deferred" {
			issue = e["issue"]
		}
		if e["outcome"] == "unfixed" {
			unfixed = append(unfixed, fp)
		}
		reason, present := e["reason"]
		if !present {
			reason = ""
		}
		entriesOut = append(entriesOut, obj{
			"pass":               pass,
			"fingerprint":        fp,
			"path":               f["path"],
			"line":               f["start_line"],
			"severity":           severityOf(f),
			"category":           f["category"],
			"origin":             originOf(f),
			"decision":           e["decision"],
			"escalation":         e["escalation"],
			"outcome":            e["outcome"],
			"evidence":           listOrEmpty(e["evidence"]),
			"reason":             reason,
			"improbable":         truthy(e["improbable"]),
			"improbable_because": e["improbable_because"],
			"harm":               e["harm"],
			"commit":             commit,
			"test":               e["test"],
			"fix_files":          listOrEmpty(e["fix_files"]),
			"issue":              issue,
			"dismissal_check":    nil,
		})
	}
	ledger["entries"] = entriesOut
	// The first pass reviews the whole change, so its origin base is the
	// phase's; a later pass's is whatever it was handed, and records nothing.
	// A review document without one (a pull request's, transcribed from
	// threads) records nothing either.
	if base, ok := review.(obj)["origin_base"].(string); ok && asInt(pass) == 1 && strings.TrimSpace(base) != "" {
		ledger["origin_base"] = strings.TrimSpace(base)
	}
	sort.Strings(unfixed)
	ledger["steps"] = append(asList(ledger["steps"]), obj{
		"step":         "pass",
		"pass":         pass,
		"head_before":  open["head"],
		"head_after":   after,
		"commits":      strsToAny(landed),
		"fingerprints": strsToAny(sortedOrder(want.order)),
		"unfixed":      strsToAny(unfixed),
		"warnings":     strsToAny(c.warnings),
		"recorded":     now(),
	})
	supersede(ledger)
	return nil, nil
}

func sortedOrder(order []string) []string {
	out := append([]string{}, order...)
	sort.Strings(out)
	return out
}

func (c *checker) recordCheck(ledger obj, r RecordOptions) ([]string, error) {
	open := ledger["open"].(obj)
	rawVerdicts, err := c.readJSON(r.Verdicts, "verdicts")
	if err != nil {
		return nil, err
	}
	rawEntries, err := c.readJSON(r.Report, "entries")
	if err != nil {
		return nil, err
	}
	var errs []string
	verdicts, okV := shaped(rawVerdicts, "verdicts", verdictFields, &errs)
	entries, okE := shaped(rawEntries, "report entries", checkFixFields, &errs)
	if !okV || !okE {
		return errs, nil
	}
	// A later pass can dismiss a fingerprint an earlier pass dismissed too, so
	// several entries can await the check under one fingerprint. The verifier
	// judges the fingerprint once, and its verdict lands on every one of them:
	// an entry left unjudged would send the same fingerprint to a second
	// check. Only standing dismissals are judged: awaitingCheck leaves out one
	// that a later fix of its fingerprint superseded.
	pendingEntries := awaitingCheck(ledger)
	var pendingOrder []string
	pending := map[string][]obj{}
	for _, e := range pendingEntries {
		fp := asString(e["fingerprint"])
		if _, ok := pending[fp]; !ok {
			pendingOrder = append(pendingOrder, fp)
		}
		pending[fp] = append(pending[fp], e)
	}
	var gotOrder []string
	got := map[string]obj{}
	for _, v := range verdicts {
		fp := asString(v["fingerprint"])
		switch {
		case pending[fp] == nil:
			errs = append(errs, fmt.Sprintf("%s: a verdict on no dismissal awaiting the check", repr(fp)))
		case got[fp] != nil:
			errs = append(errs, fp+": more than one verdict")
		case v["verdict"] != "agree" && v["verdict"] != "overturn":
			errs = append(errs, fmt.Sprintf("%s: verdict %s is not agree|overturn", fp, repr(v["verdict"])))
		default:
			got[fp] = v
			gotOrder = append(gotOrder, fp)
		}
	}
	for _, fp := range pendingOrder {
		if got[fp] == nil {
			errs = append(errs, fp+": received no verdict")
		}
	}
	overturned := map[string]bool{}
	for fp, v := range got {
		if v["verdict"] == "overturn" {
			overturned[fp] = true
		}
	}
	var doneOrder []string
	done := map[string]obj{}
	for _, e := range entries {
		fp := asString(e["fingerprint"])
		switch {
		case !overturned[fp]:
			errs = append(errs, fmt.Sprintf("%s: a fix reported for a dismissal the check did not overturn", repr(fp)))
		case done[fp] != nil:
			errs = append(errs, fp+": reported more than once")
		case e["outcome"] != "fixed" && e["outcome"] != "unfixed":
			errs = append(errs, fmt.Sprintf("%s: an overturned dismissal ends fixed or unfixed, not %s", fp, repr(e["outcome"])))
		default:
			done[fp] = e
			doneOrder = append(doneOrder, fp)
		}
	}
	for _, fp := range gotOrder {
		if overturned[fp] && done[fp] == nil {
			errs = append(errs, fp+": overturned, and no fix is reported for it")
		}
	}
	var fixes []fix
	for _, fp := range doneOrder {
		if done[fp]["outcome"] != "fixed" {
			continue
		}
		var paths []any
		for _, e := range pending[fp] {
			paths = append(paths, e["path"])
		}
		paths = append(paths, asList(done[fp]["fix_files"])...)
		fixes = append(fixes, fix{fingerprint: fp, ref: done[fp]["commit"], paths: paths})
	}
	after, landed, err := c.checkCommits(open, fixes, &errs)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return errs, nil
	}

	for _, entry := range pendingEntries {
		fp := asString(entry["fingerprint"])
		v := got[fp]
		entry["dismissal_check"] = v["verdict"]
		reason, present := v["reason"]
		if !present {
			reason = ""
		}
		entry["check_reason"] = reason
		if d := done[fp]; d != nil {
			entry["outcome"] = d["outcome"]
			if d["outcome"] == "fixed" {
				entry["commit"] = c.resolveCommit(asString(d["commit"]))
			} else {
				entry["commit"] = nil
			}
			entry["test"] = d["test"]
		}
	}
	var unfixed []string
	for _, fp := range doneOrder {
		if done[fp]["outcome"] == "unfixed" {
			unfixed = append(unfixed, fp)
		}
	}
	sort.Strings(unfixed)
	ledger["steps"] = append(asList(ledger["steps"]), obj{
		"step":         "check",
		"pass":         open["pass"],
		"head_before":  open["head"],
		"head_after":   after,
		"commits":      strsToAny(landed),
		"fingerprints": strsToAny(sortedOrder(gotOrder)),
		"unfixed":      strsToAny(unfixed),
		"warnings":     strsToAny(c.warnings),
		"recorded":     now(),
	})
	return nil, nil
}
