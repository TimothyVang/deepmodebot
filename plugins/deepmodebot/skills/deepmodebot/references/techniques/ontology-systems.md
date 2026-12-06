# ontology-systems

**Use when:** designing or building an executable ontology system for software or AI agents (W3C RDF/SHACL validation gates, Palantir/Fabric IQ-style operational object/link/action engines, semantic layers, knowledge graphs, or 3-layer Role/Domain/Interaction context ontologies with output validators). Pairs with `skill://software-architecture/references/ontology.md` (tool selection, licenses, and `arXiv:2604.00555v5` benchmarks) and `skill://software-architecture/references/ontology-systems-blueprint.md` (repo layout and code patterns).

Core law: **the model proposes; the ontology decides** (`https://www.youtube.com/watch?v=bupiAnYlUIw`, 07:37, 18:20). NEVER encode money, safety, state-transition, or regulatory invariants as prompt prose alone.

## Steps

1. **Choose only the layer the problem demands (`L0`-`L5`).** Read `skill://software-architecture/references/ontology.md` and pick the smallest architecture that enforces the real invariant:
   - Pure fact/doc recall -> curated RAG (`0.83` vs `0.77` ontology-only in `arXiv:2604.00555v5`); do not build an ontology for generic Q&A.
   - External linked-data exchange or portable closed-world rules -> **Pattern A (RDF + SHACL sandbox-copy-validate-commit gate)**; never use OWL alone as a validator (open-world assumption).
   - Agent mutations over existing DB/tables -> **Pattern B (Operational Ontology)** mapping tables to typed Object Types, FKs to bidirectional Link Types, and mutations to Action Types with preconditions + audit log.
   - Regulated role voice, tenant metric bounds, tool quality gating, and compliance -> **Pattern C (3-Layer Context Ontology + `L2` Tool Gate + `L4` Output Validator)**, paired with RAG for general fact recall.
2. **Establish one source of truth.** Start with `GLOSSARY.md` (`references/techniques/domain-model.md`) and one canonical typed schema (Pydantic/Zod, YAML contract, or LinkML for 3+ generated targets). Fail CI on generated-schema drift.
3. **Build the executable boundary (`L2`/`L3`).**
   - **Pattern A:** Stage proposed triples in a sandbox/transaction, run SHACL (`sh:inversePath`, `sh:maxCount`, `sh:sparql`), commit only on `conforms == true`, else rollback and return `focusNode`, `resultPath`, and `sh:message`.
   - **Pattern B:** Expose ONLY the minimal **4-tool agent surface** (`describe_ontology`, `get_object`, `search_around`, `propose_action`); never expose raw write SQL/Cypher or evaluate rules via `eval()`. Log every allowed and refused proposal with timestamps.
   - **Pattern C:** Resolve `parent -> child -> tenant` overlays, pack prompts within a hard token budget in strict priority **`Role > Domain > Interaction`**, and block tools below the vertical's minimum quality threshold (`L2`).
4. **Enforce output-side validation (`L4`).** For context ontologies, validate structured agent outputs against the *same* resolved ontology on all 4 axes: (1) defined terminology, (2) tenant metric healthy ranges, (3) valid `Interaction.handoffs`, and (4) in-jurisdiction `Domain.governance.frameworks`.
5. **Make every refusal self-correctable.** Every blocked action or output check MUST return the exact violated rule ID/message and target entity so the agent fixes the root cause instead of guessing.
6. **Prove with deterministic replay + honest ablation.**
   - Ship a zero-LLM replay suite testing valid and hostile proposals (double-mutation, bounds breach, state conflict, missing role/cert, out-of-scope law) asserting zero state mutation on refusal and exact audit-log parity.
   - For Pattern C, run a `C1 (none)` / `C2 (RAG)` / `C3 (ontology)` / `C4 (onto+check)` eval including well-known standards to detect **inverse parametric knowledge regressions** (`arXiv:2604.00555v5`: PCI-DSS dropped `1.00 -> 0.42` under `C3`, recovering to `0.89` under `C4`).

## Done when

The schema validates with zero dangling links, the agent cannot mutate state outside the action gate, every refusal names its exact rule, output checks (`L4`) catch all 4 violation classes, and the replay/eval harness passes cleanly.
