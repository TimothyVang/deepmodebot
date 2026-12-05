pub mod agent_loop;
pub mod gateway;
pub mod oauth_engine;
pub mod omp_store;
pub mod registry;

pub use agent_loop::{
    AgentEvent, AgentLoopRequest, AgentLoopResult, ExternalToolFn, OnAgentEventFn, ToolCall,
    ToolFenceFn,
};
pub use gateway::{ChatMessage, CompletionRequest, CompletionResult};
pub use oauth_engine::{OAuthManager, OAuthSession};
pub use omp_store::{AccountSummary, CredentialData, Pool, ProviderSummary, ResolvedCredential};
pub use registry::{
    AuthCatalog, AuthProviderRule, CallbackSpec, Catalog, CredentialMapping, CustomModelDef,
    CustomProviderEntry, DeviceRespSpec, EnvRule, FieldSelector, LoginRule, ProviderConfig,
    RefreshRule, Registry, ResolvedString, SeedModel, TokenRequestSpec, UserinfoSpec,
};
