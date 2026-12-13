---
name: verify-deepmodebot
description: Verifies deepmodebot's real agent delivery, sealed review and workflow evaluation CLIs, records evidence, and distinguishes runtime proof from structural tests. Use before changing or verifying these surfaces.
---

# Verify deepmodebot

## Launch

This project ships agent procedures and the pure-Rust `dmb` CLI workspace (`native/`), not a long-running web server. Run from the repository root with Rust/Cargo (or a built `dmb` binary), Git, Node.js, and the target harness CLI installed. Keep every run under `.scratch/`. No global configuration changes are needed.

## Doctor

Run `dmb verify-control doctor` first. It checks local executable availability without logging in, reading credential values, calling a model, or contacting GitHub. Model runners separately require a supported subscription login and explicit model IDs. A successful doctor is not proof of authentication or feature behavior.

## Drive

Read [the feature map](features/README.md), then its matching file. `dmb verify-control run --id <fresh-slug> <outcome|review|workflows|impact> <arguments>` captures the actual CLI stdout, stderr, command, and exit. It forwards no guessed action and refuses an existing evidence directory. Each target's `--help` defines its options.

Model calls consume the user's subscription. Keep model, cap, and input constant across comparison arms. Never launch a production watcher, post a review, or merge a PR as an evaluation shortcut. The host's existing watcher may already own those operations.

## Evidence

Command captures go to `.scratch/evidence/<slug>/`. Candidate work, raw transcripts, and measurements stay in the directories the runner prints. Keep those artifacts and their pinned source commits. A zero exit only proves the command returned successfully. Check requested behavior in the delivered tree, adjudicate review findings against the source, and inspect workflow artifacts before recording a pass.

Synthetic regression fixtures prove specific boundaries, not product superiority, independent review accuracy, or full harness compatibility. Report failed, blocked, and contaminated runs alongside successful ones. A mocked provider response is never a live agent run.

## Cleanup

The CLIs exit on completion. There is no verification service to stop. Terminate only processes this invocation started if it fails, retaining raw output. Remove this invocation's disposable temp files, not earlier runs, candidate outputs, or evidence. Do not delete the entire `.scratch` directory. Actual model runners must enforce their own time and usage caps.

## Helpers

`dmb verify-control doctor` checks prerequisites. `dmb verify-control run` captures a real invocation; it is not a replacement implementation of an evaluator. Use fresh IDs so comparisons and failures remain reproducible.
