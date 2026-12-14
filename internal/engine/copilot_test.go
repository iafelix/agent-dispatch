package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCopilotArgs(t *testing.T) {
	got := CopilotArgs(CopilotOptions{Prompt: "do it", Model: "example-model", MaxCredits: 40, UsageFile: "/tmp/u.json"})
	want := []string{
		"-p", "do it", "--silent", "--no-ask-user", "--no-auto-update",
		"--output-format", "json", "--max-ai-credits", "40",
		"--usage-output-file", "/tmp/u.json", "--model", "example-model",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %v", got)
	}
}

func TestCopilotArgsOmitsOptionalFlags(t *testing.T) {
	for _, a := range CopilotArgs(CopilotOptions{Prompt: "p"}) {
		if a == "--model" || a == "--max-ai-credits" || a == "--usage-output-file" {
			t.Fatalf("unexpected flag %s", a)
		}
	}
}

func TestParseCopilotUsage(t *testing.T) {
	u, err := ParseCopilotUsage(filepath.Join("testdata", "copilot-usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	if u.PremiumRequests != 1 || u.NanoAIU != 153461000 {
		t.Fatalf("usage = %+v", u)
	}
	m := u.Models["example-model"]
	if m.InputTokens != 17459 || m.OutputTokens != 20 || m.CacheWriteTokens != 17456 || m.ReasoningTokens != 13 {
		t.Fatalf("model usage = %+v", m)
	}
	if u.TotalTokens() != 17459+20 {
		t.Fatalf("total tokens = %d", u.TotalTokens())
	}
}

func TestParseCopilotUsageErrors(t *testing.T) {
	if _, err := ParseCopilotUsage(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("expected error for a missing file")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(bad, []byte("not json"), 0o600)
	if _, err := ParseCopilotUsage(bad); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

func TestParseCopilotResult(t *testing.T) {
	data, _ := os.ReadFile(filepath.Join("testdata", "copilot-events.jsonl"))
	r, err := ParseCopilotResult(string(data))
	if err != nil {
		t.Fatal(err)
	}
	if r.SessionID != "session-1" || r.ExitCode != 0 {
		t.Fatalf("result = %+v", r)
	}
}

func TestParseCopilotResultMissing(t *testing.T) {
	if _, err := ParseCopilotResult("{\"type\":\"session.start\"}\nnot json\n"); err == nil {
		t.Fatal("expected error when no result event exists")
	}
}
