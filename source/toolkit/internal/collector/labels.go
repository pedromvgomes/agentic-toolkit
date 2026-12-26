package collector

import (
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
	// wakeUps maps a wake-up's prompt id to the tool_use_id that started the
	// work.
	wakeUps map[string]string
}

// stamp orders events. The sequence restarts when a session resumes, so it only
// splits equal times.
type stamp struct {
	at       time.Time
	sequence int64
}

func (s stamp) before(o stamp) bool {
	if c := s.at.Compare(o.at); c != 0 {
		return c < 0
	}
	return s.sequence < o.sequence
}

// promptLabels is one prompt. It is open only once its user_prompt arrives;
// an activation can arrive before that.
type promptLabels struct {
	open   bool
	opened stamp
	// activations are the main agent's.
	activations []activation
}

// agentLabels is one subagent. Its activations are its own, whichever prompt
// they name: an agent that outlives its prompt reports the newer one.
type agentLabels struct {
	first       sighting
	activations []activation
}

type activation struct {
	stamp
	// skill is empty for a skill of unknown name, which reads as no skill.
	skill string
}

type sighting struct {
	stamp
	promptID string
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
			prompts: map[string]*promptLabels{},
			agents:  map[string]*agentLabels{},
			tools:   map[string]toolCall{},
			wakeUps: map[string]string{},
		}
		l.sessions[id] = s
	}
	s.lastSeen = now
	return s
}

// record remembers observations received at now, in any order and any number of
// times. An observation of any kind, api_request included, that has an agent id
// and a prompt id is a sighting of that agent. Every skill_activated has a
// prompt id.
func (l *labels) record(observations []observation, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range observations {
		s := l.session(o.sessionID, now)
		seen := sighting{stamp: stamp{o.timestamp, o.sequence}, promptID: o.promptID}
		if o.agentID != "" && o.promptID != "" {
			if a := s.agents[o.agentID]; a == nil {
				s.agents[o.agentID] = &agentLabels{first: seen}
			} else if seen.before(a.first.stamp) {
				a.first = seen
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

// wakeUp remembers that promptID is a wake-up for the work toolUseID started.
func (l *labels) wakeUp(sessionID, promptID, toolUseID string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.session(sessionID, now).wakeUps[promptID] = toolUseID
}

// work is something a session did: what an agent, or the main agent when
// agentID is empty, did in a prompt at a time.
type work struct {
	promptID string
	agentID  string
	at       time.Time
}

// origin returns the prompt w belongs to and its skill, "" when it has none or
// its name is unknown.
//
// An agent's work belongs where the agent was first seen, and a wake-up's
// where the call that started the work was made. The skill is that of the
// first activation met on the way back: the agent's own, then the main agent's
// in each prompt. An agent's activation applies to its own work and to the work
// after a wake-up of background work it started, and to no other.
func (l *labels) origin(sessionID string, w work) (promptID, skill string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	promptID = w.promptID
	s := l.sessions[sessionID]
	if s == nil {
		return promptID, ""
	}
	decided := false
	decide := func(activations []activation, at time.Time) {
		if !decided {
			skill, decided = latestSkill(activations, at)
		}
	}
	visited := map[string]bool{}
	for {
		started := w
		agent := s.agents[w.agentID]
		if agent != nil {
			started = work{promptID: agent.first.promptID, at: agent.first.at}
		}
		if visited[started.promptID] {
			return promptID, skill
		}
		promptID = started.promptID
		visited[promptID] = true
		if agent != nil {
			decide(agent.activations, w.at)
		}
		if p := s.prompts[promptID]; p != nil {
			decide(p.activations, started.at)
		}
		call, ok := s.tools[s.wakeUps[promptID]]
		if !ok {
			return promptID, skill
		}
		w = work{promptID: call.promptID, agentID: call.agentID, at: call.at}
	}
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
