package dmb

import (
	"testing"
)

func Test_PrVoiceClean_PrThreadCleanupPreservesInlineCodeAndStripsCommentsAndFencedBlocks(t *testing.T) {
	if ptClean("a<!-- hidden -->`<em>` &amp; b```text\nomit```c") != "a`<em>` & bc" {
		t.Fatal("assert failed: ptClean(\"a<!-- hidden -->`<em>` &amp; b```text\\nomit```c\") != \"a`<em>` & bc\"")
	}
	if ptClean("<p>keep</p><!-- hidden") != " keep " {
		t.Fatal("assert failed: ptClean(\"<p>keep</p><!-- hidden\") != \" keep \"")
	}
	if ptClean("a```unclosed") != "a```unclosed" {
		t.Fatal("assert failed: ptClean(\"a```unclosed\") != \"a```unclosed\"")
	}
	if ptClip("a🎯b", new(2)) != "a🎯" {
		t.Fatal("assert failed: ptClip(\"a🎯b\", new(2)) != \"a🎯\"")
	}
	if ptUnescapeHTML("&#39;&#x27;&nbsp;&#X1f3af;&bogus;&#xD800;") != "''\u00a0🎯&bogus;&#xD800;" {
		t.Fatal("assert failed: ptUnescapeHTML(\"&#39;&#x27;&nbsp;&#X1f3af;&bogus;&#xD800;\") != \"''\\u00a0🎯&bogus;&#xD800;\"")
	}
	if ptUnescapeHTML("&#00000651;&#0000065z;&#x+41;") != "A&#0000065z;&#x+41;" {
		t.Fatal("assert failed: ptUnescapeHTML(\"&#00000651;&#0000065z;&#x+41;\") != \"A&#0000065z;&#x+41;\"")
	}
}
