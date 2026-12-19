# typescript-best-practices

**Use when:** writing, refactoring, or reviewing `.ts` or `.tsx` files, designing TypeScript module/process boundaries, or eliminating `as` casts, `any`, and loose optional-field bags. Apply `references/principles/type-system-discipline.md` and `references/principles/boundary-discipline.md` first.

| Rule | Invariant |
|---|---|
| Discriminated unions | Model variants with a literal `kind` (or `type`/`tag`) discriminant so impossible combinations cannot be represented; avoid `{ loading, data?, error? }` bags. |
| Branded types | Brand semantic primitives with `& { readonly __brand: "X" }`. Validate once via an `isX` guard or `parseX` at the boundary; never fabricate brands with `as`. |
| Constructive modeling | Build the shape so illegal values are unconstructable: `[T, ...T[]]` for `NonEmpty<T>`, `[T, T][]` for pairs, `{ start, durationMs }` for non-negative ranges. |
| Simplest total type | Keep `T[]` when every operation on it is total (`reduce`). Strengthen to `NonEmpty<T>` only where loose types force `!`, `arr[0] as T`, or "should never happen" throws. |
| `unknown` over `any` | External data (`JSON.parse`, RPC, `postMessage`, IPC, env vars, files, DB rows) starts as `unknown` and narrows at the boundary. |
| Schemas before guards | Use the repo's schema library (`z.infer<typeof Schema>`) so one schema owns both runtime validation and the TS type. Never maintain drifting hand-rolled duplicates. |
| No `as` casts | Every `as` hides a runtime crash. Fix missing discriminants, parse untyped boundaries, or annotate validators (`z.ZodType<T>`) instead of casting. |
| Narrowing hierarchy | Prefer in order: discriminant `switch`/`if` > `"key" in obj` > `typeof`/`instanceof` > verifying type guard (`isX`/`hasX`) > `as` only after validation. |
| Exhaustiveness | Assign `const _exhaustive: never = x;` in `default` arms (`return _exhaustive` or `void _exhaustive`) so new variants fail to compile until handled. |
| `satisfies` over `as` | Use `satisfies Config` to validate against a target type while preserving narrow literal types. |
| Boundary validation | Validate once at entry into named domain types (wire formats ignore unknown fields; persisted JSON uses versioned try/catch). Trust types inside; no redundant re-validation. |
| Schema-derived types | Derive views from generated `.proto`/OpenAPI/DB schema types with `Pick`/`Omit`/`Parameters`/`ReturnType`/`Awaited`/`typeof` instead of duplicating interfaces. |
| Object args | Pass named options objects (`{ slug, force }`) so call-site order is self-documenting; keep positional args only on hot loops (parsers, tokenizers, per-frame render). |
| Real tests | Run real test primitives with leak/disposable checks and verify UI in a real build; mock only external systems that cannot run locally. |
| Structured telemetry | Emit structured logger fields with correlation IDs; ban `console.log` in shipped runtime code. |
| Path-encoded boundaries | Encode runtime/perf boundaries in directory and file names so agents and dependency-graph lints catch violations without reading file bodies (`electron-renderer/` vs `electron-main/` -> `shared/` with zero cross-imports, even types; `.hot.ts` files lint-banning heap allocations / `new` / object literals; banning raw `useEffect` and imperative `setTimeout(..., 0)` in product code). |

## Core patterns

```ts
// 1. Constructive modeling + branded primitive
type AgentId = string & { readonly __brand: "AgentId" };
type NonEmpty<T> = [T, ...T[]];
type DiffState =
  | { kind: "loading" }
  | { kind: "ready"; diff: string }
  | { kind: "error"; error: string };

// 2. Exhaustiveness
function describeState(s: DiffState): string {
  switch (s.kind) {
    case "loading": return "loading";
    case "ready": return s.diff;
    case "error": return s.error;
    default: { const _exhaustive: never = s; return _exhaustive; }
  }
}

// 3. Config validation without widening
const cfg = { mode: "strict", retries: 2 } satisfies { mode: "strict" | "fast"; retries: number };
```

**Provenance:** [`O_zcc6Xl12g`](https://www.youtube.com/watch?v=O_zcc6Xl12g&t=324s) (`5:24`–`7:27`), [`oUxt3qG3QvE`](https://www.youtube.com/watch?v=oUxt3qG3QvE&t=739s) (`12:19`–`16:28`), and archived Drive bundle [`1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6`](https://drive.google.com/drive/folders/1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6) (`references.zip` -> `videos/O_zcc6Xl12g.md`, `videos/oUxt3qG3QvE.md`).

**Done when** every `.ts`/`.tsx` change avoids `any` and unvalidated `as` casts, validates external inputs once at boundaries with schemas/guards, handles all union cases exhaustively, and respects directory/hot-path lints.

**Output:** TypeScript type/lint verification output, boundary schemas or brands added, and any removed casts or cross-layer imports.
