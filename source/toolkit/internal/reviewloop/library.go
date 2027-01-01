package reviewloop

import "go.pedromvgomes.dev/agentic-toolkit/reviewloop"

// The library decides what a phase does next and names what a ledger holds. Its
// names are given here too, so the packages that use the ledger this one keeps
// import one reviewloop.

// What a ledger holds.
type (
	Acceptance = reviewloop.Acceptance
	Answer     = reviewloop.Answer
	Landing    = reviewloop.Landing
	Locks      = reviewloop.Locks
	Need       = reviewloop.Need
	NextFix    = reviewloop.NextFix
	OpenStep   = reviewloop.OpenStep
	Question   = reviewloop.Question
	Rejection  = reviewloop.Rejection
)

// The bounds the library holds a phase to.
const (
	Version       = reviewloop.Version
	Cap           = reviewloop.Cap
	RaiseCeiling  = reviewloop.RaiseCeiling
	MaxViolations = reviewloop.MaxViolations
)

// What an owner's answer may be.
const (
	AnswerDefer   = reviewloop.AnswerDefer
	AnswerDirect  = reviewloop.AnswerDirect
	AnswerMore    = reviewloop.AnswerMore
	AnswerCleared = reviewloop.AnswerCleared
	AnswerStop    = reviewloop.AnswerStop
)

// What fixes the next finding of a chain.
const (
	Correction = reviewloop.Correction
	Redesign   = reviewloop.Redesign
	NoFix      = reviewloop.NoFix
)

// What a rejected report locks, and the values of a lock that holds no value of the
// report's own.
const (
	LockFinding      = reviewloop.LockFinding
	LockDecisionDue  = reviewloop.LockDecisionDue
	LockNotDismissed = reviewloop.LockNotDismissed
	LockSeverity     = reviewloop.LockSeverity
	LockCategory     = reviewloop.LockCategory
	LockOrigin       = reviewloop.LockOrigin
	LockHarm         = reviewloop.LockHarm
	LockNeeds        = reviewloop.LockNeeds
	LockVerdict      = reviewloop.LockVerdict
	LockSet          = reviewloop.LockSet
	LockUnlessNeeds  = reviewloop.LockUnlessNeeds
)

// The questions the library answers of a ledger's parts.
var (
	Steps          = reviewloop.Steps
	EntryLanding   = reviewloop.EntryLanding
	HandedOn       = reviewloop.HandedOn
	NeedsOf        = reviewloop.NeedsOf
	ParseQuestions = reviewloop.ParseQuestions
	Remark         = reviewloop.Remark
	RoomToDirect   = reviewloop.RoomToDirect
)
