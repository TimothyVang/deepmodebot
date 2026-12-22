pub mod context_rot;
pub mod domain_500;
pub mod meta_prompt;
pub mod signature;

pub use context_rot::{
    assess_context_rot, build_fresh_handoff_packet, create_pre_parallel_git_checkpoint,
    list_git_checkpoints, rollback_git_checkpoint, ContextRotInput, ContextRotReport,
    FreshHandoffPacket, GitCheckpointRecord, RotStatus,
};
pub use domain_500::{
    detect_domains, generate_domain_500, Domain500Catalog, DomainEntry, EntryKind, EntryPriority,
    TARGET_DOMAIN_ENTRIES,
};
pub use meta_prompt::{
    analyze_vagueness, is_vague_prompt, translate_prompt, RefinementEdit, TranslateRequest,
    TranslateResult,
};
pub use signature::{
    infer_prefix, render_signature, AdapterKind, FieldConstraints, FieldKind, FieldType,
    HarnessTarget, PinnedVisualRef, SignatureField, SpecSignature,
};
