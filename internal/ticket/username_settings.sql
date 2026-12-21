CREATE TABLE username_credentials (
 username TEXT PRIMARY KEY COLLATE NOCASE,
 account TEXT UNIQUE NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
 hash TEXT NOT NULL
);
INSERT INTO settings(key,value) VALUES ('registration','disabled') ON CONFLICT DO NOTHING;
