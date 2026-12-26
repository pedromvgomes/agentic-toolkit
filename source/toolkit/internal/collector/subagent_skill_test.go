package collector

import "testing"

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
