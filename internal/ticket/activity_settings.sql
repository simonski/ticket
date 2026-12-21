CREATE INDEX IF NOT EXISTS comment_issue ON comments(issue);
CREATE INDEX IF NOT EXISTS history_issue ON history(issue);
CREATE TABLE IF NOT EXISTS project_monitoring (
 project INTEGER PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
 archived INTEGER NOT NULL DEFAULT 0,
 color TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS issue_monitoring_archive (
 issue INTEGER PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS project_documents (
 project INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 name TEXT NOT NULL,
 body TEXT NOT NULL,
 updated TEXT NOT NULL,
 PRIMARY KEY(project,name)
);
