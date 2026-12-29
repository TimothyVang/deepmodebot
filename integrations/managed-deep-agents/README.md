# Managed Deep Agent sandbox

This directory provides [worker instructions](instructions.md) and a [Linux sandbox setup script](sandbox/setup.sh) for an externally managed agent. It contains no hosted agent application. The operator supplies the agent host and enforces the gates outside the worker.

The setup script installs the Deepmodebot npm package into the sandbox, checks its Blood runtime marker, and verifies that the worker, fail-to-pass, mutation, anti-slop and guardrail commands are available. The default version is 0.11.14. Set DEEPMODEBOT_VERSION to a published Blood release before provisioning. An older package without the Blood runtime marker will fail setup.

Mount the repository at `/workspace` with its Git baseline. Use `dmb gate worker --help` to configure receipt checks, then run the applicable gates with the same repository and baseline. The host must enforce its own tool permissions and retry limits. A missing baseline or failed check must prevent acceptance.
