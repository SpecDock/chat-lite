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
	"fontFamily",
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
	"fontFamily":              "全局字体栈：统一应用于全站所有文字（侧边栏、顶栏与邮箱、输入框、按钮、弹窗、消息正文、标题、代码块等），修改这一项即可统一更换全部字体；首个字体必须是免费开源字体，可用逗号追加回退字体",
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
	// DefaultFontFamily 是三套内置主题共用的全局字体栈：拉丁字符使用 Inter，中文回退到常见系统无衬线字体。
	DefaultFontFamily = `Inter, "Noto Sans SC", "PingFang SC", "Microsoft YaHei", ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif`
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
				"fontFamily":              DefaultFontFamily,
			},
		},
		{
			ID: BuiltinLightID, Name: "标准浅色", Scheme: "light", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":                   "#ffffff",
				"raised":                  "#ffffff",
				"field":                   "#f4f4f5",
				"ink":                     "#09090b",
				"inkSoft":                 "#71717a",
				"hairline":                "#e4e4e7",
				"fieldLine":               "#d4d4d8",
				"primary":                 "#18181b",
				"primaryDeep":             "#09090b",
				"primaryForeground":       "#fafafa",
				"primarySoft":             "rgba(24, 24, 27, 0.08)",
				"washRest":                "rgba(9, 9, 11, 0.03)",
				"washHover":               "rgba(9, 9, 11, 0.06)",
				"ring":                    "rgba(24, 24, 27, 0.35)",
				"secondary":               "#f4f4f5",
				"secondaryForeground":     "#18181b",
				"accent":                  "#eff6ff",
				"accentForeground":        "#1d4ed8",
				"destructive":             "#dc2626",
				"destructiveText":         "#b91c1c",
				"warning":                 "#fef3c7",
				"warningForeground":       "#78350f",
				"warningText":             "#b45309",
				"mediaDim":                "rgba(9, 9, 11, 0.55)",
				"avatarBackdrop":          "#f4f4f5",
				"radius":                  "0.5rem",
				"sidebar":                 "#fafafa",
				"sidebarForeground":       "#18181b",
				"sidebarForegroundMuted":  "#71717a",
				"sidebarBorder":           "rgba(9, 9, 11, 0.1)",
				"sidebarItem":             "transparent",
				"sidebarItemHover":        "#f4f4f5",
				"sidebarItemActive":       "#e4e4e7",
				"sidebarAccent":           "#18181b",
				"sidebarAccentForeground": "#fafafa",
				"topbar":                  "rgba(255, 255, 255, 0.92)",
				"topbarForeground":        "#09090b",
				"topbarMuted":             "#71717a",
				"assistantBubble":         "rgba(244, 244, 245, 0.85)",
				"userBubble":              "#18181b",
				"userBubbleForeground":    "#fafafa",
				"overlay":                 "rgba(9, 9, 11, 0.4)",
				"success":                 "#16a34a",
				"link":                    "#2563eb",
				"codeBackground":          "#f4f4f5",
				"codeForeground":          "#18181b",
				"fontFamily":              DefaultFontFamily,
			},
		},
		{
			ID: BuiltinDarkID, Name: "标准深色", Scheme: "dark", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":                   "#09090b",
				"raised":                  "#18181b",
				"field":                   "#27272a",
				"ink":                     "#fafafa",
				"inkSoft":                 "#a1a1aa",
				"hairline":                "rgba(250, 250, 250, 0.12)",
				"fieldLine":               "#3f3f46",
				"primary":                 "#fafafa",
				"primaryDeep":             "#e4e4e7",
				"primaryForeground":       "#18181b",
				"primarySoft":             "rgba(250, 250, 250, 0.1)",
				"washRest":                "rgba(250, 250, 250, 0.05)",
				"washHover":               "rgba(250, 250, 250, 0.09)",
				"ring":                    "rgba(250, 250, 250, 0.4)",
				"secondary":               "#27272a",
				"secondaryForeground":     "#fafafa",
				"accent":                  "#172554",
				"accentForeground":        "#bfdbfe",
				"destructive":             "#ef4444",
				"destructiveText":         "#fca5a5",
				"warning":                 "#422006",
				"warningForeground":       "#fde68a",
				"warningText":             "#fbbf24",
				"mediaDim":                "rgba(0, 0, 0, 0.72)",
				"avatarBackdrop":          "#27272a",
				"radius":                  "0.5rem",
				"sidebar":                 "#09090b",
				"sidebarForeground":       "#fafafa",
				"sidebarForegroundMuted":  "#a1a1aa",
				"sidebarBorder":           "rgba(250, 250, 250, 0.12)",
				"sidebarItem":             "transparent",
				"sidebarItemHover":        "#18181b",
				"sidebarItemActive":       "#27272a",
				"sidebarAccent":           "#fafafa",
				"sidebarAccentForeground": "#09090b",
				"topbar":                  "rgba(9, 9, 11, 0.92)",
				"topbarForeground":        "#fafafa",
				"topbarMuted":             "#a1a1aa",
				"assistantBubble":         "rgba(24, 24, 27, 0.85)",
				"userBubble":              "#fafafa",
				"userBubbleForeground":    "#09090b",
				"overlay":                 "rgba(0, 0, 0, 0.7)",
				"success":                 "#22c55e",
				"link":                    "#60a5fa",
				"codeBackground":          "#18181b",
				"codeForeground":          "#fafafa",
				"fontFamily":              DefaultFontFamily,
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
	return key == "fontFamily"
}

// legacyFontKeys 兼容旧版主题 JSON 的字体字段；现在统一映射到全局 fontFamily。
var legacyFontKeys = []string{"fontFamily", "fontBody", "fontDisplay", "fontCode"}

func isLegacyFontKey(key string) bool {
	for _, candidate := range legacyFontKeys {
		if key == candidate {
			return true
		}
	}
	return false
}

// normalizeThemeTokens 先统一处理字体字段（fontFamily 优先，其次兼容旧 fontBody/fontDisplay/fontCode），
// 再校验并返回其余 token。这样旧主题导入/更新时不会因为旧字体字段报错，也不会让多个字体字段各改各的。
func normalizeThemeTokens(tokens map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(tokens))
	for _, key := range legacyFontKeys {
		raw, ok := tokens[key]
		if !ok {
			continue
		}
		value, err := validateTokenValue("fontFamily", raw)
		if err != nil {
			return nil, err
		}
		out["fontFamily"] = value
		break
	}
	for key, raw := range tokens {
		if isLegacyFontKey(key) {
			continue
		}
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
			return "", fmt.Errorf("token %s 必须使用免费开源字体作为首选字体（Google Fonts 免费开源字体，如 Noto Sans SC、Noto Serif SC、Inter、ZCOOL KuaiLe 等），可用逗号追加回退字体", key)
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
	parsed, err := normalizeThemeTokens(tokens)
	if err != nil {
		return "", "", nil, err
	}
	for key, value := range parsed {
		normalized[key] = value
	}
	return name, scheme, normalized, nil
}

// ValidatePartialTokens 校验局部 tokens（用于 theme_update），返回规范化后的字段。
func ValidatePartialTokens(tokens map[string]string) (map[string]string, error) {
	return normalizeThemeTokens(tokens)
}
