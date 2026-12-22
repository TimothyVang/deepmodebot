use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum FieldKind {
    Input,
    Output,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case", tag = "kind", content = "arg")]
pub enum FieldType {
    Str,
    Int,
    Float,
    Bool,
    Path,
    Code,
    Json,
    Image,
    Video,
    List(Box<FieldType>),
    Literal(Vec<String>),
    Custom(String),
}

impl FieldType {
    pub fn display_type(&self) -> String {
        match self {
            Self::Str => "str".to_string(),
            Self::Int => "int".to_string(),
            Self::Float => "float".to_string(),
            Self::Bool => "bool".to_string(),
            Self::Path => "Path".to_string(),
            Self::Code => "Code".to_string(),
            Self::Json => "Json".to_string(),
            Self::Image => "Image".to_string(),
            Self::Video => "Video".to_string(),
            Self::List(inner) => format!("list[{}]", inner.display_type()),
            Self::Literal(vals) => {
                let joined = vals
                    .iter()
                    .map(|v| format!("{v:?}"))
                    .collect::<Vec<_>>()
                    .join(", ");
                format!("Literal[{joined}]")
            }
            Self::Custom(name) => name.clone(),
        }
    }

    pub fn mime_type(&self) -> &'static str {
        match self {
            Self::Image => "image/png",
            Self::Video => "video/mp4",
            Self::Json => "application/json",
            Self::Code => "text/x-code",
            Self::Path => "text/uri-list",
            Self::List(inner) => inner.mime_type(),
            _ => "text/markdown",
        }
    }

    pub fn parse_annotation(raw: &str) -> Self {
        let t = raw.trim();
        let lower = t.to_ascii_lowercase();
        if let Some(inner) = t
            .strip_prefix("list[")
            .or_else(|| t.strip_prefix("List["))
            .and_then(|s| s.strip_suffix(']'))
        {
            return Self::List(Box::new(Self::parse_annotation(inner)));
        }
        if let Some(inner) = t
            .strip_prefix("Literal[")
            .or_else(|| t.strip_prefix("literal["))
            .and_then(|s| s.strip_suffix(']'))
        {
            let vals = inner
                .split(',')
                .map(|v| v.trim().trim_matches(|c| c == '"' || c == '\'').to_string())
                .filter(|v| !v.is_empty())
                .collect();
            return Self::Literal(vals);
        }
        match lower.as_str() {
            "" | "str" | "string" | "text" => Self::Str,
            "int" | "integer" | "usize" | "i64" => Self::Int,
            "float" | "f64" | "number" => Self::Float,
            "bool" | "boolean" => Self::Bool,
            "path" | "file" => Self::Path,
            "code" | "diff" | "patch" => Self::Code,
            "json" | "dict" | "object" => Self::Json,
            "image" | "dspy.image" | "png" => Self::Image,
            "video" | "dspy.video" | "mp4" => Self::Video,
            _ => Self::Custom(t.to_string()),
        }
    }
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct FieldConstraints {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_length: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub max_length: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min_items: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub max_items: Option<usize>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub pattern: Option<String>,
    #[serde(default = "default_true")]
    pub required: bool,
}

fn default_true() -> bool {
    true
}

impl FieldConstraints {
    pub fn summary(&self) -> Vec<String> {
        let mut out = Vec::new();
        if let Some(v) = self.min_length {
            out.push(format!("min_length={v}"));
        }
        if let Some(v) = self.max_length {
            out.push(format!("max_length={v}"));
        }
        if let Some(v) = self.min_items {
            out.push(format!("min_items={v}"));
        }
        if let Some(v) = self.max_items {
            out.push(format!("max_items={v}"));
        }
        if let Some(p) = &self.pattern {
            out.push(format!("pattern={p}"));
        }
        if !self.required {
            out.push("optional".to_string());
        }
        out
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct SignatureField {
    pub name: String,
    pub kind: FieldKind,
    pub field_type: FieldType,
    #[serde(default)]
    pub desc: String,
    #[serde(default)]
    pub prefix: String,
    #[serde(default)]
    pub constraints: FieldConstraints,
}

impl SignatureField {
    pub fn input(name: impl Into<String>, field_type: FieldType, desc: impl Into<String>) -> Self {
        let name = name.into();
        let prefix = infer_prefix(&name);
        Self {
            name,
            kind: FieldKind::Input,
            field_type,
            desc: desc.into(),
            prefix,
            constraints: FieldConstraints::default(),
        }
    }

    pub fn output(name: impl Into<String>, field_type: FieldType, desc: impl Into<String>) -> Self {
        let name = name.into();
        let prefix = infer_prefix(&name);
        Self {
            name,
            kind: FieldKind::Output,
            field_type,
            desc: desc.into(),
            prefix,
            constraints: FieldConstraints::default(),
        }
    }

    pub fn with_constraints(mut self, constraints: FieldConstraints) -> Self {
        self.constraints = constraints;
        self
    }

    pub fn with_prefix(mut self, prefix: impl Into<String>) -> Self {
        self.prefix = prefix.into();
        self
    }
}

pub fn infer_prefix(attribute_name: &str) -> String {
    let mut words: Vec<String> = Vec::new();
    let mut cur = String::new();
    let chars: Vec<char> = attribute_name.chars().collect();
    for (idx, &ch) in chars.iter().enumerate() {
        if ch == '_' || ch == '-' || ch.is_whitespace() {
            if !cur.is_empty() {
                words.push(std::mem::take(&mut cur));
            }
            continue;
        }
        if idx > 0
            && ch.is_uppercase()
            && chars[idx - 1].is_lowercase()
            && !cur.is_empty()
        {
            words.push(std::mem::take(&mut cur));
        }
        cur.push(ch);
    }
    if !cur.is_empty() {
        words.push(cur);
    }
    words
        .into_iter()
        .map(|w| {
            let mut cs = w.chars();
            match cs.next() {
                Some(first) => format!("{}{}", first.to_uppercase(), cs.as_str().to_lowercase()),
                None => String::new(),
            }
        })
        .collect::<Vec<_>>()
        .join(" ")
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct SpecSignature {
    pub name: String,
    pub instructions: String,
    pub fields: Vec<SignatureField>,
}

impl SpecSignature {
    pub fn new(
        name: impl Into<String>,
        instructions: impl Into<String>,
        fields: Vec<SignatureField>,
    ) -> Self {
        let mut sig = Self {
            name: name.into(),
            instructions: instructions.into().trim().to_string(),
            fields: Self::normalize_order(fields),
        };
        if sig.instructions.is_empty() {
            sig.instructions = sig.default_instructions();
        }
        sig
    }

    fn normalize_order(fields: Vec<SignatureField>) -> Vec<SignatureField> {
        let mut inputs = Vec::new();
        let mut outputs = Vec::new();
        for mut f in fields {
            if f.prefix.trim().is_empty() {
                f.prefix = infer_prefix(&f.name);
            }
            match f.kind {
                FieldKind::Input => inputs.push(f),
                FieldKind::Output => outputs.push(f),
            }
        }
        inputs.extend(outputs);
        inputs
    }

    fn default_instructions(&self) -> String {
        let ins: Vec<&str> = self.input_fields().map(|f| f.name.as_str()).collect();
        let outs: Vec<&str> = self.output_fields().map(|f| f.name.as_str()).collect();
        format!(
            "Given the fields {}, produce the fields {}.",
            ins.join(", "),
            outs.join(", ")
        )
    }

    pub fn parse(signature_str: &str, instructions: Option<&str>) -> Result<Self, String> {
        let (lhs, rhs) = signature_str
            .split_once("->")
            .ok_or_else(|| "signature string must contain `->` separating inputs and outputs".to_string())?;
        let mut fields = Vec::new();
        for (part, kind) in [(lhs, FieldKind::Input), (rhs, FieldKind::Output)] {
            for item in split_top_level_commas(part) {
                let item = item.trim();
                if item.is_empty() {
                    continue;
                }
                let (name, field_type) = match item.split_once(':') {
                    Some((n, ty)) => (n.trim(), FieldType::parse_annotation(ty)),
                    None => (item, FieldType::Str),
                };
                if name.is_empty() {
                    return Err(format!("invalid empty field name in `{item}`"));
                }
                fields.push(SignatureField {
                    name: name.to_string(),
                    kind,
                    field_type,
                    desc: String::new(),
                    prefix: infer_prefix(name),
                    constraints: FieldConstraints::default(),
                });
            }
        }
        if !fields.iter().any(|f| f.kind == FieldKind::Input)
            || !fields.iter().any(|f| f.kind == FieldKind::Output)
        {
            return Err("signature must declare at least one input and one output field".to_string());
        }
        Ok(Self::new(
            "StringSignature",
            instructions.unwrap_or(""),
            fields,
        ))
    }

    pub fn input_fields(&self) -> impl Iterator<Item = &SignatureField> {
        self.fields.iter().filter(|f| f.kind == FieldKind::Input)
    }

    pub fn output_fields(&self) -> impl Iterator<Item = &SignatureField> {
        self.fields.iter().filter(|f| f.kind == FieldKind::Output)
    }

    pub fn signature_string(&self) -> String {
        let fmt_field = |f: &SignatureField| -> String {
            if f.field_type == FieldType::Str {
                f.name.clone()
            } else {
                format!("{}: {}", f.name, f.field_type.display_type())
            }
        };
        let ins: Vec<String> = self.input_fields().map(fmt_field).collect();
        let outs: Vec<String> = self.output_fields().map(fmt_field).collect();
        format!("{} -> {}", ins.join(", "), outs.join(", "))
    }

    pub fn equals(&self, other: &Self) -> bool {
        self.instructions == other.instructions && self.fields == other.fields
    }

    pub fn with_instructions(&self, instructions: impl Into<String>) -> Self {
        let mut next = self.clone();
        next.instructions = instructions.into().trim().to_string();
        next
    }

    pub fn append_instructions(&self, extra: impl AsRef<str>) -> Self {
        let extra = extra.as_ref().trim();
        if extra.is_empty() {
            return self.clone();
        }
        let mut next = self.clone();
        if next.instructions.is_empty() {
            next.instructions = extra.to_string();
        } else {
            next.instructions = format!("{}\n\n{extra}", next.instructions);
        }
        next
    }

    pub fn with_updated_field(
        &self,
        name: &str,
        desc: Option<&str>,
        prefix: Option<&str>,
        field_type: Option<FieldType>,
    ) -> Self {
        let mut next = self.clone();
        for f in &mut next.fields {
            if f.name == name {
                if let Some(d) = desc {
                    f.desc = d.to_string();
                }
                if let Some(p) = prefix {
                    f.prefix = p.to_string();
                }
                if let Some(ty) = &field_type {
                    f.field_type = ty.clone();
                }
            }
        }
        next
    }

    pub fn prepend_field(&self, field: SignatureField) -> Self {
        let mut inputs: Vec<SignatureField> = self.input_fields().cloned().collect();
        let mut outputs: Vec<SignatureField> = self.output_fields().cloned().collect();
        match field.kind {
            FieldKind::Input => inputs.insert(0, field),
            FieldKind::Output => outputs.insert(0, field),
        }
        inputs.extend(outputs);
        Self {
            name: self.name.clone(),
            instructions: self.instructions.clone(),
            fields: Self::normalize_order(inputs),
        }
    }

    pub fn append_field(&self, field: SignatureField) -> Self {
        let mut fields = self.fields.clone();
        fields.push(field);
        Self {
            name: self.name.clone(),
            instructions: self.instructions.clone(),
            fields: Self::normalize_order(fields),
        }
    }

    pub fn delete_field(&self, name: &str) -> Self {
        let mut next = self.clone();
        next.fields.retain(|f| f.name != name);
        next
    }

    pub fn dump_state(&self) -> Value {
        json!({
            "name": self.name,
            "signature": self.signature_string(),
            "instructions": self.instructions,
            "fields": self.fields,
        })
    }

    pub fn load_state(val: &Value) -> Result<Self, String> {
        let name = val["name"].as_str().unwrap_or("LoadedSignature").to_string();
        let instructions = val["instructions"].as_str().unwrap_or("").to_string();
        let fields: Vec<SignatureField> = serde_json::from_value(val["fields"].clone())
            .map_err(|e| format!("invalid signature fields: {e}"))?;
        Ok(Self::new(name, instructions, fields))
    }
}

fn split_top_level_commas(input: &str) -> Vec<&str> {
    let mut parts = Vec::new();
    let mut depth = 0usize;
    let mut start = 0usize;
    for (idx, ch) in input.char_indices() {
        match ch {
            '[' | '(' | '{' => depth += 1,
            ']' | ')' | '}' => depth = depth.saturating_sub(1),
            ',' if depth == 0 => {
                parts.push(&input[start..idx]);
                start = idx + 1;
            }
            _ => {}
        }
    }
    parts.push(&input[start..]);
    parts
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum HarnessTarget {
    Omp,
    Claude,
    Codex,
    Agy,
    Direct,
}

impl HarnessTarget {
    pub fn parse(raw: &str) -> Self {
        match raw.trim().to_ascii_lowercase().as_str() {
            "claude" | "claude-code" => Self::Claude,
            "codex" => Self::Codex,
            "agy" | "antigravity" => Self::Agy,
            "direct" | "openai" => Self::Direct,
            _ => Self::Omp,
        }
    }

    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Omp => "omp",
            Self::Claude => "claude",
            Self::Codex => "codex",
            Self::Agy => "agy",
            Self::Direct => "direct",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum AdapterKind {
    Chat,
    XmlTaskSchema,
    Json,
    Harness,
}

impl AdapterKind {
    pub fn parse(raw: &str) -> Self {
        match raw.trim().to_ascii_lowercase().as_str() {
            "chat" | "markdown" | "md" => Self::Chat,
            "xml" | "xml_task_schema" | "meta" | "task_schema" => Self::XmlTaskSchema,
            "json" | "json_schema" => Self::Json,
            _ => Self::Harness,
        }
    }

    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Chat => "chat",
            Self::XmlTaskSchema => "xml_task_schema",
            Self::Json => "json",
            Self::Harness => "harness",
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct PinnedVisualRef {
    pub id: String,
    pub label: String,
    pub media_kind: String,
    #[serde(default)]
    pub path_or_url: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub timestamp_sec: Option<u32>,
    #[serde(default)]
    pub notes: String,
    #[serde(default)]
    pub parent_id: String,
    #[serde(default)]
    pub wins: Vec<String>,
    #[serde(default)]
    pub losses: Vec<String>,
    #[serde(default)]
    pub improvements: Vec<String>,
}

fn xml_escape(s: &str) -> String {
    s.replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
}

pub fn render_signature(
    sig: &SpecSignature,
    adapter: AdapterKind,
    harness: HarnessTarget,
    input_values: &[(String, String)],
    pinned_refs: &[PinnedVisualRef],
) -> String {
    match adapter {
        AdapterKind::Chat => render_chat_adapter(sig, input_values, pinned_refs),
        AdapterKind::XmlTaskSchema => render_xml_adapter(sig, input_values, pinned_refs),
        AdapterKind::Json => render_json_adapter(sig, input_values, pinned_refs),
        AdapterKind::Harness => render_harness_adapter(sig, harness, input_values, pinned_refs),
    }
}

fn format_chat_constraints(c: &FieldConstraints) -> String {
    let mut parts = Vec::new();
    if !c.required {
        parts.push("optional".to_string());
    }
    if let Some(min) = c.min_length {
        parts.push(format!("min_len={min}"));
    }
    if let Some(max) = c.max_length {
        parts.push(format!("max_len={max}"));
    }
    if let Some(pat) = &c.pattern {
        parts.push(format!("pattern={pat}"));
    }
    if let Some(min_i) = c.min_items {
        parts.push(format!("min_items={min_i}"));
    }
    if let Some(max_i) = c.max_items {
        parts.push(format!("max_items={max_i}"));
    }
    if parts.is_empty() {
        String::new()
    } else {
        format!(" [{}]", parts.join(", "))
    }
}

fn render_chat_adapter(
    sig: &SpecSignature,
    input_values: &[(String, String)],
    pinned_refs: &[PinnedVisualRef],
) -> String {
    let mut out = String::new();
    out.push_str(&format!("# Signature: {} (`{}`)\n\n", sig.name, sig.signature_string()));
    out.push_str(&format!("## Instructions\n{}\n\n", sig.instructions));
    out.push_str("## Input Fields\n");
    for f in sig.input_fields() {
        let cs = f.constraints.summary();
        let c_txt = if cs.is_empty() {
            String::new()
        } else {
            format!(" [{}]", cs.join(", "))
        };
        out.push_str(&format!(
            "- **{}** (`{}`: `{}`){}: {}\n",
            f.prefix,
            f.name,
            f.field_type.display_type(),
            c_txt,
            f.desc
        ));
    }
    out.push_str("\n## Output Contract\n");
    for f in sig.output_fields() {
        let c_txt = format_chat_constraints(&f.constraints);
        out.push_str(&format!(
            "- **{}** (`{}`: `{}`){}: {}\n",
            f.prefix,
            f.name,
            f.field_type.display_type(),
            c_txt,
            f.desc
        ));
    }
    if !pinned_refs.is_empty() {
        out.push_str("\n## Pinned Visual & Video Anchors\n");
        for r in pinned_refs {
            let ts = r
                .timestamp_sec
                .map(|t| format!(" @{t}s"))
                .unwrap_or_default();
            out.push_str(&format!(
                "- [{}][{}] {} (`{}{}`) — {}\n",
                r.status.to_uppercase(),
                r.media_kind,
                r.label,
                r.path_or_url,
                ts,
                r.notes
            ));
        }
    }
    if !input_values.is_empty() {
        out.push_str("\n## Bound Input Payload\n");
        for (k, v) in input_values {
            out.push_str(&format!("[[ ## {k} ## ]]\n{v}\n\n"));
        }
    }
    out
}

fn render_xml_adapter(
    sig: &SpecSignature,
    input_values: &[(String, String)],
    pinned_refs: &[PinnedVisualRef],
) -> String {
    let mut out = String::new();
    out.push_str(&format!(
        "<task_schema name=\"{}\" signature=\"{}\">\n",
        xml_escape(&sig.name),
        xml_escape(&sig.signature_string())
    ));
    out.push_str(&format!(
        "  <instructions>{}</instructions>\n",
        xml_escape(&sig.instructions)
    ));
    out.push_str("  <input_slots>\n");
    for f in sig.input_fields() {
        let val = input_values
            .iter()
            .find(|(k, _)| k == &f.name)
            .map(|(_, v)| v.as_str())
            .unwrap_or("");
        let c_attr = xml_constraints_attrs(&f.constraints);
        out.push_str(&format!(
            "    <data name=\"{}\" type=\"{}\" declared_type=\"{}\"{c_attr} desc=\"{}\">{}</data>\n",
            xml_escape(&f.name),
            f.field_type.mime_type(),
            xml_escape(&f.field_type.display_type()),
            xml_escape(&f.desc),
            xml_escape(val)
        ));
    }
    for r in pinned_refs {
        let mime = if r.media_kind == "video" {
            "video/mp4"
        } else {
            "image/png"
        };
        let ts = r
            .timestamp_sec
            .map(|s| format!(" timestamp_sec=\"{s}\""))
            .unwrap_or_default();
        out.push_str(&format!(
            "    <visual_anchor id=\"{}\" type=\"{mime}\" status=\"{}\" label=\"{}\" src=\"{}\"{ts}>{}</visual_anchor>\n",
            xml_escape(&r.id),
            xml_escape(&r.status),
            xml_escape(&r.label),
            xml_escape(&r.path_or_url),
            xml_escape(&r.notes)
        ));
    }
    out.push_str("  </input_slots>\n");
    out.push_str("  <output_schema>\n");
    for f in sig.output_fields() {
        let c_attr = xml_constraints_attrs(&f.constraints);
        out.push_str(&format!(
            "    <result name=\"{}\" type=\"{}\" declared_type=\"{}\"{c_attr} desc=\"{}\" />\n",
            xml_escape(&f.name),
            f.field_type.mime_type(),
            xml_escape(&f.field_type.display_type()),
            xml_escape(&f.desc)
        ));
    }
    out.push_str("  </output_schema>\n");
    out.push_str("</task_schema>\n");
    out
}

fn xml_constraints_attrs(c: &FieldConstraints) -> String {
    let mut attrs = String::new();
    if !c.required {
        attrs.push_str(" required=\"false\"");
    }
    if let Some(min) = c.min_length {
        attrs.push_str(&format!(" min_length=\"{min}\""));
    }
    if let Some(max) = c.max_length {
        attrs.push_str(&format!(" max_length=\"{max}\""));
    }
    if let Some(pat) = &c.pattern {
        attrs.push_str(&format!(" pattern=\"{}\"", xml_escape(pat)));
    }
    if let Some(min_i) = c.min_items {
        attrs.push_str(&format!(" min_items=\"{min_i}\""));
    }
    if let Some(max_i) = c.max_items {
        attrs.push_str(&format!(" max_items=\"{max_i}\""));
    }
    attrs
}

fn render_json_adapter(
    sig: &SpecSignature,
    input_values: &[(String, String)],
    pinned_refs: &[PinnedVisualRef],
) -> String {
    let inputs_map: serde_json::Map<String, Value> = input_values
        .iter()
        .map(|(k, v)| (k.clone(), Value::String(v.clone())))
        .collect();
    let payload = json!({
        "signature": sig.dump_state(),
        "pinned_visual_refs": pinned_refs,
        "bound_inputs": inputs_map,
    });
    serde_json::to_string_pretty(&payload).unwrap_or_else(|_| "{}".to_string())
}

fn harness_header_read_only(harness: HarnessTarget) -> &'static str {
    match harness {
        HarnessTarget::Omp => "## Harness Execution Contract (omp · read-only)\n- Answer from verified files without editing code; cite exact `path:line` anchors.",
        HarnessTarget::Claude => "## Harness Execution Contract (claude · read-only)\n- Read-only inspection; cite observed evidence without modifying files.",
        HarnessTarget::Codex => "## Harness Execution Contract (codex · read-only)\n- Read-only analysis only; do not edit files or mutate workspace state.",
        HarnessTarget::Agy => "## Harness Execution Contract (agy · read-only)\n- Inspect pinned references and repository files without making edits.",
        HarnessTarget::Direct => "## Harness Execution Contract (direct · read-only)\n- Satisfy every declared read-only OutputField with verified citations.",
    }
}

fn harness_header_edit(harness: HarnessTarget) -> &'static str {
    match harness {
        HarnessTarget::Omp => "## Harness Execution Contract (omp)\n- Lock Spec-to-100 proofs before edits (`dmb start` / `dmb spec init`).\n- Respect active `.deepmodebot/scope-contract.json` anchors & delta allow_paths.\n- Verify with real-artifact proof + `dmb prove` before yielding.",
        HarnessTarget::Claude => "## Harness Execution Contract (claude)\n- Operate within declared Signature output fields and ScopeContract.\n- Inspect pinned visual/video reference slots before modifying UI or assets.\n- Prove every deliverable with executable commands.",
        HarnessTarget::Codex => "## Harness Execution Contract (codex)\n- Execute bounded delta edits against declared allow_paths only.\n- Do not touch read-only anchor files; run targeted tests and report proof.",
        HarnessTarget::Agy => "## Harness Execution Contract (agy)\n- Follow the multi-modal `<task_schema>` input slots and visual anchors.\n- Run full verification and record wins/losses against pinned references.",
        HarnessTarget::Direct => "## Harness Execution Contract (direct)\n- Return every declared OutputField cleanly in order with zero omitted constraints.",
    }
}

fn render_harness_adapter(
    sig: &SpecSignature,
    harness: HarnessTarget,
    input_values: &[(String, String)],
    pinned_refs: &[PinnedVisualRef],
) -> String {
    let is_read_only = sig.name.contains("ReadOnly")
        || sig
            .output_fields()
            .all(|f| f.name != "bounded_delta_patch" && !matches!(f.field_type, FieldType::Code));
    let header = if is_read_only {
        harness_header_read_only(harness)
    } else {
        harness_header_edit(harness)
    };
    let xml = render_xml_adapter(sig, input_values, pinned_refs);
    format!("{header}\n\n{xml}")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn translator_signature_parse_mutate_and_adapters_separate_spec_from_syntax() {
        let base = SpecSignature::parse(
            "vague_prompt, visual_refs: list[Image], ref_videos: list[Video] -> domain_spec, patch_delta: Code, verdict: Literal[\"win\", \"loss\", \"improved\"]",
            Some("Translate vague idea into an executable domain-grounded specification."),
        )
        .unwrap();
        assert_eq!(base.input_fields().count(), 3);
        assert_eq!(base.output_fields().count(), 3);
        assert_eq!(infer_prefix("vague_prompt"), "Vague Prompt");
        assert_eq!(infer_prefix("refVideos"), "Ref Videos");

        let mutated = base
            .with_updated_field("vague_prompt", Some("Raw operator prompt"), None, None)
            .append_instructions("Enforce anchor/delta scope boundaries.");
        assert!(!base.equals(&mutated));
        assert!(!base.instructions.contains("anchor/delta"));
        assert!(mutated.instructions.contains("anchor/delta"));

        let restored = SpecSignature::load_state(&mutated.dump_state()).unwrap();
        assert!(mutated.equals(&restored));

        let refs = vec![PinnedVisualRef {
            id: "node-1".into(),
            label: "king · try A".into(),
            media_kind: "image".into(),
            path_or_url: "refs/king-try-a.png".into(),
            status: "anchor".into(),
            timestamp_sec: None,
            notes: "Keep silhouette and palette".into(),
            parent_id: String::new(),
            wins: vec!["Crisp silhouette".into()],
            losses: vec![],
            improvements: vec!["Tighten shadow frame".into()],
        }];
        let bound = vec![("vague_prompt".into(), "make boss attack look sick".into())];
        let chat = render_signature(&mutated, AdapterKind::Chat, HarnessTarget::Omp, &bound, &refs);
        let xml = render_signature(&mutated, AdapterKind::XmlTaskSchema, HarnessTarget::Omp, &bound, &refs);
        let json = render_signature(&mutated, AdapterKind::Json, HarnessTarget::Omp, &bound, &refs);
        let omp = render_signature(&mutated, AdapterKind::Harness, HarnessTarget::Omp, &bound, &refs);
        let codex = render_signature(&mutated, AdapterKind::Harness, HarnessTarget::Codex, &bound, &refs);

        assert!(chat.contains("## Output Contract"));
        assert!(xml.contains("<task_schema") && xml.contains("<visual_anchor"));
        assert!(json.contains("\"pinned_visual_refs\""));
        assert!(omp.contains("Harness Execution Contract (omp)"));
        assert!(codex.contains("Harness Execution Contract (codex)"));
        assert_ne!(omp, codex);
    }
}
