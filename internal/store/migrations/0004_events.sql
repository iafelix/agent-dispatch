-- A small change log for live updates. It holds ids only, never stage output or logs,
-- and is written by triggers so every process that changes the database is covered.
CREATE TABLE events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL,
    task_id TEXT NOT NULL,
    ref TEXT NOT NULL DEFAULT '',
    at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TRIGGER events_task_created AFTER INSERT ON tasks
BEGIN
    INSERT INTO events(kind, task_id) VALUES ('task.created', NEW.id);
END;

CREATE TRIGGER events_task_state AFTER UPDATE OF state ON tasks
WHEN OLD.state <> NEW.state
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('task.state', NEW.id, NEW.state);
END;

CREATE TRIGGER events_version_created AFTER INSERT ON stage_versions
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('version.created', NEW.task_id, NEW.stage || '/' || NEW.version);
END;

CREATE TRIGGER events_version_updated AFTER UPDATE OF approved_at, rejected_at, changes_comment, stale ON stage_versions
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('version.updated', NEW.task_id, NEW.stage || '/' || NEW.version);
END;

CREATE TRIGGER events_run_started AFTER INSERT ON runs
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('run.started', NEW.task_id, CAST(NEW.id AS TEXT));
END;

CREATE TRIGGER events_run_updated AFTER UPDATE OF status ON runs
WHEN OLD.status <> NEW.status
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('run.updated', NEW.task_id, CAST(NEW.id AS TEXT));
END;
