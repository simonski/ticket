#!/bin/sh
set -eu

if [ "$#" -gt 0 ]; then
  exec tk "$@"
fi

ticket_data_dir="${TICKET_DATA_DIR:-/data}"
mkdir -p "$ticket_data_dir"
exec tk server --db "${TICKET_DB_PATH:-$ticket_data_dir/ticket-server.db}" \
  --addr "${TICKET_SERVER_ADDR:-0.0.0.0:8080}" --url "${TICKET_URL:-http://127.0.0.1:8080}"
