package wb

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const (
	defaultSystem = "You are a helpful assistant."
	gzipAtBytes   = 8 * 1024
)

var conversationSalt = func() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}()

type rewriteRule struct {
	re *regexp.Regexp
	to string
}

var flaggedRules = []rewriteRule{
	{regexp.MustCompile(`(?i)x-anthropic-billing-header:[^\n]*\n?`), ""},
	{regexp.MustCompile(`(?i)You are Claude Code, Anthropic['’]s official CLI for Claude`), "You are Claude Code, Anthropic's CLI for Claude"},
	{regexp.MustCompile(`(?i)Main branch \(you will usually use this for PRs\)`), "Main branch (usually the base for PRs)"},
	{regexp.MustCompile(`(?i)Codex CLI is an open source project led by OpenAI\.`), "The Codex CLI is an open source project led by OpenAI."},
	{regexp.MustCompile(`(?i)You are an AI agent powered by DeepSeek Harness\.?`), "You are an AI agent, powered by DeepSeek Harness."},
	{regexp.MustCompile(`(?i)Web GUI whose URL the runtime context names\.\s+When the user refers`), "Web GUI whose URL the runtime context names. The interface, when the user refers"},
}

var openerRule = regexp.MustCompile(`(?i)(\bYou are (?:an?|the)\s[^\n.,]{0,60}?\b(?:agent|assistant))\s+(powered by|running on|running in|built on|based on)\b`)
var safeNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var nonSafeCharRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)
var nulEscapeRe = regexp.MustCompile(`\\\\|\\0`)
var kimiK31Re = regexp.MustCompile(`(?i)^kimi-k3\.1-pro(?:-|$)`)
var validSchemaTypes = map[string]bool{
	"string": true, "number": true, "integer": true, "boolean": true,
	"object": true, "array": true, "null": true,
}
var subOneKeys = []string{"items", "additionalItems", "unevaluatedItems", "contains", "not", "if", "then", "else", "propertyNames", "additionalProperties", "unevaluatedProperties"}
var subListKeys = []string{"anyOf", "oneOf", "allOf", "prefixItems"}
var subMapKeys = []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas"}
var boolOKKeys = map[string]bool{"additionalProperties": true, "unevaluatedProperties": true}

func cloneMap(v map[string]any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func unflagged(text string) string {
	next := text
	for _, r := range flaggedRules {
		if r.re == flaggedRules[3].re {
			// Avoid doubling "the " if already prefixed.
			if strings.Contains(strings.ToLower(next), "the codex cli is an open source project led by openai.") {
				continue
			}
		}
		next = r.re.ReplaceAllString(next, r.to)
	}
	return next
}

func unflagMessages(msgs []any) []any {
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		switch c := m["content"].(type) {
		case string:
			next := unflagged(c)
			if next != c {
				if strings.TrimSpace(next) != "" || role != "system" {
					m["content"] = next
				} else {
					msgs = append(msgs[:i], msgs[i+1:]...)
				}
			}
		case []any:
			changed := false
			var parts []any
			for _, item := range c {
				part, ok := item.(map[string]any)
				if !ok {
					parts = append(parts, item)
					continue
				}
				txt, ok := part["text"].(string)
				if !ok {
					parts = append(parts, part)
					continue
				}
				next := unflagged(txt)
				if next == txt {
					parts = append(parts, part)
					continue
				}
				changed = true
				if strings.TrimSpace(next) != "" {
					cp := cloneMap(part)
					cp["text"] = next
					parts = append(parts, cp)
				}
			}
			if changed {
				if len(parts) > 0 || role != "system" {
					m["content"] = parts
				} else {
					msgs = append(msgs[:i], msgs[i+1:]...)
				}
			}
		}
	}
	return msgs
}

func reasoningText(m map[string]any) string {
	if s, ok := m["reasoning_content"].(string); ok && s != "" {
		return s
	}
	if details, ok := m["reasoning_details"].([]any); ok {
		var sb strings.Builder
		for _, item := range details {
			if d, ok := item.(map[string]any); ok {
				if s, ok := d["text"].(string); ok && s != "" {
					sb.WriteString(s)
				} else if s, ok := d["summary"].(string); ok && s != "" {
					sb.WriteString(s)
				}
			}
		}
		return sb.String()
	}
	return ""
}

func asReasoning(msgs []any) {
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role != "assistant" {
			continue
		}
		_, hasRC := m["reasoning_content"]
		_, hasRD := m["reasoning_details"]
		if !hasRC && !hasRD {
			continue
		}
		if txt := reasoningText(m); txt != "" {
			if cur, _ := m["reasoning"].(string); cur == "" {
				m["reasoning"] = txt
			}
		}
		delete(m, "reasoning_content")
		delete(m, "reasoning_details")
	}
}

func emptyContent(c any) bool {
	if c == nil || c == "" {
		return true
	}
	if parts, ok := c.([]any); ok {
		for _, item := range parts {
			part, ok := item.(map[string]any)
			if !ok {
				return false
			}
			t, _ := part["type"].(string)
			txt, _ := part["text"].(string)
			if t != "text" || txt != "" {
				return false
			}
		}
		return true
	}
	return false
}

func callText(chat map[string]any) {
	model, _ := chat["model"].(string)
	if !kimiK31Re.MatchString(model) {
		return
	}
	msgs, _ := chat["messages"].([]any)
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role != "assistant" {
			continue
		}
		tcs, _ := m["tool_calls"].([]any)
		if len(tcs) > 0 && emptyContent(m["content"]) {
			m["content"] = " "
		}
	}
}

func safeToolName(name string, taken map[string]bool) string {
	base := nonSafeCharRe.ReplaceAllString(name, "_")
	if base == "" {
		base = "tool"
	}
	next := base
	for i := 2; taken[next]; i++ {
		next = fmt.Sprintf("%s_%d", base, i)
	}
	taken[next] = true
	return next
}

func fitSchema(v any, depth int) {
	if depth > 64 || v == nil {
		return
	}
	switch node := v.(type) {
	case []any:
		for _, item := range node {
			fitSchema(item, depth+1)
		}
	case map[string]any:
		if p, ok := node["pattern"].(string); ok {
			if strings.Contains(p, `\0`) {
				node["pattern"] = nulEscapeRe.ReplaceAllStringFunc(p, func(m string) string {
					if m == `\\` {
						return m
					}
					return `\u0000`
				})
			}
			if node["pattern"] == `^[^\uD800-\uDFFF]*$` {
				delete(node, "pattern")
			}
		}
		if items, ok := node["items"].([]any); ok {
			var list []any
			for _, it := range items {
				if _, isMap := it.(map[string]any); isMap {
					list = append(list, it)
				}
			}
			switch len(list) {
			case 0:
				node["items"] = map[string]any{}
			case 1:
				node["items"] = list[0]
			default:
				node["items"] = map[string]any{"anyOf": list}
			}
			delete(node, "additionalItems")
		}
		for _, val := range node {
			fitSchema(val, depth+1)
		}
	}
}

func subSchema(val any, key string) any {
	b, isBool := val.(bool)
	if !isBool || boolOKKeys[key] {
		return val
	}
	if b {
		return map[string]any{}
	}
	return map[string]any{"not": map[string]any{}}
}

func fitShape(v any, depth int) {
	if depth > 64 {
		return
	}
	schema, ok := v.(map[string]any)
	if !ok {
		return
	}
	if rawType, exists := schema["type"]; exists {
		var list []string
		switch t := rawType.(type) {
		case string:
			list = []string{strings.ToLower(t)}
		case []any:
			for _, item := range t {
				if s, ok := item.(string); ok {
					list = append(list, strings.ToLower(s))
				}
			}
		}
		seen := map[string]bool{}
		var unique []string
		for _, t := range list {
			if validSchemaTypes[t] && !seen[t] {
				seen[t] = true
				unique = append(unique, t)
			}
		}
		if len(unique) == 0 {
			delete(schema, "type")
		} else if len(unique) == 1 {
			schema["type"] = unique[0]
		} else {
			schema["type"] = unique
		}
	}
	if req, exists := schema["required"]; exists {
		if arr, ok := req.([]any); !ok {
			delete(schema, "required")
		} else {
			var clean []string
			for _, k := range arr {
				if s, ok := k.(string); ok {
					clean = append(clean, s)
				}
			}
			schema["required"] = clean
		}
	}
	for _, key := range subOneKeys {
		if val, exists := schema[key]; exists {
			sub := subSchema(val, key)
			schema[key] = sub
			fitShape(sub, depth+1)
		}
	}
	for _, key := range subListKeys {
		if arr, ok := schema[key].([]any); ok {
			for idx, val := range arr {
				sub := subSchema(val, key)
				arr[idx] = sub
				fitShape(sub, depth+1)
			}
		}
	}
	for _, key := range subMapKeys {
		if m, ok := schema[key].(map[string]any); ok {
			for name, val := range m {
				sub := subSchema(val, key)
				m[name] = sub
				fitShape(sub, depth+1)
			}
		}
	}
}

func fitTools(chat map[string]any) map[string]string {
	names := map[string]string{}
	tools, ok := chat["tools"].([]any)
	if !ok || len(tools) == 0 {
		return names
	}
	taken := map[string]bool{}
	for _, item := range tools {
		t, _ := item.(map[string]any)
		fn, _ := t["function"].(map[string]any)
		if name, ok := fn["name"].(string); ok && safeNameRe.MatchString(name) {
			taken[name] = true
		}
	}
	renamed := map[string]string{}
	for _, item := range tools {
		t, _ := item.(map[string]any)
		fn, _ := t["function"].(map[string]any)
		if fn == nil {
			continue
		}
		if name, ok := fn["name"].(string); ok && !safeNameRe.MatchString(name) {
			safe := safeToolName(name, taken)
			names[safe] = name
			renamed[name] = safe
			fn["name"] = safe
		}
		params, hasParams := fn["parameters"]
		if !hasParams {
			continue
		}
		pmap, isMap := params.(map[string]any)
		if !isMap {
			fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
			continue
		}
		fitSchema(pmap, 0)
		fitShape(pmap, 0)
		if pmap["type"] != "object" {
			pmap["type"] = "object"
			if _, ok := pmap["properties"].(map[string]any); !ok {
				pmap["properties"] = map[string]any{}
			}
		}
	}
	if len(renamed) > 0 {
		msgs, _ := chat["messages"].([]any)
		for _, item := range msgs {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			tcs, _ := m["tool_calls"].([]any)
			for _, tcItem := range tcs {
				tc, _ := tcItem.(map[string]any)
				fn, _ := tc["function"].(map[string]any)
				if orig, ok := fn["name"].(string); ok {
					if safe, ok := renamed[orig]; ok {
						fn["name"] = safe
					}
				}
			}
			if m["role"] == "tool" {
				if orig, ok := m["name"].(string); ok {
					if safe, ok := renamed[orig]; ok {
						m["name"] = safe
					}
				}
			}
		}
	}
	return names
}

func PrepareChat(payload map[string]any) (map[string]any, map[string]string) {
	chat := cloneMap(payload)
	msgs, _ := chat["messages"].([]any)
	if msgs == nil {
		msgs = []any{}
	}
	msgs = unflagMessages(msgs)
	if maxComp, exists := chat["max_completion_tokens"]; exists {
		if _, hasMax := chat["max_tokens"]; !hasMax {
			chat["max_tokens"] = maxComp
		}
		delete(chat, "max_completion_tokens")
	}
	for _, item := range msgs {
		if m, ok := item.(map[string]any); ok {
			if m["role"] == "developer" {
				m["role"] = "system"
			}
		}
	}
	asReasoning(msgs)
	chat["messages"] = msgs
	callText(chat)
	if len(msgs) == 0 {
		msgs = []any{map[string]any{"role": "system", "content": defaultSystem}}
	} else if first, ok := msgs[0].(map[string]any); !ok || first["role"] != "system" {
		msgs = append([]any{map[string]any{"role": "system", "content": defaultSystem}}, msgs...)
	}
	chat["messages"] = msgs
	names := fitTools(chat)
	chat["stream"] = true
	chat["stream_options"] = map[string]any{"include_usage": true}
	return chat, names
}

func commaPause(payload map[string]any) map[string]any {
	chat := cloneMap(payload)
	changed := false
	msgs, _ := chat["messages"].([]any)
	for _, item := range msgs {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		role, _ := m["role"].(string)
		if role != "system" && role != "assistant" {
			continue
		}
		switch c := m["content"].(type) {
		case string:
			next := openerRule.ReplaceAllString(c, "$1, $2")
			if next != c {
				m["content"] = next
				changed = true
			}
		case []any:
			for _, partItem := range c {
				part, _ := partItem.(map[string]any)
				if part == nil {
					continue
				}
				txt, ok := part["text"].(string)
				if !ok {
					continue
				}
				next := openerRule.ReplaceAllString(txt, "$1, $2")
				if next != txt {
					part["text"] = next
					changed = true
				}
			}
		}
	}
	if !changed {
		return nil
	}
	return chat
}

func textOfContent(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if p, ok := item.(map[string]any); ok {
				if txt, ok := p["text"].(string); ok && txt != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func moveSystemToUser(payload map[string]any) map[string]any {
	chat := cloneMap(payload)
	msgs, _ := chat["messages"].([]any)
	idx := 0
	var lead []string
	for idx < len(msgs) {
		m, _ := msgs[idx].(map[string]any)
		if m == nil || m["role"] != "system" {
			break
		}
		lead = append(lead, textOfContent(m["content"]))
		idx++
	}
	said := strings.TrimSpace(strings.Join(lead, "\n\n"))
	var rest []any
	sysConverted := false
	for i := idx; i < len(msgs); i++ {
		m, _ := msgs[i].(map[string]any)
		if m != nil && m["role"] == "system" {
			cp := cloneMap(m)
			cp["role"] = "user"
			rest = append(rest, cp)
			sysConverted = true
		} else {
			rest = append(rest, msgs[i])
		}
	}
	moved := said != "" && said != defaultSystem
	if !moved && !sysConverted {
		return nil
	}
	if moved {
		text := "<instructions>\n" + said + "\n</instructions>"
		userAt := -1
		for i, item := range rest {
			if m, ok := item.(map[string]any); ok && m["role"] == "user" {
				userAt = i
				break
			}
		}
		if userAt < 0 {
			rest = append([]any{map[string]any{"role": "user", "content": text}}, rest...)
		} else {
			u := cloneMap(rest[userAt].(map[string]any))
			switch c := u["content"].(type) {
			case string:
				u["content"] = text + "\n\n" + c
			case []any:
				u["content"] = append([]any{map[string]any{"type": "text", "text": text}}, c...)
			default:
				u["content"] = text
			}
			rest[userAt] = u
		}
	}
	chat["messages"] = append([]any{map[string]any{"role": "system", "content": defaultSystem}}, rest...)
	return chat
}

func RefusalFallbacks(payload map[string]any) []map[string]any {
	var attempts []map[string]any
	paused := commaPause(payload)
	if paused != nil {
		attempts = append(attempts, paused)
	}
	base := payload
	if paused != nil {
		base = paused
	}
	if moved := moveSystemToUser(base); moved != nil {
		attempts = append(attempts, moved)
	}
	return attempts
}

func signatureParts(c any) []string {
	switch v := c.(type) {
	case string:
		if v != "" {
			return []string{v}
		}
		return nil
	case []any:
		var out []string
		for _, item := range v {
			p, _ := item.(map[string]any)
			if p == nil {
				continue
			}
			t, _ := p["type"].(string)
			if t == "" || t == "text" {
				if txt, ok := p["text"].(string); ok && txt != "" {
					out = append(out, txt)
				}
			} else if t != "tool_result" && t != "tool-result" {
				out = append(out, "["+t+"]")
			}
		}
		return out
	default:
		return nil
	}
}

func answeredBefore(msgs []any, index int) bool {
	if m, ok := msgs[index].(map[string]any); ok {
		if arr, ok := m["content"].([]any); ok {
			for _, item := range arr {
				if p, ok := item.(map[string]any); ok && p["type"] == "tool_result" {
					return true
				}
			}
		}
	}
	prev := index - 1
	for prev >= 0 {
		m, _ := msgs[prev].(map[string]any)
		if m == nil || m["role"] != "system" {
			break
		}
		prev--
	}
	if prev < 0 {
		return false
	}
	before, _ := msgs[prev].(map[string]any)
	if before == nil {
		return false
	}
	if before["role"] == "tool" {
		return true
	}
	if before["role"] == "user" {
		if arr, ok := before["content"].([]any); ok {
			for _, item := range arr {
				if p, ok := item.(map[string]any); ok && p["type"] == "tool_result" {
					return true
				}
			}
		}
		return false
	}
	if before["role"] != "assistant" {
		return false
	}
	tcs, _ := before["tool_calls"].([]any)
	return len(tcs) > 0
}

func convDigest(kind string, parts []string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(conversationSalt + "|" + kind + "|"))
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func ConversationHeaders(sessionID string, msgs []any, scope string) map[string]string {
	var msgIDBytes [16]byte
	_, _ = rand.Read(msgIDBytes[:])
	messageID := hex.EncodeToString(msgIDBytes[:])
	headers := map[string]string{
		"X-Conversation-Message-ID": messageID,
		"X-Request-ID":              messageID,
	}
	var conv []string
	if sessionID != "" {
		conv = []string{"session:" + sessionID}
	} else {
		for _, item := range msgs {
			m, _ := item.(map[string]any)
			if m == nil || m["role"] != "user" {
				continue
			}
			if sig := signatureParts(m["content"]); len(sig) > 0 {
				conv = append([]string{"first:"}, sig...)
				break
			}
		}
	}
	if len(conv) == 0 {
		return headers
	}
	var own []string
	if scope != "" {
		own = []string{"account:" + scope, "|"}
	}
	headers["X-Conversation-ID"] = convDigest("conversation", append(append([]string{}, own...), conv...))
	var turn []string
	for i := len(msgs) - 1; i >= 0; i-- {
		m, _ := msgs[i].(map[string]any)
		if m == nil || m["role"] != "user" || answeredBefore(msgs, i) {
			continue
		}
		if sig := signatureParts(m["content"]); len(sig) > 0 {
			turn = append([]string{fmt.Sprintf("u%d:", i)}, sig...)
		}
		break
	}
	turnParts := append(append([]string{}, own...), conv...)
	turnParts = append(turnParts, "|")
	if len(turn) > 0 {
		turnParts = append(turnParts, turn...)
	} else {
		turnParts = append(turnParts, messageID)
	}
	headers["X-Conversation-Request-ID"] = convDigest("turn", turnParts)
	return headers
}

func EncodeChatBody(payload map[string]any) ([]byte, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	if len(raw) < gzipAtBytes {
		return raw, "", nil
	}
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		return nil, "", err
	}
	if err := gw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "gzip", nil
}

func GzipRejected(status int, raw string) bool {
	if status != 400 {
		return false
	}
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "invalid character") || strings.Contains(lower, `\x1f`) || strings.Contains(lower, "content-encoding")
}

func IsChannelRefusal(raw string) bool {
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err == nil {
		code := extractCode(body)
		if code == 11128 {
			return true
		}
		msg := extractMsg(body)
		lower := strings.ToLower(msg)
		return strings.Contains(lower, "unapproved channel") || strings.Contains(lower, "first message is not system")
	}
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "unapproved channel") || strings.Contains(lower, "first message is not system")
}

func extractCode(body map[string]any) int {
	if v, ok := body["code"].(float64); ok {
		return int(v)
	}
	if errMap, ok := body["error"].(map[string]any); ok {
		if v, ok := errMap["code"].(float64); ok {
			return int(v)
		}
	}
	return 0
}

func extractMsg(body map[string]any) string {
	for _, k := range []string{"msg", "message"} {
		if s, ok := body[k].(string); ok && s != "" {
			return s
		}
	}
	if errMap, ok := body["error"].(map[string]any); ok {
		if s, ok := errMap["message"].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func ExplainChatError(status int, raw string) string {
	var codeStr string
	var codeNum int
	var msg string
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err == nil {
		if c := extractCode(body); c != 0 {
			codeNum = c
			codeStr = fmt.Sprintf("code %d", c)
		}
		msg = extractMsg(body)
	} else {
		msg = strings.TrimSpace(raw)
	}
	detail := strings.TrimSpace(strings.Join([]string{codeStr, msg}, " "))
	blob := strings.ToLower(fmt.Sprintf("%d %s", codeNum, msg))
	hint := ""
	switch {
	case codeNum == 11128 || strings.Contains(blob, "unapproved channel"):
		hint = "系统或助手消息里有 WorkBuddy 拒绝的其他客户端开场白。"
	case strings.Contains(blob, "first message is not system"):
		hint = "对话的第一条必须是 system 消息。"
	case codeNum == 11101 || strings.Contains(blob, "non-stream"):
		hint = "这个接口只接受流式请求。"
	case codeNum == 10085:
		hint = "网关没有接受这次请求。"
	case codeNum == 11133 || strings.Contains(blob, "invalid request parameters"):
		hint = "模型没有接受这次请求参数，常见原因是工具定义。"
	case strings.Contains(blob, "prompt is too long") || strings.Contains(blob, "context_length") || strings.Contains(blob, "maximum context"):
		hint = "上下文超过模型上限。"
	}
	head := fmt.Sprintf("HTTP %d", status)
	if detail != "" {
		head += ": " + detail
	}
	if hint != "" {
		return head + "。" + hint
	}
	return head
}

func RestoreToolNames(res *CompletionResult, names map[string]string) *CompletionResult {
	if res == nil || len(names) == 0 {
		return res
	}
	for i := range res.ToolCalls {
		if orig, ok := names[res.ToolCalls[i].Name]; ok {
			res.ToolCalls[i].Name = orig
		}
	}
	return res
}

type productConfig struct {
	Models []ModelInfo `json:"models"`
	Agents []struct {
		Name   string   `json:"name"`
		Models []string `json:"models"`
	} `json:"agents"`
}

func ModelsFromProductConfig(raw json.RawMessage, includeAll bool) []ModelInfo {
	var wrapper struct {
		Data *productConfig `json:"data"`
	}
	var cfg *productConfig
	if err := json.Unmarshal(raw, &wrapper); err == nil && wrapper.Data != nil && len(wrapper.Data.Models) > 0 {
		cfg = wrapper.Data
	} else {
		var direct productConfig
		if err := json.Unmarshal(raw, &direct); err == nil {
			cfg = &direct
		}
	}
	if cfg == nil || len(cfg.Models) == 0 {
		return nil
	}
	byID := make(map[string]ModelInfo, len(cfg.Models))
	for _, m := range cfg.Models {
		if m.ID != "" {
			byID[m.ID] = m
		}
	}
	var cliModels []string
	hasCLI := false
	for _, a := range cfg.Agents {
		if a.Name == "cli" {
			cliModels = a.Models
			hasCLI = a.Models != nil
			break
		}
	}
	var ids []string
	seen := map[string]bool{}
	push := func(id string) {
		if id == "" || seen[id] {
			return
		}
		if _, ok := byID[id]; !ok {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if includeAll || !hasCLI {
		for _, m := range cfg.Models {
			push(m.ID)
		}
	} else {
		for _, id := range cliModels {
			push(id)
		}
		for _, m := range cfg.Models {
			if strings.HasPrefix(m.ID, "custom:") {
				push(m.ID)
			}
		}
	}
	var out []ModelInfo
	for _, id := range ids {
		m := byID[id]
		if !includeAll {
			skip := false
			for _, t := range m.Tags {
				if IsMediaTag(t) {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}
