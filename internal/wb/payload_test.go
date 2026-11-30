package wb

import "testing"

// The stored reasoning of earlier turns used to be replayed to the API on every
// request, where it is either ignored or billed as prompt. Default is now off;
// WB_SEND_HISTORY_REASONING=1 brings the old behaviour back.
func TestBuildChatPayloadOmitsHistoryReasoning(t *testing.T) {
	old := SendHistoryReasoning
	SendHistoryReasoning = false
	defer func() { SendHistoryReasoning = old }()

	opts := ChatOptions{
		Model: "deepseek-v4-flash",
		Messages: []Message{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: "hello", Reasoning: "SECRET_THOUGHTS",
				ReasoningContent: "SECRET_CONTENT"},
		},
	}
	payload := buildChatPayload(opts)
	msgs, _ := payload["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("want 2 messages, got %d", len(msgs))
	}
	entry, _ := msgs[1].(map[string]any)
	for _, k := range []string{"reasoning", "reasoning_content", "reasoning_details"} {
		if _, ok := entry[k]; ok {
			t.Fatalf("%q must not be replayed by default", k)
		}
	}
	if entry["content"] != "hello" {
		t.Fatalf("assistant content must survive, got %v", entry["content"])
	}
}

func TestBuildChatPayloadReasoningOptIn(t *testing.T) {
	old := SendHistoryReasoning
	SendHistoryReasoning = true
	defer func() { SendHistoryReasoning = old }()

	payload := buildChatPayload(ChatOptions{
		Model:    "deepseek-v4-flash",
		Messages: []Message{{Role: "assistant", Content: "hello", Reasoning: "thought"}},
	})
	msgs, _ := payload["messages"].([]any)
	entry, _ := msgs[0].(map[string]any)
	if entry["reasoning"] != "thought" {
		t.Fatalf("opt-in should replay reasoning, got %v", entry["reasoning"])
	}
}
