package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"

	"chatlite/internal/application/chat"
	"chatlite/internal/application/rag"
	"chatlite/internal/application/skills"
	"chatlite/internal/application/uploads"
	"chatlite/internal/infrastructure/sandbox"
	"chatlite/internal/infrastructure/storage"
	"chatlite/internal/platform/httpx"
	"chatlite/internal/platform/idgen"
	"chatlite/internal/platform/paths"
)

type conversationDTO struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	PinnedAt  *string `json:"pinned_at"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

type messageDTO struct {
	ID             string               `json:"id"`
	ConversationID string               `json:"conversation_id"`
	Role           string               `json:"role"`
	Content        string               `json:"content"`
	Status         string               `json:"status"`
	CreatedAt      string               `json:"created_at"`
	ExecutionCards []chat.ExecutionCard `json:"executionCards"`
	Skills         []skills.Ref         `json:"skills,omitempty"`
	Attachments    []uploads.Attachment `json:"attachments,omitempty"`
}

type messagePair struct {
	User      messageDTO
	Assistant *messageDTO
	IsFirst   bool
	IsLatest  bool
}

type attachmentFile struct {
	ID       string
	FilePath string
	RefCount int
}

func (a *App) registerConversations(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/conversations", a.withAuth(a.listConversations))
	mux.HandleFunc("POST /api/conversations", a.withAuth(a.createConversationRoute))
	mux.HandleFunc("GET /api/conversations/{id}", a.withAuth(a.getConversationRoute))
	mux.HandleFunc("GET /api/conversations/{id}/context-usage", a.withAuth(a.getContextUsage))
	mux.HandleFunc("PATCH /api/conversations/{id}", a.withAuth(a.patchConversation))
	mux.HandleFunc("DELETE /api/conversations/{id}", a.withAuth(a.deleteConversationRoute))
	mux.HandleFunc("POST /api/conversations/{id}/stop", a.withAuth(a.stopConversationRoute))
	mux.HandleFunc("GET /api/conversations/{id}/messages", a.withAuth(a.listMessagesRoute))
	mux.HandleFunc("DELETE /api/conversations/{id}/messages/{messageId}", a.withAuth(a.deleteMessagePairRoute))
	mux.HandleFunc("GET /api/conversations/{id}/share", a.withAuth(a.getConversationShare))
	mux.HandleFunc("POST /api/conversations/{id}/share", a.withAuth(a.enableConversationShare))
	mux.HandleFunc("DELETE /api/conversations/{id}/share", a.withAuth(a.disableConversationShare))
	mux.HandleFunc("GET /api/shared/{token}", a.sharedConversation)
	mux.HandleFunc("GET /api/shared/{token}/attachments/{attachmentId}", a.sharedAttachment)
}

func safeTitle(text string) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	runes := []rune(text)
	if len(runes) > 40 {
		text = string(runes[:40])
	}
	if text == "" {
		return "新会话"
	}
	return text
}

func (a *App) listConversations(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	rows, err := a.Pool.Query(r.Context(), `SELECT id,title,pinned_at,created_at,updated_at FROM conversations WHERE user_id=$1 ORDER BY pinned_at DESC NULLS LAST, updated_at DESC, id DESC`, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	defer rows.Close()
	list := []conversationDTO{}
	for rows.Next() {
		var item conversationDTO
		if err := rows.Scan(&item.ID, &item.Title, &item.PinnedAt, &item.CreatedAt, &item.UpdatedAt); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		list = append(list, item)
	}
	httpx.WriteJSON(w, 200, map[string]any{"conversations": list})
}

func (a *App) createConversationRoute(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	title := safeTitle(httpx.AsString(body["title"]))
	if strings.TrimSpace(httpx.AsString(body["title"])) == "" {
		title = safeTitle("新会话")
	}
	id := idgen.NewID("conv")
	conv, err := a.createConversation(r.Context(), id, user.UserID, title)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": id, "reason": "created"})
	httpx.WriteJSON(w, 200, map[string]any{"conversation": conv})
}

func (a *App) getConversationRoute(w http.ResponseWriter, r *http.Request) {
	conv, err := a.getConversation(r.Context(), r.PathValue("id"), authFrom(r).UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if conv == nil {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"conversation": conv})
}

func (a *App) getContextUsage(w http.ResponseWriter, r *http.Request) {
	var usage *chat.ContextUsage
	err := a.Pool.QueryRow(r.Context(), `SELECT context_usage FROM conversations WHERE id=$1 AND user_id=$2`, r.PathValue("id"), authFrom(r).UserID).Scan(&usage)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	httpx.WriteJSON(w, 200, map[string]any{"contextUsage": usage})
}

func (a *App) patchConversation(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	exists, err := a.conversationExists(r.Context(), id, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if !exists {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	body := httpx.ReadJSON(r, 1<<20)
	if len(body) != 1 {
		httpx.Error(w, 400, "请求必须包含且仅包含一个有效操作")
		return
	}
	var conv *conversationDTO
	var reason string
	if pinned, ok := body["pinned"].(bool); ok && len(body) == 1 {
		var pin any
		if pinned {
			now := idgen.NowISO()
			pin = now
			reason = "pinned"
		} else {
			reason = "unpinned"
		}
		if _, err = a.Pool.Exec(r.Context(), `UPDATE conversations SET pinned_at=$1 WHERE id=$2 AND user_id=$3`, pin, id, user.UserID); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
	} else if title, ok := body["title"].(string); ok {
		title = strings.Join(strings.Fields(strings.TrimSpace(title)), " ")
		if title == "" || len([]rune(title)) > 40 {
			httpx.Error(w, 400, "标题长度必须为 1 到 40 个字符")
			return
		}
		if _, err = a.Pool.Exec(r.Context(), `UPDATE conversations SET title=$1, title_manually_set=TRUE WHERE id=$2 AND user_id=$3`, title, id, user.UserID); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		reason = "renamed"
	} else {
		httpx.Error(w, 400, "请求必须包含且仅包含一个有效操作")
		return
	}
	conv, err = a.getConversation(r.Context(), id, user.UserID)
	if err != nil || conv == nil {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": id, "reason": reason})
	httpx.WriteJSON(w, 200, map[string]any{"conversation": conv})
}

func (a *App) deleteConversationRoute(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	lease, ok := a.beginConversationLease(w, r, id)
	if !ok {
		return
	}
	defer lease.Release()
	exists, err := a.conversationExists(r.Context(), id, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if !exists {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	if streaming, err := a.hasStreaming(r.Context(), id, user.UserID); err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	} else if streaming {
		httpx.Error(w, 409, "会话正在生成回复，请先停止生成后再删除")
		return
	}
	if err := a.cleanupConversationWorkspace(r.Context(), id, user.UserID); err != nil {
		httpx.Error(w, 500, "工作区清理失败，请重试")
		return
	}
	files, err := a.deleteConversationData(r.Context(), id, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	for _, file := range files {
		_ = storage.Remove(r.Context(), file.FilePath)
	}
	_ = os.RemoveAll(paths.ConversationWorkspaceDir(id))
	rag.DeleteConversation(r.Context(), a.Pool, id)
	dropContextCache(r.Context(), id)
	emitToUser(user.UserID, "conversation_deleted", map[string]any{"conversationId": id})
	emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": id, "reason": "deleted"})
	httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

const messagePageSize = 6

const messageListSQL = `SELECT id,conversation_id,role,content,status,created_at,execution_cards,skill_refs,
	COALESCE((SELECT jsonb_agg(jsonb_build_object(
		'id', a.id, 'original_name', COALESCE(NULLIF(a.original_name,''), a.id),
		'public_path', a.public_path, 'mime_type', a.mime_type, 'size', a.size, 'created_at', a.created_at
	) ORDER BY a.created_at, a.id)
	FROM attachments a WHERE a.message_id=messages.id AND a.user_id=messages.user_id AND a.conversation_id=messages.conversation_id), '[]'::jsonb)
	FROM messages`

type messagePage struct {
	Messages []messageDTO `json:"messages"`
	HasOlder bool         `json:"hasOlder"`
	HasNewer bool         `json:"hasNewer"`
}

var errCursorMessageNotFound = errors.New("cursor message not found")

func (a *App) listMessagesRoute(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	mode, cursorID, invalid := parseMessagePageQuery(r.URL.Query())
	if invalid {
		httpx.Error(w, 400, "只能指定 around、before、after 中的一个")
		return
	}
	exists, err := a.conversationExists(r.Context(), id, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if !exists {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	page, err := a.loadMessagePage(r.Context(), id, user.UserID, mode, cursorID)
	if err != nil {
		if errors.Is(err, errCursorMessageNotFound) {
			httpx.Error(w, 404, "消息不存在")
			return
		}
		httpx.Error(w, 500, "服务器错误")
		return
	}
	httpx.WriteJSON(w, 200, page)
}

func parseMessagePageQuery(q url.Values) (mode, cursor string, invalid bool) {
	for _, key := range []string{"around", "before", "after"} {
		vals, ok := q[key]
		if !ok {
			continue
		}
		if mode != "" || len(vals) != 1 || strings.TrimSpace(vals[0]) == "" {
			return "", "", true
		}
		mode = key
		cursor = vals[0]
	}
	return mode, cursor, false
}

func (a *App) loadMessagePage(ctx context.Context, conversationID, userID, mode, cursorID string) (messagePage, error) {
	if mode == "" {
		return a.latestMessagePage(ctx, conversationID, userID)
	}
	cursor, err := a.findConversationMessage(ctx, conversationID, userID, cursorID)
	if err != nil {
		return messagePage{}, err
	}
	if cursor == nil {
		return messagePage{}, errCursorMessageNotFound
	}
	switch mode {
	case "before":
		return a.beforeMessagePage(ctx, conversationID, userID, cursor)
	case "after":
		return a.afterMessagePage(ctx, conversationID, userID, cursor)
	case "around":
		return a.aroundMessagePage(ctx, conversationID, userID, cursor)
	default:
		return messagePage{}, errors.New("invalid message page mode")
	}
}

func (a *App) latestMessagePage(ctx context.Context, conversationID, userID string) (messagePage, error) {
	list, err := a.queryMessageList(ctx, messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		ORDER BY created_at DESC, id DESC
		LIMIT `+strconv.Itoa(messagePageSize+1), conversationID, userID)
	if err != nil {
		return messagePage{}, err
	}
	page, hasOlder := trimNewest(list, messagePageSize)
	return newMessagePage(page, hasOlder, false), nil
}

func (a *App) beforeMessagePage(ctx context.Context, conversationID, userID string, cursor *messageDTO) (messagePage, error) {
	list, err := a.queryMessageList(ctx, messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		  AND (created_at<$3 OR (created_at=$3 AND id<$4))
		ORDER BY created_at DESC, id DESC
		LIMIT `+strconv.Itoa(messagePageSize+1), conversationID, userID, cursor.CreatedAt, cursor.ID)
	if err != nil {
		return messagePage{}, err
	}
	page, hasOlder := trimNewest(list, messagePageSize)
	// The cursor itself is strictly newer than this window, including when the window is empty.
	return newMessagePage(page, hasOlder, true), nil
}

func (a *App) afterMessagePage(ctx context.Context, conversationID, userID string, cursor *messageDTO) (messagePage, error) {
	list, err := a.queryMessageList(ctx, messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		  AND (created_at>$3 OR (created_at=$3 AND id>$4))
		ORDER BY created_at ASC, id ASC
		LIMIT `+strconv.Itoa(messagePageSize+1), conversationID, userID, cursor.CreatedAt, cursor.ID)
	if err != nil {
		return messagePage{}, err
	}
	hasNewer := len(list) > messagePageSize
	if hasNewer {
		list = list[:messagePageSize]
	}
	// The cursor itself is strictly older than this window, including when the window is empty.
	return newMessagePage(list, true, hasNewer), nil
}

func (a *App) aroundMessagePage(ctx context.Context, conversationID, userID string, cursor *messageDTO) (messagePage, error) {
	before, err := a.queryMessageList(ctx, messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		  AND (created_at<$3 OR (created_at=$3 AND id<$4))
		ORDER BY created_at DESC, id DESC
		LIMIT `+strconv.Itoa(messagePageSize), conversationID, userID, cursor.CreatedAt, cursor.ID)
	if err != nil {
		return messagePage{}, err
	}
	reverseMessages(before)
	after, err := a.queryMessageList(ctx, messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		  AND (created_at>$3 OR (created_at=$3 AND id>$4))
		ORDER BY created_at ASC, id ASC
		LIMIT `+strconv.Itoa(messagePageSize), conversationID, userID, cursor.CreatedAt, cursor.ID)
	if err != nil {
		return messagePage{}, err
	}
	window, hasOlder, hasNewer := fitAround(before, after, *cursor, messagePageSize)
	return newMessagePage(window, hasOlder, hasNewer), nil
}

func (a *App) findConversationMessage(ctx context.Context, conversationID, userID, messageID string) (*messageDTO, error) {
	var item messageDTO
	var rawSkills []byte
	err := a.Pool.QueryRow(ctx, messageListSQL+` WHERE id=$1 AND conversation_id=$2 AND user_id=$3`, messageID, conversationID, userID).
		Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.Status, &item.CreatedAt, &item.ExecutionCards, &rawSkills, &item.Attachments)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item.Skills = skills.ParseRefs(rawSkills)
	return &item, nil
}

func (a *App) queryMessageList(ctx context.Context, query string, args ...any) ([]messageDTO, error) {
	rows, err := a.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []messageDTO{}
	for rows.Next() {
		var item messageDTO
		var rawSkills []byte
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.Status, &item.CreatedAt, &item.ExecutionCards, &rawSkills, &item.Attachments); err != nil {
			return nil, err
		}
		item.Skills = skills.ParseRefs(rawSkills)
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

func newMessagePage(messages []messageDTO, hasOlder, hasNewer bool) messagePage {
	if messages == nil {
		messages = []messageDTO{}
	}
	return messagePage{Messages: messages, HasOlder: hasOlder, HasNewer: hasNewer}
}

func trimNewest(list []messageDTO, limit int) ([]messageDTO, bool) {
	more := len(list) > limit
	if more {
		list = list[:limit]
	}
	reverseMessages(list)
	if list == nil {
		list = []messageDTO{}
	}
	return list, more
}

func reverseMessages(list []messageDTO) {
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
}

// fitAround returns a chronological window of at most limit messages containing anchor.
// before and after are chronological: the nearest older messages are at the end of before,
// and the nearest newer messages are at the start of after. Neighbor slots are split in half
// first; leftover slots fill the older side, then the newer side, so a short side is topped up
// from the other side. Callers pass one extra message per side so the bools can see past the window.
func fitAround(before, after []messageDTO, anchor messageDTO, limit int) ([]messageDTO, bool, bool) {
	if limit < 1 {
		return []messageDTO{anchor}, false, false
	}
	slots := limit - 1
	half := slots / 2
	takeBefore := min(half, len(before))
	takeAfter := min(half, len(after))
	leftover := slots - takeBefore - takeAfter
	if extra := len(before) - takeBefore; extra > 0 {
		if extra > leftover {
			extra = leftover
		}
		takeBefore += extra
		leftover -= extra
	}
	if extra := len(after) - takeAfter; extra > 0 && leftover > 0 {
		if extra > leftover {
			extra = leftover
		}
		takeAfter += extra
	}
	window := make([]messageDTO, 0, takeBefore+1+takeAfter)
	window = append(window, before[len(before)-takeBefore:]...)
	window = append(window, anchor)
	window = append(window, after[:takeAfter]...)
	return window, len(before) > takeBefore, len(after) > takeAfter
}

func (a *App) deleteMessagePairRoute(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	conversationID := r.PathValue("id")
	lease, ok := a.beginConversationLease(w, r, conversationID)
	if !ok {
		return
	}
	defer lease.Release()
	exists, err := a.conversationExists(r.Context(), conversationID, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if !exists {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	if streaming, err := a.hasStreaming(r.Context(), conversationID, user.UserID); err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	} else if streaming {
		httpx.Error(w, 409, "会话正在生成回复")
		return
	}
	pair, err := a.getMessagePair(r.Context(), conversationID, user.UserID, r.PathValue("messageId"))
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if pair == nil {
		httpx.Error(w, 404, "用户消息不存在")
		return
	}
	assistantContent := ""
	if pair.Assistant != nil {
		assistantContent = pair.Assistant.Content
	}
	refs := attachmentIDsFromContent(pair.User.Content + "\n" + assistantContent)
	deleted, files, next, err := a.deleteMessagePairData(r.Context(), conversationID, user.UserID, pair, refs)
	if err != nil {
		status := 500
		if he, ok := err.(*httpStatusError); ok {
			status = he.status
		}
		httpx.Error(w, status, err.Error())
		return
	}
	for _, file := range files {
		_ = storage.Remove(r.Context(), file.FilePath)
	}
	if deleted {
		_ = os.RemoveAll(paths.ConversationWorkspaceDir(conversationID))
		rag.DeleteConversation(r.Context(), a.Pool, conversationID)
		dropContextCache(r.Context(), conversationID)
	} else {
		dropContextCache(r.Context(), conversationID)
		rag.DeleteMessage(r.Context(), a.Pool, user.UserID, pair.User.ID)
		if pair.Assistant != nil {
			rag.DeleteMessage(r.Context(), a.Pool, user.UserID, pair.Assistant.ID)
		}
		if pair.IsFirst && next != nil {
			nextInput := stripUserImageContent(next.User.Content)
			_ = a.updateAutoTitle(r.Context(), conversationID, user.UserID, safeTitle(nextInput))
			if next.Assistant != nil {
				chat.ScheduleTitle(a.Pool, user.UserID, conversationID, nextInput, next.Assistant.Content, func() {
					emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": "title_updated"})
				})
			}
		}
	}
	assistantID := any(nil)
	if pair.Assistant != nil {
		assistantID = pair.Assistant.ID
	}
	emitToUser(user.UserID, "messages_changed", map[string]any{"conversationId": conversationID, "reason": "pair_deleted", "userMessageId": pair.User.ID, "messageId": assistantID})
	reason := "updated"
	if deleted {
		emitToUser(user.UserID, "conversation_deleted", map[string]any{"conversationId": conversationID})
		reason = "deleted"
	}
	emitToUser(user.UserID, "conversations_changed", map[string]any{"conversationId": conversationID, "reason": reason})
	httpx.WriteJSON(w, 200, map[string]any{"ok": true, "conversationDeleted": deleted})
}

type httpStatusError struct {
	status int
	msg    string
}

func (e *httpStatusError) Error() string { return e.msg }

func (a *App) createConversation(ctx context.Context, id, userID, title string) (*conversationDTO, error) {
	now := idgen.NowISO()
	_, err := a.Pool.Exec(ctx, `INSERT INTO conversations (id,user_id,title,created_at,updated_at) VALUES ($1,$2,$3,$4,$5)`, id, userID, title, now, now)
	if err != nil {
		return nil, err
	}
	return a.getConversation(ctx, id, userID)
}

func (a *App) getConversation(ctx context.Context, id, userID string) (*conversationDTO, error) {
	var item conversationDTO
	err := a.Pool.QueryRow(ctx, `SELECT id,title,pinned_at,created_at,updated_at FROM conversations WHERE id=$1 AND user_id=$2`, id, userID).
		Scan(&item.ID, &item.Title, &item.PinnedAt, &item.CreatedAt, &item.UpdatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (a *App) conversationExists(ctx context.Context, id, userID string) (bool, error) {
	var found string
	err := a.Pool.QueryRow(ctx, `SELECT id FROM conversations WHERE id=$1 AND user_id=$2`, id, userID).Scan(&found)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

type liveGeneration struct {
	mu          sync.Mutex
	cancel      context.CancelFunc
	assistantID string
	userID      string
	stopped     bool
	committed   bool
}

var liveGenerations sync.Map

func beginGeneration(conversationID, assistantID, userID string) (context.Context, *liveGeneration, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	gen := &liveGeneration{cancel: cancel, assistantID: assistantID, userID: userID}
	liveGenerations.Store(conversationID, gen)
	return ctx, gen, func() {
		if current, ok := liveGenerations.Load(conversationID); ok && current == gen {
			liveGenerations.Delete(conversationID)
		}
	}
}

func (g *liveGeneration) commit(fn func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return false
	}
	fn()
	g.committed = true
	return true
}

func generationOwner(conversationID string) string {
	current, ok := liveGenerations.Load(conversationID)
	if !ok {
		return ""
	}
	gen := current.(*liveGeneration)
	gen.mu.Lock()
	defer gen.mu.Unlock()
	return gen.userID
}

func stopPlan(exists bool, liveOwner, caller string) (cancel bool, code int) {
	if !exists {
		return false, 404
	}
	if liveOwner != "" && liveOwner != caller {
		return false, 403
	}
	return true, 200
}

func cancelGeneration(conversationID string) (assistantID, userID string, revert bool) {
	current, ok := liveGenerations.Load(conversationID)
	if !ok {
		return "", "", false
	}
	gen := current.(*liveGeneration)
	gen.mu.Lock()
	defer gen.mu.Unlock()
	gen.stopped = true
	if gen.cancel != nil {
		gen.cancel()
	}
	return gen.assistantID, gen.userID, gen.committed
}

func (a *App) stopConversationRoute(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	user := authFrom(r)
	exists, err := a.conversationExists(r.Context(), id, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	cancel, code := stopPlan(exists, generationOwner(id), user.UserID)
	if !cancel {
		if code == 403 {
			httpx.Error(w, 403, "无权停止该会话")
			return
		}
		httpx.Error(w, 404, "会话不存在")
		return
	}
	assistantID, ownerID, committed := cancelGeneration(id)
	if ownerID != "" && ownerID != user.UserID {
		httpx.Error(w, 403, "无权停止该会话")
		return
	}
	if assistantID != "" && committed {
		// runCtx is already cancelled. A committed reply stays completed.
	} else if assistantID == "" {
		if err = a.interruptStreaming(r.Context(), id, user.UserID, ""); err != nil {
			httpx.Error(w, 500, "停止生成失败")
			return
		}
	}
	httpx.WriteJSON(w, 200, map[string]any{"ok": true})
}

func (a *App) discardAssistant(ctx context.Context, conversationID, userID, assistantID string, revertSnapshot bool) {
	if assistantID == "" {
		return
	}
	_, _ = a.Pool.Exec(ctx, `UPDATE messages SET status='interrupted', content='已取消' WHERE id=$1 AND user_id=$2 AND conversation_id=$3 AND role='assistant' AND status IN ('streaming','completed')`, assistantID, userID, conversationID)
	rag.DeleteMessage(ctx, a.Pool, userID, assistantID)
	if revertSnapshot {
		chat.DeleteCurrentSnapshots(ctx, a.Pool, conversationID, userID)
	}
}

func (a *App) interruptStreaming(ctx context.Context, conversationID, userID, messageID string) error {
	query := `UPDATE messages SET status='interrupted', content=CASE WHEN COALESCE(content, '') = '' THEN '已取消' ELSE content END WHERE conversation_id=$1 AND user_id=$2 AND role='assistant' AND status='streaming'`
	args := []any{conversationID, userID}
	if messageID != "" {
		query += ` AND id=$3`
		args = append(args, messageID)
	}
	_, err := a.Pool.Exec(ctx, query, args...)
	return err
}

func (a *App) hasStreaming(ctx context.Context, conversationID, userID string) (bool, error) {
	var id string
	err := a.Pool.QueryRow(ctx, `SELECT id FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='assistant' AND status='streaming' LIMIT 1`, conversationID, userID).Scan(&id)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (a *App) updateAutoTitle(ctx context.Context, conversationID, userID, title string) error {
	_, err := a.Pool.Exec(ctx, `UPDATE conversations SET title=$1 WHERE id=$2 AND user_id=$3 AND title_manually_set=FALSE`, title, conversationID, userID)
	return err
}

func (a *App) touchConversation(ctx context.Context, conversationID, userID string) {
	_, _ = a.Pool.Exec(ctx, `UPDATE conversations SET updated_at=$1 WHERE id=$2 AND user_id=$3`, idgen.NowISO(), conversationID, userID)
}

func (a *App) deleteConversationData(ctx context.Context, conversationID, userID string) ([]attachmentFile, error) {
	rows, err := a.Pool.Query(ctx, `SELECT id,file_path,ref_count FROM attachments WHERE conversation_id=$1 AND user_id=$2`, conversationID, userID)
	if err != nil {
		return nil, err
	}
	var files []attachmentFile
	for rows.Next() {
		var file attachmentFile
		if err := rows.Scan(&file.ID, &file.FilePath, &file.RefCount); err != nil {
			rows.Close()
			return nil, err
		}
		files = append(files, file)
	}
	rows.Close()
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	removed, err := deleteAttachmentRows(ctx, tx, files, userID)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `UPDATE conversation_shares SET source_deleted_at=COALESCE(source_deleted_at,$1) WHERE conversation_id=$2`, idgen.NowISO(), conversationID); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1 AND user_id=$2`, conversationID, userID); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM conversations WHERE id=$1 AND user_id=$2`, conversationID, userID); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return removed, nil
}

func dropContextCache(ctx context.Context, conversationID string) {
	store, enabled, err := openContextStore()
	if !enabled || err != nil || store == nil {
		return
	}
	_ = store.Delete(ctx, conversationID)
}

func (a *App) getMessagePair(ctx context.Context, conversationID, userID, userMessageID string) (*messagePair, error) {
	var user messageDTO
	var userSkills []byte
	err := a.Pool.QueryRow(ctx, `SELECT id,conversation_id,role,content,status,created_at,execution_cards,skill_refs FROM messages WHERE id=$1 AND conversation_id=$2 AND user_id=$3 AND role='user'`, userMessageID, conversationID, userID).
		Scan(&user.ID, &user.ConversationID, &user.Role, &user.Content, &user.Status, &user.CreatedAt, &user.ExecutionCards, &userSkills)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user.Skills = skills.ParseRefs(userSkills)
	var assistant messageDTO
	var assistantSkills []byte
	err = a.Pool.QueryRow(ctx, `SELECT id,conversation_id,role,content,status,created_at,execution_cards,skill_refs FROM messages candidate
		WHERE candidate.conversation_id=$1 AND candidate.user_id=$2 AND candidate.role='assistant' AND candidate.created_at>$3
		AND NOT EXISTS (
			SELECT 1 FROM messages boundary WHERE boundary.conversation_id=candidate.conversation_id AND boundary.user_id=candidate.user_id
			AND boundary.role='user' AND boundary.created_at>$3 AND boundary.created_at<candidate.created_at
		)
		ORDER BY candidate.created_at ASC, candidate.id ASC LIMIT 1`, conversationID, userID, user.CreatedAt).
		Scan(&assistant.ID, &assistant.ConversationID, &assistant.Role, &assistant.Content, &assistant.Status, &assistant.CreatedAt, &assistant.ExecutionCards, &assistantSkills)
	var assistantPtr *messageDTO
	if err == nil {
		assistant.Skills = skills.ParseRefs(assistantSkills)
		assistantPtr = &assistant
	} else if err != pgx.ErrNoRows {
		return nil, err
	}
	var firstAt, latestAt string
	_ = a.Pool.QueryRow(ctx, `SELECT created_at FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='user' ORDER BY created_at ASC, id ASC LIMIT 1`, conversationID, userID).Scan(&firstAt)
	_ = a.Pool.QueryRow(ctx, `SELECT created_at FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='user' ORDER BY created_at DESC, id DESC LIMIT 1`, conversationID, userID).Scan(&latestAt)
	return &messagePair{User: user, Assistant: assistantPtr, IsFirst: firstAt == user.CreatedAt, IsLatest: latestAt == user.CreatedAt}, nil
}

func (a *App) deleteMessagePairData(ctx context.Context, conversationID, userID string, pair *messagePair, refs []string) (bool, []attachmentFile, *messagePair, error) {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return false, nil, nil, err
	}
	defer tx.Rollback(ctx)
	var streaming string
	err = tx.QueryRow(ctx, `SELECT id FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='assistant' AND status='streaming' LIMIT 1`, conversationID, userID).Scan(&streaming)
	if err == nil {
		return false, nil, nil, &httpStatusError{409, "会话正在生成回复"}
	}
	messageIDs := []string{pair.User.ID}
	if pair.Assistant != nil {
		messageIDs = append(messageIDs, pair.Assistant.ID)
	}
	candidates, err := attachmentsForRemoval(ctx, tx, conversationID, userID, messageIDs, refs, "")
	if err != nil {
		return false, nil, nil, err
	}
	files, err := deleteAttachmentRows(ctx, tx, candidates, userID)
	if err != nil {
		return false, nil, nil, err
	}
	args := make([]any, 0, len(messageIDs)+2)
	for _, id := range messageIDs {
		args = append(args, id)
	}
	args = append(args, conversationID, userID)
	if _, err = tx.Exec(ctx, `DELETE FROM messages WHERE id IN (`+placeholders(len(messageIDs), 1)+`) AND conversation_id=$`+itoa(len(messageIDs)+1)+` AND user_id=$`+itoa(len(messageIDs)+2), args...); err != nil {
		return false, nil, nil, err
	}
	var remaining int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='user'`, conversationID, userID).Scan(&remaining); err != nil {
		return false, nil, nil, err
	}
	if remaining == 0 {
		if err = a.cleanupConversationWorkspace(ctx, conversationID, userID); err != nil {
			return false, nil, nil, err
		}
		rows, err := tx.Query(ctx, `SELECT id,file_path,ref_count FROM attachments WHERE conversation_id=$1 AND user_id=$2`, conversationID, userID)
		if err != nil {
			return false, nil, nil, err
		}
		var rest []attachmentFile
		for rows.Next() {
			var file attachmentFile
			if err = rows.Scan(&file.ID, &file.FilePath, &file.RefCount); err != nil {
				rows.Close()
				return false, nil, nil, err
			}
			rest = append(rest, file)
		}
		rows.Close()
		restRemoved, err := deleteAttachmentRows(ctx, tx, rest, userID)
		if err != nil {
			return false, nil, nil, err
		}
		if _, err = tx.Exec(ctx, `UPDATE conversation_shares SET source_deleted_at=COALESCE(source_deleted_at,$1) WHERE conversation_id=$2`, idgen.NowISO(), conversationID); err != nil {
			return false, nil, nil, err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM conversations WHERE id=$1 AND user_id=$2`, conversationID, userID); err != nil {
			return false, nil, nil, err
		}
		if err = tx.Commit(ctx); err != nil {
			return false, nil, nil, err
		}
		return true, append(files, restRemoved...), nil, nil
	}
	if _, err = tx.Exec(ctx, `UPDATE conversations SET updated_at=$1 WHERE id=$2 AND user_id=$3`, idgen.NowISO(), conversationID, userID); err != nil {
		return false, nil, nil, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM conversation_context_snapshots WHERE conversation_id=$1 AND user_id=$2 AND (covered_message_created_at>$3 OR (covered_message_created_at=$3 AND covered_message_id>=$4))`, conversationID, userID, pair.User.CreatedAt, pair.User.ID); err != nil {
		return false, nil, nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, nil, nil, err
	}
	var nextID string
	err = a.Pool.QueryRow(ctx, `SELECT id FROM messages WHERE conversation_id=$1 AND user_id=$2 AND role='user' ORDER BY created_at ASC, id ASC LIMIT 1`, conversationID, userID).Scan(&nextID)
	var next *messagePair
	if err == nil {
		next, _ = a.getMessagePair(ctx, conversationID, userID, nextID)
	}
	return false, files, next, nil
}

func (a *App) cleanupConversationWorkspace(ctx context.Context, conversationID, userID string) error {
	if err := sandbox.DeleteSession(ctx, conversationID); err != nil {
		return err
	}
	return storage.DeleteWorkspace(ctx, userID, conversationID)
}

func attachmentsForRemoval(ctx context.Context, tx pgx.Tx, conversationID, userID string, messageIDs, refs []string, protect string) ([]attachmentFile, error) {
	if len(messageIDs) == 0 && len(refs) == 0 {
		return nil, nil
	}
	args := []any{conversationID, userID}
	clauses := []string{}
	if len(messageIDs) > 0 {
		start := len(args) + 1
		clauses = append(clauses, `message_id IN (`+placeholders(len(messageIDs), start)+`)`)
		for _, id := range messageIDs {
			args = append(args, id)
		}
	}
	if len(refs) > 0 {
		start := len(args) + 1
		clauses = append(clauses, `(id IN (`+placeholders(len(refs), start)+`) AND message_id IS NULL)`)
		for _, id := range refs {
			args = append(args, id)
		}
	}
	sql := `SELECT id,file_path,ref_count FROM attachments WHERE conversation_id=$1 AND user_id=$2 AND (` + strings.Join(clauses, " OR ") + `)`
	if protect != "" {
		args = append(args, protect)
		sql += ` AND (message_id IS NULL OR message_id<>$` + itoa(len(args)) + `)`
	}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []attachmentFile
	for rows.Next() {
		var file attachmentFile
		if err := rows.Scan(&file.ID, &file.FilePath, &file.RefCount); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

func deleteAttachmentRows(ctx context.Context, tx pgx.Tx, files []attachmentFile, userID string) ([]attachmentFile, error) {
	if len(files) == 0 {
		return nil, nil
	}
	allIDs := make([]any, 0, len(files))
	var deleteFiles []attachmentFile
	var heldIDs []string
	for _, file := range files {
		allIDs = append(allIDs, file.ID)
		if file.RefCount > 0 {
			heldIDs = append(heldIDs, file.ID)
		} else {
			deleteFiles = append(deleteFiles, file)
		}
	}
	args := append(append([]any{}, allIDs...), userID)
	ph := placeholders(len(files), 1)
	userPh := "$" + itoa(len(files)+1)
	// 这些附件即使被分享快照引用，也不再属于原消息/原会话，头像与生图记录按原逻辑清理。
	if _, err := tx.Exec(ctx, `UPDATE users SET avatar_attachment_id=NULL WHERE avatar_attachment_id IN (`+ph+`) AND id=`+userPh, args...); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM image_generations WHERE result_attachment_id IN (`+ph+`) AND user_id=`+userPh, args...); err != nil {
		return nil, err
	}
	if len(heldIDs) > 0 {
		heldArgs := make([]any, 0, len(heldIDs)+1)
		for _, id := range heldIDs {
			heldArgs = append(heldArgs, id)
		}
		heldArgs = append(heldArgs, userID)
		if _, err := tx.Exec(ctx, `UPDATE attachments SET message_id=NULL, conversation_id=NULL WHERE id IN (`+placeholders(len(heldIDs), 1)+`) AND user_id=$`+itoa(len(heldIDs)+1), heldArgs...); err != nil {
			return nil, err
		}
	}
	if len(deleteFiles) > 0 {
		delArgs := make([]any, 0, len(deleteFiles)+1)
		for _, file := range deleteFiles {
			delArgs = append(delArgs, file.ID)
		}
		delArgs = append(delArgs, userID)
		if _, err := tx.Exec(ctx, `DELETE FROM attachments WHERE id IN (`+placeholders(len(deleteFiles), 1)+`) AND user_id=$`+itoa(len(deleteFiles)+1), delArgs...); err != nil {
			return nil, err
		}
	}
	return deleteFiles, nil
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

var fileRefRE = regexp.MustCompile(`!?\[[^\]]*\]\(/api/files/([^\s)]+)(?:\s+["'][^"']*["'])?\)`)

func attachmentIDsFromContent(content string) []string {
	seen := map[string]struct{}{}
	var ids []string
	for _, match := range fileRefRE.FindAllStringSubmatch(content, -1) {
		id := match[1]
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func stripUserImageContent(content string) string {
	text := fileRefRE.ReplaceAllString(content, "")
	text = regexp.MustCompile(`[ \t]+\n`).ReplaceAllString(text, "\n")
	text = regexp.MustCompile(`\n{3,}`).ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}
