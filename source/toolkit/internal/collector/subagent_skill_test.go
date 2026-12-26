package collector

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// subagentSkill is what Claude Code 2.1.358 exports when the main agent, which
// runs no skill, starts a subagent that activates one. The activation carries
// the shared prompt id and the subagent's agent_id, and no request of the
// prompt carries a skill.name.
func subagentSkill() []event {
	return []event{
		typed("p1", 1),
		called("p1", "spawn", 2),
		req("main-before", "p1", 2),
		called("p1", "skill", 3, "agent_id", "ag"),
		req("ag-chose", "p1", 3, "agent_id", "ag", "agent.name", "general-purpose"),
		rec("skill_activated", "p1", 4, "skill.name", "review", "agent_id", "ag"),
		req("ag-after", "p1", 5, "agent_id", "ag", "agent.name", "general-purpose"),
	}
}

func TestASubagentsSkillIsNotChargedToOtherAgents(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.register(t, "s")
	want(t, postLogs(t, r.base, append(subagentSkill(),
		req("main-after", "p1", 6),
		req("other", "p1", 7, "agent_id", "ag2", "agent.name", "general-purpose"),
	)...), 200)
	got := map[string]string{}
	for _, row := range r.wire.rows() {
		id, _ := row["request_id"].(string)
		got[id], _ = row["skill"].(string)
	}
	if got["ag-after"] != "review" {
		t.Errorf("ag-after has the skill %q, want review", got["ag-after"])
	}
	for _, id := range []string{"main-before", "ag-chose", "main-after", "other"} {
		skill, sent := got[id]
		if !sent {
			t.Errorf("%s was not sent", id)
		}
		if skill != "" {
			t.Errorf("%s has the skill %q, want none (all rows: %v)", id, skill, got)
		}
	}
}

func TestAMainAgentsChildDoesNotTakeASubagentsSkill(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, append(subagentSkill(), called("p1", "start-child", 6))...), 200)
	r.at(20)
	r.child(t, "c")
	child := req("child", "cp", 21)
	child.sessionID = "c"
	want(t, postLogs(t, r.base, child), 200)
	r.timers.fire()
	r.wantParents(t, map[string][2]string{
		"main-before": {}, "ag-chose": {}, "ag-after": {}, "child": {"p1", ""},
	})
}

// TestASubagentStartsWhenItsFirstRequestBegins covers what happens while the
// first request of a subagent runs. The request is reported when it ends, under
// the prompt open by then.
func TestASubagentStartsWhenItsFirstRequestBegins(t *testing.T) {
	review := []event{typed("p1", 1), activated("p1", "review", 2)}
	// sub's request begins at second 3 and ends at second 10.
	first := func(prompt string, kv ...string) event {
		return req("sub", prompt, 10, append([]string{"agent_id", "ag", "duration_ms", "7000"}, kv...)...)
	}
	for _, tc := range []struct {
		name string
		evs  []event
		// want is the prompt_id and skill of sub.
		want [2]string
	}{
		{"a new prompt arrives", append(review, typed("p2", 6), first("p2")), [2]string{"p1", "review"}},
		{"a new prompt with a skill arrives", append(review, typed("p2", 6), activated("p2", "other", 7), first("p2")), [2]string{"p1", "review"}},
		{"the main agent activates a skill", append(review, activated("p1", "nested", 5), first("p1")), [2]string{"p1", "review"}},
		{"the main agent activates its only skill", []event{typed("p1", 1), activated("p1", "late", 5), first("p1")}, [2]string{"p1", ""}},
		{"the starting subagent activates a skill",
			append(review, req("starter", "p1", 3, "agent_id", "g", "duration_ms", "1000"),
				rec("skill_activated", "p1", 5, "skill.name", "late", "agent_id", "g"), first("p1", "parent_agent_id", "g")),
			[2]string{"p1", "review"}},
		{"it makes a tool call after a new prompt and a skill",
			append(review, activated("p1", "nested", 5), typed("p2", 6), called("p2", "t", 9, "agent_id", "ag"), first("p2")),
			[2]string{"p1", "review"}},
		{"nothing says how long it ran", append(review, activated("p1", "nested", 5), req("sub", "p1", 10, "agent_id", "ag")), [2]string{"p1", "nested"}},
		{"no prompt is known", []event{activated("p1", "review", 2), first("p1")}, [2]string{"p1", "review"}},
		{"only a later prompt is known", []event{typed("p2", 6), first("p2")}, [2]string{"p2", ""}},
	} {
		for order, evs := range map[string][]event{"in order": tc.evs, "reversed": reversed(tc.evs)} {
			t.Run(tc.name+", "+order, func(t *testing.T) {
				r := newRig(t, rigOpts{})
				r.register(t, "s")
				want(t, post(t, r.base+"/v1/logs", "application/json", timedLogsJSON(evs), nil), 200)
				for _, row := range r.wire.rows() {
					if row["request_id"] != "sub" {
						continue
					}
					prompt, _ := row["prompt_id"].(string)
					skill, _ := row["skill"].(string)
					if got := [2]string{prompt, skill}; got != tc.want {
						t.Errorf("sub is in %q, want %q", got, tc.want)
					}
					if row["timestamp"] != first("p1").extra["event.timestamp"] {
						t.Errorf("sub's timestamp is %v, want the one reported", row["timestamp"])
					}
					for key := range row {
						if strings.Contains(key, "duration") {
							t.Errorf("%s was sent", key)
						}
					}
					return
				}
				t.Error("sub was not sent")
			})
		}
	}
}

// TestAContinuedSubagentsRowsTakeThePromptThatContinuedIt sends what Claude Code
// 2.1.358 exports when the main agent sends a finished subagent a message in a
// later prompt: the same agent_id, the new prompt and no skill.name.
func TestAContinuedSubagentsRowsTakeThePromptThatContinuedIt(t *testing.T) {
	ag := []string{"agent_id", "ag"}
	completed := func(prompt string, at int) event {
		return rec("subagent_completed", prompt, at, append([]string{"duration_ms", "1000", "agent_type", "probe"}, ag...)...)
	}
	first := []event{typed("p1", 1), activated("p1", "review", 2), called("p1", "spawn", 3), req("first", "p1", 5, ag...), completed("p1", 6)}
	second := []event{typed("p2", 10), activated("p2", "other", 11), called("p2", "send", 12), req("second", "p2", 14, ag...), completed("p2", 15)}
	for name, exports := range map[string][][]event{
		"one export per prompt":     {first, second},
		"one export":                {slices.Concat(first, second)},
		"one export, in reverse":    {reversed(slices.Concat(first, second))},
		"the completion comes last": {first[:4], append(slices.Clone(second), first[4])},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOpts{})
			r.register(t, "s")
			for _, evs := range exports {
				want(t, post(t, r.base+"/v1/logs", "application/json", timedLogsJSON(evs), nil), 200)
			}
			got := map[string][2]any{}
			for _, row := range r.wire.rows() {
				id, _ := row["request_id"].(string)
				got[id] = [2]any{row["prompt_id"], row["skill"]}
			}
			if wanted := map[string][2]any{"first": {"p1", "review"}, "second": {"p2", "other"}}; !maps.Equal(got, wanted) {
				t.Errorf("rows (prompt, skill) = %v, want %v", got, wanted)
			}
			if c := r.counters(t); c != (usagestate.Counters{}) {
				t.Errorf("counters %+v, want none", c)
			}
		})
	}
}

func TestTheRequestThatChoseASkillDoesNotCountToIt(t *testing.T) {
	for name, agent := range map[string][]string{"main agent": nil, "subagent": {"agent_id", "ag"}} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOpts{})
			r.register(t, "s")
			// chose runs from second 2 to 10 and calls Skill, then another tool.
			chose := req("chose", "p1", 10, append([]string{"duration_ms", "8000"}, agent...)...)
			evs := []event{
				typed("p1", 1),
				rec("skill_activated", "p1", 5, append([]string{"skill.name", "review"}, agent...)...),
				chose,
				req("next", "p1", 14, append([]string{"duration_ms", "3000"}, agent...)...),
			}
			want(t, post(t, r.base+"/v1/logs", "application/json", timedLogsJSON(evs), nil), 200)
			got := map[string]any{}
			for _, row := range r.wire.rows() {
				id, _ := row["request_id"].(string)
				got[id] = row["skill"]
				if id == "chose" && row["timestamp"] != chose.extra["event.timestamp"] {
					t.Errorf("chose's timestamp is %v, want the one reported", row["timestamp"])
				}
			}
			if wanted := map[string]any{"chose": nil, "next": "review"}; !maps.Equal(got, wanted) {
				t.Errorf("skills = %v, want %v", got, wanted)
			}
		})
	}
}

// timedLogsJSON is logsJSON with duration_ms an integer attribute, as Claude
// Code exports it.
func timedLogsJSON(evs []event) []byte {
	return bytes.ReplaceAll(logsJSON(evs...), []byte(`"duration_ms","value":{"stringValue"`), []byte(`"duration_ms","value":{"intValue"`))
}

func reversed(evs []event) []event {
	evs = slices.Clone(evs)
	slices.Reverse(evs)
	return evs
}
