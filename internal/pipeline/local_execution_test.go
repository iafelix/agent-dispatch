package pipeline

import (
	"errors"
	"testing"
)

func TestLocalExecutionPreventsInputEditsUntilItsClaimIsReleased(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if _, err := p.AddVersion(id, StageIntake, `{"title":"Example"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(`INSERT INTO task_requests(task_id,status) VALUES(?,'running')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Edit(id, StageIntake, 1, "user", `{"title":"Changed"}`); !errors.Is(err, ErrExecuting) {
		t.Fatalf("live edit: %v", err)
	}
	if _, err := p.db.Exec(`UPDATE task_requests SET status='waiting' WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Edit(id, StageIntake, 1, "user", `{"title":"Changed"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(`DROP TABLE task_requests`); err != nil {
		t.Fatal(err)
	}
	if err := p.Approve(id, StageIntake, 2, "user"); err == nil {
		t.Fatal("database claim error ignored")
	}
}
