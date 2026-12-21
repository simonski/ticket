CREATE TABLE local_admin_password (
 id INTEGER PRIMARY KEY CHECK(id=1), hash TEXT NOT NULL
);
INSERT INTO local_admin_password (id,hash) VALUES (1,'');
INSERT INTO accounts (id,name,state,admin) VALUES ('local-admin','admin','unregistered',1);

CREATE TABLE google_settings (
 id INTEGER PRIMARY KEY CHECK(id=1), enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 client_id TEXT NOT NULL, client_secret TEXT NOT NULL, revision INTEGER NOT NULL
);
INSERT INTO google_settings (id,enabled,client_id,client_secret,revision) VALUES (1,0,'','',0);
