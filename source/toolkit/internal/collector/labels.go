package collector

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// labels remembers, per session, what places a row in its prompt and skill. It
// is never written to disk. The caller records only registered sessions.
type labels struct {
	mu       sync.Mutex
	sessions map[string]*sessionLabels
}

type sessionLabels struct {
	lastSeen time.Time
	prompts  map[string]*promptLabels
	// agents is keyed by agent_id, and tools holds the first sighting of each
	// tool_use_id.
	agents map[string]*agentLabels
	tools  map[string]toolCall
	// reported maps the id of each reported prompt to the tool_use_id that
	// started its work, empty for a prompt that is not a wake-up. The tools map
	// never holds an empty id, so such a prompt keeps its own work.
	reported map[string]string
}

// stamp orders events. The sequence restarts when a session resumes, so it only
// splits equal times.
type stamp struct {
	at       time.Time
	sequence int64
}

func (s stamp) compare(o stamp) int {
	return cmp.Or(s.at.Compare(o.at), cmp.Compare(s.sequence, o.sequence))
}

func (s stamp) before(o stamp) bool { return s.compare(o) < 0 }

// promptLabels is one prompt. It is open only once its user_prompt arrives;
// an activation can arrive before that.
type promptLabels struct {
	open   bool
	opened stamp
	// activations are the main agent's.
	activations []activation
}

// agentLabels is one subagent, which runs once for each time it is started or
// continued. A completion ends a run, and can arrive after events of the next
// one, so every sighting is kept, until its session is evicted, and the runs
// are told apart on reading. Its activations are its own, whichever prompt they
// name: an agent that outlives its prompt reports the newer one.
type agentLabels struct {
	// sightings and completions are sorted and hold no duplicates.
	sightings   []sighting
	completions []time.Time
	activations []activation
}

type activation struct {
	stamp
	// skill is empty for a skill of unknown name, which reads as no skill.
	skill string
}

// sighting is a moment an agent was at work, which for a request is when it
// began.
type sighting struct {
	stamp
	// promptID is the prompt the event names, which can be one that arrived
	// while the request ran.
	promptID string
	// parentID is the subagent that started the agent, empty for the main agent.
	parentID string
}

// compare orders sightings by stamp. Of two with an equal stamp, one that names
// a parent comes first, and no two that differ are equal, so the order they
// arrive in never decides which starts a run.
func (s sighting) compare(o sighting) int {
	return cmp.Or(s.stamp.compare(o.stamp), cmp.Compare(o.parentID, s.parentID), cmp.Compare(s.promptID, o.promptID))
}

// insert returns the sorted slice s with v in its place, or s when it holds v.
func insert[T any](s []T, v T, compare func(T, T) int) []T {
	i, found := slices.BinarySearchFunc(s, v, compare)
	if found {
		return s
	}
	return slices.Insert(s, i, v)
}

type toolCall struct {
	sighting
	// agentID is the subagent that made the call, empty for the main agent.
	agentID string
}

func newLabels() *labels {
	return &labels{sessions: map[string]*sessionLabels{}}
}

// session returns the memory of id, creating it, and marks it seen at now. The
// caller holds mu.
func (l *labels) session(id string, now time.Time) *sessionLabels {
	s := l.sessions[id]
	if s == nil {
		s = &sessionLabels{
			prompts:  map[string]*promptLabels{},
			agents:   map[string]*agentLabels{},
			tools:    map[string]toolCall{},
			reported: map[string]string{},
		}
		l.sessions[id] = s
	}
	s.lastSeen = now
	return s
}

// record remembers observations received at now, in any order and any number of
// times. An observation of any kind, api_request included, that has an agent id
// and a prompt id is a sighting of that agent, except a subagent_completed,
// which ends its run. Every skill_activated has a prompt id.
func (l *labels) record(observations []observation, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range observations {
		s := l.session(o.sessionID, now)
		seen := sighting{stamp: stamp{o.timestamp, o.sequence}, promptID: o.promptID, parentID: o.parentAgentID}
		if o.agentID != "" && o.promptID != "" {
			a := s.agents[o.agentID]
			if a == nil {
				a = &agentLabels{}
				s.agents[o.agentID] = a
			}
			if o.kind == subagentCompletedEvent {
				a.completions = insert(a.completions, o.timestamp, time.Time.Compare)
			} else {
				a.sightings = insert(a.sightings, seen, sighting.compare)
			}
		}
		switch o.kind {
		case userPromptEvent:
			p := s.prompt(o.promptID)
			if !p.open || seen.before(p.opened) {
				p.open, p.opened = true, seen.stamp
			}
		case skillActivatedEvent:
			a := activation{stamp: seen.stamp, skill: o.skill}
			if o.agentID != "" {
				agent := s.agents[o.agentID]
				agent.activations = append(agent.activations, a)
				continue
			}
			p := s.prompt(o.promptID)
			p.activations = append(p.activations, a)
		case toolDecisionEvent, toolResultEvent:
			if o.toolUseID == "" {
				continue
			}
			call, ok := s.tools[o.toolUseID]
			if !ok || seen.before(call.stamp) {
				call.sighting = seen
			}
			if o.agentID != "" {
				call.agentID = o.agentID
			}
			s.tools[o.toolUseID] = call
		}
	}
}

func (s *sessionLabels) prompt(id string) *promptLabels {
	p := s.prompts[id]
	if p == nil {
		p = &promptLabels{}
		s.prompts[id] = p
	}
	return p
}

// reportPrompt remembers that promptID is a wake-up for the work toolUseID
// started, or no wake-up when toolUseID is empty. The first report of a prompt is
// final: work that finishes while a prompt runs is reported under that prompt's
// id, and did not start it.
func (l *labels) reportPrompt(sessionID, promptID, toolUseID string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.session(sessionID, now)
	if _, ok := s.reported[promptID]; !ok {
		s.reported[promptID] = toolUseID
	}
}

// work is something a session did: what an agent, or the main agent when
// agentID is empty, did in a prompt at a time.
type work struct {
	promptID string
	agentID  string
	at       time.Time
}

// origin follows w back, step by step, to what started it. It returns the
// prompt where that ends and the skill of the first activation met on the way,
// "" when there is none or its name is unknown.
func (l *labels) origin(sessionID string, w work) (promptID, skill string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sessions[sessionID]
	if s == nil {
		return w.promptID, ""
	}
	type place struct{ promptID, agentID string }
	// A posted event can name any parent and any call, so the way back can be a
	// cycle. It ends before the first place it would visit twice.
	visited := map[place]bool{}
	decided := false
	for {
		visited[place{w.promptID, w.agentID}] = true
		if !decided {
			skill, decided = latestSkill(s.activations(w), w.at)
		}
		from, ok := s.startedBy(w)
		if !ok || visited[place{from.promptID, from.agentID}] {
			return w.promptID, skill
		}
		w = from
	}
}

// ended returns how many runs of the agent had ended before at. An event stamped
// as its completion is part of the run that ended.
func (a *agentLabels) ended(at time.Time) int {
	n, _ := slices.BinarySearchFunc(a.completions, at, time.Time.Compare)
	return n
}

// sameRun reports whether at is no earlier than from and in the same run of the
// agent.
func (a *agentLabels) sameRun(from, at time.Time) bool {
	return !from.After(at) && a.ended(from) == a.ended(at)
}

// start returns the earliest sighting of the run the agent was in at the time,
// and false when it was not seen at work in one by then.
func (a *agentLabels) start(at time.Time) (first sighting, ok bool) {
	i := 0
	if n := a.ended(at); n > 0 {
		// The run begins after the completion, so a nanosecond later at the earliest.
		i, _ = slices.BinarySearchFunc(a.sightings, a.completions[n-1].Add(1), func(seen sighting, from time.Time) int {
			return seen.at.Compare(from)
		})
	}
	if i == len(a.sightings) || a.sightings[i].at.After(at) {
		return sighting{}, false
	}
	return a.sightings[i], true
}

// activations returns those of the agent that did w, in the run w is part of.
// The main agent's are those of w's prompt.
func (s *sessionLabels) activations(w work) []activation {
	if w.agentID == "" {
		if p := s.prompts[w.promptID]; p != nil {
			return p.activations
		}
		return nil
	}
	var run []activation
	if a := s.agents[w.agentID]; a != nil {
		for _, act := range a.activations {
			if a.sameRun(act.at, w.at) {
				run = append(run, act)
			}
		}
	}
	return run
}

// startedBy returns the work that started w, and false when nothing known did.
// A run of a subagent was started by its parent when the run's first request
// began, in the prompt open then, and a wake-up by the call that started the
// background work. The prompt a subagent's events name counts only when no
// prompt is known to have been open. An agent not seen at work by the time of w
// counts as the main agent: a parent that had completed did not start w.
func (s *sessionLabels) startedBy(w work) (work, bool) {
	if w.agentID != "" {
		if a := s.agents[w.agentID]; a != nil {
			if start, ok := a.start(w.at); ok {
				promptID, ok := s.promptAt(start.at)
				if !ok {
					promptID = start.promptID
				}
				return work{promptID: promptID, agentID: start.parentID, at: start.at}, true
			}
		}
		return work{promptID: w.promptID, at: w.at}, true
	}
	call, ok := s.tools[s.reported[w.promptID]]
	// A call made in the prompt itself did not start it.
	if !ok || call.promptID == w.promptID {
		return work{}, false
	}
	return work{promptID: call.promptID, agentID: call.agentID, at: call.at}, true
}

// latestSkill returns the skill of the latest activation at or before at, and
// false when there is none.
func latestSkill(activations []activation, at time.Time) (skill string, ok bool) {
	var latest stamp
	for _, a := range activations {
		if !a.at.After(at) && (!ok || latest.before(a.stamp)) {
			skill, latest, ok = a.skill, a.stamp, true
		}
	}
	return skill, ok
}

// promptAt returns the latest prompt of the session opened at or before at.
func (l *labels) promptAt(sessionID string, at time.Time) (promptID string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sessions[sessionID]
	if s == nil {
		return "", false
	}
	return s.promptAt(at)
}

func (s *sessionLabels) promptAt(at time.Time) (promptID string, ok bool) {
	var latest stamp
	for id, p := range s.prompts {
		if p.open && !p.opened.at.After(at) && (!ok || latest.before(p.opened)) {
			promptID, latest, ok = id, p.opened, true
		}
	}
	return promptID, ok
}

// evict drops every session last seen usagestate.SessionIdle or more before now.
func (l *labels) evict(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, s := range l.sessions {
		if now.Sub(s.lastSeen) >= usagestate.SessionIdle {
			delete(l.sessions, id)
		}
	}
}
