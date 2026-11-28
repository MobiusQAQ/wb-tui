package wb

import (
	"slices"
	"strings"
	"sync"
)

var EffortLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}
var defaultPicker = []string{"low", "medium", "high", "xhigh"}

var EffortLabels = map[string]string{
	"minimal": "极简",
	"low":     "低",
	"medium":  "中",
	"high":    "高",
	"xhigh":   "很高",
	"max":     "最高",
	"off":     "关闭",
}

type EffortChoice struct {
	Value string
	Name  string
}

type effortProfile struct {
	noReason      bool
	defaultEffort string
	efforts       []string
	onlyReasoning bool
}

var staticProfiles = map[string]effortProfile{
	"auto":                {noReason: true},
	"deepseek-v3-2-volc":  {defaultEffort: "medium", onlyReasoning: true},
	"deepseek-v4-flash":   {defaultEffort: "high", onlyReasoning: true},
	"deepseek-v4.1-flash": {defaultEffort: "high", onlyReasoning: true},
	"deepseek-v4-pro":     {defaultEffort: "high", onlyReasoning: true},
	"glm-5.3":             {defaultEffort: "medium", onlyReasoning: true},
	"glm-5.3-flash":       {defaultEffort: "high", efforts: []string{"low", "high", "max"}, onlyReasoning: true},
	"glm-5.3-flashx":      {defaultEffort: "high", efforts: []string{"low", "high", "max"}, onlyReasoning: true},
	"kimi-k2.5":           {defaultEffort: "medium", onlyReasoning: true},
	"kimi-k2.8-preview":   {defaultEffort: "high", efforts: []string{"low", "high", "max"}, onlyReasoning: true},
	"minimax-m3-pay":      {defaultEffort: "medium", onlyReasoning: true},
	"hy4-preview":         {defaultEffort: "high", efforts: []string{"high"}, onlyReasoning: true},
	"hy4-preview-x":       {defaultEffort: "high", efforts: []string{"high"}, onlyReasoning: true},
	"fast-model":          {defaultEffort: "medium", onlyReasoning: true},
	"balanced-model":      {defaultEffort: "medium", onlyReasoning: true},
	"deep-model":          {defaultEffort: "medium", onlyReasoning: true},
}

var offTaken = map[string]bool{
	"deepseek-v4.1-flash":    true,
	"deepseek-v4.1-flash-sg": true,
}

var (
	profilesMu      sync.RWMutex
	runtimeProfiles = map[string]effortProfile{}
)

func ParseEffort(value string) (string, bool) {
	text := strings.ToLower(strings.TrimSpace(value))
	if text == "" {
		return "", true
	}
	if text == "off" || text == "disabled" || text == "none" {
		return "off", true
	}
	if slices.Contains(EffortLevels, text) {
		return text, true
	}
	return "", false
}

func InstallModelProfiles(models []ModelInfo) {
	profilesMu.Lock()
	defer profilesMu.Unlock()
	runtimeProfiles = make(map[string]effortProfile, len(models))
	for _, m := range models {
		if m.ID == "" {
			continue
		}
		runtimeProfiles[m.ID] = profileFromRemote(m)
	}
}

func profileFromRemote(m ModelInfo) effortProfile {
	if !m.SupportsReasoning && m.Reasoning == nil {
		return effortProfile{noReason: true}
	}
	var listed []string
	var def string
	onlyReasoning := m.OnlyReasoning
	if m.Reasoning != nil {
		for _, lvl := range m.Reasoning.SupportedEfforts {
			if slices.Contains(EffortLevels, lvl) {
				listed = append(listed, lvl)
			}
		}
		if slices.Contains(EffortLevels, m.Reasoning.DefaultEffort) {
			def = m.Reasoning.DefaultEffort
		} else if slices.Contains(EffortLevels, m.Reasoning.Effort) {
			def = m.Reasoning.Effort
		}
		if m.Reasoning.CanDisableThinking != nil && !*m.Reasoning.CanDisableThinking {
			onlyReasoning = true
		}
	}
	return effortProfile{
		defaultEffort: def,
		efforts:       listed,
		onlyReasoning: onlyReasoning,
	}
}

func profileOf(modelID string) (effortProfile, bool) {
	profilesMu.RLock()
	if p, ok := runtimeProfiles[modelID]; ok {
		profilesMu.RUnlock()
		return p, true
	}
	profilesMu.RUnlock()
	if p, ok := staticProfiles[modelID]; ok {
		return p, true
	}
	return effortProfile{}, false
}

func EffortChoices(modelID string) []EffortChoice {
	p, ok := profileOf(modelID)
	if ok && p.noReason {
		return nil
	}
	levels := defaultPicker
	if ok && len(p.efforts) > 0 {
		levels = p.efforts
	}
	var choices []EffortChoice
	for _, lvl := range levels {
		if !slices.Contains(EffortLevels, lvl) {
			continue
		}
		name := EffortLabels[lvl]
		if name == "" {
			name = lvl
		}
		choices = append(choices, EffortChoice{Value: lvl, Name: name})
	}
	if ok && p.onlyReasoning && !offTaken[modelID] {
		return choices
	}
	choices = append(choices, EffortChoice{Value: "off", Name: EffortLabels["off"]})
	return choices
}

func DefaultEffort(modelID string) string {
	p, ok := profileOf(modelID)
	if ok && p.noReason {
		return ""
	}
	choices := EffortChoices(modelID)
	if len(choices) == 0 {
		return ""
	}
	if ok && p.defaultEffort != "" {
		for _, c := range choices {
			if c.Value == p.defaultEffort {
				return p.defaultEffort
			}
		}
	}
	for _, c := range choices {
		if c.Value == "medium" {
			return "medium"
		}
	}
	for _, c := range choices {
		if c.Value != "off" {
			return c.Value
		}
	}
	return ""
}

func ResolveEffort(modelID, requested string) (string, string) {
	choices := EffortChoices(modelID)
	if len(choices) == 0 {
		if requested != "" {
			return "", "模型 " + modelID + " 不支持思考等级"
		}
		return "", ""
	}
	if requested == "" {
		return DefaultEffort(modelID), ""
	}
	for _, c := range choices {
		if c.Value == requested {
			return requested, ""
		}
	}
	allowed := make([]string, 0, len(choices))
	for _, c := range choices {
		allowed = append(allowed, c.Value)
	}
	return "", "模型 " + modelID + " 的思考等级只能是 " + strings.Join(allowed, ", ")
}

func ReconcileEffort(modelID, current string) string {
	choices := EffortChoices(modelID)
	if len(choices) == 0 {
		return ""
	}
	if current != "" {
		for _, c := range choices {
			if c.Value == current {
				return current
			}
		}
	}
	return DefaultEffort(modelID)
}

func ApplyReasoning(payload map[string]any, effort string) {
	if effort == "" {
		return
	}
	if effort == "off" {
		payload["reasoning_effort"] = "none"
		delete(payload, "reasoning")
		return
	}
	payload["reasoning_effort"] = effort
	payload["reasoning"] = map[string]any{
		"effort":  effort,
		"summary": "auto",
	}
}
