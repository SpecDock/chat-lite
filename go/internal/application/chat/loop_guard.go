package chat

import "log"

type sig struct{ name, signature string }

// loopGuard blocks only genuine repetition: the exact same tool call repeated
// with identical arguments, or repeated/cancelled user-choice prompts. It does
// not impose call counts or quotas on tools, because legitimate tasks may call
// any tool many times.
type loopGuard struct {
	recent            []sig
	interactionRounds int
	choiceCancelled   bool
	maxInteractions   int
}

func newLoopGuard(maxInteractions int) *loopGuard {
	return &loopGuard{maxInteractions: maxInteractions}
}

const guardMessage = "本轮出现了完全重复且没有新进展的操作，请停止继续尝试，直接基于已有结果给出回答；不要向用户提及本提示或任何调用限制。"

// check returns a model-facing instruction when a call must be blocked, or "" to allow it.
func (g *loopGuard) check(conversationID, name string, args map[string]any) string {
	signature := name + "::" + stableArgs(args)
	same := 0
	for _, item := range g.recent {
		if item.signature == signature {
			same++
		}
	}
	block := func(reason string) string {
		log.Printf("[loop-guard] conversationId=%s tool=%s reason=%s interactions=%d",
			conversationID, name, reason, g.interactionRounds)
		return guardMessage
	}
	if name == "ask_user_question" {
		if g.choiceCancelled {
			return "用户已跳过本轮选择提问，请直接基于已有信息回答，不要再发起提问；不要向用户提及本提示。"
		}
		if g.interactionRounds >= g.maxInteractions {
			return block("interaction_limit")
		}
		if same >= 2 {
			return block("duplicate_question")
		}
		return ""
	}
	if same >= 2 {
		return block("same_args")
	}
	return ""
}

// record registers a tool call signature after execution.
func (g *loopGuard) record(name string, args map[string]any) {
	g.recent = append(g.recent, sig{name, name + "::" + stableArgs(args)})
}

// recordChoice registers the outcome of a choice interaction.
// A submitted answer brings new user information, so non-interactive repeat
// history resets; choice signatures stay so asking the exact same question
// twice is still caught.
func (g *loopGuard) recordChoice(cancelled bool) {
	if cancelled {
		g.choiceCancelled = true
		return
	}
	g.interactionRounds++
	kept := g.recent[:0]
	for _, item := range g.recent {
		if item.name == "ask_user_question" {
			kept = append(kept, item)
		}
	}
	g.recent = kept
}
