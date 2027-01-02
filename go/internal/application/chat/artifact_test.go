package chat

import "testing"

func TestRenderArtifactDeclaredAndAllowed(t *testing.T) {
	if !knownToolName("render_artifact") {
		t.Fatal("render_artifact missing from knownToolName whitelist")
	}
	found := false
	for _, item := range openAITools() {
		fn, _ := item.(map[string]any)
		spec, _ := fn["function"].(map[string]any)
		if spec["name"] == "render_artifact" {
			found = true
		}
	}
	if !found {
		t.Fatal("render_artifact missing from openAITools")
	}
}

func TestArtifactFileName(t *testing.T) {
	cases := map[string]string{
		"":                 "artifact.html",
		"   ":              "artifact.html",
		"chart":            "chart.html",
		"chart.html":       "chart.html",
		"report.HTM":       "report.HTM",
		"../evil":          "evil.html",
		"a/b\\dashboard":   "dashboard.html",
		"数据看板":             "数据看板.html",
		"line\nbreak.html": "linebreak.html",
	}
	for input, want := range cases {
		if got := artifactFileName(input); got != want {
			t.Errorf("artifactFileName(%q) = %q, want %q", input, got, want)
		}
	}
}
