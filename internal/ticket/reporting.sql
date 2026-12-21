CREATE TABLE IF NOT EXISTS project_repositories (
 project INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 remote TEXT NOT NULL,
 PRIMARY KEY(project,remote)
);
CREATE INDEX IF NOT EXISTS project_repository_remote ON project_repositories(remote);
CREATE TABLE IF NOT EXISTS reported_tasks (
 project INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 task TEXT NOT NULL,
 issue INTEGER NOT NULL UNIQUE REFERENCES issues(id) ON DELETE CASCADE,
 PRIMARY KEY(project,task)
);
