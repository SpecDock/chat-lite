package chat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/application/storagequota"
	"chatlite/internal/infrastructure/sandbox"
	"chatlite/internal/infrastructure/storage"
	"chatlite/internal/platform/idgen"
)

const maxOutputBytes = 20 << 20

type outputVersion struct {
	rel    string
	digest [sha256.Size]byte
}

type outputBaseline struct {
	known  bool
	size   int64
	digest [sha256.Size]byte
}

func outputPath(rel string) bool {
	return rel == cleanRel(rel) && path.Dir(rel) == "output"
}

func outputDigest(body []byte) [sha256.Size]byte { return sha256.Sum256(body) }

func (s *scratch) inspectOutput(ctx context.Context, rel string, info sandbox.WorkspaceEntry) outputBaseline {
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxOutputBytes {
		// A non-publishable prior file cannot have the same content as an
		// eligible result (including when a large file is truncated).
		return outputBaseline{known: true, size: -1}
	}
	body, err := s.readRegularContext(ctx, rel, maxOutputBytes)
	if err != nil || int64(len(body)) != info.Size() {
		return outputBaseline{}
	}
	return outputBaseline{known: true, size: info.Size(), digest: outputDigest(body)}
}

func (s *scratch) captureOutputBaseline(ctx context.Context) (map[string]outputBaseline, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	entries, err := sandbox.WorkspaceList(ctx, s.conversationID, "output")
	if err != nil {
		return nil, err
	}
	baseline := make(map[string]outputBaseline, len(entries))
	for _, entry := range entries {
		rel := "output/" + entry.Name()
		if outputPath(rel) {
			baseline[rel] = s.inspectOutput(ctx, rel, entry)
		}
	}
	return baseline, nil
}

func (s *scratch) outputBeforeWrite(rel string) outputBaseline {
	if !outputPath(rel) {
		return outputBaseline{}
	}
	info, err := sandbox.WorkspaceStat(s.ctx, s.conversationID, rel, false)
	if errors.Is(err, os.ErrNotExist) {
		return outputBaseline{known: true, size: -1}
	}
	if err != nil {
		return outputBaseline{}
	}
	return s.inspectOutput(s.ctx, rel, info)
}

func publishBashOutputs(ctx context.Context, pool *pgxpool.Pool, in Input, work *scratch, baseline map[string]outputBaseline) string {
	entries, err := sandbox.WorkspaceList(ctx, work.conversationID, "output")
	if err != nil {
		return "产物发布失败：" + err.Error()
	}
	var saved, failed []string
	for _, entry := range entries {
		rel := "output/" + entry.Name()
		if !outputPath(rel) || !entry.Mode().IsRegular() || entry.Size() <= 0 || entry.Size() > maxOutputBytes {
			continue
		}
		before, existed := baseline[rel]
		if !existed {
			before = outputBaseline{known: true, size: -1}
		}
		if !before.known {
			failed = append(failed, entry.Name()+"：无法确认原有内容")
			continue
		}
		body, err := work.readRegularContext(ctx, rel, maxOutputBytes)
		if err != nil || int64(len(body)) != entry.Size() {
			failed = append(failed, entry.Name()+"：无法读取产物")
			continue
		}
		name, err := work.publishOutput(ctx, pool, in, rel, body, before)
		if err != nil {
			failed = append(failed, entry.Name()+"："+err.Error())
		} else if name != "" {
			saved = append(saved, name)
		}
	}
	var notes []string
	if len(saved) > 0 {
		notes = append(notes, "已发布工作区产物："+strings.Join(saved, "、"))
	}
	if len(failed) > 0 {
		notes = append(notes, "产物发布失败："+strings.Join(failed, "；"))
	}
	return strings.Join(notes, "\n")
}

func (s *scratch) publishOutput(ctx context.Context, pool *pgxpool.Pool, in Input, rel string, body []byte, before outputBaseline) (string, error) {
	if !outputPath(rel) || len(body) == 0 || len(body) > maxOutputBytes {
		return "", nil
	}
	if !before.known {
		return "", errScratch("无法确认原有内容")
	}
	version := outputVersion{rel: rel, digest: outputDigest(body)}
	if before.size == int64(len(body)) && before.digest == version.digest {
		return "", nil
	}
	if _, ok := s.published[version]; ok {
		return "", nil
	}
	if in.AssistantMessageID == "" {
		return "", errScratch("缺少本轮助手消息")
	}
	if err := storagequota.Ensure(ctx, pool, in.UserID, int64(len(body))); err != nil {
		if errors.Is(err, storagequota.ErrFull) {
			return "", errScratch("储存已满，文件未保存")
		}
		return "", err
	}
	name := safeTableName(path.Base(rel))
	id := idgen.NewID("att")
	stored := storage.ObjectPath(in.UserID, in.ConversationID, "output", id+path.Ext(name))
	mime := mimeForOutput(name)
	if err := storage.Put(ctx, stored, body, mime); err != nil {
		return "", err
	}
	tag, err := pool.Exec(ctx, `INSERT INTO attachments (id,user_id,conversation_id,message_id,original_name,file_path,public_path,mime_type,size,created_at)
		SELECT $1,user_id,conversation_id,id,$5,$6,$7,$8,$9,$10 FROM messages
		WHERE id=$2 AND user_id=$3 AND conversation_id=$4 AND role='assistant'`,
		id, in.AssistantMessageID, in.UserID, in.ConversationID, name, stored, "/api/files/"+id, mime, len(body), idgen.NowISO())
	if err == nil && tag.RowsAffected() != 1 {
		err = errScratch("本轮助手消息不存在")
	}
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		// If the DB reply was lost, do not remove an object that a committed
		// attachment still points to.
		var exists bool
		if checkErr := pool.QueryRow(cleanupCtx, `SELECT EXISTS(SELECT 1 FROM attachments WHERE id=$1)`, id).Scan(&exists); checkErr == nil && !exists {
			_ = storage.Remove(cleanupCtx, stored)
		}
		return "", fmt.Errorf("保存产物附件：%w", err)
	}
	if s.published == nil {
		s.published = make(map[outputVersion]struct{})
	}
	s.published[version] = struct{}{}
	return name, nil
}
