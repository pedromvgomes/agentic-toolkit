// Package backlog reads a repository's backlog items from GitHub issues and
// decides whether one may be acted on.
//
// A backlog item's body chooses what an unattended session changes and which
// command it runs, so Verify answers trusted only when GitHub's own record
// shows that every hand that shaped the body has write access, a trusted
// actor queued it, and nobody changed it after that (ADR 0028). The package
// never posts to an issue, edits its body, or applies agtk:queued; it removes
// agtk:queued only when a session takes an item up or stops on it.
// What it writes is labels (ADR 0034): SetState moves an item between state
// labels, Sync creates and updates the canonical
// labels through a LabelStore, and Retire, which a person runs, adds each
// retired label's replacement to the open items carrying it and deletes the
// retired label through a RetireStore.
package backlog

// The canonical label names.
const (
	LabelStub       = "agtk:stub"
	LabelBlocked    = "agtk:blocked"
	LabelQueued     = "agtk:queued"
	LabelInProgress = "agtk:in-progress"
	LabelInReview   = "agtk:in-review"
	LabelFailed     = "agtk:failed"
	LabelNeedsHuman = "agtk:needs-human"
	LabelNeedsInfo  = "agtk:needs-info"

	// The kind labels. Every issue the toolkit writes carries exactly one.
	LabelInitiative  = "agtk:initiative"
	LabelFeature     = "agtk:feature"
	LabelBacklogItem = "agtk:backlog-item"
)

// Label is one label of the canonical set.
type Label struct {
	Name string `json:"name"`
	// Color is the label's colour as six lower-case hex digits with no
	// leading '#', the form GitHub reports and accepts.
	Color       string `json:"color"`
	Description string `json:"description"`
}

// labels is the canonical set, in the order it is printed.
var labels = []Label{
	{Name: LabelStub, Color: "57606a", Description: "Holds a goal and nothing to implement yet; never queued while it is a stub"},
	{Name: LabelBlocked, Color: "fbca04", Description: "Waiting on a predecessor that is not done"},
	{Name: LabelQueued, Color: "0e8a16", Description: "Ready for the factory to dispatch"},
	{Name: LabelInProgress, Color: "1d76db", Description: "A session is working on it"},
	{Name: LabelInReview, Color: "5319e7", Description: "Its pull request is open and awaiting review"},
	{Name: LabelFailed, Color: "b60205", Description: "Its run ended without a pull request"},
	{Name: LabelNeedsHuman, Color: "d93f0b", Description: "Stopped until a person looks at it"},
	{Name: LabelNeedsInfo, Color: "f9a03f", Description: "Its body leaves something open; it is detailed again before it is queued"},
	{Name: LabelInitiative, Color: "0052cc", Description: "A request planned into Features; never dispatched"},
	{Name: LabelFeature, Color: "006b75", Description: "One behaviour of the product, detailed for people; never dispatched"},
	{Name: LabelBacklogItem, Color: "bfdadc", Description: "One pull request's worth of a Feature's work"},
}

// Labels returns the canonical label set. The slice is a copy, so a caller
// that changes it changes nothing anyone else reads.
func Labels() []Label {
	return append([]Label(nil), labels...)
}

// RetiredLabel is a label the toolkit no longer writes. A repository that still
// carries it can delete it, or move its issues to ReplacedBy.
type RetiredLabel struct {
	Name string `json:"name"`
	// ReplacedBy is the canonical label that takes over its meaning, or nil
	// when none does.
	ReplacedBy *string `json:"replaced_by"`
}

var (
	inProgress = LabelInProgress

	// retired is the set of retired labels, in the order it is printed.
	retired = []RetiredLabel{
		{Name: "agtk:running", ReplacedBy: &inProgress},
	}
)

// Retired returns the retired labels. The slice is a copy, so a caller that
// changes it changes nothing anyone else reads.
func Retired() []RetiredLabel {
	out := make([]RetiredLabel, len(retired))
	for i, r := range retired {
		out[i] = r
		if r.ReplacedBy != nil {
			name := *r.ReplacedBy
			out[i].ReplacedBy = &name
		}
	}
	return out
}

// stateLabels are the labels that name an item's state. agtk:stub and
// agtk:needs-info are not: they are flags an item carries beside its state,
// and the kind labels say what an issue is, not where it is.
var stateLabels = []string{LabelBlocked, LabelQueued, LabelInProgress, LabelInReview, LabelFailed, LabelNeedsHuman}

// isPlanningKind reports whether an issue's labels mark it as an Initiative
// or a Feature. Neither is ever a backlog item. An issue with no kind label
// is read as a backlog item, so items written before the kind labels existed
// stay on the backlog.
func isPlanningKind(issueLabels []string) bool {
	for _, l := range issueLabels {
		if l == LabelInitiative || l == LabelFeature {
			return true
		}
	}
	return false
}
