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

func readSessionFile(file string) *Session {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil
	}
	if s.ID == "" || s.Messages == nil {
		return nil
	}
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

func SaveSession(s *Session) error {
	if s == nil {
		return fmt.Errorf("nil session")
	}
	dir := SessionsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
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
	tmp := fmt.Sprintf("%s.%d.tmp", target, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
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
	target := AuthFilePath()
	tmp := fmt.Sprintf("%s.%d.tmp", target, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func RemoveAuthSession() error {
	err := os.Remove(AuthFilePath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
