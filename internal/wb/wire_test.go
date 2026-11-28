package wb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareChatAndRefusalFallbacks(t *testing.T) {
	payload := map[string]any{
		"model": "kimi-k3.1-pro",
		"messages": []any{
			map[string]any{"role": "developer", "content": "You are an AI agent powered by DeepSeek Harness."},
			map[string]any{"role": "user", "content": "hello"},
			map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []any{
					map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "bad.tool/name", "arguments": "{}"}},
				},
			},
		},
		"tools": []any{
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name": "bad.tool/name",
					"parameters": map[string]any{
						"type": "OBJECT",
						"properties": map[string]any{
							"flag": true,
						},
					},
				},
			},
		},
	}

	prepared, names := PrepareChat(payload)
	if prepared["stream"] != true {
		t.Fatalf("expected stream=true")
	}
	msgs := prepared["messages"].([]any)
	first := msgs[0].(map[string]any)
	if first["role"] != "system" {
		t.Fatalf("expected leading system role, got %v", first["role"])
	}
	if !strings.Contains(first["content"].(string), "AI agent, powered by") {
		t.Fatalf("expected flagged opener rewritten, got %v", first["content"])
	}
	if len(names) != 1 {
		t.Fatalf("expected 1 renamed tool, got %d", len(names))
	}
	assistant := msgs[2].(map[string]any)
	if assistant["content"] != " " {
		t.Fatalf("expected kimi-k3.1-pro empty tool-call content padded with space, got %q", assistant["content"])
	}

	fallbacks := RefusalFallbacks(prepared)
	if len(fallbacks) == 0 {
		t.Fatalf("expected at least one refusal fallback")
	}
}

func TestParseSSECompletion(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning_content":"think "}}]}`,
		`data: {"choices":[{"delta":{"reasoning_content":"more"}}]}`,
		`data: {"choices":[{"delta":{"content":"hello "}}]}`,
		`data: {"choices":[{"delta":{"content":"world"}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\"}"}}]}}]}`,
		`data: [DONE]`,
	}, "\n")

	res, err := ParseSSECompletion(sse)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Reasoning != "think more" {
		t.Fatalf("unexpected reasoning: %q", res.Reasoning)
	}
	if res.Text != "hello world" {
		t.Fatalf("unexpected text: %q", res.Text)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "read_file" || res.ToolCalls[0].Arguments != `{"path":"a.txt"}` {
		t.Fatalf("unexpected tool calls: %+v", res.ToolCalls)
	}
}

func TestSessionSaveAndLoadPrefix(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("WORKBUDDY_CLI_HOME", tmp)

	sess := &Session{
		ID:        "wb_abcdef123456",
		Cwd:       tmp,
		Model:     "deepseek-v3-2-volc",
		Effort:    "medium",
		Title:     "test session",
		Mode:      "default",
		CreatedAt: 1000,
		UpdatedAt: 2000,
		Messages: []Message{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: "hello"},
		},
	}
	if err := SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}
	loaded, err := LoadSession("wb_abcdef")
	if err != nil || loaded == nil {
		t.Fatalf("LoadSession by prefix failed: %v, %v", loaded, err)
	}
	if loaded.ID != sess.ID || len(loaded.Messages) != 2 {
		t.Fatalf("unexpected loaded session: %+v", loaded)
	}
	if latest := LatestSession(tmp); latest == nil || latest.ID != sess.ID {
		t.Fatalf("LatestSession mismatch: %+v", latest)
	}

	raw, err := os.ReadFile(filepath.Join(tmp, "sessions", sess.ID+".json"))
	if err != nil {
		t.Fatalf("read session json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
}

func TestSanitizeMessagesAndUsageAndConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("WORKBUDDY_CLI_HOME", tmp)

	// Dangling assistant tool_calls + orphan tool message
	msgs := []Message{
		{Role: "tool", ToolCallID: "orphan", Content: "bad"},
		{Role: "user", Content: "hi"},
		{
			Role: "assistant",
			ToolCalls: []ToolCall{
				{ID: "c1", Type: "function", Function: FunctionCall{Name: "read_file", Arguments: "{}"}},
				{ID: "c2", Type: "function", Function: FunctionCall{Name: "bash", Arguments: "{}"}},
			},
		},
		{Role: "tool", ToolCallID: "c1", Content: "ok"},
	}
	sanitized := SanitizeMessages(msgs)
	if len(sanitized) != 4 {
		t.Fatalf("expected 4 sanitized messages (user + assistant + 2 tool), got %d: %+v", len(sanitized), sanitized)
	}
	if sanitized[3].Role != "tool" || sanitized[3].ToolCallID != "c2" {
		t.Fatalf("expected synthetic tool result for c2, got %+v", sanitized[3])
	}

	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\ndata: [DONE]\n"
	res, err := ParseSSECompletion(sse)
	if err != nil || res.Usage == nil || res.Usage.TotalTokens != 15 {
		t.Fatalf("expected usage TotalTokens=15, got %+v (err=%v)", res.Usage, err)
	}

	show := false
	if err := SaveTUIConfig(TUIConfig{Model: "hy4", Effort: "high", ShowThinking: &show}); err != nil {
		t.Fatal(err)
	}
	loaded := LoadTUIConfig()
	if loaded.Model != "hy4" || loaded.Effort != "high" || loaded.ShowThinking == nil || *loaded.ShowThinking {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
}
