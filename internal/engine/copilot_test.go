package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCopilotArgs(t *testing.T) {
	got := CopilotArgs(CopilotOptions{Prompt: "do it", Model: "example-model", MaxCredits: 40, UsageFile: "/tmp/u.json"})
	core := []string{
		"-p", "do it", "--no-ask-user", "--no-auto-update",
		"--output-format", "json", "--max-ai-credits", "40",
		"--usage-output-file", "/tmp/u.json", "--model", "example-model",
	}
	if !reflect.DeepEqual(got[:len(core)], core) {
		t.Fatalf("args = %v", got)
	}
}

// --silent with JSON output drops every assistant message from the stream, so the
// answer would be lost. This was observed against the real CLI.
func TestCopilotArgsKeepTheAssistantAnswerInTheStream(t *testing.T) {
	if slices.Contains(CopilotArgs(CopilotOptions{Prompt: "p"}), "--silent") {
		t.Fatal("--silent removes the assistant messages from the JSON stream")
	}
}

func TestCopilotArgsAlwaysDenyPushAndTrackerCommands(t *testing.T) {
	got := CopilotArgs(CopilotOptions{Prompt: "p"})
	for _, rule := range []string{"shell(git push:*)", "shell(gh:*)", "shell(az:*)", "shell(glab:*)", "shell(curl:*)", "shell(wget:*)"} {
		if !slices.Contains(got, "--deny-tool="+rule) {
			t.Errorf("missing deny rule %s in %v", rule, got)
		}
	}
}

func TestCopilotArgsAddsAllowRulesAndURLs(t *testing.T) {
	got := CopilotArgs(CopilotOptions{
		Prompt:     "p",
		AllowTools: []string{"shell(go:*)", "write(src/**)"},
		DenyTools:  []string{"write(.env)"},
		AllowURLs:  []string{"https://pkg.go.dev"},
	})
	for _, want := range []string{"--allow-tool=shell(go:*)", "--allow-tool=write(src/**)", "--deny-tool=write(.env)", "--allow-url=https://pkg.go.dev"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %s in %v", want, got)
		}
	}
}

func TestCopilotReasoningOnlyDisablesToolsAndInstructionLoading(t *testing.T) {
	got := CopilotArgs(CopilotOptions{Prompt: "p", NoTools: true})
	for _, flag := range []string{"--available-tools=", "--disable-builtin-mcps", "--no-custom-instructions", "--deny-tool=shell", "--deny-tool=read", "--deny-tool=write", "--deny-tool=url"} {
		if !slices.Contains(got, flag) {
			t.Errorf("reasoning-only run missing %s: %v", flag, got)
		}
	}
}

func TestCopilotArgsNeverAllowsEverything(t *testing.T) {
	for _, a := range CopilotArgs(CopilotOptions{Prompt: "p", AllowTools: []string{"shell(go:*)"}}) {
		if a == "--allow-all" || a == "--allow-all-tools" || a == "--allow-all-urls" || a == "--allow-all-paths" || a == "--yolo" {
			t.Fatalf("unexpected broad permission %s", a)
		}
	}
}

func TestCopilotArgsOmitsOptionalFlags(t *testing.T) {
	for _, a := range CopilotArgs(CopilotOptions{Prompt: "p"}) {
		if a == "--model" || a == "--max-ai-credits" || a == "--usage-output-file" || strings.HasPrefix(a, "--allow-") {
			t.Fatalf("unexpected flag %s", a)
		}
	}
}

func TestCopilotArgsRejectsPermissionRulesThatLookLikeFlags(t *testing.T) {
	got := CopilotArgs(CopilotOptions{Prompt: "p", AllowTools: []string{"--allow-all"}})
	if slices.Contains(got, "--allow-all") {
		t.Fatalf("a rule must never become a bare flag: %v", got)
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

func TestParseCopilotUsageAcceptsAFractionalPremiumCost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	data := `{"totalPremiumRequestCost":0.33,"totalNanoAiu":7,"modelMetrics":{"example-model":{"usage":{"inputTokens":3}}}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := ParseCopilotUsage(path)
	if err != nil {
		t.Fatal(err)
	}
	if u.PremiumRequests != 0.33 || u.Models["example-model"].InputTokens != 3 {
		t.Fatalf("usage = %+v", u)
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

func TestParseCopilotAnswerReturnsTheFinalAnswer(t *testing.T) {
	data, _ := os.ReadFile(filepath.Join("testdata", "copilot-events.jsonl"))
	got, err := ParseCopilotAnswer(string(data))
	if err != nil || got != "ok" {
		t.Fatalf("answer = %q, err = %v", got, err)
	}
}

func TestParseCopilotAnswerPrefersTheLastFinalAnswerOverToolTurns(t *testing.T) {
	stream := `{"type":"assistant.message","data":{"content":"let me look","phase":"commentary"}}
{"type":"assistant.message","data":{"content":"first answer","phase":"final_answer"}}
{"type":"assistant.message","data":{"content":"more commentary","phase":"commentary"}}
{"type":"assistant.message","data":{"content":"last answer","phase":"final_answer"}}
`
	got, err := ParseCopilotAnswer(stream)
	if err != nil || got != "last answer" {
		t.Fatalf("answer = %q, err = %v", got, err)
	}
}

func TestParseCopilotAnswerFallsBackToTheLastMessageWithText(t *testing.T) {
	stream := `{"type":"assistant.message","data":{"content":"only text"}}
{"type":"assistant.message","data":{"content":""}}
`
	got, err := ParseCopilotAnswer(stream)
	if err != nil || got != "only text" {
		t.Fatalf("answer = %q, err = %v", got, err)
	}
}

func TestParseCopilotAnswerWithoutMessages(t *testing.T) {
	if _, err := ParseCopilotAnswer("{\"type\":\"session.start\"}\nnot json\n"); err == nil {
		t.Fatal("expected error")
	}
}

func TestParsersReportAStreamLineThatIsTooLong(t *testing.T) {
	huge := strings.Repeat("x", 9<<20)
	if _, err := ParseCopilotResult(huge); err == nil {
		t.Error("ParseCopilotResult must report an over-long line")
	}
	if _, err := ParseCopilotAnswer(huge); err == nil {
		t.Error("ParseCopilotAnswer must report an over-long line")
	}
}
