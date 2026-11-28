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

type sseChunk struct {
	Error *struct {
		Message string `json:"message"`
		Msg     string `json:"msg"`
	} `json:"error"`
	Choices []struct {
		Delta   *sseMessage `json:"delta"`
		Message *sseMessage `json:"message"`
	} `json:"choices"`
	Usage *sseUsage `json:"usage"`
}

type SSEAccumulator struct {
	onDelta     func(string)
	onReasoning func(string)
	text        strings.Builder
	reasoning   strings.Builder
	raw         strings.Builder
	toolCalls   map[int]*ParsedToolCall
	toolOrder   []int
	usage       *UsageInfo
}

func NewSSEAccumulator(onDelta, onReasoning func(string)) *SSEAccumulator {
	return &SSEAccumulator{
		onDelta:     onDelta,
		onReasoning: onReasoning,
		toolCalls:   make(map[int]*ParsedToolCall),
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
		idx := len(a.toolOrder)
		if tc.Index != nil {
			idx = *tc.Index
		} else if i == 0 && len(a.toolOrder) == 0 {
			idx = 0
		}
		entry := a.ensureToolCall(idx)
		if tc.ID != "" {
			entry.ID = tc.ID
		} else if entry.ID == "" {
			entry.ID = fmt.Sprintf("call_%d", idx)
		}
		entry.Name = tc.Function.Name
		entry.Arguments = tc.Function.Arguments
	}
}

func (a *SSEAccumulator) PushLine(line string) error {
	a.raw.WriteString(line)
	a.raw.WriteByte('\n')
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "data:") {
		return nil
	}
	dataStr := strings.TrimSpace(trimmed[5:])
	if dataStr == "" || dataStr == "[DONE]" {
		return nil
	}
	var parsed sseChunk
	if err := json.Unmarshal([]byte(dataStr), &parsed); err != nil {
		return nil
	}
	if parsed.Error != nil {
		msg := parsed.Error.Message
		if msg == "" {
			msg = parsed.Error.Msg
		}
		if msg == "" {
			msg = dataStr
		}
		return fmt.Errorf("%s", msg)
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
		for _, tc := range delta.ToolCalls {
			idx := 0
			if tc.Index != nil {
				idx = *tc.Index
			}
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
		}
	} else if choice.Message != nil {
		a.absorbMessage(choice.Message)
	}
	return nil
}

func (a *SSEAccumulator) Finish() *CompletionResult {
	if a.text.Len() == 0 && len(a.toolCalls) == 0 {
		body := strings.TrimSpace(a.raw.String())
		if strings.HasPrefix(body, "{") {
			var parsed sseChunk
			if json.Unmarshal([]byte(body), &parsed) == nil && len(parsed.Choices) > 0 && parsed.Choices[0].Message != nil {
				a.absorbMessage(parsed.Choices[0].Message)
			}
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
	}
}

func ParseSSECompletion(raw string) (*CompletionResult, error) {
	acc := NewSSEAccumulator(nil, nil)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if err := acc.PushLine(line); err != nil {
			return nil, err
		}
	}
	return acc.Finish(), nil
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
	return acc.Finish(), nil
}
