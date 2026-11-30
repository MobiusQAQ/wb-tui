package wb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type ScanModelsResult struct {
	Source string
	Models []ModelInfo
	Reason string
}

func HasAuth() bool {
	if os.Getenv("WORKBUDDY_ACP_MOCK") == "1" {
		return true
	}
	s := ReadAuthSession()
	return s != nil && s.Auth != nil && s.Auth.AccessToken != ""
}

func HasWBIPC() bool {
	p := WbipcDiscoveryPath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func GetStatusInfo() StatusInfo {
	s := ReadAuthSession()
	info := StatusInfo{
		CLILoggedIn:         s != nil && s.Auth != nil && s.Auth.AccessToken != "",
		AuthFile:            AuthFilePath(),
		Endpoint:            DefaultEndpoint,
		DesktopWBIPCRunning: HasWBIPC(),
	}
	if s != nil {
		if s.Endpoint != "" {
			info.Endpoint = s.Endpoint
		}
		info.Account = s.Account
		if s.Auth != nil {
			if s.Auth.ExpiresAt > 0 {
				info.ExpiresAt = time.UnixMilli(s.Auth.ExpiresAt).UTC().Format(time.RFC3339)
			}
			if IsAPIKeySession(s) {
				info.AuthSource = "api-key"
			} else if s.Auth.AccessToken != "" {
				info.AuthSource = "browser"
			}
			info.Domain = s.Auth.Domain
		}
		info.APIOrigin = ApiOrigin(s)
	}
	return info
}

func FetchDirectAPI(ctx context.Context, session *AuthSession, method, apiPath string, body any) (json.RawMessage, error) {
	active, err := WithFreshSession(ctx, session)
	if err != nil {
		return nil, err
	}
	sendOnce := func(s *AuthSession) (*httpJSONResult, error) {
		endpoint := ApiOrigin(s)
		headers := ApiAuthHeaders(s, "application/json")
		if body != nil && method != http.MethodGet && method != http.MethodHead {
			headers["Content-Type"] = "application/json"
		}
		return doFetchJSON(ctx, method, endpoint+apiPath, headers, body, 15*time.Second)
	}

	res, err := sendOnce(active)
	if err != nil {
		return nil, err
	}
	if !IsAPIKeySession(active) && active.Auth != nil && active.Auth.RefreshToken != "" && ShouldRefreshAccessToken(res.Status, res.WWWAuthenticate, res.Raw) {
		active, err = RefreshSession(ctx, active)
		if err != nil {
			return nil, err
		}
		res, err = sendOnce(active)
		if err != nil {
			return nil, err
		}
	}
	if !res.OK {
		var parsed map[string]any
		msg := res.Raw
		if json.Unmarshal([]byte(res.Raw), &parsed) == nil {
			if m := extractMsg(parsed); m != "" {
				msg = m
			}
		}
		return nil, fmt.Errorf("HTTP %d: %s", res.Status, msg)
	}
	var wrapper struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal([]byte(res.Raw), &wrapper) == nil && len(wrapper.Data) > 0 && string(wrapper.Data) != "null" {
		return wrapper.Data, nil
	}
	return json.RawMessage(res.Raw), nil
}

func ScanAvailableModels(ctx context.Context, includeAll bool) (*ScanModelsResult, error) {
	if os.Getenv("WORKBUDDY_ACP_MOCK") == "1" {
		models := StaticModels()
		InstallModelProfiles(models)
		return &ScanModelsResult{Source: "mock", Models: models}, nil
	}
	cliSession := ReadAuthSession()
	hasToken := cliSession != nil && cliSession.Auth != nil && cliSession.Auth.AccessToken != ""
	hasIPC := HasWBIPC()
	if !hasToken && !hasIPC {
		return &ScanModelsResult{
			Source: "static",
			Reason: "未登录且桌面端未运行",
		}, nil
	}

	var lastErr error
	readAPI := func(apiPath string) (json.RawMessage, error) {
		if hasToken {
			return FetchDirectAPI(ctx, cliSession, http.MethodGet, apiPath, nil)
		}
		return FetchIPCAPI(ctx, http.MethodGet, apiPath, nil)
	}

	if cfgRaw, err := readAPI("/v3/config"); err == nil {
		if configured := ModelsFromProductConfig(cfgRaw, includeAll); len(configured) > 0 {
			InstallModelProfiles(configured)
			src := "remote-config-ipc"
			if hasToken {
				src = "remote-config"
			}
			return &ScanModelsResult{Source: src, Models: configured}, nil
		}
	} else {
		lastErr = err
	}

	var candidatePaths []string
	if cliSession != nil && cliSession.Account != nil && cliSession.Account.EnterpriseID != "" {
		candidatePaths = append(candidatePaths, fmt.Sprintf("/v2/enterprises/%s/models", url.PathEscape(cliSession.Account.EnterpriseID)))
	}
	candidatePaths = append(candidatePaths, "/v2/enterprises/personal/models")

	var payload json.RawMessage
	for _, p := range candidatePaths {
		raw, err := readAPI(p)
		if err == nil && len(raw) > 0 {
			payload = raw
			break
		}
		lastErr = err
	}
	if len(payload) == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("获取模型列表失败")
	}

	var rawList []ModelInfo
	var obj struct {
		Models []ModelInfo `json:"models"`
	}
	if json.Unmarshal(payload, &obj) == nil && obj.Models != nil {
		rawList = obj.Models
	} else {
		_ = json.Unmarshal(payload, &rawList)
	}

	var models []ModelInfo
	for _, m := range rawList {
		if m.ID == "" {
			continue
		}
		if !includeAll {
			excluded := false
			for _, t := range m.Tags {
				if t == "text-to-image" {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
		}
		models = append(models, m)
	}
	InstallModelProfiles(models)
	src := "remote-ipc"
	if hasToken {
		src = "remote-direct"
	}
	return &ScanModelsResult{Source: src, Models: models}, nil
}

// SendHistoryReasoning controls whether stored assistant thinking is replayed to
// the API on later turns. Measured against the live endpoint: providers either
// ignore it or bill it as prompt (12-32% of the context), and the server drops it
// on its own once reasoning is disabled. Default off; WB_SEND_HISTORY_REASONING=1
// restores the old behaviour.
var SendHistoryReasoning = strings.TrimSpace(os.Getenv("WB_SEND_HISTORY_REASONING")) == "1"

func buildChatPayload(opts ChatOptions) map[string]any {
	model := opts.Model
	if model == "" {
		model = DefaultModel
	}
	var msgs []any
	if len(opts.Messages) > 0 {
		for _, m := range opts.Messages {
			if len(opts.Tools) == 0 {
				if m.Role == "tool" {
					continue
				}
				txt := MessageText(m)
				if txt == "" {
					continue
				}
				entry := map[string]any{
					"role":    m.Role,
					"content": txt,
				}
				if m.Reasoning != "" && SendHistoryReasoning {
					entry["reasoning"] = m.Reasoning
				}
				msgs = append(msgs, entry)
				continue
			}
			entry := map[string]any{
				"role":    m.Role,
				"content": m.Content,
			}
			if entry["content"] == nil {
				entry["content"] = ""
			}
			if len(m.ToolCalls) > 0 {
				entry["tool_calls"] = m.ToolCalls
			}
			if m.ToolCallID != "" {
				entry["tool_call_id"] = m.ToolCallID
			}
			if m.Name != "" {
				entry["name"] = m.Name
			}
			if SendHistoryReasoning {
				if m.Reasoning != "" {
					entry["reasoning"] = m.Reasoning
				}
				if m.ReasoningContent != "" {
					entry["reasoning_content"] = m.ReasoningContent
				}
				if m.ReasoningDetails != nil {
					entry["reasoning_details"] = m.ReasoningDetails
				}
			}
			msgs = append(msgs, entry)
		}
	} else if opts.SystemPrompt != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": opts.SystemPrompt})
	}
	payload := map[string]any{
		"model":          model,
		"messages":       msgs,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(opts.Tools) > 0 {
		payload["tools"] = opts.Tools
	}
	ApplyReasoning(payload, opts.Effort)
	return payload
}

func accountScope(s *AuthSession) string {
	if s == nil {
		return "||"
	}
	uid := ""
	ent := ""
	if s.Account != nil {
		uid = s.Account.UID
		ent = s.Account.EnterpriseID
	}
	key := ""
	if IsAPIKeySession(s) && s.Auth != nil {
		key = s.Auth.AccessToken
	}
	return uid + "|" + ent + "|" + key
}

func mockComplete(ctx context.Context, opts ChatOptions) (*CompletionResult, error) {
	var userText string
	hasToolResult := false
	for i := len(opts.Messages) - 1; i >= 0; i-- {
		m := opts.Messages[i]
		if m.Role == "tool" {
			hasToolResult = true
		}
		if m.Role == "user" && userText == "" {
			userText = MessageText(m)
		}
	}
	if !hasToolResult && strings.Contains(userText, "TOOL") {
		if opts.OnReasoning != nil {
			opts.OnReasoning("需要检查工作区文件以回答问题。")
		}
		return &CompletionResult{
			Reasoning: "需要检查工作区文件以回答问题。",
			ToolCalls: []ParsedToolCall{{
				ID:        "call_mock_1",
				Name:      "list_dir",
				Arguments: `{"path":"."}`,
			}},
		}, nil
	}
	// Test hook: a prompt containing WRITE makes the mock request a mutating
	// tool, which lets the plan-mode guard be exercised end to end.
	if !hasToolResult && strings.Contains(userText, "WRITE") {
		return &CompletionResult{
			ToolCalls: []ParsedToolCall{{
				ID:        "call_mock_write",
				Name:      "write_file",
				Arguments: `{"path":"mock-write.txt","content":"MOCK"}`,
			}},
		}, nil
	}
	if strings.Contains(userText, "SLOW") {
		select {
		case <-time.After(30 * time.Second):
			return &CompletionResult{Text: "mock:slow-finished"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	text := "mock:" + userText
	if hasToolResult {
		text = "已完成目录检查（mock-after-tool）。"
	}
	if opts.OnDelta != nil {
		opts.OnDelta(text)
	}
	pTok := EstimateMessagesTokens(opts.Messages)
	cTok := EstimateTokens(text)
	return &CompletionResult{
		Text: text,
		Usage: &UsageInfo{
			PromptTokens:     pTok,
			CompletionTokens: cTok,
			TotalTokens:      pTok + cTok,
			Estimated:        true,
		},
	}, nil
}

type chatHTTPResult struct {
	Status          int
	Raw             string
	WWWAuthenticate string
	RetryAfter      time.Duration
	Completion      *CompletionResult
}

func resolveChatTimeoutMs(explicit int) int {
	for _, envKey := range []string{"WB_CLI_TIMEOUT_MS", "WORKBUDDY_TIMEOUT_MS"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
	}
	if explicit > 0 {
		return explicit
	}
	return ChatTimeoutMs
}

func CompleteChat(ctx context.Context, opts ChatOptions) (*CompletionResult, error) {
	if os.Getenv("WORKBUDDY_ACP_MOCK") == "1" {
		return mockComplete(ctx, opts)
	}

	rawPayload := buildChatPayload(opts)
	prepared, names := PrepareChat(rawPayload)
	bodies := append([]map[string]any{prepared}, RefusalFallbacks(prepared)...)
	timeoutMs := resolveChatTimeoutMs(opts.TimeoutMs)
	timeout := time.Duration(timeoutMs) * time.Millisecond

	cliSession := ReadAuthSession()
	if cliSession != nil && cliSession.Auth != nil && cliSession.Auth.AccessToken != "" {
		return completeDirect(ctx, cliSession, bodies, names, opts, timeout)
	}
	if HasWBIPC() {
		return completeViaIPC(ctx, bodies, names, opts, timeout)
	}
	return nil, fmt.Errorf("未登录且 WorkBuddy 桌面端未运行。请按 /login 登录，或启动 WorkBuddy 桌面端")
}

func completeDirect(ctx context.Context, session *AuthSession, bodies []map[string]any, names map[string]string, opts ChatOptions, timeout time.Duration) (*CompletionResult, error) {
	active, err := WithFreshSession(ctx, session)
	if err != nil {
		return nil, err
	}
	refreshed := false

	sendRequestOnce := func(s *AuthSession, payload map[string]any, bodyBytes []byte, encoding string, onDelta, onReasoning func(string)) (*chatHTTPResult, bool, error) {
		endpoint := ApiOrigin(s)
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint+"/v2/chat/completions", bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, false, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range ApiAuthHeaders(s, "text/event-stream") {
			req.Header.Set(k, v)
		}
		msgs, _ := payload["messages"].([]any)
		for k, v := range ConversationHeaders(opts.SessionID, msgs, accountScope(s)) {
			req.Header.Set(k, v)
		}
		if encoding != "" {
			req.Header.Set("Content-Encoding", encoding)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) || reqCtx.Err() == context.DeadlineExceeded {
				return nil, false, timeoutError(timeout, "连接")
			}
			return nil, false, err
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 400 {
			rawBytes, _ := io.ReadAll(resp.Body)
			retryAfter := ParseRetryAfterDuration(resp.Header.Get("Retry-After"))
			return &chatHTTPResult{
				Status:          resp.StatusCode,
				Raw:             string(rawBytes),
				WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
				RetryAfter:      retryAfter,
			}, false, nil
		}

		streamedAny := false
		deltaProxy := func(d string) {
			streamedAny = true
			if onDelta != nil {
				onDelta(d)
			}
		}
		reasoningProxy := func(r string) {
			streamedAny = true
			if onReasoning != nil {
				onReasoning(r)
			}
		}

		completion, err := ReadSSEResponse(resp.Body, deltaProxy, reasoningProxy)
		if err != nil {
			if ctx.Err() != nil {
				return nil, streamedAny, ctx.Err()
			}
			// The response headers arrived, but the body stalled past this
			// attempt's budget. Report it as a timeout instead of leaking
			// "context deadline exceeded", and do not retry: DefaultMaxRetries
			// attempts of a 180s budget would keep the user waiting ~9 minutes.
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				return nil, streamedAny, timeoutError(timeout, "模型响应")
			}
			return nil, streamedAny, err
		}
		return &chatHTTPResult{Status: resp.StatusCode, Completion: completion}, streamedAny, nil
	}

	sendRequest := func(s *AuthSession, payload map[string]any, bodyBytes []byte, encoding string) (*chatHTTPResult, error) {
		const maxAttempts = DefaultMaxRetries
		var lastErr error
		var lastRes *chatHTTPResult

		for attempt := 0; attempt < maxAttempts; attempt++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			res, streamedAny, err := sendRequestOnce(s, payload, bodyBytes, encoding, opts.OnDelta, opts.OnReasoning)
			if err != nil {
				lastErr = err
				// If we already started streaming deltas, do not retry to avoid duplicating output
				if streamedAny {
					return nil, err
				}
				if attempt < maxAttempts-1 && IsRetryableNetworkError(ctx, err) {
					select {
					case <-time.After(RetryBackoff(attempt)):
						continue
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return nil, err
			}

			// 401 is handled by RefreshSession below
			if res.Status == 401 {
				return res, nil
			}

			if IsRetryableHTTPStatus(res.Status) && attempt < maxAttempts-1 {
				lastRes = res
				sleep := RetryBackoff(attempt)
				if res.RetryAfter > 0 {
					sleep = res.RetryAfter
				}
				select {
				case <-time.After(sleep):
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return res, nil
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return lastRes, nil
	}

	var lastRes *chatHTTPResult
	for i, payload := range bodies {
		packed, encoding, err := EncodeChatBody(payload)
		if err != nil {
			return nil, err
		}
		res, err := sendRequest(active, payload, packed, encoding)
		if err != nil {
			return nil, err
		}
		if !refreshed && !IsAPIKeySession(active) && active.Auth != nil && active.Auth.RefreshToken != "" && ShouldRefreshAccessToken(res.Status, res.WWWAuthenticate, res.Raw) {
			active, err = RefreshSession(ctx, active)
			if err != nil {
				return nil, err
			}
			refreshed = true
			res, err = sendRequest(active, payload, packed, encoding)
			if err != nil {
				return nil, err
			}
		}
		if GzipRejected(res.Status, res.Raw) {
			plain, err := json.Marshal(payload)
			if err != nil {
				return nil, err
			}
			res, err = sendRequest(active, payload, plain, "")
			if err != nil {
				return nil, err
			}
		}
		lastRes = res
		if res.Status < 400 {
			break
		}
		if !IsChannelRefusal(res.Raw) || i == len(bodies)-1 {
			break
		}
	}

	if lastRes == nil || lastRes.Status >= 400 {
		status := 0
		raw := ""
		if lastRes != nil {
			status = lastRes.Status
			raw = lastRes.Raw
		}
		return nil, fmt.Errorf("%s", ExplainChatError(status, raw))
	}
	return RestoreToolNames(lastRes.Completion, names), nil
}

func completeViaIPC(ctx context.Context, bodies []map[string]any, names map[string]string, opts ChatOptions, timeout time.Duration) (*CompletionResult, error) {
	headers := map[string]string{
		"content-type": "application/json",
		"accept":       "text/event-stream",
	}
	var lastErr error
	for i, payload := range bodies {
		res, err := callWBIPC(ctx, http.MethodPost, "/v2/chat/completions", headers, payload, timeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		if res.Status >= 400 {
			errMsg := ExplainChatError(res.Status, res.RawText)
			lastErr = fmt.Errorf("%s", errMsg)
			if !IsChannelRefusal(res.RawText) || i == len(bodies)-1 {
				return nil, lastErr
			}
			continue
		}
		completion, err := ParseSSECompletion(res.RawText)
		if err != nil {
			return nil, err
		}
		if completion.Reasoning != "" && opts.OnReasoning != nil {
			opts.OnReasoning(completion.Reasoning)
		}
		if completion.Text != "" && opts.OnDelta != nil {
			opts.OnDelta(completion.Text)
		}
		return RestoreToolNames(completion, names), nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return &CompletionResult{}, nil
}
