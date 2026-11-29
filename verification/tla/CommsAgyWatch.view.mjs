export const title = "comms agy watch --once --agy and Stop hook re-arm";

export const colors = {
  idle: "teal",
  active: "blue",
  waking: "purple",
};

export const state = (v) => {
  const unread = v.newMsgs.length > 0 ? "unread" : "empty";
  const watch = v.watchActive ? "watching" : (v.watchArmed ? "armed-stopped" : "unarmed");
  const cont = v.continuationActive ? ", cont" : "";
  const wake = v.watchExited ? ", wake-pending" : "";
  return `${v.agyPhase} (${watch}, ${unread}${cont}${wake})`;
};

export const group = (v) => {
  if (v.watchExited) return "waking";
  return v.agyPhase === "idle" ? "idle" : "active";
};

export const step = (action) => {
  switch (action) {
    case "DeliverInbound": return "peer message lands in new/";
    case "UserPromptStart": return "user prompt starts turn";
    case "ArmWatcher": return "agy arms comms watch --once --agy";
    case "WatchDrainAndExit": return "comms watch drains msg and exits";
    case "AgyWakeFromWatch": return "agy wakes from watch exit";
    case "ConsumeWatchWhileBusy": return "agy sees watch exit mid-turn";
    case "AgyStopDrainHit": return "Stop hook drains msg (continue)";
    case "AgyStopRearm": return "Stop hook asks to re-arm";
    case "AgyStopGoIdle": return "Stop hook finishes (idle)";
    case "Done": return "done";
    default: return action;
  }
};
