package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DlCLI_LocalModelAuditReadsModelConfigurationTemplateShardsAndLicenseWithoutOpeningWeights(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	dir := "/.scratch/model"
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if rt.Try(dlAuditModel(h, dir)).Err == nil {
		t.Fatal("assert failed: rt.Try(dlAuditModel(h, dir)).Err == nil")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "config.json"), `{"model_type":"qwen2","hidden_size":1024,"num_hidden_layers":24,"num_attention_heads":16,"num_key_value_heads":4,"torch_dtype":"bfloat16"}`); err != nil {
		t.Fatal(err)
	}
	missing, err := dlAuditModel(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !(missing.OK && len(missing.Warnings) == 2 && !missing.HasChatTemplate) {
		t.Fatal("assert failed: !(missing.OK && len(missing.Warnings) == 2 && !missing.HasChatTemplate)")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "README.md"), "---\r\nlicense: apache-2.0 # public\r\n---\r\n# Model Card\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "tokenizer_config.json"), `{"chat_template":"example"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "weights.safetensors"), ""); err != nil {
		t.Fatal(err)
	}
	rep, err := dlAuditModel(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !(rep.OK && rep.BlockPath == "model.layers" && rep.GqaRatio == 4) {
		t.Fatal("assert failed: !(rep.OK && rep.BlockPath == \"model.layers\" && rep.GqaRatio == 4)")
	}
	if !(rep.HasChatTemplate && rep.SafetensorsShards == 1 && len(rep.Warnings) == 0) {
		t.Fatal("assert failed: !(rep.HasChatTemplate && rep.SafetensorsShards == 1 && len(rep.Warnings) == 0)")
	}
	if !rt.Equal(rep.CardLicense, new("apache-2.0")) {
		t.Fatal("assert failed: !rt.Equal(rep.CardLicense, new(\"apache-2.0\"))")
	}
	if !strings.HasSuffix(dlModelSummary(rep), "license=String(\"apache-2.0\")\n") {
		t.Fatal("assert failed: !strings.HasSuffix(dlModelSummary(rep), \"license=String(\\\"apache-2.0\\\")\\n\")")
	}
}

func Test_DlCLI_ModelCardLicenseRequiresATopLevelStringAndAClosedHeader(t *testing.T) {
	if !rt.Equal(dlCardLicense("---\nlicense: 'mit'\n---\n"), new("mit")) {
		t.Fatal("assert failed: !rt.Equal(dlCardLicense(\"---\\nlicense: 'mit'\\n---\\n\"), new(\"mit\"))")
	}
	if dlCardLicense(`---
owner:
  license: nested
---
`) != nil {
		t.Fatal("assert failed: dlCardLicense(`---\nowner:\n  license: nested\n---\n`) != nil")
	}
	if dlCardLicense("---\nlicense: null\n---\n") != nil {
		t.Fatal("assert failed: dlCardLicense(\"---\\nlicense: null\\n---\\n\") != nil")
	}
	if dlCardLicense("---\nlicense: [mit]\n---\n") != nil {
		t.Fatal("assert failed: dlCardLicense(\"---\\nlicense: [mit]\\n---\\n\") != nil")
	}
	if dlCardLicense("---\nlicense: mit\n---") != nil {
		t.Fatal("assert failed: dlCardLicense(\"---\\nlicense: mit\\n---\") != nil")
	}
}
