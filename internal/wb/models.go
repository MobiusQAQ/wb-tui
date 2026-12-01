package wb

import (
	"regexp"
	"sort"
	"strings"
)

var mediaTagRe = regexp.MustCompile(`^(?:text|image)-to-(?:image|video)$`)

var ModelAliases = map[string]string{
	// Modes
	"auto":     "auto",
	"fast":     "fast-model",
	"balanced": "balanced-model",
	"deep":     "deep-model",

	// Hunyuan
	"hy4":          "hy4",
	"hy4free":      "hy4free",
	"hy4std":       "hy4std",
	"hy4-preview":  "hy4-preview",
	"hy3":          "hy3",
	"hy3-free":     "hy3",
	"hy3-std":      "hy3-x",
	"hy3-preview":  "hy3-preview",
	"hunyuan":      "hy4",
	"hunyuan-chat": "hunyuan-chat",

	// DeepSeek
	"ds":                "deepseek-v3-2-volc",
	"deepseek":          "deepseek-v3-2-volc",
	"deepseek-v3":       "deepseek-v3-2-volc",
	"deepseek-v4":       "deepseek-v4.1-flash",
	"deepseek-v4.1":     "deepseek-v4.1-flash",
	"deepseek-v4-flash": "deepseek-v4-flash",
	"deepseek-v4-pro":   "deepseek-v4-pro",

	// GLM
	"glm":            "glm-5.3",
	"glm-5.3":        "glm-5.3",
	"glm-flash":      "glm-5.3-flash",
	"glm-5.3-flash":  "glm-5.3-flash",
	"glm-5.3-flashx": "glm-5.3-flashx",
	"glm-5.2":        "glm-5.2",
	"glm-5v":         "glm-5v-turbo",
	"glm-5v-turbo":   "glm-5v-turbo",

	// Kimi
	"kimi":          "kimi-k2.5",
	"kimi-k2.5":     "kimi-k2.5",
	"kimi-k2.6":     "kimi-k2.6",
	"kimi-k2.7":     "kimi-k2.7",
	"kimi-k2.8":     "kimi-k2.8-preview",
	"kimi-k3":       "kimi-k3-1",
	"kimi-k3-1":     "kimi-k3-1",
	"kimi-k3-2":     "kimi-k3-2",
	"kimi-pro":      "kimi-k3.1-pro",
	"kimi-k3.1-pro": "kimi-k3.1-pro",

	// MiniMax
	"minimax":            "minimax-m2.7",
	"minimax-m2.7":       "minimax-m2.7",
	"minimax-m3":         "minimax-m3-pay",
	"minimax-flash":      "minimax-m3.1-flash",
	"minimax-m3.1-flash": "minimax-m3.1-flash",

	// Other
	"mimo":           "mimo-v2.6-pro",
	"mimo-v2.6-pro":  "mimo-v2.6-pro",
	"step":           "step-5-preview",
	"step-5-preview": "step-5-preview",
	"space-bunny":    "space-bunny",
	"wb-lite":        "wb-lite",
}

// StaticModelWindows is the fallback context window per model id, used until the
// remote model list arrives. Without it a resumed session starts with the generic
// 128k default, which made compaction fire at 0.3*128k = 38k on 1M-window models
// and summarised a barely-started session ("起步阶段，尚未读取任何具体文件").
var StaticModelWindows = map[string]int{
	"deepseek-v4.1-flash": 1000000,
	"deepseek-v4-flash":   1000000,
	"deepseek-v4-pro":     1000000,
	"deepseek-v3-2-volc":  96000,
	"deepseek-v3-1-volc":  96000,
	"deepseek-v3-1":       96000,
	"deepseek-v3-1-lkeap": 96000,
	"deepseek-r1-0528":    96000,
	"hy4flash-free":       960000,
	"hy4flash":            960000,
	"hy4std":              960000,
	"hy4-preview-ctrl":    960000,
	"hy4-preview-exp":     960000,
	"hy4-preview-x":       960000,
	"glm-5.4":             1000000,
	"glm-5.3":             1000000,
	"glm-5.3-flash":       1000000,
	"glm-5.2":             1000000,
	"glm-5.0-turbo":       200000,
	"glm-4.6v":            128000,
	"glm-4.6":             168000,
	"kimi-k3-1":           1000000,
	"kimi-k3.1-pro":       1000000,
	"kimi-k2.8-preview":   1000000,
	"kimi-k2.5":           256000,
	"kimi-k2-thinking":    256000,
	"minimax-m2.5":        200000,
	"minimax-m2.7":        200000,
	"minimax-m3.1-flash":  1000000,
	"step-5-preview":      1000000,
	"mimo-v2.6-pro":       1000000,
	"claude-3.7-sonnet":   200000,
	"claude-4.0-sonnet":   200000,
}

// StaticModelWindow returns the fallback window for a model id (0 when unknown).
func StaticModelWindow(id string) int {
	if w, ok := StaticModelWindows[id]; ok {
		return w
	}
	return 0
}

func StaticModels() []ModelInfo {
	return []ModelInfo{
		{ID: "deepseek-v3-2-volc", Name: "DeepSeek V3.2", SupportsReasoning: true, SupportsToolCall: true, IsDefault: true},
		{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "deepseek-v4-flash", Name: "DeepSeek V4 Flash", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "hy4", Name: "混元 4.0", SupportsToolCall: true},
		{ID: "hy4std", Name: "混元 4.0 标准版", SupportsToolCall: true},
		{ID: "hy4-preview", Name: "混元 4.0 尝鲜版", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "glm-5.3", Name: "GLM-5.3", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "glm-5.3-flash", Name: "GLM-5.3 Flash", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "glm-5v-turbo", Name: "GLM-5v Turbo", SupportsImages: true, SupportsToolCall: true},
		{ID: "kimi-k3.1-pro", Name: "Kimi K3.1 Pro", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "kimi-k2.5", Name: "Kimi K2.5", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "kimi-k2.8-preview", Name: "Kimi K2.8 Preview", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "minimax-m3.1-flash", Name: "MiniMax M3.1 Flash", SupportsToolCall: true},
		{ID: "minimax-m3-pay", Name: "MiniMax M3", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "mimo-v2.6-pro", Name: "MiMo V2.6 Pro", SupportsToolCall: true},
		{ID: "step-5-preview", Name: "Step-5 Preview", SupportsToolCall: true},
		{ID: "auto", Name: "Auto (自动调度)", SupportsToolCall: true},
		{ID: "fast-model", Name: "Fast (快速)", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "balanced-model", Name: "Balanced (均衡)", SupportsReasoning: true, SupportsToolCall: true},
		{ID: "deep-model", Name: "Deep (深度)", SupportsReasoning: true, SupportsToolCall: true},
	}
}

func ResolveModelAlias(input string) string {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return ""
	}
	if mapped, ok := ModelAliases[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	return trimmed
}

func ReverseAliasMap() map[string][]string {
	m := make(map[string][]string)
	for alias, target := range ModelAliases {
		if alias == target {
			continue
		}
		m[target] = append(m[target], alias)
	}
	for k := range m {
		sort.Strings(m[k])
	}
	return m
}

func IsMediaTag(tag string) bool {
	return tag == "text-to-image" || mediaTagRe.MatchString(tag)
}

func IsChatModel(m ModelInfo) bool {
	if m.ID == "" {
		return false
	}
	for _, t := range m.Tags {
		if mediaTagRe.MatchString(t) {
			return false
		}
	}
	return m.SupportsToolCall
}

func AccountDefaultModel(models []ModelInfo) string {
	for _, m := range models {
		if IsChatModel(m) && m.IsDefault {
			return m.ID
		}
	}
	return ""
}
