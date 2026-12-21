# Backup and restore

Create a consistent backup with SQLite’s online backup API.

```sh
TICKET_DB_PATH=/path/to/ticket-server.db BACKUP_DIR=/path/to/backups make backup-db
```

For a restore, stop the server and start it with `tk server --db /path/to/backup.db` while verifying project counts, issue counts and access. Keep the original database and backup until the restored instance has been checked.

Use `tk migrate-ticket --source old-backup.db --db new-ticket.db --dry-run` to rehearse migration from the previous schema. [Migration guide](./TICKET_SERVER.md#migrate-data)
