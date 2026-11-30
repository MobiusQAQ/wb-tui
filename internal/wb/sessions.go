package wb

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
)

var validSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,80}$`)

func CliHome() string {
	if v := strings.TrimSpace(os.Getenv("WORKBUDDY_CLI_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".workbuddy-cli"
	}
	return filepath.Join(home, ".workbuddy-cli")
}

func AuthFilePath() string {
	return filepath.Join(CliHome(), "auth.json")
}

func SessionsDir() string {
	return filepath.Join(CliHome(), "sessions")
}

func WbipcDiscoveryPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".workbuddy", "wbipc", "endpoint.json")
}

func CreateSessionID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "wb_" + hex.EncodeToString(b[:])
}

func assertSessionID(id string) error {
	if !validSessionID.MatchString(id) {
		return fmt.Errorf("非法会话 id: %s", id)
	}
	return nil
}

func sessionPath(id string) (string, error) {
	if err := assertSessionID(id); err != nil {
		return "", err
	}
	return filepath.Join(SessionsDir(), id+".json"), nil
}

func sameCwd(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return strings.EqualFold(filepath.Clean(ra), filepath.Clean(rb))
	}
	aa, _ := filepath.Abs(a)
	ab, _ := filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(ab))
}

func SanitizeMessages(msgs []Message) []Message {
	if len(msgs) == 0 {
		return msgs
	}
	out := make([]Message, 0, len(msgs))
	var pending []string
	flushMissing := func() {
		for _, id := range pending {
			out = append(out, Message{
				Role:       "tool",
				ToolCallID: id,
				Content:    "工具调用结果缺失（会话曾被取消或中断）。",
			})
		}
		pending = nil
	}

	for _, m := range msgs {
		if m.Role == "tool" {
			if len(pending) == 0 {
				continue
			}
			matched := false
			nextPending := pending[:0]
			for _, id := range pending {
				if !matched && id == m.ToolCallID {
					matched = true
					continue
				}
				nextPending = append(nextPending, id)
			}
			if !matched {
				continue
			}
			pending = nextPending
			out = append(out, m)
			continue
		}
		if len(pending) > 0 {
			flushMissing()
		}
		out = append(out, m)
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				if tc.ID != "" {
					pending = append(pending, tc.ID)
				}
			}
		}
	}
	if len(pending) > 0 {
		flushMissing()
	}
	return out
}

func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	// Rough cross-lingual estimate: ~3 chars per token (covers CJK ~1.5 chars/tok + ASCII ~4 chars/tok).
	runes := len([]rune(text))
	est := (runes + 2) / 3
	if est < 1 {
		return 1
	}
	return est
}

func EstimateMessagesTokens(msgs []Message) int {
	total := 0
	for _, m := range msgs {
		total += 4
		total += EstimateTokens(MessageText(m))
		total += EstimateTokens(m.Reasoning)
		for _, tc := range m.ToolCalls {
			total += EstimateTokens(tc.Function.Name) + EstimateTokens(tc.Function.Arguments) + 4
		}
	}
	return total
}

func readSessionFile(file string) *Session {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil
	}
	if s.ID == "" {
		return nil
	}
	if s.Messages == nil {
		// An externally created / freshly initialised session may serialise as
		// "messages": null. That is an empty session, not a corrupt file:
		// treating it as corruption made `-r <id>` claim the session vanished.
		s.Messages = []Message{}
	}
	s.Messages = SanitizeMessages(s.Messages)
	return &s
}

func ListSessions() []*Session {
	dir := SessionsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var sessions []*Session
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if s := readSessionFile(filepath.Join(dir, entry.Name())); s != nil {
			sessions = append(sessions, s)
		}
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt > sessions[j].UpdatedAt
	})
	return sessions
}

func LoadSession(idOrPrefix string) (*Session, error) {
	id := strings.TrimSpace(idOrPrefix)
	if id == "" {
		return nil, nil
	}
	if p, err := sessionPath(id); err == nil {
		if s := readSessionFile(p); s != nil {
			return s, nil
		}
	}
	var matches []*Session
	for _, s := range ListSessions() {
		if strings.HasPrefix(s.ID, id) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		var sample []string
		for i := 0; i < len(matches) && i < 5; i++ {
			sample = append(sample, matches[i].ID)
		}
		return nil, fmt.Errorf("会话前缀 %q 匹配到 %d 条（%s），请给出更长的 id", id, len(matches), strings.Join(sample, ", "))
	}
	return nil, nil
}

func LatestSession(cwd string) *Session {
	for _, s := range ListSessions() {
		if sameCwd(s.Cwd, cwd) {
			return s
		}
	}
	return nil
}

var tmpSeq atomic.Uint64

// writeFileAtomic writes data through a uniquely named temp file in the target's
// directory and renames it into place. Two goroutines saving the same session
// (the UI and the agent loop both do) used to share one "<target>.<pid>.tmp"
// name: each O_TRUNC'd the other's half-written file, which produced truncated
// JSON that LoadSession then discarded silently.
func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.%d.tmp", target, os.Getpid(), tmpSeq.Add(1))
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func SaveSession(s *Session) error {
	if s == nil {
		return fmt.Errorf("nil session")
	}
	target, err := sessionPath(s.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(target, data, 0o600)
}

func ReadAuthSession() *AuthSession {
	data, err := os.ReadFile(AuthFilePath())
	if err != nil {
		return nil
	}
	var s AuthSession
	if err := json.Unmarshal(data, &s); err != nil {
		return nil
	}
	return &s
}

func WriteAuthSession(s *AuthSession) error {
	if err := os.MkdirAll(CliHome(), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(AuthFilePath(), data, 0o600)
}

func RemoveAuthSession() error {
	err := os.Remove(AuthFilePath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
