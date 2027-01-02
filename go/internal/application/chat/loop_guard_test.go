package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func choiceArgs(question string) map[string]any {
	return map[string]any{
		"questions": []any{map[string]any{
			"question": question,
			"options": []any{
				map[string]any{"label": "A"},
				map[string]any{"label": "B"},
			},
		}},
	}
}

func TestLoopGuardAllowsSequentialDifferentQuestions(t *testing.T) {
	guard := newLoopGuard(6)
	for i := 1; i <= 4; i++ {
		args := choiceArgs(fmt.Sprintf("第 %d 个不同问题？", i))
		if blocked := guard.check("conv_1", "ask_user_question", args); blocked != "" {
			t.Fatalf("question %d wrongly blocked: %s", i, blocked)
		}
		guard.recordChoice(false)
		guard.record("ask_user_question", args, "ok")
	}
	if guard.interactionRounds != 4 {
		t.Fatalf("expected 4 interaction rounds, got %d", guard.interactionRounds)
	}
}

func TestLoopGuardBlocksRepeatedIdenticalQuestion(t *testing.T) {
	guard := newLoopGuard(6)
	args := choiceArgs("同一个问题？")
	for i := 0; i < 2; i++ {
		if blocked := guard.check("conv_1", "ask_user_question", args); blocked != "" {
			t.Fatalf("call %d wrongly blocked: %s", i+1, blocked)
		}
		guard.recordChoice(false)
		guard.record("ask_user_question", args, "ok")
	}
	if blocked := guard.check("conv_1", "ask_user_question", args); blocked == "" {
		t.Fatal("identical question should be blocked")
	} else if strings.Contains(blocked, "doom-loop") || strings.Contains(blocked, "次") {
		t.Fatalf("block message leaks internal details: %s", blocked)
	}
}

func TestLoopGuardCancelForbidsFurtherQuestions(t *testing.T) {
	guard := newLoopGuard(6)
	args := choiceArgs("第一题？")
	if blocked := guard.check("conv_1", "ask_user_question", args); blocked != "" {
		t.Fatal(blocked)
	}
	guard.recordChoice(true)
	guard.record("ask_user_question", args, "ok")
	if blocked := guard.check("conv_1", "ask_user_question", choiceArgs("换个说法再问？")); blocked == "" {
		t.Fatal("expected cancelled interaction to block further prompts")
	}
}

func TestLoopGuardInteractionLimit(t *testing.T) {
	guard := newLoopGuard(2)
	for i := 0; i < 2; i++ {
		args := choiceArgs(fmt.Sprintf("问题 %d", i))
		if blocked := guard.check("conv_1", "ask_user_question", args); blocked != "" {
			t.Fatal(blocked)
		}
		guard.recordChoice(false)
		guard.record("ask_user_question", args, "ok")
	}
	if blocked := guard.check("conv_1", "ask_user_question", choiceArgs("问题 3")); blocked == "" {
		t.Fatal("expected interaction limit to block third prompt")
	}
}

func TestLoopGuardDoesNotQuotaRepeatedUsefulTools(t *testing.T) {
	guard := newLoopGuard(6)
	for i := 0; i < 20; i++ {
		args := map[string]any{"query": fmt.Sprintf("query-%d", i)}
		if blocked := guard.check("conv_1", "web_search", args); blocked != "" {
			t.Fatalf("web_search %d wrongly blocked: %s", i+1, blocked)
		}
		guard.record("web_search", args, "ok")
	}
	for i := 0; i < 20; i++ {
		args := map[string]any{"command": fmt.Sprintf("echo %d", i)}
		if blocked := guard.check("conv_1", "bash", args); blocked != "" {
			t.Fatalf("bash %d wrongly blocked: %s", i+1, blocked)
		}
		guard.record("bash", args, "ok")
	}
	for i := 0; i < 20; i++ {
		args := map[string]any{"path": fmt.Sprintf("file%d.txt", i)}
		if blocked := guard.check("conv_1", "read_file", args); blocked != "" {
			t.Fatalf("read_file %d wrongly blocked: %s", i+1, blocked)
		}
		guard.record("read_file", args, "ok")
	}
}

func TestLoopGuardBlocksOnlyIdenticalArgs(t *testing.T) {
	guard := newLoopGuard(6)
	args := map[string]any{"command": "echo hi"}
	for i := 0; i < 2; i++ {
		if blocked := guard.check("conv_1", "bash", args); blocked != "" {
			t.Fatalf("call %d wrongly blocked: %s", i+1, blocked)
		}
		guard.record("bash", args, "ok")
	}
	if blocked := guard.check("conv_1", "bash", args); blocked == "" {
		t.Fatal("expected identical arguments to be blocked")
	}
	if blocked := guard.check("conv_1", "bash", map[string]any{"command": "echo bye"}); blocked != "" {
		t.Fatalf("different arguments should still be allowed: %s", blocked)
	}
}

func TestLoopGuardUserAnswerResetsNonInteractiveHistory(t *testing.T) {
	guard := newLoopGuard(6)
	args := map[string]any{"command": "echo hi"}
	guard.record("bash", args, "ok")
	guard.record("bash", args, "ok")
	guard.recordChoice(false)
	if blocked := guard.check("conv_1", "bash", args); blocked != "" {
		t.Fatalf("tool call after user answer wrongly blocked: %s", blocked)
	}
}

func TestExecuteToolHandlesFourSequentialQuestions(t *testing.T) {
	guard := newLoopGuard(6)
	round := 0
	in := Input{ConversationID: "conv_1", AskUser: func(_ context.Context, req ChoiceRequest) (ChoiceAnswer, error) {
		round++
		return ChoiceAnswer{ID: req.ID, Action: "submit", Answers: []ChoiceAnswerItem{
			{QuestionID: "q1", Selected: []string{"A"}},
		}}, nil
	}}
	for i := 1; i <= 4; i++ {
		args := choiceArgs(fmt.Sprintf("第 %d 题？", i))
		content, _, _ := executeTool(context.Background(), nil, in, nil, "ask_user_question", args, guard, nil)
		if !strings.Contains(content, "用户已完成选择") || strings.Contains(content, guardMessage) {
			t.Fatalf("question %d not answered normally: %s", i, content)
		}
		guard.record("ask_user_question", args, "ok")
	}
	if round != 4 {
		t.Fatalf("expected 4 AskUser calls, got %d", round)
	}
}

func TestLoopGuardNudgesThenBlocksRepeatedErrors(t *testing.T) {
	guard := newLoopGuard(6)
	for i := 1; i <= consecutiveErrorNudge; i++ {
		args := map[string]any{"path": fmt.Sprintf("file%d.txt", i)}
		if blocked := guard.check("conv_1", "read_file", args); blocked != "" {
			t.Fatalf("call %d wrongly blocked: %s", i+1, blocked)
		}
		guard.record("read_file", args, "读取失败：文件不存在")
	}
	args := map[string]any{"path": "next.txt"}
	msg := guard.check("conv_1", "read_file", args)
	if msg != nudgeMessage {
		t.Fatalf("expected corrective nudge, got %q", msg)
	}
	for i := consecutiveErrorNudge; i < consecutiveErrorBlock; i++ {
		guard.record("read_file", map[string]any{"path": fmt.Sprintf("file%d.txt", i)}, "读取失败：文件不存在")
	}
	if msg := guard.check("conv_1", "read_file", args); msg != guardMessage {
		t.Fatalf("expected block after persistent errors, got %q", msg)
	}
}

func TestLoopGuardSuccessResetsErrorStreak(t *testing.T) {
	guard := newLoopGuard(6)
	for i := 0; i < consecutiveErrorNudge; i++ {
		guard.record("bash", map[string]any{"command": fmt.Sprintf("cmd%d", i)}, `{"execution_id":"exec_1","command":"x","status":"failed","exit_code":1}`)
	}
	guard.record("bash", map[string]any{"command": "echo ok"}, "ok")
	if msg := guard.check("conv_1", "bash", map[string]any{"command": "echo next"}); msg != "" {
		t.Fatalf("expected clean state after success, got %q", msg)
	}
}

func TestLoopGuardAlternatingLoopNudgeThenBlock(t *testing.T) {
	guard := newLoopGuard(6)
	a := map[string]any{"path": "a.txt"}
	b := map[string]any{"path": "b.txt"}
	for i := 0; i < alternatingNudge; i++ {
		args, content := a, "ok"
		if i%2 == 1 {
			args = b
		}
		if msg := guard.check("conv_1", "read_file", args); msg != "" {
			t.Fatalf("alternating call %d wrongly blocked: %s", i+1, msg)
		}
		guard.record("read_file", args, content)
	}
	if msg := guard.check("conv_1", "read_file", a); msg != nudgeMessage {
		t.Fatalf("expected alternating nudge, got %q", msg)
	}
	for i := alternatingNudge; i < alternatingBlock; i++ {
		args := a
		if i%2 == 1 {
			args = b
		}
		guard.record("read_file", args, "ok")
	}
	if msg := guard.check("conv_1", "read_file", a); msg != guardMessage {
		t.Fatalf("expected alternating block, got %q", msg)
	}
}

func TestToolFailedIgnoresExternalContentWords(t *testing.T) {
	cases := []struct {
		name    string
		content string
		failed  bool
	}{
		// 外部内容里出现“无法/执行失败”不代表工具失败。
		{"read_file", "系统日志：用户无法登录，提示执行失败。", false},
		{"fetch", "抓取结果：该页面写明无法访问。", false},
		{"web_search", "以下是联网搜索结果…其中提到无法连接。", false},
		{"bash", "{\"execution_id\":\"exec_1\",\"command\":\"grep 无法 data.txt\",\"status\":\"succeeded\",\"exit_code\":0}\n已发布工作区产物：a.txt", false},
		{"ask_user_question", "用户自定义回答：我的服务器无法启动。", false},
		{"write_file", "已写入 output/x.txt", false},
		// 固定失败模板仍要命中。
		{"bash", "{\"execution_id\":\"exec_1\",\"command\":\"ls /nope\",\"status\":\"failed\",\"exit_code\":2}", true},
		{"bash", "{\"execution_id\":\"exec_1\",\"command\":\"run.py\",\"status\":\"timeout\",\"exit_code\":null}", true},
		{"bash", "已写入 output/x.txt\n产物发布失败：储存已满", true},
		{"read_file", "读取失败：文件不存在", true},
		{"fetch", "工具 fetch 执行失败：无法连接", true},
		{"web_search", "工具 web_search 执行失败：未配置", true},
		{"write_file", "写入失败：不能修改 input 里的原文件", true},
		{"render_artifact", "生成产物失败：工作区不可用", true},
		{"ask_user_question", "工具 ask_user_question 参数无效：questions 需要 1 到 4 题", true},
		{"theme_list", "读取主题列表失败，请稍后重试。", true},
		{"theme_update", "主题更新失败：找不到该主题 id，请先用 theme_list 确认。", true},
	}
	for _, tc := range cases {
		if got := toolFailed(tc.name, tc.content); got != tc.failed {
			t.Errorf("toolFailed(%s, …) = %v, want %v", tc.name, got, tc.failed)
		}
	}
}

func TestLoopGuardExternalContentDoesNotCountAsError(t *testing.T) {
	guard := newLoopGuard(6)
	for i := 0; i < consecutiveErrorBlock+2; i++ {
		args := map[string]any{"path": fmt.Sprintf("log%d.txt", i)}
		if msg := guard.check("conv_1", "read_file", args); msg != "" {
			t.Fatalf("legitimate read %d wrongly blocked: %s", i+1, msg)
		}
		guard.record("read_file", args, "日志内容：任务无法完成，执行失败")
	}
	if msg := guard.check("conv_1", "read_file", map[string]any{"path": "next.txt"}); msg != "" {
		t.Fatalf("content words must not trigger loop guard, got %q", msg)
	}
}
