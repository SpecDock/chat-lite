package chat

import (
	"strings"
	"testing"
)

func sampleChoiceArgs() map[string]any {
	return map[string]any{
		"questions": []any{
			map[string]any{
				"question":     "用哪种方案实现？",
				"header":       "方案选择",
				"multiSelect":  false,
				"options": []any{
					map[string]any{"label": "方案 A", "description": "最快上线"},
					map[string]any{"label": "方案 B", "description": "更易扩展"},
				},
			},
			map[string]any{
				"question":    "需要哪些附加能力？",
				"multiSelect": true,
				"options": []any{
					map[string]any{"label": "导出"},
					map[string]any{"label": "分享"},
				},
			},
		},
	}
}

func TestAskUserQuestionDeclaredAndAllowed(t *testing.T) {
	if !knownToolName("ask_user_question") {
		t.Fatal("ask_user_question missing from knownToolName whitelist")
	}
	found := false
	for _, item := range openAITools() {
		fn, _ := item.(map[string]any)
		spec, _ := fn["function"].(map[string]any)
		if spec["name"] == "ask_user_question" {
			found = true
		}
	}
	if !found {
		t.Fatal("ask_user_question missing from openAITools")
	}
}

func TestParseChoiceRequestNormalizes(t *testing.T) {
	req, err := ParseChoiceRequest(sampleChoiceArgs())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(req.ID, "ask_") {
		t.Fatalf("bad request id: %s", req.ID)
	}
	if len(req.Questions) != 2 {
		t.Fatalf("expected 2 questions, got %d", len(req.Questions))
	}
	if got := []rune(req.Questions[0].Header); len(got) > maxChoiceHeader {
		t.Fatalf("header too long: %s", req.Questions[0].Header)
	}
	if req.Questions[0].Options[0].Description != "最快上线" {
		t.Fatalf("description lost: %+v", req.Questions[0].Options[0])
	}
	if !req.Questions[1].MultiSelect {
		t.Fatal("second question should be multiSelect")
	}
}

func TestParseChoiceRequestRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
	}{
		{"empty", map[string]any{}},
		{"duplicate options", map[string]any{"questions": []any{map[string]any{
			"question": "选一个",
			"options": []any{
				map[string]any{"label": "A"},
				map[string]any{"label": "a"},
			},
		}}}},
		{"single option", map[string]any{"questions": []any{map[string]any{
			"question": "选一个",
			"options": []any{map[string]any{"label": "A"}},
		}}}},
		{"missing question", map[string]any{"questions": []any{map[string]any{
			"options": []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}},
		}}}},
	}
	for _, tc := range cases {
		if _, err := ParseChoiceRequest(tc.args); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestChoiceAnswerValidationAndFormat(t *testing.T) {
	req, err := ParseChoiceRequest(sampleChoiceArgs())
	if err != nil {
		t.Fatal(err)
	}
	valid := ChoiceAnswer{
		ID:     req.ID,
		Action: "submit",
		Answers: []ChoiceAnswerItem{
			{QuestionID: "q1", Selected: []string{"方案 A"}},
			{QuestionID: "q2", Selected: []string{"导出", "分享"}},
		},
	}
	if err := ValidateChoiceAnswer(req, valid); err != nil {
		t.Fatalf("valid answer rejected: %v", err)
	}
	formatted := FormatChoiceAnswer(req, valid)
	if !strings.Contains(formatted, "方案 A") || !strings.Contains(formatted, "- 导出\n- 分享") {
		t.Fatalf("unexpected formatted answer: %s", formatted)
	}

	other := ChoiceAnswer{
		ID:     req.ID,
		Action: "submit",
		Answers: []ChoiceAnswerItem{
			{QuestionID: "q1", Selected: []string{"方案 A"}, Other: "先给我对比表"},
			{QuestionID: "q2", Selected: []string{"导出"}},
		},
	}
	if err := ValidateChoiceAnswer(req, other); err != nil {
		t.Fatalf("other answer rejected: %v", err)
	}
	formatted = FormatChoiceAnswer(req, other)
	if !strings.Contains(formatted, "用户自定义回答：先给我对比表") || strings.Contains(formatted, "方案 A") {
		t.Fatalf("other should override selected: %s", formatted)
	}

	cancel := ChoiceAnswer{ID: req.ID, Action: "cancel"}
	if err := ValidateChoiceAnswer(req, cancel); err != nil {
		t.Fatalf("cancel rejected: %v", err)
	}
	if !strings.Contains(FormatChoiceAnswer(req, cancel), "用户取消了本次选择") {
		t.Fatal("cancel message missing")
	}

	invalid := ChoiceAnswer{
		ID:     req.ID,
		Action: "submit",
		Answers: []ChoiceAnswerItem{
			{QuestionID: "q1", Selected: []string{"方案 A", "方案 B"}},
			{QuestionID: "q2", Selected: []string{"导出"}},
		},
	}
	if err := ValidateChoiceAnswer(req, invalid); err == nil {
		t.Fatal("expected single-select violation")
	}
}
