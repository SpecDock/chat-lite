package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/infrastructure/authsec"
	"chatlite/internal/infrastructure/sandbox"
	"chatlite/internal/infrastructure/storage"
	"chatlite/internal/platform/paths"
)

type scratch struct {
	userID, conversationID string
	published              map[outputVersion]struct{}
	ctx                    context.Context
	cancel                 context.CancelFunc
}

func openScratch(ctx context.Context, in Input) (*scratch, error) {
	if runtime.GOOS != "linux" {
		return nil, errScratch("表格沙箱只在 Linux Docker 运行环境中可用")
	}
	if !paths.IsSafeWorkspaceID(in.ConversationID) {
		return nil, errScratch("会话无效")
	}
	// Quota admission and root-owned input provisioning precede every trusted
	// write, including restore and attachment staging. No app-side mkdir fallback.
	if err := sandbox.EnsureSession(ctx, in.ConversationID, false); err != nil {
		return nil, err
	}
	for _, bucket := range []string{"input", "output"} {
		info, err := sandbox.WorkspaceStat(ctx, in.ConversationID, bucket, false)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errScratch("工作区目录无效")
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	work := &scratch{ctx: ctx, cancel: cancel, userID: in.UserID, conversationID: in.ConversationID}
	work.restoreWorkspace()
	return work, nil
}

func (s *scratch) close() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

func (s *scratch) mountCurrent(ctx context.Context, pool *pgxpool.Pool, in Input) error {
	for _, id := range in.AttachmentIDs {
		var name, mimeType string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(original_name,''), mime_type FROM attachments WHERE id=$1 AND user_id=$2 AND conversation_id=$3`, id, in.UserID, in.ConversationID).Scan(&name, &mimeType); err != nil {
			return errScratch("附件不存在或不属于当前会话")
		}
		// PDFs keep their existing server-side parsing path; download_file still
		// rejects them, but automatic staging must not abort a mixed-file turn.
		if isPDFName(name, mimeType) {
			continue
		}
		if _, err := s.download(ctx, pool, in, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *scratch) download(ctx context.Context, pool *pgxpool.Pool, in Input, attachmentID string) (string, error) {
	attachmentID = strings.TrimSpace(attachmentID)
	var name, filePath, mimeType string
	err := pool.QueryRow(ctx, `SELECT original_name, file_path, mime_type FROM attachments WHERE id=$1 AND user_id=$2 AND conversation_id=$3`, attachmentID, in.UserID, in.ConversationID).Scan(&name, &filePath, &mimeType)
	if err != nil {
		return "", errScratch("附件不存在或不属于当前会话")
	}
	if isPDFName(name, mimeType) {
		return "", errScratch("PDF 由服务端解析，不能放进工作区")
	}
	safe := safeTableName(name)
	if safe == "" || safe == "." {
		safe = attachmentID
	}
	body, err := storage.Read(ctx, filePath)
	if err != nil {
		return "", err
	}
	if authsec.IsTextUploadName(name) {
		if _, ok := authsec.TextUploadMIME(name, mimeType); !ok || !authsec.ValidTextUpload(body) {
			return "", errScratch("文本/源码附件校验失败")
		}
	}
	if err = s.writeInputFile(ctx, safe, body); err != nil {
		return "", err
	}
	s.syncFile(context.Background(), "input/"+safe, body)
	return "input/" + safe, nil
}

func (s *scratch) stageInputFile(name string, body []byte) (string, error) {
	if s == nil {
		return "", errScratch("临时工作区不可用")
	}
	safe := safeTableName(name)
	if !strings.HasSuffix(strings.ToLower(safe), ".txt") {
		safe += ".txt"
	}
	if err := s.writeInputFile(s.ctx, safe, body); err != nil {
		return "", err
	}
	s.syncFile(context.Background(), "input/"+safe, body)
	return "input/" + safe, nil
}

func (s *scratch) write(pool *pgxpool.Pool, in Input, rel, content string) (string, error) {
	target, err := s.writable(rel)
	if err != nil {
		return "", err
	}
	if len(content) > 1<<20 {
		return "", errScratch("文件不能超过 1MB")
	}
	return s.saveToolWrite(pool, in, target, []byte(content), true, s.outputBeforeWrite(target), "已写入 ")
}

func (s *scratch) edit(pool *pgxpool.Pool, in Input, rel, oldText, newText string) (string, error) {
	target, err := s.writable(rel)
	if err != nil {
		return "", err
	}
	body, err := s.readRegular(target, 1<<20)
	if err != nil {
		return "", errScratch("文件不存在")
	}
	text := string(body)
	if oldText == "" || !strings.Contains(text, oldText) {
		return "", errScratch("未找到要替换的原文")
	}
	if strings.Count(text, oldText) != 1 {
		return "", errScratch("原文出现了多次，请给出更长的一段")
	}
	updated := strings.Replace(text, oldText, newText, 1)
	if len(updated) > 1<<20 {
		return "", errScratch("文件不能超过 1MB")
	}
	return s.saveToolWrite(pool, in, target, []byte(updated), false, outputBaseline{known: true, size: int64(len(body)), digest: outputDigest(body)}, "已修改 ")
}

func (s *scratch) saveToolWrite(pool *pgxpool.Pool, in Input, rel string, body []byte, parents bool, before outputBaseline, note string) (string, error) {
	if err := sandbox.WorkspaceWrite(s.ctx, s.conversationID, rel, body, false, parents); err != nil {
		return "", err
	}
	note += rel
	if outputPath(rel) {
		// Once the workspace write has succeeded, finalize publication even if
		// the stream is cancelled, with the same bound as bash publication.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 10*time.Second)
		defer cancel()
		name, err := s.publishOutput(ctx, pool, in, rel, body, before)
		if err != nil {
			note += "\n产物发布失败：" + err.Error()
		} else if name != "" {
			note += "\n已发布工作区产物：" + name
		}
		backupCtx, cancelBackup := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
		defer cancelBackup()
		s.syncFile(backupCtx, rel, body)
	}
	return note, nil
}

func fileCatalog(ctx context.Context, pool *pgxpool.Pool, in Input) string {
	rows, err := pool.Query(ctx, `SELECT id, COALESCE(original_name, id), file_path, COALESCE(pdf_status,'') FROM attachments WHERE user_id=$1 AND conversation_id=$2 ORDER BY created_at DESC LIMIT 40`, in.UserID, in.ConversationID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	type catalogRow struct{ id, name, path, pdfStatus string }
	var items []catalogRow
	for rows.Next() {
		var item catalogRow
		if err = rows.Scan(&item.id, &item.name, &item.path, &item.pdfStatus); err != nil {
			return ""
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return ""
	}
	// Read the existing input directory once (read-only lookup; never creates a
	// sandbox session) so the catalog can mark files already staged in input/.
	present := map[string]bool{}
	if entries, listErr := sandbox.WorkspaceList(ctx, in.ConversationID, "input"); listErr == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				present[entry.Name()] = true
			}
		}
	}
	var lines []string
	for _, item := range items {
		id, name, path, pdfStatus := item.id, item.name, item.path, item.pdfStatus
		bucket := "input"
		if strings.Contains(path, "/output/") {
			bucket = "output"
		}
		where := "需要 download_file"
		if strings.HasSuffix(strings.ToLower(name), ".pdf") {
			switch pdfStatus {
			case "indexed":
				where = "已解析，不要下载"
			case "too_short":
				where = "文本过少，未入库，不要下载"
			case "ocr_failed":
				where = "OCR 失败，不要下载"
			case "failed":
				where = "解析失败，不要下载"
			default:
				where = "尚未解析，不要下载"
			}
		} else if present[safeTableName(name)] {
			where = "已在 input/" + safeTableName(name)
		}
		lines = append(lines, fmt.Sprintf("- %s attachmentId=%s 清单位置=%s %s", name, id, bucket, where))
	}
	if len(lines) == 0 {
		return ""
	}
	return "本会话文件清单。已在 input/ 的文件不要再下载。\n" + strings.Join(lines, "\n")
}

func runDownload(ctx context.Context, pool *pgxpool.Pool, in Input, work *scratch, attachmentID string) (string, map[string]any, []Event) {
	if work == nil {
		return "临时工作区不可用。", nil, []Event{{Type: "think", Text: "工具调用失败：download_file"}}
	}
	virtual, err := work.download(ctx, pool, in, attachmentID)
	if err != nil {
		return "下载失败：" + err.Error(), nil, []Event{{Type: "think", Text: "工具调用失败：download_file"}}
	}
	return "已下载到 " + virtual + "。代码只能读取这个相对路径。", nil, []Event{{Type: "think", Text: "工具完成：download_file"}}
}

func runWrite(pool *pgxpool.Pool, in Input, work *scratch, path, content string) (string, map[string]any, []Event) {
	if work == nil {
		return "临时工作区不可用。", nil, []Event{{Type: "think", Text: "工具调用失败：write_file"}}
	}
	note, err := work.write(pool, in, path, content)
	if err != nil {
		return "写入失败：" + err.Error(), nil, []Event{{Type: "think", Text: "工具调用失败：write_file"}}
	}
	return note, nil, []Event{{Type: "think", Text: "工具完成：write_file"}}
}

func runEdit(pool *pgxpool.Pool, in Input, work *scratch, path, oldText, newText string) (string, map[string]any, []Event) {
	if work == nil {
		return "临时工作区不可用。", nil, []Event{{Type: "think", Text: "工具调用失败：edit_file"}}
	}
	note, err := work.edit(pool, in, path, oldText, newText)
	if err != nil {
		return "修改失败：" + err.Error(), nil, []Event{{Type: "think", Text: "工具调用失败：edit_file"}}
	}
	return note, nil, []Event{{Type: "think", Text: "工具完成：edit_file"}}
}

func (s *scratch) writable(rel string) (string, error) {
	rel = cleanRel(rel)
	if rel == "" || strings.HasPrefix(rel, "input/") || rel == "input" {
		return "", errScratch("不能修改 input 里的原文件")
	}
	if err := s.noSymlinks(s.ctx, rel); err != nil {
		return "", err
	}
	return rel, nil
}

func cleanRel(rel string) string {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	if rel == "" || strings.ContainsRune(rel, 0) {
		return ""
	}
	// Reject parent traversal before Clean can erase it. Dots inside ordinary
	// filenames are valid; only the complete parent component is forbidden.
	for _, component := range strings.Split(rel, "/") {
		if component == ".." {
			return ""
		}
	}
	rel = path.Clean(rel)
	if path.IsAbs(rel) {
		if !strings.HasPrefix(rel, "/work/") {
			return ""
		}
		rel = strings.TrimPrefix(rel, "/work/")
	}
	if rel == "." || rel == "" {
		return ""
	}
	return rel
}

type scratchError string

func (e scratchError) Error() string { return string(e) }

func errScratch(message string) error { return scratchError(message) }

func containerStateLine(ctx context.Context, conversationID string) string {
	now := time.Now().Format(time.RFC3339)
	state, err := sandbox.SessionStatus(ctx, conversationID)
	if err != nil || !state.Alive || state.ExpiresAt == "" {
		return "现在的容器状态为没有容器。当前时间 " + now + "。"
	}
	return "现在的容器状态为有容器。当前时间 " + now + "。预计销毁时间 " + state.ExpiresAt + "。"
}

func isWorkspaceData(rel string) bool {
	rel = cleanRel(rel)
	return strings.HasPrefix(rel, "input/") || strings.HasPrefix(rel, "output/")
}

func (s *scratch) syncFile(ctx context.Context, rel string, body []byte) {
	rel = cleanRel(rel)
	if !isWorkspaceData(rel) {
		return
	}
	if s == nil || s.userID == "" || len(body) == 0 || len(body) > 20<<20 || strings.Contains(rel, "/") == false {
		return
	}
	bucket := "input"
	name := strings.TrimPrefix(rel, "input/")
	if strings.HasPrefix(rel, "output/") {
		bucket = "output"
		name = strings.TrimPrefix(rel, "output/")
	}
	if name == "" || strings.Contains(name, "/") {
		return
	}
	stored := storage.ObjectPath(s.userID, s.conversationID, "ws-"+bucket, name)
	_ = storage.Put(ctx, stored, body, "application/octet-stream")
}

func (s *scratch) syncBucket(bucket string) {
	if s == nil || (bucket != "input" && bucket != "output") {
		return
	}
	// runBash only calls this after confirmed cleanup, including after the
	// original request was cancelled. Bound the backup's additional broker I/O.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	entries, err := sandbox.WorkspaceList(ctx, s.conversationID, bucket)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 20<<20 {
			continue
		}
		rel := cleanRel(bucket + "/" + entry.Name())
		if rel == "" || path.Dir(rel) != bucket {
			continue
		}
		body, err := s.readRegularContext(ctx, rel, 20<<20)
		if err != nil {
			continue
		}
		s.syncFile(ctx, rel, body)
	}
}

func (s *scratch) restoreWorkspace() {
	if s == nil || s.userID == "" {
		return
	}
	for _, bucket := range []string{"input", "output"} {
		prefix := "u/" + s.userID + "/c/" + s.conversationID + "/ws-" + bucket + "/"
		keys, err := storage.ListKeys(context.Background(), prefix)
		if err != nil {
			continue
		}
		for _, key := range keys {
			name := strings.TrimPrefix(key, prefix)
			if name == "" || strings.Contains(name, "/") {
				continue
			}
			target := cleanRel(bucket + "/" + name)
			if target == "" || path.Dir(target) != bucket {
				continue
			}
			if _, err := sandbox.WorkspaceStat(s.ctx, s.conversationID, target, false); !errors.Is(err, os.ErrNotExist) {
				continue
			}
			body, err := storage.Read(context.Background(), storage.Prefix+key)
			if err == nil {
				if bucket == "input" {
					_ = s.writeInputFile(s.ctx, name, body)
				} else {
					if rel, err := s.writable(target); err == nil {
						_ = sandbox.WorkspaceWrite(s.ctx, s.conversationID, rel, body, false, false)
					}
				}
			}
		}
	}
}

func runRead(ctx context.Context, work *scratch, path string) (string, map[string]any, []Event) {
	if work == nil {
		return "临时工作区不可用。", nil, []Event{{Type: "think", Text: "工具调用失败：read_file"}}
	}
	text, err := work.read(ctx, path)
	if err != nil {
		return "读取失败：" + err.Error(), nil, []Event{{Type: "think", Text: "工具调用失败：read_file"}}
	}
	return text, nil, []Event{{Type: "think", Text: "工具完成：read_file"}}
}

func (s *scratch) read(ctx context.Context, path string) (string, error) {
	raw := strings.TrimSpace(path)
	if raw == "" {
		return "", errScratch("路径无效")
	}
	if strings.HasPrefix(raw, "/") {
		return s.readAbsolute(ctx, raw)
	}
	rel := cleanRel(raw)
	if rel == "" {
		return "", errScratch("路径无效")
	}
	body, err := s.readRegularContext(ctx, rel, (1<<20)+1)
	if err != nil {
		return "", errScratch("文件不存在")
	}
	return textBody(body)
}

// Preserve the tool's write-side symlink error. The broker independently
// enforces this policy and bounds all file access to the session root.
func (s *scratch) noSymlinks(ctx context.Context, rel string) error {
	rel = cleanRel(rel)
	if rel == "" {
		return errScratch("路径无效")
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		info, err := sandbox.WorkspaceStat(ctx, s.conversationID, strings.Join(parts[:i+1], "/"), false)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errScratch("不能写入符号链接")
		}
	}
	return nil
}

// Only attachment staging/restoration may write input/. The generated name is
// validated after normalization and must remain one direct child of input/.
func (s *scratch) writeInputFile(ctx context.Context, name string, body []byte) error {
	rel := cleanRel("input/" + name)
	if rel == "" || path.Dir(rel) != "input" {
		return errScratch("input 文件名无效")
	}
	if err := s.noSymlinks(ctx, rel); err != nil {
		return err
	}
	return sandbox.WorkspaceWrite(ctx, s.conversationID, rel, body, true, false)
}

func (s *scratch) readRegular(rel string, limit int64) ([]byte, error) {
	return s.readRegularContext(s.ctx, rel, limit)
}

func (s *scratch) readRegularContext(ctx context.Context, rel string, limit int64) ([]byte, error) {
	rel = cleanRel(rel)
	if rel == "" {
		return nil, errScratch("路径无效")
	}
	return sandbox.WorkspaceRead(ctx, s.conversationID, rel, limit)
}

func (s *scratch) readAbsolute(ctx context.Context, path string) (string, error) {
	if rel := cleanRel(path); rel != "" {
		body, err := s.readRegularContext(ctx, rel, (1<<20)+1)
		if err != nil {
			return "", err
		}
		return textBody(body)
	}
	if path == "/work" {
		return "", errScratch("路径无效")
	}
	state, err := sandbox.SessionStatus(ctx, s.conversationID)
	if err != nil {
		return "", err
	}
	if !state.Alive {
		return "", errScratch("容器已回收，不能读取容器内部文件")
	}
	body, err := sandbox.ReadSession(ctx, s.conversationID, path)
	if err != nil {
		return "", err
	}
	text, err := textBody(body)
	if err != nil {
		return "", err
	}
	_ = sandbox.TouchSession(ctx, s.conversationID)
	return text, nil
}

func textBody(body []byte) (string, error) {
	if len(body) == 0 {
		return "", nil
	}
	cut := body
	truncated := false
	if len(body) > 1<<20 {
		cut = body[:1<<20]
		truncated = true
	}
	if bytes.IndexByte(cut, 0) >= 0 || !utf8.Valid(cut) {
		return "", errScratch("只能读取文本文件")
	}
	text := string(cut)
	if truncated {
		text += "\n\n文件未读完，已截断到 1MB。"
	}
	return text, nil
}
