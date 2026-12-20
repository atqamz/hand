ALTER TABLE decision ADD COLUMN pr_url TEXT NOT NULL DEFAULT '';

ALTER TABLE decision ADD COLUMN pr_head TEXT NOT NULL DEFAULT '';

ALTER TABLE decision ADD COLUMN pr_checks TEXT NOT NULL DEFAULT '' CHECK (pr_checks IN ('', 'green', 'red', 'running', 'none'));

ALTER TABLE decision ADD COLUMN pr_approve TEXT NOT NULL DEFAULT '';

ALTER TABLE decision ADD COLUMN pr_override INTEGER NOT NULL DEFAULT 0 CHECK (pr_override IN (0, 1));
