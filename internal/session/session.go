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
