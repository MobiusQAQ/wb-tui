package wb

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

type sseDeltaToolCall struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type sseMessage struct {
	Content          string             `json:"content"`
	ReasoningContent string             `json:"reasoning_content"`
	Reasoning        string             `json:"reasoning"`
	ToolCalls        []sseDeltaToolCall `json:"tool_calls"`
}

type sseUsage struct {
	PromptTokens            int `json:"prompt_tokens"`
	CompletionTokens        int `json:"completion_tokens"`
	TotalTokens             int `json:"total_tokens"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

type sseError struct {
	Message string `json:"message"`
	Msg     string `json:"msg"`
}

type sseChunk struct {
	Error   *sseError `json:"error"`
	Choices []struct {
		Delta   *sseMessage `json:"delta"`
		Message *sseMessage `json:"message"`
	} `json:"choices"`
	Usage *sseUsage `json:"usage"`
}

// rawCap bounds the non-SSE copy of the stream kept for diagnostics and for the
// "gateway answered 200 with a plain JSON body" fallback in Finish.
const rawCap = 1 << 20

type SSEAccumulator struct {
	onDelta     func(string)
	onReasoning func(string)
	text        strings.Builder
	reasoning   strings.Builder
	raw         strings.Builder
	toolCalls   map[int]*ParsedToolCall
	toolOrder   []int
	// toolIDIndex maps a tool_call id to its slot, so fragments that omit
	// "index" still land in the right entry instead of all collapsing into 0.
	toolIDIndex map[string]int
	lastToolIdx int
	sawData     bool
	usage       *UsageInfo
}

func NewSSEAccumulator(onDelta, onReasoning func(string)) *SSEAccumulator {
	return &SSEAccumulator{
		onDelta:     onDelta,
		onReasoning: onReasoning,
		toolCalls:   make(map[int]*ParsedToolCall),
		toolIDIndex: make(map[string]int),
		lastToolIdx: -1,
	}
}

func (a *SSEAccumulator) ensureToolCall(idx int) *ParsedToolCall {
	if tc, ok := a.toolCalls[idx]; ok {
		return tc
	}
	tc := &ParsedToolCall{}
	a.toolCalls[idx] = tc
	a.toolOrder = append(a.toolOrder, idx)
	return tc
}

func (a *SSEAccumulator) nextToolIndex() int {
	next := 0
	for idx := range a.toolCalls {
		if idx >= next {
			next = idx + 1
		}
	}
	return next
}

// toolIndex decides which slot a tool_call fragment belongs to.
//
// OpenAI-compatible servers always send "index", but several gateways (and some
// proxy layers) omit it. The previous code fell back to slot 0 for every
// fragment, which merged parallel calls into one entry: ids overwrote each
// other, names concatenated into "list_dirread_file" and arguments became
// invalid JSON. Resolution order: explicit index, then a slot already bound to
// the call id, then a fresh slot for a new id, then the slot of the fragment
// currently being streamed.
func (a *SSEAccumulator) toolIndex(tc sseDeltaToolCall, fallback int) int {
	if tc.Index != nil {
		return *tc.Index
	}
	if tc.ID != "" {
		if idx, ok := a.toolIDIndex[tc.ID]; ok {
			return idx
		}
		idx := a.nextToolIndex()
		a.toolIDIndex[tc.ID] = idx
		return idx
	}
	if a.lastToolIdx >= 0 {
		return a.lastToolIdx
	}
	return fallback
}

func (a *SSEAccumulator) absorbMessage(msg *sseMessage) {
	if msg == nil {
		return
	}
	if msg.Content != "" {
		a.text.WriteString(msg.Content)
		if a.onDelta != nil {
			a.onDelta(msg.Content)
		}
	}
	thought := msg.ReasoningContent
	if thought == "" {
		thought = msg.Reasoning
	}
	if thought != "" {
		a.reasoning.WriteString(thought)
		if a.onReasoning != nil {
			a.onReasoning(thought)
		}
	}
	for i, tc := range msg.ToolCalls {
		idx := a.toolIndex(tc, i)
		entry := a.ensureToolCall(idx)
		if tc.ID != "" {
			entry.ID = tc.ID
		} else if entry.ID == "" {
			entry.ID = fmt.Sprintf("call_%d", idx)
		}
		entry.Name = tc.Function.Name
		entry.Arguments = tc.Function.Arguments
		a.lastToolIdx = idx
	}
}

// sseErrorMessage pulls the most useful text out of an error envelope.
func sseErrorMessage(e *sseError, fallback string) string {
	if e == nil {
		return fallback
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Msg != "" {
		return e.Msg
	}
	return fallback
}

func snippet(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

func (a *SSEAccumulator) PushLine(line string) error {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "data:") {
		// Only non-SSE lines are kept: they are what the plain-JSON fallback in
		// Finish() needs. Copying every data: line too would double the memory
		// footprint of long answers for no benefit.
		if a.raw.Len() < rawCap {
			a.raw.WriteString(line)
			a.raw.WriteByte('\n')
		}
		return nil
	}
	a.sawData = true
	dataStr := strings.TrimSpace(trimmed[5:])
	if dataStr == "" || dataStr == "[DONE]" {
		return nil
	}
	var parsed sseChunk
	if err := json.Unmarshal([]byte(dataStr), &parsed); err != nil {
		return nil
	}
	if parsed.Error != nil {
		return fmt.Errorf("%s", sseErrorMessage(parsed.Error, dataStr))
	}
	if parsed.Usage != nil {
		u := &UsageInfo{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
			TotalTokens:      parsed.Usage.TotalTokens,
		}
		if parsed.Usage.CompletionTokensDetails != nil {
			u.ReasoningTokens = parsed.Usage.CompletionTokensDetails.ReasoningTokens
		}
		if u.TotalTokens == 0 {
			u.TotalTokens = u.PromptTokens + u.CompletionTokens
		}
		a.usage = u
	}
	if len(parsed.Choices) == 0 {
		return nil
	}
	choice := parsed.Choices[0]
	delta := choice.Delta
	if delta != nil {
		if delta.Content != "" {
			a.text.WriteString(delta.Content)
			if a.onDelta != nil {
				a.onDelta(delta.Content)
			}
		}
		thought := delta.ReasoningContent
		if thought == "" {
			thought = delta.Reasoning
		}
		if thought != "" {
			a.reasoning.WriteString(thought)
			if a.onReasoning != nil {
				a.onReasoning(thought)
			}
		}
		for i, tc := range delta.ToolCalls {
			idx := a.toolIndex(tc, i)
			entry := a.ensureToolCall(idx)
			if tc.ID != "" {
				entry.ID = tc.ID
			}
			if tc.Function.Name != "" {
				entry.Name += tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				entry.Arguments += tc.Function.Arguments
			}
			a.lastToolIdx = idx
		}
	} else if choice.Message != nil {
		a.absorbMessage(choice.Message)
	}
	return nil
}

// Finish seals the accumulator. It returns an error when the server answered
// with something that cannot be a completion: an error envelope carried inside a
// 200 response, or a non-SSE body (an HTML gateway page, truncated JSON, ...).
// Reporting those as an empty completion made the caller show "the model said
// nothing" instead of the real reason.
func (a *SSEAccumulator) Finish() (*CompletionResult, error) {
	if a.text.Len() == 0 && len(a.toolCalls) == 0 && !a.sawData {
		body := strings.TrimSpace(a.raw.String())
		switch {
		case body == "":
			// Bare stream with no payload at all: keep the empty completion.
		case strings.HasPrefix(body, "{"):
			var parsed sseChunk
			if err := json.Unmarshal([]byte(body), &parsed); err != nil {
				return nil, fmt.Errorf("服务端返回了无法解析的响应: %s", snippet(body))
			}
			if parsed.Error != nil {
				return nil, fmt.Errorf("%s", sseErrorMessage(parsed.Error, snippet(body)))
			}
			if len(parsed.Choices) == 0 {
				return nil, fmt.Errorf("服务端返回了错误响应: %s", snippet(body))
			}
			if parsed.Choices[0].Message != nil {
				a.absorbMessage(parsed.Choices[0].Message)
			}
		default:
			return nil, fmt.Errorf("服务端返回了非 SSE 响应: %s", snippet(body))
		}
	}
	var calls []ParsedToolCall
	for i, idx := range a.toolOrder {
		tc := a.toolCalls[idx]
		if tc == nil || tc.Name == "" {
			continue
		}
		id := tc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", i)
		}
		calls = append(calls, ParsedToolCall{
			ID:        id,
			Name:      tc.Name,
			Arguments: tc.Arguments,
		})
	}
	return &CompletionResult{
		Text:      a.text.String(),
		Reasoning: a.reasoning.String(),
		ToolCalls: calls,
		Usage:     a.usage,
	}, nil
}

func ParseSSECompletion(raw string) (*CompletionResult, error) {
	acc := NewSSEAccumulator(nil, nil)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if err := acc.PushLine(line); err != nil {
			return nil, err
		}
	}
	return acc.Finish()
}

func ReadSSEResponse(r io.Reader, onDelta, onReasoning func(string)) (*CompletionResult, error) {
	acc := NewSSEAccumulator(onDelta, onReasoning)
	br := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			clean := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if pushErr := acc.PushLine(clean); pushErr != nil {
				return nil, pushErr
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
	}
	return acc.Finish()
}
