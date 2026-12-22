use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::path::Path;

pub const TARGET_DOMAIN_ENTRIES: usize = 500;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum EntryKind {
    Subsystem,
    Jargon,
    Gap,
    Invariant,
    Oracle,
}

impl EntryKind {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Subsystem => "subsystem",
            Self::Jargon => "jargon",
            Self::Gap => "gap",
            Self::Invariant => "invariant",
            Self::Oracle => "oracle",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
pub enum EntryPriority {
    P0,
    P1,
    P2,
}

impl EntryPriority {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::P0 => "P0",
            Self::P1 => "P1",
            Self::P2 => "P2",
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct DomainEntry {
    pub id: String,
    pub term: String,
    pub kind: EntryKind,
    pub domain: String,
    pub subsystem: String,
    pub priority: EntryPriority,
    pub plain_meaning: String,
    pub harness_directive: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Domain500Catalog {
    pub primary_domain: String,
    pub primary_domain_label: String,
    pub secondary_domains: Vec<String>,
    pub total_entries: usize,
    pub unique_terms: usize,
    pub counts_by_kind: BTreeMap<String, usize>,
    pub counts_by_priority: BTreeMap<String, usize>,
    pub subsystems: Vec<String>,
    pub entries: Vec<DomainEntry>,
}

struct SubsystemSeed {
    name: &'static str,
    role: &'static str,
    jargon_term: &'static str,
    jargon_meaning: &'static str,
    gap_term: &'static str,
    gap_meaning: &'static str,
}

struct TermSeed {
    term: &'static str,
    subsystem_idx: usize,
    meaning: &'static str,
    directive: &'static str,
}

struct DomainProfile {
    id: &'static str,
    label: &'static str,
    keywords: &'static [&'static str],
    companion_domains: &'static [&'static str],
    subsystems: [SubsystemSeed; 10],
    jargon: &'static [TermSeed],
    gaps: &'static [TermSeed],
}

const FACET_MATRIX: &[(&str, EntryKind, EntryPriority, &str, &str)] = &[
    ("Boundary Input Clamping", EntryKind::Gap, EntryPriority::P0, "Unbounded or malformed inputs cross subsystem boundaries without saturation or rejection.", "Enforce explicit min/max bounds and typed validation at subsystem entry."),
    ("Deterministic State Transition", EntryKind::Invariant, EntryPriority::P0, "Same input state and event sequence must always yield the exact same next state.", "Eliminate hidden wall-clock or unordered-map nondeterminism in state updates."),
    ("Fail-Closed Error Path", EntryKind::Gap, EntryPriority::P0, "Partial failures silently degrade into corrupted state or fake success instead of halting cleanly.", "Return typed errors and preserve prior valid state on every error branch."),
    ("Revision & Stale-Write Fencing", EntryKind::Invariant, EntryPriority::P0, "Concurrent or delayed updates overwrite newer state because no monotonic revision token is checked.", "Require optimistic revision or generation tokens on every mutating action."),
    ("Idempotent Retry Contract", EntryKind::Invariant, EntryPriority::P1, "Replaying the same command or request duplicates side effects or corrupts counters.", "Key mutations by deterministic operation ID so retries converge safely."),
    ("Cold-Start & Empty-State Ergonomics", EntryKind::Gap, EntryPriority::P1, "First-run or zero-record state crashes, renders blank space, or hides next steps.", "Design explicit zero-data states with deterministic defaults and recovery actions."),
    ("Rollback & Checkpoint Atomicity", EntryKind::Oracle, EntryPriority::P0, "Failed multi-step mutations leave half-written files or orphaned records behind.", "Snapshot pre-mutation state and verify atomic rollback restores exact prior bytes."),
    ("Golden Artifact Regression Proof", EntryKind::Oracle, EntryPriority::P0, "Unit mocks pass while real rendered output, binary artifacts, or wire payloads regress.", "Capture real runtime artifacts and diff against pinned golden anchors."),
    ("Concurrency & Race Serialization", EntryKind::Gap, EntryPriority::P0, "Parallel workers interleave read-modify-write steps on shared files or rows.", "Serialize shared mutations behind explicit locks or per-key queues and test under parallelism."),
    ("Tail Latency p99 Budget", EntryKind::Oracle, EntryPriority::P1, "Average latency looks fast while worst-case spikes stall frames or time out callers.", "Measure p99 under realistic payload size and bound per-operation work."),
    ("Memory & Allocation Ceiling", EntryKind::Gap, EntryPriority::P1, "Unbounded buffers, retained histories, or repeated clones blow up heap usage over long sessions.", "Enforce hard retention caps, streaming reads, and zero-copy slices where hot."),
    ("Negative-Space Unrequested Mutation Guard", EntryKind::Invariant, EntryPriority::P0, "Edits or runs accidentally alter untouched anchors, unrelated modules, or user files.", "Assert diff containment strictly within declared allow_paths and read-only anchors."),
    ("Schema Evolution & Backward Migration", EntryKind::Gap, EntryPriority::P1, "Persisted state breaks older files or crashes after adding new fields.", "Version every persisted schema with explicit default/migration paths and roundtrip tests."),
    ("Cache Coherence & Invalidation", EntryKind::Gap, EntryPriority::P1, "Cached indexes or computed views stay stale after underlying artifacts change.", "Key caches by content digest + mtime and invalidate atomically on mutation."),
    ("Cancellation & Timeout Cleanup", EntryKind::Gap, EntryPriority::P1, "Aborted or timed-out operations leak child processes, file locks, or half-built temp dirs.", "Bind every async/process task to a cancellation guard with deterministic Drop cleanup."),
    ("Structured Telemetry & Trace Correlation", EntryKind::Oracle, EntryPriority::P2, "Failures cannot be diagnosed because spans, IDs, and error context are lost.", "Attach run_id, subsystem, and causal error payload to every structured trace event."),
    ("Trust-Boundary & Untrusted Input Isolation", EntryKind::Invariant, EntryPriority::P0, "External strings, filenames, or media URLs escape containment or inject commands/HTML.", "Canonicalize paths inside root, escape output per context, and reject traversal tokens."),
    ("Cross-Platform Path & Encoding Parity", EntryKind::Gap, EntryPriority::P1, "Backslashes, drive prefixes, CRLF endings, or non-ASCII UTF-8 break string matching.", "Normalize paths to POSIX form for matching and preserve UTF-8 safety on Windows/POSIX."),
    ("Serialization & Wire Roundtrip Fidelity", EntryKind::Oracle, EntryPriority::P1, "Fields silently drop, reorder, or coerce wrongly across JSON/SQLite/HTTP boundaries.", "Test strict encode -> decode -> equality roundtrips for every public payload type."),
    ("Resource Handle & Descriptor Lifecycle", EntryKind::Gap, EntryPriority::P2, "Open sockets, SQLite connections, or file handles accumulate until OS limits fail.", "Scope all handles to RAII guards and verify cleanup under rapid open/close loops."),
    ("Backpressure & Queue Bounding", EntryKind::Gap, EntryPriority::P2, "Producers outpace consumers, causing unbounded channel growth or OOM kills.", "Use bounded channels with explicit drop/shed policy and observable saturation metrics."),
    ("Dead-State & Soft-Lock Reachability Audit", EntryKind::Gap, EntryPriority::P1, "State machine enters a terminal or cyclical state with no valid user or agent exit.", "Enumerate every state transition and verify every non-terminal state has a recovery edge."),
    ("Observable Diff & Provenance Ledger", EntryKind::Oracle, EntryPriority::P1, "Changes cannot be traced back to which prompt revision, anchor, or run produced them.", "Record signature revision, git checkpoint SHA, and win/loss verdict on every artifact."),
    ("Hot-Path Batching & I/O Coalescing", EntryKind::Jargon, EntryPriority::P2, "Per-item disk writes or HTTP calls multiply overhead linearly with item count.", "Batch writes in single SQLite transactions and coalesce rapid UI/state updates."),
    ("Graceful Partial-Failure Degradation", EntryKind::Gap, EntryPriority::P2, "One optional adapter, media asset, or secondary sensor failing crashes the whole workflow.", "Isolate optional enrichers with bounded fallbacks while keeping critical invariants fail-closed."),
    ("Deterministic Seeding & Reproducibility", EntryKind::Invariant, EntryPriority::P1, "Runs cannot be reproduced because randomness or tie-breaking is unseeded.", "Thread explicit deterministic seeds and stable sort keys through every generator."),
    ("Versioned Conflict & Merge Detection", EntryKind::Gap, EntryPriority::P1, "Parallel branches modify overlapping files or nodes without surfacing semantic conflicts.", "Detect path and semantic overlap prior to merge and require explicit conflict resolution."),
    ("Visual Contrast & High-Density Readability", EntryKind::Oracle, EntryPriority::P1, "Dense graphs, badges, or labels overlap, clip, or vanish against dark backgrounds.", "Verify crisp visual hierarchy, spacing, truncation safety, and WCAG contrast in live screenshots."),
    ("Keyboard, Pointer & Viewport Ergonomics", EntryKind::Gap, EntryPriority::P2, "Interactive controls break under zoom, narrow screens, or keyboard-only focus navigation.", "Support wheel/button zoom, pan, fit-to-view, focus-visible rings, and responsive panels."),
    ("Media Provenance, MIME & Range Streaming", EntryKind::Gap, EntryPriority::P1, "Pinned images or reference videos fail to load, leak arbitrary host files, or cannot scrub.", "Validate allowlisted media extensions, enforce root containment, and serve proper Content-Type."),
    ("Context Window Hygiene & Rot Budgeting", EntryKind::Jargon, EntryPriority::P0, "Accumulated failed attempts and verbose logs poison model reasoning over long turns.", "Track rot score continuously and distill clean handoff packets before context degrades."),
    ("Specification-Syntax Decoupling Proof", EntryKind::Oracle, EntryPriority::P0, "Changing output syntax or target harness forces rewriting core task requirements.", "Prove identical SpecSignature compiles cleanly across Chat, XML, JSON, and Harness adapters."),
    ("Invariant Property & Counterexample Fuzzing", EntryKind::Oracle, EntryPriority::P1, "Handwritten happy-path tests miss adversarial inputs, empty strings, and extreme cardinalities.", "Test boundary inputs, duplicate suppression, and adversarial strings systematically."),
    ("Atomic Temp-Write & Crash Safety", EntryKind::Invariant, EntryPriority::P2, "Process termination mid-write truncates persisted manifests or JSON configs to zero bytes.", "Write to sibling temp files or transactional SQLite WAL commits before replacing live files."),
    ("Dependency & Surface Minimality", EntryKind::Jargon, EntryPriority::P2, "Bloated abstractions and unused shims slow builds and widen the bug surface.", "Keep module seams deep, single-responsibility, and free of dead compatibility wrappers."),
    ("End-to-End Live Seam Verification", EntryKind::Oracle, EntryPriority::P0, "Components work in isolation while real wiring between CLI, API, store, and UI fails.", "Execute a live end-to-end flow through real HTTP/CLI/browser surfaces and inspect outputs."),
];

const DOMAINS: &[DomainProfile] = &[
    DomainProfile {
        id: "game_dev_visual",
        label: "Game Dev, Visual Vibe Coding, Sprites & Combat",
        keywords: &[
            "game", "sprite", "boss", "combat", "animation", "pixel", "shader", "character",
            "vfx", "hitbox", "frame", "rig", "blender", "unreal", "godot", "unity", "roblox",
            "turnaround", "silhouette", "palette", "attack", "anim", "enemy", "level", "camera",
            "physics", "particle", "lighting", "3d", "2d", "mesh", "texture", "fps", "rpg",
        ],
        companion_domains: &["media_video_audio", "frontend_ui", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Silhouette & Turnaround Kit", role: "8-direction character proportions and readable contours", jargon_term: "Silhouette Readability Index", jargon_meaning: "Instant recognition of pose and weapon from solid black fill alone.", gap_term: "Turnaround Scale Drift", gap_meaning: "Head-to-body ratio shifts across front, side, and back sprite angles." },
            SubsystemSeed { name: "Frame Timing & Anticipation", role: "Startup, active, and recovery frame budgets for animations", jargon_term: "Anticipation-Active-Recovery Triad", jargon_meaning: "Telegraph frames before impact, lethal hit frames, and follow-through recovery.", gap_term: "Linear Timing Floatiness", gap_meaning: "Uniform frame spacing kills impact weight and telegraph clarity." },
            SubsystemSeed { name: "Hitbox & Hurtbox Geometry", role: "Collision volumes synchronized to visual attack arcs", jargon_term: "Frame-Synced Hurtbox Envelope", jargon_meaning: "Collision bounds derived directly from active strike frame geometry.", gap_term: "Phantom Reach Desync", gap_meaning: "Damage registers outside visible smear or misses through visible blade." },
            SubsystemSeed { name: "VFX Smear & Impact Juice", role: "Motion smears, hit-stop, screen shake, and ground streaks", jargon_term: "Hit-Stop Freeze Frame", jargon_meaning: "Brief 30-80ms impact pause emphasizing heavy contact momentum.", gap_term: "Chroma Key Halo Bleed", gap_meaning: "Green-screen edge spill leaves neon fringe pixels around exported sprites." },
            SubsystemSeed { name: "Palette & Value Hierarchy", role: "Foreground-vs-background value separation and ramp discipline", jargon_term: "Value-Step Contrast Separation", jargon_meaning: "Keeping characters distinctly lighter or darker than floor luminance.", gap_term: "Floor Noise Camouflage", gap_meaning: "High-frequency ground textures swallow character silhouettes during motion." },
            SubsystemSeed { name: "Sprite Sheet & Atlas Packing", role: "Uniform pivot anchors, padding, and metadata alignment", jargon_term: "Foot-Grounded Pivot Origin", jargon_meaning: "Consistent bottom-center anchor preventing vertical jitter across clips.", gap_term: "Atlas Bleed & Subpixel Crawl", gap_meaning: "Missing texel extrusion causes neighboring frame seams to flicker." },
            SubsystemSeed { name: "Combat State Machine", role: "Cancel windows, input buffering, poise, and invulnerability", jargon_term: "Input Buffer Window", jargon_meaning: "Queuing late-recovery player inputs so follow-up attacks fire on frame 1.", gap_term: "Animation Lock Soft-Stuck", gap_meaning: "Interrupted attacks fail to clear root-motion or combat-busy flags." },
            SubsystemSeed { name: "Camera Framing & Motion Feel", role: "Lookahead, trauma shake, damping, and wall-clip guards", jargon_term: "Trauma-Squared Camera Shake", jargon_meaning: "Decaying trauma scalar squared into smooth Perlin offset without nausea.", gap_term: "FPS-Dependent Damping", gap_meaning: "Lerp factor without exponential dt normalization changes feel across refresh rates." },
            SubsystemSeed { name: "Reference Tree & Variant Lineage", role: "Branching concept-to-try lineage tracking wins and regressions", jargon_term: "Anchor-Locked Variant Branch", jargon_meaning: "Child animation tries inherit pinned silhouette and palette anchors.", gap_term: "Unanchored Model Drift", gap_meaning: "Iterative prompts without pinned visual refs slowly mutate costume and anatomy." },
            SubsystemSeed { name: "Audio-Visual Impact Sync", role: "SFX pitch randomization, ducking, and frame-locked cues", jargon_term: "Frame-Zero Impact Cue", jargon_meaning: "Triggering transient SFX on exact contact frame rather than clip start.", gap_term: "Machine-Gun SFX Repetition", gap_meaning: "Identical unvaried hit sounds cause ear fatigue within seconds." },
        ],
        jargon: &[
            TermSeed { term: "Smear Frame", subsystem_idx: 3, meaning: "Intentional multi-pose motion blur drawn inside 1-2 fast swing frames.", directive: "Author explicit smear frames on high-velocity arcs rather than interpolating stiff limbs." },
            TermSeed { term: "Squash and Stretch Volume Preservation", subsystem_idx: 1, meaning: "Deforming height and width inversely so perceived mass stays constant.", directive: "Preserve pixel area during jump/slam compression frames." },
            TermSeed { term: "Overshoot and Settle", subsystem_idx: 1, meaning: "Passing the target pose slightly before rebounding into rest.", directive: "Add 2 settle frames after heavy slams so limbs do not freeze robotically." },
            TermSeed { term: "Hue-Shifted Shadow Ramp", subsystem_idx: 4, meaning: "Shifting shadows cooler and highlights warmer instead of adding black/white.", directive: "Enforce hue-shifted color ramps across all sprite variants." },
            TermSeed { term: "Coyote Time", subsystem_idx: 6, meaning: "Short grace window allowing jumps or cancels right after leaving a ledge.", directive: "Implement explicit 80-120ms grace timers decoupled from raw physics flags." },
            TermSeed { term: "I-Frame Telegraph", subsystem_idx: 6, meaning: "Visual flash or outline clearly signaling invulnerability frames.", directive: "Pair every invulnerability window with an unmistakable shader/tint indicator." },
            TermSeed { term: "Root Motion Extraction", subsystem_idx: 6, meaning: "Driving world displacement directly from animation pelvis velocity.", directive: "Eliminate foot-sliding by locking displacement to animation root delta." },
            TermSeed { term: "Premultiplied Alpha Compositing", subsystem_idx: 5, meaning: "Storing RGB multiplied by alpha to prevent dark fringes on filtering.", directive: "Export sprite sheets and VFX strips with clean premultiplied alpha." },
            TermSeed { term: "Orthographic Camera Lock", subsystem_idx: 0, meaning: "Fixed orthographic pitch and yaw so modular tiles and turnarounds align.", directive: "Lock camera projection and angle identically across every reference view." },
            TermSeed { term: "Secondary Motion Follow-Through", subsystem_idx: 1, meaning: "Hair, capes, and cloth trailing behind primary body acceleration.", directive: "Lag cape/hair motion by 2-3 frames relative to torso apex." },
        ],
        gaps: &[
            TermSeed { term: "Pixel-Grid Mixel Inconsistency", subsystem_idx: 0, meaning: "Mixing different texel densities or rotated non-integer pixels breaks art cohesion.", directive: "Enforce uniform texel density and integer grid alignment across all sprites." },
            TermSeed { term: "Unreadable Attack Telegraph", subsystem_idx: 1, meaning: "Boss attacks deal damage before players have >=200ms visual cue to react.", directive: "Require distinct high-contrast anticipation silhouette before active frames." },
            TermSeed { term: "Asymmetric Left-Right Flip Artifacts", subsystem_idx: 0, meaning: "Mirroring sprites flips lighting direction or asymmetrical armor/weapons wrongly.", directive: "Track directional light source and asymmetric gear rules per facing." },
            TermSeed { term: "Zero-Alpha Bounding Box Jitter", subsystem_idx: 5, meaning: "Auto-trimming per frame shifts sprite centers wildly during playback.", directive: "Store explicit per-frame trim offsets relative to the locked root pivot." },
            TermSeed { term: "VFX Overdraw Frame Drops", subsystem_idx: 3, meaning: "Stacking full-screen transparent particles collapses fill-rate on integrated GPUs.", directive: "Cap active particle overdraw and trim transparent bounds tightly." },
        ],
    },
    DomainProfile {
        id: "frontend_ui",
        label: "Frontend UI, Visual Canvas & Interactive Design",
        keywords: &[
            "ui", "ux", "frontend", "canvas", "visual", "vibe", "layout", "css", "html", "react",
            "web", "dashboard", "design", "figma", "node", "graph", "tree", "button", "responsive",
            "mobile", "theme", "color", "font", "scroll", "modal", "sidebar", "svg", "webgl",
            "tailwind", "component", "page", "site", "interface", "cockpit", "studio",
        ],
        companion_domains: &["realtime_collab", "media_video_audio", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Infinite Spatial Canvas", role: "Pan, zoom, world-to-screen transform matrix, and hit testing", jargon_term: "Affine Viewport Transform", jargon_meaning: "Single translate+scale matrix mapping world coordinates cleanly to screen pixels.", gap_term: "Cursor-Anchor Zoom Drift", gap_meaning: "Zooming around origin instead of pointer position throws nodes off-screen." },
            SubsystemSeed { name: "Directed Graph & Edge Routing", role: "Parent-child Bezier connectors, arrowheads, and auto-layout", jargon_term: "Cubic Bezier Port Routing", jargon_meaning: "Smooth curved edges anchored to node card exit/entry sockets with directional arrows.", gap_term: "SVG Overlay Pointer Interception", gap_meaning: "Edge SVG layer steals clicks from cards when pointer-events:none is missing." },
            SubsystemSeed { name: "Visual Hierarchy & Token System", role: "OKLCH/HSL contrast tokens, typography scale, and elevation", jargon_term: "Perceptual Contrast Token", jargon_meaning: "Color roles calibrated for legibility across panels, badges, and canvas surfaces.", gap_term: "Low-Contrast Muted Labels", gap_meaning: "Grey-on-dark metadata drops below 4.5:1 WCAG contrast on real monitors." },
            SubsystemSeed { name: "Media Card & Video Scrubbing", role: "Inline image thumbnails, HTML5 video controls, and frame pins", jargon_term: "Aspect-Locked Media Viewport", jargon_meaning: "Fixed aspect ratio containers preventing layout shift while images/videos load.", gap_term: "Layout Thrash on Media Decode", gap_meaning: "Unsized thumbnails jump node geometry and misalign SVG tree connectors." },
            SubsystemSeed { name: "Inspector & Split-Pane Workflow", role: "Contextual right-rail inspector for signatures, gaps, and scope", jargon_term: "Contextual Selection Binding", jargon_meaning: "Inspector syncs instantaneously to active canvas node without losing draft edits.", gap_term: "Stale Draft Overwrite", gap_meaning: "Polling refresh clobbers user text mid-typing inside input fields." },
            SubsystemSeed { name: "Drag-and-Drop & Direct Manipulation", role: "Pointer capture, grid snapping, and debounced persistence", jargon_term: "Pointer-Capture Drag Session", jargon_meaning: "Tracking move/up events cleanly even when cursor leaves node bounds.", gap_term: "Scale-Unadjusted Drag Delta", gap_meaning: "Moving mouse 10px at 50% zoom moves node 10px instead of 20 world units." },
            SubsystemSeed { name: "State Store & Optimistic Updates", role: "Unidirectional state sync with server persistence and rollback", jargon_term: "Optimistic Patch with Reconcile", jargon_meaning: "Updating canvas immediately on drag/pin while rolling back cleanly on API error.", gap_term: "Split-Brain DOM vs Store State", gap_meaning: "Manual DOM edits diverge from underlying data model on next render." },
            SubsystemSeed { name: "Accessibility & Keyboard Control", role: "Focus rings, ARIA roles, shortcuts, and hit-target minimums", jargon_term: "Focus-Visible Keyboard Parity", jargon_meaning: "Every interactive control reachable via keyboard with crisp focus outline.", gap_term: "Tiny Unclickable Controls", gap_meaning: "Buttons smaller than 32-44px fail ergonomics and touch targets." },
            SubsystemSeed { name: "Responsive Breakpoint Adaptation", role: "Desktop split workspace gracefully adapting to narrow viewports", jargon_term: "Intrinsic Grid Reflow", jargon_meaning: "Panels stack cleanly without horizontal overflow or hidden primary actions.", gap_term: "Horizontal Scrollbar Leak", gap_meaning: "Fixed-width inputs or code blocks blow past 100vw on smaller screens." },
            SubsystemSeed { name: "Live Visual & Console Gate", role: "Zero console errors, zero broken images, and visual screenshot audit", jargon_term: "Zero-Error Runtime Gate", jargon_meaning: "Automated headless browser check asserting 0 uncaught exceptions and 0 404 assets.", gap_term: "Silent Broken Media Thumbnail", gap_meaning: "Invalid path renders broken-image icon with no fallback or error badge." },
        ],
        jargon: &[
            TermSeed { term: "Single-RAF Frame Coalescing", subsystem_idx: 0, meaning: "Batching pointer/wheel transforms into one requestAnimationFrame per vsync.", directive: "Coalesce canvas pan/zoom DOM updates inside a single RAF callback." },
            TermSeed { term: "World-to-Screen Projection", subsystem_idx: 0, meaning: "Exact inverse math converting clientX/Y into canvas coordinates.", directive: "Compute `(client - origin - pan) / zoom` consistently for drag and drop." },
            TermSeed { term: "Auto-Layout Tree Tidy (Reingold-Tilford)", subsystem_idx: 1, meaning: "Deterministic hierarchical spacing so parent/child branches never overlap.", directive: "Provide one-click tree auto-layout arranging generations cleanly left-to-right or top-to-bottom." },
            TermSeed { term: "XSS-Safe DOM Escaping", subsystem_idx: 6, meaning: "Escaping all user strings before innerHTML or preferring textContent.", directive: "Escape every node label, prompt, and note rendered into HTML templates." },
            TermSeed { term: "Tabular Numerals (font-variant-numeric)", subsystem_idx: 2, meaning: "Fixed-width digits so live KPIs and rot scores do not jitter horizontally.", directive: "Apply monospace or tabular-nums to all counters, scores, and timestamps." },
            TermSeed { term: "Minimap / Fit-to-View Framing", subsystem_idx: 0, meaning: "Computing node bounding box to center and scale the entire tree automatically.", directive: "Include Fit-to-View button that frames all canvas nodes with comfortable padding." },
            TermSeed { term: "Side-by-Side Visual Diff Compare", subsystem_idx: 3, meaning: "Pinning anchor node next to candidate try node to judge improvements objectively.", directive: "Support selecting two nodes to compare media, wins, losses, and delta side-by-side." },
            TermSeed { term: "Zero-Layout-Shift Skeleton", subsystem_idx: 3, meaning: "Reserving exact card dimensions while media or API data loads.", directive: "Reserve fixed thumbnail heights so SVG connectors never jump after image load." },
            TermSeed { term: "Debounced Coordinate Commit", subsystem_idx: 5, meaning: "Persisting final x/y on pointerup rather than spamming PATCH every pixel.", directive: "Send one PATCH on drag end so SQLite and network stay fast." },
            TermSeed { term: "Semantic Status Badges", subsystem_idx: 2, meaning: "Distinct color + text pills for ANCHOR, WIN, IMPROVED, LOSS, EXPLORING.", directive: "Never encode node status by color alone; pair hue with crisp uppercase badge text." },
        ],
        gaps: &[
            TermSeed { term: "Orphaned Edges After Node Delete", subsystem_idx: 1, meaning: "Deleting a parent node leaves dangling parent_id pointers or invisible connectors.", directive: "Reparent or cleanly unlink child nodes when a parent node is deleted." },
            TermSeed { term: "Cycle Creation in Reference Tree", subsystem_idx: 1, meaning: "Setting a node's parent to its own descendant creates infinite layout recursion.", directive: "Reject cyclic parent assignments on both client and server." },
            TermSeed { term: "Unescaped SVG/HTML Label Injection", subsystem_idx: 6, meaning: "Prompts containing `<task_schema>` break UI markup if inserted raw.", directive: "Always escape `<`, `>`, `&`, and quotes before inserting into DOM strings." },
            TermSeed { term: "Zoom Extremes Lost-in-Space", subsystem_idx: 0, meaning: "Unclamped wheel zoom scales canvas to 0.001x or 50x with no way back.", directive: "Clamp zoom to `[0.25, 2.5]` and expose prominent Reset/Fit controls." },
            TermSeed { term: "Video Autoplay Audio Blasting", subsystem_idx: 3, meaning: "Multiple pinned video references playing unmuted audio simultaneously overwhelm users.", directive: "Default canvas video previews to `muted` with explicit user playback controls." },
        ],
    },
    DomainProfile {
        id: "ai_agents_llm",
        label: "AI Harnesses, Meta-Prompting, DSPy Signatures & Context Engineering",
        keywords: &[
            "prompt", "meta", "dspy", "signature", "translator", "translate", "harness", "agent",
            "llm", "context", "rot", "vague", "jargon", "domain", "gap", "gaps", "mcp", "tool",
            "eval", "rag", "embedding", "memory", "model", "token", "workflow", "orchestrate",
            "nuke", "checkpoint", "anchor", "delta", "scope", "claude", "codex", "omp", "agy",
        ],
        companion_domains: &["frontend_ui", "devtools_cli", "backend_distributed"],
        subsystems: [
            SubsystemSeed { name: "Declarative SpecSignature IR", role: "Typed InputField/OutputField contract decoupled from prompt syntax", jargon_term: "Specification-Syntax Separation", jargon_meaning: "Declaring typed inputs, outputs, and docstring instructions independently of wire formatting.", gap_term: "Prompt-Template Logic Coupling", gap_meaning: "Hardcoding model-specific tags inside business logic prevents adapter swapping." },
            SubsystemSeed { name: "Pluggable Harness Adapters", role: "Compiling one SpecSignature into Chat, XML, JSON, or Harness wire syntax", jargon_term: "Multi-Modal Input Slot", jargon_meaning: "Typed XML/JSON slot binding images, videos, paths, and code into one schema.", gap_term: "Cross-Harness Drift", gap_meaning: "Same task behaves wildly differently across omp, claude, codex, and agy." },
            SubsystemSeed { name: "Meta-Prompting Functor", role: "Example-agnostic structural decomposition mapping tasks to prompt scaffolds", jargon_term: "Compositional Task Functor", jargon_meaning: "Mapping composite tasks into modular prompt sub-structures without brittle few-shot bloat.", gap_term: "Few-Shot Token Bloat", gap_meaning: "Stuffing concrete examples wastes context window and overfits narrow surface patterns." },
            SubsystemSeed { name: "Recursive Writer-Monad Refiner", role: "Multi-pass prompt refinement with full auditable edit trace", jargon_term: "Monadic Edit-Script Trace", jargon_meaning: "Accumulating every refinement step linearly so operators see exact transformations.", gap_term: "Black-Box Prompt Rewrite", gap_meaning: "Silent prompt mutation hides dropped requirements or invented constraints." },
            SubsystemSeed { name: "Domain Ontology & 500-Gap Expander", role: "Mapping fuzzy user shorthand to 500 concrete domain terms, gaps, and subsystems", jargon_term: "Negative-Space Gap Enumeration", jargon_meaning: "Surfacing failure modes and invariants the operator never knew to ask for.", gap_term: "Shallow 5-Bullet Checklist", gap_meaning: "Generic high-level advice misses subsystem-specific failure cliffs." },
            SubsystemSeed { name: "Visual & Video Reference Grounding", role: "Pinning concrete image/video anchors into multi-modal slots", jargon_term: "Visual Anchor Pinning", jargon_meaning: "Binding immutable target images/videos so the model stops wandering in the wilderness.", gap_term: "Text-Only Visual Hallucination", gap_meaning: "Describing art or UI purely in text causes compounding style drift each iteration." },
            SubsystemSeed { name: "Anchor + Delta Scope Guard", role: "Enforcing read-only anchors, allow_paths, forbid_paths, and line budgets", jargon_term: "Bounded Delta Contract", jargon_meaning: "Expressing every run as a surgical diff against locked immutable anchors.", gap_term: "Unbounded Codebase Collateral Damage", gap_meaning: "Agent refactors working core modules while attempting a small localized tweak." },
            SubsystemSeed { name: "Context-Rot Telemetry & Nuker", role: "Scoring context degradation and respawning clean-slate handoff threads", jargon_term: "Zero-Rot Handoff Packet", jargon_meaning: "Distilling signature, anchors, wins/losses, and next delta into a pristine context window.", gap_term: "Rotten Context Thrashing", gap_meaning: "Repeating failed tool traces in long histories traps the model in looping mistakes." },
            SubsystemSeed { name: "Pre-Parallel Git Checkpointing", role: "Capturing immutable git refs before concurrent worktree runs", jargon_term: "Non-Destructive Stash-Tree Ref", jargon_meaning: "Snapshotting dirty working tree + HEAD to a custom git ref without touching user index.", gap_term: "Irreversible Parallel Run Clobber", gap_meaning: "Concurrent agent branches leave broken merges with no one-click restore point." },
            SubsystemSeed { name: "Real-Artifact Verification Loop", role: "Proving every translated spec against executable tests and live runtime checks", jargon_term: "Executable Acceptance Oracle", jargon_meaning: "Deterministic pass/fail command or visual check proving the translated goal actually works.", gap_term: "Unverified Self-Reported Success", gap_meaning: "Agent declares completion from text reasoning without running real proofs." },
        ],
        jargon: &[
            TermSeed { term: "Signature Immutability by Copy", subsystem_idx: 0, meaning: "Returning a cloned Signature on every mutation so candidate optimizers never clobber shared state.", directive: "Implement with_instructions/with_updated_field as pure copy-on-write methods." },
            TermSeed { term: "Field-Order Prompt Sensitivity", subsystem_idx: 0, meaning: "Input-then-output declaration order directly shapes autoregressive LM reasoning quality.", directive: "Preserve exact field declaration order across serialization and adapter rendering." },
            TermSeed { term: "Inert Field Names Under Optimization", subsystem_idx: 0, meaning: "Optimizers may rewrite instructions but must never rename public input/output field identifiers.", directive: "Lock field names as stable API identifiers while allowing instruction refinement." },
            TermSeed { term: "GEPA Reflective Prompt Evolution", subsystem_idx: 3, meaning: "Evolving instructions from structured execution failure traces rather than blind sampling.", directive: "Feed win/loss/improvement feedback from canvas nodes back into signature instructions." },
            TermSeed { term: "Dual String-and-Struct Signature API", subsystem_idx: 0, meaning: "Supporting both concise `a, b -> c` shorthand and rich typed struct specs on one IR.", directive: "Parse string shorthand directly into the canonical SpecSignature type." },
            TermSeed { term: "Vague-Prompt Shorthand Classifier", subsystem_idx: 2, meaning: "Deterministic detection of under-specified prompts lacking target files, terms, or oracles.", directive: "Auto-trigger Meta-Prompt Translator whenever vague prompts enter CLI or Studio." },
            TermSeed { term: "Win/Loss/Improvement Lineage Ledger", subsystem_idx: 5, meaning: "Recording what worked and what regressed on each try node so future contexts avoid repeat losses.", directive: "Include distilled wins and forbidden regressions in every fresh handoff packet." },
            TermSeed { term: "Hook-Enforced Scope Containment", subsystem_idx: 6, meaning: "Blocking out-of-scope file writes at the tool-call hook boundary before bytes hit disk.", directive: "Enforce ScopeContract inside omp/claude PreToolUse hooks fail-closed." },
            TermSeed { term: "Context Saturation & Thrash Index", subsystem_idx: 7, meaning: "Composite 0-100 rot score weighting turn count, tokens, gate failures, and drift.", directive: "Surface rot score visually and recommend nuke-and-respawn above threshold 70." },
            TermSeed { term: "Multi-Modal Task Schema XML", subsystem_idx: 1, meaning: "Type-theory-grounded XML `<task_schema>` declaring MIME-typed visual/video/text slots.", directive: "Bind pinned canvas images and videos into explicit `<visual_anchor>` XML slots." },
        ],
        gaps: &[
            TermSeed { term: "Bypassed Translation on Frontdoor CLI", subsystem_idx: 2, meaning: "Typing `deepmode \"make it better\"` sends raw vague prose directly to the harness.", directive: "Auto-invoke translator in frontdoor/run unless `--no-translate` is passed." },
            TermSeed { term: "Duplicate or Generic Filler Gaps", subsystem_idx: 4, meaning: "Repeating boilerplate phrases with numbered suffixes fakes a 500-item catalog.", directive: "Enforce strict canonical uniqueness across all 500 domain entries via automated tests." },
            TermSeed { term: "Context Bloat From Inline 500-Item Dump", subsystem_idx: 4, meaning: "Pasting all 500 full entries inline consumes 40k tokens before work begins.", directive: "Inline top P0 subsystems/jargon/gaps and persist full 500-item JSON catalog to `.scratch/translator/`." },
            TermSeed { term: "Dirty Tree Lost Before Parallel Arena", subsystem_idx: 8, meaning: "Starting parallel candidates without snapshotting uncommitted edits risks silent data loss.", directive: "Create an immutable `refs/deepmodebot/checkpoints/...` snapshot before spawning worktrees." },
            TermSeed { term: "Advisory-Only Scope Constraints", subsystem_idx: 6, meaning: "Putting allow_paths only in prompt text lets distracted models still edit locked anchors.", directive: "Enforce ScopeContract deterministically inside native Rust write-tool hooks." },
        ],
    },
    DomainProfile {
        id: "backend_distributed",
        label: "Backend APIs, Storage & Distributed Systems",
        keywords: &[
            "api", "backend", "server", "database", "sql", "sqlite", "postgres", "redis", "queue",
            "worker", "microservice", "grpc", "rest", "http", "endpoint", "auth", "cache",
            "transaction", "migration", "webhook", "rate", "latency", "scale", "distributed",
            "axum", "fastapi", "express", "tokio", "sync", "async", "lock", "cron",
        ],
        companion_domains: &["security_devsecops", "systems_perf", "devtools_cli"],
        subsystems: [
            SubsystemSeed { name: "HTTP Routing & Contract Layer", role: "Typed request decoding, status codes, and payload size caps", jargon_term: "Strict Schema Ingress", jargon_meaning: "Rejecting unknown or oversized fields at the edge before touching business logic.", gap_term: "Unbounded Request Body OOM", gap_meaning: "Reading arbitrary body bytes without caps lets one request exhaust server RAM." },
            SubsystemSeed { name: "Transactional Storage & WAL", role: "ACID writes, foreign keys, busy timeouts, and indexed queries", jargon_term: "WAL-Mode Busy-Timeout Isolation", jargon_meaning: "Concurrent readers alongside serialized transactional writers without SQLITE_BUSY drops.", gap_term: "N+1 Query Explosion", gap_meaning: "Fetching child rows per parent inside loops stalls endpoints exponentially." },
            SubsystemSeed { name: "Concurrency & Locking Discipline", role: "Per-key locks, lock ordering, and non-blocking async boundaries", jargon_term: "Async-Safe Lock Partitioning", jargon_meaning: "Never holding std::sync mutexes across `.await` points.", gap_term: "Cross-Await Mutex Deadlock", gap_meaning: "Blocking a Tokio worker thread on a held lock starves the entire runtime." },
            SubsystemSeed { name: "Idempotency & Retry Engine", role: "Deduplication keys, exponential backoff, and jitter", jargon_term: "Idempotency Key Ledger", jargon_meaning: "Returning stored result for duplicate client retry keys instead of re-executing.", gap_term: "Thundering Herd Retry Storm", gap_meaning: "Synchronized unjittered retries amplify downstream outages." },
            SubsystemSeed { name: "Caching & Invalidation Layer", role: "Bounded LRU/TTL caches with versioned keys", jargon_term: "Single-Flight Cache Fill", jargon_meaning: "Coalescing concurrent misses for one key into a single backend computation.", gap_term: "Unbounded Map Memory Leak", gap_meaning: "In-memory HashMaps without eviction grow monotonically until OOM." },
            SubsystemSeed { name: "Background Job & Queue Runtime", role: "Bounded semaphores, cancellation tokens, and dead-letter logs", jargon_term: "Semaphore-Bounded Fan-Out", jargon_meaning: "Capping concurrent worker tasks so CPU and I/O remain predictable.", gap_term: "Orphaned Zombie Worker Task", gap_meaning: "Cancelled requests leave background tasks mutating state indefinitely." },
            SubsystemSeed { name: "Observability & FTS5 Trace Store", role: "Structured spans, latency histograms, and full-text search", jargon_term: "Causal Trace Propagation", jargon_meaning: "Linking parent request, sub-runs, and gate verdicts under one trace_id.", gap_term: "Swallowed Silent Background Error", gap_meaning: "Discarding `let _ =` errors inside spawned tasks hides production failures." },
            SubsystemSeed { name: "Schema Migration & Compatibility", role: "Additive idempotent migrations and zero-downtime upgrades", jargon_term: "Expand-and-Contract Migration", jargon_meaning: "Deploying backward-compatible schema additions before removing legacy columns.", gap_term: "Destructive Startup Migration", gap_meaning: "Dropping or rewriting tables without backup corrupts live user databases." },
            SubsystemSeed { name: "Webhook & Event Streaming", role: "SSE/WebSocket fan-out, replay protection, and signature checks", jargon_term: "Bounded Broadcast Lag Recovery", jargon_meaning: "Handling slow SSE subscribers without stalling fast peers.", gap_term: "Replay Attack Acceptance", gap_meaning: "Accepting stale signed webhooks without nonce/timestamp windows." },
            SubsystemSeed { name: "Graceful Shutdown & Checkpoint", role: "Draining in-flight requests and flushing WAL cleanly", jargon_term: "Graceful Drain Barrier", jargon_meaning: "Stopping new ingress while letting active transactions commit cleanly.", gap_term: "Mid-Transaction Hard Kill", gap_meaning: "Leaving partial disk artifacts when daemon restarts under load." },
        ],
        jargon: &[
            TermSeed { term: "Optimistic Concurrency Control", subsystem_idx: 1, meaning: "Checking version/ETag on update instead of holding long database locks.", directive: "Reject stale writes with HTTP 409 Conflict when revision mismatches." },
            TermSeed { term: "Circuit Breaker Half-Open Probe", subsystem_idx: 3, meaning: "Failing fast during upstream outage and probing recovery gradually.", directive: "Trip circuit breaker after repeated upstream timeouts." },
            TermSeed { term: "Cursor-Based Keyset Pagination", subsystem_idx: 1, meaning: "Paging by indexed `(timestamp, id)` tuple instead of slow `OFFSET`.", directive: "Use stable keyset cursors for all list endpoints." },
            TermSeed { term: "Read-Your-Writes Consistency", subsystem_idx: 4, meaning: "Guaranteeing a client immediately observes its own committed mutation.", directive: "Invalidate or write-through caches before returning 200/201." },
            TermSeed { term: "Structured Error Envelope", subsystem_idx: 0, meaning: "Consistent JSON `{error, code, details}` across every 4xx/5xx route.", directive: "Return machine-readable JSON errors on every failure path." },
        ],
        gaps: &[
            TermSeed { term: "Path Traversal in File Endpoints", subsystem_idx: 0, meaning: "Serving `../../etc/passwd` or symlink escapes through media/file routes.", directive: "Canonicalize every file path and verify strict prefix inside root." },
            TermSeed { term: "SQLite Lock Contention Under Burst", subsystem_idx: 1, meaning: "Missing WAL or busy_timeout causes spurious write failures under parallel requests.", directive: "Enable WAL, foreign_keys, and 5000ms busy_timeout on every connection." },
            TermSeed { term: "Missing Request Timeouts", subsystem_idx: 3, meaning: "Outbound HTTP or child process calls hang indefinitely without deadlines.", directive: "Wrap every external call in an explicit finite timeout." },
        ],
    },
    DomainProfile {
        id: "security_devsecops",
        label: "Security, Containment, Auth & DevSecOps",
        keywords: &[
            "security", "auth", "oauth", "jwt", "secret", "encrypt", "sandbox", "guard", "policy",
            "permission", "rbac", "xss", "csrf", "ssrf", "sqli", "docker", "k8s", "ci", "cd",
            "audit", "vulnerability", "cve", "contain", "firewall", "token", "sign", "tls",
        ],
        companion_domains: &["backend_distributed", "devtools_cli", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Path & Filesystem Containment", role: "Canonical root enforcement and symlink-escape rejection", jargon_term: "Canonical Prefix Jail", jargon_meaning: "Resolving real paths before validating ancestry inside the project root.", gap_term: "Symlink Escape Bypass", gap_meaning: "Lexical `starts_with` checks pass while symlinks write outside root." },
            SubsystemSeed { name: "AuthN, AuthZ & Token Hygiene", role: "Least-privilege scopes, loopback checks, and bearer validation", jargon_term: "Constant-Time Token Comparison", jargon_meaning: "Comparing auth secrets without timing side-channels.", gap_term: "Wildcard CORS Credential Leak", gap_meaning: "Allowing arbitrary origins to call local control-plane mutation endpoints." },
            SubsystemSeed { name: "Secret Redaction & Scanning", role: "Zero secret leakage in logs, traces, diffs, and prompts", jargon_term: "Ingress Secret Scrubbing", jargon_meaning: "Masking bearer tokens and API keys before writing SQLite traces.", gap_term: "Trace Log Credential Exposure", gap_meaning: "Raw environment dumps or headers persist secrets into searchable FTS5 logs." },
            SubsystemSeed { name: "Command & Injection Guards", role: "Argument-array exec without shell interpolation", jargon_term: "Argv-Only Subprocess Dispatch", jargon_meaning: "Invoking binaries with discrete arg vectors so metacharacters never execute.", gap_term: "Shell Metacharacter Injection", gap_meaning: "Interpolating untrusted filenames or branches into `sh -c` strings." },
            SubsystemSeed { name: "Policy & Rule Ledger", role: "Owner-approved immutable guardrails and tamper checks", jargon_term: "Fail-Closed Policy Gate", jargon_meaning: "Denying ambiguous or unparseable payloads instead of defaulting to allow.", gap_term: "Parser-Mismatch Bypass", gap_meaning: "Malformed edit payloads slip past hook checks when targets fail to parse." },
            SubsystemSeed { name: "Supply Chain & Binary Provenance", role: "Pinned dependencies, lockfiles, and digest verification", jargon_term: "Deterministic Lockfile Pinning", jargon_meaning: "Verifying exact dependency hashes across local and CI builds.", gap_term: "Unpinned Remote Script Execution", gap_meaning: "Pulling mutable remote URLs at runtime breaks reproducibility and security." },
            SubsystemSeed { name: "Sandbox & Worktree Isolation", role: "Isolating untrusted or parallel runs from main checkout", jargon_term: "Ephemeral Worktree Sandbox", jargon_meaning: "Running candidate agents in disposable git worktrees with explicit merge gates.", gap_term: "Shared Working-Tree Pollution", gap_meaning: "Failed experiments leave untracked junk or broken configs in main repo." },
            SubsystemSeed { name: "SSRF & Network Egress Control", role: "Validating URLs, schemes, and private-IP boundaries", jargon_term: "Allowlisted Scheme Validation", jargon_meaning: "Permitting only safe `http`/`https`/local-contained URLs for media fetches.", gap_term: "Internal Metadata SSRF", gap_meaning: "Fetching user-supplied `file://` or loopback cloud metadata URLs." },
            SubsystemSeed { name: "Audit Trail & Forensic Logging", role: "Append-only records of rule decisions, rollbacks, and approvals", jargon_term: "Tamper-Evident Decision Log", jargon_meaning: "Recording timestamped actor, target, and verdict for every sensitive action.", gap_term: "Silent Guard Override", gap_meaning: "Bypassing checks without emitting an auditable receipt." },
            SubsystemSeed { name: "XSS & Content-Security Hardening", role: "Strict Content-Type, escaping, and script-free user payloads", jargon_term: "Context-Aware Output Encoding", jargon_meaning: "Escaping HTML, attribute, and JSON contexts independently.", gap_term: "SVG Script Execution", gap_meaning: "Serving untrusted SVG uploads inline with executable `<script>` tags." },
        ],
        jargon: &[
            TermSeed { term: "Principle of Least Privilege", subsystem_idx: 1, meaning: "Granting each worker only the exact files and tools required for its slice.", directive: "Bind every worker to explicit ScopeContract allow_paths." },
            TermSeed { term: "Defense in Depth", subsystem_idx: 4, meaning: "Enforcing invariants at UI, API, hook, and git layers simultaneously.", directive: "Never rely solely on prompt instructions when a hook can enforce fail-closed." },
            TermSeed { term: "Content-Type Sniffing Prevention", subsystem_idx: 9, meaning: "Sending `X-Content-Type-Options: nosniff` on served media.", directive: "Set explicit safe MIME types and `nosniff` on canvas media responses." },
        ],
        gaps: &[
            TermSeed { term: "Argument Flag Injection (`--`)", subsystem_idx: 3, meaning: "User values starting with `-` parsed as git CLI flags.", directive: "Always separate positional paths/refs with `--` or reject leading `-`." },
            TermSeed { term: "Race-Condition TOCTOU File Check", subsystem_idx: 0, meaning: "Path swaps between validation and open call.", directive: "Canonicalize and validate paths immediately prior to read/write." },
        ],
    },
    DomainProfile {
        id: "media_video_audio",
        label: "Media, Video References, Audio & Motion Graphics",
        keywords: &[
            "video", "image", "audio", "mp4", "webm", "png", "gif", "ffmpeg", "motion", "render",
            "frame", "clip", "timeline", "scrub", "thumbnail", "poster", "sound", "music", "sfx",
            "codec", "remotion", "blender", "capture", "record", "stream", "media", "upload",
        ],
        companion_domains: &["game_dev_visual", "frontend_ui", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Media Ingestion & Validation", role: "Safe image/video upload, size caps, and magic-byte/ext checks", jargon_term: "Allowlisted Media Container", jargon_meaning: "Accepting only verified safe image/video formats with strict byte limits.", gap_term: "Oversized Raw Upload Freeze", gap_meaning: "Inlining 100MB base64 videos crashes browser tab memory." },
            SubsystemSeed { name: "Byte-Range Video Streaming", role: "HTTP 206 Partial Content for smooth video scrubbing", jargon_term: "RFC-7233 Range Seeking", jargon_meaning: "Serving requested byte slices so `<video>` seeks immediately to pinned timestamps.", gap_term: "Unseekable Full-Download Video", gap_meaning: "Missing `Accept-Ranges` forces browsers to download entire MP4 before scrubbing." },
            SubsystemSeed { name: "Timestamp & Keyframe Pinning", role: "Locking exact second/frame references inside video clips", jargon_term: "Keyframe Anchor Bookmark", jargon_meaning: "Pinning exact `timestamp_sec` so agents inspect the exact motion moment.", gap_term: "Whole-Video Ambiguity", gap_meaning: "Referencing a 60s video without timestamp leaves agents guessing which 2s matter." },
            SubsystemSeed { name: "Thumbnail & Poster Pipeline", role: "Crisp preview rendering for rapid visual tree scanning", jargon_term: "Non-Blocking Poster Preview", jargon_meaning: "Showing instant visual frames before video playback starts.", gap_term: "Blank Black Video Box", gap_meaning: "Unloaded video cards show solid black rectangles with zero visual signal." },
            SubsystemSeed { name: "Color Space & Gamma Fidelity", role: "sRGB consistency across captures, previews, and exports", jargon_term: "sRGB Transfer Consistency", jargon_meaning: "Preventing washed-out or crushed darks between source and web preview.", gap_term: "Gamma Shift Regression", gap_meaning: "Screenshots look duller than source video due to mismatched color tags." },
            SubsystemSeed { name: "Frame-Rate & Determinism", role: "Fixed-FPS sampling and pure `f(t)` timeline rendering", jargon_term: "Pure `f(t)` Timeline Function", jargon_meaning: "Any frame at time `t` renders identically regardless of render order.", gap_term: "Variable-Framerate Audio Desync", gap_meaning: "Dropped capture frames drift video ahead of SFX cues." },
            SubsystemSeed { name: "Multi-Modal Slot Binding", role: "Wiring pinned image/video files into `<task_schema>` slots", jargon_term: "Typed Media Reference Slot", jargon_meaning: "Passing canonical local path, MIME type, timestamp, and notes to the harness.", gap_term: "Dead Localhost Path Reference", gap_meaning: "Storing ephemeral blob URLs that break immediately after page reload." },
            SubsystemSeed { name: "Side-by-Side Playback Sync", role: "Comparing anchor reference clip against generated candidate clip", jargon_term: "Synchronized A/B Scrubbing", jargon_meaning: "Stepping anchor and candidate clips together to expose timing drift.", gap_term: "Memory-Only Visual Comparison", gap_meaning: "Flipping between distant tabs hides subtle silhouette or timing regressions." },
            SubsystemSeed { name: "Audio Loudness & Mute Discipline", role: "LUFS targets and muted-by-default studio previews", jargon_term: "Default-Muted Canvas Policy", jargon_meaning: "Keeping embedded video cards muted until explicitly unmuted by user.", gap_term: "Competing Audio Chaos", gap_meaning: "Multiple looped reference clips play overlapping audio tracks." },
            SubsystemSeed { name: "Media Storage & Pruning", role: "Contained `.scratch/canvas-media/` lifecycle and deduplication", jargon_term: "Content-Addressed Media Cache", jargon_meaning: "Hashing uploaded bytes so duplicate pins reuse one file on disk.", gap_term: "Unbounded Media Disk Growth", gap_meaning: "Deleting canvas nodes without pruning orphan uploads fills disk." },
        ],
        jargon: &[
            TermSeed { term: "Content-Type MIME Precision", subsystem_idx: 1, meaning: "Mapping `.mp4`, `.webm`, `.mov`, `.png`, `.webp`, `.gif` to exact RFC MIME strings.", directive: "Serve accurate MIME headers for every supported image and video extension." },
            TermSeed { term: "Aspect-Ratio Containment (`object-fit: contain`)", subsystem_idx: 3, meaning: "Displaying full sprite sheets or widescreen clips without cropping edges.", directive: "Use `object-fit: contain` on reference cards so limbs and HUD margins stay visible." },
            TermSeed { term: "Data-URI Upload Bridge", subsystem_idx: 0, meaning: "Decoding browser file drops into persistent disk files served via contained URL.", directive: "Persist dropped images/videos to `.scratch/canvas-media/` instead of ephemeral `blob:` URLs." },
        ],
        gaps: &[
            TermSeed { term: "Ephemeral `blob:` URL Persistence Bug", subsystem_idx: 6, meaning: "Saving browser `URL.createObjectURL` strings breaks all thumbnails on reload.", directive: "Upload bytes to Studio media endpoint and store stable server URLs." },
            TermSeed { term: "Zero-Byte Corrupt Media Upload", subsystem_idx: 0, meaning: "Accepting empty files creates broken reference nodes on the canvas.", directive: "Reject empty or oversized uploads with clear 400 errors." },
        ],
    },
    DomainProfile {
        id: "devtools_cli",
        label: "Developer Tools, CLI, Git Worktrees & Build Automation",
        keywords: &[
            "cli", "command", "git", "worktree", "checkpoint", "rollback", "diff", "commit",
            "branch", "hook", "lint", "test", "cargo", "rust", "build", "script", "terminal",
            "tui", "devex", "binary", "flag", "stdin", "stdout", "json", "exit", "parallel",
        ],
        companion_domains: &["ai_agents_llm", "security_devsecops", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Frontdoor Command & Shorthand Dispatch", role: "Distinguishing subcommands, flags, and natural-language prompts", jargon_term: "Ambiguity-Free Frontdoor Parser", jargon_meaning: "Cleanly routing `deepmode \"<vague>\"` while rejecting typos on single flags.", gap_term: "Silent Flag Misinterpretation", gap_meaning: "Treating an unknown flag as part of the prompt text." },
            SubsystemSeed { name: "Dual Human & `--json` Output Contract", role: "Readable terminal digests plus strict machine-parseable JSON", jargon_term: "Stdout-JSON / Stderr-Progress Split", jargon_meaning: "Keeping stdout pure JSON under `--json` while streaming progress to stderr.", gap_term: "Polluted JSON Stdout", gap_meaning: "Printing banners to stdout breaks downstream `jq` or agent parsers." },
            SubsystemSeed { name: "Git Checkpoint & Ref Management", role: "Non-destructive `refs/deepmodebot/checkpoints/*` snapshots and rollbacks", jargon_term: "Stash-Create Tree Snapshot", jargon_meaning: "Capturing working tree + index + HEAD into a commit object without altering branch state.", gap_term: "Dirty-Index Checkpoint Destruction", gap_meaning: "Running `git add -A && git commit` on user's live branch pollutes git history." },
            SubsystemSeed { name: "Parallel Worktree Isolation", role: "Spawning independent worktrees per candidate with clean teardown", jargon_term: "Isolated Candidate Worktree", jargon_meaning: "Each parallel agent edits its own worktree branched from the pinned base checkpoint.", gap_term: "Windows File-Lock Teardown Failure", gap_meaning: "Open handles prevent worktree cleanup if processes are not terminated first." },
            SubsystemSeed { name: "Exit-Code Semantics", role: "Consistent `0` success, `1` gate/check failure, `2` usage error", jargon_term: "Deterministic Exit Taxonomy", jargon_meaning: "Scripts distinguish usage mistakes from failing proofs via exit code.", gap_term: "Zero-Exit Error Swallowing", gap_meaning: "Printing error message while exiting 0 tricks CI into passing." },
            SubsystemSeed { name: "Hook Latency Budget", role: "Sub-15ms PreToolUse native Rust hook execution", jargon_term: "Zero-Subprocess Native Hook", jargon_meaning: "Evaluating containment and ScopeContract in-process without spawning Python/Node.", gap_term: "Hook-Induced Turn Lag", gap_meaning: "Slow disk walks on every tool call add seconds of friction per turn." },
            SubsystemSeed { name: "Cross-Platform Shell & Path Handling", role: "Windows backslashes, UNC prefixes, and POSIX parity", jargon_term: "UNC Namespace Stripping", jargon_meaning: "Removing `\\\\?\\` prefixes so path comparisons and UI links work reliably.", gap_term: "Case-Sensitivity Path Mismatch", gap_meaning: "Comparing `C:\\Users` against `c:/users` fails literal string equality on Windows." },
            SubsystemSeed { name: "Stdin Streaming & Payload Caps", role: "Reading `--stdin` safely with bounded maximum bytes", jargon_term: "Capped Stream Reader", jargon_meaning: "Preventing infinite pipes from exhausting CLI memory.", gap_term: "Hung Interactive Stdin Read", gap_meaning: "Reading stdin unconditionally when neither `--stdin` nor pipe was requested." },
            SubsystemSeed { name: "Diagnostic Actionability", role: "Every block/error names the exact violated rule and fix command", jargon_term: "Remediation-Paired Error", jargon_meaning: "Telling the operator/agent which anchor or glob blocked the write and how to resolve it.", gap_term: "Opaque Permission Denied", gap_meaning: "Generic failure strings force blind retries and thrashing." },
            SubsystemSeed { name: "Zero-Drift Help & Docs Parity", role: "CLI `--help`, subcommand router, and completions always aligned", jargon_term: "Single-Source Command Registry", jargon_meaning: "Every implemented subcommand appears accurately in help text.", gap_term: "Ghost Undocumented Subcommand", gap_meaning: "Shipping a feature nobody can discover via `--help`." },
        ],
        jargon: &[
            TermSeed { term: "Atomic Git Ref Update (`git update-ref`)", subsystem_idx: 2, meaning: "Pointing a custom ref directly at a snapshot commit without touching HEAD.", directive: "Use `git update-ref refs/deepmodebot/checkpoints/...` for pre-parallel safety snapshots." },
            TermSeed { term: "Dry-Run Preview Plan", subsystem_idx: 0, meaning: "Returning resolved harness, translated prompt, and scope without mutating repo.", directive: "Surface translated signature and 500-gap summary inside `--dry-run --json`." },
        ],
        gaps: &[
            TermSeed { term: "Uncommitted Untracked Files Missed by `stash create`", subsystem_idx: 2, meaning: "Plain `git stash create` ignores untracked files unless indexed in a temp index.", directive: "Record base HEAD + dirty snapshot ref cleanly and report dirty status explicitly." },
        ],
    },
    DomainProfile {
        id: "data_ml",
        label: "Data Pipelines, ML Training, Retrieval & Evaluation",
        keywords: &[
            "data", "ml", "train", "dataset", "eval", "metric", "benchmark", "pipeline", "etl",
            "vector", "search", "fts", "index", "pytorch", "cuda", "gpu", "inference", "quantize",
            "classifier", "regression", "analytics", "feature", "warehouse", "parquet",
        ],
        companion_domains: &["ai_agents_llm", "backend_distributed", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Dataset Versioning & Splits", role: "Leak-free train/val/test partitions with content hashes", jargon_term: "Zero-Leakage Holdout Split", jargon_meaning: "Keeping evaluation examples strictly isolated from prompt/model optimization.", gap_term: "Train-Test Contamination", gap_meaning: "Optimizing on evaluation items inflates metrics while real generalization collapses." },
            SubsystemSeed { name: "Metric & Oracle Calibration", role: "Deterministic grading functions aligned with human taste", jargon_term: "Calibrated Acceptance Metric", jargon_meaning: "Scoring functions verified against known wins and known failures.", gap_term: "Goodhart Proxy Gaming", gap_meaning: "Optimizer games superficial score while actual output quality degrades." },
            SubsystemSeed { name: "Ingestion & Normalization", role: "Schema validation, deduplication, and null/outlier handling", jargon_term: "Canonical Deduplication Key", jargon_meaning: "Normalizing casing/whitespace before hashing so near-duplicates cannot slip in.", gap_term: "Silent NaN Propagation", gap_meaning: "Missing values silently poison aggregates or ranking scores." },
            SubsystemSeed { name: "Indexing & Hybrid Retrieval", role: "BM25/FTS5 lexical + semantic scoring with deterministic tie-breaks", jargon_term: "Reciprocal Rank Fusion", jargon_meaning: "Blending lexical and semantic ranked lists robustly without fragile weight tuning.", gap_term: "Stopword Query Collapse", gap_meaning: "Common filler words outscore domain-specific technical terms." },
            SubsystemSeed { name: "Experiment & Run Tracking", role: "Comparing prompt revisions, models, latency, and win rate", jargon_term: "Paired A/B Experiment Matrix", jargon_meaning: "Running candidate revisions on identical inputs under identical evaluators.", gap_term: "Uncontrolled Confounded Comparison", gap_meaning: "Changing prompt, model, and inputs at once makes regressions unattributable." },
            SubsystemSeed { name: "Serving & Batch Throughput", role: "Bounded concurrency, caching, and latency SLOs", jargon_term: "Deterministic Response Cache", jargon_meaning: "Caching pure inference calls by `(signature_hash, input_hash)`.", gap_term: "Cold-Start Timeout Spike", gap_meaning: "First inference exceeds client deadline while models warm up." },
            SubsystemSeed { name: "Drift & Quality Monitoring", role: "Tracking win/loss ratios and distribution shifts over time", jargon_term: "Rolling Win-Rate Telemetry", jargon_meaning: "Alerting immediately when candidate loss rate climbs across iterations.", gap_term: "Silent Quality Decay", gap_meaning: "Upstream model updates degrade output structure unnoticed." },
            SubsystemSeed { name: "Feature & Context Extraction", role: "Structured typed extraction with Pydantic/Serde validation", jargon_term: "Schema-Coerced Extraction", jargon_meaning: "Parsing structured fields with repair fallback and strict validation.", gap_term: "Unstructured Prose Parsing Fragility", gap_meaning: "Regexes over freeform text break whenever phrasing varies." },
            SubsystemSeed { name: "Optimizer Loop & Budget Guard", role: "Bounding trials, token spend, and plateau early-stopping", jargon_term: "Patience Early-Stopping", jargon_meaning: "Halting optimization when N rounds yield zero metric improvement.", gap_term: "Runaway Optimization Spend", gap_meaning: "Unbounded search loops burn quota chasing noise." },
            SubsystemSeed { name: "Reproducible Artifact Export", role: "Saving full state, seeds, and lineage alongside outputs", jargon_term: "Self-Contained Run Bundle", jargon_meaning: "Exporting signature state, metrics, and inputs together for replay.", gap_term: "Unreproducible Best Run", gap_meaning: "Winning result cannot be regenerated because instructions or seed were not saved." },
        ],
        jargon: &[
            TermSeed { term: "Pareto Frontier Selection", subsystem_idx: 4, meaning: "Picking candidates optimizing quality vs latency/cost jointly.", directive: "Track quality score alongside latency and diff size." },
        ],
        gaps: &[
            TermSeed { term: "Unbounded FTS5 Query Syntax Crash", subsystem_idx: 3, meaning: "Raw user punctuation throws SQLite FTS5 syntax errors.", directive: "Sanitize or quote user search tokens before FTS5 queries." },
        ],
    },
    DomainProfile {
        id: "realtime_collab",
        label: "Realtime Sync, Multiplayer, Streaming & Collaboration",
        keywords: &[
            "realtime", "live", "stream", "sse", "websocket", "ws", "multiplayer", "collab",
            "presence", "cursor", "sync", "crdt", "room", "chat", "event", "notify", "push",
        ],
        companion_domains: &["frontend_ui", "backend_distributed", "systems_perf"],
        subsystems: [
            SubsystemSeed { name: "Event Transport & Reconnect", role: "SSE/WS connection lifecycle with exponential backoff", jargon_term: "Last-Event-ID Replay", jargon_meaning: "Resuming missed stream events cleanly after brief network drops.", gap_term: "Infinite Reconnect Tight Loop", gap_meaning: "Immediate reconnect on 500 hammers server continuously." },
            SubsystemSeed { name: "State Convergence & Conflict", role: "Deterministic last-write-wins or CRDT merge semantics", jargon_term: "Monotonic Lamport Revision", jargon_meaning: "Ordering concurrent edits unambiguously without relying on client clocks.", gap_term: "Lost Update Race", gap_meaning: "Two tabs drag nodes and silently overwrite each other." },
            SubsystemSeed { name: "Delta Compression & Framing", role: "Sending minimal changed fields instead of full snapshots", jargon_term: "Incremental Patch Broadcast", jargon_meaning: "Emitting only mutated node coordinates or statuses.", gap_term: "Full-State Broadcast Storm", gap_meaning: "Resending megabyte payloads on every pointer move." },
            SubsystemSeed { name: "Presence & Ephemeral State", role: "Active cursors, running indicators, and TTL expiry", jargon_term: "Heartbeat Presence TTL", jargon_meaning: "Automatically expiring stale active indicators when tabs close.", gap_term: "Ghost Running Spinner", gap_meaning: "UI shows active run forever after server disconnect." },
            SubsystemSeed { name: "Subscription Fan-Out & Teardown", role: "Bounded per-client queues with Drop unsubscription", jargon_term: "RAII Subscription Drop", jargon_meaning: "Removing dead receivers automatically when connections close.", gap_term: "Subscriber Leak on Tab Refresh", gap_meaning: "Abandoned channels accumulate in memory on every reload." },
            SubsystemSeed { name: "Optimistic UI Reconciliation", role: "Instant local feedback reconciled against server ack", jargon_term: "Pending-Ack Rollback", jargon_meaning: "Reverting optimistic UI state cleanly if server rejects mutation.", gap_term: "Phantom Created Node", gap_meaning: "Node stays visible locally after server returned 400/500." },
            SubsystemSeed { name: "Ordering & Causal Delivery", role: "Guaranteeing create events arrive before update/delete", jargon_term: "Causal Event Sequencing", jargon_meaning: "Sequence numbers prevent out-of-order updates from resurrecting deleted items.", gap_term: "Out-of-Order Status Flap", gap_meaning: "Old `running` event arrives after `completed` and reverts badge." },
            SubsystemSeed { name: "Backpressure & Slow Consumers", role: "Dropping/coalescing intermediate ticks for lagging clients", jargon_term: "Latest-Value Coalescing", jargon_meaning: "Replacing unread intermediate updates with newest snapshot.", gap_term: "Head-of-Line Blocking", gap_meaning: "One slow client stalls broadcast delivery to all other clients." },
            SubsystemSeed { name: "Session & Room Authorization", role: "Scoping stream subscriptions to authorized tenants/threads", jargon_term: "Channel-Scoped Auth Gate", jargon_meaning: "Verifying credentials on stream open, not just REST endpoints.", gap_term: "Cross-Thread Event Leak", gap_meaning: "Global event bus broadcasts sensitive payloads to unrelated sessions." },
            SubsystemSeed { name: "Offline & Degraded Mode", role: "Clear disconnected banner and safe retry once online", jargon_term: "Explicit Connection State Pill", jargon_meaning: "Showing Connected/Reconnecting/Offline state visibly in cockpit header.", gap_term: "Silent Stale Cockpit", gap_meaning: "User believes live dashboard is current hours after daemon stopped." },
        ],
        jargon: &[
            TermSeed { term: "Server-Sent Events (SSE) Keepalive", subsystem_idx: 0, meaning: "Periodic comment frames preventing proxies from idling out streams.", directive: "Emit periodic SSE heartbeats on long-lived event streams." },
        ],
        gaps: &[
            TermSeed { term: "Duplicate Event Listener Attachment", subsystem_idx: 4, meaning: "Re-rendering tab attaches another EventSource without closing previous one.", directive: "Close prior stream handle before opening a replacement." },
        ],
    },
    DomainProfile {
        id: "mobile_desktop",
        label: "Mobile, Desktop Native Apps & Packaging",
        keywords: &[
            "mobile", "ios", "android", "desktop", "electron", "tauri", "windows", "macos",
            "linux", "native", "app", "installer", "offline", "touch", "gesture", "dpi", "tray",
        ],
        companion_domains: &["frontend_ui", "systems_perf", "security_devsecops"],
        subsystems: [
            SubsystemSeed { name: "Window, DPI & Safe-Area Geometry", role: "HiDPI scaling, multi-monitor bounds, and notch insets", jargon_term: "Device-Independent Pixel (DIP) Layout", jargon_meaning: "Scaling UI crisply across 100%, 150%, and 200% display factors.", gap_term: "Off-Screen Restored Window", gap_meaning: "Saved coordinates place app off-monitor after unplugging external display." },
            SubsystemSeed { name: "Touch, Pointer & Gesture Input", role: "Unified pointer events, pinch-zoom, and 44px targets", jargon_term: "Unified PointerEvent Dispatch", jargon_meaning: "Handling mouse, pen, and touch through one consistent event model.", gap_term: "Hover-Only Critical Controls", gap_meaning: "Actions hidden behind `:hover` become unreachable on touch devices." },
            SubsystemSeed { name: "Offline Storage & Sync Queue", role: "Local-first persistence with conflict-safe sync", jargon_term: "Local-First Write-Ahead Queue", jargon_meaning: "Persisting edits locally before attempting remote sync.", gap_term: "Network-Drop Data Loss", gap_meaning: "Unsaved canvas or form changes vanish when connectivity flickers." },
            SubsystemSeed { name: "IPC & Native Bridge", role: "Typed message channel between UI and native runtime", jargon_term: "Typed IPC Command Boundary", jargon_meaning: "Validating every UI-to-native call with strict schemas.", gap_term: "Unrestricted Shell Bridge", gap_meaning: "Exposing arbitrary command execution directly to webview JS." },
            SubsystemSeed { name: "Installer, Update & Binary Lock", role: "Safe self-update even while Windows `.exe` is running", jargon_term: "Rename-Then-Replace Windows Update", jargon_meaning: "Swapping running Windows binaries safely without ETXTBSY/sharing violations.", gap_term: "Half-Updated Broken Binary", gap_meaning: "Interrupted update leaves missing or unexecutable CLI." },
            SubsystemSeed { name: "Lifecycle & Background Suspension", role: "Clean state save on sleep, backgrounding, or OS quit", jargon_term: "Suspend-Safe State Flush", jargon_meaning: "Flushing pending edits immediately on visibilitychange/beforeunload.", gap_term: "Killed Background Draft Loss", gap_meaning: "OS reclaims suspended app before debounced save fires." },
            SubsystemSeed { name: "File Associations & Local Media", role: "Drag-drop local files and safe sandboxed previews", jargon_term: "Contained Media Drop Zone", jargon_meaning: "Ingesting dragged desktop images/videos cleanly into workspace storage.", gap_term: "Blocked `file://` Security Error", gap_meaning: "Browser refuses loading raw `file://` paths inside `http://127.0.0.1` UI." },
            SubsystemSeed { name: "Performance & Battery Thermal", role: "Idle-zero CPU usage when canvas is untouched", jargon_term: "On-Demand Dirty-Flag Render", jargon_meaning: "Only running RAF when pan/zoom/animation is actively dirty.", gap_term: "Idle 60FPS Spin Drain", gap_meaning: "Continuous empty animation loop burns laptop battery at rest." },
            SubsystemSeed { name: "Crash Diagnostics & Recovery", role: "Preserving crash dumps and auto-recovering last workspace", jargon_term: "Crash-Resilient Workspace Restore", jargon_meaning: "Reopening exact last active canvas and thread cleanly after restart.", gap_term: "Silent Crash Loop", gap_meaning: "Corrupt saved state crashes app repeatedly on every launch." },
            SubsystemSeed { name: "OS Permissions & Signing", role: "Graceful permission prompts and code-signed binaries", jargon_term: "Just-in-Time Permission Prompt", jargon_meaning: "Requesting OS capabilities only when user invokes the feature.", gap_term: "SmartScreen / Gatekeeper Block", gap_meaning: "Unsigned native builds frighten users or get quarantined." },
        ],
        jargon: &[
            TermSeed { term: "Non-Intrusive Focus Discipline", subsystem_idx: 0, meaning: "Never stealing OS foreground focus from concurrent terminals.", directive: "Drive verification inside browser/engine APIs without global OS input injection." },
        ],
        gaps: &[
            TermSeed { term: "Windows Path Length / Reserved Names", subsystem_idx: 6, meaning: "Filenames with `:`, `?`, or >260 chars fail silently on Windows.", directive: "Sanitize uploaded media filenames to safe ASCII slugs." },
        ],
    },
    DomainProfile {
        id: "fintech_commerce",
        label: "FinTech, Payments, Ledgers & E-Commerce",
        keywords: &[
            "payment", "stripe", "billing", "invoice", "ledger", "cart", "checkout", "order",
            "price", "tax", "refund", "wallet", "bank", "subscription", "commerce", "inventory",
        ],
        companion_domains: &["backend_distributed", "security_devsecops", "frontend_ui"],
        subsystems: [
            SubsystemSeed { name: "Double-Entry Ledger", role: "Immutable balanced debit/credit journal entries", jargon_term: "Zero-Sum Ledger Invariant", jargon_meaning: "Every transaction's debits and credits sum strictly to zero.", gap_term: "Floating-Point Penny Drift", gap_meaning: "Using f64 for currency causes rounding discrepancies." },
            SubsystemSeed { name: "Idempotent Payment Execution", role: "Preventing double charges across network retries", jargon_term: "Provider Idempotency Key", jargon_meaning: "Binding one unique charge key per checkout attempt.", gap_term: "Double-Click Duplicate Charge", gap_meaning: "Rapid submit fires two independent charges." },
            SubsystemSeed { name: "Pricing, Tax & Currency Math", role: "Integer minor-unit arithmetic with explicit rounding", jargon_term: "Minor-Unit Integer Representation", jargon_meaning: "Storing all money in integer cents/minor units alongside ISO currency.", gap_term: "Discount Stacking Overflow", gap_meaning: "Combining coupons yields negative total." },
            SubsystemSeed { name: "Inventory Reservation Locks", role: "Atomic hold-with-TTL preventing overselling", jargon_term: "TTL-Bounded Inventory Hold", jargon_meaning: "Reserving stock atomically during checkout and releasing on expiry.", gap_term: "Race-Condition Oversell", gap_meaning: "Two buyers purchase the last unit concurrently." },
            SubsystemSeed { name: "Webhook Reconciliation", role: "Authoritative async settlement from payment processor", jargon_term: "Event-Driven Settlement State", jargon_meaning: "Fulfilling orders only on verified webhook settlement, never client redirect.", gap_term: "Client-Redirect Spoofing", gap_meaning: "Navigating directly to `/success` marks unpaid order fulfilled." },
            SubsystemSeed { name: "Refunds & Chargeback Flows", role: "Partial/full reversal linked to original ledger entry", jargon_term: "Compensating Reversal Entry", jargon_meaning: "Appending negative ledger entries instead of mutating historical rows.", gap_term: "Over-Refund Beyond Captured Amount", gap_meaning: "Multiple partial refunds exceed original capture." },
            SubsystemSeed { name: "Subscription & Proration Engine", role: "Billing cycles, upgrades, grace periods, and dunning", jargon_term: "Period-Anchored Proration", jargon_meaning: "Calculating exact remaining-time credits deterministically.", gap_term: "Timezone Billing-Day Drift", gap_meaning: "Month-end renewals shift unexpectedly across DST/leap years." },
            SubsystemSeed { name: "Fraud & Velocity Guardrails", role: "Rate limits, risk checks, and high-value review holds", jargon_term: "Velocity Rule Threshold", jargon_meaning: "Blocking abnormal rapid payment attempts per account/IP.", gap_term: "Card-Testing Endpoint Abuse", gap_meaning: "Unthrottled checkout abused to validate stolen card numbers." },
            SubsystemSeed { name: "Compliance & Audit Exports", role: "Immutable tax/financial records with retention policy", jargon_term: "Append-Only Financial Audit", jargon_meaning: "Every price/state mutation carries actor, reason, and timestamp.", gap_term: "Mutated Historical Invoice", gap_meaning: "Updating current catalog price retroactively alters past invoices." },
            SubsystemSeed { name: "Checkout UX & Error Recovery", role: "Clear declines, saved cart state, and accessible forms", jargon_term: "Non-Destructive Decline Recovery", jargon_meaning: "Preserving entered fields on payment error so users fix one field.", gap_term: "Blank Cart Wipe on Error", gap_meaning: "Transient gateway error clears user's entire order." },
        ],
        jargon: &[
            TermSeed { term: "Two-Phase Authorize-Capture", subsystem_idx: 1, meaning: "Holding funds before fulfillment and capturing only on confirmed ship.", directive: "Separate authorization state from settled capture state." },
        ],
        gaps: &[
            TermSeed { term: "Missing Webhook Signature Verification", subsystem_idx: 4, meaning: "Unverified webhook POSTs let attackers forge paid states.", directive: "Verify HMAC signature and timestamp window on every webhook." },
        ],
    },
    DomainProfile {
        id: "systems_perf",
        label: "Systems Engineering, Concurrency & Performance",
        keywords: &[
            "perf", "performance", "fast", "speed", "memory", "cpu", "alloc", "zero-copy", "simd",
            "profile", "bench", "benchmark", "cache", "lock", "thread", "parallel", "rust", "cpp",
            "wasm", "compile", "optimize", "throughput", "p99", "gc", "hitch", "stutter", "lag",
        ],
        companion_domains: &["backend_distributed", "devtools_cli", "game_dev_visual"],
        subsystems: [
            SubsystemSeed { name: "Profiling & Flamegraph Attribution", role: "Measuring real hot paths before touching code", jargon_term: "Measured Baseline Attribution", jargon_meaning: "Optimizing only verified hotspots rather than guessing.", gap_term: "Micro-Optimizing Cold Code", gap_meaning: "Adding complexity to 0.1% paths while ignoring 80% I/O bottleneck." },
            SubsystemSeed { name: "Memory Layout & Allocation Discipline", role: "Contiguous buffers, capacity pre-allocation, and zero-copy borrows", jargon_term: "Pre-Allocated Contiguous Vec", jargon_meaning: "Using `Vec::with_capacity` and `&str` slices to cut allocator churn.", gap_term: "Per-Iteration String Clone Storm", gap_meaning: "Repeated heap allocations inside tight loops spike tail latency." },
            SubsystemSeed { name: "Parallel Work Partitioning", role: "Lock-free sharding, bounded worker pools, and work stealing", jargon_term: "Bounded Concurrency Pool", jargon_meaning: "Matching worker count to CPU/I/O saturation without thrashing.", gap_term: "False Sharing & Lock Contention", gap_meaning: "Threads fighting over one shared Mutex serialize parallel runs." },
            SubsystemSeed { name: "I/O Batching & Caching", role: "Single-pass directory walks, digest caches, and WAL batching", jargon_term: "Digest-Keyed Incremental Cache", jargon_meaning: "Skipping unchanged files using fast metadata + content hash checks.", gap_term: "Redundant Full-Repo Rescan", gap_meaning: "Walking thousands of files on every single keypress or hook." },
            SubsystemSeed { name: "Algorithmic Complexity Guard", role: "Replacing accidental O(N^2) scans with HashSet/BTree indexes", jargon_term: "O(1) Canonical Set Lookup", jargon_meaning: "Using hash sets for deduplication instead of linear `Vec::contains`.", gap_term: "Quadratic Scaling Cliff", gap_meaning: "Fast on 10 items, freezes completely at 500+ items." },
            SubsystemSeed { name: "Tail Latency & Jitter Control", role: "Eliminating GC/flush pauses and bounding worst-case work", jargon_term: "Bounded Per-Tick Budget", jargon_meaning: "Capping work per frame/request so p99 stays flat under load.", gap_term: "Unbounded Synchronous Flush", gap_meaning: "Syncing huge JSON blobs on the hot UI or request thread." },
            SubsystemSeed { name: "Compilation & Binary Footprint", role: "Lean dependency trees, LTO, and fast incremental dev builds", jargon_term: "Crate-Boundary Build Isolation", jargon_meaning: "Keeping domain logic modular so small edits recompile in seconds.", gap_term: "Monolithic Recompile Penalty", gap_meaning: "Changing one UI string forces recompiling the entire workspace." },
            SubsystemSeed { name: "Regex & Parser Precompilation", role: "OnceLock static regexes and zero-backtracking grammars", jargon_term: "Static OnceLock Regex Compilation", jargon_meaning: "Compiling patterns once per process instead of inside loops.", gap_term: "Catastrophic Regex Backtracking", gap_meaning: "Nested quantifiers hang CPU on adversarial strings." },
            SubsystemSeed { name: "Streaming & Bounded Buffering", role: "Processing large files/streams in fixed chunks", jargon_term: "Fixed-Window Stream Processing", jargon_meaning: "Capping peak RAM regardless of input artifact size.", gap_term: "Whole-File Read OOM", gap_meaning: "Loading multi-hundred-MB videos or logs fully into String." },
            SubsystemSeed { name: "Regression Benchmarking", role: "Repeatable micro-benchmarks guarding against perf regressions", jargon_term: "Paired Before/After Benchmark", jargon_meaning: "Proving speedups with identical inputs and warm-cache discipline.", gap_term: "Unmeasured Placebo Optimization", gap_meaning: "Claiming faster performance without timing evidence." },
        ],
        jargon: &[
            TermSeed { term: "Amortized O(1) Deduplication", subsystem_idx: 4, meaning: "Guaranteeing unique 500-entry generation in sub-millisecond time.", directive: "Use `HashSet<String>` canonical keys when deduplicating all 500 domain entries." },
        ],
        gaps: &[
            TermSeed { term: "Unbounded Clone on Read-Only Paths", subsystem_idx: 1, meaning: "Cloning large structs on every lookup wastes memory bandwidth.", directive: "Borrow slices where mutation is unnecessary." },
        ],
    },
];

fn normalize_key(s: &str) -> String {
    s.chars()
        .filter(|c| c.is_ascii_alphanumeric())
        .map(|c| c.to_ascii_lowercase())
        .collect()
}

fn score_domain_profile(prof: &DomainProfile, lower: &str, tokens: &HashSet<String>) -> usize {
    prof.keywords
        .iter()
        .map(|kw| {
            if tokens.contains(*kw) {
                4
            } else if lower.contains(kw) {
                2
            } else {
                0
            }
        })
        .sum()
}

fn push_secondary_domain(
    secondary: &mut Vec<&'static DomainProfile>,
    primary_id: &str,
    cand: &'static DomainProfile,
) {
    if secondary.len() < 3 && cand.id != primary_id && !secondary.iter().any(|s| s.id == cand.id) {
        secondary.push(cand);
    }
}

fn detect_domains_internal(prompt: &str) -> (&'static DomainProfile, Vec<&'static DomainProfile>) {
    let lower = prompt.to_ascii_lowercase();
    let tokens: HashSet<String> = lower
        .split(|c: char| !c.is_ascii_alphanumeric() && c != '_' && c != '-')
        .filter(|t| t.len() >= 2)
        .map(String::from)
        .collect();

    let mut scored: Vec<(usize, usize, &'static DomainProfile)> = DOMAINS
        .iter()
        .enumerate()
        .map(|(idx, prof)| (score_domain_profile(prof, &lower, &tokens), idx, prof))
        .collect();
    scored.sort_by(|a, b| b.0.cmp(&a.0).then_with(|| a.1.cmp(&b.1)));

    let primary = if scored[0].0 > 0 {
        scored[0].2
    } else {
        DOMAINS.iter().find(|d| d.id == "ai_agents_llm").unwrap_or(&DOMAINS[0])
    };

    let mut secondary = Vec::new();
    for (_, _, prof) in scored.iter().skip(1).filter(|(s, _, _)| *s > 0) {
        push_secondary_domain(&mut secondary, primary.id, prof);
    }
    for comp_id in primary.companion_domains {
        if let Some(prof) = DOMAINS.iter().find(|d| d.id == *comp_id) {
            push_secondary_domain(&mut secondary, primary.id, prof);
        }
    }
    for prof in DOMAINS {
        push_secondary_domain(&mut secondary, primary.id, prof);
    }
    (primary, secondary)
}

fn extract_prompt_concepts(prompt: &str) -> Vec<String> {
    const STOP: &[&str] = &[
        "the", "and", "for", "that", "this", "with", "from", "into", "your", "have", "need",
        "want", "make", "just", "some", "more", "very", "really", "please", "here", "issue",
        "having", "type", "does", "not", "get", "use", "only", "when", "then", "also", "about",
        "would", "could", "should", "they", "them", "there", "their", "what", "which", "where",
        "will", "been", "being", "over", "under", "like", "good", "nice", "better", "stuff",
        "things", "http", "https", "github", "com", "current",
    ];
    let stop_set: HashSet<&str> = STOP.iter().copied().collect();
    let mut seen = HashSet::new();
    let mut out = Vec::new();
    for raw in prompt.split(|c: char| !c.is_ascii_alphanumeric() && c != '_' && c != '-') {
        let tok = raw.trim_matches(|c: char| !c.is_ascii_alphanumeric());
        let lower = tok.to_ascii_lowercase();
        if lower.len() < 4 || lower.chars().all(|c| c.is_ascii_digit()) || stop_set.contains(lower.as_str()) {
            continue;
        }
        if seen.insert(lower.clone()) {
            out.push(lower);
        }
        if out.len() >= 18 {
            break;
        }
    }
    out
}

fn discover_repo_subsystems(root: Option<&Path>) -> Vec<String> {
    let Some(root) = root else {
        return Vec::new();
    };
    let mut found = Vec::new();
    let candidates = [
        root.to_path_buf(),
        root.join("src"),
        root.join("native").join("crates"),
        root.join("crates"),
        root.join("packages"),
        root.join("apps"),
    ];
    let skip: HashSet<&str> = [
        ".git", ".scratch", ".worktrees", "node_modules", "target", "dist", "build", ".omp",
        ".claude", ".agents", ".deepmodebot",
    ]
    .into_iter()
    .collect();
    let mut seen = HashSet::new();
    for dir in candidates {
        let Ok(rd) = fs::read_dir(&dir) else {
            continue;
        };
        for entry in rd.flatten() {
            let Ok(ft) = entry.file_type() else {
                continue;
            };
            if !ft.is_dir() {
                continue;
            }
            let name = entry.file_name().to_string_lossy().to_string();
            if name.starts_with('.') || skip.contains(name.as_str()) {
                continue;
            }
            let rel = entry
                .path()
                .strip_prefix(root)
                .ok()
                .map(|p| p.to_string_lossy().replace('\\', "/"))
                .unwrap_or(name);
            if seen.insert(rel.clone()) {
                found.push(rel);
            }
            if found.len() >= 16 {
                return found;
            }
        }
    }
    found
}

fn semantic_entry_id(domain: &str, normalized_key: &str) -> String {
    let mut hash: u32 = 2_166_136_261;
    for b in domain.bytes().chain(std::iter::once(b':')).chain(normalized_key.bytes()) {
        hash ^= u32::from(b);
        hash = hash.wrapping_mul(16_777_619);
    }
    let prefix: String = domain
        .chars()
        .filter(|c| c.is_ascii_alphanumeric())
        .take(3)
        .map(|c| c.to_ascii_uppercase())
        .collect();
    format!("{}-{hash:08x}", if prefix.is_empty() { "DOM".to_string() } else { prefix })
}

fn push_unique(
    entries: &mut Vec<DomainEntry>,
    seen: &mut HashSet<String>,
    term: String,
    kind: EntryKind,
    domain: &str,
    subsystem: &str,
    priority: EntryPriority,
    plain_meaning: String,
    harness_directive: String,
) {
    if entries.len() >= TARGET_DOMAIN_ENTRIES {
        return;
    }
    let key = normalize_key(&term);
    if key.is_empty() || !seen.insert(key.clone()) {
        return;
    }
    let id = semantic_entry_id(domain, &key);
    entries.push(DomainEntry {
        id,
        term,
        kind,
        domain: domain.to_string(),
        subsystem: subsystem.to_string(),
        priority,
        plain_meaning,
        harness_directive,
    });
}

fn add_domain_profile_seeds(
    prof: &DomainProfile,
    base_priority: EntryPriority,
    entries: &mut Vec<DomainEntry>,
    seen: &mut HashSet<String>,
) {
    for sub in &prof.subsystems {
        push_unique(
            entries,
            seen,
            format!("{} Subsystem", sub.name),
            EntryKind::Subsystem,
            prof.id,
            sub.name,
            base_priority,
            sub.role.to_string(),
            format!("Model `{}` as an explicit bounded subsystem: {}.", sub.name, sub.role),
        );
        push_unique(
            entries,
            seen,
            sub.jargon_term.to_string(),
            EntryKind::Jargon,
            prof.id,
            sub.name,
            base_priority,
            sub.jargon_meaning.to_string(),
            format!(
                "Apply `{}` inside `{}` so fuzzy requests translate into verifiable engineering.",
                sub.jargon_term, sub.name
            ),
        );
        push_unique(
            entries,
            seen,
            sub.gap_term.to_string(),
            EntryKind::Gap,
            prof.id,
            sub.name,
            base_priority,
            sub.gap_meaning.to_string(),
            format!(
                "Audit `{}` against `{}` and add a failing-without-fix proof.",
                sub.name, sub.gap_term
            ),
        );
    }
    for j in prof.jargon {
        let sub_name = prof.subsystems[j.subsystem_idx % prof.subsystems.len()].name;
        push_unique(
            entries,
            seen,
            j.term.to_string(),
            EntryKind::Jargon,
            prof.id,
            sub_name,
            base_priority,
            j.meaning.to_string(),
            j.directive.to_string(),
        );
    }
    for g in prof.gaps {
        let sub_name = prof.subsystems[g.subsystem_idx % prof.subsystems.len()].name;
        push_unique(
            entries,
            seen,
            g.term.to_string(),
            EntryKind::Gap,
            prof.id,
            sub_name,
            base_priority,
            g.meaning.to_string(),
            g.directive.to_string(),
        );
    }
}

pub fn detect_domains(prompt: &str) -> (String, Vec<String>) {
    let (primary, secondary) = detect_domains_internal(prompt);
    (
        primary.id.to_string(),
        secondary.iter().map(|d| d.id.to_string()).collect(),
    )
}

fn append_repo_and_prompt_entries(
    prompt: &str,
    root: Option<&Path>,
    primary: &DomainProfile,
    entries: &mut Vec<DomainEntry>,
    seen: &mut HashSet<String>,
) {
    for rel in discover_repo_subsystems(root) {
        let sub_label = format!("Workspace Module `{rel}`");
        push_unique(
            entries,
            seen,
            format!("Repo Surface: {rel}"),
            EntryKind::Subsystem,
            primary.id,
            &sub_label,
            EntryPriority::P0,
            format!("Live repository directory `{rel}` detected in project root."),
            format!("Ground scope allow_paths/anchors and regression proofs against real files inside `{rel}`."),
        );
    }
    for (idx, concept) in extract_prompt_concepts(prompt).into_iter().enumerate() {
        let sub = &primary.subsystems[idx % primary.subsystems.len()];
        let mut cs = concept.chars();
        let title = cs
            .next()
            .map(|c| format!("{}{}", c.to_uppercase(), cs.as_str()))
            .unwrap_or_else(|| concept.clone());
        push_unique(
            entries,
            seen,
            format!("{title} Acceptance Contract ({})", sub.name),
            EntryKind::Oracle,
            primary.id,
            sub.name,
            EntryPriority::P0,
            format!("Operator-mentioned concept `{concept}` mapped directly onto `{}`.", sub.name),
            format!("Define an observable acceptance oracle proving `{concept}` behaves deterministically in `{}`.", sub.name),
        );
    }
}

fn append_facet_matrix_for_profile(
    prof: &DomainProfile,
    companion: bool,
    entries: &mut Vec<DomainEntry>,
    seen: &mut HashSet<String>,
) {
    let prefix = if companion { "In companion" } else { "In" };
    for (f_idx, &(facet_name, kind, base_prio, meaning, directive)) in FACET_MATRIX.iter().enumerate() {
        let prio = if companion || f_idx >= 24 {
            EntryPriority::P2
        } else if f_idx < 10 {
            base_prio
        } else {
            EntryPriority::P1
        };
        for sub in &prof.subsystems {
            if entries.len() >= TARGET_DOMAIN_ENTRIES {
                return;
            }
            push_unique(
                entries,
                seen,
                format!("{} — {}", sub.name, facet_name),
                kind,
                prof.id,
                sub.name,
                prio,
                format!("{prefix} `{}` ({}): {}", sub.name, sub.role, meaning),
                format!("[{}] {}", sub.name, directive),
            );
        }
    }
}

pub fn generate_domain_500(prompt: &str, root: Option<&Path>) -> Domain500Catalog {
    let (primary, secondary) = detect_domains_internal(prompt);
    let mut entries = Vec::with_capacity(TARGET_DOMAIN_ENTRIES);
    let mut seen: HashSet<String> = HashSet::with_capacity(TARGET_DOMAIN_ENTRIES * 2);

    add_domain_profile_seeds(primary, EntryPriority::P0, &mut entries, &mut seen);
    append_repo_and_prompt_entries(prompt, root, primary, &mut entries, &mut seen);
    for sec in &secondary {
        add_domain_profile_seeds(sec, EntryPriority::P1, &mut entries, &mut seen);
    }
    append_facet_matrix_for_profile(primary, false, &mut entries, &mut seen);
    for sec in &secondary {
        if entries.len() >= TARGET_DOMAIN_ENTRIES {
            break;
        }
        append_facet_matrix_for_profile(sec, true, &mut entries, &mut seen);
    }

    let mut counts_by_kind: BTreeMap<String, usize> = BTreeMap::new();
    let mut counts_by_priority: BTreeMap<String, usize> = BTreeMap::new();
    let mut sub_set: Vec<String> = Vec::new();
    let mut sub_seen: HashSet<String> = HashSet::new();
    for e in &entries {
        *counts_by_kind.entry(e.kind.as_str().to_string()).or_insert(0) += 1;
        *counts_by_priority.entry(e.priority.as_str().to_string()).or_insert(0) += 1;
        if sub_seen.insert(e.subsystem.clone()) {
            sub_set.push(e.subsystem.clone());
        }
    }
    let unique_terms = entries
        .iter()
        .map(|e| normalize_key(&e.term))
        .collect::<HashSet<_>>()
        .len();

    Domain500Catalog {
        primary_domain: primary.id.to_string(),
        primary_domain_label: primary.label.to_string(),
        secondary_domains: secondary.iter().map(|d| d.id.to_string()).collect(),
        total_entries: entries.len(),
        unique_terms,
        counts_by_kind,
        counts_by_priority,
        subsystems: sub_set,
        entries,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn domain_500_generates_exact_500_unique_entries_across_diverse_vague_prompts() {
        let prompts = [
            ("make the boss sprite attack look better", "game_dev_visual"),
            ("build a visual vibe coding canvas with video refs", "frontend_ui"),
            ("translate my vague prompt with dspy signatures and nuke rotten context", "ai_agents_llm"),
            ("fix slow postgres api endpoints and webhooks", "backend_distributed"),
            ("harden oauth tokens and sandbox containment", "security_devsecops"),
            ("make it better", "ai_agents_llm"),
        ];

        for (prompt, expected_domain) in prompts {
            let cat = generate_domain_500(prompt, None);
            assert_eq!(cat.primary_domain, expected_domain, "prompt: {prompt}");
            assert_eq!(cat.total_entries, 500, "must emit exactly 500 entries for `{prompt}`");
            assert_eq!(cat.entries.len(), 500);
            assert_eq!(cat.unique_terms, 500, "every single term must be unique for `{prompt}`");

            let ids: HashSet<&str> = cat.entries.iter().map(|e| e.id.as_str()).collect();
            assert_eq!(ids.len(), 500);
            assert!(cat.entries.iter().all(|e| !e.plain_meaning.is_empty() && !e.harness_directive.is_empty()));
            assert!(cat.counts_by_kind.get("subsystem").copied().unwrap_or(0) >= 10);
            assert!(cat.counts_by_kind.get("jargon").copied().unwrap_or(0) >= 10);
            assert!(cat.counts_by_kind.get("gap").copied().unwrap_or(0) >= 20);
        }
    }
}
