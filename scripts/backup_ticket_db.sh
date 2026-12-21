#!/usr/bin/env bash
set -euo pipefail

python3 - "${TICKET_DB_PATH:-ticket-server.db}" "${BACKUP_DIR:-backups}" <<'PY'
from contextlib import closing
from datetime import datetime, timezone
from pathlib import Path
import os
import sqlite3
import sys

source = Path(sys.argv[1]).resolve(strict=True)
directory = Path(sys.argv[2])
directory.mkdir(parents=True, exist_ok=True)
stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True)) as live:
    destination = directory / f"ticket-{stamp}.db"
    os.close(os.open(destination, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600))
    try:
        with closing(sqlite3.connect(destination)) as snapshot:
            live.backup(snapshot)
            if snapshot.execute("PRAGMA quick_check").fetchone() != ("ok",):
                raise RuntimeError("backup did not pass SQLite quick_check")
    except BaseException:
        destination.unlink()
        raise
print(destination)
PY
