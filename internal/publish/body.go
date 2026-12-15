package publish

import (
	"encoding/json"
	"fmt"
	"strings"
)

const maxBodyField = 4000

type intakeOutput struct {
	Description string `json:"description"`
}

type reviewOutput struct {
	Summary        string            `json:"summary"`
	Findings       []json.RawMessage `json:"findings"`
	AuthorModels   []string          `json:"author_models"`
	ReviewerModels []string          `json:"reviewer_models"`
}

// body drafts the description from Go-owned evidence. Agent text is quoted as plain Markdown
// and never turned into links; the user edits the draft before anything is written.
func (p *Publisher) body(pl plan, id string) (string, error) {
	intake, err := p.Pipe.GetVersion(id, "intake", pl.snapshot.IntakeVersion)
	if err != nil {
		return "", err
	}
	var in intakeOutput
	_ = json.Unmarshal([]byte(intake.Output), &in)
	var b strings.Builder
	b.WriteString("## Summary\n\n" + clip(in.Description, maxBodyField) + "\n\n## Verification\n\n")
	fmt.Fprintf(&b, "`%s` passed on the approved code.\n\n## Independent review\n\n", strings.Join(pl.repo.Verify, " "))
	if pl.review == nil {
		b.WriteString("Not required for this task.\n")
	} else {
		var r reviewOutput
		_ = json.Unmarshal([]byte(pl.review.Output), &r)
		fmt.Fprintf(&b, "%s\n\nFindings: %d. Author models: %s. Reviewer models: %s.\n", clip(r.Summary, maxBodyField), len(r.Findings),
			strings.Join(pl.snapshot.AuthorModels, ", "), strings.Join(r.ReviewerModels, ", "))
	}
	return b.String(), nil
}
