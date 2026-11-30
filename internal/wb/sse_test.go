package wb

import (
	"strings"
	"testing"
)

// Two parallel tool calls whose deltas omit "index" (several OpenAI-compatible
// gateways do that) must stay separate. The old code put every fragment in slot
// 0, producing one call named "list_dirread_file" with invalid JSON arguments.
func TestSSEToolCallsWithoutIndexStaySeparate(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"tool_calls":[{"id":"call_a","function":{"name":"list_dir","arguments":"{\"path\":\"/tmp\"}"}},{"id":"call_b","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
		`data: [DONE]`,
	}, "\n")

	res, err := ParseSSECompletion(sse)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d: %+v", len(res.ToolCalls), res.ToolCalls)
	}
	if res.ToolCalls[0].ID != "call_a" || res.ToolCalls[0].Name != "list_dir" || res.ToolCalls[0].Arguments != `{"path":"/tmp"}` {
		t.Fatalf("first call mangled: %+v", res.ToolCalls[0])
	}
	if res.ToolCalls[1].ID != "call_b" || res.ToolCalls[1].Name != "read_file" || res.ToolCalls[1].Arguments != `{"path":"a.txt"}` {
		t.Fatalf("second call mangled: %+v", res.ToolCalls[1])
	}
}

// Fragments that carry no index and no id continue the call being streamed.
func TestSSEToolCallFragmentsWithoutIndexContinueLastCall(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"\"a.txt\"}"}}]}}]}`,
		`data: [DONE]`,
	}, "\n")

	res, err := ParseSSECompletion(sse)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %+v", res.ToolCalls)
	}
	if res.ToolCalls[0].Arguments != `{"path":"a.txt"}` {
		t.Fatalf("fragment not appended: %+v", res.ToolCalls[0])
	}
}

// A 200 response whose body is an error envelope used to be parsed as an empty
// completion, so the user saw "the model said nothing" instead of the reason.
func TestSSEErrorEnvelopeInSuccessfulBodyIsReported(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"quota exceeded"}}`,
		`{"code":11128,"msg":"unapproved channel"}`,
	} {
		res, err := ParseSSECompletion(body)
		if err == nil {
			t.Fatalf("expected an error for body %s, got %+v", body, res)
		}
		if !strings.Contains(err.Error(), "quota exceeded") && !strings.Contains(err.Error(), "unapproved channel") {
			t.Fatalf("error should carry the server message, got %v", err)
		}
	}
}

// A gateway HTML page (or truncated JSON) must surface as an error, not silence.
func TestSSENonSSEBodyIsReported(t *testing.T) {
	body := "<html><body>502 Bad Gateway</body></html>"
	if _, err := ParseSSECompletion(body); err == nil {
		t.Fatal("expected an error for an HTML body")
	}
	truncated := `{"choices":[{"message":{"content":"hel`
	if _, err := ParseSSECompletion(truncated); err == nil {
		t.Fatal("expected an error for truncated JSON")
	}
}

// A stream that legitimately carries no content stays a valid empty completion.
func TestSSEStreamWithoutContentIsNotAnError(t *testing.T) {
	res, err := ParseSSECompletion("data: [DONE]\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Text != "" || len(res.ToolCalls) != 0 {
		t.Fatalf("unexpected completion: %+v", res)
	}
}
