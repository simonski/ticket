# Deploy Ticket

Set `TICKET_URL` in `.env` to the public HTTPS origin used by your reverse proxy or tailnet. The container publishes port 8080 on host loopback for the reverse proxy and stores its SQLite database in `./data/ticket-server.db`. The default container user is UID and GID 1000. If upgrading an older root-run container, back up its database and give the configured user ownership of the database directory and files before starting the new image.

```sh
make setup
```

Review `.env`, then set the administrator password in a one-off container and start the service.

```sh
make admin-password
make up
make logs
```

To apply a new release, set `TICKET_IMAGE` in `.env` to the verified image index digest from the release. Run `docker compose --env-file .env pull ticket`, then `make up`. Confirm the container is healthy and `docker inspect` reports the expected image reference. Record that digest for rollback. When upgrading the old deployment bundle, run `docker compose --env-file .env up -d --remove-orphans` once to remove its Watchtower sidecar.

To import a backup from the previous schema, run `tk migrate-ticket` with a distinct destination file and verify the import before deploying it. [Server guide](../docs/TICKET_SERVER.md)
