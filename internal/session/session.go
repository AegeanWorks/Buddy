package session

import (
	"buddy/internal/config"
	"buddy/internal/core"
)

type Session struct {
	Cfg config.Config
	St  core.State
}

func New(cfg config.Config, st core.State) *Session {
	return &Session{Cfg: cfg, St: st}
}

func (s *Session) Advance(evs []core.Event) (core.State, []core.Event, []core.EffectRequested) {
	st, emitted, effects := core.Reduce(s.Cfg, s.St, evs)
	s.St = st
	return st, emitted, effects
}

// Preview computes the state and emitted events that appending evs (followed by
// its emitted events, the exact order they are logged) would produce, WITHOUT
// mutating the session. The caller appends the group durably first and commits
// with Commit only on success, so a failed append never leaves live state ahead
// of the log. Current emitted events are terminal (folding them emits/requests
// nothing further), so this single second fold is sufficient.
func (s *Session) Preview(evs []core.Event) (next core.State, emitted []core.Event, effects []core.EffectRequested) {
	st1, emitted, effects := core.Reduce(s.Cfg, s.St, evs)
	if len(emitted) == 0 {
		return st1, nil, effects
	}
	st2, _, _ := core.Reduce(s.Cfg, st1, emitted)
	return st2, emitted, effects
}

// Commit replaces the live state with a state produced by Preview.
func (s *Session) Commit(st core.State) { s.St = st }
