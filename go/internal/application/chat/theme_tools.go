package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/application/themes"
)

func themeToolProps() map[string]any {
	props := make(map[string]any, len(themes.TokenKeys))
	for _, key := range themes.TokenKeys {
		description := themes.TokenDescriptions[key]
		if description == "" {
			description = "主题 token " + key
		}
		props[key] = map[string]any{"type": "string", "description": key + "：" + description}
	}
	return props
}

func parseThemeTokenArgs(value any) map[string]string {
	raw, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(raw))
	for key, item := range raw {
		if text, ok := item.(string); ok {
			out[key] = text
		}
	}
	return out
}

func executeThemeTool(ctx context.Context, pool *pgxpool.Pool, in Input, name string, args map[string]any) (string, map[string]any, []Event) {
	switch name {
	case "theme_list":
		items, err := themes.ListForAgent(ctx, pool, in.UserID)
		if err != nil {
			return "读取主题列表失败，请稍后重试。", nil, []Event{{Type: "think", Text: "工具调用失败：theme_list"}}
		}
		if len(items) == 0 {
			return "当前用户还没有主题。", nil, []Event{{Type: "think", Text: "工具完成：theme_list"}}
		}
		brief := make([]map[string]any, 0, len(items))
		for _, item := range items {
			brief = append(brief, map[string]any{
				"id": item.ID, "name": item.Name, "scheme": item.Scheme, "builtin": item.Builtin,
				"owned": item.Owned, "active": item.Active, "published": item.Published,
				"version": item.Version, "viewedVersion": item.ViewedVersion, "installedVersion": item.InstalledVersion, "tokens": item.Tokens,
			})
		}
		raw, _ := json.Marshal(brief)
		return "当前用户主题列表（JSON，仅 owned=true 的主题可通过 theme_update/theme_delete 修改或删除）：\n" + string(raw), nil, []Event{{Type: "think", Text: "工具完成：theme_list"}}
	case "theme_create":
		tokens := parseThemeTokenArgs(args["tokens"])
		if tokens == nil {
			return "创建主题失败：tokens 必须是包含颜色字符串的对象。请提供完整主题 tokens。", nil, []Event{{Type: "think", Text: "创建主题失败"}}
		}
		created, err := themes.CreateTheme(ctx, pool, in.UserID, stringArg(args["name"]), stringArg(args["scheme"]), tokens)
		if err != nil {
			return "创建主题失败：" + err.Error(), nil, []Event{{Type: "think", Text: "创建主题失败"}}
		}
		return fmt.Sprintf("已创建主题「%s」（id=%s，scheme=%s，v%d），并已自动应用为当前主题。", created.Name, created.ID, created.Scheme, created.Version), nil, []Event{{Type: "think", Text: "主题创建完成：" + created.Name}}
	case "theme_update":
		id := strings.TrimSpace(stringArg(args["id"]))
		if id == "" {
			return "主题更新失败：id 必填。请先调用 theme_list 获取主题 id，或使用用户消息中给出的主题唯一标识。", nil, []Event{{Type: "think", Text: "主题更新失败"}}
		}
		input := themes.UpdateInput{}
		if _, ok := args["name"]; ok {
			value := stringArg(args["name"])
			input.Name = &value
		}
		if _, ok := args["scheme"]; ok {
			value := stringArg(args["scheme"])
			input.Scheme = &value
		}
		if raw, ok := args["tokens"]; ok && raw != nil {
			tokens := parseThemeTokenArgs(raw)
			if tokens == nil {
				return "主题更新失败：tokens 必须是包含颜色字符串的对象。", nil, []Event{{Type: "think", Text: "主题更新失败"}}
			}
			input.Tokens = tokens
		}
		updated, err := themes.UpdateTheme(ctx, pool, in.UserID, id, input)
		if err != nil {
			if errors.Is(err, themes.ErrBuiltin) {
				return "主题更新失败：内置主题只读，不能修改。可以调用 theme_create 新建一套主题。", nil, []Event{{Type: "think", Text: "主题更新失败"}}
			}
			if errors.Is(err, themes.ErrForbidden) {
				return "主题更新失败：只能修改自己创建的主题。", nil, []Event{{Type: "think", Text: "主题更新失败"}}
			}
			if errors.Is(err, themes.ErrNotFound) {
				return "主题更新失败：找不到该主题 id，请先用 theme_list 确认。", nil, []Event{{Type: "think", Text: "主题更新失败"}}
			}
			return "主题更新失败：" + err.Error(), nil, []Event{{Type: "think", Text: "主题更新失败"}}
		}
		return fmt.Sprintf("已更新主题「%s」（id=%s，新版本 v%d）。如果它正在使用中，你的页面会立即应用新配色；已发布时新版本会自动公开，其他用户仍保留各自选中的版本，可在主题版本中切换。", updated.Name, updated.ID, updated.Version), nil, []Event{{Type: "think", Text: "主题已更新：" + updated.Name}}
	case "theme_delete":
		id := strings.TrimSpace(stringArg(args["id"]))
		if id == "" {
			return "删除主题失败：id 必填。请先调用 theme_list 获取主题 id。", nil, []Event{{Type: "think", Text: "删除主题失败"}}
		}
		current, err := themes.GetTheme(ctx, pool, id)
		if err != nil {
			return "删除主题失败：主题不存在。", nil, []Event{{Type: "think", Text: "删除主题失败"}}
		}
		if err := themes.DeleteMine(ctx, pool, in.UserID, id); err != nil {
			if errors.Is(err, themes.ErrBuiltin) {
				return "删除主题失败：内置主题不能删除。", nil, []Event{{Type: "think", Text: "删除主题失败"}}
			}
			if errors.Is(err, themes.ErrForbidden) {
				return "删除主题失败：只能删除自己创建的主题。", nil, []Event{{Type: "think", Text: "删除主题失败"}}
			}
			return "删除主题失败：" + err.Error(), nil, []Event{{Type: "think", Text: "删除主题失败"}}
		}
		return fmt.Sprintf("已删除主题「%s」（id=%s），并已从主题市场下架。", current.Name, current.ID), nil, []Event{{Type: "think", Text: "主题已删除：" + current.Name}}
	}
	return "未知工具：" + name, nil, []Event{{Type: "think", Text: "未知工具：" + name}}
}
