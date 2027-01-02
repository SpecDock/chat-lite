package chat

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ArtifactCard 是推送给前端的可交互产物信息，前端据此在查看箱中直接打开预览。
type ArtifactCard struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	DownloadURL string `json:"downloadUrl"`
	Size        int    `json:"size"`
	MimeType    string `json:"mimeType"`
}

const maxArtifactBytes = 1 << 20

func artifactFileName(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = "artifact.html"
	}
	base := safeTableName(name)
	lower := strings.ToLower(base)
	if !strings.HasSuffix(lower, ".html") && !strings.HasSuffix(lower, ".htm") {
		base += ".html"
	}
	return base
}

func runArtifact(ctx context.Context, pool *pgxpool.Pool, in Input, work *scratch, args map[string]any) (string, map[string]any, []Event) {
	fail := func(message string) (string, map[string]any, []Event) {
		return message, nil, []Event{{Type: "think", Text: "工具调用失败：render_artifact"}}
	}
	if work == nil {
		return fail("临时工作区不可用。")
	}
	html := stringArg(args["html"])
	if strings.TrimSpace(html) == "" {
		return fail("工具 render_artifact 参数无效：html 必填，需为完整的 HTML 文档。")
	}
	if len(html) > maxArtifactBytes {
		return fail("工具 render_artifact 参数无效：HTML 超过 1MB，请精简后再生成。")
	}
	base := artifactFileName(stringArg(args["name"]))
	note, err := work.write(pool, in, "output/"+base, html)
	if err != nil {
		return fail("生成产物失败：" + err.Error())
	}
	if strings.Contains(note, "产物发布失败") {
		return fail(note)
	}
	var id string
	var size int
	err = pool.QueryRow(ctx, `SELECT a.id, a.size FROM attachments a JOIN messages m ON m.id = a.message_id
		WHERE a.user_id=$1 AND a.conversation_id=$2 AND a.original_name=$3 AND a.mime_type='text/html' AND m.role='assistant'
		ORDER BY a.created_at DESC LIMIT 1`, in.UserID, in.ConversationID, base).Scan(&id, &size)
	if err != nil {
		return "已生成产物「" + base + "」，保存在工作区 output/ 下（暂未能直接打开预览，可在工作区中查看）。", nil, []Event{{Type: "think", Text: "工具完成：render_artifact"}}
	}
	card := &ArtifactCard{
		Name:        base,
		URL:         "/api/files/" + id,
		DownloadURL: "/api/files/" + id + "?download=1",
		Size:        size,
		MimeType:    "text/html",
	}
	return "已生成可交互产物「" + base + "」并在查看箱打开预览。请用一两句话告诉用户这个产物展示什么、可以怎么操作或修改；不要重复输出 HTML 源码，也不要再用 write_file 写同一个文件。",
		nil,
		[]Event{
			{Type: "think", Text: "已生成可交互产物：" + base},
			{Type: "artifact", Artifact: card},
		}
}
