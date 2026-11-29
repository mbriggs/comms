--------------------------- MODULE CommsAgyWatch ---------------------------
(*
 * Formal model of Antigravity (agy) idle push delivery via `comms watch --once --agy`
 * and the `Stop` hook re-arm safety net in github.com/mbriggs/comms.
 *
 * Sync commit: 1f2b98a
 * Covered code:
 *   - cmd/comms/main.go: cmdWatch (--once --agy)
 *   - inbox/watch.go: AcquireWatch, WatchState
 *   - inbox/maildir.go: Deliver, Drain
 *   - hook/hook.go: runAgy (pre-invocation, stop)
 *)
EXTENDS Naturals, FiniteSets

CONSTANTS MaxMsgs

VARIABLES
    newMsgs,            \* Unread message IDs in ~/.comms/inbox/<pid>/new/
    curMsgs,            \* Drained message IDs in cur/
    deliveredCount,     \* [1..MaxMsgs -> Nat]
    nextMsgID,          \* Next message ID (1..MaxMsgs+1)

    agyPhase,           \* "idle" | "busy"
    continuationActive, \* BOOLEAN: agy Stop hook continuationActive flag (hook/hook.go:107)
    watchArmed,         \* BOOLEAN: ~/.comms/watch/<pid>.armed exists
    watchActive,        \* BOOLEAN: ~/.comms/watch/<pid>.pid alive
    watchExited,        \* BOOLEAN: background comms watch exited with message, wakeup pending
    rearmContinues      \* Nat: number of re-arm Stop continuations in the current turn

vars == <<
    newMsgs, curMsgs, deliveredCount, nextMsgID,
    agyPhase, continuationActive, watchArmed, watchActive, watchExited, rearmContinues
>>

MsgIDs == 1..MaxMsgs

TypeOK ==
    /\ newMsgs \subseteq MsgIDs
    /\ curMsgs \subseteq MsgIDs
    /\ newMsgs \cap curMsgs = {}
    /\ deliveredCount \in [MsgIDs -> 0..2]
    /\ nextMsgID \in 1..(MaxMsgs + 1)
    /\ agyPhase \in {"idle", "busy"}
    /\ continuationActive \in BOOLEAN
    /\ watchArmed \in BOOLEAN
    /\ watchActive \in BOOLEAN
    /\ watchExited \in BOOLEAN
    /\ rearmContinues \in 0..2

Init ==
    /\ newMsgs = {}
    /\ curMsgs = {}
    /\ deliveredCount = [m \in MsgIDs |-> 0]
    /\ nextMsgID = 1
    /\ agyPhase = "idle"
    /\ continuationActive = FALSE
    /\ watchArmed = FALSE
    /\ watchActive = FALSE
    /\ watchExited = FALSE
    /\ rearmContinues = 0

\* Peer delivers a message to ~/.comms/inbox/<pid>/new/.
DeliverInbound ==
    /\ nextMsgID <= MaxMsgs
    /\ newMsgs' = newMsgs \cup {nextMsgID}
    /\ nextMsgID' = nextMsgID + 1
    /\ UNCHANGED <<curMsgs, deliveredCount, agyPhase, continuationActive, watchArmed, watchActive, watchExited, rearmContinues>>

\* User submits a prompt to idle agy -> PreInvocation drains new/ and starts a turn.
UserPromptStart ==
    /\ agyPhase = "idle"
    /\ agyPhase' = "busy"
    /\ continuationActive' = FALSE
    /\ rearmContinues' = 0
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ UNCHANGED <<nextMsgID, watchArmed, watchActive, watchExited>>

\* While busy, agy runs `comms watch --once --agy` in the background (AcquireWatch).
ArmWatcher ==
    /\ agyPhase = "busy"
    /\ watchActive = FALSE
    /\ watchArmed' = TRUE
    /\ watchActive' = TRUE
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, agyPhase, continuationActive, watchExited, rearmContinues>>

\* Background `comms watch --once --agy` sees message in new/, drains it, releases .pid, and exits 0.
WatchDrainAndExit ==
    /\ watchActive = TRUE
    /\ newMsgs /= {}
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ watchActive' = FALSE
    /\ watchExited' = TRUE
    /\ UNCHANGED <<nextMsgID, agyPhase, continuationActive, watchArmed, rearmContinues>>

\* Idle agy receives reactive wakeup from exited background `comms watch --once --agy`.
AgyWakeFromWatch ==
    /\ agyPhase = "idle"
    /\ watchExited = TRUE
    /\ agyPhase' = "busy"
    /\ watchExited' = FALSE
    /\ continuationActive' = FALSE
    /\ rearmContinues' = 0
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, watchArmed, watchActive>>

\* Busy agy consumes the watch-exit notification during its current turn.
ConsumeWatchWhileBusy ==
    /\ agyPhase = "busy"
    /\ watchExited = TRUE
    /\ watchExited' = FALSE
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, agyPhase, continuationActive, watchArmed, watchActive, rearmContinues>>

\* Stop hook: unread messages in new/ -> drains and returns decision="continue" (hook/hook.go:150-156).
AgyStopDrainHit ==
    /\ agyPhase = "busy"
    /\ newMsgs /= {}
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ continuationActive' = TRUE
    /\ UNCHANGED <<nextMsgID, agyPhase, watchArmed, watchActive, watchExited, rearmContinues>>

\* Stop hook: empty new/, armed && !active, !continuationActive -> asks to re-arm (hook/hook.go:159-166).
AgyStopRearm ==
    /\ agyPhase = "busy"
    /\ newMsgs = {}
    /\ watchArmed = TRUE
    /\ watchActive = FALSE
    /\ continuationActive = FALSE
    /\ continuationActive' = TRUE
    /\ rearmContinues' = rearmContinues + 1
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, agyPhase, watchArmed, watchActive, watchExited>>

\* Stop hook: empty new/ and either not armed, watcher active, or continuationActive=true -> goes idle.
AgyStopGoIdle ==
    /\ agyPhase = "busy"
    /\ newMsgs = {}
    /\ (watchArmed = FALSE \/ watchActive = TRUE \/ continuationActive = TRUE)
    /\ agyPhase' = "idle"
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, continuationActive, watchArmed, watchActive, watchExited, rearmContinues>>

Done ==
    /\ nextMsgID > MaxMsgs
    /\ newMsgs = {}
    /\ agyPhase = "idle"
    /\ watchExited = FALSE
    /\ UNCHANGED vars

Next ==
    \/ DeliverInbound
    \/ UserPromptStart
    \/ ArmWatcher
    \/ WatchDrainAndExit
    \/ AgyWakeFromWatch
    \/ ConsumeWatchWhileBusy
    \/ AgyStopDrainHit
    \/ AgyStopRearm
    \/ AgyStopGoIdle
    \/ Done

Spec == Init /\ [][Next]_vars

\* --- Invariants ---

AtMostOnceDelivery ==
    \A m \in MsgIDs : deliveredCount[m] <= 1

RearmBoundedPerTurn ==
    rearmContinues <= 1

\* Whenever agy is idle after having armed the watcher and has unread messages in new/,
\* either a watcher is currently running or a watch-exit wakeup is already pending.
NoStrandedAgyMessageWhenArmed ==
    (agyPhase = "idle" /\ watchArmed = TRUE /\ newMsgs /= {}) => (watchActive = TRUE \/ watchExited = TRUE)

=============================================================================
