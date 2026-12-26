-- Preferences only. Measurements, sockets and repository data stay in memory.
CREATE TABLE monitoring_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    configuration TEXT NOT NULL CHECK (json_valid(configuration)),
    updated_at TEXT NOT NULL
);
