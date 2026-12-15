package engine

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
)

// CopilotOptions configures one headless Copilot CLI run.
type CopilotOptions struct {
	Prompt     string
	Model      string
	MaxCredits int
	UsageFile  string
	// AllowTools, DenyTools and AllowURLs are permission rules such as shell(go:*), write(src/**) or a URL.
	AllowTools []string
	DenyTools  []string
	AllowURLs  []string
	// NoTools limits a reasoning-only stage to its supplied prompt.
	NoTools bool
}

// DefaultDenyTools blocks what only Go may do: pushing, tracker writes and raw network
// downloads. Deny rules win over every allow. The `:*` suffix is required: a bare
// shell(gh) does not match `gh --version`, which was checked against the real CLI.
var DefaultDenyTools = []string{
	"shell(git push:*)", "shell(gh:*)", "shell(az:*)", "shell(glab:*)", "shell(curl:*)", "shell(wget:*)",
}

// CopilotArgs builds the headless argument list. The credit cap is a hard
// per-session limit and the usage file receives the final token and credit counts.
func CopilotArgs(o CopilotOptions) []string {
	args := []string{"-p", o.Prompt, "--no-ask-user", "--no-auto-update", "--output-format", "json"}
	if o.MaxCredits > 0 {
		args = append(args, "--max-ai-credits", strconv.Itoa(o.MaxCredits))
	}
	if o.UsageFile != "" {
		args = append(args, "--usage-output-file", o.UsageFile)
	}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	// Each rule is joined to its flag so a rule can never be read as a separate flag.
	for _, r := range DefaultDenyTools {
		args = append(args, "--deny-tool="+r)
	}
	for _, r := range o.DenyTools {
		args = append(args, "--deny-tool="+r)
	}
	for _, r := range o.AllowTools {
		args = append(args, "--allow-tool="+r)
	}
	for _, u := range o.AllowURLs {
		args = append(args, "--allow-url="+u)
	}
	if o.NoTools {
		args = append(args, "--available-tools=", "--disable-builtin-mcps", "--no-custom-instructions",
			"--deny-tool=shell", "--deny-tool=read", "--deny-tool=write", "--deny-tool=url")
	}
	return args
}

// ModelUsage is the token usage of one model.
type ModelUsage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CacheReadTokens  int `json:"cacheReadTokens"`
	CacheWriteTokens int `json:"cacheWriteTokens"`
	ReasoningTokens  int `json:"reasoningTokens"`
}

// CopilotUsage is the final usage a Copilot run reports.
type CopilotUsage struct {
	PremiumRequests float64
	NanoAIU         int64
	Models          map[string]ModelUsage
}

// TotalTokens sums input and output tokens over all models.
func (u CopilotUsage) TotalTokens() int {
	total := 0
	for _, m := range u.Models {
		total += m.InputTokens + m.OutputTokens
	}
	return total
}

// ParseCopilotUsage reads the file written by --usage-output-file.
func ParseCopilotUsage(path string) (CopilotUsage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return CopilotUsage{}, err
	}
	var raw struct {
		PremiumRequests float64 `json:"totalPremiumRequestCost"`
		NanoAIU         int64   `json:"totalNanoAiu"`
		ModelMetrics    map[string]struct {
			Usage ModelUsage `json:"usage"`
		} `json:"modelMetrics"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return CopilotUsage{}, err
	}
	u := CopilotUsage{PremiumRequests: raw.PremiumRequests, NanoAIU: raw.NanoAIU, Models: map[string]ModelUsage{}}
	for name, m := range raw.ModelMetrics {
		u.Models[name] = m.Usage
	}
	return u, nil
}

// CopilotResult is the final event of the JSON stream.
type CopilotResult struct {
	SessionID string `json:"sessionId"`
	ExitCode  int    `json:"exitCode"`
}

// ParseCopilotResult finds the final `result` event in the JSONL stream.
func ParseCopilotResult(stream string) (CopilotResult, error) {
	sc := bufio.NewScanner(strings.NewReader(stream))
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			CopilotResult
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "result" {
			continue
		}
		return ev.CopilotResult, nil
	}
	if err := sc.Err(); err != nil {
		return CopilotResult{}, err
	}
	return CopilotResult{}, errors.New("engine: no result event in the output")
}

// ParseCopilotAnswer returns the agent's final answer from the JSONL stream: the last
// assistant message in the final_answer phase, or else the last one with any text.
func ParseCopilotAnswer(stream string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(stream))
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	var final, any string
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Content string `json:"content"`
				Phase   string `json:"phase"`
			} `json:"data"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "assistant.message" || ev.Data.Content == "" {
			continue
		}
		any = ev.Data.Content
		if ev.Data.Phase == "final_answer" {
			final = ev.Data.Content
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	switch {
	case final != "":
		return final, nil
	case any != "":
		return any, nil
	}
	return "", errors.New("engine: no assistant answer in the output")
}
