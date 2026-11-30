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
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	renewAgeMs  = int64(24 * 60 * 60 * 1000)
	renewLeadMs = int64(60 * 1000)
)

var enterpriseHostRe = regexp.MustCompile(`^(?i:[a-z0-9-]+\.sso\.copilot\.tencent\.com|[a-z0-9-]+\.copilot\.qq\.com|[a-z0-9-]+\.sso\.codebuddy\.cn)$`)

var ioaHosts = map[string]bool{
	"tencent.sso.copilot.tencent.com": true,
	"tencent.sso.codebuddy.cn":        true,
}

func ClientUserAgent() string {
	if v := strings.TrimSpace(os.Getenv("WORKBUDDY_USER_AGENT")); v != "" {
		return v
	}
	return fmt.Sprintf("WorkBuddy/%s WorkBuddy/%s CLI/%s", ClientAppVersion, ClientAppVersion, ClientCLIVersion)
}

func EnterpriseHost(domain string) string {
	host := strings.ToLower(strings.TrimSpace(domain))
	if host == "" || ioaHosts[host] || !enterpriseHostRe.MatchString(host) {
		return ""
	}
	return host
}

func ApiOrigin(session *AuthSession) string {
	if session != nil && session.Auth != nil {
		if h := EnterpriseHost(session.Auth.Domain); h != "" {
			return "https://" + h
		}
	}
	if session != nil && session.Endpoint != "" {
		return strings.TrimRight(session.Endpoint, "/")
	}
	return DefaultEndpoint
}

func IsAPIKeySession(session *AuthSession) bool {
	return session != nil && session.Auth != nil && session.Auth.Source == "api-key"
}

func ApiAuthHeaders(session *AuthSession, accept string) map[string]string {
	headers := map[string]string{
		"User-Agent": ClientUserAgent(),
	}
	if accept != "" {
		headers["Accept"] = accept
	}
	if session == nil || session.Auth == nil || session.Auth.AccessToken == "" {
		return headers
	}
	token := session.Auth.AccessToken
	headers["Authorization"] = "Bearer " + token
	if IsAPIKeySession(session) {
		headers["X-API-Key"] = token
		uid := ""
		if session.Account != nil {
			uid = session.Account.UID
		}
		if uid == "" && len(token) >= 8 {
			uid = "anonymous_" + token[len(token)-8:]
		} else if uid == "" {
			uid = "anonymous_" + token
		}
		headers["X-User-Id"] = uid
		return headers
	}
	if session.Auth.Domain != "" {
		headers["X-Domain"] = session.Auth.Domain
	}
	if session.Account != nil {
		if session.Account.UID != "" {
			headers["X-User-Id"] = session.Account.UID
		}
		if session.Account.EnterpriseID != "" {
			headers["X-Enterprise-Id"] = session.Account.EnterpriseID
			headers["X-Tenant-Id"] = session.Account.EnterpriseID
		}
	}
	return headers
}

func AccessShouldRenew(session *AuthSession, nowMs int64) bool {
	if session == nil || session.Auth == nil || session.Auth.RefreshToken == "" || IsAPIKeySession(session) {
		return false
	}
	if session.Auth.RefreshExpiresAt > 0 && nowMs >= session.Auth.RefreshExpiresAt-renewLeadMs {
		return false
	}
	if session.Auth.ExpiresAt > 0 && nowMs >= session.Auth.ExpiresAt-renewLeadMs {
		return true
	}
	if session.Auth.LastRefreshTime <= 0 {
		return true
	}
	return nowMs-session.Auth.LastRefreshTime >= renewAgeMs
}

func ShouldRefreshAccessToken(status int, wwwAuthenticate, raw string) bool {
	if status != 401 {
		return false
	}
	if strings.Contains(strings.ToLower(wwwAuthenticate), "invalid_token") {
		return true
	}
	if strings.Contains(strings.ToLower(raw), "invalid_token") {
		return true
	}
	if strings.TrimSpace(raw) == "" {
		return true
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		return true
	}
	code := extractCode(body)
	if code == 0 {
		if _, hasCode := body["code"]; !hasCode {
			if errMap, ok := body["error"].(map[string]any); !ok {
				return true
			} else if _, hasErrCode := errMap["code"]; !hasErrCode {
				return true
			}
		}
		return true
	}
	return code == 401
}

type rawTokenResponse struct {
	AccessToken      string `json:"accessToken"`
	RefreshToken     string `json:"refreshToken"`
	TokenType        string `json:"tokenType"`
	Domain           string `json:"domain"`
	ExpiresAt        int64  `json:"expiresAt"`
	ExpiresIn        int64  `json:"expiresIn"`
	RefreshExpiresAt int64  `json:"refreshExpiresAt"`
	RefreshExpiresIn int64  `json:"refreshExpiresIn"`
}

func normalizeToken(raw rawTokenResponse, fallbackDomain string) *TokenData {
	now := time.Now().UnixMilli()
	expiresAt := raw.ExpiresAt
	if expiresAt == 0 && raw.ExpiresIn > 0 {
		expiresAt = now + raw.ExpiresIn*1000
	}
	refreshExpiresAt := raw.RefreshExpiresAt
	if refreshExpiresAt == 0 && raw.RefreshExpiresIn > 0 {
		refreshExpiresAt = now + raw.RefreshExpiresIn*1000
	}
	domain := raw.Domain
	if domain == "" {
		domain = fallbackDomain
	}
	return &TokenData{
		AccessToken:      raw.AccessToken,
		RefreshToken:     raw.RefreshToken,
		TokenType:        raw.TokenType,
		Domain:           domain,
		ExpiresAt:        expiresAt,
		RefreshExpiresAt: refreshExpiresAt,
		LastRefreshTime:  now,
	}
}

func buildDomainHeader(endpoint string, auth *TokenData) string {
	if auth != nil && auth.Domain != "" {
		return auth.Domain
	}
	u, err := url.Parse(endpoint)
	if err == nil && u.Host != "" {
		return u.Host
	}
	return "www.workbuddy.cn"
}

func buildEnterpriseHeaders(endpoint string, auth *TokenData, account *AccountInfo) map[string]string {
	headers := map[string]string{
		"User-Agent": ClientUserAgent(),
		"X-Domain":   buildDomainHeader(endpoint, auth),
	}
	if account != nil && account.EnterpriseID != "" {
		headers["X-Enterprise-Id"] = account.EnterpriseID
		headers["X-Tenant-Id"] = account.EnterpriseID
	}
	return headers
}

type httpJSONResult struct {
	Status          int
	OK              bool
	Raw             string
	WWWAuthenticate string
}

func doFetchJSON(ctx context.Context, method, targetURL string, headers map[string]string, body any, timeout time.Duration) (*httpJSONResult, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	var bodyBytes []byte
	if body != nil && method != http.MethodGet && method != http.MethodHead {
		switch v := body.(type) {
		case string:
			bodyBytes = []byte(v)
		case []byte:
			bodyBytes = v
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			bodyBytes = raw
		}
	}

	const maxAttempts = DefaultMaxRetries
	var lastErr error
	var lastRes *httpJSONResult

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(reqCtx, method, targetURL, bodyReader)
		if err != nil {
			cancel()
			return nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			lastErr = err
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
		rawBytes, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		if readErr != nil {
			lastErr = readErr
			if attempt < maxAttempts-1 && IsRetryableNetworkError(ctx, readErr) {
				select {
				case <-time.After(RetryBackoff(attempt)):
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return nil, readErr
		}

		res := &httpJSONResult{
			Status:          resp.StatusCode,
			OK:              resp.StatusCode >= 200 && resp.StatusCode < 300,
			Raw:             string(rawBytes),
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
		}

		// Don't retry 401 because caller handles refresh
		if res.Status != 401 && IsRetryableHTTPStatus(res.Status) && attempt < maxAttempts-1 {
			lastRes = res
			sleep := RetryBackoff(attempt)
			if retryAfter := ParseRetryAfterDuration(resp.Header.Get("Retry-After")); retryAfter > 0 {
				sleep = retryAfter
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

func OpenExternalURL(targetURL string) bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_CLIENT") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start() == nil
}

type LoginChallenge struct {
	State   string
	AuthURL string
}

func noAuthHeaders(endpoint string) map[string]string {
	return map[string]string{
		"Content-Type":         "application/json",
		"X-Domain":             buildDomainHeader(endpoint, nil),
		"X-No-Authorization":   "true",
		"X-No-User-Id":         "true",
		"X-No-Enterprise-Id":   "true",
		"X-No-Department-Info": "true",
	}
}

func StartBrowserLogin(ctx context.Context) (*LoginChallenge, error) {
	endpoint := DefaultEndpoint
	res, err := doFetchJSON(ctx, http.MethodPost, fmt.Sprintf("%s%s/auth/state?platform=%s", endpoint, AuthPrefix, AuthPlatform), noAuthHeaders(endpoint), "{}", 15*time.Second)
	if err != nil {
		return nil, err
	}
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			State   string `json:"state"`
			AuthURL string `json:"authUrl"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(res.Raw), &body)
	if !res.OK || body.Data.State == "" || body.Data.AuthURL == "" {
		msg := body.Msg
		if msg == "" {
			msg = res.Raw
		}
		return nil, fmt.Errorf("获取登录链接失败 (HTTP %d): %s", res.Status, msg)
	}
	return &LoginChallenge{State: body.Data.State, AuthURL: body.Data.AuthURL}, nil
}

type accountDTO struct {
	UID          string `json:"uid"`
	Nickname     string `json:"nickname"`
	Name         string `json:"name"`
	Username     string `json:"username"`
	EnterpriseID string `json:"enterpriseId"`
	Type         string `json:"type"`
	LastLogin    bool   `json:"lastLogin"`
}

func PollBrowserLogin(ctx context.Context, state string) (*AuthSession, error) {
	endpoint := DefaultEndpoint
	headers := noAuthHeaders(endpoint)
	deadline := time.Now().Add(time.Duration(LoginTimeoutMs) * time.Millisecond)

	var tokenData *TokenData
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(LoginPollInterval) * time.Millisecond):
		}

		res, err := doFetchJSON(ctx, http.MethodGet, fmt.Sprintf("%s%s/auth/token?state=%s", endpoint, AuthPrefix, url.QueryEscape(state)), headers, nil, 15*time.Second)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil, err
			}
			continue
		}
		var body struct {
			Code int              `json:"code"`
			Msg  string           `json:"msg"`
			Data rawTokenResponse `json:"data"`
		}
		_ = json.Unmarshal([]byte(res.Raw), &body)
		if body.Data.AccessToken != "" {
			tokenData = normalizeToken(body.Data, buildDomainHeader(endpoint, nil))
			break
		}
		if body.Code == TokenPendingCode {
			continue
		}
		msg := body.Msg
		if msg == "" {
			msg = res.Raw
		}
		return nil, fmt.Errorf("登录轮询失败 (HTTP %d): %s", res.Status, msg)
	}
	if tokenData == nil {
		return nil, fmt.Errorf("登录超时（5 分钟内未完成登录）")
	}

	var account *accountDTO
	authHeaders := buildEnterpriseHeaders(endpoint, tokenData, nil)
	authHeaders["Authorization"] = "Bearer " + tokenData.AccessToken
	authHeaders["X-No-User-Id"] = "true"
	authHeaders["X-No-Enterprise-Id"] = "true"
	authHeaders["X-No-Department-Info"] = "true"

	accDeadline := time.Now().Add(30 * time.Second)
	if accDeadline.After(deadline) {
		accDeadline = deadline
	}
	for time.Now().Before(accDeadline) {
		res, err := doFetchJSON(ctx, http.MethodGet, fmt.Sprintf("%s%s/login/account?state=%s", endpoint, AuthPrefix, url.QueryEscape(state)), authHeaders, nil, 10*time.Second)
		if err != nil {
			break
		}
		var body struct {
			Code int         `json:"code"`
			Data *accountDTO `json:"data"`
		}
		_ = json.Unmarshal([]byte(res.Raw), &body)
		if body.Data != nil {
			account = body.Data
			break
		}
		if body.Code == AccountPending {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(1 * time.Second):
			}
			continue
		}
		break
	}

	if account == nil {
		listHeaders := buildEnterpriseHeaders(endpoint, tokenData, nil)
		listHeaders["Authorization"] = "Bearer " + tokenData.AccessToken
		res, err := doFetchJSON(ctx, http.MethodGet, fmt.Sprintf("%s%s/accounts", endpoint, AuthPrefix), listHeaders, nil, 10*time.Second)
		if err == nil {
			var body struct {
				Data struct {
					Accounts []accountDTO `json:"accounts"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(res.Raw), &body) == nil && len(body.Data.Accounts) > 0 {
				chosen := body.Data.Accounts[0]
				for _, a := range body.Data.Accounts {
					if a.LastLogin {
						chosen = a
						break
					}
				}
				account = &chosen
			}
		}
	}

	resolvedEndpoint := endpoint
	if h := EnterpriseHost(tokenData.Domain); h != "" {
		resolvedEndpoint = "https://" + h
	}
	var accInfo *AccountInfo
	if account != nil {
		nick := account.Nickname
		if nick == "" {
			nick = account.Name
		}
		if nick == "" {
			nick = account.Username
		}
		accInfo = &AccountInfo{
			UID:          account.UID,
			Nickname:     nick,
			EnterpriseID: account.EnterpriseID,
			Type:         account.Type,
		}
	}
	session := &AuthSession{
		Endpoint:  resolvedEndpoint,
		Auth:      tokenData,
		Account:   accInfo,
		UpdatedAt: time.Now().UnixMilli(),
	}
	if err := WriteAuthSession(session); err != nil {
		return nil, err
	}
	return session, nil
}

func LoginWithAPIKey(key string) (*AuthSession, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return nil, fmt.Errorf("未提供 API 密钥")
	}
	suffix := trimmed
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	session := &AuthSession{
		Endpoint: DefaultEndpoint,
		Auth: &TokenData{
			AccessToken:     trimmed,
			TokenType:       "ApiKey",
			Source:          "api-key",
			LastRefreshTime: time.Now().UnixMilli(),
		},
		Account: &AccountInfo{
			UID:  "anonymous_" + suffix,
			Type: "api-key",
		},
		UpdatedAt: time.Now().UnixMilli(),
	}
	if err := WriteAuthSession(session); err != nil {
		return nil, err
	}
	return session, nil
}

// Logout revokes the server-side session when possible and removes the local
// credentials. removalErr reports a failure to delete auth.json: reporting
// "已退出登录" while the token is still on disk leaves the next launch logged in.
func Logout(ctx context.Context) (hadSession bool, serverRevoked bool, removalErr error) {
	session := ReadAuthSession()
	if session == nil {
		return false, false, nil
	}
	endpoint := session.Endpoint
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	if session.Auth != nil && session.Auth.RefreshToken != "" {
		headers := buildEnterpriseHeaders(endpoint, session.Auth, session.Account)
		headers["X-Refresh-Token"] = session.Auth.RefreshToken
		headers["X-Auth-Refresh-Source"] = "plugin"
		headers["X-No-Authorization"] = "true"
		res, err := doFetchJSON(ctx, http.MethodPost, endpoint+AuthPrefix+"/auth/logout", headers, "{}", 10*time.Second)
		if err == nil && res.OK {
			serverRevoked = true
		}
	}
	if err := RemoveAuthSession(); err != nil {
		return true, serverRevoked, fmt.Errorf("删除本地凭据失败: %w", err)
	}
	return true, serverRevoked, nil
}

var (
	refreshMu     sync.Mutex
	refreshFlight chan struct{}
	refreshResult *AuthSession
	refreshErr    error
)

func refreshOnce(ctx context.Context, session *AuthSession) (*AuthSession, error) {
	endpoint := ApiOrigin(session)
	refreshToken := ""
	if session.Auth != nil {
		refreshToken = session.Auth.RefreshToken
	}
	if refreshToken == "" {
		return nil, fmt.Errorf("当前凭据缺少 refreshToken，请重新登录 (/login)")
	}
	headers := buildEnterpriseHeaders(endpoint, session.Auth, session.Account)
	headers["X-Refresh-Token"] = refreshToken
	headers["X-Auth-Refresh-Source"] = "plugin"
	res, err := doFetchJSON(ctx, http.MethodPost, endpoint+AuthPrefix+"/auth/token/refresh", headers, "{}", 15*time.Second)
	if err != nil {
		return nil, err
	}
	var body struct {
		Msg  string           `json:"msg"`
		Data rawTokenResponse `json:"data"`
	}
	_ = json.Unmarshal([]byte(res.Raw), &body)
	if !res.OK || body.Data.AccessToken == "" {
		msg := body.Msg
		if msg == "" {
			msg = res.Raw
		}
		return nil, fmt.Errorf("刷新登录态失败 (HTTP %d): %s，请重新登录 (/login)", res.Status, msg)
	}
	fallbackDom := buildDomainHeader(endpoint, nil)
	if session.Auth != nil && session.Auth.Domain != "" {
		fallbackDom = session.Auth.Domain
	}
	updated := &AuthSession{
		Endpoint:  endpoint,
		Auth:      normalizeToken(body.Data, fallbackDom),
		Account:   session.Account,
		UpdatedAt: time.Now().UnixMilli(),
	}
	if err := WriteAuthSession(updated); err != nil {
		return nil, err
	}
	return updated, nil
}

func RefreshSession(ctx context.Context, session *AuthSession) (*AuthSession, error) {
	if IsAPIKeySession(session) {
		return nil, fmt.Errorf("API 密钥不会自动续期，请重新登录 (/login)")
	}
	refreshMu.Lock()
	if refreshFlight != nil {
		ch := refreshFlight
		refreshMu.Unlock()
		select {
		case <-ch:
			return refreshResult, refreshErr
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ch := make(chan struct{})
	refreshFlight = ch
	refreshMu.Unlock()

	latest := ReadAuthSession()
	if latest == nil {
		latest = session
	}
	var res *AuthSession
	var err error
	now := time.Now().UnixMilli()
	if latest.Auth != nil && session.Auth != nil &&
		latest.Auth.AccessToken != "" &&
		latest.Auth.AccessToken != session.Auth.AccessToken &&
		latest.Auth.ExpiresAt > now+renewLeadMs {
		res = latest
	} else {
		target := latest
		if target.Auth == nil || target.Auth.RefreshToken == "" {
			target = session
		}
		res, err = refreshOnce(ctx, target)
	}

	refreshMu.Lock()
	refreshResult = res
	refreshErr = err
	close(ch)
	refreshFlight = nil
	refreshMu.Unlock()
	return res, err
}

func WithFreshSession(ctx context.Context, session *AuthSession) (*AuthSession, error) {
	now := time.Now().UnixMilli()
	if !AccessShouldRenew(session, now) {
		return session, nil
	}
	fresh, err := RefreshSession(ctx, session)
	if err != nil {
		if session.Auth != nil && session.Auth.ExpiresAt > now+renewLeadMs {
			return session, nil
		}
		return nil, err
	}
	return fresh, nil
}
