--------------------------- MODULE CommsDelivery ---------------------------
(*
 * Formal model of cross-session message delivery, Codex idle push wakeup,
 * and concurrent session-file updates in github.com/mbriggs/comms.
 *
 * Sync commit: 1f2b98a
 * Covered code:
 *   - inbox/maildir.go: Deliver, Drain
 *   - mcp/server.go: handleInboundUser, maybeNudgeIdleCodex, toolSetAgentName
 *   - hook/hook.go: runCodex (session-start, user-prompt-submit, stop)
 *)
EXTENDS Naturals, FiniteSets

CONSTANTS MaxMsgs

VARIABLES
    \* Maildir state (~/.comms/inbox/<pid>/)
    newMsgs,          \* Set of message IDs currently in new/ (inbox/maildir.go:Deliver)
    curMsgs,          \* Set of message IDs moved to cur/ (inbox/maildir.go:Drain)
    deliveredCount,   \* Function [1..MaxMsgs -> Nat]: how many times each msg was delivered to the agent
    nextMsgID,        \* Next message ID to send (1..MaxMsgs+1)

    \* Codex runtime state
    codexPhase,       \* "idle" | "busy" | "stopping_drained" | "stopping_idled"
    harnessSessionID, \* BOOLEAN: whether LocalSession.HarnessSessionID is recorded (hook/hook.go:190)

    \* On-disk ~/.claude/sessions/<pid>.json status (protocol/session.go:UpdateSession with flock)
    diskStatus,       \* "idle" | "busy"

    \* Pending inbound nudge from mcp/server.go:maybeNudgeIdleCodex (lines 252-307)
    nudgePending,     \* BOOLEAN: handleInboundUser delivered a msg and hasn't run maybeNudgeIdleCodex yet
    nudgeQueued       \* BOOLEAN: codex queue (or Rex pane fallback before first turn) was queued

vars == <<
    newMsgs, curMsgs, deliveredCount, nextMsgID,
    codexPhase, harnessSessionID, diskStatus,
    nudgePending, nudgeQueued
>>

MsgIDs == 1..MaxMsgs

TypeOK ==
    /\ newMsgs \subseteq MsgIDs
    /\ curMsgs \subseteq MsgIDs
    /\ newMsgs \cap curMsgs = {}
    /\ deliveredCount \in [MsgIDs -> 0..2]
    /\ nextMsgID \in 1..(MaxMsgs + 1)
    /\ codexPhase \in {"idle", "busy", "stopping_drained", "stopping_idled"}
    /\ harnessSessionID \in BOOLEAN
    /\ diskStatus \in {"idle", "busy"}
    /\ nudgePending \in BOOLEAN
    /\ nudgeQueued \in BOOLEAN

\* Initial state: fresh interactive Codex TUI in a Rex pane just launched comms mcp (mcp/server.go:124).
\* Status starts "idle"; SessionStart/UserPromptSubmit has not run yet (harnessSessionID = FALSE).
Init ==
    /\ newMsgs = {}
    /\ curMsgs = {}
    /\ deliveredCount = [m \in MsgIDs |-> 0]
    /\ nextMsgID = 1
    /\ codexPhase = "idle"
    /\ harnessSessionID = FALSE
    /\ diskStatus = "idle"
    /\ nudgePending = FALSE
    /\ nudgeQueued = FALSE

\* --- Peer inbound UDS delivery (mcp/server.go:handleInboundUser) ---

\* Step 1: UDS frame arrives, store.Deliver atomically renames tmp -> new (inbox/maildir.go:130).
DeliverInbound ==
    /\ nextMsgID <= MaxMsgs
    /\ newMsgs' = newMsgs \cup {nextMsgID}
    /\ nextMsgID' = nextMsgID + 1
    /\ nudgePending' = TRUE
    /\ UNCHANGED <<curMsgs, deliveredCount, codexPhase, harnessSessionID, diskStatus, nudgeQueued>>

\* Step 2: maybeNudgeIdleCodex reads diskStatus and LocalSession (mcp/server.go:252-307).
\* Fires codex queue when harnessSessionID = TRUE, or Rex pane nudge when harnessSessionID = FALSE (in Rex).
MaybeNudgeIdleCodex ==
    /\ nudgePending = TRUE
    /\ nudgePending' = FALSE
    /\ nudgeQueued' = IF diskStatus = "idle" THEN TRUE ELSE nudgeQueued
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, codexPhase, harnessSessionID, diskStatus>>

\* --- Codex turn lifecycle (hook/hook.go:runCodex) ---

\* User submits a prompt (or codex queue / Rex nudge wakes an idle Codex TUI).
\* Runs user-prompt-submit: sets HarnessSessionID, diskStatus="busy" (under flock), drains new/ -> cur/.
CodexStartTurn ==
    /\ codexPhase = "idle"
    /\ codexPhase' = "busy"
    /\ harnessSessionID' = TRUE
    /\ diskStatus' = "busy"
    /\ nudgeQueued' = FALSE
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ UNCHANGED <<nextMsgID, nudgePending>>

\* Agent explicitly calls check_inbox while busy (mcp/server.go:toolCheckInbox).
CheckInboxDrain ==
    /\ codexPhase = "busy"
    /\ newMsgs /= {}
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ UNCHANGED <<nextMsgID, codexPhase, harnessSessionID, diskStatus, nudgePending, nudgeQueued>>

\* Codex Stop hook step 1: first Drain.
\* If unread messages exist, blocks stop and stays busy.
CodexStopFirstDrainHit ==
    /\ codexPhase = "busy"
    /\ newMsgs /= {}
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ UNCHANGED <<nextMsgID, codexPhase, harnessSessionID, diskStatus, nudgePending, nudgeQueued>>

\* Codex Stop hook step 1: first Drain returns empty -> proceeds to updateSessionActivity("idle").
CodexStopFirstDrainEmpty ==
    /\ codexPhase = "busy"
    /\ newMsgs = {}
    /\ codexPhase' = "stopping_drained"
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, harnessSessionID, diskStatus, nudgePending, nudgeQueued>>

\* Codex Stop hook step 2: writes diskStatus = "idle" under flock (protocol.UpdateSession).
CodexStopWriteIdle ==
    /\ codexPhase = "stopping_drained"
    /\ diskStatus' = "idle"
    /\ codexPhase' = "stopping_idled"
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, harnessSessionID, nudgePending, nudgeQueued>>

\* Codex Stop hook step 3 (Dekker double-check):
\* Re-drains new/. If a message arrived before diskStatus="idle" hit disk, blocks stop and flips back to busy.
CodexStopDekkerHit ==
    /\ codexPhase = "stopping_idled"
    /\ newMsgs /= {}
    /\ curMsgs' = curMsgs \cup newMsgs
    /\ deliveredCount' = [m \in MsgIDs |-> IF m \in newMsgs THEN deliveredCount[m] + 1 ELSE deliveredCount[m]]
    /\ newMsgs' = {}
    /\ diskStatus' = "busy"
    /\ codexPhase' = "busy"
    /\ UNCHANGED <<nextMsgID, harnessSessionID, nudgePending, nudgeQueued>>

\* Codex Stop hook step 3: second Drain also empty -> returns {"continue": true}, Codex is now idle.
CodexStopDekkerEmpty ==
    /\ codexPhase = "stopping_idled"
    /\ newMsgs = {}
    /\ codexPhase' = "idle"
    /\ UNCHANGED <<newMsgs, curMsgs, deliveredCount, nextMsgID, harnessSessionID, diskStatus, nudgePending, nudgeQueued>>

\* --- Atomic flock-serialized RMW in mcp/server.go:toolSetAgentName (protocol.UpdateSession) ---

RenameAtomic ==
    /\ codexPhase \in {"busy", "stopping_drained", "stopping_idled"}
    /\ UNCHANGED vars

\* Terminal stutter so TLC does not report deadlock when all messages are delivered and idle.
Done ==
    /\ nextMsgID > MaxMsgs
    /\ newMsgs = {}
    /\ codexPhase = "idle"
    /\ nudgePending = FALSE
    /\ UNCHANGED vars

Next ==
    \/ DeliverInbound
    \/ MaybeNudgeIdleCodex
    \/ CodexStartTurn
    \/ CheckInboxDrain
    \/ CodexStopFirstDrainHit
    \/ CodexStopFirstDrainEmpty
    \/ CodexStopWriteIdle
    \/ CodexStopDekkerHit
    \/ CodexStopDekkerEmpty
    \/ RenameAtomic
    \/ Done

Spec == Init /\ [][Next]_vars

\* --- Invariants ---

\* Every message in 1..MaxMsgs is delivered to the agent at most once.
AtMostOnceDelivery ==
    \A m \in MsgIDs : deliveredCount[m] <= 1

\* Whenever Codex is idle (and no nudge check is still mid-flight) with unread messages in new/,
\* a wakeup nudge (codex queue or pre-first-turn Rex fallback) must be queued.
NoStrandedCodexMessage ==
    (codexPhase = "idle" /\ nudgePending = FALSE /\ newMsgs /= {}) => nudgeQueued = TRUE

\* Whenever Codex is idle, on-disk status must be "idle".
DiskStatusMatchesIdle ==
    codexPhase = "idle" => diskStatus = "idle"

=============================================================================
