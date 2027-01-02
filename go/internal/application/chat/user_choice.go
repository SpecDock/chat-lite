package chat

import (
	"context"
	"fmt"
	"strings"

	"chatlite/internal/platform/idgen"
)

const (
	maxChoiceQuestions = 4
	minChoiceOptions   = 2
	maxChoiceOptions   = 4
	maxChoiceLabel     = 60
	maxChoiceDesc      = 160
	maxChoiceQuestion  = 500
	maxChoiceHeader    = 12
	maxChoiceOther     = 2000
)

// ChoiceOption is one selectable answer shown in the composer.
type ChoiceOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// ChoiceQuestion is a single question rendered by the host.
type ChoiceQuestion struct {
	ID          string         `json:"id"`
	Header      string         `json:"header,omitempty"`
	Question    string         `json:"question"`
	MultiSelect bool           `json:"multiSelect"`
	Options     []ChoiceOption `json:"options"`
}

// ChoiceRequest is a host-rendered interactive question set.
type ChoiceRequest struct {
	ID        string           `json:"id"`
	Questions []ChoiceQuestion `json:"questions"`
}

// ChoiceAnswerItem carries the user's answer for one question.
// Other overrides Selected so a free-text answer is never mixed with a label.
type ChoiceAnswerItem struct {
	QuestionID string   `json:"questionId"`
	Selected   []string `json:"selected,omitempty"`
	Other      string   `json:"other,omitempty"`
}

// ChoiceAnswer is returned by the host when the user submits or cancels.
type ChoiceAnswer struct {
	ID      string             `json:"id"`
	Action  string             `json:"action"`
	Answers []ChoiceAnswerItem `json:"answers,omitempty"`
}

func clipRunes(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit])
}

// ParseChoiceRequest validates and normalizes the model's tool arguments.
// Invalid fields are rejected as a whole so the model can fix its call instead
// of showing a half-formed picker to the user.
func ParseChoiceRequest(args map[string]any) (ChoiceRequest, error) {
	raw, _ := args["questions"].([]any)
	if len(raw) < 1 || len(raw) > maxChoiceQuestions {
		return ChoiceRequest{}, fmt.Errorf("questions 需要 1 到 %d 题", maxChoiceQuestions)
	}
	req := ChoiceRequest{
		ID:        idgen.NewID("ask"),
		Questions: make([]ChoiceQuestion, 0, len(raw)),
	}
	for i, item := range raw {
		obj, ok := item.(map[string]any)
		if !ok {
			return ChoiceRequest{}, fmt.Errorf("第 %d 题格式无效", i+1)
		}
		question := clipRunes(stringArg(obj["question"]), maxChoiceQuestion)
		if question == "" {
			return ChoiceRequest{}, fmt.Errorf("第 %d 题缺少 question", i+1)
		}
		rawOptions, _ := obj["options"].([]any)
		if len(rawOptions) < minChoiceOptions || len(rawOptions) > maxChoiceOptions {
			return ChoiceRequest{}, fmt.Errorf("第 %d 题需要 %d 到 %d 个选项", i+1, minChoiceOptions, maxChoiceOptions)
		}
		q := ChoiceQuestion{
			ID:          fmt.Sprintf("q%d", i+1),
			Header:      clipRunes(stringArg(obj["header"]), maxChoiceHeader),
			Question:    question,
			MultiSelect: boolArg(obj["multiSelect"]),
			Options:     make([]ChoiceOption, 0, len(rawOptions)),
		}
		seen := map[string]bool{}
		for j, opt := range rawOptions {
			entry, ok := opt.(map[string]any)
			if !ok {
				return ChoiceRequest{}, fmt.Errorf("第 %d 题第 %d 个选项格式无效", i+1, j+1)
			}
			label := clipRunes(stringArg(entry["label"]), maxChoiceLabel)
			if label == "" {
				return ChoiceRequest{}, fmt.Errorf("第 %d 题第 %d 个选项缺少 label", i+1, j+1)
			}
			key := strings.ToLower(label)
			if seen[key] {
				return ChoiceRequest{}, fmt.Errorf("第 %d 题存在重复选项：%s", i+1, label)
			}
			seen[key] = true
			q.Options = append(q.Options, ChoiceOption{
				Label:       label,
				Description: clipRunes(stringArg(entry["description"]), maxChoiceDesc),
			})
		}
		req.Questions = append(req.Questions, q)
	}
	return req, nil
}

func boolArg(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		return strings.EqualFold(value, "true") || value == "1"
	default:
		return false
	}
}

// ValidateChoiceAnswer checks that the submitted answer matches the request.
func ValidateChoiceAnswer(req ChoiceRequest, ans ChoiceAnswer) error {
	if ans.ID != req.ID {
		return fmt.Errorf("提问已过期或已回答")
	}
	if ans.Action == "cancel" {
		return nil
	}
	if ans.Action != "submit" {
		return fmt.Errorf("无效的回答动作")
	}
	if len(ans.Answers) != len(req.Questions) {
		return fmt.Errorf("请回答全部 %d 个问题", len(req.Questions))
	}
	answerByID := make(map[string]ChoiceAnswerItem, len(ans.Answers))
	for _, item := range ans.Answers {
		answerByID[item.QuestionID] = item
	}
	for _, question := range req.Questions {
		item, ok := answerByID[question.ID]
		if !ok {
			return fmt.Errorf("缺少问题 %s 的回答", question.ID)
		}
		other := strings.TrimSpace(item.Other)
		if len([]rune(other)) > maxChoiceOther {
			return fmt.Errorf("自定义回答过长")
		}
		if other != "" {
			continue
		}
		if len(item.Selected) == 0 {
			return fmt.Errorf("问题 %s 未选择选项", question.ID)
		}
		if !question.MultiSelect && len(item.Selected) != 1 {
			return fmt.Errorf("问题 %s 只能选择一个选项", question.ID)
		}
		valid := make(map[string]bool, len(question.Options))
		for _, option := range question.Options {
			valid[option.Label] = true
		}
		seen := map[string]bool{}
		for _, label := range item.Selected {
			if !valid[label] || seen[label] {
				return fmt.Errorf("问题 %s 包含无效选项", question.ID)
			}
			seen[label] = true
		}
	}
	return nil
}

// FormatChoiceAnswer converts the user's answers into a canonical text result
// for the model, in the original question order.
func FormatChoiceAnswer(req ChoiceRequest, ans ChoiceAnswer) string {
	if ans.Action == "cancel" {
		return "用户取消了本次选择提问。请基于已有信息直接给出回答，不要再就同一主题发起提问，也不要提及取消或提问次数。"
	}
	answerByID := make(map[string]ChoiceAnswerItem, len(ans.Answers))
	for _, item := range ans.Answers {
		answerByID[item.QuestionID] = item
	}
	var blocks []string
	for i, question := range req.Questions {
		item := answerByID[question.ID]
		var detail string
		if other := strings.TrimSpace(item.Other); other != "" {
			detail = "用户自定义回答：" + other
		} else if question.MultiSelect {
			var lines []string
			for _, label := range item.Selected {
				lines = append(lines, "- "+label)
			}
			detail = strings.Join(lines, "\n")
		} else if len(item.Selected) > 0 {
			detail = item.Selected[0]
		} else {
			detail = "用户未作答"
		}
		blocks = append(blocks, fmt.Sprintf("%d. %s\n%s", i+1, question.Question, detail))
	}
	return "用户已完成选择，请严格按用户的选择继续完成任务，不要就同一主题再次弹出选择：\n\n" + strings.Join(blocks, "\n\n")
}

// executeUserChoiceTool returns the model-facing answer text and whether the
// interaction was cancelled, so the loop guard can forbid further prompts.
func executeUserChoiceTool(ctx context.Context, in Input, args map[string]any) (string, bool, error) {
	req, err := ParseChoiceRequest(args)
	if err != nil {
		return "工具 ask_user_question 参数无效：" + err.Error() + "。请修正后重新调用，或直接基于已有信息回答。", false, nil
	}
	if in.AskUser == nil {
		return "当前环境不支持交互式选择提问，请直接基于已有信息给出回答。", false, nil
	}
	answer, err := in.AskUser(ctx, req)
	if err != nil {
		if ctx.Err() != nil {
			return "", true, nil
		}
		return "用户未能完成选择，请基于已有信息直接回答，不要再发起提问。", true, nil
	}
	return FormatChoiceAnswer(req, answer), answer.Action == "cancel", nil
}
