package dmb

import (
	"testing"
)

func Test_Rebrand_RebrandChoosesTheLongestAllowedCommandTriggerPathAndSkillMatch(t *testing.T) {
	src, dst := rebrandFixture()
	rb := rebrandNew(src, dst)
	if rebrandPath(rb, "/deepmodebot:deep fix it") != "/zeta-review:z fix it" {
		t.Fatal("assert failed: rebrandPath(rb, \"/deepmodebot:deep fix it\") != \"/zeta-review:z fix it\"")
	}
	if rebrandPath(rb, "/deepmodebot:review-pr 42") != "/zeta-review:review-pr 42" {
		t.Fatal("assert failed: rebrandPath(rb, \"/deepmodebot:review-pr 42\") != \"/zeta-review:review-pr 42\"")
	}
	if rebrandPath(rb, "$deepmodebot") != "$zeta" {
		t.Fatal("assert failed: rebrandPath(rb, \"$deepmodebot\") != \"$zeta\"")
	}
	if rebrandPath(rb, "run /deep or /deep. /deeper ~/deep") != "run /z or /z. /deeper ~/deep" {
		t.Fatal("assert failed: rebrandPath(rb, \"run /deep or /deep. /deeper ~/deep\") != \"run /z or /z. /deeper ~/deep\"")
	}
	if rebrandPath(rb, "@deepmodebot continue") != "/zeta-bot continue" {
		t.Fatal("assert failed: rebrandPath(rb, \"@deepmodebot continue\") != \"/zeta-bot continue\"")
	}
	if rebrandPath(rb, "skill://deepmodebot and skill://deep-stack") != "skill://zeta and skill://zeta-stack" {
		t.Fatal("assert failed: rebrandPath(rb, \"skill://deepmodebot and skill://deep-stack\") != \"skill://zeta and skill://zeta-stack\"")
	}
	if rebrandPath(rb, "DEEPMODEBOT_CONFIG_DIR and export_deepmodebot.py") != "ZETA_CONFIG_DIR and export_zeta_review.py" {
		t.Fatal("assert failed: rebrandPath(rb, \"DEEPMODEBOT_CONFIG_DIR and export_deepmodebot.py\") != \"ZETA_CONFIG_DIR and export_zeta_review.py\"")
	}
	if rebrandPath(rb, "plugins/deepmodebot/commands/deep.md") != "plugins/zeta-review/commands/z.md" {
		t.Fatal("assert failed: rebrandPath(rb, \"plugins/deepmodebot/commands/deep.md\") != \"plugins/zeta-review/commands/z.md\"")
	}
	if rebrandPath(rb, "https://github.com/Example/deepmodebot/issues") != "https://zeta.example/help" {
		t.Fatal("assert failed: rebrandPath(rb, \"https://github.com/Example/deepmodebot/issues\") != \"https://zeta.example/help\"")
	}
	if rebrandPath(rb, "name: deep\r\n  name: deep\n") != "name: z\r\n  name: deep\n" {
		t.Fatal("assert failed: rebrandPath(rb, \"name: deep\\r\\n  name: deep\\n\") != \"name: z\\r\\n  name: deep\\n\"")
	}
	if rebrandFile(rb, "README.md", "deepmodebot is a plugin. Deepmodebot's gates win. A deep model goes deep.") != "Zeta Review is a plugin. Zeta Review's gates win. A deep model goes deep." {
		t.Fatal("assert failed: rebrandFile(rb, \"README.md\", \"deepmodebot is a plugin. Deepmodebot's gates win. A deep model goes deep.\") != \"Zeta Review is a plugin. Zeta Review's gates win. A deep model goes deep.\"")
	}
}

func Test_Rebrand_RebrandEscapesReplacementsInHTMLSVGJSONAndStructuredDataIndependently(t *testing.T) {
	src, dst := rebrandFixture()
	dst.DisplayName = "Zeta <\"A\"> & B"
	rb := rebrandNew(src, dst)
	if rebrandFile(rb, "card.svg", "<text>Deepmodebot</text>") != "<text>Zeta &lt;&quot;A&quot;&gt; &amp; B</text>" {
		t.Fatal("assert failed: rebrandFile(rb, \"card.svg\", \"<text>Deepmodebot</text>\") != \"<text>Zeta &lt;&quot;A&quot;&gt; &amp; B</text>\"")
	}
	json := `{"name":"Deepmodebot"}`
	expected := `{"name":"Zeta \u003c\"A\"> & B"}`
	if rebrandFile(rb, "data.JSON", json) != expected {
		t.Fatal("assert failed: rebrandFile(rb, \"data.JSON\", json) != expected")
	}
	page := "<p>Deepmodebot</p><script type=\"application/ld+json\">\n" + json + "\n</script>"
	if rebrandFile(rb, "page.html", page) != "<p>Zeta &lt;&quot;A&quot;&gt; &amp; B</p><script type=\"application/ld+json\">\n"+expected+"\n</script>" {
		t.Fatal("assert failed: rebrandFile(rb, \"page.html\", page) != \"<p>Zeta &lt;&quot;A&quot;&gt; &amp; B</p><script type=\\\"application/ld+json\\\">\\n\" + expected + \"\\n</script>\"")
	}
}

func Test_Rebrand_RebrandFixesProseArticlesAndKeepsSlugBoundariesDistinctFromIdentifiers(t *testing.T) {
	src, dst := rebrandFixture()
	dst.Name = "Orchid"
	dst.Slug = "orchid-kit"
	rb := rebrandNew(src, dst)
	if rebrandFile(rb, "intro.txt", "A deepmodebot. Start a deepmodebot: now.") != "An Orchid. Start an Orchid: now." {
		t.Fatal("assert failed: rebrandFile(rb, \"intro.txt\", \"A deepmodebot. Start a deepmodebot: now.\") != \"An Orchid. Start an Orchid: now.\"")
	}
	if rebrandPath(rb, "deepmodebot_id mydeepmodebot deepmodebot.json") != "orchid_kit_id mydeepmodebot orchid-kit.json" {
		t.Fatal("assert failed: rebrandPath(rb, \"deepmodebot_id mydeepmodebot deepmodebot.json\") != \"orchid_kit_id mydeepmodebot orchid-kit.json\"")
	}
	reverse := rebrandNew(dst, src)
	if rebrandPath(reverse, "orchid_kit orchidkit Orchid Kit ORCHID-KIT") != "deepmodebot deepmodebot Deepmodebot DEEPMODEBOT" {
		t.Fatal("assert failed: rebrandPath(reverse, \"orchid_kit orchidkit Orchid Kit ORCHID-KIT\") != \"deepmodebot deepmodebot Deepmodebot DEEPMODEBOT\"")
	}
}
