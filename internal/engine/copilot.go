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
}

// CopilotArgs builds the headless argument list. The credit cap is a hard
// per-session limit and the usage file receives the final token and credit counts.
func CopilotArgs(o CopilotOptions) []string {
	args := []string{"-p", o.Prompt, "--silent", "--no-ask-user", "--no-auto-update", "--output-format", "json"}
	if o.MaxCredits > 0 {
		args = append(args, "--max-ai-credits", strconv.Itoa(o.MaxCredits))
	}
	if o.UsageFile != "" {
		args = append(args, "--usage-output-file", o.UsageFile)
	}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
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
	PremiumRequests int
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
		PremiumRequests int   `json:"totalPremiumRequestCost"`
		NanoAIU         int64 `json:"totalNanoAiu"`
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
