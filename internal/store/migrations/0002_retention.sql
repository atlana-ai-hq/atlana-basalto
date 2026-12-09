-- Retention (ADR: data-model § Retenção): a global default in meta and
-- per-namespace overrides, applied when purge runs.
INSERT INTO meta(key, value) VALUES ('retention_days', '90')
  ON CONFLICT(key) DO NOTHING;
CREATE TABLE retention (
  namespace TEXT PRIMARY KEY,
  days INTEGER NOT NULL CHECK (days > 0)
);
