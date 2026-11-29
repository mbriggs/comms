export const title = "comms Codex delivery, idle push, and session-status RMW";

export const colors = {
  idle: "teal",
  active: "blue",
  stopping: "yellow",
  nudged: "purple",
};

export const state = (v) => {
  const unread = v.newMsgs.length > 0 ? "unread" : "empty";
  const disk = v.diskStatus === "idle" ? "disk=idle" : "disk=busy";
  const sid = v.harnessSessionID ? "sid" : "no-sid";
  const nudge = v.nudgeQueued ? ", nudged" : (v.nudgePending ? ", checking-nudge" : "");
  return `${v.codexPhase} (${sid}, ${disk}, ${unread}${nudge})`;
};

export const group = (v) => {
  if (v.nudgeQueued) return "nudged";
  if (v.codexPhase === "idle") return "idle";
  if (v.codexPhase === "busy") return "active";
  return "stopping";
};

export const step = (action) => {
  switch (action) {
    case "DeliverInbound": return "peer message lands in new/";
    case "MaybeNudgeIdleCodex": return "mcp checks idle for codex queue";
    case "CodexStartTurn": return "Codex starts turn (UserPromptSubmit)";
    case "CheckInboxDrain": return "Codex calls check_inbox";
    case "CodexStopFirstDrainHit": return "Stop hook drains unread msg";
    case "CodexStopFirstDrainEmpty": return "Stop hook sees empty new/";
    case "CodexStopWriteIdle": return "Stop hook writes status=idle";
    case "CodexStopDekkerHit": return "Stop Dekker check catches msg";
    case "CodexStopDekkerEmpty": return "Stop hook finishes (idle)";
    case "RenameAtomic": return "set_agent_name updates <pid>.json (flock)";
    case "Done": return "done";
    default: return action;
  }
};
