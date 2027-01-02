package dmb

const gateCommands string = `Usage:
dmb-gate slop [--root DIR] [--base REF] [--staged] [--files ...] [--no-linters] [--allow-config-change] [--allow-untested] [--prompt] [--json]
dmb-gate guardrails [scan|list|explain|prompt|render-md] [--root DIR] [--staged] [--base REF] [--files ...] [--all-files] [--no-linters] [--prompt] [--json]
dmb-gate reward [scan|lock-contract|record-provenance|run-judge|verdict] [--root DIR] [--base REF] [--staged] [--files ...] [--allow-primitives] [--no-scratch] [--advisory] [--json]
dmb-gate quality|codequality [scan|diff|ack|verdict|hook-check] [--root DIR] [--base REF] [--staged] [--files ...] [--functions] [--metrics LIST] [--require-receipt] [--json]
dmb-gate sim [check|init|read|propose|record|transfer|status] [--root DIR] [--base REF] [--staged] [--files ...] [--advisory] [--json]
dmb-gate ci [validate|plan|run] [--root DIR] [--cached] [--jobs a,b] [--json]
dmb-gate perf [--root DIR] [--files ...] [--fail-on-high] [--json]
dmb-gate bench <http|cmd> [--url URL] [--runs N] [--json]
dmb-gate ui [PATH] [--fail-on-p1] [--browser-snippet] [--json]
dmb-gate taste-init [init|check] [--root DIR] [--web-preset P] [--mobile-pattern M] [--list-presets] [--json]
dmb-gate visual-gate <URL_OR_PATH> --metrics-json FILE [--mode operate|persuade] [--out-dir DIR] [--verify-receipt FILE] [--json]
dmb-gate motion [init|scan] [PATH] [--root DIR] [--files ...] [--fail-on-p1] [--overwrite] [--json]
dmb-gate motion-diff <REF> <CAND> [--fps 25] [--mode motion|pixel] [--json]
dmb-gate seo [PATH] [--root DIR] [--strict] [--json]
dmb-gate docs <PATH> [--root DIR] [--strict] [--json]
dmb-gate structure [scan|init|index FOLDER] [--root DIR] [--staged] [--json]
dmb-gate sec [--root DIR] [--strict] [--advisory] [--json]
dmb-gate cleanup [--root DIR] [--dry-run | --apply] [--json]
dmb-gate agents [build|check|user] [--root DIR] [--overwrite] [--dry-run] [--write] [--json]
dmb-gate skill-check [--root REPO] [DIR ...] [--json]
dmb-gate map [--root DIR] [--out FILE] [--json]
dmb-gate guard [--root DIR] [--path TARGET]
dmb-gate gap <scan|init-research|add-question|update-question|record-claim|curate-claim|record-contradiction|record-gap|status|check-citations|verify-research> [--root DIR] [--json] (gap --help for flags)
dmb-gate worker <init-slice|check-write|verify-receipt> --root DIR --worker ID ...
dmb-gate f2p <verify|freeze> --root DIR ...
dmb-gate mutate [run] --root DIR --base REF [--test-cmd CMD] [--max-mutants N] [--json]
dmb-gate arena [run] --root DIR --base REF --candidates C1 C2 --test FILE [--json]
`

// Every gate with its flags.
func gateHelp() string {
	return "dmb-gate " + dmbVersion + " — parallel gate engine\n" + gateCommands
}
