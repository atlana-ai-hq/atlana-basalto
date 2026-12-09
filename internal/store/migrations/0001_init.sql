CREATE TABLE sessions (
  id INTEGER PRIMARY KEY,
  namespace TEXT NOT NULL,
  agent TEXT NOT NULL,
  source TEXT NOT NULL,
  external_id TEXT NOT NULL,
  project_path TEXT, git_branch TEXT, title TEXT, model TEXT,
  started_at TEXT NOT NULL, ended_at TEXT,
  UNIQUE (namespace, agent, external_id)
);
CREATE INDEX sessions_ns_started ON sessions(namespace, started_at);

CREATE TABLE events (
  id INTEGER PRIMARY KEY,
  session_id INTEGER NOT NULL REFERENCES sessions(id),
  seq INTEGER NOT NULL,
  ts TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('prompt','decision','error','file_touch','session_start','session_end')),
  tool_name TEXT,
  text TEXT NOT NULL DEFAULT '',
  payload TEXT,
  truncated INTEGER NOT NULL DEFAULT 0,
  dedupe_key TEXT NOT NULL,
  UNIQUE (session_id, seq),
  UNIQUE (session_id, dedupe_key)
);

CREATE TABLE files (id INTEGER PRIMARY KEY, event_id INTEGER NOT NULL REFERENCES events(id),
  session_id INTEGER NOT NULL, path TEXT NOT NULL,
  op TEXT NOT NULL CHECK (op IN ('read','edit','write','delete','ref')));
CREATE INDEX files_path ON files(path);
CREATE INDEX files_session ON files(session_id);

CREATE TABLE errors (id INTEGER PRIMARY KEY, event_id INTEGER NOT NULL REFERENCES events(id),
  session_id INTEGER NOT NULL, tool_name TEXT, exit_code INTEGER,
  signature TEXT NOT NULL, message TEXT NOT NULL);
CREATE INDEX errors_signature ON errors(signature);

CREATE TABLE redactions (id INTEGER PRIMARY KEY, event_id INTEGER NOT NULL REFERENCES events(id),
  field TEXT NOT NULL, rule TEXT NOT NULL, count INTEGER NOT NULL);

CREATE VIRTUAL TABLE events_fts USING fts5(text, tool_name, content='events', content_rowid='id',
  tokenize='unicode61 remove_diacritics 2');

CREATE TABLE session_digests (session_id INTEGER PRIMARY KEY, title TEXT, first_prompt TEXT,
  n_events INTEGER, n_files INTEGER, n_errors INTEGER, last_decision TEXT, built_at TEXT, builder_version INTEGER);

-- FTS sync (external content).
CREATE TRIGGER events_fts_ai AFTER INSERT ON events BEGIN
  INSERT INTO events_fts(rowid, text, tool_name) VALUES (new.id, new.text, new.tool_name);
END;
CREATE TRIGGER events_fts_ad AFTER DELETE ON events BEGIN
  INSERT INTO events_fts(events_fts, rowid, text, tool_name) VALUES ('delete', old.id, old.text, old.tool_name);
END;
CREATE TRIGGER events_fts_au AFTER UPDATE ON events BEGIN
  INSERT INTO events_fts(events_fts, rowid, text, tool_name) VALUES ('delete', old.id, old.text, old.tool_name);
  INSERT INTO events_fts(rowid, text, tool_name) VALUES (new.id, new.text, new.tool_name);
END;

-- Immutability: events are append-only unless a maintenance transaction
-- has set meta.maintenance = '1' (see Store.Maintenance).
CREATE TRIGGER events_no_update BEFORE UPDATE ON events
WHEN coalesce((SELECT value FROM meta WHERE key = 'maintenance'), '0') <> '1'
BEGIN SELECT RAISE(ABORT, 'events are immutable'); END;
CREATE TRIGGER events_no_delete BEFORE DELETE ON events
WHEN coalesce((SELECT value FROM meta WHERE key = 'maintenance'), '0') <> '1'
BEGIN SELECT RAISE(ABORT, 'events are immutable'); END;
