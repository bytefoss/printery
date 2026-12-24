CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL, role TEXT NOT NULL CHECK (role IN ('admin','user')),
  is_guest INTEGER NOT NULL DEFAULT 0, monthly_page_quota INTEGER, created_at INTEGER NOT NULL);
CREATE TABLE sessions (token_hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE devices (id TEXT PRIMARY KEY, name TEXT NOT NULL, uuid TEXT UNIQUE, host TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE printers (device_id TEXT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE, uri TEXT NOT NULL,
  capabilities_json TEXT, capabilities_at INTEGER, defaults_json TEXT, ppd_path TEXT, airprint_shared INTEGER NOT NULL DEFAULT 0);
CREATE TABLE files (id TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  original_name TEXT NOT NULL, kind TEXT NOT NULL, size INTEGER NOT NULL, pages INTEGER NOT NULL,
  path TEXT NOT NULL, print_path TEXT NOT NULL, created_at INTEGER NOT NULL, deleted_at INTEGER);
CREATE TABLE jobs (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id) ON DELETE SET NULL, owner_label TEXT,
  device_id TEXT REFERENCES devices(id) ON DELETE SET NULL, file_id TEXT REFERENCES files(id),
  cups_job_id INTEGER, options_json TEXT NOT NULL, pages_charged INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL CHECK (state IN ('queued','printing','done','failed','cancelled')), state_reason TEXT,
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX jobs_cups ON jobs(cups_job_id);
CREATE INDEX jobs_user ON jobs(user_id, created_at);
