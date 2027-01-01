package themes

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	BuiltinDefaultID = "builtin_default_warm"
	BuiltinLightID   = "builtin_standard_light"
	BuiltinDarkID    = "builtin_standard_dark"
	Version          = 1
	MaxNameLen       = 40
	MaxColorLen      = 160
	MaxFontLen       = 240
	DefaultRadius    = "0.5rem"
)

// TokenKeys 是主题 JSON 支持的全部 token（顺序用于校验提示与前端）。
var TokenKeys = []string{
	"paper", "raised", "field", "ink", "inkSoft", "hairline", "fieldLine",
	"primary", "primaryDeep", "primaryForeground", "primarySoft",
	"washRest", "washHover", "ring",
	"secondary", "secondaryForeground",
	"accent", "accentForeground",
	"destructive", "destructiveText",
	"warning", "warningForeground", "warningText",
	"mediaDim", "avatarBackdrop", "radius",
	"sidebar", "sidebarForeground", "sidebarForegroundMuted", "sidebarBorder",
	"sidebarItem", "sidebarItemHover", "sidebarItemActive",
	"sidebarAccent", "sidebarAccentForeground",
	"topbar", "topbarForeground", "topbarMuted",
	"assistantBubble", "userBubble", "userBubbleForeground",
	"overlay", "success", "link", "codeBackground", "codeForeground",
	"fontBody", "fontDisplay", "fontCode",
}

// TokenDescriptions 给出每个主题字段的中文用途说明，供 AI 工具 schema 与文档使用。
var TokenDescriptions = map[string]string{
	"paper":                   "页面主背景色（聊天区大面积底色）",
	"raised":                  "卡片、弹窗、浮层、菜单的背景色",
	"field":                   "输入框、填充区域、行内代码的底色",
	"ink":                     "主要文字与图标颜色",
	"inkSoft":                 "次要文字、说明文字、占位文字颜色",
	"hairline":                "通用分隔线、卡片描边颜色（可带透明度）",
	"fieldLine":               "输入框/按钮描边与聚焦前的边框颜色",
	"primary":                 "品牌主色：主按钮背景、选中态、强调元素",
	"primaryDeep":             "主色加深/悬停按下态，也用于链接与激活态",
	"primaryForeground":       "主色背景上的文字/图标颜色（需与 primary 对比充足）",
	"primarySoft":             "主色浅底：标签、浅色强调背景（可带透明度）",
	"washRest":                "最浅的悬停/底色叠加（可带透明度）",
	"washHover":               "明显的悬停/选中底色叠加（可带透明度）",
	"ring":                    "键盘聚焦外圈与焦点环颜色",
	"secondary":               "次级背景：标签、代码块、工具条、分组底色",
	"secondaryForeground":     "次级背景上的文字颜色",
	"accent":                  "强调/提示区块底色（技能标签、信息提示背景）",
	"accentForeground":        "强调底色上的文字/图标颜色",
	"destructive":             "危险/错误状态的背景色（删除按钮、错误提示底）",
	"destructiveText":         "危险/错误文字颜色",
	"warning":                 "警告提示背景色",
	"warningForeground":       "警告背景上的文字颜色",
	"warningText":             "警告文字/图标颜色",
	"mediaDim":                "图片查看器、灯箱的遮罩底色（可为 transparent）",
	"avatarBackdrop":          "头像占位/默认底色（可为 transparent）",
	"radius":                  "全局圆角基准长度，如 0.5rem、0.75rem",
	"sidebar":                 "左侧边栏（会话抽屉）整体背景色；浅色主题也可以设为浅色",
	"sidebarForeground":       "侧边栏上的主要文字与图标（按钮、标题、选中会话）",
	"sidebarForegroundMuted":  "侧边栏次要文字、未选中会话、菜单图标颜色",
	"sidebarBorder":           "侧边栏按钮、会话条目的描边/分隔线颜色（可带透明度）",
	"sidebarItem":             "侧边栏会话条目的默认背景色（可为 transparent）",
	"sidebarItemHover":        "侧边栏条目/按钮悬停时的背景色",
	"sidebarItemActive":       "当前选中会话、打开菜单或激活按钮的背景色",
	"sidebarAccent":           "侧边栏强调色：新建会话按钮、置顶图标、激活描边、焦点环",
	"sidebarAccentForeground": "侧边栏强调色上的文字/图标颜色（需与 sidebarAccent 对比充足）",
	"topbar":                  "顶部栏背景色（可带透明度，配合毛玻璃效果）",
	"topbarForeground":        "顶部栏品牌名与主要图标颜色",
	"topbarMuted":             "顶部栏邮箱、次要文字颜色",
	"assistantBubble":         "助手消息气泡背景色（可带透明度）",
	"userBubble":              "用户消息气泡背景色",
	"userBubbleForeground":    "用户消息气泡上的文字、链接、技能标签颜色（需与 userBubble 对比充足）",
	"overlay":                 "弹窗、对话框的遮罩层背景颜色（建议带透明度）",
	"success":                 "成功状态颜色（完成标记、成功提示文字/图标）",
	"link":                    "正文与消息内链接文字颜色",
	"codeBackground":          "代码块背景色",
	"codeForeground":          "代码块正文文字颜色",
	"fontBody":                "界面与对话正文的无衬线字体栈；首个字体必须是免费开源字体，可用逗号追加回退字体",
	"fontDisplay":             "品牌名、标题、弹窗大标题的展示字体栈；首个字体必须是免费开源字体",
	"fontCode":                "代码块、行内代码、路径的等宽字体栈；首个字体必须是免费开源字体",
}

// AllowedFonts 是允许用作主题首选字体的免费开源字体（均来自 Google Fonts，OFL/Apache 等开源许可）。
var AllowedFonts = []string{
	"Inter", "Roboto", "Open Sans", "Lato", "Montserrat", "Poppins", "Nunito", "Work Sans",
	"DM Sans", "Manrope", "Space Grotesk", "IBM Plex Sans", "Source Sans 3", "Noto Sans",
	"Playfair Display", "Merriweather", "Lora", "Libre Baskerville", "Cormorant Garamond",
	"EB Garamond", "Cinzel", "DM Serif Display", "Noto Serif", "Source Serif 4",
	"JetBrains Mono", "Fira Code", "Source Code Pro", "IBM Plex Mono", "Roboto Mono",
	"Space Mono", "Inconsolata", "Ubuntu Mono", "Noto Sans Mono",
	"Noto Sans SC", "Noto Serif SC", "ZCOOL XiaoWei", "ZCOOL QingKe HuangYou", "ZCOOL KuaiLe",
	"Ma Shan Zheng", "Long Cang", "Zhi Mang Xing", "Liu Jian Mao Cao",
}

var allowedFontSet = func() map[string]bool {
	out := make(map[string]bool, len(AllowedFonts))
	for _, name := range AllowedFonts {
		out[strings.ToLower(name)] = true
	}
	return out
}()

var tokenKeySet = func() map[string]bool {
	out := make(map[string]bool, len(TokenKeys))
	for _, key := range TokenKeys {
		out[key] = true
	}
	return out
}()

// Tokens 是主题色板，键名与 JSON schema 完全一致。
type Tokens map[string]string

const (
	DefaultFontBody    = `Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif`
	DefaultFontDisplay = `"Cormorant Garamond", "EB Garamond", Georgia, serif`
	DefaultFontCode    = `"JetBrains Mono", "SFMono-Regular", Consolas, ui-monospace, monospace`
)

// BuiltinThemes 返回三套内置主题：默认（当前暖色）、标准浅色、标准深色。
func BuiltinThemes() []Theme {
	return []Theme{
		{
			ID: BuiltinDefaultID, Name: "默认", Scheme: "light", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":                   "#faf9f5",
				"raised":                  "#fffcf7",
				"field":                   "#f5f0e8",
				"ink":                     "#141413",
				"inkSoft":                 "#6c6a64",
				"hairline":                "#e6dfd8",
				"fieldLine":               "#ded1c4",
				"primary":                 "#cc785c",
				"primaryDeep":             "#a9583e",
				"primaryForeground":       "#ffffff",
				"primarySoft":             "rgba(204, 120, 92, 0.12)",
				"washRest":                "rgba(20, 20, 19, 0.04)",
				"washHover":               "rgba(20, 20, 19, 0.07)",
				"ring":                    "rgba(204, 120, 92, 0.3)",
				"secondary":               "#efe9de",
				"secondaryForeground":     "#3d3d3a",
				"accent":                  "#f1f8fd",
				"accentForeground":        "#1f638f",
				"destructive":             "#c64545",
				"destructiveText":         "#973932",
				"warning":                 "#f7e8d8",
				"warningForeground":       "#7a4a1e",
				"warningText":             "#8a5a2b",
				"mediaDim":                "rgba(29, 23, 19, 0.42)",
				"avatarBackdrop":          "#f4ebdf",
				"radius":                  "0.5rem",
				"sidebar":                 "#181715",
				"sidebarForeground":       "#faf9f5",
				"sidebarForegroundMuted":  "#a09d96",
				"sidebarBorder":           "rgba(250, 249, 245, 0.14)",
				"sidebarItem":             "transparent",
				"sidebarItemHover":        "#1f1e1b",
				"sidebarItemActive":       "#252320",
				"sidebarAccent":           "#cc785c",
				"sidebarAccentForeground": "#ffffff",
				"topbar":                  "rgba(255, 252, 247, 0.92)",
				"topbarForeground":        "#141413",
				"topbarMuted":             "#6c6a64",
				"assistantBubble":         "rgba(255, 252, 247, 0.74)",
				"userBubble":              "#cc785c",
				"userBubbleForeground":    "#ffffff",
				"overlay":                 "rgba(24, 23, 21, 0.38)",
				"success":                 "#5db872",
				"link":                    "#a9583e",
				"codeBackground":          "#f5f0e8",
				"codeForeground":          "#141413",
				"fontBody":                DefaultFontBody,
				"fontDisplay":             DefaultFontDisplay,
				"fontCode":                DefaultFontCode,
			},
		},
		{
			ID: BuiltinLightID, Name: "标准浅色", Scheme: "light", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":                   "oklch(0.995 0 0)",
				"raised":                  "oklch(1 0 0)",
				"field":                   "oklch(0.966 0 0)",
				"ink":                     "oklch(0.18 0 0)",
				"inkSoft":                 "oklch(0.5 0 0)",
				"hairline":                "oklch(0.18 0 0 / 0.1)",
				"fieldLine":               "oklch(0.85 0 0)",
				"primary":                 "oklch(0.22 0 0)",
				"primaryDeep":             "oklch(0.14 0 0)",
				"primaryForeground":       "oklch(0.99 0 0)",
				"primarySoft":             "oklch(0.18 0 0 / 0.1)",
				"washRest":                "oklch(0.18 0 0 / 0.04)",
				"washHover":               "oklch(0.18 0 0 / 0.07)",
				"ring":                    "oklch(0.22 0 0)",
				"secondary":               "oklch(0.96 0 0)",
				"secondaryForeground":     "oklch(0.2 0 0)",
				"accent":                  "oklch(0.95 0.012 240)",
				"accentForeground":        "oklch(0.25 0.02 240)",
				"destructive":             "oklch(0.577 0.245 27.33)",
				"destructiveText":         "oklch(0.52 0.2 27)",
				"warning":                 "oklch(0.96 0.06 85)",
				"warningForeground":       "oklch(0.33 0.08 75)",
				"warningText":             "oklch(0.52 0.17 75)",
				"mediaDim":                "transparent",
				"avatarBackdrop":          "transparent",
				"radius":                  "0.5rem",
				"sidebar":                 "#181715",
				"sidebarForeground":       "#faf9f5",
				"sidebarForegroundMuted":  "#a09d96",
				"sidebarBorder":           "rgba(250, 249, 245, 0.14)",
				"sidebarItem":             "transparent",
				"sidebarItemHover":        "#1f1e1b",
				"sidebarItemActive":       "#252320",
				"sidebarAccent":           "oklch(0.22 0 0)",
				"sidebarAccentForeground": "oklch(0.99 0 0)",
				"topbar":                  "oklch(1 0 0 / 0.92)",
				"topbarForeground":        "oklch(0.18 0 0)",
				"topbarMuted":             "oklch(0.5 0 0)",
				"assistantBubble":         "oklch(1 0 0 / 0.74)",
				"userBubble":              "oklch(0.22 0 0)",
				"userBubbleForeground":    "oklch(0.99 0 0)",
				"overlay":                 "oklch(0.18 0 0 / 0.32)",
				"success":                 "oklch(0.62 0.16 145)",
				"link":                    "oklch(0.14 0 0)",
				"codeBackground":          "oklch(0.966 0 0)",
				"codeForeground":          "oklch(0.18 0 0)",
				"fontBody":                DefaultFontBody,
				"fontDisplay":             DefaultFontDisplay,
				"fontCode":                DefaultFontCode,
			},
		},
		{
			ID: BuiltinDarkID, Name: "标准深色", Scheme: "dark", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":                   "oklch(0.17 0.008 60)",
				"raised":                  "oklch(0.215 0.01 60)",
				"field":                   "oklch(0.255 0.01 60)",
				"ink":                     "oklch(0.95 0.008 60)",
				"inkSoft":                 "oklch(0.72 0.012 60)",
				"hairline":                "oklch(0.95 0.008 60 / 0.14)",
				"fieldLine":               "oklch(0.4 0.012 60)",
				"primary":                 "oklch(0.84 0.045 60)",
				"primaryDeep":             "oklch(0.76 0.055 55)",
				"primaryForeground":       "oklch(0.18 0.01 60)",
				"primarySoft":             "oklch(0.95 0.01 60 / 0.12)",
				"washRest":                "oklch(0.95 0.01 60 / 0.06)",
				"washHover":               "oklch(0.95 0.01 60 / 0.1)",
				"ring":                    "oklch(0.84 0.045 60 / 0.55)",
				"secondary":               "oklch(0.27 0.01 60)",
				"secondaryForeground":     "oklch(0.9 0.008 60)",
				"accent":                  "oklch(0.29 0.02 245)",
				"accentForeground":        "oklch(0.92 0.012 230)",
				"destructive":             "oklch(0.62 0.2 25)",
				"destructiveText":         "oklch(0.77 0.14 25)",
				"warning":                 "oklch(0.33 0.06 80)",
				"warningForeground":       "oklch(0.9 0.06 85)",
				"warningText":             "oklch(0.8 0.12 80)",
				"mediaDim":                "oklch(0.08 0 0 / 0.66)",
				"avatarBackdrop":          "oklch(0.3 0.012 60)",
				"radius":                  "0.5rem",
				"sidebar":                 "oklch(0.145 0.008 60)",
				"sidebarForeground":       "oklch(0.95 0.008 60)",
				"sidebarForegroundMuted":  "oklch(0.68 0.012 60)",
				"sidebarBorder":           "oklch(0.95 0.008 60 / 0.14)",
				"sidebarItem":             "transparent",
				"sidebarItemHover":        "oklch(0.2 0.01 60)",
				"sidebarItemActive":       "oklch(0.245 0.01 60)",
				"sidebarAccent":           "oklch(0.84 0.045 60)",
				"sidebarAccentForeground": "oklch(0.18 0.01 60)",
				"topbar":                  "oklch(0.215 0.01 60 / 0.92)",
				"topbarForeground":        "oklch(0.95 0.008 60)",
				"topbarMuted":             "oklch(0.72 0.012 60)",
				"assistantBubble":         "oklch(0.215 0.01 60 / 0.74)",
				"userBubble":              "oklch(0.84 0.045 60)",
				"userBubbleForeground":    "oklch(0.18 0.01 60)",
				"overlay":                 "oklch(0.05 0 0 / 0.55)",
				"success":                 "oklch(0.72 0.14 145)",
				"link":                    "oklch(0.76 0.055 55)",
				"codeBackground":          "oklch(0.255 0.01 60)",
				"codeForeground":          "oklch(0.95 0.008 60)",
				"fontBody":                DefaultFontBody,
				"fontDisplay":             DefaultFontDisplay,
				"fontCode":                DefaultFontCode,
			},
		},
	}
}

func baseTokens(scheme string) Tokens {
	if scheme == "dark" {
		return cloneTokens(BuiltinThemes()[2].Tokens)
	}
	return cloneTokens(BuiltinThemes()[1].Tokens)
}

func cloneTokens(src Tokens) Tokens {
	out := make(Tokens, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// fillTokenDefaults 为旧主题补齐新增字段的默认值，避免老主题缺少新 token。
func fillTokenDefaults(scheme string, tokens Tokens) Tokens {
	out := baseTokens(scheme)
	for k, v := range tokens {
		if strings.TrimSpace(v) != "" && tokenKeySet[k] {
			out[k] = v
		}
	}
	return out
}

var (
	hexColorRE   = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	namedColorRE = regexp.MustCompile(`^[a-zA-Z]{3,20}$`)
	colorFuncRE  = regexp.MustCompile(`^(oklch|oklab|rgb|rgba|hsl|hsla|lab|lch|color)\([0-9a-zA-Z.%\s,/+\-]+\)$`)
	radiusRE     = regexp.MustCompile(`^(0|[0-9]+(\.[0-9]+)?(px|rem|em|%))$`)
)

func validColor(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > MaxColorLen {
		return false
	}
	return hexColorRE.MatchString(value) || namedColorRE.MatchString(value) || colorFuncRE.MatchString(value)
}

func isFontKey(key string) bool {
	return key == "fontBody" || key == "fontDisplay" || key == "fontCode"
}

func firstFontFamily(value string) string {
	part := value
	if i := strings.Index(part, ","); i >= 0 {
		part = part[:i]
	}
	part = strings.TrimSpace(part)
	part = strings.Trim(part, `"'`)
	return strings.TrimSpace(part)
}

func validFontFamily(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > MaxFontLen {
		return false
	}
	for _, r := range value {
		switch r {
		case ';', '{', '}', '(', ')', '<', '>', '/', '\\', ':', '\n', '\r', '\t':
			return false
		}
		if r < 0x20 {
			return false
		}
	}
	primary := firstFontFamily(value)
	if primary == "" {
		return false
	}
	return allowedFontSet[strings.ToLower(primary)]
}

func validateTokenValue(key, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	switch {
	case key == "radius":
		if !radiusRE.MatchString(value) {
			return "", fmt.Errorf("radius 必须是合法的长度值，例如 0.5rem")
		}
	case isFontKey(key):
		if !validFontFamily(value) {
			return "", fmt.Errorf("token %s 必须使用免费开源字体作为首选字体（Google Fonts 免费开源字体，如 Noto Sans SC、Noto Serif SC、Inter、JetBrains Mono 等），可用逗号追加回退字体", key)
		}
	default:
		if !validColor(value) {
			return "", fmt.Errorf("token %s 的值不是合法颜色：%s", key, value)
		}
	}
	return value, nil
}

// ValidateTheme 校验并归一化名称、scheme 与 tokens。
// tokens 可只传部分字段，未传字段会以该 scheme 的基准色板补齐。
func ValidateTheme(name, scheme string, tokens map[string]string) (string, string, Tokens, error) {
	name = strings.TrimSpace(name)
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	if name == "" {
		return "", "", nil, fmt.Errorf("主题名称不能为空")
	}
	if utf8.RuneCountInString(name) > MaxNameLen {
		return "", "", nil, fmt.Errorf("主题名称不能超过 %d 个字符", MaxNameLen)
	}
	if scheme != "light" && scheme != "dark" {
		return "", "", nil, fmt.Errorf("scheme 必须是 light 或 dark")
	}
	normalized := baseTokens(scheme)
	for key, raw := range tokens {
		if !tokenKeySet[key] {
			return "", "", nil, fmt.Errorf("不支持的 token：%s", key)
		}
		value, err := validateTokenValue(key, raw)
		if err != nil {
			return "", "", nil, err
		}
		normalized[key] = value
	}
	return name, scheme, normalized, nil
}

// ValidatePartialTokens 校验局部 tokens（用于 theme_update），返回规范化后的字段。
func ValidatePartialTokens(tokens map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(tokens))
	for key, raw := range tokens {
		if !tokenKeySet[key] {
			return nil, fmt.Errorf("不支持的 token：%s", key)
		}
		value, err := validateTokenValue(key, raw)
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, nil
}
