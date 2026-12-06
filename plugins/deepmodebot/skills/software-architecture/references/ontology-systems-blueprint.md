# Building Ontology Systems for AI Agents — Implementation Blueprint (2026)

Step-by-step architecture and verification guide for implementing executable ontology systems in codebases. Pairs with `references/ontology.md` (standards, tools, licenses, and `arXiv:2604.00555v5` empirical benchmarks) and `skill://deepmodebot/references/techniques/ontology-systems.md`.

Core invariant: **the model proposes; the ontology decides** ([Meiling He, 2026](https://www.youtube.com/watch?v=bupiAnYlUIw), 07:37, 18:20). NEVER rely on prompt prose alone for financial, safety, state-machine, or regulatory invariants.

## 0. Pick maturity level (`L1`-`L5`) and pattern before coding

| Need | Target Level | Pattern | Storage / Validator | Do NOT add |
|---|---|---|---|---|
| Prevent duplicate/invalid external linked-data writes | `L3` | **A: W3C RDF + SHACL Gate** | `rdflib` + `pySHACL` / Oxigraph / Fuseki | OWL reasoner as sole validator (OWA fails closed-world checks) |
| Bound agent mutations over existing app tables/DB | `L3` | **B: Operational Ontology** | Existing Postgres/CSV + YAML/LinkML schema + transactional action engine | Separate graph DB unless multi-hop traversal dominates |
| Enforce role voice, tenant metric ranges, tool quality, and output compliance | `L1`–`L4` | **C: 3-Layer Context + Output Validator** | Hierarchical YAML (`Role`/`Domain`/`Interaction`) + tenant overlay + `L4` validator | Narrow ontology over well-known standards without RAG or `C4` check |
| Regulated agent both recalling facts and taking actions | `L2`–`L5` | **Hybrid (RAG + B/A + C `L4`)** | Curated RAG for facts + Action Gate (`L3`) + Output Validator (`L4`) + audit/eval loop | Raw `write_sql` / `write_cypher` tools |

## 1. Canonical repository layout

```text
ontology/
  glossary.md                 # Canonical terms + banned synonyms (domain-model)
  schema.yaml                 # Single source of truth (LinkML or Object/Link/Action YAML)
  rules.ttl                   # Pattern A only: W3C SHACL shapes (closed-world invariants)
  verticals/<domain>.yaml     # Pattern C only: Role / Domain / Interaction tree
tenants/
  <tenant>.yaml               # Pattern C only: per-customer threshold/handoff overrides
src/ontology/
  loader.*                    # Schema loader + structural integrity validator (0 broken FKs)
  resolver.*                  # Pattern C: parent->child->tenant inheritance + priority packer
  action_gate.*               # Pattern A/B: sandbox-validate-commit + named rule refusal
  tool_gate.*                 # Pattern C (L2): industry-match scoring + quality threshold block
  output_validator.*          # Pattern C (L4): 4-check post-generation answer validator
  audit.*                     # Append-only timestamped mutation & refusal log
  mcp_server.*                # Minimal typed 4-tool agent surface (read-only + propose_action)
tests/
  replay/                     # Deterministic proposal replay fixtures (valid + hostile)
  eval/                       # C1 (none) vs C2 (RAG) vs C3 (onto) vs C4 (onto+check) suite
```

## 2. Pattern A — W3C RDF + SHACL Transactional Sandbox Gate (`L3`)

Use when rules must be portable across tools/organizations or exchange standard linked data ([W3C SHACL](https://www.w3.org/TR/shacl/), `bupiAnYlUIw`, 04:52-07:45).

```mermaid
flowchart LR
    P["Agent calls propose_action()"] --> S["Clone / Stage Graph in Sandbox"]
    S --> I["Insert Proposed Triples"]
    I --> V["Run SHACL Validator (pySHACL / Jena)"]
    V -->|"conforms == true"| C["Commit Transaction + Audit Log"]
    V -->|"conforms == false"| R["Rollback + Return focusNode, path, sh:message"]
```

**MUST DO rules:**
- **Separate vocabulary from validation:** Express classes/properties in RDF/Turtle (or generate from LinkML); express hard business limits in **SHACL** (`sh:NodeShape`, `sh:maxCount`, `sh:inversePath`, `sh:datatype`, `sh:sparql` for cross-entity bounds like `refund.amount <= order.total`), NEVER OWL alone.
- **Stage before committing:** Clone the active graph (or run inside a DB savepoint/transaction), insert proposed triples, and validate the *resulting* state before touching live storage.
- **Return machine-standard diagnostics:** On `conforms == false`, return `{conforms: false, violations: [{focus_node, result_path, message}]}` so the agent repairs its proposal cleanly.

Illustrative SHACL cardinality + cross-entity invariant:

```turtle
@prefix ex: <https://example.org/billing#> .
@prefix sh: <http://www.w3.org/ns/shacl#> .
@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .

ex:OrderRefundLimit a sh:NodeShape ;
  sh:targetClass ex:Order ;
  sh:property [
    sh:path [ sh:inversePath ex:refundOf ] ;
    sh:maxCount 1 ;
    sh:message "An order can be refunded at most once."
  ] .

ex:RefundBounds a sh:NodeShape ;
  sh:targetClass ex:Refund ;
  sh:property [ sh:path ex:amountCents ; sh:minCount 1 ; sh:datatype xsd:integer ; sh:minInclusive 1 ] ;
  sh:sparql [
    sh:message "Refund amount exceeds order total." ;
    sh:select """
      PREFIX ex: <https://example.org/billing#>
      SELECT $this WHERE {
        $this ex:refundOf ?order ; ex:amountCents ?amt .
        ?order ex:totalCents ?tot .
        FILTER (?amt > ?tot)
      }"""
  ] .
```

## 3. Pattern B — Operational Ontology over Existing Tables (`L3`)

Use when business state already lives in Postgres, SQLite, or tables and agents must perform bounded operational mutations ([Palantir Foundry](https://www.palantir.com/docs/foundry/ontology/core-concepts), [Fabric IQ](https://learn.microsoft.com/en-us/fabric/iq/overview), `bupiAnYlUIw`, 07:53-10:25).

### Contract structure
1. **Object types** map 1:1 to tables with typed properties, explicit enums, and a single primary key.
2. **Link types** map foreign keys into **bidirectional traversals** (e.g., `Machine <-> WorkOrder`, `Part <-> Supplier`) validated at startup (fail fast if any dangling foreign key exists).
3. **Action types** bundle typed `params`, declarative `preconditions` (evaluated as pure, side-effect-free predicates — NEVER arbitrary `eval()` on untrusted strings; use compiled Rust/Python/TS predicates or a safe expression AST!), atomic multi-object `edits`, and authorization checks.

### Minimal 4-tool agent surface (MCP / function calling)

| Tool | Mutates state? | Purpose |
|---|---|---|
| `describe_ontology()` | No | Returns object types, enum values, link names, and action schemas + rule descriptions |
| `get_object(type, id)` | No | Fetches one validated typed object by primary key |
| `search_around(type, id, link_path)` | No | Walks declared bidirectional link paths (bounded depth, read-only; replaces free-form SQL joins) |
| `propose_action(action, params)` | **Only mutating tool** | Evaluates authz + all preconditions; commits atomically + logs audit entry, OR changes nothing and returns `{ok: false, refused_by: "<rule_id>: <reason>"}` |

**MUST DO / NEVER DO:**
- **MUST DO:** Log EVERY proposal (both `allowed` with edited fields/before-after snapshot AND `refused` with `refused_by`, caller identity, and timestamp) to an append-only audit log.
- **MUST DO:** Enforce idempotency / state-transition preconditions (e.g., `ticket.state == "open"` prevents double-close or double-refund).
- **NEVER DO:** Expose `exec_sql`, `write_cypher`, or direct table-update endpoints to the agent alongside `propose_action`.
- **NEVER DO:** Evaluate action rules with Python `eval()` or JS `new Function()`; compile rules to typed functions or a whitelisted AST evaluator.

## 4. Pattern C — 3-Layer Context Ontology + Tool Gate + `L4` Output Validator

Use for enterprise/regulated agents that must adopt a specific role, obey tenant-specific thresholds, choose vetted tools, and pass compliance checks ([arXiv:2604.00555v5](https://arxiv.org/abs/2604.00555), `bupiAnYlUIw`, 10:36-17:30).

### Input side (`L1` Context Packing + `L2` Tool Gate)
1. **Hierarchical inheritance + tenant overlay:** Resolve `parent_vertical -> child_vertical -> tenant_overlay` deterministically (child overrides parent; tenant overrides vertical defaults without mutating shared base YAML).
2. **Priority-ordered token budget packing (`Role > Domain > Interaction`):** Measure packed prompt size against a hard token cap (e.g., `2000` tokens). On overflow, truncate/drop `Interaction` first, then `Domain` details — **NEVER drop `Role` authority/constraints**.
3. **Tool discovery gate (`L2`):** Score candidate tools by domain relevance (`exact_vertical=1.0`, `parent_vertical=0.5`, `unrelated=0.0`) and **hard-block** any tool whose measured quality score falls below the vertical's minimum threshold (e.g., `quality < 0.85 -> blocked`, logged explicitly).

### Output side (`L4` Post-Generation Validator — mandatory for regulated domains)
Require the agent's final response to carry a structured claim block (e.g., JSON Schema alongside prose) and run **4 deterministic checks against the same resolved ontology** before returning to the user:

| Check | Invariant | Failure Action |
|---|---|---|
| 1. Terminology fidelity | Every cited domain term exists in resolved `Domain.entities` or `Domain.metrics` | Flag `undefined_term` and request repair |
| 2. Metric range accuracy | Every metric marked healthy falls within tenant-resolved `[min, max]` bounds | Flag `metric_out_of_range` (`value` vs `[min, max]`) |
| 3. Workflow handoff validity | Every recommended `(from_role, to_role)` exists in `Interaction.handoffs` | Flag `invalid_handoff` |
| 4. Regulatory scope compliance | Every cited standard/law belongs to `Domain.governance.frameworks` for the active jurisdiction | Flag `out_of_scope_regulation` (e.g., GDPR in US-only context) |

## 5. Verification & Replay Harness (Definition of Done)

Every ontology system built in `deepmodebot` MUST ship with all four verification layers passing before merge:
1. **Schema & link integrity test:** Loader validates 100% of objects, enums, and foreign-key links with `0` problems; LinkML/generated schemas pass CI diff check.
2. **Deterministic replay harness (zero LLM flakiness):** Replay a fixed sequence of valid and hostile proposals (double-mutation, value-out-of-bounds, cross-entity state conflict, missing certification/permission, off-shift/inactive actor) asserting:
   - Exact refusal count and **named rule** per refusal,
   - **Zero** persisted mutation on any refused proposal,
   - Atomic multi-object state update + matching audit log row on every allowed proposal.
3. **Output validator (`L4`) unit tests:** Feed ungrounded draft outputs violating all 4 axes (undefined term, mislabeled unhealthy metric, nonexistent handoff, out-of-jurisdiction regulation) -> assert all 4 fail; feed grounded output -> assert `1.0` across all 4.
4. **4-condition ablation eval (for Pattern C):** Measure `C1 (none)` vs `C2 (RAG)` vs `C3 (ontology)` vs `C4 (onto+check)` — and explicitly include well-known standard tasks to catch **inverse parametric knowledge regressions** before shipping.
