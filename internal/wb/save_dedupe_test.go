package wb

import (
	"os"
	"testing"
	"time"
)

func TestSaveSessionSkipsIdenticalRewrite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WORKBUDDY_CLI_HOME", home)

	s := &Session{
		ID:        "wb_testsavededupe",
		Cwd:       `C:\work`,
		Model:     "deepseek-v4-flash",
		CreatedAt: time.Now().UnixMilli(),
		UpdatedAt: time.Now().UnixMilli(),
		Messages: []Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: "hello"},
		},
	}
	if err := SaveSession(s); err != nil {
		t.Fatalf("first save: %v", err)
	}
	path, err := sessionPath(s.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Poison the file: an identical save must not overwrite it, which proves the
	// duplicate write was skipped rather than merely being fast.
	if err := os.WriteFile(path, []byte("SENTINEL"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(s); err != nil {
		t.Fatalf("second save: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "SENTINEL" {
		t.Fatal("identical session save should have been skipped")
	}

	// A real change must still land on disk.
	s.Messages = append(s.Messages, Message{Role: "user", Content: "again"})
	if err := SaveSession(s); err != nil {
		t.Fatalf("third save: %v", err)
	}
	loaded := readSessionFile(path)
	if loaded == nil {
		t.Fatal("session file was not rewritten / not readable")
	}
	if got := len(loaded.Messages); got != 4 {
		t.Fatalf("message count after rewrite = %d, want 4", got)
	}
}

func TestSaveSessionIsCompactJSON(t *testing.T) {
	t.Setenv("WORKBUDDY_CLI_HOME", t.TempDir())
	s := &Session{ID: "wb_compactjson", Messages: []Message{{Role: "user", Content: "x"}}}
	if err := SaveSession(s); err != nil {
		t.Fatal(err)
	}
	path, _ := sessionPath(s.ID)
	data, _ := os.ReadFile(path)
	if len(data) == 0 || data[0] != '{' {
		t.Fatalf("unexpected file head: %q", string(data[:1]))
	}
	for _, line := range splitLines(data) {
		if len(line) > 0 && line[0] == ' ' {
			t.Fatal("session JSON should not be indented any more")
		}
	}
}

func splitLines(b []byte) []string {
	var out []string
	cur := make([]byte, 0, len(b))
	for _, c := range b {
		if c == '\n' {
			out = append(out, string(cur))
			cur = cur[:0]
			continue
		}
		cur = append(cur, c)
	}
	if len(cur) > 0 {
		out = append(out, string(cur))
	}
	return out
}
