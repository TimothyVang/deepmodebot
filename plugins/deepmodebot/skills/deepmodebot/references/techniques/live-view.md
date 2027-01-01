# live-view

**Use when:** the work has several steps and the person is at the computer: show the plan, pictures and proof on a page instead of a wall of text, or when they ask to see it.
Skip it for a short answer, a one-line fix, or a machine without a browser.

`dmb live-view` serves one page per project on `127.0.0.1`, behind a secret token in the address. It shows the plan, current activity, messages, diagrams, tables, screenshots, proof and questions the person can answer there.
Your plan, messages and files stay on this machine. Diagrams load the Mermaid script from a public CDN when first shown. Run every command from the project root, or pass `--root <folder>`.

1. **Open it.** `dmb live-view open` starts the page, or finds the running one, and prints its address. It stops by itself after 12 quiet hours. Add `--no-browser` on a remote machine.
   Done when the person has the address.
2. **Set the goal and plan.** `dmb live-view plan --goal "<one line>" "<step>" "<step>"`, or a JSON file of `{goal, steps: [{id, title, status}]}`. Steps without an id become `s1`, `s2` and so on. Then `dmb live-view status <id> active|done|blocked "<note>"`.
   Write outcomes ("Login works on mobile"), not actions ("edit auth.ts").
   Done when every status matches reality at each report point.
3. **Explain with pictures.** One idea each, with `--title`:
   - `visual mermaid <file|->` for flows, architecture and states.
   - `visual table <file|->` for comparisons and test results, as CSV or a JSON list of rows.
   - `visual image <file>` for real screenshots, `visual code <file>` for the output that matters, `visual markdown <file|->` for a short note.
4. **Talk while you work.** `dmb live-view say "<text>"` for decisions and findings. `step start "<name>"` and `step finish "<name>"` bracket long work.
   The normal reply still carries the full report.
5. **Ask only real choices.** `dmb live-view ask "<question>" --choices "A|B" --timeout 900` waits and prints `{"status":"resolved","payload":{"answer":"A"}}`, or `{"status":"cancelled"}` when skipped or out of time.
   When cancelled, take the smallest reversible option and say so.
6. **Prove it.** `dmb live-view proof "<claim>" --evidence <screenshot|log> --cmd "<command>"` for each claim in the final report. Evidence is the real artifact, never a summary you wrote.
7. **Finish.** `dmb live-view done "<one-line summary>"`. Leave the page up while the person reads it, then `dmb live-view stop`.

The page speaks AG-UI 1.0 at `POST /agui`, so any AG-UI client can read it.

**Done when** the person has seen the plan, every question has an answer or a logged decision, and every claim has proof.
