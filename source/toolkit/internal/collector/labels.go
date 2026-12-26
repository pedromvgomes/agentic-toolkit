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
	// agents holds the first sighting of each agent_id, and tools that of each
	// tool_use_id.
	agents map[string]sighting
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
	open        bool
	opened      stamp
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
			agents:  map[string]sighting{},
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
// and a prompt id is a sighting of that agent.
func (l *labels) record(observations []observation, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range observations {
		s := l.session(o.sessionID, now)
		seen := sighting{stamp: stamp{o.timestamp, o.sequence}, promptID: o.promptID}
		if o.agentID != "" && o.promptID != "" {
			if first, ok := s.agents[o.agentID]; !ok || seen.before(first.stamp) {
				s.agents[o.agentID] = seen
			}
		}
		switch o.kind {
		case userPromptEvent:
			p := s.prompt(o.promptID)
			if !p.open || seen.before(p.opened) {
				p.open, p.opened = true, seen.stamp
			}
		case skillActivatedEvent:
			p := s.prompt(o.promptID)
			p.activations = append(p.activations, activation{stamp: seen.stamp, skill: o.skill})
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

// agentSeen returns the prompt and time agentID was first seen in.
func (l *labels) agentSeen(sessionID, agentID string) (promptID string, at time.Time, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sessions[sessionID]
	if s == nil {
		return "", time.Time{}, false
	}
	first, ok := s.agents[agentID]
	return first.promptID, first.at, ok
}

// resolve follows wake-ups from promptID to the prompt and time of the call
// that started the work, stopping at a prompt that is not a wake-up of a known
// call or at one already visited. A prompt that is not such a wake-up is
// returned with at.
func (l *labels) resolve(sessionID, promptID string, at time.Time) (string, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sessions[sessionID]
	if s == nil {
		return promptID, at
	}
	visited := map[string]bool{promptID: true}
	for {
		toolUseID, ok := s.wakeUps[promptID]
		if !ok {
			return promptID, at
		}
		call, ok := s.tools[toolUseID]
		if !ok {
			return promptID, at
		}
		// A subagent that outlives its prompt reports the newer one, so its
		// call belongs to the prompt it was first seen in.
		next := call.promptID
		if first, ok := s.agents[call.agentID]; ok {
			next = first.promptID
		}
		if visited[next] {
			return promptID, at
		}
		visited[next] = true
		promptID, at = next, call.at
	}
}

// skillAt returns the skill of the latest activation in promptID at or before
// at, and "" when there is none or its name is unknown.
func (l *labels) skillAt(sessionID, promptID string, at time.Time) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sessions[sessionID]
	if s == nil || s.prompts[promptID] == nil {
		return ""
	}
	var latest activation
	found := false
	for _, a := range s.prompts[promptID].activations {
		if !a.at.After(at) && (!found || latest.before(a.stamp)) {
			latest, found = a, true
		}
	}
	return latest.skill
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
