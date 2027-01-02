const agents = engine => `{"engine":"${engine}","ok":false,"issues":["AGENTS.md missing managed deepmodebot block markers","CLAUDE.md is missing",".omp/RULES.md is missing"]}`;
const replacements = new Map([
  ["--help", [
    [1, "  setup, update, doctor, uninstall, build-native  Manage the Blood installation",
      "  setup, update, doctor, uninstall, build-native  Manage the dmb installation"],
    [2, "  prebuilt   Stage and verify Blood release artifacts",
      "  prebuilt   Stage and verify Go release artifacts"],
  ]],
  ["gate --help", [[0, "dmb-gate 0.11.14 — parallel Blood gate engine", "dmb-gate 0.11.14 — parallel gate engine"]]],
  ["gate agents check --root . --json", [[0, agents("blood"), agents("go")]]],
]);

export function stdoutMatches(args, before, after) {
  if (before === after) return true;
  const allowed = replacements.get(args.join(" "));
  if (!allowed || args.some(arg => arg.includes(" "))) return false;
  const old = before.split("\n"), next = after.split("\n");
  if (old.length !== next.length) return false;
  return old.every((text, index) => {
    if (text === next[index]) return true;
    const replacement = allowed.find(([line]) => line === index);
    if (!replacement) return false;
    const [, oldText, newText] = replacement;
    return text === oldText && next[index] === newText
      && old.indexOf(oldText) === old.lastIndexOf(oldText)
      && next.indexOf(newText) === next.lastIndexOf(newText);
  });
}
