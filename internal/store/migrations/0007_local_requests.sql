-- Local UI tasks use the existing repository config; tracker writes remain disabled.
CREATE TABLE task_requests (
    task_id TEXT PRIMARY KEY REFERENCES tasks(id),
    next_stage TEXT NOT NULL DEFAULT 'design' CHECK (next_stage IN ('design', 'code')),
    status TEXT NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'running', 'failed', 'interrupted', 'done')),
    error TEXT NOT NULL DEFAULT '',
    intake_version INTEGER NOT NULL DEFAULT 0,
    design_version INTEGER NOT NULL DEFAULT 0
);

CREATE TRIGGER events_request_updated AFTER UPDATE OF status, error ON task_requests
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('task.execution', NEW.task_id, NEW.status);
END;
