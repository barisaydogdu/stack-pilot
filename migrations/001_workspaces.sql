CREATE TABLE workspaces (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL CHECK (name = trim(name) AND length(name) BETWEEN 1 AND 80),
    name_key TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 500),
    root_directory TEXT NOT NULL DEFAULT '',
    icon TEXT NOT NULL,
    color TEXT NOT NULL,
    is_pinned INTEGER NOT NULL DEFAULT 0 CHECK (is_pinned IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    last_opened_at TEXT
) STRICT;

CREATE INDEX workspaces_recent ON workspaces (is_pinned DESC, last_opened_at DESC, created_at DESC);
CREATE INDEX workspaces_created ON workspaces (created_at DESC);
