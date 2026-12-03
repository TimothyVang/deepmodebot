// omp tool_call hook that loads deepmodebot's git & anti-reward-hacking guard (git-guard.ts) from the installed plugin.
// Copy this file once to ~/.omp/agent/hooks/pre/git-guard.ts; it reads through the link omp keeps on the current plugin
// version (~/.omp/plugins/node_modules/deepmodebot) so both git-guard.ts and git-guard-patterns.txt survive upgrades.
import * as os from "node:os";
import * as path from "node:path";
import { pathToFileURL } from "node:url";

const guard = path.join(
	os.homedir(),
	".omp/plugins/node_modules/deepmodebot",
	"skills/deepmodebot/assets/git-guardrails/git-guard.ts",
);
const mod = await import(pathToFileURL(guard).href); // dynamic: the path depends on the user's home folder

export default mod.default;
