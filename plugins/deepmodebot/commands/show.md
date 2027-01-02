---
description: "Open a live page that shows the plan, progress, diagrams, screenshots and proof, and lets you answer questions in the browser"
argument-hint: "[what to show or explain] | stop"
---

Show me $ARGUMENTS on the live page, following `references/techniques/live-view.md` in `skill://deepmodebot`.

- With `stop`: run `dmb live-view stop` from the project root and tell me it stopped.
- Otherwise run `dmb live-view open` from the project root and give me the address, then:
  1. Set the goal and plan for what I asked, or for the current task when I named nothing.
  2. Explain it with `visual` and short `say` messages.
  3. Use `ask` only for real choices. Decide everything else and say what you chose.
  4. Back every "works" or "fixed" claim with `proof`, then run `done`.

Keep the full report in your reply too. Leave the page running until I say `stop` or the session ends.

Arguments: $ARGUMENTS
