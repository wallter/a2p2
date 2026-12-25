package store

// grantsStep brings a home of version 29 to 30: who may see and write here
// from elsewhere, and the log of what they did (D230).
const grantsStep = `
CREATE TABLE grants (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, who TEXT NOT NULL, name TEXT NOT NULL, may TEXT NOT NULL, origin TEXT NOT NULL,
  created INTEGER NOT NULL, until INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0,
  ended INTEGER NOT NULL DEFAULT 0, why TEXT NOT NULL DEFAULT '',
  rev INTEGER NOT NULL DEFAULT 1, dismissed INTEGER NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX grants_open ON grants (kind, who) WHERE ended = 0;
CREATE TABLE remote_log (
  at INTEGER NOT NULL, who TEXT NOT NULL, op TEXT NOT NULL, about TEXT NOT NULL, result TEXT NOT NULL);
`
