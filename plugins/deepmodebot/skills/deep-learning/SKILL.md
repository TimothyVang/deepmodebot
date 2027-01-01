---
name: deep-learning
description: "Non-LLM deep learning, RL, neural architectures, world models, geometric/SciML, optimization, and gradient-free weight-space programming."
metadata:
  as-of: "2026-11-25"
---

# Deep Learning, RL, Neural Networks & Weight-Space Programming

Vendor docs change daily. Before relying on a dated fact here, run `dmb trending docs --skill deep-learning [words]`. It lists new and changed pages for the docs this skill tracks, or the pages matching your words. Read the page, then act.

Non-LLM deep learning reference: neural architectures, reinforcement learning, world models, geometric/scientific ML, optimization dynamics, and direct weight-space programming. Every paper ID (`arXiv`) and GitHub repository in `references/` was verified against primary sources (`export.arxiv.org` and GitHub API) as of 2026-11-24.

## Route (read only the branch the task touches)

| Task | Read |
|---|---|
| Inspect, diagnose, surgically repair, or hand-compile neural network weights without gradient descent (`READ` / `FIX` / `WRITE`); circuit analysis (`QK`/`OV`, induction heads, direction ablation, bypass units); `dmb dl wsp` | `references/weight-space-programming.md` |
| Reinforcement learning (DQN, PPO, SAC, TD3, MuZero, DreamerV3, TD-MPC2, Offline RL CQL/IQL, Diffusion Policy, RND exploration, vectorized GPU sims) | `references/reinforcement-learning.md` |
| Neural architectures (ResNet, U-Net, ViT, DINOv2, I-JEPA/V-JEPA 2, Mamba/Mamba-2 SSM, DDPM/Flow Matching/Rectified Flow, MoE, GCN/GAT/E(n)-GNN, Fourier Neural Operators, KAN, Modern Hopfield) | `references/neural-architectures.md` |
| Optimizers, scaling & GPU/Rust ML systems (AdamW, Muon, SAM, muP, NTK, Double Descent, Grokking, BF16/FP8 mixed precision, FlashAttention, ZeRO/FSDP, Triton, JAX/Optax, Burn/Candle/tinygrad) | `references/training-optimization.md` |
| Full scraped paper catalog (58 verified arXiv papers) and curated non-LLM DL/RL/ML GitHub repo index (37 verified repos with licenses & star counts) | `references/papers-and-repos.md` |

## Bundled Blood CLI Tools (MIT, from `ulkuderner/weight-space-programming`)

- `dmb dl wsp` — Blood safetensors/JSON weight-space CLI (`dmb dl wsp inspect <checkpoint> [--no-ranks] [--json]`, `dmb dl wsp stats --orig ... --edited ... [--json]`, `dmb dl wsp budget <workdir> <init|spend|refund|status> [--total N] [--kind K] [--note N]`).
- `dmb dl hf-passes` — budgeted, logged HuggingFace checkpoint & config pass auditor (`dmb dl hf-passes <model-dir> [--json]`, enforcing the no-training protocol).

## Hard Engineering Rules

1. **Measure baseline & roofline ceiling before mutating.** Establish baseline metrics, a null control, and the measured hardware ceiling (device-copy GB/s and real `4096^3`/`8192^3` GEMM TFLOP/s — never spec sheets; for autoregressive/MoE serving, include `lm_head` bytes, `kv_bytes * ctx`, and routed-expert union `1 - (1 - top_k/n_experts)^(k+1)` under speculative decoding) before changing architecture, kernels, or weights.
2. **Isolate causes.** Change one variable at a time (learning rate, architecture, reward term, or single targeted weight tensor) and confirm on held-out seeds/environments with paired standard error (`gain > 2 * SE`).
3. **Never confuse LLM prompting with deep learning.** For LLM agent harnesses, RAG, or prompt orchestration, route to `skill://agent-harnesses` or `skill://domain-rules/references/ai-concepts.md`; this skill covers neural computation, RL, representation learning, and weight-space engineering.
4. **Prevent silent numerical failure.** Log grad norms, activation variance, NaN/Inf counts, and effective rank; prefer BF16 over FP16 when hardware supports it; use deterministic seeds for ablations.
5. **Respect licenses and attribution.** The `dmb dl wsp` and `dmb dl hf-passes` modules follow MIT attribution (`LICENSE`, Caglar Ulkuderner); the adapted experiment catalogue follows CC BY 4.0 from Takehi, Teoh, Zhang & Khattab (MIT CSAIL, Nov 2026).
