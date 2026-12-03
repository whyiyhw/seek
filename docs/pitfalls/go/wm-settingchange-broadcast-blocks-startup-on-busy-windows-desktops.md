### WM_SETTINGCHANGE broadcast blocks startup on busy Windows desktops
- **Saw**: first-run seek -install / PATH nudge took 1-5 seconds on a machine with many open windows — SendMessageTimeoutW returns only after every top-level window processes (or times out on) WM_SETTINGCHANGE.
- **Why**: HWND_BROADCAST sends sequentially to every top-level window; browsers with hundreds of tabs, Electron and Office apps each take a slice, summing to seconds; SMTO_ABORTIFHUNG skips only hung windows — responsive ones still pay the full send.
- **Fix**: split the PATH operation into EnsureInPATH (registry write only, no broadcast — startup nudge) and EnsureInPATHWithBroadcast (registry + broadcast — explicit seek -install); the nudge writes in microseconds and tells the user to restart their terminal.
- **Lesson**: SendMessageTimeoutW(HWND_BROADCAST, WM_SETTINGCHANGE) is not free — keep it out of startup; registry writes take effect on next login anyway — a UX nicety, not a correctness requirement.
- **Refs**: internal/pathop/pathop_windows.go, MSDN WM_SETTINGCHANGE (https://learn.microsoft.com/en-us/windows/win32/sysinfo/wm-settingchange)
