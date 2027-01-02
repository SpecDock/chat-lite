package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/application/skills"
)

func knownToolName(name string) bool {
	switch name {
	case "ask_user_question", "web_search", "view_image", "bash", "show_execution", "download_file", "write_file", "edit_file", "read_file", "todo_write", "fetch",
		"load_skill", "skill_list", "skill_create", "skill_update", "skill_delete",
		"theme_list", "theme_create", "theme_update", "theme_delete":
		return true
	}
	return false
}

func loopExemptTool(name string) bool {
	switch name {
	case "web_search", "view_image", "bash", "show_execution", "download_file", "write_file", "edit_file", "read_file", "todo_write", "fetch":
		return true
	}
	return false
}

func executeSkillTool(ctx context.Context, pool *pgxpool.Pool, in Input, name string, args map[string]any) (string, map[string]any, []Event) {
	switch name {
	case "load_skill":
		id := strings.TrimSpace(stringArg(args["id"]))
		if id == "" {
			return "工具 load_skill 参数无效：id 必填。请从 <available_skills> 目录中选择技能 id。", nil, []Event{{Type: "think", Text: "工具调用失败：load_skill"}}
		}
		skill, err := skills.GetInstalledEnabledForLoad(ctx, pool, in.UserID, id)
		if err != nil {
			return "无法加载该技能：技能不存在、未安装或已被停用。请以当前 <available_skills> 目录为准，不要编造技能。", nil, []Event{{Type: "think", Text: "工具调用失败：load_skill"}}
		}
		// 只写入转义引用，完整指令在下一轮发送前由系统展开，避免全文进入快照。
		content := fmt.Sprintf("已加载技能「%s」（v%d），以下为其完整指令，请按该技能要求完成任务：\n\n%s", skill.Name, skill.Version, skillMarker(skill.ID, skill.Version))
		return content, nil, []Event{{Type: "think", Text: "已加载技能：" + skill.Name}}
	case "skill_list":
		payload, err := skills.ListForUser(ctx, pool, in.UserID)
		if err != nil {
			return "读取「我的技能」失败，请稍后重试。", nil, []Event{{Type: "think", Text: "工具调用失败：skill_list"}}
		}
		if len(payload.Mine) == 0 {
			return "当前用户还没有自建技能（「设置 → 技能 → 我的」为空）。", nil, []Event{{Type: "think", Text: "工具完成：skill_list"}}
		}
		var b strings.Builder
		b.WriteString("当前用户「我的」中的自建技能：\n")
		for _, item := range payload.Mine {
			published := "未发布"
			if item.Published {
				published = "已发布到市场"
				if item.AuthorName != "" {
					published += "（贡献者：" + item.AuthorName + "）"
				} else {
					published += "（匿名）"
				}
			}
			installed := "未安装"
			if item.Installed {
				installed = "已安装"
			}
			selected := ""
			if item.InstalledVersion > 0 {
				selected = fmt.Sprintf(" | 已选 v%d", item.InstalledVersion)
			}
			b.WriteString(fmt.Sprintf("- id=%s | 名称=%s | 最新 v%d%s | %s | %s | 描述=%s\n", item.ID, item.Name, item.Version, selected, published, installed, clipText(item.Description, 160)))
		}
		return b.String(), nil, []Event{{Type: "think", Text: "工具完成：skill_list"}}
	case "skill_create":
		created, err := skills.CreateUserSkill(ctx, pool, in.UserID, stringArg(args["name"]), stringArg(args["description"]), stringArg(args["instructions"]))
		if err != nil {
			return "创建技能失败：" + err.Error(), nil, []Event{{Type: "think", Text: "创建技能失败"}}
		}
		return fmt.Sprintf("已创建技能「%s」（id=%s，v%d），已保存到「设置 → 技能 → 我的」并自动安装启用。用户可以在输入框的技能选择器中选择使用。", created.Name, created.ID, created.Version), nil, []Event{{Type: "think", Text: "技能创建完成：" + created.Name}}
	case "skill_update":
		id := strings.TrimSpace(stringArg(args["id"]))
		if id == "" {
			return "工具 skill_update 参数无效：id 必填。请先调用 skill_list 获取自建技能 id。", nil, []Event{{Type: "think", Text: "工具调用失败：skill_update"}}
		}
		current, err := skills.GetByID(ctx, pool, id)
		if err != nil {
			return "修改技能失败：技能不存在。", nil, []Event{{Type: "think", Text: "修改技能失败"}}
		}
		if current.Source != "user" || current.OwnerUserID != in.UserID {
			return "修改技能失败：只能修改自己创建的技能。", nil, []Event{{Type: "think", Text: "修改技能失败"}}
		}
		name := current.Name
		description := current.Description
		instructions := current.Instructions
		if _, ok := args["name"]; ok {
			name = stringArg(args["name"])
		}
		if _, ok := args["description"]; ok {
			description = stringArg(args["description"])
		}
		if _, ok := args["instructions"]; ok {
			instructions = stringArg(args["instructions"])
		}
		updated, err := skills.UpdateUserSkill(ctx, pool, in.UserID, id, name, description, instructions)
		if err != nil {
			return "修改技能失败：" + err.Error(), nil, []Event{{Type: "think", Text: "修改技能失败"}}
		}
		return fmt.Sprintf("已更新技能「%s」（id=%s，v%d）。已发布技能的新版本会自动公开，已安装用户仍保留原选中版本。", updated.Name, updated.ID, updated.Version), nil, []Event{{Type: "think", Text: "技能已更新：" + updated.Name}}
	case "skill_delete":
		id := strings.TrimSpace(stringArg(args["id"]))
		if id == "" {
			return "工具 skill_delete 参数无效：id 必填。请先调用 skill_list 获取自建技能 id。", nil, []Event{{Type: "think", Text: "工具调用失败：skill_delete"}}
		}
		current, err := skills.GetByID(ctx, pool, id)
		if err != nil {
			return "删除技能失败：技能不存在。", nil, []Event{{Type: "think", Text: "删除技能失败"}}
		}
		if current.Source != "user" || current.OwnerUserID != in.UserID {
			return "删除技能失败：只能删除自己创建的技能。", nil, []Event{{Type: "think", Text: "删除技能失败"}}
		}
		if err := skills.DeleteMine(ctx, pool, in.UserID, id); err != nil {
			if errors.Is(err, skills.ErrForbidden) {
				return "删除技能失败：只能删除自己创建的技能。", nil, []Event{{Type: "think", Text: "删除技能失败"}}
			}
			return "删除技能失败：" + err.Error(), nil, []Event{{Type: "think", Text: "删除技能失败"}}
		}
		return fmt.Sprintf("已删除技能「%s」（id=%s），并从技能市场和自己的已安装列表中移除。", current.Name, current.ID), nil, []Event{{Type: "think", Text: "技能已删除：" + current.Name}}
	}
	return "未知工具：" + name, nil, []Event{{Type: "think", Text: "未知工具：" + name}}
}

func clipText(value string, max int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "…"
}
