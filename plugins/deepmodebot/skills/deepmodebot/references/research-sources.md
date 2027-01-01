# Primary Research Sources & University Study Routing

Use when executing `/research` (`references/techniques/research.md`), prior-art sweeps (`references/techniques/prior-art.md`), or any literature, university, clinical, regulatory, security, or cross-domain evidence hunt.

Machine-readable catalog (**162 verified primary sources across 12 domains, 35 live zero-key Blood adapters, 12 presets**): `assets/research-sources.json` (queried via `dmb research sources` / `dmb net sources`).

## 1. Live concurrent Blood engine (`dmb research search` & `dmb research sources`)

Always start by selecting sources from the catalog and running a concurrent multi-source sweep (zero API keys, HTTPS-allowlisted, DOI-deduplicated, per-source error isolation):

```bash
# Discover curated sources by domain, university support, or live Blood adapters
dmb research sources --domain university-repo --json
dmb research sources --query "clinical trial" --json
dmb research sources --live-only --json

# Search university & peer-reviewed studies (auto-resolves ROR/OpenAlex institution IDs)
dmb research search --preset university --university "MIT,Stanford,ETH Zurich" --peer-reviewed --since 2024 --query "agent memory" --json

# Sweep all 13 live academic/university/clinical/education/dataset adapters at once
dmb research search --preset all-academic --query "ontology constrained reasoning" --json

# Domain presets (academic|university|biomed|cs-ai|econ-edu|security|standards|packages|practitioner|gov-policy|datasets|all-academic)
dmb research search --preset biomed --query "clinical decision support llm" --json
dmb research search --preset security --query "openssl" --json
dmb research search --preset standards --query "oauth" --json

# Or pick exact live adapters explicitly
dmb research search --sources openalex,pubmed,clinicaltrials,openreview,nvd,hn --query "your query" --json
```

`dmb net fetch-papers` also accepts `--sources`, `--preset`, `--university`, `--peer-reviewed`, and `--since` while preserving exact `--ids` arXiv behavior.

Blood searches request 125 records per source by default. Use `--limit N` for a different depth. For deep research, screen more than 100 distinct relevant results when available; deduplicate across sources, broaden queries if coverage is thin, and report any shortfall. Record the actual count screened, not the requested count. Keep raw results in the project and pass only the evidence needed for each claim to the model.

`dmb research search` ranks eligible results across providers. In JSON, compare `matched_terms` with `query_terms` (up to 32 distinct non-stopwords). At equal coverage, exact titles come first, then providers take turns so repositories matching in their descriptions can compete with papers. Within each round, title matches and high ranks on multiple lists break ties. `provider_count` counts indexes carrying one work, **not** independent confirmations. Retracted records sort last. Use `dmb net research` for provider order.

## 2. University & Peer-Reviewed Study Protocol

Never rely solely on arXiv preprints or vendor blogs when university or peer-reviewed studies exist:

1. **Resolve institutions via OpenAlex + ROR:** pass `--university "MIT,Stanford,Oxford"` (resolves canonical OpenAlex/ROR institution IDs and filters `authorships.institutions.lineage` across 100,000+ universities worldwide), and inspect flagship institutional repositories in `assets/research-sources.json` (MIT DSpace/CSAIL, Stanford SDR/HAI, Harvard DASH/Dataverse, UC Berkeley eScholarship/BAIR, CMU KiltHub/SEI, Oxford ORA, Cambridge Apollo, ETH Zurich, Caltech, Princeton, Cornell, Columbia, UChicago, Yale, UToronto, Imperial, UCL, EPFL, TU Munich, NUS, UMich, UT Austin, UW).
2. **Separate peer-reviewed evidence from preprints:** record peer-reviewed journals/conferences as `--evidence-tier peer-reviewed` with `doi:10.xxxx/...` or `pmid:...`; record arXiv/bioRxiv/medRxiv/SSRN/NBER working papers as `--evidence-tier preprint` with `arxiv:...` or `doi:...` and explicit scope caveats (universal guarantees are blocked on `preprint` by `verify-research --strict`).
3. **Run mandatory scientific disconfirmation:**
   - **Retractions & errata:** inspect OpenAlex `retracted: true`, Crossref updates, and Retraction Watch before trusting any cited finding.
   - **Peer review & rebuttals:** query `openreview` for ICLR/NeurIPS/ICML reviewer critiques, weak-reject scores, and methodology gaps.
   - **Clinical & empirical trial status:** query `clinicaltrials` for `TERMINATED` / `WITHDRAWN` trials and actual `enrollment` size (`nct:NCT...`); check sample size, confounders, replication packages (Harvard Dataverse / OSF / Zenodo), and arXiv HTML5 tables (`https://arxiv.org/html/<id>`).

## 3. 12-Domain Source Routing Table (161 Curated Sources)

| Domain (`--domain`) | Count | Live Blood Adapters (`--sources`) | Key Additional Sources (`assets/research-sources.json`) |
|---|---|---|---|
| `academic-graph` | 15 | `openalex`, `ror`, `crossref`, `semanticscholar`, `datacite` | CORE, OpenAIRE, Unpaywall, BASE (400M OAI-PMH), DOAJ, Lens.org, ORCID, SciELO, OATD theses, Retraction Watch |
| `university-repo` | 28 | Use `openalex --university "..."` + `ror` + `hal` | MIT DSpace/CSAIL, Stanford SDR/HAI, Harvard DASH/Dataverse, Berkeley eScholarship/BAIR, CMU KiltHub/SEI, Oxford ORA, Cambridge Apollo, ETH, Caltech, Princeton, Cornell, Columbia, UChicago, Yale, Toronto, Imperial, UCL, EPFL, TUM, NUS, UMich, UT Austin, UW |
| `cs-ai` | 15 | `arxiv`, `openreview`, `hf-papers`, `hf-models`, `hf-datasets` | arXiv HTML5 tables, DBLP (browser; API bot-gated), ACL Anthology, PMLR, CVF Open Access, USENIX, ACM DL, IEEE Xplore, SWE-bench/LiveBench, Epoch AI |
| `biomed-clinical` | 13 | `europepmc`, `pubmed`, `clinicaltrials`, `biorxiv` | PMC full-text XML, Cochrane Library, PsyArXiv, medRxiv, WHO IRIS, CDC Stacks, openFDA, UniProt, RCSB PDB |
| `econ-social-edu` | 13 | `eric`, `worldbank` | NBER, RePEc/IDEAS, SSRN, SocArXiv, OSF Preprints, IMF eLibrary, OECD, FRED, Pew Research, RAND, ICPSR |
| `physical-earth-data` | 11 | `zenodo`, `hal` | NASA ADS, INSPIRE-HEP, PubChem, ChEMBL, Materials Project, Figshare, Dryad, NOAA NCEI, IPCC / NASA Earthdata |
| `standards-rfc` | 12 | `ietf` | W3C TR (RDF/SHACL/OWL/WCAG), WHATWG, TC39/ECMA, NIST CSRC, OWASP, CNCF, OpenTelemetry, Unicode, Khronos, OpenAPI/JSON Schema, MCP/A2A |
| `security-cve` | 10 | `nvd`, `osv`, `cisa-kev`, `github-advisories` | MITRE ATT&CK & ATLAS, MITRE CWE, FIRST EPSS, RustSec, PyPA Advisory DB, Go VulnDB |
| `packages-code` | 12 | `github-repos`, `github-issues`, `npm`, `crates`, `pypi`, `deps-dev` | GitLab, Codeberg, pkg.go.dev, Maven Central, NuGet, RubyGems / Conda-Forge |
| `gov-legal-patents` | 10 | `federalregister` | Regulations.gov, Congress.gov/GovInfo, EUR-Lex (AI Act/GDPR), CourtListener, SEC EDGAR, PatentsView, Google Patents, EPO OPS, Census/BLS/Data.gov |
| `research-labs` | 12 | Query lab outputs via `openalex` / `arxiv` | Google DeepMind, Google Research, Anthropic, OpenAI, Meta FAIR, Microsoft Research, AI2, EleutherAI, Santa Fe Institute, Alan Turing Institute, NVIDIA, IBM |
| `practitioner-web` | 11 | `hn`, `x`, `stackexchange`, `wikipedia`, `wikidata` | Wayback Machine CDX, Lobsters, Hyperscale postmortems, TechEmpower/Phoronix, YouTube Multimodal Scraper (`scrape_video.mjs`), Common Crawl |

## 4. Structured Receipts & Evidence Tiers (`dmb research record-claim`)

- **Corroborated tiers (satisfy `--strict`):** `code-verified` (`repo@ref:path:line` or `cmd:...`), `peer-reviewed` (`doi:10...`, `pmid:...`), `spec-rfc` (`rfc:9110`, `cve:CVE-...`, `ghsa:GHSA-...`, W3C/NIST URLs), `measured` (`nct:NCT...`, reproducible benchmark/runtime probe).
- **Bounded / non-corroborated tiers (forbid universal guarantees):** `preprint` (`arxiv:...`, bioRxiv/SSRN/NBER), `docs-only` (READMEs, Wikipedia, HN/StackOverflow leads), `unverified` (retracted or unchecked claims).
