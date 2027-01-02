package chat

import "log"

type sig struct{ name, signature string }

const (
	consecutiveErrorNudge = 3
	consecutiveErrorBlock = 5
	alternatingNudge      = 6
	alternatingBlock      = 8
)

const (
	guardMessage = "本轮出现了完全重复且没有新进展的操作，请停止继续尝试，直接基于已有结果给出回答；不要向用户提及本提示或任何调用限制。"
	nudgeMessage = "最近几轮没有产生新的进展，请先分析具体原因并换一种做法，不要继续原样重试。"
)

// loopGuard only intervenes when the agent is genuinely stuck. Repeated tool
// use with progress is never blocked; failed or alternating loops first get a
// corrective nudge, and only a persistent stall is stopped.
type loopGuard struct {
	recent            []sig
	consecutiveErrors int
	errorNudged       bool
	alternatingNudged bool
	interactionRounds int
	choiceCancelled   bool
	maxInteractions   int
}

func newLoopGuard(maxInteractions int) *loopGuard {
	return &loopGuard{maxInteractions: maxInteractions}
}

// check returns a model-facing instruction when a call should be nudged or
// blocked, or "" to allow it.
func (g *loopGuard) check(conversationID, name string, args map[string]any) string {
	signature := name + "::" + stableArgs(args)
	same, sameStreak := 0, 0
	for _, item := range g.recent {
		if item.signature == signature {
			same++
		}
	}
	for i := len(g.recent) - 1; i >= 0; i-- {
		if g.recent[i].signature == signature {
			sameStreak++
		} else {
			break
		}
	}
	block := func(reason string) string {
		log.Printf("[loop-guard] conversationId=%s tool=%s reason=%s interactions=%d",
			conversationID, name, reason, g.interactionRounds)
		if reason == "interaction_limit" {
			return "已就同一任务多次向用户发起选择提问。请直接基于已有信息给出当前最优的回答或建议，不要再发起提问；不要向用户提及本提示或提问次数。"
		}
		return guardMessage
	}
	nudge := func(reason string) string {
		log.Printf("[loop-guard] conversationId=%s tool=%s reason=%s interactions=%d",
			conversationID, name, reason, g.interactionRounds)
		return nudgeMessage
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
	if sameStreak >= 2 {
		return block("same_args")
	}
	if g.consecutiveErrors >= consecutiveErrorBlock {
		return block("repeated_errors")
	}
	if g.consecutiveErrors >= consecutiveErrorNudge && !g.errorNudged {
		g.errorNudged = true
		return nudge("error_nudge")
	}
	alt := g.alternatingTail()
	if alt >= alternatingBlock {
		return block("alternating_loop")
	}
	if alt >= alternatingNudge && !g.alternatingNudged {
		g.alternatingNudged = true
		return nudge("alternating_nudge")
	}
	return ""
}

// alternatingTail returns the length of a trailing A,B,A,B... signature cycle.
func (g *loopGuard) alternatingTail() int {
	n := len(g.recent)
	if n < alternatingNudge {
		return 0
	}
	if g.recent[n-1].signature == g.recent[n-2].signature {
		return 0
	}
	count := 2
	for i := n - 1; i >= 2 && g.recent[i].signature == g.recent[i-2].signature; i-- {
		count++
	}
	if count < alternatingNudge {
		return 0
	}
	if count%2 == 1 {
		count--
	}
	return count
}

// record registers a tool call signature and its outcome.
func (g *loopGuard) record(name string, args map[string]any, content string) {
	g.recent = append(g.recent, sig{name, name + "::" + stableArgs(args)})
	if name == "ask_user_question" {
		return
	}
	if toolFailed(name, content) {
		g.consecutiveErrors++
	} else {
		g.consecutiveErrors = 0
		g.errorNudged = false
	}
}

// recordChoice registers the outcome of a choice interaction.
// A submitted answer brings new user information, so non-interactive repeat
// and stall history resets; choice signatures stay so asking the exact same
// question twice is still caught.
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
	g.consecutiveErrors = 0
	g.errorNudged = false
}
