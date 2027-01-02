# Third-party notices

deep-mode is MIT licensed: Copyright (c) 2026 Timothy Vang and deep-mode contributors. See `LICENSE`.

Some components derive from other MIT-licensed work. Each keeps its upstream copyright line and the full MIT permission text in the `LICENSE` file named below. Those files must ship with every copy of the component.

| Component | Upstream | License | Copyright line | License file |
|---|---|---|---|---|
| `plugins/deepmodebot/skills/deepmodebot/` | pstack `poteto-mode` skill, https://github.com/cursor/plugins/tree/main/pstack | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/deepmodebot/LICENSE` |
| `plugins/deepmodebot/skills/deepmodebot/references/techniques/grill.md` | `grilling` and `grill-me` skills, https://github.com/mattpocock/skills | MIT | Copyright (c) 2026 Matt Pocock | `plugins/deepmodebot/skills/deepmodebot/LICENSE` |
| `plugins/deepmodebot/skills/deepmodebot/references/playbooks/wayfinder.md` | `wayfinder` skill, https://github.com/mattpocock/skills | MIT | Copyright (c) 2026 Matt Pocock | `plugins/deepmodebot/skills/deepmodebot/LICENSE` |
| `plugins/deepmodebot/skills/deepmodebot/references/techniques/folder-structure.md` and `assets/structure/` | `icm-architect` skill, https://github.com/RinDig/icm-architect | MIT | Copyright (c) 2026 Jake Van Clief | `plugins/deepmodebot/skills/deepmodebot/LICENSE` |
| `docs/research/deep-research-practices-2026-11.md` (method notes only, no copied code) | `last30days-skill`, https://github.com/mvanhorn/last30days-skill at 029e23e | MIT | Copyright (c) 2026 Matt Van Horn | `LICENSE` |
| `plugins/deepmodebot/skills/create-verification-skill/` | pstack `create-verification-skill` | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/create-verification-skill/LICENSE` |
| `plugins/deepmodebot/skills/maintain-verification-skill/` | pstack `maintain-verification-skill` | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/maintain-verification-skill/LICENSE` |
| `plugins/deepmodebot/skills/create-formal-verification-skill/` | pstack `create-formal-verification-skill`, https://github.com/cursor/plugins/tree/main/pstack | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/create-formal-verification-skill/LICENSE` |
| `plugins/deepmodebot/skills/maintain-formal-verification-skill/` | pstack `maintain-formal-verification-skill`, https://github.com/cursor/plugins/tree/main/pstack | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/maintain-formal-verification-skill/LICENSE` |
| `plugins/deepmodebot/skills/statechart/` | pstack `statechart` skill and compiler, https://github.com/cursor/plugins/tree/main/pstack | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/statechart/LICENSE` |
| `plugins/deepmodebot/skills/deepmodebot/references/techniques/reframe.md`, `catchup-video.md`, `webhook-ui.md`, `model-setup.md`, `outer-loop-intake.md`, `automate-me.md`, `no-prose.md`, `typescript-best-practices.md` and `references/playbooks/autonomous-run.md`, `autopilot-full.md`, `autopilot-stack.md`, `multi-phase-plan.md` | pstack `reframe`, `ketchup-video`, `make-bot-ui`, `setup-pstack`, `automations/benny`, `automate-me`, `no-prose`, `typescript-best-practices`, and playbooks, https://github.com/cursor/plugins/tree/main/pstack | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/deepmodebot/LICENSE` |
| `plugins/deepmodebot/skills/deep-stack/references/unslop/` | pstack `unslop` skill | MIT | Copyright (c) 2026 Lauren Tan | `plugins/deepmodebot/skills/deep-stack/references/unslop/LICENSE` |
| `plugins/deepmodebot/skills/deep-learning/scripts/wsp.py`, `hf_passes.py`, and distilled `references/weight-space-programming.md` | `weight-space-programming` skill, https://github.com/ulkuderner/weight-space-programming (implementing Takehi, Teoh, Zhang & Khattab, MIT CSAIL Nov 2026, logs CC BY 4.0) | MIT / CC BY 4.0 | Copyright (c) 2026 Caglar Ulkuderner | `plugins/deepmodebot/skills/deep-learning/LICENSE` |
| `plugins/deepmodebot/skills/frontend-ui/scripts/motion_diff.py` and UI/porting/roofline/tutor rules | Methodology adapted from `NiazMorshed2007/reanimate` (MIT), `Nutlope/hallmark` (MIT), `felipebasurto/unslop-ui` (MIT), `erkamyaman/rust-anything` (MIT OR Apache-2.0), `sybil-solutions/inference-optimisation-skill` (MIT), and `janestreet/agent_skills` (MIT) | MIT / Apache-2.0 | Respective upstream authors (2026); clean-room stdlib implementation | `LICENSE` |
| Cloudflare edge/agent rules & static gates (`cloudflare-edge.md`, `static_sec_audit.py`, `slop_gate.py`, `dmb-gate`) | Clean-room rules distilled from `cloudflare/skills` (Apache-2.0), `cloudflare/agents` (MIT), `cloudflare/computer` (MIT), `cloudflare/cloudflare-os` (Apache-2.0), `cloudflare/vinext` (MIT), `cloudflare/capnweb` (MIT), `cloudflare/kumo` (MIT), and `cloudflare/pingora` (Apache-2.0) | MIT / Apache-2.0 | Copyright (c) 2023-2026 Cloudflare, Inc.; clean-room stdlib/Rust implementation | `LICENSE` |
| Vercel & Vercel Labs workflow/UI/emulator rules & static gates (`local-emulators.md`, `stack.md`, `ui_audit.py`, `dmb-gate`) | Clean-room rules distilled from `vercel/workflow` (Apache-2.0), `vercel/eve` (Apache-2.0), `vercel/chat` (MIT), `vercel/sandbox` (Apache-2.0), `vercel/resumable-stream` (MIT), `vercel-labs/json-render` (Apache-2.0), `vercel-labs/portless` (Apache-2.0), `vercel-labs/emulate` (Apache-2.0), `vercel-labs/deepsec` (Apache-2.0), `vercel-labs/lat.md` (MIT), `vercel-labs/dev3000` (MIT), `vercel-labs/skills` (MIT), and `vercel-labs/web-interface-guidelines` (MIT) | MIT / Apache-2.0 | Copyright (c) 2023-2026 Vercel, Inc.; clean-room stdlib/Rust implementation | `LICENSE` |
| `native/dmb-studio/internal/providers/` (109-provider auth catalog & declarative OAuth/device-code/refresh engine) | `@oh-my-pi/pi-catalog` and `@oh-my-pi/pi-ai`, https://github.com/can1357/oh-my-pi | MIT | Copyright (c) 2026 Stencil Labs, Inc. and Mario Zechner | `LICENSE` |
| Historical omp-rpc adapter | `sdk/rust/omp-rpc`, https://github.com/can1357/oh-my-pi | MIT | Copyright (c) 2025 Mario Zechner; Copyright (c) 2025-2026 Can Bölük; Copyright (c) 2026 Stencil Labs, Inc. | `native/data/omp-rpc-LICENSE` |
| `plugins/deepmodebot/skills/motion-graphics/` and `native/blood/motion.blood` | Clean-room motion-graphics, beat-sync, 3-zoom QA, and determinism rules distilled from `Vincentwei1021/video-shotcraft` (Apache-2.0), `patch-gg/pixelfx` (MIT), `JohnHeibel/ClaudeAnimationBase` (MIT), `mrdoob/three.js` (MIT), `pmndrs/react-three-rapier` (MIT), `pmndrs/react-postprocessing` (MIT), `librosa/librosa` (ISC), and `yihui-dev/awesome-opus5-5-videos` (MIT); non-MIT boundaries in `repo-references.json` | MIT / Apache-2.0 / ISC | Respective upstream authors (2026); clean-room implementation | `LICENSE` |

Public-domain components:

| Component | Upstream | License |
|---|---|---|
| `plugins/deepmodebot/skills/deepmodebot/assets/pr-conversation/font8x8_basic.hex` (the 8x8 bitmap font `arena.py` draws its text with) | `font8x8_basic.h` by Daniel Hepper, https://github.com/dhepper/font8x8, based on Marcel Sondaar's and IBM's public-domain VGA fonts | Public domain |

Review-evaluation source patches in `evals/review/cases.json` retain their upstream licenses. They are exact forward or reverse diffs of pinned repairs, not new implementations of those projects:

| Upstream | License | Copyright / attribution | License file |
|---|---|---|---|
| [pytest](https://github.com/pytest-dev/pytest), repair `3a85b5ead0753e50b7689c489235237acfa7b94e` | MIT | Copyright (c) 2004 Holger Krekel and others | `evals/review/licenses/LICENSE-pytest.txt` |
| [Requests](https://github.com/psf/requests), repairs `818d92764bd7035a0450d7b4e52ec9fc6d07abb6` and `0406663e1b802bb839aca40e9f6ea89d0c9255ef` | Apache-2.0 | Requests contributors; source paths and commits are recorded per case | `evals/review/licenses/LICENSE-requests.txt` |
| [Django](https://github.com/django/django), repair `41b43c74bda19753c757036673ea9db74acf494a` | BSD-3-Clause | Copyright (c) Django Software Foundation and individual contributors | `evals/review/licenses/LICENSE-django.txt` |

All other files in this repository are covered by the root `LICENSE`.
