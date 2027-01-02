package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DlModelReport struct {
	BlockPath         string   `json:"block_path,required"`
	CardLicense       *string  `json:"card_license"`
	Dir               string   `json:"dir,required"`
	GqaRatio          int      `json:"gqa_ratio,required"`
	HasChatTemplate   bool     `json:"has_chat_template,required"`
	HiddenSize        int      `json:"hidden_size,required"`
	ModelType         string   `json:"model_type,required"`
	NumAttentionHeads int      `json:"num_attention_heads,required"`
	NumHiddenLayers   int      `json:"num_hidden_layers,required"`
	NumKeyValueHeads  int      `json:"num_key_value_heads,required"`
	OK                bool     `json:"ok,required"`
	SafetensorsShards int      `json:"safetensors_shards,required"`
	TorchDtype        string   `json:"torch_dtype,required"`
	VocabSize         int      `json:"vocab_size,required"`
	Warnings          []string `json:"warnings,required"`
}

func dlCardScalar(value string) *string {
	if strings.HasPrefix(value, "\"") {
		v, err := jsonx.Decode[string](value)
		if err != nil {
			return nil
		}
		return new(v)
	}
	if strings.HasPrefix(value, "'") {
		return new(rt.Replace(ciUnquote(value), "''", "'"))
	}
	if value == "" || strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{") || ciIn([]string{"~", "null", "false", "true"}, rt.AsciiLower(value)) {
		return nil
	}
	numeric := rt.Try(rt.ParseFloat(value)).Option()
	if numeric != nil {
		return nil
	}
	return new(value)
}

func dlCardLicense(text string) *string {
	end, ok := rt.Find(text, "\n---\n")
	if !ok {
		return nil
	}
	if end < 4 {
		return nil
	}
	yaml := text[4:end]
	if guardYamlFlow(yaml) != nil {
		return nil
	}
	if result := rt.Try(jsonx.Parse(yaml)); result.Err == nil {
		return hookString(result.Value, "license")
	}
	lines := rt.Lines(yaml)
	var indent *int
	var result2 *string
	i := 0
	for i < len(lines) {
		raw := lines[i]
		i++
		row := rt.Trim(ciNoComment(raw))
		if row == "" {
			continue
		}
		depth := ciIndent(raw)
		if indent == nil {
			indent = new(depth)
		}
		if !rt.Equal(indent, new(depth)) {
			continue
		}
		colon, ok2 := rt.Find(row, ":")
		if !ok2 {
			continue
		}
		if ciUnquote(row[:colon]) != "license" {
			continue
		}
		if result2 != nil {
			return nil
		}
		value := rt.Trim(row[colon+1 : len(row)])
		if ciIn([]string{"|", "|-", "|+", ">", ">-", ">+"}, value) {
			block := ciBlock(lines, &i, depth, strings.HasPrefix(value, ">"))
			if !(block == "") && !strings.HasSuffix(value, "-") {
				block += "\n"
			}
			result2 = new(block)
		} else {
			result2 = dlCardScalar(value)
		}
	}
	return result2
}

func dlAuditModel(h *Host, dir string) (DlModelReport, error) {
	path := nativeJoin(dir, "config.json")
	if !fileExists(h, path) {
		return DlModelReport{}, UsageError{Message: "missing config.json in " + dir}
	}
	raw, err := dlReadFile(h, path, "config.json")
	if err != nil {
		return DlModelReport{}, err
	}
	cfg, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return DlModelReport{}, UsageError{Message: "invalid config.json: " + guardJSONError(raw, bad)}
	}
	modelType := boardDisplay(cfg, "model_type", "unknown")
	var blockPath string
	switch modelType {
	case "gpt2", "gpt_bigcode", "falcon":
		blockPath = "transformer.h"
	case "gpt_neox":
		blockPath = "gpt_neox.layers"
	case "qwen3_vl", "llava", "paligemma":
		blockPath = "model.language_model.layers"
	default:
		blockPath = "model.layers"
	}
	hidden := cqAckNumber(cfg, "hidden_size")
	layers := cqAckNumber(cfg, "num_hidden_layers")
	heads := cqAckNumber(cfg, "num_attention_heads")
	v, _ := cfg.Get("num_key_value_heads")
	kv := rt.Or(v.AsInt(), heads)
	tok, _ := h.Fs.ReadText(nativeJoin(dir, "tokenizer_config.json"))
	v2, err := jsonx.Parse(tok)
	if err != nil {
		v2 = jsonx.Value{}
	}
	template, _ := v2.Get("chat_template")
	var warnings []string
	var cardLicense *string
	readme := nativeJoin(dir, "README.md")
	if fileExists(h, readme) {
		card := rt.Try(h.Fs.ReadText(readme)).Option()
		if card != nil {
			text := rt.Replace(*card, "\r\n", "\n")
			if strings.HasPrefix(text, "---\n") {
				cardLicense = dlCardLicense(text)
			} else {
				warnings = append(warnings, "README.md model card is missing YAML frontmatter")
			}
		}
	} else {
		warnings = append(warnings, "missing README.md model card")
	}
	if cardLicense == nil {
		warnings = append(warnings, "model card does not declare a license")
	}
	shards := 0
	v3, _ := h.Fs.List(dir)
	for _, item := range v3 {
		if item.Name != ".safetensors" && strings.HasSuffix(item.Name, ".safetensors") {
			shards++
		}
	}
	var v4 int
	if kv > 0 {
		v4 = heads / kv
	} else {
		v4 = 0
	}
	return DlModelReport{
		BlockPath:         blockPath,
		CardLicense:       cardLicense,
		Dir:               dir,
		GqaRatio:          v4,
		HasChatTemplate:   !template.IsNull(),
		HiddenSize:        hidden,
		ModelType:         modelType,
		NumAttentionHeads: heads,
		NumHiddenLayers:   layers,
		NumKeyValueHeads:  kv,
		OK:                hidden > 0 && layers > 0,
		SafetensorsShards: shards,
		TorchDtype:        boardDisplay(cfg, "torch_dtype", "unknown"),
		VocabSize:         cqAckNumber(cfg, "vocab_size"),
		Warnings:          warnings,
	}, nil
}

func dlModelSummary(rep DlModelReport) string {
	var license string
	if rep.CardLicense != nil {
		license = "String(" + simDebug(*rep.CardLicense) + ")"
	} else {
		license = "Null"
	}
	var out strings.Builder
	out.WriteString("hf-passes " + rep.Dir + ": type=" + rep.ModelType + " blocks=" + rep.BlockPath + " layers=" + strconv.Itoa(rep.NumHiddenLayers) + " hidden=" + strconv.Itoa(rep.HiddenSize) + " dtype=" + rep.TorchDtype + " license=" + license + "\n")
	for _, warning := range rep.Warnings {
		out.WriteString("  warn: " + warning + "\n")
	}
	return out.String()
}

func dlModelCLI(h *Host, args []string) (byte, error) {
	dir := ""
	for _, item := range args {
		if dir == "" && !strings.HasPrefix(item, "-") {
			dir = item
		}
	}
	if dir == "" {
		h.Stdio.Eprintln("dl hf-passes: missing <model-dir>")
		return 2, nil
	}
	report, err := dlAuditModel(h, dir)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dl hf-passes: " + failure.Message)
		return 1, nil
	}
	if slices.Contains(args, "--json") {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(report)) + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte(dlModelSummary(report))); err != nil {
		return 0, err
	}
	return 0, nil
}

func dlCLI(h *Host, args []string) (byte, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		sub = "help"
	}
	switch sub {
	case "-h", "--help", "help":
		if err := h.Stdio.Write([]byte(`Usage:
dmb dl wsp inspect <checkpoint.safetensors|weights.json|dir> [--no-ranks] [--json]
dmb dl wsp stats --orig 1,0,1 --edited 1,1,1 [--json]
dmb dl wsp budget <workdir> <init|spend|refund|status> [--total N] [--kind K] [--note N]
dmb dl hf-passes <model-dir> [--json]
`)); err != nil {
			return 0, err
		}
		return 0, nil
	case "wsp":
		var rest []string
		if len(args) > 2 {
			rest = slices.Clone(args[2:len(args)])
		} else {
			rest = []string{}
		}
		v, ok2 := rt.At(args, 1)
		if !ok2 {
			v = "help"
		}
		switch v {
		case "inspect":
			v2, err := dlInspectCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v2, nil
		case "stats":
			v3, err := dlStatsCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v3, nil
		case "budget":
			v4, err := dlBudgetCLI(h, rest)
			if err != nil {
				return 0, err
			}
			return v4, nil
		default:
			if err := h.Stdio.Write([]byte("Usage: dmb dl wsp <inspect|stats|budget> ...\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
	case "hf-passes":
		v2, err := dlModelCLI(h, slices.Clone(args[1:len(args)]))
		if err != nil {
			return 0, err
		}
		return v2, nil
	default:
		h.Stdio.Eprintln("dl: unknown subcommand " + simDebug(sub) + " (expected wsp or hf-passes)")
		return 2, nil
	}
}
