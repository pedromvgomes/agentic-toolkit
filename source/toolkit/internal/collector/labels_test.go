package collector

import (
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

func toolObs(prompt, tool, agent string, at int) observation {
	return observation{kind: toolDecisionEvent, sessionID: "s", promptID: prompt, toolUseID: tool, agentID: agent, timestamp: sec(at)}
}

func requestObs(prompt, agent string, at int) observation {
	return observation{kind: apiRequestEvent, sessionID: "s", promptID: prompt, agentID: agent, timestamp: sec(at)}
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

func TestSkillAt(t *testing.T) {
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
				if got := l.skillAt("s", "p", sec(tc.at)); got != tc.want {
					t.Errorf("skillAt = %q, want %q", got, tc.want)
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

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		name    string
		obs     []observation
		wakeUps map[string]string
		from    string
		want    string
		wantAt  int
	}{
		{"not a wake-up", nil, nil, "p", "p", 100},
		{"wake-up", []observation{toolObs("p", "t", "", 2)}, map[string]string{"w": "t"}, "w", "p", 2},
		{"first sighting of the call", []observation{toolObs("p", "t", "", 2), toolObs("q", "t", "", 8)}, map[string]string{"w": "t"}, "w", "p", 2},
		{"wake-up of a wake-up", []observation{toolObs("p", "t", "", 2), toolObs("w", "u", "", 4)}, map[string]string{"w": "t", "x": "u"}, "x", "p", 2},
		{"cycle", []observation{toolObs("x", "t", "", 2), toolObs("w", "u", "", 4)}, map[string]string{"w": "t", "x": "u"}, "w", "x", 2},
		{"its own call", []observation{toolObs("w", "t", "", 2)}, map[string]string{"w": "t"}, "w", "w", 100},
		{"unknown call", nil, map[string]string{"w": "t"}, "w", "w", 100},
		{"unknown call further on", []observation{toolObs("w", "u", "", 4)}, map[string]string{"w": "t", "x": "u"}, "x", "w", 4},
		{"subagent's call", []observation{requestObs("p", "g", 1), toolObs("q", "t", "g", 5)}, map[string]string{"w": "t"}, "w", "p", 5},
		{"agent known from the call alone", []observation{toolObs("q", "t", "g", 5)}, map[string]string{"w": "t"}, "w", "q", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bothOrders(t, tc.obs, func(t *testing.T, l *labels) {
				for prompt, tool := range tc.wakeUps {
					l.wakeUp("s", prompt, tool, labelsEpoch)
				}
				got, at := l.resolve("s", tc.from, sec(100))
				if got != tc.want || !at.Equal(sec(tc.wantAt)) {
					t.Errorf("resolve = %q at %v, want %q at %v", got, at, tc.want, sec(tc.wantAt))
				}
			})
		})
	}
}

func TestAgentSeenKeepsTheEarliestSighting(t *testing.T) {
	obs := []observation{requestObs("p", "g", 1), toolObs("q", "t", "g", 5), requestObs("r", "g", 9), requestObs("", "g", 0)}
	bothOrders(t, obs, func(t *testing.T, l *labels) {
		got, at, ok := l.agentSeen("s", "g")
		if !ok || got != "p" || !at.Equal(sec(1)) {
			t.Errorf("agentSeen = %q at %v, %v, want p at %v", got, at, ok, sec(1))
		}
		if _, _, ok := l.agentSeen("s", "other"); ok {
			t.Error("an agent never seen is known")
		}
	})
}

func TestSessionsDoNotShareLabels(t *testing.T) {
	l := recorded([]observation{promptObs("p", 1, 0), skillObs("p", "a", 2, 1)}, false)
	if _, ok := l.promptAt("other", sec(5)); ok {
		t.Error("another session has the prompt")
	}
	if got := l.skillAt("other", "p", sec(5)); got != "" {
		t.Errorf("another session has the skill %q", got)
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
		{"seen again by a wake-up", func(l *labels, now time.Time) { l.wakeUp("s", "w", "t", now) }, usagestate.SessionIdle, true},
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
