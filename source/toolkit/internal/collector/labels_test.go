package collector

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

var labelsEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// sec is n seconds after labelsEpoch.
func sec(n int) time.Time { return labelsEpoch.Add(time.Duration(n) * time.Second) }

func promptObs(prompt string, at int, seq int64) observation {
	return observation{kind: userPromptEvent, sessionID: "s", promptID: prompt, timestamp: sec(at), sequence: seq}
}

func skillObs(prompt, skill string, at int, seq int64) observation {
	return observation{kind: skillActivatedEvent, sessionID: "s", promptID: prompt, skill: skill, timestamp: sec(at), sequence: seq}
}

func agentSkillObs(prompt, agent, skill string, at int) observation {
	o := skillObs(prompt, skill, at, 0)
	o.agentID = agent
	return o
}

func toolObs(prompt, tool, agent string, at int) observation {
	return observation{kind: toolDecisionEvent, sessionID: "s", promptID: prompt, toolUseID: tool, agentID: agent, timestamp: sec(at)}
}

// requestObs is a request that began at second at.
func requestObs(prompt, agent string, at int) observation {
	return observation{kind: apiRequestEvent, sessionID: "s", promptID: prompt, agentID: agent, timestamp: sec(at)}
}

// startedByAgent is o with the subagent that started o's agent.
func startedByAgent(parent string, o observation) observation {
	o.parentAgentID = parent
	return o
}

func completedObs(prompt, agent string, at int) observation {
	return observation{kind: subagentCompletedEvent, sessionID: "s", promptID: prompt, agentID: agent, timestamp: sec(at)}
}

// recorded returns the labels after the observations arrive one at a time, in
// the order given or reversed, each delivered twice.
func recorded(obs []observation, reversed bool) *labels {
	obs = slices.Clone(obs)
	if reversed {
		slices.Reverse(obs)
	}
	l := newLabels()
	for _, o := range obs {
		l.record([]observation{o, o}, labelsEpoch)
	}
	return l
}

func bothOrders(t *testing.T, obs []observation, check func(*testing.T, *labels)) {
	t.Helper()
	for name, reversed := range map[string]bool{"in order": false, "reversed": true} {
		t.Run(name, func(t *testing.T) { check(t, recorded(obs, reversed)) })
	}
}

func TestStampBefore(t *testing.T) {
	s := stamp{sec(2), 2}
	for _, tc := range []struct {
		name string
		o    stamp
		want bool
	}{
		{"a later time", stamp{sec(3), 1}, true},
		{"an earlier time", stamp{sec(1), 3}, false},
		{"an equal time and a later sequence", stamp{sec(2), 3}, true},
		{"an equal time and an earlier sequence", stamp{sec(2), 1}, false},
		{"an equal stamp", s, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.before(tc.o); got != tc.want {
				t.Errorf("before = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOriginTakesThePromptsLatestSkill(t *testing.T) {
	for _, tc := range []struct {
		name string
		obs  []observation
		at   int
		want string
	}{
		{"no activation", []observation{promptObs("p", 1, 0)}, 5, ""},
		{"before the activation", []observation{skillObs("p", "a", 3, 1)}, 2, ""},
		{"at the activation", []observation{skillObs("p", "a", 3, 1)}, 3, "a"},
		{"another prompt's", []observation{skillObs("q", "a", 1, 1)}, 5, ""},
		{"nested skill", []observation{skillObs("p", "a", 1, 1), skillObs("p", "b", 3, 2)}, 5, "b"},
		{"before the nested skill", []observation{skillObs("p", "a", 1, 1), skillObs("p", "b", 3, 2)}, 2, "a"},
		{"equal times split by sequence", []observation{skillObs("p", "a", 1, 1), skillObs("p", "b", 1, 2)}, 1, "b"},
		{"sequence restarts", []observation{skillObs("p", "a", 1, 9), skillObs("p", "b", 3, 0)}, 5, "b"},
		{"unknown name masks", []observation{skillObs("p", "a", 1, 1), skillObs("p", "", 3, 2)}, 5, ""},
		{"mid-turn prompt clears nothing", []observation{promptObs("p", 1, 0), skillObs("p", "a", 2, 1), promptObs("p", 3, 2)}, 5, "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothOrders(t, tc.obs, func(t *testing.T, l *labels) {
				if prompt, got := l.origin("s", work{promptID: "p", at: sec(tc.at)}); prompt != "p" || got != tc.want {
					t.Errorf("origin = %q with skill %q, want p with %q", prompt, got, tc.want)
				}
			})
		})
	}
}

func TestPromptAt(t *testing.T) {
	for _, tc := range []struct {
		name string
		obs  []observation
		at   int
		want string
	}{
		{"no prompt", nil, 5, ""},
		{"an activation opens nothing", []observation{skillObs("p", "a", 1, 1)}, 5, ""},
		{"a tool call opens nothing", []observation{toolObs("p", "t", "", 1)}, 5, ""},
		{"before the first", []observation{promptObs("p", 3, 0)}, 2, ""},
		{"latest opened", []observation{promptObs("p", 1, 0), promptObs("q", 3, 1)}, 5, "q"},
		{"not a later one", []observation{promptObs("p", 1, 0), promptObs("q", 3, 1)}, 2, "p"},
		{"equal times split by sequence", []observation{promptObs("p", 1, 2), promptObs("q", 1, 1)}, 1, "p"},
		{"sequence restarts", []observation{promptObs("p", 1, 9), promptObs("q", 3, 0)}, 5, "q"},
		{"mid-turn prompt keeps its first time", []observation{promptObs("p", 1, 0), promptObs("q", 2, 1), promptObs("p", 3, 2)}, 5, "q"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothOrders(t, tc.obs, func(t *testing.T, l *labels) {
				got, ok := l.promptAt("s", sec(tc.at))
				if got != tc.want || ok != (tc.want != "") {
					t.Errorf("promptAt = %q, %v, want %q", got, ok, tc.want)
				}
			})
		})
	}
}

func TestOrigin(t *testing.T) {
	// The skill "a" is active in p from second 0 and "b" from second 3.
	nested := []observation{skillObs("p", "a", 0, 1), skillObs("p", "b", 3, 2)}
	started := slices.Concat(nested, []observation{toolObs("p", "t", "", 2)})
	bySubagent := slices.Concat(nested, []observation{requestObs("p", "g", 1), toolObs("q", "t", "g", 5)})
	woken := map[string]string{"w": "t"}
	main := func(prompt string) work { return work{promptID: prompt, at: sec(100)} }
	agent := func(prompt string, at int) work { return work{promptID: prompt, agentID: "g", at: sec(at)} }
	// g activates "own" at second 4 and starts h, whose first request begins at
	// second 6 and which starts i, whose first request begins at second 8.
	chain := slices.Concat(nested, []observation{requestObs("p", "g", 1), agentSkillObs("p", "g", "own", 4),
		startedByAgent("g", requestObs("p", "h", 6)), startedByAgent("h", requestObs("p", "i", 8))})
	by := func(agentID string) work { return work{promptID: "p", agentID: agentID, at: sec(9)} }
	for _, tc := range []struct {
		name      string
		obs       []observation
		wakeUps   map[string]string
		of        work
		want      string
		wantSkill string
	}{
		{"not a wake-up", nested, nil, main("p"), "p", "b"},
		{"wake-up", started, woken, main("w"), "p", "a"},
		{"first sighting of the call", slices.Concat(started, []observation{toolObs("q", "t", "", 8)}), woken, main("w"), "p", "a"},
		{"wake-up of a wake-up", slices.Concat(started, []observation{toolObs("w", "u", "", 4)}), map[string]string{"w": "t", "x": "u"}, main("x"), "p", "a"},
		{"cycle", []observation{toolObs("x", "t", "", 2), toolObs("w", "u", "", 4), skillObs("x", "a", 1, 1), skillObs("x", "b", 3, 2)},
			map[string]string{"w": "t", "x": "u"}, main("w"), "x", "a"},
		{"its own call", []observation{toolObs("w", "t", "", 2), skillObs("w", "a", 3, 1)}, woken, main("w"), "w", "a"},
		{"its own call, by a subagent with a skill", []observation{toolObs("w", "t", "g", 2), agentSkillObs("w", "g", "own", 1)}, woken, main("w"), "w", ""},
		{"unknown call", []observation{skillObs("w", "a", 1, 1)}, woken, main("w"), "w", "a"},
		{"unknown call further on", []observation{toolObs("w", "u", "", 4), skillObs("w", "a", 3, 1), skillObs("w", "b", 5, 2)},
			map[string]string{"w": "t", "x": "u"}, main("x"), "w", "a"},

		{"skill activated in a wake-up", slices.Concat(started, []observation{skillObs("w", "c", 50, 3)}), woken, main("w"), "p", "c"},
		{"skill activated later in a wake-up", slices.Concat(started, []observation{skillObs("w", "c", 101, 3)}), woken, main("w"), "p", "a"},
		{"unknown name in a wake-up masks", slices.Concat(started, []observation{skillObs("w", "", 50, 3)}), woken, main("w"), "p", ""},
		{"skill activated in the middle of a chain", slices.Concat(started, []observation{skillObs("w", "c", 3, 3), toolObs("w", "u", "", 4), skillObs("w", "d", 5, 4)}),
			map[string]string{"w": "t", "x": "u"}, main("x"), "p", "c"},

		{"agent's earliest sighting", slices.Concat(nested, []observation{requestObs("p", "g", 1), toolObs("q", "t", "g", 5), requestObs("r", "g", 9), requestObs("", "g", 0)}),
			nil, agent("r", 9), "p", "a"},
		{"agent whose request names a newer prompt", slices.Concat(nested, []observation{promptObs("p", 0, 0), promptObs("q", 2, 3), requestObs("q", "g", 1)}),
			nil, agent("q", 9), "p", "a"},
		{"agent started before any known prompt", slices.Concat(nested, []observation{promptObs("q", 2, 3), requestObs("p", "g", 1)}),
			nil, agent("p", 9), "p", "a"},
		{"nested agent whose starter outlived its prompt", slices.Concat(chain, []observation{promptObs("p", 0, 0), promptObs("q", 7, 3)}),
			nil, work{promptID: "q", agentID: "i", at: sec(9)}, "p", "own"},
		{"agent started in a wake-up that names a newer prompt", slices.Concat(started, []observation{promptObs("p", 0, 0), promptObs("w", 10, 3), promptObs("q", 12, 4), requestObs("q", "g", 11)}),
			woken, agent("q", 13), "p", "a"},
		{"agent never seen", nested, nil, agent("p", 5), "p", "b"},
		{"agent first seen in a wake-up", slices.Concat(started, []observation{requestObs("w", "g", 10)}), woken, agent("w", 10), "p", "a"},
		{"agent's own skill", slices.Concat(nested, []observation{requestObs("p", "g", 1), agentSkillObs("p", "g", "own", 6)}), nil, agent("p", 6), "p", "own"},
		{"before the agent's own skill", slices.Concat(nested, []observation{requestObs("p", "g", 1), agentSkillObs("p", "g", "own", 6)}), nil, agent("p", 5), "p", "a"},
		{"agent's own skill in a newer prompt", slices.Concat(nested, []observation{requestObs("p", "g", 1), agentSkillObs("q", "g", "own", 6)}), nil, agent("q", 7), "p", "own"},
		{"agent's own skill of unknown name masks", slices.Concat(nested, []observation{requestObs("p", "g", 1), agentSkillObs("p", "g", "", 6)}), nil, agent("p", 7), "p", ""},
		{"agent's own skill is not the main agent's", slices.Concat(nested, []observation{agentSkillObs("p", "g", "own", 6)}), nil, main("p"), "p", "b"},
		{"agent's own skill is not another agent's", slices.Concat(nested, []observation{agentSkillObs("p", "g", "own", 6)}), nil, work{promptID: "p", agentID: "h", at: sec(7)}, "p", "b"},

		{"subagent's call", bySubagent, woken, main("w"), "p", "a"},
		{"agent known from the call alone", []observation{toolObs("q", "t", "g", 5), skillObs("q", "a", 5, 1), skillObs("q", "b", 6, 2)}, woken, main("w"), "q", "a"},
		{"call of a subagent with its own skill", slices.Concat(bySubagent, []observation{agentSkillObs("q", "g", "own", 4)}), woken, main("w"), "p", "own"},
		{"started by a subagent with a skill", chain, nil, by("h"), "p", "own"},
		{"three levels", chain, nil, by("i"), "p", "own"},
		{"own skill before the starter's", slices.Concat(chain, []observation{agentSkillObs("p", "h", "mine", 7)}), nil, by("h"), "p", "mine"},
		{"the nearest starter's skill", slices.Concat(chain, []observation{agentSkillObs("p", "h", "mine", 7)}), nil, by("i"), "p", "mine"},
		{"starter's skill activated after the start", slices.Concat(chain, []observation{agentSkillObs("p", "g", "late", 7)}), nil, by("h"), "p", "own"},
		{"starter's only skill activated after the start", slices.Concat(nested, []observation{requestObs("p", "g", 1),
			startedByAgent("g", requestObs("p", "h", 6)), agentSkillObs("p", "g", "late", 7)}), nil, by("h"), "p", "a"},
		{"starter that outlived its prompt", slices.Concat(nested, []observation{requestObs("p", "g", 1), skillObs("q", "c", 5, 3),
			startedByAgent("g", requestObs("q", "h", 6))}), nil, work{promptID: "q", agentID: "h", at: sec(9)}, "p", "a"},
		{"wake-up of a nested subagent's call", slices.Concat(chain, []observation{startedByAgent("h", toolObs("p", "t", "i", 8))}), woken, main("w"), "p", "own"},
		{"starter woken again", slices.Concat(chain, []observation{toolObs("p", "t", "g", 5), requestObs("w", "g", 20),
			startedByAgent("g", requestObs("w", "j", 21))}), woken, work{promptID: "w", agentID: "j", at: sec(22)}, "p", "own"},
		{"starter never seen", slices.Concat(nested, []observation{startedByAgent("ghost", requestObs("p", "h", 2))}), nil, by("h"), "p", "a"},
		{"its own parent", []observation{startedByAgent("h", requestObs("p", "h", 2)), agentSkillObs("p", "h", "own", 3)}, nil, by("h"), "p", "own"},
		{"cycle of parents", []observation{startedByAgent("i", requestObs("p", "h", 2)), startedByAgent("h", requestObs("p", "i", 3)),
			agentSkillObs("p", "i", "own", 1)}, nil, by("h"), "p", "own"},

		{"call before the subagent's own skill", slices.Concat(bySubagent, []observation{agentSkillObs("q", "g", "own", 6)}), woken, main("w"), "p", "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothOrders(t, tc.obs, func(t *testing.T, l *labels) {
				for prompt, tool := range tc.wakeUps {
					l.reportPrompt("s", prompt, tool, labelsEpoch)
				}
				if got, skill := l.origin("s", tc.of); got != tc.want || skill != tc.wantSkill {
					t.Errorf("origin = %q with skill %q, want %q with %q", got, skill, tc.want, tc.wantSkill)
				}
			})
		})
	}
}

func TestARunOfAnAgentIsPlacedByItsOwnStart(t *testing.T) {
	// g runs three times: in p from second 2 to 4, activating "own", in q from
	// second 12 to 15 and in r from second 21. A tool result shares the second
	// of the first completion.
	runs := []observation{
		promptObs("p", 0, 0), skillObs("p", "a", 1, 1),
		requestObs("p", "g", 2), agentSkillObs("p", "g", "own", 3), toolObs("p", "x", "g", 4), completedObs("p", "g", 4),
		promptObs("q", 10, 0), skillObs("q", "b", 11, 1),
		requestObs("q", "g", 12), toolObs("q", "y", "g", 13), completedObs("q", "g", 15),
		promptObs("r", 20, 0), requestObs("r", "g", 21),
	}
	// g starts h, which outlives it and is continued in q.
	nested := []observation{
		promptObs("p", 0, 0), skillObs("p", "a", 1, 1), requestObs("p", "g", 2), agentSkillObs("p", "g", "own", 3),
		startedByAgent("g", requestObs("p", "h", 4)), completedObs("p", "g", 5), completedObs("p", "h", 7),
		promptObs("q", 10, 0), skillObs("q", "b", 11, 1), startedByAgent("g", requestObs("q", "h", 12)),
	}
	// The wake-up w is for call t. g is continued in it, and q arrives while
	// the first request of that run runs.
	woken := []observation{
		promptObs("p", 0, 0), skillObs("p", "a", 1, 1), requestObs("p", "g", 2), toolObs("p", "t", "", 3), skillObs("p", "z", 4, 2), completedObs("p", "g", 5),
		promptObs("w", 10, 0), promptObs("q", 13, 0), requestObs("q", "g", 12),
	}
	early, late := requestObs("q", "g", 3), requestObs("r", "g", 3)
	early.sequence, late.sequence = 1, 2
	g := func(prompt string, at int) work { return work{promptID: prompt, agentID: "g", at: sec(at)} }
	h := func(prompt string, at int) work { return work{promptID: prompt, agentID: "h", at: sec(at)} }
	for _, tc := range []struct {
		name      string
		obs       []observation
		of        work
		want      string
		wantSkill string
	}{
		{"the first run", runs, g("p", 2), "p", "a"},
		{"the first run as it completes", runs, g("p", 4), "p", "own"},
		{"continued in a later prompt with a skill", runs, g("q", 12), "q", "b"},
		{"the second run as it completes", runs, g("q", 15), "q", "b"},
		{"continued twice", runs, g("r", 21), "r", ""},
		{"outlives its prompt without completing", []observation{promptObs("p", 0, 0), skillObs("p", "a", 1, 1), requestObs("p", "g", 2),
			promptObs("q", 10, 0), skillObs("q", "b", 11, 1), requestObs("q", "g", 12)}, g("q", 12), "p", "a"},
		{"continued in a wake-up", woken, g("q", 12), "p", "a"},
		{"a continued agent starts another", append(slices.Clone(runs), startedByAgent("g", requestObs("q", "h", 14))), h("q", 14), "q", "b"},
		{"a nested agent's first run", nested, h("p", 6), "p", "own"},
		{"a nested agent continued after its parent completed", nested, h("q", 12), "q", "b"},
		{"a parent seen only later", []observation{promptObs("p", 0, 0), skillObs("p", "a", 1, 1), startedByAgent("g", requestObs("p", "h", 2)),
			promptObs("q", 10, 0), requestObs("q", "g", 12)}, h("p", 2), "p", "a"},
		{"sightings at one time split by sequence", []observation{late, early}, g("r", 3), "q", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothOrders(t, tc.obs, func(t *testing.T, l *labels) {
				l.reportPrompt("s", "w", "t", labelsEpoch)
				if got, skill := l.origin("s", tc.of); got != tc.want || skill != tc.wantSkill {
					t.Errorf("origin = %q with skill %q, want %q with %q", got, skill, tc.want, tc.wantSkill)
				}
			})
		})
	}
}

func TestAnEventReceivedTwiceIsHeldOnce(t *testing.T) {
	first, second := requestObs("p", "g", 1), requestObs("p", "g", 2)
	l := newLabels()
	l.record([]observation{second, completedObs("p", "g", 3), first, first, completedObs("p", "g", 3), second}, labelsEpoch)
	g := l.sessions["s"].agents["g"]
	if len(g.sightings) != 2 || len(g.completions) != 1 {
		t.Errorf("held %d sightings and %d completions, want 2 and 1", len(g.sightings), len(g.completions))
	}
}

func TestSightingsWithOneStampStartARunWhicheverArrivesFirst(t *testing.T) {
	named := func(prompt, parent string) observation { return startedByAgent(parent, requestObs(prompt, "g", 1)) }
	for _, tc := range []struct {
		name string
		obs  []observation
		want sighting
	}{
		{"one names a parent", []observation{named("p", ""), named("q", "h")}, sighting{promptID: "q", parentID: "h"}},
		{"both name the same parent", []observation{named("p", "h"), named("q", "h")}, sighting{promptID: "p", parentID: "h"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothOrders(t, tc.obs, func(t *testing.T, l *labels) {
				tc.want.stamp = stamp{at: sec(1)}
				if got, ok := l.sessions["s"].agents["g"].start(sec(1)); !ok || got != tc.want {
					t.Errorf("start = %+v, %v, want %+v", got, ok, tc.want)
				}
			})
		})
	}
}

func TestRunsMatchAScanOfEveryEvent(t *testing.T) {
	// The times are a nanosecond apart, the least a Time can tell apart.
	const times = 200
	tick := func(n int) time.Time { return labelsEpoch.Add(time.Duration(n)) }
	rng := rand.New(rand.NewPCG(1, 2))
	var sightings []sighting
	var completions []time.Time
	l := newLabels()
	for range 300 {
		at := tick(rng.IntN(times))
		if rng.IntN(6) == 0 {
			o := completedObs("p", "g", 0)
			o.timestamp = at
			completions = append(completions, at)
			l.record([]observation{o}, labelsEpoch)
			continue
		}
		o := startedByAgent([]string{"", "h", "i"}[rng.IntN(3)], requestObs([]string{"p", "q"}[rng.IntN(2)], "g", 0))
		o.timestamp, o.sequence = at, int64(rng.IntN(3))
		sightings = append(sightings, sighting{stamp{o.timestamp, o.sequence}, o.promptID, o.parentAgentID})
		l.record([]observation{o}, labelsEpoch)
	}
	sameRun := func(from, at time.Time) bool {
		return !from.After(at) && !slices.ContainsFunc(completions, func(c time.Time) bool {
			return !c.Before(from) && c.Before(at)
		})
	}
	g := l.sessions["s"].agents["g"]
	for n := range times + 1 {
		at := tick(n)
		var want sighting
		wantOK := false
		for _, seen := range sightings {
			if sameRun(seen.at, at) && (!wantOK || seen.compare(want) < 0) {
				want, wantOK = seen, true
			}
		}
		if got, ok := g.start(at); got != want || ok != wantOK {
			t.Errorf("start(%d) = %+v, %v, want %+v, %v", n, got, ok, want, wantOK)
		}
		for m := range times + 1 {
			if got, want := g.sameRun(tick(m), at), sameRun(tick(m), at); got != want {
				t.Errorf("sameRun(%d, %d) = %v, want %v", m, n, got, want)
			}
		}
	}
}

func TestSessionsDoNotShareLabels(t *testing.T) {
	l := recorded([]observation{promptObs("p", 1, 0), skillObs("p", "a", 2, 1)}, false)
	if _, ok := l.promptAt("other", sec(5)); ok {
		t.Error("another session has the prompt")
	}
	if prompt, got := l.origin("other", work{promptID: "p", at: sec(5)}); prompt != "p" || got != "" {
		t.Errorf("another session's work is in %q with skill %q, want p with none", prompt, got)
	}
}

func TestEvictDropsIdleSessions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		touch func(*labels, time.Time)
		idle  time.Duration
		kept  bool
	}{
		{"short of the idle time", nil, usagestate.SessionIdle - time.Nanosecond, true},
		{"at the idle time", nil, usagestate.SessionIdle, false},
		{"seen again by an event", func(l *labels, now time.Time) { l.record([]observation{requestObs("p", "", 2)}, now) }, usagestate.SessionIdle, true},
		{"seen again by a wake-up", func(l *labels, now time.Time) { l.reportPrompt("s", "w", "t", now) }, usagestate.SessionIdle, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := recorded([]observation{promptObs("p", 1, 0)}, false)
			if tc.touch != nil {
				tc.touch(l, labelsEpoch.Add(time.Hour))
			}
			l.evict(labelsEpoch.Add(tc.idle))
			if _, ok := l.promptAt("s", sec(5)); ok != tc.kept {
				t.Errorf("kept = %v, want %v", ok, tc.kept)
			}
		})
	}
}
