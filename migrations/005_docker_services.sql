-- Links an endpoint to a published container port. The live host mapping is
-- resolved from Docker, so automatically assigned host ports stay correct.
ALTER TABLE service_endpoints ADD COLUMN container_port TEXT NOT NULL DEFAULT '';

CREATE TABLE docker_services (
    service_id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    engine_id TEXT NOT NULL CHECK(length(engine_id) BETWEEN 1 AND 256),
    container_id TEXT NOT NULL CHECK(length(container_id)=64),
    container_name TEXT NOT NULL,
    image_reference TEXT NOT NULL,
    management_mode TEXT NOT NULL DEFAULT 'monitor' CHECK(management_mode IN ('monitor','managed')),
    auto_start INTEGER NOT NULL DEFAULT 0 CHECK(auto_start IN (0,1)),
    auto_stop INTEGER NOT NULL DEFAULT 0 CHECK(auto_stop IN (0,1)),
    stop_timeout_seconds INTEGER CHECK(stop_timeout_seconds BETWEEN 1 AND 120),
    collect_logs INTEGER NOT NULL DEFAULT 1 CHECK(collect_logs IN (0,1)),
    native_health INTEGER NOT NULL DEFAULT 0 CHECK(native_health IN (0,1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK(management_mode='managed' OR (auto_start=0 AND auto_stop=0)),
    UNIQUE(workspace_id,engine_id,container_id),
    FOREIGN KEY(workspace_id,service_id) REFERENCES services(workspace_id,id) ON DELETE CASCADE
) STRICT;
CREATE INDEX docker_container ON docker_services(engine_id,container_id);
