package wb

import (
	"os"
	"strings"
)

var (
	Version   = "1.8.10"
	Commit    = ""
	BuildDate = ""
)

const (
	ProtocolVersion   = 1
	DefaultEndpoint   = "https://www.workbuddy.cn"
	AuthPrefix        = "/v2/plugin"
	AuthPlatform      = "workbuddy"
	DefaultModel      = "deepseek-v3-2-volc"
	LoginPollInterval = 1500 // ms
	LoginTimeoutMs    = 300000
	ChatTimeoutMs     = 180000
	TokenPendingCode  = 11217
	AccountPending    = 12151
)

// Client version identifiers are sent in the User-Agent. They follow the
// WorkBuddy desktop client release train, so newer clients may unlock models or
// behavior that older ones do not. Keep them overridable instead of forcing a
// rebuild when the desktop app moves ahead.
var (
	ClientAppVersion = "5.9.3"
	ClientCLIVersion = "2.165.0"
)

// ApplyClientVersions overlays the compiled-in client versions with
// WORKBUDDY_CLIENT_VERSION / WORKBUDDY_CLI_VERSION. Empty or blank values are
// ignored. WORKBUDDY_USER_AGENT still wins over everything: it replaces the
// whole header rather than a single segment.
func ApplyClientVersions() {
	if v := strings.TrimSpace(os.Getenv("WORKBUDDY_CLIENT_VERSION")); v != "" {
		ClientAppVersion = v
	}
	if v := strings.TrimSpace(os.Getenv("WORKBUDDY_CLI_VERSION")); v != "" {
		ClientCLIVersion = v
	}
}

type TokenData struct {
	AccessToken      string `json:"accessToken"`
	RefreshToken     string `json:"refreshToken,omitempty"`
	TokenType        string `json:"tokenType,omitempty"`
	Source           string `json:"source,omitempty"`
	Domain           string `json:"domain,omitempty"`
	ExpiresAt        int64  `json:"expiresAt,omitempty"`
	RefreshExpiresAt int64  `json:"refreshExpiresAt,omitempty"`
	LastRefreshTime  int64  `json:"lastRefreshTime,omitempty"`
}

type AccountInfo struct {
	UID          string `json:"uid,omitempty"`
	Nickname     string `json:"nickname,omitempty"`
	EnterpriseID string `json:"enterpriseId,omitempty"`
	Type         string `json:"type,omitempty"`
}

type AuthSession struct {
	Endpoint  string       `json:"endpoint"`
	Auth      *TokenData   `json:"auth,omitempty"`
	Account   *AccountInfo `json:"account,omitempty"`
	UpdatedAt int64        `json:"updatedAt"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type Message struct {
	Role             string     `json:"role"`
	Content          any        `json:"content"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
	Reasoning        string     `json:"reasoning,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ReasoningDetails any        `json:"reasoning_details,omitempty"`
}

func MessageText(m Message) string {
	switch v := m.Content.(type) {
	case string:
		return v
	case []any:
		out := ""
		for _, item := range v {
			if part, ok := item.(map[string]any); ok {
				if txt, ok := part["text"].(string); ok && txt != "" {
					if out != "" {
						out += "\n"
					}
					out += txt
				}
			}
		}
		return out
	default:
		return ""
	}
}

type SessionStats struct {
	PromptTokens      int `json:"promptTokens,omitempty"`
	CompletionTokens  int `json:"completionTokens,omitempty"`
	TotalTokens       int `json:"totalTokens,omitempty"`
	LastContextTokens int `json:"lastContextTokens,omitempty"`
	Turns             int `json:"turns,omitempty"`
}

type Session struct {
	ID        string        `json:"id"`
	Cwd       string        `json:"cwd"`
	Roots     []string      `json:"roots,omitempty"`
	Model     string        `json:"model"`
	Effort    string        `json:"effort,omitempty"`
	Title     string        `json:"title"`
	Mode      string        `json:"mode"`
	CreatedAt int64         `json:"createdAt"`
	UpdatedAt int64         `json:"updatedAt"`
	Stats     *SessionStats `json:"stats,omitempty"`
	Messages  []Message     `json:"messages"`
}

type ToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type ToolDef struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ReasoningSpec struct {
	SupportedEfforts   []string `json:"supportedEfforts,omitempty"`
	DefaultEffort      string   `json:"defaultEffort,omitempty"`
	Effort             string   `json:"effort,omitempty"`
	CanDisableThinking *bool    `json:"canDisableThinking,omitempty"`
}

type ModelInfo struct {
	ID                string         `json:"id"`
	Name              string         `json:"name,omitempty"`
	DescriptionZh     string         `json:"descriptionZh,omitempty"`
	DescriptionEn     string         `json:"descriptionEn,omitempty"`
	Credits           string         `json:"credits,omitempty"`
	Tags              []string       `json:"tags,omitempty"`
	SupportsReasoning bool           `json:"supportsReasoning,omitempty"`
	SupportsImages    bool           `json:"supportsImages,omitempty"`
	SupportsToolCall  bool           `json:"supportsToolCall,omitempty"`
	OnlyReasoning     bool           `json:"onlyReasoning,omitempty"`
	IsDefault         bool           `json:"isDefault,omitempty"`
	MaxInputTokens    int            `json:"maxInputTokens,omitempty"`
	Reasoning         *ReasoningSpec `json:"reasoning,omitempty"`
}

type ParsedToolCall struct {
	ID        string
	Name      string
	Arguments string
}

type UsageInfo struct {
	PromptTokens     int  `json:"promptTokens,omitempty"`
	CompletionTokens int  `json:"completionTokens,omitempty"`
	TotalTokens      int  `json:"totalTokens,omitempty"`
	ReasoningTokens  int  `json:"reasoningTokens,omitempty"`
	Estimated        bool `json:"estimated,omitempty"`
}

type CompletionResult struct {
	Text      string
	Reasoning string
	ToolCalls []ParsedToolCall
	Usage     *UsageInfo
}

type ChatOptions struct {
	Model        string
	Messages     []Message
	SystemPrompt string
	Effort       string
	Tools        []ToolDef
	SessionID    string
	TimeoutMs    int
	OnDelta      func(string)
	OnReasoning  func(string)
}

type StatusInfo struct {
	CLILoggedIn         bool         `json:"cliLoggedIn"`
	AuthFile            string       `json:"authFile"`
	Endpoint            string       `json:"endpoint"`
	Account             *AccountInfo `json:"account"`
	ExpiresAt           string       `json:"expiresAt,omitempty"`
	AuthSource          string       `json:"authSource,omitempty"`
	Domain              string       `json:"domain,omitempty"`
	APIOrigin           string       `json:"apiOrigin,omitempty"`
	DesktopWBIPCRunning bool         `json:"desktopWbicpRunning"`
}
