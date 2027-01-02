---
name: reverse-api-engineer
description: Import an authorized Reverse API Engineer (RAE) browser recording into Deepmode and review its HTTP API contract. Use for RAE capture handoffs and request/response analysis from a saved RAE HAR.
---

# Reverse API Engineer

[Reverse API Engineer](https://github.com/kalil0321/reverse-api-engineer) (RAE) is required for this workflow. Start with an operator-approved recording from a site they own or have permission to inspect. If none exists, give the operator the capture instructions below and wait for a recording path.

## Operator capture

Run this with `uv` and Python 3.11 or newer. Use the absolute path to `requirements.txt` beside this skill, including when installed outside the checkout.

```bash
uv run --no-project --with-requirements "<rae-skill-dir>/requirements.txt" reverse-api-engineer
```

Use RAE's [manual mode](https://reverseapi.dev/docs/modes/manual/) with a clean, dedicated RAE browser profile, not the signed-in browser. Browse only the approved site and actions. Press **Esc in the RAE terminal** to save the HAR. Closing the browser to finish instead can start client generation. The default saved path is `~/.reverse-api/runs/har/<run_id>/recording.har`.

## Local handoff

Run the import with the exact saved path and a new output file. Do not open the raw capture in the agent, run RAE's autonomous modes, generate clients, or replay requests as part of this workflow.

```bash
mkdir -p .scratch/reverse-api
dmb har import-rae --har "<path-to-recording.har>" --output .scratch/reverse-api/review.har
```

The import checks RAE's HAR creator marker for compatibility, not authenticity. It rejects empty captures, non-HTTP(S) requests, and URLs with credentials. It strips headers, cookies, fragments and non-JSON bodies; query values and JSON values become examples. URL paths, field names and MIME types can still contain private information. Keep the raw HAR out of commits, prompts and reports. Have the operator inspect `review.har` locally before sharing it with an agent.

Done when the operator has approved the minimized HAR and the report describes the observed methods, paths, statuses and field shapes without replaying traffic.
