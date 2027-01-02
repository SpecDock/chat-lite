package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"chatlite/config"
	"chatlite/internal/application/chat"
	"chatlite/internal/application/rag"
	"chatlite/internal/application/skills"
	"chatlite/internal/application/storagequota"
	"chatlite/internal/domain/visibility"
	"chatlite/internal/infrastructure/authsec"
	"chatlite/internal/infrastructure/contextstore"
	"chatlite/internal/infrastructure/llm"
	"chatlite/internal/infrastructure/storage"
	"chatlite/internal/platform/httpx"
	"chatlite/internal/platform/idgen"
	"chatlite/internal/platform/paths"
)

var (
	contextStoreOnce sync.Once
	contextStoreVal  *contextstore.Store
	contextStoreErr  error
)

func (a *App) registerChat(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/chat", a.withAuth(a.chat))
	mux.HandleFunc("POST /api/conversations/{id}/questions/{questionId}/answer", a.withAuth(a.answerUserChoice))
}

func reasoningEffort(body map[string]any) string {
	switch strings.ToLower(strings.TrimSpace(httpx.AsString(body["reasoningEffort"]))) {
	case "low", "high", "max":
		return strings.ToLower(strings.TrimSpace(httpx.AsString(body["reasoningEffort"])))
	default:
		return ""
	}
}

func (a *App) chat(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	customPrompt := loadPersonalization(r.Context(), a.Pool, user.UserID).PromptSuffix()
	body := httpx.ReadJSON(r, 1<<20)
	content := strings.TrimSpace(firstString(body["content"], body["message"]))
	conversationID := httpx.AsString(body["conversationId"])
	if !requireConversationRoute(w, r, conversationID) {
		return
	}
	lease, ok := a.beginConversationLease(w, r, conversationID)
	if !ok {
		return
	}
	defer lease.Release()
	editID := strings.TrimSpace(httpx.AsString(body["editUserMessageId"]))
	attachmentIDs := stringList(body["attachmentIds"], 4)
	skillIDs := stringList(body["skillIds"], 12)
	userInput := content
	var userMessageID, assistantID, editMode string
	var skillRefs []skills.Ref
	var firstTurn bool
	ctx := r.Context()
	var assistantPersisted bool
	var releaseContext func()
	defer func() {
		if releaseContext != nil {
			releaseContext()
		}
	}()
	if editID != "" {
		if conversationID == "" {
			httpx.Error(w, 400, "编辑消息必须指定会话")
			return
		}
		exists, err := a.conversationExists(ctx, conversationID, user.UserID)
		if err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		if !exists {
			httpx.Error(w, 404, "会话不存在")
			return
		}
		if streaming, _ := a.hasStreaming(ctx, conversationID, user.UserID); streaming {
			httpx.Error(w, 409, "会话正在生成回复")
			return
		}
		release, ok := a.beginContextLock(w, conversationID)
		if !ok {
			return
		}
		releaseContext = release
		pair, err := a.getMessagePair(ctx, conversationID, user.UserID, editID)
		if err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		if pair == nil {
			httpx.Error(w, 404, "用户消息不存在")
			return
		}
		userInput = stripUserImageContent(content)
		editSkills := append([]skills.Ref(nil), pair.User.Skills...)
		skillRefs = editSkills
		original := a.listMessageAttachments(ctx, pair.User.ID, conversationID, user.UserID)
		if userInput == "" && len(original) == 0 {
			httpx.Error(w, 400, "消息不能为空")
			return
		}
		if pair.IsLatest {
			attachmentIDs = nil
			for _, item := range original {
				attachmentIDs = append(attachmentIDs, item.ID)
			}
			stored := a.userMessageContent(ctx, userInput, attachmentIDs)
			assistantID = pair.User.ID
			if pair.Assistant != nil {
				assistantID = pair.Assistant.ID
			} else {
				assistantID = idgen.NewID("msg")
			}
			if err := a.replaceLatest(ctx, conversationID, user.UserID, pair, stored, assistantID); err != nil {
				httpx.Error(w, statusOf(err), err.Error())
				return
			}
			userMessageID = pair.User.ID
			assistantPersisted = true
			firstTurn = pair.IsFirst
			editMode = "replace"
			if firstTurn {
				_ = a.updateAutoTitle(ctx, conversationID, user.UserID, safeTitle(userInput))
			}
		} else {
			clones, err := a.cloneAttachments(ctx, original, user.UserID, conversationID)
			if err != nil {
				a.discardClones(ctx, clones, user.UserID)
				httpx.Error(w, 500, "服务器错误")
				return
			}
			if streaming, _ := a.hasStreaming(ctx, conversationID, user.UserID); streaming {
				a.discardClones(ctx, clones, user.UserID)
				httpx.Error(w, 409, "会话正在生成回复")
				return
			}
			attachmentIDs = nil
			for _, clone := range clones {
				attachmentIDs = append(attachmentIDs, clone.ID)
			}
			userMessageID = idgen.NewID("msg")
			assistantID = idgen.NewID("msg")
			if err = a.insertMessageWithSkills(ctx, userMessageID, user.UserID, conversationID, "user", a.userMessageContent(ctx, userInput, attachmentIDs), "completed", editSkills); err != nil {
				a.discardClones(ctx, clones, user.UserID)
				httpx.Error(w, 500, "服务器错误")
				return
			}
			_ = a.linkAttachments(ctx, attachmentIDs, user.UserID, conversationID, userMessageID)
			if err = a.insertMessage(ctx, assistantID, user.UserID, conversationID, "assistant", "", "streaming"); err != nil {
				httpx.Error(w, 500, "服务器错误")
				return
			}
			assistantPersisted = true
			editMode = "append"
		}
	} else {
		if content == "" && len(attachmentIDs) == 0 {
			httpx.Error(w, 400, "消息不能为空")
			return
		}
		exists, err := a.conversationExists(ctx, conversationID, user.UserID)
		if err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		if !exists {
			httpx.Error(w, 404, "会话不存在")
			return
		}
		release, ok := a.beginContextLock(w, conversationID)
		if !ok {
			return
		}
		releaseContext = release
		if len(attachmentIDs) > 0 {
			count, err := a.countValidAttachments(ctx, attachmentIDs, user.UserID, conversationID)
			if err != nil {
				httpx.Error(w, 500, "服务器错误")
				return
			}
			if count != len(attachmentIDs) {
				httpx.Error(w, 400, "包含无效或不属于当前会话的附件")
				return
			}
		}
		userMessageID = idgen.NewID("msg")
		assistantID = idgen.NewID("msg")
		var skillErr error
		skillRefs, skillErr = skills.ResolveInstalled(ctx, a.Pool, user.UserID, skillIDs)
		if skillErr != nil {
			httpx.Error(w, 400, "包含无效或未安装的技能")
			return
		}
		stored := a.userMessageContent(ctx, userInput, attachmentIDs)
		if err := a.insertMessageWithSkills(ctx, userMessageID, user.UserID, conversationID, "user", stored, "completed", skillRefs); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		_ = a.linkAttachments(ctx, attachmentIDs, user.UserID, conversationID, userMessageID)
		if err := a.insertMessage(ctx, assistantID, user.UserID, conversationID, "assistant", "", "streaming"); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		assistantPersisted = true
	}
	// An edit can reuse assistantID. Correlate this stream's terminal event
	// with its own meta event rather than previous generations of the message.
	turnID := idgen.NewID("turn")
	emitAssistantTerminal := func(reason string) {
		emitToUser(user.UserID, "messages_changed", map[string]any{
			"conversationId": conversationID, "messageId": assistantID, "turnId": turnID, "reason": reason,
		})
	}
	prepareCtx, cancelPrepare := context.WithTimeout(context.Background(), 5*time.Second)
	prepared, prepareErr := chat.PrepareContextChecked(prepareCtx, a.Pool, user.UserID, conversationID, userMessageID, editMode == "")
	cancelPrepare()
	if prepareErr != nil {
		log.Printf("[conversation-context] conversation=%s accepted_user=%s prepare_failed_snapshot_not_updated err=%v", conversationID, userMessageID, prepareErr)
		finishCtx, cancelFinish := context.WithTimeout(context.Background(), 5*time.Second)
		if err := a.finishMessage(finishCtx, assistantID, user.UserID, userFacing(prepareErr), "error"); err != nil {
			log.Printf("[conversation-context] conversation=%s finish_failed err=%v", conversationID, err)
		}
		cancelFinish()
		emitAssistantTerminal("assistant_error")
		httpx.Error(w, 500, userFacing(prepareErr))
		return
	}
	history := prepared.History
	summary := prepared.Summary
	if editMode == "" {
		firstTurn = len(history) == 0 && strings.TrimSpace(summary) == ""
		if firstTurn {
			_ = a.updateAutoTitle(ctx, conversationID, user.UserID, safeTitle(userInput))
		}
	}
	hasPDF := a.turnHasPDF(ctx, attachmentIDs)
	if !hasPDF {
		rag.IndexChatMessage(a.Pool, rag.IndexInput{UserID: user.UserID, ConversationID: conversationID, MessageID: userMessageID, Role: "user", Content: a.userMessageContent(ctx, userInput, attachmentIDs), Status: "completed"})
	}
	emitToUser(user.UserID, "messages_changed", map[string]any{"conversationId": conversationID, "reason": map[bool]string{true: "user_message_edited", false: "user_message"}[editMode != ""]})
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	meta := map[string]any{"conversationId": conversationID, "userMessageId": userMessageID, "messageId": assistantID, "turnId": turnID}
	if editMode != "" {
		meta["mode"] = editMode
	}
	runCtx, gen, endRun := beginGeneration(conversationID, assistantID, user.UserID)
	defer endRun()
	writeSSE(w, flusher, "meta", meta)
	clientGone := make(chan struct{})
	go func() {
		<-r.Context().Done()
		close(clientGone)
	}()
	writeLive := func(event string, data any) {
		select {
		case <-clientGone:
			return
		default:
			writeSSE(w, flusher, event, data)
		}
	}
	var full, stored string
	var thinkStarted, thinkClosed bool
	var captured *llm.Usage
	executionCards := []chat.ExecutionCard{}
	var executionPersistErr error
	appendThink := func(text string) {
		if !thinkStarted || thinkClosed {
			thinkStarted = true
			thinkClosed = false
			stored += "<think>\n"
		}
		stored += text + "\n"
		writeLive("think", map[string]any{"text": text})
	}
	closeThink := func() {
		if !thinkStarted || thinkClosed {
			return
		}
		thinkClosed = true
		stored += "</think>\n\n"
	}
	placeExecution := func(boundary bool) {
		closeThink()
	}
	var saved []any
	appendThink("正在思考")
	if hasPDF {
		extra := a.parseTurnPDFs(ctx, user.UserID, conversationID, attachmentIDs, appendThink)
		a.indexTurnWithPDF(ctx, user.UserID, conversationID, userMessageID, userInput, attachmentIDs, extra)
	}
	summarized := false
	compacted := false
	if prepared.NeedsSummary {
		appendThink("正在生成摘要")
		toolNotes := chat.ToolStateText(a.liveContextMessages(ctx, conversationID, user.UserID, customPrompt))
		if prepared.RunSummary(runCtx, a.Pool, user.UserID, conversationID, toolNotes) {
			appendThink("摘要生成完成")
			history = prepared.History
			summary = prepared.Summary
			summarized = true
			wrote, err := a.installCompactedContext(conversationID, summary, history, customPrompt)
			if err != nil {
				log.Printf("[conversation-context] conversation=%s replace_failed err=%v", conversationID, err)
				if dropErr := a.dropLiveContext(conversationID); dropErr != nil {
					log.Printf("[conversation-context] conversation=%s drop_failed err=%v", conversationID, dropErr)
				}
			}
			compacted = wrote
		}
	}
	prior, persist, loadErr := a.loadPrior(ctx, conversationID, user.UserID, userMessageID, assistantID, customPrompt)
	if summarized && !compacted && loadErr == nil {
		prior = nil
	}
	var err error
	if loadErr != nil {
		log.Printf("[conversation-context] conversation=%s accepted_user=%s load_failed_snapshot_not_updated err=%v", conversationID, userMessageID, loadErr)
		err = loadErr
	} else {
		err = chat.Run(runCtx, a.Pool, chat.Input{UserID: user.UserID, ConversationID: conversationID, CustomSystemPrompt: customPrompt, UserMessageID: userMessageID, AssistantMessageID: assistantID, UserInput: userInput, Summary: visibility.StripThinkBlocks(summary), ReasoningEffort: reasoningEffort(body), AttachmentIDs: attachmentIDs, SkillRefs: skillRefs, History: history, Prior: prior, Saved: &saved, Persist: persist, Lease: lease, AskUser: a.askUserChoice(ctx, user.UserID, conversationID, clientGone, writeLive)}, func(event chat.Event) {
			switch event.Type {
			case "think":
				appendThink(event.Text)
			case "delta":
				placeExecution(true)
				closeThink()
				full += event.Text
				stored += event.Text
				writeLive("delta", map[string]any{"text": event.Text})
			case "execution":
				if event.Execution == nil || executionPersistErr != nil {
					break
				}
				executionCards = append(executionCards, *event.Execution)
				raw, marshalErr := json.Marshal(executionCards)
				if marshalErr != nil {
					executionPersistErr = marshalErr
					break
				}
				persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, executionPersistErr = a.Pool.Exec(persistCtx, `UPDATE messages SET execution_cards=$1 WHERE id=$2 AND user_id=$3 AND conversation_id=$4`, raw, assistantID, user.UserID, conversationID)
				cancel()
				if executionPersistErr == nil {
					writeLive("execution", event.Execution)
				}
			case "usage":
				captured = mergeUsage(captured, event.Usage)
			case "context_usage":
				writeLive("context_usage", event.ContextUsage)
			case "artifact":
				if event.Artifact != nil {
					writeLive("artifact", event.Artifact)
				}
			}
		})
	}
	if executionPersistErr != nil {
		err = executionPersistErr
	}
	if err == nil && strings.TrimSpace(full) == "" && !strings.Contains(stored, "](/api/files/att_") {
		appendThink("主模型未返回正文，请尝试重新提问或调整描述。")
		full = "主模型未返回正文，请尝试重新提问或调整描述。"
	}
	if err == nil && runCtx.Err() == nil {
		placeExecution(false)
		if thinkStarted && !thinkClosed {
			stored += "</think>"
		}
		completed := stored
		if completed == "" {
			completed = full
		}
		if completed == "" {
			completed = "（助手未返回内容）"
		}
		wrote := gen.commit(func() {
			_ = a.finishMessage(context.Background(), assistantID, user.UserID, completed, "completed")
			if firstTurn {
				chat.ScheduleTitle(a.Pool, user.UserID, conversationID, userInput, completed, func() {
					emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": "title_updated"})
				})
			}
			rag.IndexChatMessage(a.Pool, rag.IndexInput{UserID: user.UserID, ConversationID: conversationID, MessageID: assistantID, Role: "assistant", Content: completed, Status: "completed"})
			a.recordUsage(context.Background(), user.UserID, conversationID, assistantID, userInput, history, completed, captured)
			a.touchConversation(context.Background(), conversationID, user.UserID)
		})
		if wrote {
			emitAssistantTerminal("assistant_completed")
			emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": "updated"})
			writeLive("done", map[string]any{"ok": true})
			return
		}
	}
	var partial *chat.PartialError
	cancelled := runCtx.Err() != nil || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "请求已取消")
	if cancelled {
		a.recordUsage(context.Background(), user.UserID, conversationID, assistantID, userInput, history, "已取消", captured)
		text := stored
		if text == "" {
			text = full
		}
		if text == "" {
			text = "已取消"
		}
		_ = a.finishMessage(context.Background(), assistantID, user.UserID, text, "interrupted")
		a.touchConversation(context.Background(), conversationID, user.UserID)
		emitAssistantTerminal("assistant_interrupted")
		emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": "updated"})
		writeLive("cancelled", map[string]any{"ok": true})
		return
	}
	aborted := false
	if errors.As(err, &partial) && strings.TrimSpace(full+partial.Text) != "" {
		placeExecution(false)
		if thinkStarted && !thinkClosed {
			thinkClosed = true
			stored += "</think>\n\n"
		}
		notice := "\n\n> 回答生成过程中连接中断，已保留当前内容。你可以让我继续。"
		full += notice
		stored += notice
		writeLive("delta", map[string]any{"text": notice})
		_ = a.finishMessage(context.Background(), assistantID, user.UserID, stored, "interrupted")
		rag.IndexChatMessage(a.Pool, rag.IndexInput{UserID: user.UserID, ConversationID: conversationID, MessageID: assistantID, Role: "assistant", Content: stored, Status: "interrupted"})
		a.recordUsage(context.Background(), user.UserID, conversationID, assistantID, userInput, history, stored, captured)
		a.touchConversation(context.Background(), conversationID, user.UserID)
		emitAssistantTerminal("assistant_interrupted")
		emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": "updated"})
		writeLive("cancelled", map[string]any{"ok": true, "reason": "model_interrupted"})
		return
	}
	if aborted {
		placeExecution(false)
		if thinkStarted && !thinkClosed {
			stored += "</think>"
		}
		text := stored
		if text == "" {
			text = full
		}
		if text == "" {
			text = "已取消"
		}
		_ = a.finishMessage(context.Background(), assistantID, user.UserID, text, "interrupted")
		rag.IndexChatMessage(a.Pool, rag.IndexInput{UserID: user.UserID, ConversationID: conversationID, MessageID: assistantID, Role: "assistant", Content: text, Status: "interrupted"})
		a.recordUsage(context.Background(), user.UserID, conversationID, assistantID, userInput, history, text, captured)
		a.touchConversation(context.Background(), conversationID, user.UserID)
		emitAssistantTerminal("assistant_interrupted")
		emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": "updated"})
		writeLive("cancelled", map[string]any{"ok": true})
		return
	}
	msg := userFacing(err)
	placeExecution(false)
	if thinkStarted && !thinkClosed {
		stored += "</think>"
	}
	errorContent := msg
	if stored != "" {
		errorContent = stored + "\n\n" + msg
	}
	if assistantPersisted {
		_ = a.finishMessage(context.Background(), assistantID, user.UserID, errorContent, "error")
	}
	rag.IndexChatMessage(a.Pool, rag.IndexInput{UserID: user.UserID, ConversationID: conversationID, MessageID: assistantID, Role: "assistant", Content: errorContent, Status: "error"})
	a.recordUsage(context.Background(), user.UserID, conversationID, assistantID, userInput, history, errorContent, captured)
	emitAssistantTerminal("assistant_error")
	writeSSE(w, flusher, "error", map[string]any{"error": msg})
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, data any) {
	raw, _ := json.Marshal(data)
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
	if flusher != nil {
		flusher.Flush()
	}
}

func encodeExecution(language, code, output string) string {
	raw, _ := json.Marshal(map[string]string{"language": language, "code": code, "output": output})
	return `<chat-lite-execution v="1">` + base64.StdEncoding.EncodeToString(raw) + `</chat-lite-execution>`
}

func userFacing(err error) string {
	var httpErr *llm.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.Status == 401 || httpErr.Status == 403 {
			return "当前主模型额度不足或认证失败，请更换可用的模型 API Key 后再试。"
		}
		if httpErr.Status == 429 {
			return "当前主模型请求过于频繁，请稍后重试。"
		}
		if httpErr.Status == 408 || httpErr.Status >= 500 {
			return fmt.Sprintf("当前主模型连接不稳定或请求超时。已自动尝试 %d 次仍失败，请稍后重试。", llm.MaxAttempts())
		}
	}
	text := ""
	if err != nil {
		text = err.Error()
	}
	if strings.Contains(text, "未配置模型") || strings.Contains(text, "API Key") {
		return "当前主模型额度不足或认证失败，请更换可用的模型 API Key 后再试。"
	}
	if strings.Contains(text, "超时") || strings.Contains(text, "连接") {
		return fmt.Sprintf("当前主模型连接不稳定或请求超时。已自动尝试 %d 次仍失败，请稍后重试。", llm.MaxAttempts())
	}
	return "当前主模型调用失败，请稍后重试。"
}

func firstString(values ...any) string {
	for _, value := range values {
		if text := httpx.AsString(value); text != "" {
			return text
		}
	}
	return ""
}

func stringList(value any, limit int) []string {
	items, _ := value.([]any)
	var out []string
	for _, item := range items {
		text := strings.TrimSpace(httpx.AsString(item))
		if text != "" {
			out = append(out, text)
		}
		if len(out) >= limit {
			break
		}
	}
	return out
}

func statusOf(err error) int {
	var he *httpStatusError
	if errors.As(err, &he) {
		return he.status
	}
	return 500
}

func openContextStore() (*contextstore.Store, bool, error) {
	cfg := config.Current().Redis
	if strings.TrimSpace(cfg.Addr) == "" {
		return nil, false, nil
	}
	contextStoreOnce.Do(func() {
		store, err := contextstore.Open(cfg.Addr, cfg.Password, cfg.DB)
		if err != nil {
			contextStoreErr = err
			return
		}
		contextStoreVal = store
	})
	if contextStoreErr != nil {
		return nil, true, contextStoreErr
	}
	if contextStoreVal == nil {
		return nil, true, errors.New("contextstore: redis 未初始化")
	}
	return contextStoreVal, true, nil
}

func (a *App) beginConversationLease(w http.ResponseWriter, r *http.Request, conversationID string) (*chat.ConversationLease, bool) {
	lease, err := chat.AcquireConversationLease(r.Context(), a.Pool, conversationID)
	if err != nil {
		if errors.Is(err, chat.ErrConversationBusy) {
			httpx.Error(w, 409, err.Error())
		} else {
			httpx.Error(w, 500, "会话锁获取失败")
		}
		return nil, false
	}
	return lease, true
}

func (a *App) beginContextLock(w http.ResponseWriter, conversationID string) (func(), bool) {
	release, err := holdContextLock(conversationID)
	if err != nil {
		if errors.Is(err, contextstore.ErrSessionBusy) {
			httpx.Error(w, 409, "会话正在生成")
			return nil, false
		}
		log.Printf("[context-lock] conversation=%s err=%v", conversationID, err)
		httpx.Error(w, 500, "服务器错误")
		return nil, false
	}
	return release, true
}

func holdContextLock(conversationID string) (func(), error) {
	store, enabled, err := openContextStore()
	if !enabled {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	token, err := store.Lock(context.Background(), conversationID)
	if err != nil {
		return nil, err
	}
	renewCtx, stopRenew := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-renewCtx.Done():
				return
			case <-ticker.C:
				if renewErr := store.Renew(context.Background(), conversationID, token); renewErr != nil {
					log.Printf("[context-lock] conversation=%s renew_failed err=%v", conversationID, renewErr)
				}
			}
		}
	}()
	return func() {
		stopRenew()
		if unlockErr := store.Unlock(context.Background(), conversationID, token); unlockErr != nil {
			log.Printf("[context-lock] conversation=%s unlock_failed err=%v", conversationID, unlockErr)
		}
	}, nil
}

func (a *App) liveContextMessages(ctx context.Context, conversationID, userID, customPrompt string) []any {
	store, enabled, err := openContextStore()
	if enabled && err == nil {
		_, _, raw, ok, loadErr := store.Load(context.Background(), conversationID)
		if loadErr == nil && ok {
			messages, decodeErr := decodeContextMessages(raw)
			if decodeErr == nil && len(messages) > 0 {
				return messages
			}
		}
	}
	messages, _ := chat.LoadSnapshotSource(ctx, a.Pool, conversationID, userID, customPrompt)
	return messages
}

func (a *App) installCompactedContext(conversationID, summary string, history []chat.HistoryItem, customPrompt string) (bool, error) {
	store, enabled, err := openContextStore()
	if !enabled {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	version, _, _, ok, err := store.Load(context.Background(), conversationID)
	if err != nil {
		return false, err
	}
	expected := 0
	if ok {
		expected = version
	} else if dbVersion, dbOK, dbErr := store.DBVersion(context.Background(), conversationID); dbErr != nil {
		return false, dbErr
	} else if dbOK && dbVersion > expected {
		expected = dbVersion
	}
	raw, err := json.Marshal(chat.PrefixMessages(summary, history, customPrompt))
	if err != nil {
		return false, err
	}
	_, saved, err := store.SaveCAS(context.Background(), conversationID, expected, time.Now().Unix(), raw)
	if err != nil {
		return false, err
	}
	if !saved {
		return false, errors.New("上下文版本冲突")
	}
	return true, nil
}

func (a *App) dropLiveContext(conversationID string) error {
	store, enabled, err := openContextStore()
	if !enabled || err != nil {
		return err
	}
	return store.DeleteContext(context.Background(), conversationID)
}

func (a *App) loadPrior(ctx context.Context, conversationID, userID, userMessageID, assistantID, customPrompt string) ([]any, func([]any) error, error) {
	loadCtx, cancelLoad := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelLoad()
	store, enabled, err := openContextStore()
	if !enabled {
		var created string
		if err := a.Pool.QueryRow(loadCtx, `SELECT created_at FROM messages WHERE id=$1 AND user_id=$2 AND conversation_id=$3`, userMessageID, userID, conversationID).Scan(&created); err != nil {
			return nil, nil, err
		}
		persist := func(messages []any) error {
			persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return chat.SaveSnapshot(persistCtx, a.Pool, conversationID, userID, userMessageID, created, messages)
		}
		prior, _, loadErr := chat.LoadSnapshotSourceChecked(loadCtx, a.Pool, conversationID, userID, customPrompt)
		return prior, persist, loadErr
	}
	if err != nil {
		return nil, nil, err
	}
	version, _, rawMessages, ok, err := store.Load(loadCtx, conversationID)
	if err != nil {
		return nil, nil, err
	}
	var prior []any
	expected := 0
	if ok {
		prior, err = decodeContextMessages(rawMessages)
		if err != nil {
			return nil, nil, err
		}
		expected = version
	} else {
		var sourceVersion int
		prior, sourceVersion, err = chat.LoadSnapshotSourceChecked(loadCtx, a.Pool, conversationID, userID, customPrompt)
		if err != nil {
			return nil, nil, err
		}
		dbVersion, dbOK, dbErr := store.DBVersion(loadCtx, conversationID)
		if dbErr != nil {
			return nil, nil, dbErr
		}
		expected = sourceVersion
		if dbOK && dbVersion > expected {
			expected = dbVersion
		}
		if len(prior) > 0 {
			raw, marshalErr := json.Marshal(prior)
			if marshalErr != nil {
				log.Printf("[context-store] conversation=%s warm_marshal_failed err=%v", conversationID, marshalErr)
			} else if warmErr := store.Warm(loadCtx, conversationID, expected, time.Now().Unix(), raw); warmErr != nil {
				return nil, nil, warmErr
			}
		}
	}
	persist := func(messages []any) error {
		persistCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		raw, marshalErr := json.Marshal(messages)
		if marshalErr != nil {
			return marshalErr
		}
		updatedUnix := time.Now().Unix()
		newVersion, saved, saveErr := store.SaveCAS(persistCtx, conversationID, expected, updatedUnix, raw)
		if saveErr != nil {
			return saveErr
		}
		if !saved {
			return errors.New("上下文版本冲突")
		}
		expected = newVersion
		_, err := chat.SaveSnapshotWithSourceVersion(persistCtx, a.Pool, conversationID, userID, userMessageID, newVersion, raw)
		return err
	}
	return prior, persist, nil
}

func (a *App) saveCancelledContext(conversationID, userID, assistantID string) {
	store, enabled, err := openContextStore()
	if !enabled {
		return
	}
	if err != nil {
		log.Printf("[context-store] conversation=%s cancel_load_failed err=%v", conversationID, err)
		return
	}
	_, _, rawMessages, ok, err := store.Load(context.Background(), conversationID)
	if err != nil {
		log.Printf("[context-store] conversation=%s cancel_load_failed err=%v", conversationID, err)
		return
	}
	if !ok {
		return
	}
	messages, err := decodeContextMessages(rawMessages)
	if err != nil {
		log.Printf("[context-store] conversation=%s cancel_decode_failed err=%v", conversationID, err)
		return
	}
	if len(messages) == 0 {
		return
	}
	a.saveContextSnapshot(conversationID, userID, assistantID, messages)
}

func decodeContextMessages(raw json.RawMessage) ([]any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var messages []any
	if err := json.Unmarshal(raw, &messages); err != nil {
		return nil, err
	}
	return messages, nil
}

func (a *App) saveContextSnapshot(conversationID, userID, messageID string, messages []any) {
	if len(messages) == 0 {
		return
	}
	var created string
	_ = a.Pool.QueryRow(context.Background(), `SELECT created_at FROM messages WHERE id=$1 AND user_id=$2`, messageID, userID).Scan(&created)
	if created == "" {
		created = idgen.NowISO()
	}
	if err := chat.SaveSnapshot(context.Background(), a.Pool, conversationID, userID, messageID, created, messages); err != nil {
		log.Printf("[context-snapshot] conversation=%s message=%s save_failed err=%v", conversationID, messageID, err)
	}
}

func (a *App) loadSummary(ctx context.Context, conversationID, userID string) string {
	var summary string
	_ = a.Pool.QueryRow(ctx, `SELECT summary_text FROM conversation_context_states WHERE conversation_id=$1 AND user_id=$2`, conversationID, userID).Scan(&summary)
	return summary
}

func (a *App) insertMessage(ctx context.Context, id, userID, conversationID, role, content, status string) error {
	return a.insertMessageWithSkills(ctx, id, userID, conversationID, role, content, status, nil)
}

func (a *App) insertMessageWithSkills(ctx context.Context, id, userID, conversationID, role, content, status string, refs []skills.Ref) error {
	var prev string
	_ = a.Pool.QueryRow(ctx, `SELECT created_at FROM messages WHERE conversation_id=$1 AND user_id=$2 ORDER BY created_at DESC LIMIT 1`, conversationID, userID).Scan(&prev)
	_, err := a.Pool.Exec(ctx, `INSERT INTO messages (id,user_id,conversation_id,role,content,status,skill_refs,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8)`, id, userID, conversationID, role, content, status, string(skills.MarshalRefs(refs)), idgen.AfterISO(prev))
	if err == nil {
		a.syncSearchDocument(ctx, id)
	}
	return err
}

func (a *App) finishMessage(ctx context.Context, id, userID, content, status string) error {
	query := `UPDATE messages SET content=$1, status=$2 WHERE id=$3 AND user_id=$4`
	if status == "completed" {
		query += ` AND status='streaming'`
	}
	_, err := a.Pool.Exec(ctx, query, content, status, id, userID)
	if err == nil {
		a.syncSearchDocument(ctx, id)
	}
	return err
}

func (a *App) userMessageContent(ctx context.Context, input string, ids []string) string {
	if len(ids) == 0 {
		return input
	}
	var lines []string
	for _, id := range ids {
		var mime string
		var name *string
		_ = a.Pool.QueryRow(ctx, `SELECT mime_type, original_name FROM attachments WHERE id=$1`, id).Scan(&mime, &name)
		if strings.HasPrefix(mime, "image/") {
			lines = append(lines, "![image](/api/files/"+id+")")
			continue
		}
		label := "附件"
		if name != nil && *name != "" {
			label = strings.NewReplacer("[", "", "]", "", "(", "", ")", "", "`", "").Replace(*name)
			if len([]rune(label)) > 120 {
				label = string([]rune(label)[:120])
			}
		}
		lines = append(lines, "["+label+"](/api/files/"+id+")")
	}
	joined := strings.Join(lines, "\n")
	if input == "" {
		return joined
	}
	return input + "\n\n" + joined
}

func (a *App) countValidAttachments(ctx context.Context, ids []string, userID, conversationID string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(ids)+2)
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, userID, conversationID)
	rows, err := a.Pool.Query(ctx, `SELECT id, file_path, COALESCE(original_name,''), mime_type, size FROM attachments WHERE id IN (`+placeholders(len(ids), 1)+`) AND user_id=$`+itoa(len(ids)+1)+` AND conversation_id=$`+itoa(len(ids)+2)+` AND message_id IS NULL`, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id, filePath, name, mimeType string
		var size int64
		if err := rows.Scan(&id, &filePath, &name, &mimeType, &size); err != nil {
			return 0, err
		}
		_, isText := authsec.TextUploadMIME(name, mimeType)
		allowed := strings.HasPrefix(mimeType, "image/") || strings.HasSuffix(strings.ToLower(name), ".csv") || strings.HasSuffix(strings.ToLower(name), ".xlsx") || strings.HasSuffix(strings.ToLower(name), ".pdf") || mimeType == "application/pdf"
		if authsec.IsTextUploadName(name) {
			allowed = isText && size >= 0 && size <= authsec.TextUploadMaxBytes
		}
		if !allowed {
			continue
		}
		if paths.IsWorkspaceAttachment(filePath, conversationID, "input") {
			count++
		}
	}
	return count, rows.Err()
}

func (a *App) linkAttachments(ctx context.Context, ids []string, userID, conversationID, messageID string) error {
	if len(ids) == 0 {
		return nil
	}
	count, err := a.countValidAttachments(ctx, ids, userID, conversationID)
	if err != nil || count == 0 {
		return err
	}
	args := []any{messageID}
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, userID, conversationID)
	_, err = a.Pool.Exec(ctx, `UPDATE attachments SET message_id=$1 WHERE id IN (`+placeholders(len(ids), 2)+`) AND user_id=$`+itoa(len(ids)+2)+` AND conversation_id=$`+itoa(len(ids)+3)+` AND message_id IS NULL`, args...)
	return err
}

type cloneFile struct {
	ID, FilePath, Name, Mime string
	Size                     int64
}

func (a *App) listMessageAttachments(ctx context.Context, messageID, conversationID, userID string) []cloneFile {
	rows, err := a.Pool.Query(ctx, `SELECT id, file_path, original_name, mime_type, size FROM attachments WHERE message_id=$1 AND conversation_id=$2 AND user_id=$3 ORDER BY created_at ASC, id ASC`, messageID, conversationID, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []cloneFile
	for rows.Next() {
		var item cloneFile
		var name *string
		if err := rows.Scan(&item.ID, &item.FilePath, &name, &item.Mime, &item.Size); err == nil {
			if name != nil {
				item.Name = *name
			}
			out = append(out, item)
		}
	}
	return out
}

func (a *App) cloneAttachments(ctx context.Context, sources []cloneFile, userID, conversationID string) ([]cloneFile, error) {
	var clones []cloneFile
	for _, source := range sources {
		id := idgen.NewID("att")
		ext := filepath.Ext(source.FilePath)
		if ext == "" {
			ext = filepath.Ext(source.Name)
		}
		if ext == "" {
			ext = ".img"
		}
		body, err := storage.Read(ctx, source.FilePath)
		if err != nil {
			return clones, err
		}
		path := storage.ObjectPath(userID, conversationID, "input", id+ext)
		if err = storagequota.Ensure(ctx, a.Pool, userID, int64(len(body))); err != nil {
			if errors.Is(err, storagequota.ErrFull) {
				return clones, fmt.Errorf("储存已满")
			}
			return clones, err
		}
		if err = storage.Put(ctx, path, body, source.Mime); err != nil {
			return clones, err
		}
		_, err = a.Pool.Exec(ctx, `INSERT INTO attachments (id,user_id,conversation_id,original_name,file_path,public_path,mime_type,size,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, userID, conversationID, source.Name, path, "/api/files/"+id, source.Mime, source.Size, idgen.NowISO())
		if err != nil {
			_ = storage.Remove(ctx, path)
			return clones, err
		}
		clones = append(clones, cloneFile{ID: id, FilePath: path})
	}
	return clones, nil
}

func (a *App) discardClones(ctx context.Context, clones []cloneFile, userID string) {
	if len(clones) == 0 {
		return
	}
	args := []any{userID}
	for _, clone := range clones {
		args = append(args, clone.ID)
		_ = storage.Remove(ctx, clone.FilePath)
	}
	_, _ = a.Pool.Exec(ctx, `DELETE FROM attachments WHERE user_id=$1 AND message_id IS NULL AND id IN (`+placeholders(len(clones), 2)+`)`, args...)
}

func (a *App) replaceLatest(ctx context.Context, conversationID, userID string, pair *messagePair, content, assistantID string) error {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var streaming string
	if err = tx.QueryRow(ctx, `SELECT id FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='assistant' AND status='streaming' LIMIT 1`, conversationID, userID).Scan(&streaming); err == nil {
		return &httpStatusError{409, "会话正在生成回复"}
	} else if err != pgx.ErrNoRows {
		return err
	}
	if !pair.IsLatest {
		return &httpStatusError{409, "该消息已不是最新问题"}
	}
	if _, err = tx.Exec(ctx, `UPDATE messages SET content=$1, status='completed' WHERE id=$2 AND conversation_id=$3 AND user_id=$4 AND role='user'`, content, pair.User.ID, conversationID, userID); err != nil {
		return err
	}
	if pair.Assistant != nil {
		if _, err = tx.Exec(ctx, `UPDATE messages SET content='', execution_cards='[]'::jsonb, status='streaming' WHERE id=$1 AND conversation_id=$2 AND user_id=$3 AND role='assistant'`, assistantID, conversationID, userID); err != nil {
			return err
		}
		// This message ID is being reused for a new generation. Preserve the old
		// objects and workspace, but do not present their files as new outputs.
		if _, err = tx.Exec(ctx, `UPDATE attachments SET message_id=NULL WHERE message_id=$1 AND conversation_id=$2 AND user_id=$3`, assistantID, conversationID, userID); err != nil {
			return err
		}
	} else {
		if _, err = tx.Exec(ctx, `INSERT INTO messages (id,user_id,conversation_id,role,content,status,created_at) VALUES ($1,$2,$3,'assistant','','streaming',$4)`, assistantID, userID, conversationID, idgen.NowISO()); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE conversations SET updated_at=$1 WHERE id=$2 AND user_id=$3`, idgen.NowISO(), conversationID, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM conversation_context_snapshots WHERE conversation_id=$1 AND user_id=$2 AND status IN ('current','pending')`, conversationID, userID); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	dropContextCache(ctx, conversationID)
	a.syncSearchDocument(ctx, pair.User.ID)
	a.syncSearchDocument(ctx, assistantID)
	return nil
}

func (a *App) recordUsage(ctx context.Context, userID, conversationID, messageID, userInput string, history []chat.HistoryItem, output string, usage *llm.Usage) {
	prompt, completion, total := 0, 0, 0
	model := llm.ModelName()
	var measured, cached *int
	if usage != nil && usage.TotalTokens > 0 {
		prompt, completion, total = usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
		if usage.Model != "" {
			model = usage.Model
		}
		measured, cached = usage.CacheMeasuredPromptTokens, usage.CachedTokens
	} else {
		var b strings.Builder
		for _, item := range history {
			b.WriteString(item.Content)
			b.WriteByte('\n')
		}
		b.WriteString(userInput)
		prompt = max(1, (len(b.String())+3)/4)
		completion = max(1, (len(output)+3)/4)
		total = prompt + completion
	}
	if total <= 0 {
		return
	}
	_, _ = a.Pool.Exec(ctx, `INSERT INTO token_usage (user_id,conversation_id,message_id,model,prompt_tokens,completion_tokens,total_tokens,cache_measured_prompt_tokens,cached_tokens,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, userID, conversationID, messageID, model, prompt, completion, total, measured, cached, idgen.NowISO())
}

func mergeUsage(current, next *llm.Usage) *llm.Usage {
	if next == nil {
		return current
	}
	if current == nil {
		copy := *next
		return &copy
	}
	current.PromptTokens += next.PromptTokens
	current.CompletionTokens += next.CompletionTokens
	current.TotalTokens += next.TotalTokens
	if next.Model != "" {
		current.Model = next.Model
	}
	if next.CacheMeasuredPromptTokens != nil && next.CachedTokens != nil {
		baseM, baseC := 0, 0
		if current.CacheMeasuredPromptTokens != nil {
			baseM = *current.CacheMeasuredPromptTokens
		}
		if current.CachedTokens != nil {
			baseC = *current.CachedTokens
		}
		m := baseM + *next.CacheMeasuredPromptTokens
		c := baseC + *next.CachedTokens
		current.CacheMeasuredPromptTokens = &m
		current.CachedTokens = &c
	}
	return current
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
