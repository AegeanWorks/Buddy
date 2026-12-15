# LAB — tuning log

Pre-registered liveness bands (see plan §6b): journal actions/hour 10–60; ≥3 distinct
action types; no action >85%; action entropy ≥0.8 bits; dead & metronome arms must fail.

## Run 1 — initial constants (scale 10, idle 90–150s)

- live: entropy 1.41, distinct 3, max 0.46, **69.1/h** → FAIL (rate above 60)
- dead: FAIL ✓  ·  metronome: FAIL ✓

Cause: self-journal cadence too frequent. Fix = raise idle window (never loosen the band).

## Run 2 — idle window 150–220s (adopted)

- live: entropy 1.42, distinct 3, max 0.54, **52.9/h** → PASS
- dead: FAIL ✓ (no meaningful actions)
- metronome: FAIL ✓ (1 action, 180/h)

Three-arm falsifiability: live alive, dead & metronome rejected. Constants accepted.

Note: sleep is counted as the *transition* into sleep (not every asleep tick); counting
asleep ticks as "sleep actions" inflated the rate 10× and was a metric bug, not a design one.

## Run 3 — dogfood (2500 ticks, stimuli injected, 2ms cadence)

Surfaced a **cadence bug**: idle/lived timing assumed 0.5s per tick, so at a 2ms
interval the organism reported "20m50s lived" for 5 real seconds and self-journalled on
a fake clock. Fix: accumulate `IdleSeconds`/`LivedSeconds` from `dt` (the real) instead
of `tickCount × 0.5`. Regression test `TestIdleIsCadenceIndependent` proves 2400×1ms and
24×100ms produce identical elapsed time. The liveness bands are unchanged; time is now
truthful regardless of cadence.
