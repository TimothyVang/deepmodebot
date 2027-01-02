package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_BrandConfig_BrandValidationNormalizesLinksAndEnforcesByteLimitsAndColorFormats(t *testing.T) {
	b := BrandSpec{
		Name:           "Acme",
		DisplayName:    "Acme",
		Slug:           "acme",
		CommandName:    "go",
		MainSkillName:  "acme",
		StackSkillName: "acme-stack",
		EnvPrefix:      "ACME",
		BotTrigger:     "/review",
		Tagline:        "sample",
		Description:    "fixture",
		Author:         BrandAuthor{Name: "test", URL: "https://example.org/author/"},
		Homepage:       "https://example.org///",
		Repo:           "example/acme",
		SupportUrl:     "https://example.org/help",
		Logo:           "logo.svg",
		Favicon:        "favicon.svg",
		Colors:         BrandColors{Primary: "#123456", Accent: "#aabbcc", Background: "#000000", Surface: "#000000", Text: "#ffffff", Muted: "#aaaaaa"},
	}
	if err := brandValidate(&b); err != nil {
		t.Fatal(err)
	}
	if !(b.Homepage == "https://example.org/" && b.Author.URL == "https://example.org/author") {
		t.Fatal("assert failed: !(b.Homepage == \"https://example.org/\" && b.Author.URL == \"https://example.org/author\")")
	}
	b.Colors.Muted = "red"
	if rt.TryUnit(brandValidate(&b)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(brandValidate(&b)).Err == nil")
	}
	if rt.TryUnit(brandLimit("name", "éé", 3)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(brandLimit(\"name\", \"éé\", 3)).Err == nil")
	}
}
