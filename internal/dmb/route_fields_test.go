package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RouteFields_RouteFieldsPreferLocalModesUnlessQualifiedNormalizeReferencesAndRetainSecondaryOrder(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/skills/plan"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/skills/plan/more.md", "details"); err != nil {
		t.Fatal(err)
	}
	catalog := routeTestCatalog()
	decision, err := jsonx.Parse(`{"primary_mode":" plan ","secondary_techniques":[" x ",null,"","x"],"reference_skills":["plan","skill://plan/","plan//more.md"],"size":" M ","self_grill":"checks","confidence":"0.5","deliverables":[{}],"decoded_intent":" task ","hardcore_mode":false,"hardcore_ceiling":" S "}`)
	if err != nil {
		t.Fatal(err)
	}
	var errorsValue []string
	fields := routeFields(h, decision, catalog, &errorsValue)
	if len(errorsValue) != 0 {
		t.Fatal("assert failed: len(errorsValue) != 0")
	}
	if !(fields.Primary == "plan" && fields.RouteFile == "plan.md") {
		t.Fatal("assert failed: !(fields.Primary == \"plan\" && fields.RouteFile == \"plan.md\")")
	}
	if !(len(fields.RefList) == 2 && fields.RefList[0] == "skill://plan" && fields.RefList[1] == "skill://plan/more.md") {
		t.Fatal("assert failed: !(len(fields.RefList) == 2 && fields.RefList[0] == \"skill://plan\" && fields.RefList[1] == \"skill://plan/more.md\")")
	}
	if !(strings.Join(fields.SecList, ",") == "x,x" && fields.Confidence == 0.5) {
		t.Fatal("assert failed: !(strings.Join(fields.SecList, \",\") == \"x,x\" && fields.Confidence == 0.5)")
	}
	if !(!fields.HardcoreMode && fields.HardcoreCeiling == "S") {
		t.Fatal("assert failed: !(!fields.HardcoreMode && fields.HardcoreCeiling == \"S\")")
	}
	if !(fields.DecodedIntent == "task" && fields.Size == "M") {
		t.Fatal("assert failed: !(fields.DecodedIntent == \"task\" && fields.Size == \"M\")")
	}
	if routeValidateFile(h, "skill://plan", "plan", "", catalog, &errorsValue) != "skill://plan" {
		t.Fatal("assert failed: routeValidateFile(h, \"skill://plan\", \"plan\", \"\", catalog, &errorsValue) != \"skill://plan\"")
	}
	if routeValidateFile(h, "plan", "plan", "skill://plan/more.md", catalog, &errorsValue) != "skill://plan/more.md" {
		t.Fatal("assert failed: routeValidateFile(h, \"plan\", \"plan\", \"skill://plan/more.md\", catalog, &errorsValue) != \"skill://plan/more.md\"")
	}
	if len(errorsValue) != 0 {
		t.Fatal("assert failed: len(errorsValue) != 0")
	}
}

func Test_RouteFields_RouteFieldsRejectEscapesAndMalformedDecisionsInStableOrder(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/skills/plan"); err != nil {
		t.Fatal(err)
	}
	decision, err := jsonx.Parse(`{"primary_mode":"plan","route_file":"skill://plan/../other","reference_skills":["plan/unknown","plan/../more","other","skill://"],"secondary_techniques":true,"confidence":2,"hardcore_mode":null}`)
	if err != nil {
		t.Fatal(err)
	}
	var errorsValue []string
	fields := routeFields(h, decision, routeTestCatalog(), &errorsValue)
	if !(len(fields.RefList) == 0 && fields.HardcoreMode) {
		t.Fatal("assert failed: !(len(fields.RefList) == 0 && fields.HardcoreMode)")
	}
	if len(errorsValue) != 12 {
		t.Fatal("assert failed: len(errorsValue) != 12")
	}
	if !strings.HasSuffix(errorsValue[0], "escapes skill root") {
		t.Fatal("assert failed: !strings.HasSuffix(errorsValue[0], \"escapes skill root\")")
	}
	if !strings.HasSuffix(errorsValue[2], "does not exist on disk") {
		t.Fatal("assert failed: !strings.HasSuffix(errorsValue[2], \"does not exist on disk\")")
	}
	if !strings.HasSuffix(errorsValue[3], "escapes skill root") {
		t.Fatal("assert failed: !strings.HasSuffix(errorsValue[3], \"escapes skill root\")")
	}
	if !strings.HasPrefix(errorsValue[4], "unknown reference_skill") {
		t.Fatal("assert failed: !strings.HasPrefix(errorsValue[4], \"unknown reference_skill\")")
	}
	if !strings.HasPrefix(errorsValue[5], "invalid reference_skill") {
		t.Fatal("assert failed: !strings.HasPrefix(errorsValue[5], \"invalid reference_skill\")")
	}
	if errorsValue[8] != "confidence 2 out of range [0.0, 1.0]" {
		t.Fatal("assert failed: errorsValue[8] != \"confidence 2 out of range [0.0, 1.0]\"")
	}
	if errorsValue[11] != "hardcore_mode must be boolean, got null" {
		t.Fatal("assert failed: errorsValue[11] != \"hardcore_mode must be boolean, got null\"")
	}
}
