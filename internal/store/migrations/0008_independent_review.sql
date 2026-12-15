ALTER TABLE runs ADD COLUMN reported_models TEXT NOT NULL DEFAULT '[]';

DROP TRIGGER events_request_updated;
ALTER TABLE task_requests RENAME TO previous_task_requests;

CREATE TABLE task_requests (
    task_id TEXT PRIMARY KEY REFERENCES tasks(id),
    next_stage TEXT NOT NULL DEFAULT 'design' CHECK (next_stage IN ('design', 'code', 'review')),
    status TEXT NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'running', 'failed', 'interrupted', 'done')),
    error TEXT NOT NULL DEFAULT '',
    intake_version INTEGER NOT NULL DEFAULT 0,
    design_version INTEGER NOT NULL DEFAULT 0,
    code_version INTEGER NOT NULL DEFAULT 0,
    review_required INTEGER NOT NULL DEFAULT 0 CHECK (review_required IN (0,1))
);
INSERT INTO task_requests(task_id,next_stage,status,error,intake_version,design_version)
SELECT task_id,next_stage,status,error,intake_version,design_version FROM previous_task_requests;
DROP TABLE previous_task_requests;

CREATE TRIGGER events_request_updated AFTER UPDATE OF status, error ON task_requests
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('task.execution', NEW.task_id, NEW.status);
END;

-- Review evidence is independent of the human-editable stage output.
CREATE TABLE code_snapshots (
    task_id TEXT NOT NULL REFERENCES tasks(id),
    code_version INTEGER NOT NULL,
    intake_version INTEGER NOT NULL,
    design_version INTEGER NOT NULL,
    author_models TEXT NOT NULL,
    patch TEXT NOT NULL,
    verify_output TEXT NOT NULL,
    PRIMARY KEY (task_id, code_version)
);
