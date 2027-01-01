package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"chatlite/internal/application/uploads"
	"chatlite/internal/infrastructure/authsec"
	"chatlite/internal/platform/httpx"
	"chatlite/internal/platform/idgen"
)

var (
	shareTokenRE      = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)
	shareAttachmentRE = regexp.MustCompile(`^att_[A-Za-z0-9_-]{1,80}$`)
)

type conversationShareState struct {
	Shared   bool   `json:"shared"`
	Token    string `json:"token,omitempty"`
	Path     string `json:"path,omitempty"`
	SharedAt string `json:"sharedAt,omitempty"`
}

func (a *App) readConversationShare(w http.ResponseWriter, r *http.Request, userID, id string) (conversationShareState, bool) {
	var token, sharedAt *string
	err := a.Pool.QueryRow(r.Context(), `SELECT share_token, shared_at FROM conversations WHERE id=$1 AND user_id=$2`, id, userID).Scan(&token, &sharedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "会话不存在")
		return conversationShareState{}, false
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return conversationShareState{}, false
	}
	if token == nil || strings.TrimSpace(*token) == "" {
		return conversationShareState{Shared: false}, true
	}
	state := conversationShareState{Shared: true, Token: *token, Path: "/share/" + *token}
	if sharedAt != nil {
		state.SharedAt = *sharedAt
	}
	return state, true
}

func (a *App) getConversationShare(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	state, ok := a.readConversationShare(w, r, user.UserID, r.PathValue("id"))
	if !ok {
		return
	}
	httpx.WriteJSON(w, 200, state)
}

func (a *App) enableConversationShare(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	state, ok := a.readConversationShare(w, r, user.UserID, id)
	if !ok {
		return
	}
	if state.Shared {
		httpx.WriteJSON(w, 200, state)
		return
	}
	now := idgen.NowISO()
	for attempt := 0; attempt < 4; attempt++ {
		token := idgen.NewToken()
		tag, err := a.Pool.Exec(r.Context(), `UPDATE conversations SET share_token=$1, shared_at=$2
			WHERE id=$3 AND user_id=$4 AND share_token IS NULL`, token, now, id, user.UserID)
		if err != nil {
			// Token collision on the unique partial index is extremely unlikely; retry with a fresh token.
			continue
		}
		if tag.RowsAffected() == 0 {
			state, ok = a.readConversationShare(w, r, user.UserID, id)
			if !ok {
				return
			}
			if state.Shared {
				httpx.WriteJSON(w, 200, state)
				return
			}
			httpx.Error(w, 500, "开启分享失败")
			return
		}
		httpx.WriteJSON(w, 200, conversationShareState{Shared: true, Token: token, Path: "/share/" + token, SharedAt: now})
		return
	}
	httpx.Error(w, 500, "开启分享失败")
}

func (a *App) disableConversationShare(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	tag, err := a.Pool.Exec(r.Context(), `UPDATE conversations SET share_token=NULL, shared_at=NULL WHERE id=$1 AND user_id=$2`, id, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	httpx.WriteJSON(w, 200, conversationShareState{Shared: false})
}

type sharedAttachmentDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MimeType  string `json:"mimeType"`
	Size      int64  `json:"size"`
	URL       string `json:"url"`
	CreatedAt string `json:"createdAt"`
}

type sharedMessageDTO struct {
	ID             string                `json:"id"`
	Role           string                `json:"role"`
	Content        string                `json:"content"`
	Status         string                `json:"status"`
	CreatedAt      string                `json:"createdAt"`
	ExecutionCards []any                 `json:"executionCards,omitempty"`
	Skills         []any                 `json:"skills,omitempty"`
	Attachments    []sharedAttachmentDTO `json:"attachments,omitempty"`
}

type sharedConversationDTO struct {
	Title     string             `json:"title"`
	CreatedAt string             `json:"createdAt"`
	UpdatedAt string             `json:"updatedAt"`
	SharedAt  string             `json:"sharedAt"`
	Messages  []sharedMessageDTO `json:"messages"`
}

func setShareNoIndex(w http.ResponseWriter) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func (a *App) sharedConversation(w http.ResponseWriter, r *http.Request) {
	setShareNoIndex(w)
	token := r.PathValue("token")
	if !shareTokenRE.MatchString(token) {
		httpx.Error(w, 404, "分享链接不存在或已关闭")
		return
	}
	var convID, userID, title, createdAt, updatedAt, sharedAt string
	var sharedAtPtr *string
	err := a.Pool.QueryRow(r.Context(), `SELECT id, user_id, title, created_at, updated_at, shared_at
		FROM conversations WHERE share_token=$1`, token).Scan(&convID, &userID, &title, &createdAt, &updatedAt, &sharedAtPtr)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "分享链接不存在或已关闭")
		return
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if sharedAtPtr != nil {
		sharedAt = *sharedAtPtr
	}
	list, err := a.queryMessageList(r.Context(), messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		ORDER BY created_at ASC, id ASC`, convID, userID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	out := sharedConversationDTO{Title: title, CreatedAt: createdAt, UpdatedAt: updatedAt, SharedAt: sharedAt, Messages: make([]sharedMessageDTO, 0, len(list))}
	for _, item := range list {
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		msg := sharedMessageDTO{
			ID:        item.ID,
			Role:      item.Role,
			Content:   item.Content,
			Status:    item.Status,
			CreatedAt: item.CreatedAt,
		}
		for _, card := range item.ExecutionCards {
			msg.ExecutionCards = append(msg.ExecutionCards, card)
		}
		for _, ref := range item.Skills {
			msg.Skills = append(msg.Skills, ref)
		}
		for _, att := range item.Attachments {
			msg.Attachments = append(msg.Attachments, sharedAttachmentDTO{
				ID:        att.ID,
				Name:      attName(att),
				MimeType:  att.MimeType,
				Size:      att.Size,
				URL:       "/api/shared/" + token + "/attachments/" + att.ID,
				CreatedAt: att.CreatedAt,
			})
		}
		out.Messages = append(out.Messages, msg)
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, 200, out)
}

func attName(att uploads.Attachment) string {
	if strings.TrimSpace(att.OriginalName) != "" {
		return att.OriginalName
	}
	return att.ID
}

func (a *App) sharedAttachment(w http.ResponseWriter, r *http.Request) {
	setShareNoIndex(w)
	token := r.PathValue("token")
	attachmentID := r.PathValue("attachmentId")
	if !shareTokenRE.MatchString(token) || !shareAttachmentRE.MatchString(attachmentID) {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	var path, mimeType string
	var name *string
	err := a.Pool.QueryRow(r.Context(), `SELECT a.file_path, a.mime_type, a.original_name
		FROM attachments a
		JOIN messages m ON m.id=a.message_id AND m.user_id=a.user_id AND m.conversation_id=a.conversation_id
		JOIN conversations c ON c.id=m.conversation_id
		WHERE a.id=$1 AND c.share_token=$2`, attachmentID, token).Scan(&path, &mimeType, &name)
	if err != nil {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	label := "download"
	if name != nil && *name != "" {
		label = *name
	}
	disposition := "inline"
	if authsec.IsTextUploadName(label) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		disposition = "attachment; filename*=UTF-8''" + urlQuery(label)
	} else if r.URL.Query().Get("download") == "1" {
		disposition = "attachment; filename*=UTF-8''" + urlQuery(label)
	}
	streamStored(w, r, path, mimeType, disposition)
}
