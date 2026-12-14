ALTER TABLE stage_versions ADD COLUMN rejected_by TEXT;
ALTER TABLE stage_versions ADD COLUMN rejected_at TEXT;
ALTER TABLE stage_versions ADD COLUMN reason TEXT;
ALTER TABLE stage_versions ADD COLUMN changes_comment TEXT;
ALTER TABLE stage_versions ADD COLUMN edited_by TEXT;
ALTER TABLE stage_versions ADD COLUMN changes_by TEXT;
