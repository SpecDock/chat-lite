package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"chatlite/config"
	"chatlite/internal/application/storagequota"
	"chatlite/internal/application/uploads"
	"chatlite/internal/infrastructure/authsec"
	"chatlite/internal/infrastructure/storage"
	"chatlite/internal/platform/httpx"
	"chatlite/internal/platform/idgen"
	"chatlite/internal/platform/paths"
)

func (a *App) registerUploads(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/upload", a.withAuth(a.upload))
}

func (a *App) registerFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/files/{attachmentId}", a.withAuth(a.file))
}

func (a *App) registerWorkspace(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/conversations/{id}/workspace", a.withAuth(a.workspace))
	mux.HandleFunc("GET /api/conversations/{id}/workspace/files/{bucket}/{name}", a.withAuth(a.workspaceFile))
}

func (a *App) registerUsage(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/usage", a.withAuth(a.usage))
	mux.HandleFunc("GET /api/cloud-files", a.withAuth(a.cloudFiles))
}

func (a *App) registerImages(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/images/generate", a.withAuth(a.generateImage))
}

func (a *App) upload(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	file, fields, err := readUpload(r, user.UserID)
	if err != nil {
		httpx.Error(w, statusOfUpload(err), err.Error())
		return
	}
	defer file.cleanup()
	conversationID := fields["conversationId"]
	if !requireConversationRoute(w, r, conversationID) {
		return
	}
	if file.image != nil {
		if conversationID != "" {
			exists, err := uploads.UserConversationExists(r.Context(), a.Pool, conversationID, user.UserID)
			if err != nil {
				httpx.Error(w, 500, "服务器错误")
				return
			}
			if !exists {
				httpx.Error(w, 404, "会话不存在")
				return
			}
		}
		att, err := uploads.SaveImageBuffer(r.Context(), a.Pool, user.UserID, *file.image, conversationID, authsec.MaxUploadBytes(), authsec.MaxUploadLabel(), "input")
		if err != nil {
			httpx.Error(w, 400, err.Error())
			return
		}
		httpx.WriteJSON(w, 200, map[string]any{"attachment": att})
		return
	}
	if file.pdf != nil {
		att, err := a.savePDF(r, user.UserID, conversationID, *file.pdf)
		if file.pdf.temp != "" {
			_ = os.Remove(file.pdf.temp)
		}
		if err != nil {
			httpx.Error(w, statusOfUpload(err), err.Error())
			return
		}
		httpx.WriteJSON(w, 200, map[string]any{"attachment": att})
		return
	}
	if file.table != nil {
		att, err := a.saveTable(r, user.UserID, conversationID, *file.table)
		if file.table.temp != "" {
			_ = os.Remove(file.table.temp)
		}
		if err != nil {
			httpx.Error(w, statusOfUpload(err), err.Error())
			return
		}
		httpx.WriteJSON(w, 200, map[string]any{"attachment": att})
		return
	}
	if file.text != nil {
		att, err := a.saveTable(r, user.UserID, conversationID, *file.text)
		if err != nil {
			httpx.Error(w, statusOfUpload(err), err.Error())
			return
		}
		httpx.WriteJSON(w, 200, map[string]any{"attachment": att})
		return
	}
	httpx.Error(w, 400, "请上传图片、CSV/XLSX、PDF 或支持的文本/源码文件")
}

type parsedUpload struct {
	image *uploads.FileBytes
	table *tableUpload
	pdf   *tableUpload
	text  *tableUpload
}

func (file parsedUpload) cleanup() {
	for _, part := range []*tableUpload{file.pdf, file.table, file.text} {
		if part != nil && part.temp != "" {
			_ = os.Remove(part.temp)
		}
	}
}

type tableUpload struct {
	temp, name, mime string
	size             int64
}

func readUpload(r *http.Request, userID string) (parsedUpload, map[string]string, error) {
	ct := r.Header.Get("Content-Type")
	if !strings.Contains(ct, "multipart/form-data") {
		return parsedUpload{}, nil, &uploads.StatusError{400, "请使用 multipart/form-data 上传"}
	}
	_, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return parsedUpload{}, nil, &uploads.StatusError{400, "请使用 multipart/form-data 上传"}
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	fields := map[string]string{}
	var parsed parsedUpload
	complete := false
	defer func() {
		if !complete {
			parsed.cleanup()
		}
	}()
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return parsedUpload{}, fields, &uploads.StatusError{400, "上传失败"}
		}
		if part.FileName() == "" {
			buf, _ := io.ReadAll(io.LimitReader(part, 1<<20))
			if _, exists := fields[part.FormName()]; exists && part.FormName() == "conversationId" {
				return parsedUpload{}, fields, &uploads.StatusError{400, "请勿重复提供会话 ID"}
			}
			fields[part.FormName()] = string(buf)
			continue
		}
		if part.FormName() != "file" {
			_, _ = io.Copy(io.Discard, part)
			continue
		}
		if parsed.image != nil || parsed.pdf != nil || parsed.table != nil || parsed.text != nil {
			return parsedUpload{}, fields, &uploads.StatusError{400, "每次只能上传一个文件"}
		}
		name := safeName(part.FileName())
		mimeType := strings.ToLower(part.Header.Get("Content-Type"))
		if mimeType != "" {
			parsedMIME, _, err := mime.ParseMediaType(mimeType)
			if err != nil {
				return parsedUpload{}, fields, &uploads.StatusError{400, "文件 MIME 类型无效"}
			}
			mimeType = parsedMIME
		}
		if authsec.AllowedImage(mimeType) && !authsec.IsTextUploadName(name) {
			buf, err := io.ReadAll(io.LimitReader(part, authsec.MaxUploadBytes()+1))
			if err != nil {
				return parsedUpload{}, fields, &uploads.StatusError{400, "上传失败"}
			}
			if int64(len(buf)) > authsec.MaxUploadBytes() {
				return parsedUpload{}, fields, &uploads.StatusError{400, "图片不能超过 " + authsec.MaxUploadLabel()}
			}
			if http.DetectContentType(buf) != mimeType {
				return parsedUpload{}, fields, &uploads.StatusError{400, "图片内容与 MIME 类型不符"}
			}
			parsed.image = &uploads.FileBytes{Buffer: buf, Filename: name, MimeType: mimeType}
			continue
		}
		if authsec.AllowedPDF(name, mimeType) {
			temp, n, err := writeLimitedTemp(userID, part, authsec.PDFUploadMaxBytes)
			if err != nil {
				return parsedUpload{}, fields, err
			}
			if n > authsec.PDFUploadMaxBytes {
				return parsedUpload{}, fields, &uploads.StatusError{413, "PDF 不能超过 32MB"}
			}
			parsed.pdf = &tableUpload{temp: temp, name: name, mime: "application/pdf", size: n}
			continue
		}
		if textMIME, ok := authsec.TextUploadMIME(name, mimeType); ok {
			buf, err := io.ReadAll(io.LimitReader(part, authsec.TextUploadMaxBytes+1))
			if err != nil {
				return parsedUpload{}, fields, &uploads.StatusError{400, "上传失败"}
			}
			if int64(len(buf)) > authsec.TextUploadMaxBytes {
				return parsedUpload{}, fields, &uploads.StatusError{413, "文本/源码文件不能超过 5MiB"}
			}
			if !authsec.ValidTextUpload(buf) {
				return parsedUpload{}, fields, &uploads.StatusError{400, "文本/源码文件必须为有效 UTF-8 且不能包含 NUL"}
			}
			temp, n, err := writeLimitedTemp(userID, bytes.NewReader(buf), authsec.TextUploadMaxBytes)
			if err != nil {
				return parsedUpload{}, fields, err
			}
			parsed.text = &tableUpload{temp: temp, name: name, mime: textMIME, size: n}
			continue
		}
		if !isTableName(name, mimeType) {
			_, _ = io.Copy(io.Discard, part)
			return parsedUpload{}, fields, &uploads.StatusError{400, "仅支持 jpeg/png/webp、CSV/XLSX、PDF 及白名单文本/源码文件，且扩展名须匹配 MIME"}
		}
		dir := filepath.Join(paths.UploadDir(), userID)
		_ = os.MkdirAll(dir, 0o755)
		temp := filepath.Join(dir, "."+idgen.NewID("upload")+".part")
		out, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return parsedUpload{}, fields, err
		}
		n, err := io.Copy(out, io.LimitReader(part, authsec.TableUploadMaxBytes+1))
		out.Close()
		if err != nil || n > authsec.TableUploadMaxBytes {
			_ = os.Remove(temp)
			return parsedUpload{}, fields, &uploads.StatusError{413, "表格文件不能超过 100MB"}
		}
		parsed.table = &tableUpload{temp: temp, name: name, mime: mimeType, size: n}
	}
	complete = true
	return parsed, fields, nil
}

func writeLimitedTemp(userID string, part io.Reader, limit int64) (string, int64, error) {
	dir := filepath.Join(paths.UploadDir(), userID)
	_ = os.MkdirAll(dir, 0o755)
	temp := filepath.Join(dir, "."+idgen.NewID("upload")+".part")
	out, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(out, io.LimitReader(part, limit+1))
	out.Close()
	if err != nil || n > limit {
		_ = os.Remove(temp)
		if err == nil {
			return "", n, nil
		}
		return "", 0, err
	}
	return temp, n, nil
}

func (a *App) savePDF(r *http.Request, userID, conversationID string, file tableUpload) (uploads.Attachment, error) {
	exists, err := uploads.UserConversationExists(r.Context(), a.Pool, conversationID, userID)
	if err != nil {
		return uploads.Attachment{}, err
	}
	if conversationID == "" || !exists {
		return uploads.Attachment{}, &uploads.StatusError{404, "会话不存在"}
	}
	info, err := os.Stat(file.temp)
	if err != nil || info.Size() != file.size || file.size < 1 || file.size > authsec.PDFUploadMaxBytes {
		return uploads.Attachment{}, &uploads.StatusError{400, "上传文件校验失败"}
	}
	id := idgen.NewID("att")
	data, err := os.ReadFile(file.temp)
	if err != nil {
		return uploads.Attachment{}, err
	}
	dest := storage.ObjectPath(userID, conversationID, "input", id+".pdf")
	if err = storagequota.Ensure(r.Context(), a.Pool, userID, file.size); err != nil {
		if errors.Is(err, storagequota.ErrFull) {
			return uploads.Attachment{}, &uploads.StatusError{413, "储存已满"}
		}
		return uploads.Attachment{}, err
	}
	if err = storage.Put(r.Context(), dest, data, "application/pdf"); err != nil {
		return uploads.Attachment{}, err
	}
	_ = os.Remove(file.temp)
	file.temp = ""
	created := idgen.NowISO()
	_, err = a.Pool.Exec(r.Context(), `INSERT INTO attachments (id,user_id,conversation_id,original_name,file_path,public_path,mime_type,size,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, userID, conversationID, file.name, dest, "/api/files/"+id, "application/pdf", file.size, created)
	if err != nil {
		_ = storage.Remove(r.Context(), dest)
		return uploads.Attachment{}, err
	}
	return uploads.Attachment{ID: id, OriginalName: file.name, PublicPath: "/api/files/" + id, MimeType: "application/pdf", Size: file.size, CreatedAt: created}, nil
}

func isTableName(name, mimeType string) bool {
	lower := strings.ToLower(name)
	return (strings.HasSuffix(lower, ".csv") || strings.HasSuffix(lower, ".xlsx")) && authsec.AllowedTable(mimeType)
}

func safeName(value string) string {
	value = filepath.Base(strings.ReplaceAll(value, "\\", "/"))
	value = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == 0 || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, value))
	if len([]rune(value)) > 180 {
		value = string([]rune(value)[:180])
	}
	if value == "" {
		return "upload"
	}
	return value
}

func (a *App) saveTable(r *http.Request, userID, conversationID string, file tableUpload) (uploads.Attachment, error) {
	exists, err := uploads.UserConversationExists(r.Context(), a.Pool, conversationID, userID)
	if err != nil {
		return uploads.Attachment{}, err
	}
	if conversationID == "" || !exists {
		return uploads.Attachment{}, &uploads.StatusError{404, "会话不存在"}
	}
	textMIME, isText := authsec.TextUploadMIME(file.name, file.mime)
	if !isTableName(file.name, file.mime) && !isText {
		return uploads.Attachment{}, &uploads.StatusError{400, "不支持的附件类型"}
	}
	limit := authsec.TableUploadMaxBytes
	if isText {
		limit = authsec.TextUploadMaxBytes
		file.mime = textMIME
	}
	info, err := os.Stat(file.temp)
	if err != nil || info.Size() != file.size || file.size > limit || (!isText && file.size < 1) {
		return uploads.Attachment{}, &uploads.StatusError{400, "上传文件校验失败"}
	}
	id := idgen.NewID("att")
	ext := strings.ToLower(filepath.Ext(file.name))
	data, err := os.ReadFile(file.temp)
	if err != nil {
		return uploads.Attachment{}, err
	}
	if isText && !authsec.ValidTextUpload(data) {
		return uploads.Attachment{}, &uploads.StatusError{400, "文本/源码文件必须为有效 UTF-8 且不能包含 NUL"}
	}
	dest := storage.ObjectPath(userID, conversationID, "input", id+ext)
	if err = storagequota.Ensure(r.Context(), a.Pool, userID, file.size); err != nil {
		if errors.Is(err, storagequota.ErrFull) {
			return uploads.Attachment{}, &uploads.StatusError{413, "储存已满"}
		}
		return uploads.Attachment{}, err
	}
	if err = storage.Put(r.Context(), dest, data, file.mime); err != nil {
		return uploads.Attachment{}, err
	}
	_ = os.Remove(file.temp)
	file.temp = ""
	created := idgen.NowISO()
	_, err = a.Pool.Exec(r.Context(), `INSERT INTO attachments (id,user_id,conversation_id,original_name,file_path,public_path,mime_type,size,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, userID, conversationID, file.name, dest, "/api/files/"+id, file.mime, file.size, created)
	if err != nil {
		_ = storage.Remove(r.Context(), dest)
		return uploads.Attachment{}, err
	}
	return uploads.Attachment{ID: id, OriginalName: file.name, PublicPath: "/api/files/" + id, MimeType: file.mime, Size: file.size, CreatedAt: created}, nil
}

func statusOfUpload(err error) int {
	if se, ok := err.(*uploads.StatusError); ok {
		return se.Status
	}
	return 400
}

func (a *App) file(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	var path, mimeType string
	var name *string
	err := a.Pool.QueryRow(r.Context(), `SELECT file_path, mime_type, original_name FROM attachments WHERE id=$1 AND user_id=$2`, r.PathValue("attachmentId"), user.UserID).Scan(&path, &mimeType, &name)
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

func (a *App) cloudFiles(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	used, err := storagequota.Used(r.Context(), a.Pool, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	type item struct {
		id, name, mime, created, kind, url string
		size                               int64
		preview                            bool
	}
	var items []item
	rows, err := a.Pool.Query(r.Context(), `SELECT id, COALESCE(original_name, id), mime_type, size, created_at, file_path FROM attachments WHERE user_id=$1 AND conversation_id IS NOT NULL ORDER BY created_at DESC`, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	for rows.Next() {
		var it item
		var path string
		if err = rows.Scan(&it.id, &it.name, &it.mime, &it.size, &it.created, &path); err != nil {
			rows.Close()
			httpx.Error(w, 500, "服务器错误")
			return
		}
		it.kind = "input"
		if strings.Contains(path, "/output/") {
			it.kind = "output"
		}
		it.url = "/api/files/" + it.id
		it.preview = strings.HasPrefix(it.mime, "image/")
		items = append(items, it)
	}
	rows.Close()
	studioRows, err := a.Pool.Query(r.Context(), `SELECT id, mime_type, COALESCE(file_size,0), created_at FROM studio_images WHERE user_id=$1 AND status='succeeded' AND file_path IS NOT NULL ORDER BY created_at DESC`, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	for studioRows.Next() {
		var it item
		if err = studioRows.Scan(&it.id, &it.mime, &it.size, &it.created); err != nil {
			studioRows.Close()
			httpx.Error(w, 500, "服务器错误")
			return
		}
		it.name = "生成图片"
		it.kind = "studio"
		it.url = "/api/studio/images/" + it.id + "/file"
		it.preview = true
		items = append(items, it)
	}
	studioRows.Close()
	files := make([]map[string]any, 0, len(items))
	for _, it := range items {
		files = append(files, map[string]any{
			"id": it.id, "name": it.name, "mimeType": it.mime, "size": it.size, "createdAt": it.created,
			"kind": it.kind, "url": it.url, "downloadUrl": it.url + "?download=1", "preview": it.preview,
		})
	}
	httpx.WriteJSON(w, 200, map[string]any{"used": used, "limit": storagequota.Limit, "files": files})
}

func (a *App) workspace(w http.ResponseWriter, r *http.Request) {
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
	_ = paths.EnsureConversationWorkspace(id)
	rows, err := a.Pool.Query(r.Context(), `SELECT id, original_name, mime_type, size, created_at, file_path FROM attachments WHERE user_id=$1 AND conversation_id=$2`, user.UserID, id)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	type row struct {
		id, name, mime, created, path string
		size                          int64
	}
	byPath := map[string]row{}
	for rows.Next() {
		var item row
		var name *string
		if err := rows.Scan(&item.id, &name, &item.mime, &item.size, &item.created, &item.path); err == nil {
			if name != nil {
				item.name = *name
			}
			byPath[filepath.Clean(item.path)] = item
		}
	}
	rows.Close()
	result := map[string]any{"conversationId": id, "input": []any{}, "output": []any{}}
	for _, bucket := range []string{"input", "output"} {
		dir := paths.ConversationInputDir(id)
		if bucket == "output" {
			dir = paths.ConversationOutputDir(id)
		}
		entries, _ := os.ReadDir(dir)
		var files []map[string]any
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			att, ok := byPath[filepath.Clean(path)]
			if !ok {
				continue
			}
			url := "/api/files/" + urlQuery(att.id)
			item := map[string]any{"name": att.name, "mimeType": att.mime, "size": att.size, "createdAt": att.created, "bucket": bucket, "attachmentId": att.id, "url": url, "downloadUrl": url + "?download=1"}
			if att.name == "" {
				item["name"] = entry.Name()
			}
			if strings.HasPrefix(att.mime, "image/") {
				item["previewUrl"] = url
			}
			files = append(files, item)
		}
		seen := map[string]bool{}
		for _, item := range files {
			if id, ok := item["attachmentId"].(string); ok {
				seen[id] = true
			}
		}
		for _, att := range byPath {
			if seen[att.id] || !storage.IsConversationObject(att.path, id, bucket) {
				continue
			}
			url := "/api/files/" + urlQuery(att.id)
			item := map[string]any{"name": att.name, "mimeType": att.mime, "size": att.size, "createdAt": att.created, "bucket": bucket, "attachmentId": att.id, "url": url, "downloadUrl": url + "?download=1"}
			if att.name == "" {
				item["name"] = att.id
			}
			if strings.HasPrefix(att.mime, "image/") {
				item["previewUrl"] = url
			}
			files = append(files, item)
		}
		if files == nil {
			files = []map[string]any{}
		}
		result[bucket] = files
	}
	httpx.WriteJSON(w, 200, map[string]any{"workspace": result})
}

func (a *App) workspaceFile(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	id := r.PathValue("id")
	bucket := r.PathValue("bucket")
	name := r.PathValue("name")
	if !paths.IsSafeWorkspaceID(id) || (bucket != "input" && bucket != "output") || name == "" || filepath.Base(name) != name {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	exists, err := a.conversationExists(r.Context(), id, user.UserID)
	if err != nil || !exists {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	dir := paths.ConversationInputDir(id)
	if bucket == "output" {
		dir = paths.ConversationOutputDir(id)
	}
	path := filepath.Join(dir, name)
	if !paths.IsWithinDirectory(dir, path) {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	var mimeType string
	var original *string
	var size int64
	err = a.Pool.QueryRow(r.Context(), `SELECT mime_type, original_name, size FROM attachments WHERE user_id=$1 AND conversation_id=$2 AND file_path=$3`, user.UserID, id, path).Scan(&mimeType, &original, &size)
	if err != nil {
		httpx.Error(w, 404, "文件不存在")
		return
	}
	fileName := name
	if original != nil && *original != "" {
		fileName = *original
	}
	disposition := "inline"
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if authsec.IsTextUploadName(fileName) || isActiveContentName(fileName) || r.URL.Query().Get("download") == "1" {
		disposition = "attachment; filename*=UTF-8''" + urlQuery(fileName)
	}
	w.Header().Set("Content-Disposition", disposition)
	http.ServeFile(w, r, path)
	_ = mimeType
	_ = size
	_ = disposition
	_ = fileName
}

// isActiveContentName 标记浏览器会直接执行脚本的主动内容类型，
// 统一按附件下载返回，避免同源直接打开产物或上传的危险文件。
func isActiveContentName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".shtml", ".mhtml", ".svg":
		return true
	}
	return false
}

func (a *App) usage(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	var inputTotal, outputTotal, cachedTotal int64
	err := a.Pool.QueryRow(r.Context(), `SELECT COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(cached_tokens),0) FROM token_usage WHERE user_id=$1`, user.UserID).Scan(&inputTotal, &outputTotal, &cachedTotal)
	if err != nil {
		httpx.Error(w, 500, err.Error())
		return
	}
	rows, err := a.Pool.Query(r.Context(), `SELECT substring(created_at from 1 for 10) AS date,
		COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(cached_tokens),0),
		COALESCE(SUM(CASE WHEN cache_measured_prompt_tokens IS NOT NULL THEN prompt_tokens ELSE 0 END),0),
		COUNT(cache_measured_prompt_tokens)
		FROM token_usage WHERE user_id=$1 GROUP BY substring(created_at from 1 for 10) ORDER BY date DESC LIMIT 7`, user.UserID)
	if err != nil {
		httpx.Error(w, 500, err.Error())
		return
	}
	type day struct {
		Date        string   `json:"date"`
		Label       string   `json:"label"`
		InputValue  int64    `json:"inputValue"`
		OutputValue int64    `json:"outputValue"`
		CachedValue int64    `json:"cachedValue"`
		CacheRate   *float64 `json:"cacheRate"`
		Value       int64    `json:"value"`
	}
	var tokenDays []day
	for rows.Next() {
		var item day
		var measured int64
		var measuredCount int64
		if err := rows.Scan(&item.Date, &item.InputValue, &item.OutputValue, &item.CachedValue, &measured, &measuredCount); err != nil {
			continue
		}
		item.Label = labelDate(item.Date)
		item.Value = item.InputValue + item.OutputValue
		if measuredCount > 0 && measured > 0 {
			rate := float64(item.CachedValue) / float64(measured) * 100
			item.CacheRate = &rate
		}
		tokenDays = append(tokenDays, item)
	}
	rows.Close()
	for i, j := 0, len(tokenDays)-1; i < j; i, j = i+1, j-1 {
		tokenDays[i], tokenDays[j] = tokenDays[j], tokenDays[i]
	}
	if tokenDays == nil {
		tokenDays = []day{}
	}
	var imageTotal float64
	_ = a.Pool.QueryRow(r.Context(), `SELECT COALESCE(SUM(cost_units),0) FROM image_usage WHERE user_id=$1`, user.UserID).Scan(&imageTotal)
	irows, err := a.Pool.Query(r.Context(), `SELECT substring(created_at from 1 for 10), COALESCE(SUM(cost_units),0) FROM image_usage WHERE user_id=$1 GROUP BY 1 ORDER BY 1 DESC LIMIT 7`, user.UserID)
	if err != nil {
		httpx.Error(w, 500, err.Error())
		return
	}
	var imageDays []map[string]any
	for irows.Next() {
		var date string
		var value float64
		if err := irows.Scan(&date, &value); err == nil {
			imageDays = append(imageDays, map[string]any{"date": date, "label": labelDate(date), "value": value})
		}
	}
	irows.Close()
	for i, j := 0, len(imageDays)-1; i < j; i, j = i+1, j-1 {
		imageDays[i], imageDays[j] = imageDays[j], imageDays[i]
	}
	if imageDays == nil {
		imageDays = []map[string]any{}
	}
	httpx.WriteJSON(w, 200, map[string]any{
		"token": map[string]any{"inputTotal": inputTotal, "outputTotal": outputTotal, "cachedTotal": cachedTotal, "days": tokenDays, "total": inputTotal + outputTotal},
		"image": map[string]any{"total": imageTotal, "days": imageDays},
	})
}

func labelDate(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return itoa(int(t.Month())) + "月" + itoa(t.Day()) + "日"
}

func (a *App) generateImage(w http.ResponseWriter, r *http.Request) {
	user := authFrom(r)
	body := httpx.ReadJSON(r, 1<<20)
	prompt := strings.TrimSpace(httpx.AsString(body["prompt"]))
	conversationID := strings.TrimSpace(httpx.AsString(body["conversationId"]))
	if prompt == "" {
		httpx.Error(w, 400, "提示词不能为空")
		return
	}
	if conversationID == "" {
		httpx.Error(w, 400, "conversationId不能为空")
		return
	}
	exists, err := a.conversationExists(r.Context(), conversationID, user.UserID)
	if err != nil {
		httpx.Error(w, 500, "服务器错误")
		return
	}
	if !exists {
		httpx.Error(w, 404, "会话不存在")
		return
	}
	source := strings.TrimSpace(firstString(body["sourceAttachmentId"], body["attachmentId"]))
	genID := idgen.NewID("img")
	model := config.Current().TextImage.Model
	if source != "" {
		model = config.Current().ImageEdit.Model
	}
	_, _ = a.Pool.Exec(r.Context(), `INSERT INTO image_generations (id,user_id,prompt,model,status,created_at) VALUES ($1,$2,$3,$4,'running',$5)`, genID, user.UserID, prompt, model, idgen.NowISO())
	var image uploads.FileBytes
	if source != "" {
		image, err = a.editImage(r.Context(), user.UserID, conversationID, prompt, source)
	} else {
		image, err = textImage(r.Context(), prompt)
	}
	if err != nil {
		_, _ = a.Pool.Exec(r.Context(), `UPDATE image_generations SET status='failed', error=$1 WHERE id=$2 AND user_id=$3`, err.Error(), genID, user.UserID)
		httpx.Error(w, 502, err.Error())
		return
	}
	att, err := uploads.SaveImageBuffer(r.Context(), a.Pool, user.UserID, image, conversationID, authsec.MaxUploadBytes(), authsec.MaxUploadLabel(), "output")
	if err != nil {
		_, _ = a.Pool.Exec(r.Context(), `UPDATE image_generations SET status='failed', error=$1 WHERE id=$2`, err.Error(), genID)
		httpx.Error(w, 502, err.Error())
		return
	}
	_, _ = a.Pool.Exec(r.Context(), `UPDATE image_generations SET status='completed', result_attachment_id=$1 WHERE id=$2 AND user_id=$3`, att.ID, genID, user.UserID)
	cost := 1.0
	_, _ = a.Pool.Exec(r.Context(), `INSERT INTO image_usage (user_id,image_generation_id,model,cost_units,created_at) VALUES ($1,$2,$3,$4,$5)`, user.UserID, genID, model, cost, idgen.NowISO())
	httpx.WriteJSON(w, 200, map[string]any{"generationId": genID, "attachment": att, "markdown": "![生成图片](" + att.PublicPath + ")"})
}

func textImage(ctx context.Context, prompt string) (uploads.FileBytes, error) {
	imageCfg := config.Current().TextImage
	endpoint := strings.TrimRight(imageCfg.APIURL, "/")
	key := imageCfg.APIKey
	model := imageCfg.Model
	if endpoint == "" || key == "" || model == "" {
		return uploads.FileBytes{}, errString("文生图 API 未配置：请设置 TEXT_IMAGE_API_URL、TEXT_IMAGE_API_KEY、TEXT_IMAGE_MODEL")
	}
	if !strings.HasSuffix(endpoint, "/images/generations") {
		endpoint += "/images/generations"
	}
	body, _ := json.Marshal(map[string]any{"model": model, "prompt": prompt, "n": 1, "response_format": "b64_json"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return uploads.FileBytes{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return uploads.FileBytes{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	if res.StatusCode >= 300 {
		return uploads.FileBytes{}, errString(apiErr(data, res.StatusCode))
	}
	return imageFromPayload(data)
}

func (a *App) editImage(ctx context.Context, userID, conversationID, prompt, attachmentID string) (uploads.FileBytes, error) {
	editCfg := config.Current().ImageEdit
	endpoint := strings.TrimRight(editCfg.APIURL, "/")
	key := editCfg.APIKey
	model := editCfg.Model
	if endpoint == "" || key == "" || model == "" {
		return uploads.FileBytes{}, errString("图生图 API 未配置：请设置 IMAGE_EDIT_API_URL、IMAGE_EDIT_API_KEY、IMAGE_EDIT_MODEL")
	}
	if strings.HasSuffix(strings.ToLower(endpoint), "/images/generations") {
		endpoint = strings.TrimSuffix(endpoint, "/images/generations") + "/images/edits"
	} else if !strings.HasSuffix(strings.ToLower(endpoint), "/images/edits") {
		endpoint += "/images/edits"
	}
	var path, mime string
	var name *string
	if err := a.Pool.QueryRow(ctx, `SELECT file_path, mime_type, original_name FROM attachments WHERE id=$1 AND user_id=$2 AND conversation_id=$3`, normalizeID(attachmentID), userID, conversationID).Scan(&path, &mime, &name); err != nil {
		return uploads.FileBytes{}, errString("图片不存在：" + attachmentID)
	}
	buf, err := storage.Read(ctx, path)
	if err != nil {
		return uploads.FileBytes{}, err
	}
	filename := "source.png"
	if name != nil && *name != "" {
		filename = *name
	}
	var body strings.Builder
	boundary := "----chatlite"
	write := func(s string) { body.WriteString(s) }
	write("--" + boundary + "\r\n")
	write("Content-Disposition: form-data; name=\"model\"\r\n\r\n" + model + "\r\n")
	write("--" + boundary + "\r\n")
	write("Content-Disposition: form-data; name=\"prompt\"\r\n\r\n" + prompt + "\r\n")
	write("--" + boundary + "\r\n")
	write("Content-Disposition: form-data; name=\"image\"; filename=\"" + filename + "\"\r\nContent-Type: " + mime + "\r\n\r\n")
	body.Write(buf)
	write("\r\n--" + boundary + "--\r\n")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body.String()))
	if err != nil {
		return uploads.FileBytes{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return uploads.FileBytes{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	if res.StatusCode >= 300 {
		return uploads.FileBytes{}, errString(apiErr(data, res.StatusCode))
	}
	return imageFromPayload(data)
}

func imageFromPayload(data map[string]any) (uploads.FileBytes, error) {
	var first map[string]any
	if items, ok := data["data"].([]any); ok && len(items) > 0 {
		first, _ = items[0].(map[string]any)
	}
	if first == nil {
		return uploads.FileBytes{}, errString("图片生成失败")
	}
	if b64, _ := first["b64_json"].(string); b64 != "" {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(b64, "data:image/png;base64,"))
		if err != nil {
			return uploads.FileBytes{}, err
		}
		return uploads.FileBytes{Buffer: raw, MimeType: "image/png", Filename: "generated.png"}, nil
	}
	if url, _ := first["url"].(string); url != "" {
		res, err := http.Get(url)
		if err != nil {
			return uploads.FileBytes{}, err
		}
		defer res.Body.Close()
		buf, _ := io.ReadAll(res.Body)
		return uploads.FileBytes{Buffer: buf, MimeType: "image/png", Filename: "generated.png"}, nil
	}
	return uploads.FileBytes{}, errString("图片生成失败")
}

func apiErr(data map[string]any, status int) string {
	if errObj, ok := data["error"].(map[string]any); ok {
		if msg, _ := errObj["message"].(string); msg != "" {
			return msg
		}
	}
	if msg, _ := data["message"].(string); msg != "" {
		return msg
	}
	return "图片生成失败 HTTP " + itoa(status)
}

func normalizeID(value string) string {
	value = strings.TrimSpace(value)
	if i := strings.LastIndex(value, "/api/files/"); i >= 0 {
		return strings.TrimSpace(value[i+len("/api/files/"):])
	}
	return value
}

type errString string

func (e errString) Error() string { return string(e) }

func urlQuery(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, " ", "%20"), "#", "%23")
}

var _ = pgx.ErrNoRows
