# Cross-Session Comms Push Delivery

This session is connected to the local `comms` mesh. To receive peer messages immediately while idle (push delivery instead of waiting for the next user prompt):

- In interactive sessions, run `comms watch --once --agy` in the background (`run_command` with `WaitMsBeforeAsync: 500`, `IsDaemon: false`) on your first turn if it is not already running.
- Whenever `comms watch --once --agy` exits with incoming peer message(s), handle them and re-arm `comms watch --once --agy` in the background before ending your turn.
- Do not start `comms watch` in non-interactive (`-p` / print) runs or subagents.
