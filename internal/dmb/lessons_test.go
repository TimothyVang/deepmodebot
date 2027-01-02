package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Lessons_LessonSearchNeedsEveryTermAndFiltersTheDomainWithoutCase(t *testing.T) {
	rows, err := lessonsParse(lessonsFixture())
	if err != nil {
		t.Fatal(err)
	}
	if len(lessonsSearch(rows, "ssrf", "")) != 2 {
		t.Fatal("assert failed: len(lessonsSearch(rows, \"ssrf\", \"\")) != 2")
	}
	if len(lessonsSearch(rows, "SSRF proxy", "")) != 1 {
		t.Fatal("assert failed: len(lessonsSearch(rows, \"SSRF proxy\", \"\")) != 1")
	}
	if lessonsSearch(rows, "ssrf", "CLOUD")[0].ID != "b" {
		t.Fatal("assert failed: lessonsSearch(rows, \"ssrf\", \"CLOUD\")[0].ID != \"b\"")
	}
	if len(lessonsSearch(rows, "ssrf absent", "")) != 0 {
		t.Fatal("assert failed: len(lessonsSearch(rows, \"ssrf absent\", \"\")) != 0")
	}
	var many []Lesson
	for range 12 {
		many = append(many, rt.Clone(rows[0]))
	}
	if len(lessonsSearch(many, "", "")) != 10 {
		t.Fatal("assert failed: len(lessonsSearch(many, \"\", \"\")) != 10")
	}
}

func Test_Lessons_LessonCountsAreSortedAndABadRowNamesItsLine(t *testing.T) {
	v, err := lessonsParse(lessonsFixture())
	if err != nil {
		t.Fatal(err)
	}
	if lessonsStats(v) != `{"domains":{"cloud":1,"web":1},"total":2}` {
		t.Fatal("assert failed: lessonsStats(v) != `{\"domains\":{\"cloud\":1,\"web\":1},\"total\":2}`")
	}
	var message string
	subject := rt.Try(lessonsParse(lessonsFixture() + "{\"id\":1}\n"))
	matched := false
	if subject.Err != nil {
		if failure, ok := subject.Err.(UsageError); ok {
			matched = true
			message = failure.Message
		}
	}
	if !matched {
		message = ""
	}
	if !strings.HasPrefix(message, "invalid lesson JSON at line 4:") {
		t.Fatal("assert failed: !strings.HasPrefix(message, \"invalid lesson JSON at line 4:\")")
	}
}
