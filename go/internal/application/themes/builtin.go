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
}

var tokenKeySet = func() map[string]bool {
	out := make(map[string]bool, len(TokenKeys))
	for _, key := range TokenKeys {
		out[key] = true
	}
	return out
}()

// Tokens 是主题色板，键名与 JSON schema 完全一致。
type Tokens map[string]string

// BuiltinThemes 返回三套内置主题：默认（当前暖色）、标准浅色、标准深色。
func BuiltinThemes() []Theme {
	return []Theme{
		{
			ID: BuiltinDefaultID, Name: "默认", Scheme: "light", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":               "#faf9f5",
				"raised":              "#fffcf7",
				"field":               "#f5f0e8",
				"ink":                 "#141413",
				"inkSoft":             "#6c6a64",
				"hairline":            "#e6dfd8",
				"fieldLine":           "#ded1c4",
				"primary":             "#cc785c",
				"primaryDeep":         "#a9583e",
				"primaryForeground":   "#ffffff",
				"primarySoft":         "rgba(204, 120, 92, 0.12)",
				"washRest":            "rgba(20, 20, 19, 0.04)",
				"washHover":           "rgba(20, 20, 19, 0.07)",
				"ring":                "rgba(204, 120, 92, 0.3)",
				"secondary":           "#efe9de",
				"secondaryForeground": "#3d3d3a",
				"accent":              "#f1f8fd",
				"accentForeground":    "#1f638f",
				"destructive":         "#c64545",
				"destructiveText":     "#973932",
				"warning":             "#f7e8d8",
				"warningForeground":   "#7a4a1e",
				"warningText":         "#8a5a2b",
				"mediaDim":            "rgba(29, 23, 19, 0.42)",
				"avatarBackdrop":      "#f4ebdf",
				"radius":              "0.5rem",
			},
		},
		{
			ID: BuiltinLightID, Name: "标准浅色", Scheme: "light", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":               "oklch(0.995 0 0)",
				"raised":              "oklch(1 0 0)",
				"field":               "oklch(0.966 0 0)",
				"ink":                 "oklch(0.18 0 0)",
				"inkSoft":             "oklch(0.5 0 0)",
				"hairline":            "oklch(0.18 0 0 / 0.1)",
				"fieldLine":           "oklch(0.85 0 0)",
				"primary":             "oklch(0.22 0 0)",
				"primaryDeep":         "oklch(0.14 0 0)",
				"primaryForeground":   "oklch(0.99 0 0)",
				"primarySoft":         "oklch(0.18 0 0 / 0.1)",
				"washRest":            "oklch(0.18 0 0 / 0.04)",
				"washHover":           "oklch(0.18 0 0 / 0.07)",
				"ring":                "oklch(0.22 0 0)",
				"secondary":           "oklch(0.96 0 0)",
				"secondaryForeground": "oklch(0.2 0 0)",
				"accent":              "oklch(0.95 0.012 240)",
				"accentForeground":    "oklch(0.25 0.02 240)",
				"destructive":         "oklch(0.577 0.245 27.33)",
				"destructiveText":     "oklch(0.52 0.2 27)",
				"warning":             "oklch(0.96 0.06 85)",
				"warningForeground":   "oklch(0.33 0.08 75)",
				"warningText":         "oklch(0.52 0.17 75)",
				"mediaDim":            "transparent",
				"avatarBackdrop":      "transparent",
				"radius":              "0.5rem",
			},
		},
		{
			ID: BuiltinDarkID, Name: "标准深色", Scheme: "dark", Source: "builtin", MarketVisible: false,
			Tokens: Tokens{
				"paper":               "oklch(0.17 0.008 60)",
				"raised":              "oklch(0.215 0.01 60)",
				"field":               "oklch(0.255 0.01 60)",
				"ink":                 "oklch(0.95 0.008 60)",
				"inkSoft":             "oklch(0.72 0.012 60)",
				"hairline":            "oklch(0.95 0.008 60 / 0.14)",
				"fieldLine":           "oklch(0.4 0.012 60)",
				"primary":             "oklch(0.84 0.045 60)",
				"primaryDeep":         "oklch(0.76 0.055 55)",
				"primaryForeground":   "oklch(0.18 0.01 60)",
				"primarySoft":         "oklch(0.95 0.01 60 / 0.12)",
				"washRest":            "oklch(0.95 0.01 60 / 0.06)",
				"washHover":           "oklch(0.95 0.01 60 / 0.1)",
				"ring":                "oklch(0.84 0.045 60 / 0.55)",
				"secondary":           "oklch(0.27 0.01 60)",
				"secondaryForeground": "oklch(0.9 0.008 60)",
				"accent":              "oklch(0.29 0.02 245)",
				"accentForeground":    "oklch(0.92 0.012 230)",
				"destructive":         "oklch(0.62 0.2 25)",
				"destructiveText":     "oklch(0.77 0.14 25)",
				"warning":             "oklch(0.33 0.06 80)",
				"warningForeground":   "oklch(0.9 0.06 85)",
				"warningText":         "oklch(0.8 0.12 80)",
				"mediaDim":            "oklch(0.08 0 0 / 0.66)",
				"avatarBackdrop":      "oklch(0.3 0.012 60)",
				"radius":              "0.5rem",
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
		value := strings.TrimSpace(raw)
		if key == "radius" {
			if !radiusRE.MatchString(value) {
				return "", "", nil, fmt.Errorf("radius 必须是合法的长度值，例如 0.5rem")
			}
		} else if !validColor(value) {
			return "", "", nil, fmt.Errorf("token %s 的值不是合法颜色：%s", key, value)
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
		value := strings.TrimSpace(raw)
		if key == "radius" {
			if !radiusRE.MatchString(value) {
				return nil, fmt.Errorf("radius 必须是合法的长度值，例如 0.5rem")
			}
		} else if !validColor(value) {
			return nil, fmt.Errorf("token %s 的值不是合法颜色：%s", key, value)
		}
		out[key] = value
	}
	return out, nil
}
