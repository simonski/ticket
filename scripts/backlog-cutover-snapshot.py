import argparse
import json
import os
from pathlib import Path
import sqlite3

parser = argparse.ArgumentParser(description="Build a full Ticket cutover snapshot from a Backlog CLI export and SQLite backup.")
parser.add_argument("export", type=Path, help="existing JSON export from tk export-backlog")
parser.add_argument("backup", type=Path, help="read-only Backlog SQLite backup")
parser.add_argument("output", type=Path, help="new full JSON snapshot")
args = parser.parse_args()
base, backup, output = args.export, args.backup.resolve(), args.output
data = json.loads(base.read_text())
listed = {p['id']: p for p in data['projects']}
with sqlite3.connect(backup.as_uri() + '?mode=ro', uri=True) as db:
    db.row_factory = sqlite3.Row
    projects = []
    for row in db.execute("""
        SELECT p.id,p.root,p.archived,r.repository FROM projects p
        LEFT JOIN project_repositories r ON r.project_id=p.id ORDER BY p.id
    """):
        project = listed.get(row['id'], {'id': row['id'], 'name': Path(row['root']).name})
        project['archived'] = bool(row['archived'])
        if row['repository']:
            project['repository'] = row['repository']
        project['tickets'] = [
            dict(t) for t in db.execute("""
                SELECT t.*,a.task_id IS NOT NULL AS archived FROM tasks t
                LEFT JOIN archived_tasks a ON a.project_id=t.project_id AND a.task_id=t.id
                WHERE t.project_id=? ORDER BY t.id
            """, (row['id'],))
        ]
        for task in project['tickets']:
            task['omitted'] = bool(task['omitted'])
            task['archived'] = bool(task['archived'])
        projects.append(project)
    docs = [dict(row) for row in db.execute('SELECT * FROM project_documents ORDER BY project_id,name')]
    long_spec = {d['project_id'] for d in docs if d['name'].upper() == 'SPECIFICATION.MD'}
    for doc in docs:
        if doc['name'].upper() == 'SPEC.MD' and doc['project_id'] in long_spec:
            doc['name'] = 'SPEC-ADDITIONAL.md'
data['projects'] = projects
data['documents'] = docs
fd = os.open(output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, 'w') as file:
    json.dump(data, file, indent=2)
print(f"{len(projects)} projects, {sum(len(p['tickets']) for p in projects)} tickets, {len(docs)} project documents")
