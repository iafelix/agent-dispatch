-- One pull request per task, written by Go after the user previews and confirms it.
CREATE TABLE publications (
    task_id TEXT PRIMARY KEY REFERENCES tasks(id),
    code_version INTEGER NOT NULL,
    branch TEXT NOT NULL,
    title TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('running', 'done', 'failed')),
    url TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT ''
);

CREATE TRIGGER events_publication_inserted AFTER INSERT ON publications
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('task.publication', NEW.task_id, NEW.status);
END;

CREATE TRIGGER events_publication_updated AFTER UPDATE OF status, url, error ON publications
BEGIN
    INSERT INTO events(kind, task_id, ref) VALUES ('task.publication', NEW.task_id, NEW.status);
END;
