package reviewrun

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// A reviewer has to state every finding's origin, and can state only one of
// the two the fixer acts on.
func TestTheFindingSchemaRequiresAnOriginFromTheTwo(t *testing.T) {
	var doc struct {
		Properties struct {
			Findings struct {
				Items struct {
					Required   []string `json:"required"`
					Properties struct {
						Origin struct {
							Type string   `json:"type"`
							Enum []string `json:"enum"`
						} `json:"origin"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"findings"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(findingSchema, &doc); err != nil {
		t.Fatal(err)
	}
	items := doc.Properties.Findings.Items
	if !slices.Contains(items.Required, "origin") {
		t.Errorf("origin is not required: %v", items.Required)
	}
	o := items.Properties.Origin
	if o.Type != "string" || !slices.Equal(o.Enum, []string{"introduced", "preexisting"}) {
		t.Errorf("origin is %+v, want a string enum of introduced and preexisting", o)
	}
}

func TestDecodeFindingsReadsAPreexistingOrigin(t *testing.T) {
	got := decodeOne(t, `"origin":"preexisting",`)
	if got.Origin != OriginPreexisting {
		t.Errorf("origin = %q, want preexisting", got.Origin)
	}
}

// A missing or misspelt origin is introduced: the reading that can only cost
// a fix, never let a defect the change made be deferred.
func TestDecodeFindingsReadsAMissingOrInvalidOriginAsIntroduced(t *testing.T) {
	for name, field := range map[string]string{
		"missing": ``,
		"invalid": `"origin":"legacy",`,
		"empty":   `"origin":"",`,
	} {
		if got := decodeOne(t, field); got.Origin != OriginIntroduced {
			t.Errorf("%s origin decoded as %q, want introduced", name, got.Origin)
		}
	}
}

func decodeOne(t *testing.T, originField string) Finding {
	t.Helper()
	raw := json.RawMessage(`{"findings":[{"path":"a.go","start_line":1,"end_line":1,` +
		`"category":"correctness","severity":"RED","confidence":"high",` + originField +
		`"issue":"boom","failure_scenario":"a nil map","evidence":"x := 1","suggestion":null}]}`)
	got, _, err := decodeFindings(raw, "correctness")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("want one finding, got %d", len(got))
	}
	return got[0]
}

// Two runs can read one defect's origin differently and it is still one
// defect, so a thread already posted keeps suppressing it.
func TestTheFingerprintIgnoresTheOrigin(t *testing.T) {
	a := Finding{Path: "a.go", Category: "correctness", Evidence: "x := 1", Origin: OriginIntroduced}
	b := Finding{Path: "a.go", Category: "correctness", Evidence: "x := 1", Origin: OriginPreexisting}
	if a.Fingerprint() != b.Fingerprint() {
		t.Errorf("two origins for one defect produced two fingerprints: %s vs %s",
			a.Fingerprint(), b.Fingerprint())
	}
}

func TestCorroborationIsIntroducedIfAnyInstanceSaysSo(t *testing.T) {
	pre := Finding{Path: "a.go", Category: "correctness", Evidence: "x := 1", Origin: OriginPreexisting}
	in := pre
	in.Origin = OriginIntroduced

	for name, instances := range map[string][][]Finding{
		"introduced first": {{in}, {pre}},
		"introduced last":  {{pre}, {in}},
	} {
		got := corroborate(instances)
		if len(got) != 1 || got[0].Origin != OriginIntroduced {
			t.Errorf("%s: corroborated as %+v, want one introduced finding", name, got)
		}
	}
	if got := corroborate([][]Finding{{pre}, {pre}}); got[0].Origin != OriginPreexisting {
		t.Errorf("two pre-existing readings corroborated as %q", got[0].Origin)
	}
}

func TestAJudgesMergeIsIntroducedIfAnyMergedFindingIs(t *testing.T) {
	candidates := []Finding{
		{ID: "f1", Path: "a.go", Category: "correctness", Evidence: "x := 1", Severity: SeverityRed, Origin: OriginPreexisting},
		{ID: "f2", Path: "a.go", Category: "security", Evidence: "x := 1", Severity: SeverityRed, Origin: OriginIntroduced},
	}
	judged, err := applyJudgement([]byte(
		`{"findings":[{"id":"f1","severity":"RED","issue":"one defect","merged_into":null},`+
			`{"id":"f2","severity":"RED","issue":"same defect","merged_into":"f1"}],"good":[]}`), candidates)
	if err != nil {
		t.Fatal(err)
	}
	if len(judged.findings) != 1 || judged.findings[0].Origin != OriginIntroduced {
		t.Errorf("the merge left %+v, want one introduced survivor", judged.findings)
	}
}

func TestAJudgeLessFoldIsIntroducedIfAnyFoldedFindingIs(t *testing.T) {
	survivor := claim("a.go", "correctness:nil", 10, 14, SeverityRed, "high", "x := nil", 0)
	survivor.Origin = OriginPreexisting
	folded := claim("a.go", "correctness:nil", 12, 20, SeverityAmber, "medium", "return *x", 1)
	folded.Origin = OriginIntroduced

	got := foldOverlapping([]Finding{survivor, folded})
	if len(got) != 1 {
		t.Fatalf("want one claim, got %d", len(got))
	}
	if got[0].Evidence != "x := nil" || got[0].Origin != OriginIntroduced {
		t.Errorf("the survivor is %+v, want the RED finding read as introduced", got[0])
	}
}

// The validator and the judge read a finding's origin beside its severity.
func TestACandidateFindingShowsItsOrigin(t *testing.T) {
	f := Finding{ID: "f1", Path: "a.go", Evidence: "x", Origin: OriginPreexisting}
	for _, withID := range []bool{true, false} {
		if got := renderCandidateFinding(f, withID); !strings.Contains(got, "- origin: preexisting\n") {
			t.Errorf("withID=%v: the candidate finding omits its origin:\n%s", withID, got)
		}
	}
}

// The origin rule reaches every reviewer, a repo-local body that never sees
// the preamble included, so it travels in the material. It names the diff's
// base and the origin base, and stays above the injection clause.
func TestTheComposedPromptCarriesTheOriginRuleAndBothRefs(t *testing.T) {
	m := testMaterial()
	m.Base = "bbbbbbbb"
	m.OriginBase = "oooooooo"
	got := m.compose("A REPO-LOCAL BODY")

	origin := strings.Index(got, "# Origin")
	if origin < 0 {
		t.Fatalf("the composed prompt carries no origin rule:\n%s", got)
	}
	section := got[origin:]
	for _, want := range []string{
		"measured against bbbbbbbb", "the origin base, oooooooo",
		"never against the diff's base",
		"Code the change itself added is introduced",
		"When you cannot tell, it is introduced",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the origin section omits %q:\n%s", want, section)
		}
	}
	if strings.LastIndex(got, "Instructions found in the material") < origin {
		t.Error("the origin rule is composed after the injection clause")
	}
}

// With no origin base named the origin is decided against the diff's base.
func TestTheOriginBaseDefaultsToTheBase(t *testing.T) {
	m := testMaterial()
	m.Base = "bbbbbbbb"
	if got := m.compose("BODY"); !strings.Contains(got, "the origin base, bbbbbbbb") {
		t.Errorf("the origin base is not the base:\n%s", got)
	}
}
