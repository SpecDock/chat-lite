package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/application/skills"
	"chatlite/internal/application/uploads"
	"chatlite/internal/infrastructure/authsec"
	"chatlite/internal/infrastructure/storage"
	"chatlite/internal/platform/httpx"
	"chatlite/internal/platform/idgen"
)

var (
	shareTokenRE      = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)
	shareAttachmentRE = regexp.MustCompile(`^att_[A-Za-z0-9_-]{1,80}$`)
)

const (
	shareTimeLayout       = "2006-01-02T15:04:05.000Z"
	shareAccessThrottle   = time.Hour
	shareRetentionPeriod  = 30 * 24 * time.Hour // 一个月按 30 天计算
	shareGCLockKey        = "chat_lite_share_gc"
	shareMigrateLockKey   = "chat_lite_share_migration"
	shareGCPollInterval   = time.Hour
	shareGCMaxBatch       = 200
	shareGCStartupDelay   = 2 * time.Minute
	shareLegacyCleanupSQL = `UPDATE conversations SET share_token=NULL, shared_at=NULL WHERE id=$1 AND user_id=$2`
)

type conversationShareState struct {
	Shared   bool   `json:"shared"`
	Token    string `json:"token,omitempty"`
	Path     string `json:"path,omitempty"`
	SharedAt string `json:"sharedAt,omitempty"`
}

type shareSnapshot struct {
	Title     string             `json:"title"`
	CreatedAt string             `json:"createdAt"`
	UpdatedAt string             `json:"updatedAt"`
	Messages  []sharedMessageDTO `json:"messages"`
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

type shareDB interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func shareTimeNow() string {
	return time.Now().UTC().Format(shareTimeLayout)
}

func shareGCDeadline() string {
	return time.Now().UTC().Add(-shareRetentionPeriod).Format(shareTimeLayout)
}

func (a *App) readConversationShare(w http.ResponseWriter, r *http.Request, userID, id string) (conversationShareState, bool) {
	var exists int
	err := a.Pool.QueryRow(r.Context(), `SELECT 1 FROM conversations WHERE id=$1 AND user_id=$2`, id, userID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "会话不存在")
		return conversationShareState{}, false
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return conversationShareState{}, false
	}
	var token, sharedAt string
	err = a.Pool.QueryRow(r.Context(), `SELECT token, shared_at FROM conversation_shares WHERE conversation_id=$1 AND owner_user_id=$2`, id, userID).Scan(&token, &sharedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return conversationShareState{Shared: false}, true
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return conversationShareState{}, false
	}
	return conversationShareState{Shared: true, Token: token, Path: "/share/" + token, SharedAt: sharedAt}, true
}

func (a *App) getConversationShare(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	state, ok := a.readConversationShare(w, r, user.UserID, r.PathValue("id"))
	if !ok {
		return
	}
	httpx.WriteJSON(w, 200, state)
}

// snapshotConversation 冻结当时的用户/助手消息与附件元数据；后续新消息、编辑、删除都不会改变快照。
func snapshotConversation(ctx context.Context, q shareDB, conversationID, userID, token string) ([]sharedMessageDTO, []string, error) {
	rows, err := q.Query(ctx, messageListSQL+`
		WHERE conversation_id=$1 AND user_id=$2
		ORDER BY created_at ASC, id ASC`, conversationID, userID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []sharedMessageDTO{}
	seenAttachments := map[string]bool{}
	attachmentIDs := []string{}
	for rows.Next() {
		var item messageDTO
		var rawSkills []byte
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.Status, &item.CreatedAt, &item.ExecutionCards, &rawSkills, &item.Attachments); err != nil {
			return nil, nil, err
		}
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		item.Skills = skills.ParseRefs(rawSkills)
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
			if !seenAttachments[att.ID] {
				seenAttachments[att.ID] = true
				attachmentIDs = append(attachmentIDs, att.ID)
			}
		}
		out = append(out, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return out, attachmentIDs, nil
}

func snapshotAttachmentIDs(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var snap shareSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, msg := range snap.Messages {
		for _, att := range msg.Attachments {
			if att.ID != "" && !seen[att.ID] {
				seen[att.ID] = true
				out = append(out, att.ID)
			}
		}
	}
	return out
}

func shareSnapshotHasAttachment(raw []byte, id string) bool {
	for _, candidate := range snapshotAttachmentIDs(raw) {
		if candidate == id {
			return true
		}
	}
	return false
}

func (a *App) enableShareAttempt(ctx context.Context, userID, conversationID, token string) (conversationShareState, error) {
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		return conversationShareState{}, err
	}
	defer tx.Rollback(ctx)
	var title, createdAt, updatedAt string
	err = tx.QueryRow(ctx, `SELECT title, created_at, updated_at FROM conversations WHERE id=$1 AND user_id=$2 FOR UPDATE`, conversationID, userID).
		Scan(&title, &createdAt, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return conversationShareState{}, pgx.ErrNoRows
	}
	if err != nil {
		return conversationShareState{}, err
	}
	var existingToken, existingSharedAt string
	err = tx.QueryRow(ctx, `SELECT token, shared_at FROM conversation_shares WHERE conversation_id=$1 AND owner_user_id=$2`, conversationID, userID).
		Scan(&existingToken, &existingSharedAt)
	if err == nil {
		return conversationShareState{Shared: true, Token: existingToken, Path: "/share/" + existingToken, SharedAt: existingSharedAt}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return conversationShareState{}, err
	}
	messages, attachmentIDs, err := snapshotConversation(ctx, tx, conversationID, userID, token)
	if err != nil {
		return conversationShareState{}, err
	}
	snap := shareSnapshot{Title: title, CreatedAt: createdAt, UpdatedAt: updatedAt, Messages: messages}
	raw, err := json.Marshal(snap)
	if err != nil {
		return conversationShareState{}, err
	}
	now := shareTimeNow()
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_shares (id,token,conversation_id,owner_user_id,title,snapshot,shared_at)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7)`, idgen.NewID("shr"), token, conversationID, userID, title, string(raw), now); err != nil {
		return conversationShareState{}, err
	}
	if len(attachmentIDs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE attachments SET ref_count=ref_count+1 WHERE id=ANY($1)`, attachmentIDs); err != nil {
			return conversationShareState{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return conversationShareState{}, err
	}
	return conversationShareState{Shared: true, Token: token, Path: "/share/" + token, SharedAt: now}, nil
}

func (a *App) enableConversationShare(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		token := idgen.NewToken()
		state, err := a.enableShareAttempt(r.Context(), user.UserID, id, token)
		if err == nil {
			httpx.WriteJSON(w, 200, state)
			return
		}
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, 404, "会话不存在")
			return
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			lastErr = err
			continue
		}
		lastErr = err
		break
	}
	log.Printf("[share] enable failed conversation=%s err=%v", id, lastErr)
	httpx.Error(w, 500, "开启分享失败")
}

func releaseShareAttachments(ctx context.Context, tx pgx.Tx, raw []byte) ([]attachmentFile, error) {
	ids := snapshotAttachmentIDs(raw)
	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE attachments SET ref_count=GREATEST(ref_count-1,0) WHERE id=ANY($1)`, ids); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `DELETE FROM attachments a
		WHERE a.id=ANY($1) AND a.ref_count<=0
		  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.id=a.message_id)
		RETURNING a.id, a.file_path`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []attachmentFile
	for rows.Next() {
		var file attachmentFile
		if err := rows.Scan(&file.ID, &file.FilePath); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

func (a *App) disableConversationShare(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	ctx := r.Context()
	tx, err := a.Pool.Begin(ctx)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	defer tx.Rollback(ctx)
	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM conversations WHERE id=$1 AND user_id=$2 FOR UPDATE`, id, user.UserID).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, 404, "会话不存在")
			return
		}
		httpx.Error(w, 500, "服务器错误")
		return
	}
	var shareID string
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT id, snapshot FROM conversation_shares WHERE conversation_id=$1 AND owner_user_id=$2 FOR UPDATE`, id, user.UserID).Scan(&shareID, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := tx.Exec(ctx, shareLegacyCleanupSQL, id, user.UserID); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.Error(w, 500, "服务器错误")
			return
		}
		httpx.WriteJSON(w, 200, conversationShareState{Shared: false})
		return
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if _, err := tx.Exec(ctx, `DELETE FROM conversation_shares WHERE id=$1`, shareID); err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	files, err := releaseShareAttachments(ctx, tx, raw)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if _, err := tx.Exec(ctx, shareLegacyCleanupSQL, id, user.UserID); err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	for _, file := range files {
		_ = storage.Remove(ctx, file.FilePath)
	}
	httpx.WriteJSON(w, 200, conversationShareState{Shared: false})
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
	var title, sharedAt string
	var raw []byte
	err := a.Pool.QueryRow(r.Context(), `SELECT title, snapshot, shared_at FROM conversation_shares WHERE token=$1`, token).
		Scan(&title, &raw, &sharedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "分享链接不存在或已关闭")
		return
	}
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	var snap shareSnapshot
	_ = json.Unmarshal(raw, &snap)
	if snap.Title == "" {
		snap.Title = title
	}
	messages := snap.Messages
	if messages == nil {
		messages = []sharedMessageDTO{}
	}
	out := sharedConversationDTO{Title: snap.Title, CreatedAt: snap.CreatedAt, UpdatedAt: snap.UpdatedAt, SharedAt: sharedAt, Messages: messages}
	// 节流更新最后访问时间，避免每次图片/附件请求都写数据库。
	now := shareTimeNow()
	throttleBefore := time.Now().UTC().Add(-shareAccessThrottle).Format(shareTimeLayout)
	_, _ = a.Pool.Exec(r.Context(), `UPDATE conversation_shares SET last_accessed_at=$1, access_count=access_count+1
		WHERE token=$2 AND (last_accessed_at IS NULL OR last_accessed_at < $3)`, now, token, throttleBefore)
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
	var raw []byte
	err := a.Pool.QueryRow(r.Context(), `SELECT snapshot FROM conversation_shares WHERE token=$1`, token).Scan(&raw)
	if err != nil || !shareSnapshotHasAttachment(raw, attachmentID) {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	var path, mimeType string
	var name *string
	err = a.Pool.QueryRow(r.Context(), `SELECT file_path, mime_type, original_name FROM attachments WHERE id=$1`, attachmentID).Scan(&path, &mimeType, &name)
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

// gcOneShare 回收单个满足条件的分享快照并释放附件引用。
func gcOneShare(ctx context.Context, pool *pgxpool.Pool, id, cutoff string) (bool, []attachmentFile, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, nil, err
	}
	defer tx.Rollback(ctx)
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT snapshot FROM conversation_shares
		WHERE id=$1 AND source_deleted_at IS NOT NULL
		  AND GREATEST(COALESCE(last_accessed_at, shared_at), shared_at, source_deleted_at) < $2
		FOR UPDATE`, id, cutoff).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM conversation_shares WHERE id=$1`, id); err != nil {
		return false, nil, err
	}
	files, err := releaseShareAttachments(ctx, tx, raw)
	if err != nil {
		return false, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, nil, err
	}
	return true, files, nil
}

// RunShareGC 回收“原会话已删除且超过一个月无人访问”的分享快照；两台节点通过 advisory lock 互斥。
func RunShareGC(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	if pool == nil {
		return 0, nil
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, shareGCLockKey).Scan(&locked); err != nil {
		return 0, err
	}
	if !locked {
		return 0, nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtext($1))`, shareGCLockKey)
	}()
	cutoff := shareGCDeadline()
	deleted := 0
	for {
		rows, err := conn.Query(ctx, `SELECT id FROM conversation_shares
			WHERE source_deleted_at IS NOT NULL
			  AND GREATEST(COALESCE(last_accessed_at, shared_at), shared_at, source_deleted_at) < $1
			ORDER BY id LIMIT `+itoa(shareGCMaxBatch), cutoff)
		if err != nil {
			return deleted, err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return deleted, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return deleted, err
		}
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			ok, files, err := gcOneShare(ctx, pool, id, cutoff)
			if err != nil {
				return deleted, err
			}
			if ok {
				deleted++
				for _, file := range files {
					_ = storage.Remove(ctx, file.FilePath)
				}
			}
		}
		if len(ids) < shareGCMaxBatch {
			break
		}
	}
	if deleted > 0 {
		log.Printf("[share-gc] deleted %d expired snapshots", deleted)
	}
	return deleted, nil
}

// StartShareGC 后台定时执行分享快照回收。
func StartShareGC(ctx context.Context, pool *pgxpool.Pool) {
	if pool == nil {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(shareGCStartupDelay):
		}
		for {
			runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			if _, err := RunShareGC(runCtx, pool); err != nil {
				log.Printf("[share-gc] failed: %v", err)
			}
			cancel()
			timer := time.NewTimer(shareGCPollInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}

// EnsureConversationShares 把旧版实时分享迁移为冻结快照，并清理旧的分享字段防止重复迁移。
func EnsureConversationShares(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return nil
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, shareMigrateLockKey).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtext($1))`, shareMigrateLockKey)
	}()
	type legacyShare struct {
		id, userID, token, sharedAt string
	}
	rows, err := conn.Query(ctx, `SELECT c.id, c.user_id, c.share_token, COALESCE(c.shared_at, c.created_at)
		FROM conversations c
		WHERE c.share_token IS NOT NULL AND c.share_token <> ''
		  AND NOT EXISTS (SELECT 1 FROM conversation_shares s WHERE s.conversation_id=c.id)`)
	if err != nil {
		return err
	}
	var legacy []legacyShare
	for rows.Next() {
		var item legacyShare
		if err := rows.Scan(&item.id, &item.userID, &item.token, &item.sharedAt); err != nil {
			rows.Close()
			return err
		}
		legacy = append(legacy, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range legacy {
		if !shareTokenRE.MatchString(item.token) {
			continue
		}
		if err := migrateOneShare(ctx, pool, item.id, item.userID, item.token, item.sharedAt); err != nil {
			log.Printf("[share-migrate] conversation=%s err=%v", item.id, err)
		}
	}
	return nil
}

func migrateOneShare(ctx context.Context, pool *pgxpool.Pool, conversationID, userID, token, sharedAt string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var title, createdAt, updatedAt string
	err = tx.QueryRow(ctx, `SELECT title, created_at, updated_at FROM conversations WHERE id=$1 AND user_id=$2 FOR UPDATE`, conversationID, userID).
		Scan(&title, &createdAt, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM conversation_shares WHERE conversation_id=$1 OR token=$2 LIMIT 1`, conversationID, token).Scan(&exists); err == nil {
		// 已有快照或 token 被占用：只清理旧字段，避免重复迁移。
		_, err = tx.Exec(ctx, shareLegacyCleanupSQL, conversationID, userID)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	messages, attachmentIDs, err := snapshotConversation(ctx, tx, conversationID, userID, token)
	if err != nil {
		return err
	}
	snap := shareSnapshot{Title: title, CreatedAt: createdAt, UpdatedAt: updatedAt, Messages: messages}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_shares (id,token,conversation_id,owner_user_id,title,snapshot,shared_at)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7)`, idgen.NewID("shr"), token, conversationID, userID, title, string(raw), sharedAt); err != nil {
		return err
	}
	if len(attachmentIDs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE attachments SET ref_count=ref_count+1 WHERE id=ANY($1)`, attachmentIDs); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, shareLegacyCleanupSQL, conversationID, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
