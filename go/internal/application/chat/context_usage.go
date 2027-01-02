package chat

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/infrastructure/llm"
)

type ContextUsage struct {
	Model        string                `json:"model"`
	CapturedAt   time.Time             `json:"capturedAt"`
	PromptTokens int                   `json:"promptTokens"`
	TokenLimit   int                   `json:"tokenLimit"`
	Estimated    bool                  `json:"estimated"`
	CachedTokens *int                  `json:"cachedTokens"`
	Breakdown    ContextUsageBreakdown `json:"breakdown"`
}

// ContextUsageBreakdown is estimated relative weight, not provider attribution.
type ContextUsageBreakdown struct {
	Messages int `json:"messages"`
	Tools    int `json:"tools"`
	Memory   int `json:"memory"`
	Skills   int `json:"skills"`
	System   int `json:"system"`
	Other    int `json:"other"`
}

// Like contextIdentityKey, this stays in conversation snapshots only. The
// adapter preserves the order of messages, so attribution can remain local.
const contextSourceKey = "_chat_context_source"

const (
	contextMemory = "memory"
	contextTools  = "tools"
	contextOther  = "other"
)

func injectedMessage(source string, content any) map[string]any {
	return map[string]any{"role": "user", "content": content, contextSourceKey: source}
}

// dropInjectedText removes earlier injected messages whose content is exactly
// text, so recurring reminders (plan nudges) never accumulate in context.
func dropInjectedText(messages []any, text string) []any {
	kept := messages[:0:0]
	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if ok {
			if value, isText := msg["content"].(string); isText && value == text {
				continue
			}
		}
		kept = append(kept, raw)
	}
	return kept
}

func measureContextUsage(payload map[string]any, sources []any) *ContextUsage {
	model, _ := payload["model"].(string)
	usage := &ContextUsage{Model: model, CapturedAt: time.Now().UTC(), TokenLimit: contextTokenLimit, Estimated: true}
	b := &usage.Breakdown
	if tools, ok := payload["tools"].([]any); ok && len(tools) > 0 {
		if raw, err := json.Marshal(tools); err == nil {
			b.Tools += estimateTokens(string(raw))
		}
	}
	messages, _ := payload["messages"].([]any)
	for i, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		source := ""
		if i < len(sources) {
			original, _ := sources[i].(map[string]any)
			source, _ = original[contextSourceKey].(string)
		}
		weight := messageTokens(msg)
		// 技能定义块单独归入 Skills 统计，而不是算进普通消息。
		skillWeight := 0
		if text := messagePlainText(msg["content"]); strings.Contains(text, "<skill ") {
			for _, block := range skillBlockRE.FindAllString(text, -1) {
				skillWeight += estimateTokens(block)
			}
		}
		if skillWeight > weight {
			skillWeight = weight
		}
		weight -= skillWeight
		b.Skills += skillWeight
		switch role, _ := msg["role"].(string); {
		case role == "system" || role == "developer":
			b.System += weight
		case role == "tool" || source == contextTools:
			b.Tools += weight
		case source == contextMemory:
			b.Memory += weight
		case source == contextOther:
			b.Other += weight
		default:
			// The assistant text is a message; its structured calls are tools.
			for _, args := range toolArgTexts(msg) {
				cost := estimateTokens(args)
				weight -= cost
				b.Tools += cost
			}
			b.Messages += weight
		}
	}
	usage.PromptTokens = b.Messages + b.Tools + b.Memory + b.Skills + b.System + b.Other
	return usage
}

func (u *ContextUsage) applyPromptUsage(reported llm.PromptUsage) {
	if reported.PromptTokens != nil {
		u.PromptTokens = *reported.PromptTokens
		u.Estimated = false
	}
	if reported.CachedTokens != nil && (u.Estimated || *reported.CachedTokens <= u.PromptTokens) {
		u.CachedTokens = reported.CachedTokens
	}
}

func saveContextUsage(pool *pgxpool.Pool, userID, conversationID string, usage *ContextUsage) bool {
	if usage == nil {
		return false
	}
	// A cancelled stream can still have an accepted request. The conversation
	// lease serializes updates across generations; no usage history is retained.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := json.Marshal(usage)
	if err == nil {
		tag, saveErr := pool.Exec(ctx, `UPDATE conversations SET context_usage=$1::jsonb WHERE id=$2 AND user_id=$3`, string(raw), conversationID, userID)
		if saveErr == nil {
			return tag.RowsAffected() > 0
		}
		err = saveErr
	}
	log.Printf("[context-usage] conversation=%s save_failed err=%v", conversationID, err)
	return false
}
