package chat

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/application/skills"
)

var (
	skillRefRE   = regexp.MustCompile(`<skill-ref id="([A-Za-z0-9_-]{1,80})"(?:\s+version="(\d+)")?\s*/>`)
	skillBlockRE = regexp.MustCompile(`(?s)<skill id="([A-Za-z0-9_-]{1,80})"(?:\s+version="(\d+)")?[^>]*>.*?</skill>`)
)

func skillMarker(id string, version int) string {
	if version > 0 {
		return `<skill-ref id="` + id + `" version="` + strconv.Itoa(version) + `"/>`
	}
	return `<skill-ref id="` + id + `"/>`
}

func appendSkillMarkers(text string, refs []skills.Ref) string {
	if len(refs) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref.ID == "" || seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(skillMarker(ref.ID, ref.Version))
	}
	return b.String()
}

func escapeSkillText(value string) string {
	value = strings.ReplaceAll(value, "</skill", "&lt;/skill")
	return value
}

func escapeAttr(value string) string {
	return strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(value)
}

func renderSkillBlock(s skills.Skill) string {
	body := strings.TrimSpace(s.Instructions)
	if body == "" {
		body = "（该技能没有填写指令，仅有描述：" + strings.TrimSpace(s.Description) + "）"
	}
	versionAttr := ""
	if s.Version > 0 {
		versionAttr = ` version="` + strconv.Itoa(s.Version) + `"`
	}
	return `<skill id="` + s.ID + `"` + versionAttr + ` name="` + escapeAttr(s.Name) + `">` + "\n" + escapeSkillText(body) + "\n</skill>"
}

func missingSkillBlock(id string, version int) string {
	versionAttr := ""
	if version > 0 {
		versionAttr = ` version="` + strconv.Itoa(version) + `"`
	}
	return `<skill id="` + id + `"` + versionAttr + ` name="" unavailable="true">该技能不存在、版本不存在或已被销毁，无法加载其指令。</skill>`
}

func transformContent(content any, fn func(string) string) any {
	switch typed := content.(type) {
	case string:
		return fn(typed)
	case []any:
		cloned := make([]any, len(typed))
		copy(cloned, typed)
		for i, raw := range typed {
			part, ok := raw.(map[string]any)
			if !ok || part["type"] != "text" {
				continue
			}
			text, _ := part["text"].(string)
			next := fn(text)
			if next == text {
				continue
			}
			replacement := make(map[string]any, len(part))
			for k, v := range part {
				replacement[k] = v
			}
			replacement["text"] = next
			cloned[i] = replacement
		}
		return cloned
	default:
		return content
	}
}

func contentText(content any) string {
	switch typed := content.(type) {
	case string:
		return typed
	case []any:
		var b strings.Builder
		for _, raw := range typed {
			part, ok := raw.(map[string]any)
			if ok && part["type"] == "text" {
				if text, _ := part["text"].(string); text != "" {
					b.WriteString(text)
					b.WriteByte('\n')
				}
			}
		}
		return b.String()
	default:
		return ""
	}
}

// expandSkillRefs 把存储用的 <skill-ref id="..." version="..."/> 展开为对应版本的 <skill> 块。
// 只作用于发送给模型的副本，不会写回快照。
func expandSkillRefs(ctx context.Context, pool *pgxpool.Pool, messages []any) ([]any, error) {
	type refKey struct {
		id      string
		version int
	}
	seen := map[refKey]bool{}
	var keys []refKey
	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		text := contentText(msg["content"])
		if text == "" {
			continue
		}
		for _, match := range skillRefRE.FindAllStringSubmatch(text, -1) {
			id := match[1]
			version := 0
			if len(match) > 2 && match[2] != "" {
				version, _ = strconv.Atoi(match[2])
			}
			key := refKey{id: id, version: version}
			if !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	if len(keys) == 0 {
		return messages, nil
	}
	loaded := make(map[refKey]skills.Skill, len(keys))
	missing := map[refKey]bool{}
	for _, key := range keys {
		skill, err := skills.GetVersion(ctx, pool, key.id, key.version)
		if err != nil {
			missing[key] = true
			continue
		}
		loaded[key] = skill
	}
	out := make([]any, len(messages))
	for i, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			out[i] = raw
			continue
		}
		text := contentText(msg["content"])
		if !strings.Contains(text, "<skill-ref") {
			out[i] = msg
			continue
		}
		cloned := cloneMessage(msg)
		cloned["content"] = transformContent(msg["content"], func(value string) string {
			return skillRefRE.ReplaceAllStringFunc(value, func(match string) string {
				sub := skillRefRE.FindStringSubmatch(match)
				if len(sub) < 2 {
					return match
				}
				version := 0
				if len(sub) > 2 && sub[2] != "" {
					version, _ = strconv.Atoi(sub[2])
				}
				key := refKey{id: sub[1], version: version}
				if s, ok := loaded[key]; ok {
					return renderSkillBlock(s)
				}
				if missing[key] {
					return missingSkillBlock(sub[1], version)
				}
				if version == 0 {
					if s, ok := loaded[refKey{id: sub[1], version: 0}]; ok {
						return renderSkillBlock(s)
					}
				}
				return missingSkillBlock(sub[1], version)
			})
		})
		out[i] = cloned
	}
	return out, nil
}

// collapseSkillBlocks 把展开后的 <skill> 块折叠回 marker，保证快照里只保留转义 id 与版本号。
func collapseSkillBlocks(messages []any) []any {
	out := make([]any, len(messages))
	for i, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			out[i] = raw
			continue
		}
		role, _ := msg["role"].(string)
		if role == "assistant" {
			out[i] = raw
			continue
		}
		text := contentText(msg["content"])
		if !strings.Contains(text, "<skill id=") {
			out[i] = raw
			continue
		}
		cloned := cloneMessage(msg)
		cloned["content"] = transformContent(msg["content"], func(value string) string {
			return skillBlockRE.ReplaceAllStringFunc(value, func(match string) string {
				sub := skillBlockRE.FindStringSubmatch(match)
				if len(sub) < 2 {
					return match
				}
				version := 0
				if len(sub) > 2 && sub[2] != "" {
					version, _ = strconv.Atoi(sub[2])
				}
				return skillMarker(sub[1], version)
			})
		})
		out[i] = cloned
	}
	return out
}

// skillCatalogText 构造渐进式披露的技能目录（只含名称、描述与 id）。
func skillCatalogText(ctx context.Context, pool *pgxpool.Pool, userID string) string {
	items, err := skills.Catalog(ctx, pool, userID)
	if err != nil || len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<available_skills>\n")
	b.WriteString("以下是当前用户已安装并启用的技能目录。目录只提供名称、描述与 id，不代表完整指令已经加载：\n")
	for _, item := range items {
		desc := strings.Join(strings.Fields(item.Description), " ")
		if len([]rune(desc)) > 240 {
			desc = string([]rune(desc)[:240]) + "…"
		}
		if desc == "" {
			desc = "（无描述）"
		}
		fmt.Fprintf(&b, "- id=%s | name=%s | description=%s\n", item.ID, item.Name, desc)
	}
	b.WriteString("当用户提到某个技能名称、要求按某技能执行，或当前任务与某技能描述匹配时，先调用 load_skill 并传入对应 id 加载完整指令；不要凭名称或描述猜测技能内容。\n</available_skills>")
	return b.String()
}

// injectSkillCatalog 把技能目录追加到系统提示副本中（不写入快照）。
func injectSkillCatalog(messages []any, catalog string) []any {
	if catalog == "" || len(messages) == 0 {
		return messages
	}
	first, ok := messages[0].(map[string]any)
	if !ok || first["role"] != "system" {
		return messages
	}
	cloned := cloneMessage(first)
	switch content := cloned["content"].(type) {
	case string:
		cloned["content"] = content + "\n\n" + catalog
	case []any:
		parts := make([]any, len(content), len(content)+1)
		copy(parts, content)
		parts = append(parts, map[string]any{"type": "text", "text": catalog})
		cloned["content"] = parts
	default:
		cloned["content"] = catalog
	}
	out := make([]any, len(messages))
	copy(out, messages)
	out[0] = cloned
	return out
}

// prepareSkillMessages 在发送前展开技能、压缩上下文，再折叠回 marker 用于持久化。
// 返回：storage 用于快照/持久化，expanded 用于发送给模型。
func prepareSkillMessages(ctx context.Context, pool *pgxpool.Pool, userID string, messages []any, currentAt int, emit func(Event)) ([]any, []any, int, error) {
	expanded, err := expandSkillRefs(ctx, pool, messages)
	if err != nil {
		return nil, nil, currentAt, err
	}
	fitted, newAt, err := prepareSend(ctx, expanded, currentAt, emit)
	if err != nil {
		return nil, nil, currentAt, err
	}
	storage := collapseSkillBlocks(fitted)
	return storage, fitted, newAt, nil
}
