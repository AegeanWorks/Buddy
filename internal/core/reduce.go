package core

import "buddy/internal/config"

const journalRefCap = 3

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func Reduce(cfg config.Config, st State, evs []Event) (State, []Event, []EffectRequested) {
	s := st.Clone()
	var emitted []Event
	var effects []EffectRequested

	for _, ev := range evs {
		switch e := ev.(type) {
		case Genesis:
			if s.OrganismID == "" {
				s.OrganismID = e.OrganismID
			}
			if s.SoftIdentity == "" {
				s.SoftIdentity = e.SoftIdentity
			}

		case Tick:
			s.TickCount++
			s.IdleTicks++
			dt := e.Dt
			if dt < 0 {
				dt = 0
			}
			if dt > cfg.DtCapNs {
				dt = cfg.DtCapNs
			}
			dtSec := float64(dt) / 1e9

			switch s.Mode {
			case ModeAwake:
				s.Energy.Deficit = clamp01(s.Energy.Deficit + cfg.EnergyRate*dtSec*cfg.TimeScale)
				s.Curiosity.Deficit = clamp01(s.Curiosity.Deficit + cfg.CuriosityRate*dtSec*cfg.TimeScale)
				if s.Energy.Deficit > cfg.EnergySleepAt {
					s.Mode = ModeAsleep
				}
			case ModeAsleep:
				s.Energy.Deficit = clamp01(s.Energy.Deficit - cfg.AsleepRestorePerSec*dtSec*cfg.TimeScale)
				if s.Energy.Deficit <= cfg.WakeThreshold {
					s.Mode = ModeAwake
					emitted = append(emitted, Wake{Cause: CauseScheduled})
				}
			}

		case Perceived:
			if e.IsNovel {
				s.LastNoticed = e.Hash
				if _, ok := s.Seen[e.Hash]; !ok {
					s.SeenOrder = append(s.SeenOrder, e.Hash)
					if len(s.SeenOrder) > cfg.SeenLRUCap {
						drop := s.SeenOrder[0]
						s.SeenOrder = s.SeenOrder[1:]
						delete(s.Seen, drop)
					}
				}
				s.Seen[e.Hash] = s.TickCount
			}

		case NovelIgnored:
			s.NovelIgnoredCount++

		case EffectPlanned:
			s.Planned++

		case EffectDone:
			if e.OK {
				s.JournalRefs = append(s.JournalRefs, Ref{Hash: e.Hash, Seq: s.TickCount})
				if len(s.JournalRefs) > journalRefCap {
					s.JournalRefs = s.JournalRefs[len(s.JournalRefs)-journalRefCap:]
				}
				s.IdleTicks = 0
				s.Curiosity.Deficit = clamp01(s.Curiosity.Deficit - 0.3)
			}

		case Wake:
			if s.Mode == ModeAsleep {
				s.Mode = ModeAwake
			}

		case Resume:
			if s.Mode == ModeHalt {
				s.Mode = ModeAwake
			}

		case Halted:
			s.Mode = ModeHalt

		case Briefing:
			s.Briefings++

		case ResumeNote:
			s.ResumeNotes++

		case Dead:
			s.Mode = ModeHalt
			s.Dead = true

		case ClockJump:
			s.ClockJumpCount++
		}
	}
	return s, emitted, effects
}
