package wb

import "testing"

func resetClientVersions(t *testing.T) {
	t.Helper()
	ClientAppVersion = "5.9.3"
	ClientCLIVersion = "2.165.0"
	t.Setenv("WORKBUDDY_CLIENT_VERSION", "")
	t.Setenv("WORKBUDDY_CLI_VERSION", "")
	t.Setenv("WORKBUDDY_USER_AGENT", "")
	t.Cleanup(func() {
		ClientAppVersion = "5.9.3"
		ClientCLIVersion = "2.165.0"
	})
}

func TestClientVersionDefaults(t *testing.T) {
	resetClientVersions(t)
	ApplyClientVersions()
	want := "WorkBuddy/5.9.3 WorkBuddy/5.9.3 CLI/2.165.0"
	if got := ClientUserAgent(); got != want {
		t.Fatalf("default UA = %q, want %q", got, want)
	}
}

func TestApplyClientVersionsFromEnv(t *testing.T) {
	resetClientVersions(t)
	t.Setenv("WORKBUDDY_CLIENT_VERSION", "5.11.4")
	t.Setenv("WORKBUDDY_CLI_VERSION", "2.170.0")
	ApplyClientVersions()
	want := "WorkBuddy/5.11.4 WorkBuddy/5.11.4 CLI/2.170.0"
	if got := ClientUserAgent(); got != want {
		t.Fatalf("UA = %q, want %q", got, want)
	}
}

func TestBlankEnvKeepsDefaults(t *testing.T) {
	resetClientVersions(t)
	t.Setenv("WORKBUDDY_CLIENT_VERSION", "   ")
	ApplyClientVersions()
	if ClientAppVersion != "5.9.3" {
		t.Fatalf("blank env should keep default, got %q", ClientAppVersion)
	}
}

func TestFullUserAgentOverrideWins(t *testing.T) {
	resetClientVersions(t)
	t.Setenv("WORKBUDDY_CLIENT_VERSION", "5.11.4")
	t.Setenv("WORKBUDDY_USER_AGENT", "Custom/1.0")
	ApplyClientVersions()
	if got := ClientUserAgent(); got != "Custom/1.0" {
		t.Fatalf("WORKBUDDY_USER_AGENT should win, got %q", got)
	}
}
