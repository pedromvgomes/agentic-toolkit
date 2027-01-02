package reviewrun

import "encoding/json"

// The schemas are the single definition of what each run answers with. No
// prompt body restates them: a shape written twice is a shape that drifts, and
// the copy in prose is the one nothing validates.
//
// start_line and end_line are `integer` or `null` rather than a string like
// "line or range, or n/a". A number needs no parser, and a finding's line has
// to be a number anyway before it can become an inline comment.
//
// severity and confidence are enums, so a reviewer cannot answer "high-ish"
// and have it read as a severity nothing on the ladder matches. Confidence
// carries a description because the judge re-severities on it: a field that
// changes an outcome and is defined nowhere is a field every reviewer fills in
// differently.
//
// Every key in a `properties` is also in that object's `required`. OpenAI's
// strict structured-output mode refuses a schema where one is not, and refuses
// it at the provider rather than at the model, so the run dies having looked at
// nothing: "Invalid schema for response_format". A field that is genuinely
// optional says so in its type — `["string", "null"]`, the way start_line does
// — and stays in `required`. Claude accepts either spelling, so a schema that
// breaks this is green on one provider and fatal on the other.

// findingSchema is what a reviewer answers with.
//
// attacks is required and never null, so a reviewer that files nothing still
// says what it tried: an empty findings list is a clean review only beside the
// attacks that failed, and is otherwise indistinguishable from a run that did
// not look.
var findingSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["findings", "attacks"],
  "properties": {
    "attacks": {
      "type": "array",
      "items": {"type": "string"},
      "description": "Every attack tried on the change, one line each: the input, state or ordering tried, and how it ended — filed as a finding, or the code that stopped it."
    },
    "findings": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["path", "start_line", "end_line", "category", "severity", "confidence", "origin", "issue", "failure_scenario", "evidence", "suggestion"],
        "properties": {
          "path":       {"type": "string", "description": "File the finding is in, relative to the repository root."},
          "start_line": {"type": ["integer", "null"], "description": "First line of the region, or null for a claim with no line."},
          "end_line":   {"type": ["integer", "null"], "description": "Last line of the region, or null."},
          "category":   {"type": "string", "description": "Kind of problem, e.g. correctness, security:prompt-injection, performance."},
          "severity":   {"type": "string", "enum": ["RED", "AMBER", "GREEN"]},
          "confidence": {"type": "string", "enum": ["high", "medium", "low"], "description": "How firm the diagnosis is, given the finding is worth filing at all: high when the failure follows from the code as written, medium when one step rests on an unconfirmed reading, low when the mechanism has a gap. Not a second severity."},
          "origin":     {"type": "string", "enum": ["introduced", "preexisting"], "description": "introduced when the defect, or the path that reaches it, does not exist at the origin base; preexisting when the same input already failed the same way there."},
          "issue":      {"type": "string", "description": "The claim: what is wrong and what it causes."},
          "failure_scenario": {"type": "string", "description": "The inputs or state that lead this code to a wrong result or a crash, concrete enough that whoever disputes the finding has to show they cannot occur. A finding without one is not accepted."},
          "evidence":   {"type": "string", "description": "The offending line or lines, quoted verbatim from the file."},
          "suggestion": {"type": ["string", "null"], "description": "What to do about it, or null when there is nothing to suggest."}
        }
      }
    }
  }
}`)

// validatorSchema is what a validator answers with. It sees one finding, so it
// returns one verdict and never a set.
//
// severity is required on every verdict, and read only on a downgrade. An
// unverified finding is lowered one step by agtk, not by the validator, so a
// validator cannot turn "I could not tell" into whatever severity it likes.
var validatorSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["verdict", "severity", "reason"],
  "properties": {
    "verdict":  {"type": "string", "enum": ["upheld", "rejected", "downgraded", "unverified"]},
    "severity": {"type": "string", "enum": ["RED", "AMBER", "GREEN"], "description": "The severity the finding deserves. Read only when the verdict is downgraded."},
    "reason":   {"type": "string", "description": "Why, in one or two sentences, citing the code. For rejected, the code that makes the failure scenario impossible."}
  }
}`)

// judgeSchema is what the judge answers with: ids, severities and prose.
//
// It carries no path, no line and no evidence. Those are re-attached by agtk
// from the candidate finding that was issued the id, because a pass that may rewrite a
// quote is a pass that may silently break a finding's identity across runs.
// See ADR 0008.
var judgeSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["findings", "good"],
  "properties": {
    "findings": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["id", "severity", "issue", "suggestion", "merged_into"],
        "properties": {
          "id":          {"type": "string", "description": "The id this finding was given in the input set. Never invent one."},
          "severity":    {"type": "string", "enum": ["RED", "AMBER", "GREEN"]},
          "issue":       {"type": "string", "description": "The final wording of the claim."},
          "suggestion":  {"type": ["string", "null"], "description": "What to do about it, or null when there is nothing to suggest."},
          "merged_into": {"type": ["string", "null"], "description": "The id of the surviving finding this one is merged into, or null when this finding survives in its own right. A merged finding does not survive on its own."}
        }
      }
    },
    "good": {
      "type": "array",
      "items": {"type": "string"},
      "description": "What this change does well. Attributed to nothing, so it needs no id."
    }
  }
}`)

// assessmentSchema is what an assessment answers with. The levels are described
// here because a repository's own prompt need not define them.
var assessmentSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["level", "reasons"],
  "properties": {
    "level":   {"type": "string", "enum": ["low", "medium", "high"], "description": "The risk of merging the change: low when a mistake in it would do little harm and is easy to undo, medium when a person should know what could go wrong, high when a person should decide on the merge."},
    "reasons": {"type": "array", "items": {"type": "string"}, "description": "Why the level is what it is, one sentence each, naming the file it is about. At least one, for low as well."}
  }
}`)

// reviewerAnswer is the decoded shape of findingSchema.
type reviewerAnswer struct {
	Attacks  []string `json:"attacks"`
	Findings []struct {
		Path       string   `json:"path"`
		StartLine  *int     `json:"start_line"`
		EndLine    *int     `json:"end_line"`
		Category   string   `json:"category"`
		Severity   Severity `json:"severity"`
		Confidence string   `json:"confidence"`
		Origin     Origin   `json:"origin"`
		Issue      string   `json:"issue"`
		// FailureScenario is required by the schema and still checked on
		// decode: a provider that honours the schema loosely can send it
		// empty.
		FailureScenario string `json:"failure_scenario"`
		Evidence        string `json:"evidence"`
		Suggestion      string `json:"suggestion"`
	} `json:"findings"`
}

// judgeAnswer is the decoded shape of judgeSchema.
type judgeAnswer struct {
	Findings []struct {
		ID         string   `json:"id"`
		Severity   Severity `json:"severity"`
		Issue      string   `json:"issue"`
		Suggestion string   `json:"suggestion"`
		// MergedInto names the surviving finding this one is folded into, and
		// is empty when this one survives in its own right.
		MergedInto string `json:"merged_into"`
	} `json:"findings"`
	Good []string `json:"good"`
}
