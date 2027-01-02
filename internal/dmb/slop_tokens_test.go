package dmb

import (
	"testing"
)

func Test_SlopTokens_RustCfgRangesSpanOuterAttributesAndIgnoreNestedCommentsAndRawStrings(t *testing.T) {
	src := `/* /* */ #[cfg(test)] mod fake; */
#[allow(dead_code)]
#[cfg(test)]
mod tests {
  let a = r##"}"##;
}
fn production() {}`
	ranges := slopRustRanges(src)
	if !(len(ranges) == 1 && ranges[0].Start == 2 && ranges[0].End == 6) {
		t.Fatal("assert failed: !(len(ranges) == 1 && ranges[0].Start == 2 && ranges[0].End == 6)")
	}
}
