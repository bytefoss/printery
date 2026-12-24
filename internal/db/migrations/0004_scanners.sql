CREATE TABLE scanners (device_id TEXT PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE, uri TEXT NOT NULL);
-- Names are copied in, so the log survives a removed device or user.
CREATE TABLE scans (id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
  username TEXT NOT NULL, device_name TEXT NOT NULL, pages INTEGER NOT NULL, format TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX scans_user ON scans(user_id, id);
