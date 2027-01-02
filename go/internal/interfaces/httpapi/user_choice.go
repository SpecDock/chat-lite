package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"chatlite/internal/application/chat"
	"chatlite/internal/platform/httpx"
)

const choiceWaitTimeout = 10 * time.Minute

type choiceWaiter struct {
	userID         string
	conversationID string
	request        chat.ChoiceRequest
	result         chan chat.ChoiceAnswer
}

var (
	choiceMu      sync.Mutex
	choiceWaiters = map[string]*choiceWaiter{}
)

type choiceWriteLive func(event string, data any)

// askUserChoice bridges the service-layer AskUser callback to the live chat SSE
// stream. Conversation routes are pinned to one owner node by nginx, so the
// answer endpoint and the waiting stream always meet on the same process.
func (a *App) askUserChoice(ctx context.Context, userID, conversationID string, clientGone <-chan struct{}, writeLive choiceWriteLive) func(context.Context, chat.ChoiceRequest) (chat.ChoiceAnswer, error) {
	return func(callCtx context.Context, req chat.ChoiceRequest) (chat.ChoiceAnswer, error) {
		waiter := &choiceWaiter{
			userID:         userID,
			conversationID: conversationID,
			request:        req,
			result:         make(chan chat.ChoiceAnswer, 1),
		}
		choiceMu.Lock()
		choiceWaiters[req.ID] = waiter
		choiceMu.Unlock()
		defer func() {
			choiceMu.Lock()
			if choiceWaiters[req.ID] == waiter {
				delete(choiceWaiters, req.ID)
			}
			choiceMu.Unlock()
		}()
		writeLive("choice_request", req)
		timer := time.NewTimer(choiceWaitTimeout)
		defer timer.Stop()
		select {
		case answer := <-waiter.result:
			return answer, nil
		case <-clientGone:
			return chat.ChoiceAnswer{}, context.Canceled
		case <-callCtx.Done():
			return chat.ChoiceAnswer{}, callCtx.Err()
		case <-timer.C:
			return chat.ChoiceAnswer{ID: req.ID, Action: "cancel"}, nil
		}
	}
}

func (a *App) answerUserChoice(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	conversationID := r.PathValue("id")
	requestID := r.PathValue("questionId")
	body := httpx.ReadJSON(r, 1<<16)
	action := strings.ToLower(strings.TrimSpace(httpx.AsString(body["action"])))
	if action == "" {
		action = "submit"
	}
	answer := chat.ChoiceAnswer{ID: requestID, Action: action}
	if action == "submit" {
		raw, _ := body["answers"].([]any)
		for _, item := range raw {
			obj, ok := item.(map[string]any)
			if !ok {
				httpx.Error(w, 400, "回答格式无效")
				return
			}
			entry := chat.ChoiceAnswerItem{
				QuestionID: httpx.AsString(obj["questionId"]),
				Other:      strings.TrimSpace(httpx.AsString(obj["other"])),
			}
			selected, _ := obj["selected"].([]any)
			for _, value := range selected {
				if label := strings.TrimSpace(httpx.AsString(value)); label != "" {
					entry.Selected = append(entry.Selected, label)
				}
			}
			answer.Answers = append(answer.Answers, entry)
		}
	}

	choiceMu.Lock()
	waiter := choiceWaiters[requestID]
	if waiter != nil && (waiter.userID != user.UserID || waiter.conversationID != conversationID) {
		waiter = nil
	}
	choiceMu.Unlock()
	if waiter == nil {
		httpx.Error(w, 404, "提问已过期或已回答")
		return
	}
	if err := chat.ValidateChoiceAnswer(waiter.request, answer); err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	select {
	case waiter.result <- answer:
		httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	default:
		httpx.Error(w, 409, "提问已被回答")
	}
}
