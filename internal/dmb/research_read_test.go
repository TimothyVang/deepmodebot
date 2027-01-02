package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchRead_ResearchReadsAPIDocumentsWithoutConflatingAbstractsAndArticles(t *testing.T) {
	found := rhDocument("https://openalex.org/W42")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	paper := *found
	raw := `{"id":"https://openalex.org/W42","is_retracted":false,"abstract_inverted_index":{"fast":[1,3],"Not":[0],"or":[2]},"referenced_works":["https://openalex.org/W1"]}`
	found2 := rhDecodeDocument(paper, raw)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	body := *found2
	if !(body.Text == "Not fast or fast" && rt.Equal(body.Links, []string{"https://openalex.org/W1"})) {
		t.Fatal("assert failed: !(body.Text == \"Not fast or fast\" && rt.Equal(body.Links, []string{\"https://openalex.org/W1\"}))")
	}
	if rhDecodeDocument(paper, rt.Replace(raw, "false", "true")) != nil {
		t.Fatal("assert failed: rhDecodeDocument(paper, rt.Replace(raw, \"false\", \"true\")) != nil")
	}
	if rhDecodeDocument(paper, rt.Replace(raw, "1,3", "1,999999")) != nil {
		t.Fatal("assert failed: rhDecodeDocument(paper, rt.Replace(raw, \"1,3\", \"1,999999\")) != nil")
	}
	found3 := rhDocument("https://github.com/Team/Docs")
	if found3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	repo := *found3
	if repo.Endpoint != "https://api.github.com/repos/team/docs/readme" {
		t.Fatal("assert failed: repo.Endpoint != \"https://api.github.com/repos/team/docs/readme\"")
	}
	found4 := rhDecodeDocument(repo, `{"encoding":"base64","content":"SGVs\nbG8="}`)
	if found4 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	readme := *found4
	if readme.Text != "Hello" {
		t.Fatal("assert failed: readme.Text != \"Hello\"")
	}
	for _, url := range []string{"https://github.com.evil.org/a/b", "https://github.com/a/..", "https://github.com/a/b?token=x", "https://arxiv.org/abs/1234.0001/../x", "https://openalex.org/W1#x"} {
		if rhDocument(url) != nil {
			t.Fatal("assert failed: rhDocument(url) != nil")
		}
	}
}
