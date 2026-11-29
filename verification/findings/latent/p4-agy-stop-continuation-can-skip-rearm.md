# `agy` `Stop` hook `continuationActive` bound can let an armed session go idle unwatched

- **Verdict**: `latent`
- **Priority**: `p4`
- **Confidence**: `medium` (found by TLC in `verification/tla/CommsAgyWatch.tla`; requires either the model ignoring the re-arm instruction or a message-drain `Stop` continuation setting `continuationActive=true` on the same turn)
- **Rule broken**: `NoStrandedAgyMessageWhenArmed` — whenever `agy` is idle after having armed `comms watch --once --agy` and `new/` is non-empty, either a watcher is active or a watch-exit wakeup is pending.

## Shortest counterexample (8 steps)

1. `agy` starts a turn and arms `comms watch --once --agy`.
2. A peer message lands in `new/`; `comms watch` drains it and exits (clearing `.pid`, leaving `.armed`).
3. `agy` tries to stop without re-arming; `Stop` hook asks it to re-arm and sets `continuationActive = true`.
4. `agy` consumes the watch-exit notice without re-arming and stops again; `Stop` sees `continuationActive == true` (`hook/hook.go:159`) and lets `agy` go idle.
5. A second message lands in `new/` while `agy` is idle with no active watcher.

## Harm and context

Gating re-arm on `!p.ContinuationActive` is an intentional termination bound (`RearmBoundedPerTurn` holds: at most 1 re-arm continuation per turn) so a model that refuses or lacks permission to run `comms watch` cannot be trapped in an infinite `Stop` loop. In practice, both `rules/AGENTS.md` and `comms watch`'s own exit output instruct `agy` to re-arm before stopping (verified live in `scripts/e2e_push_test.sh`), so the `Stop` hook is only a secondary safety net.
