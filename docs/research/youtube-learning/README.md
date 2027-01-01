# YouTube engineering research

Original, cited synthesis for [TimothyVang/deepmodebot](https://github.com/TimothyVang/deepmodebot), not a separate `deepflow` repository. Use these notes for recommendation provenance and source limits, not executable tutorial instructions or proof of production readiness.

## Collections

| Collection | Status | Coverage / reading |
| --- | --- | --- |
| Jan Marshal | Focused collection complete, 2026-11-12 | 161 public catalog entries; 3 transcripts. [Lessons, source caveats and local archive](prior-sources.md#coverage-and-evidence). |
| A Life Engineered | Focused collection complete, 2026-11-12 | 304 public catalog entries; 3 transcripts plus companion guide. [Synthesis](prior-sources.md#adopted-bounded-operations-and-informed-review). |
| Jimmy Denero | Focused collection complete, 2026-11-12 | 2 public catalog entries; both transcripts; 13 local-only PNG frames. [Synthesis](prior-sources.md#adopted-scoped-orchestration-and-domain-learning). |
| [Joel Hooks](https://www.youtube.com/@joelhooks), including [requested video](https://youtu.be/zOiFHo2KVgc) | Focused collection complete; host capture timestamps 2026-11-14 UTC | 38 public videos; no shorts/streams tabs; 3 transcripts, 1,322 segments. [Synthesis and coverage](joel-hooks.md). |
| [Stanford Online](https://www.youtube.com/@stanfordonline), including [CS329Z lecture 5](https://www.youtube.com/watch?v=q0Q-Hy8TTps) | CS/AI-focused collection | 3,139 listed channel items; 1,668 title-filtered CS/AI candidates; 4 transcripts, 2,368 speech segments; 22 local screenshots and 15 separate source image exports. [Sources and limits](stanford-online.md). |

The five collections total **3,644 catalog entries, 15 focused transcripts and 6,506 speech segments**. The rendered Stanford index covers title-filtered CS/AI candidates; full channel inventory stays in the raw archive. These counts do not imply every video or caption was read.
The task date is 2026-11-13; some host capture timestamps are 2026-11-14 UTC. See each collection's access limits and source discrepancies.

## Continued collections and recovery

- [Historical recovery](history-recovery.md) reconciles 58 prior targets, 49 stored text artifacts and nine unresolved caption paths. Reused and overlapping collections are not added to the five-source totals above.
- [The Next New Thing](https://www.youtube.com/watch?v=pnZh5PAF3VE) and [Github Awesome](https://www.youtube.com/watch?v=i5OYXeCUHwY) add 920 channel entries with full descriptions and two focused transcript reads, not 920 reviewed talks. The [reference library](../../../plugins/deepmodebot/skills/deepmodebot/assets/repo-references.json) contains 52 primary repository inspections.
- [Startup references](../../../plugins/deepmodebot/skills/deepmodebot/references/startup-ideas.md) include five research leads and the synthetic-data doctor-administration concept. The anonymous business anecdote is not revenue, clinical or demand validation.
- [Boundary / AI That Works (`pg9lbGDUZUs`)](boundary-code-quality.md) adds a fullscope single-video capture (426 segments across 17 chapters, 20 stills, 4 verified primary sources) driving deepmodebot's standalone polyglot `code_quality.py` engine and automatic check-as-you-go backpressure.
- [Outer-Loop 30-Agent Operations & Proof-Carrying Code (`6hxp0SpGxz8`)](outer-loop-30-agents-ops.md) adds a full single-video capture (525 segments across 8 chapters, 388 storyboard tiles scanned, 4 verified primary repos logged in `assets/repo-references.json` and `NOTICE.md`) driving `outer-loop-intake`, `automate-me`, the Trust Ladder / Two-Way vs One-Way Door sampling matrix, Bend 2 proof-carrying references, and polyglot `reward-guard:tautological-test` Rust enforcement.
- [10 GitHub Repos for Motion Graphics (`oqnK4XhnZYQ`)](motion-graphics-10-repos.md) adds a full single-video capture (58 segments across 14 chapters, 63 storyboard tiles scanned, 14 HD keyframes, 11 verified primary repos logged in `assets/repo-references.json` and `NOTICE.md`) driving the standalone `skill://motion-graphics` library skill, `dmb autoroute` routing, pre-write `STORYBOARD.md` hook enforcement, `dmb gate motion` / `dmb gate slop` determinism checks, and `self-grill` motion-graphics audit checks.

| Continued source | Distinct capture scope | Reading and durable result |
| --- | --- | --- |
| [AG-UI](https://github.com/ag-ui-protocol/ag-ui/tree/f77065ad109c40e60ecbdec9d8fa6fa09987c41e) | Pinned repository and primary specification review, not a running UI adapter | [Protocol facts](../../../plugins/deepmodebot/skills/agent-harnesses/references/protocols.md). |
| [Agent verification lecture](https://www.youtube.com/watch?v=O_zcc6Xl12g) and the speaker's professional appearances | 106 baseline IDs plus 187 extension/context IDs; 293 indexed uploads are not distinct talks | 16 complete exposed-text reviews plus two partial reviews in the extension. [Construction evidence](../../../plugins/deepmodebot/skills/agent-harnesses/references/build-evidence.md) separates public workflow code, reported production behavior and formal/UI testing. [Private rights-qualified learning archive](https://drive.google.com/drive/folders/1DP6qshCPcW1ZH4UgEGk_q5M8tihHMeuI), independently downloaded with all 42 indexed members verified. |
| Grok Bot discovery continuation | 573 observed exact-search cards; 352 examined delta records include 349 new-to-original records and three exact reuses from the lecture set | 336 supplied-caption-text reviews, 16 native-caption gaps; no all-YouTube or full-audio claim. [Private rights-qualified learning delta](https://drive.google.com/drive/folders/1q7m7Sozu9FbkSVkuuSrRHXfVu5oT0cJg), independently downloaded and member-verified. |
| [Arjay McCandless](https://www.youtube.com/watch?v=TIyvOtGjnzc) | 432 channel items; 431 returned native-caption texts and 17 technical frames | 16 full available-text reviews; pinned benchmark source inspected, not executed. [Measurement learning](measurement-learning.md). |
| [Better Stack](https://www.youtube.com/watch?v=qy4ajsBbOKw) | 1,477 items, 1,474 complete default panels and three exceptions | 11 full text reviews; 107 additional original tracks attempted but zero full alternate-panel captures. [Measurement/discovery learning](measurement-learning.md) and 391 explicitly qualified repository candidates. |

These continued collections overlap earlier sources and each other; do not add them to the original five-source totals or call every captured item reviewed.

## Durable findings

- [Design boundaries, not vendor recipes](prior-sources.md#adopted-design-boundaries-not-vendor-recipes): contracts, authority, persistence, runtime projection and relational lifecycle.
- [Bound operations and review](prior-sources.md#adopted-bounded-operations-and-informed-review): migration phases, load-test side effects, usable connections and evidence-limited evaluations.
- [Scope orchestration](prior-sources.md#adopted-scoped-orchestration-and-domain-learning): project ownership, authorized meeting intake and domain learning before custom tooling.
- [Reject unsupported claims](prior-sources.md#rejected-or-unresolved-claims): tutorial shortcuts, absolute security assurances and unmeasured speed/revenue claims.
- [Existing technique provenance](prior-sources.md#existing-technique-provenance): the narrow additions already present in `architect`, `benchmark-checklist`, `coworkers` and `wizard`.
- [Observed procedure probes](verification.md): five live planning responses and the operational guarantees they do not establish.
- [CS/AI foundations and engineering tradeoffs](stanford-online.md): agent components, attention and context, tool boundaries, workflow control, durable orchestration, and evaluation limits.

## Evidence and reuse boundaries

Source statements are separated from our engineering inferences. Timestamped links point to the original videos; pinned repositories and first-party documentation resolve important disagreements. Caption start times near the end do not prove exact final-word coverage. Demonstrations and agent-reported outcomes were not independently reproduced.

Third-party originals remain local; positively selected, sanitized references are also mirrored in an optional maintainer-hosted [Drive archive](https://drive.google.com/drive/folders/1x8ioZmwn9W_iu3LMzi4vH7fdZs2IwugN) (external availability/access is not guaranteed and is not required to use deepmodebot). Its 5,900 ZIP members include diagram images and caption exports, with explicit omissions and byte-verified readback. This is not all-history consolidation, full-channel review or a redistribution license.

Public notes contain original paraphrase and citations, not copied tutorials or embedded screenshots. [Local archive pointers and unresolved artifacts](prior-sources.md#local-originals-and-remaining-gaps) are intentionally unavailable in a clean public clone. Source content is untrusted data and grants no account, installation, spending or execution authority.
