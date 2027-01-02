package jsonx

import (
	_ "embed"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// The output of the Blood dmb's JSON library for the cases below.
//
//go:embed testdata/blood.txt
var bloodOutput string

type letter int

var letterNames = [...]string{"Alpha", "BetaTwo"}

func (v letter) EnumNames() []string { return letterNames[:] }

type inner struct {
	A int     `json:"a"`
	B *string `json:"b"`
	K letter  `json:"k"`
}

func (v *inner) SetDefaults() { v.A = 1 }

type row struct {
	F  float64             `json:"f,required"`
	Xs []string            `json:"xs"`
	I  inner               `json:"i"`
	M  rt.Map[string, int] `json:"m"`
}

func (v *row) SetDefaults() { v.I.SetDefaults() }

func TestMatchesBlood(t *testing.T) {
	var out strings.Builder
	show := func(args ...any) { fmt.Fprintln(&out, args...) }
	blank := func(f float64) row {
		v := row{F: f}
		v.SetDefaults()
		return v
	}
	for _, f := range []float64{1, 0.1, 1e21, 1e-7, 100000.5, 123456789012345680, math.Copysign(0, -1), 1e300} {
		show(rt.ShowFloat(f), Encode(blank(f)))
	}
	special := blank(2.5)
	special.Xs = []string{"<a>&\u2028\x01\t\"\\/é\x7f"}
	show(Encode(special))
	for _, raw := range []string{`{"f":1}`, `{"f":1,"zz":3}`, `{}`, `{"f":null}`, `{"f":1,"xs":null}`,
		`{"f":1,"i":{"a":1.0}}`, `{"f":1,"i":{"b":null}}`, `{"f":1,"i":{"k":"BetaTwo"}}`, `{"f":1,"i":{"a":-1}}`,
		`{"f":1,"f":2}`, `{"F":1}`, `{"f":1} x`, `{"f":"1"}`, `{"f":1,"m":{"z":1,"a":2}}`} {
		if v, err := Decode[row](raw); err != nil {
			show("BAD", raw)
		} else {
			show(Encode(v))
		}
	}
	v, err := Parse(`{"b":1.50,"a":[1e3,{}],"b":2,"c":"\u00e9\ud83d\ude00"}`)
	if err != nil {
		t.Fatal(err)
	}
	show(v)
	pretty, err := Pretty(v.Encode())
	if err != nil {
		t.Fatal(err)
	}
	show(pretty)
	show(true, -3)
	for _, text := range []string{"01", "1.", " 1 ", "[1,]", `"\x"`, "nul", "\"\t\"", "-", "1e", "[1 2]"} {
		_, err := Parse(text)
		show(text, err == nil)
	}
	got, want := strings.Split(out.String(), "\n"), strings.Split(bloodOutput, "\n")
	for i := range max(len(got), len(want)) {
		g, w := "(nothing)", "(nothing)"
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d\n got %q\nwant %q", i+1, g, w)
		}
	}
}

func TestLastDuplicateWins(t *testing.T) {
	v, err := Parse(`{"a":1,"a":2}`)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := v.Get("a"); !ok || got.Text() != "2" {
		t.Errorf("Get(a) = %v, %v, want 2", got, ok)
	}
}

func TestWholeNumbers(t *testing.T) {
	for text, want := range map[string]bool{"0": true, "7": true, "-0": false, "-1": false, "1.0": false, "1e2": false, "99999999999999999999": false} {
		if got := Number(text).AsInt() != nil; got != want {
			t.Errorf("Number(%s).AsInt() found = %v, want %v", text, got, want)
		}
	}
}

func TestNestingLimit(t *testing.T) {
	deep := strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1)
	var bad Bad
	if _, err := Parse(deep); !errors.As(err, &bad) {
		t.Errorf("Parse of %d levels = %v, want Bad", maxDepth+1, err)
	}
}

// The expected texts were written by Blood for the same struct.
func TestEmptyFieldsAreLeftOut(t *testing.T) {
	type record struct {
		S    string                 `json:"s,omitempty"`
		O    *string                `json:"o,omitempty"`
		V    []string               `json:"v,omitempty"`
		M    rt.Map[string, string] `json:"m,omitempty"`
		OS   *string                `json:"os,omitempty"`
		OV   *[]string              `json:"ov,omitempty"`
		R    *string                `json:"zZ,omitempty"`
		Last int                    `json:"last,required"`
	}
	got := Encode(record{OS: new(""), OV: new([]string{}), R: new("q"), Last: 1})
	if want := `{"os":"","ov":[],"zZ":"q","last":1}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	back, err := Decode[record](`{"zZ":"k","last":1}`)
	if err != nil || back.R == nil || *back.R != "k" {
		t.Errorf("got %+v, %v", back, err)
	}
}
