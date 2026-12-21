ALTER TABLE service_environment_files ADD COLUMN required INTEGER NOT NULL DEFAULT 0 CHECK(required IN (0,1));

CREATE TABLE profiles (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
    name_key TEXT NOT NULL,
    description TEXT NOT NULL CHECK(length(description)<=500),
    icon TEXT NOT NULL,
    color TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0 CHECK(is_default IN (0,1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(workspace_id,name_key)
) STRICT;
CREATE UNIQUE INDEX profile_workspace_key ON profiles(workspace_id,id);
CREATE UNIQUE INDEX one_default_profile ON profiles(workspace_id) WHERE is_default=1;

-- A missing row means that the service inherits its base configuration.
CREATE TABLE profile_services (
    profile_id TEXT NOT NULL,
    service_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    participation TEXT NOT NULL CHECK(participation IN ('inherit','root','available','excluded')),
    execution_mode TEXT NOT NULL CHECK(execution_mode IN ('','local','external','docker')),
    startup_condition TEXT NOT NULL CHECK(startup_condition IN ('','running','ready')),
    endpoints_json TEXT NOT NULL CHECK(json_type(endpoints_json)='array'),
    PRIMARY KEY(profile_id,service_id),
    FOREIGN KEY(workspace_id,profile_id) REFERENCES profiles(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,service_id) REFERENCES services(workspace_id,id) ON DELETE CASCADE
) STRICT;
CREATE INDEX profile_service_reverse ON profile_services(workspace_id,service_id);

-- Holds metadata only. Values live in the system keyring, in backend memory
-- or in a named host variable.
CREATE TABLE secret_references (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT NOT NULL CHECK(length(description)<=500),
    storage TEXT NOT NULL CHECK(storage IN ('keyring','session','environment')),
    variable TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK((storage='environment')=(variable<>'')),
    UNIQUE(workspace_id,name)
) STRICT;
CREATE UNIQUE INDEX secret_workspace_key ON secret_references(workspace_id,id);

-- One table covers every persisted scope. NULL text declares a variable
-- without defining it, which differs from an empty string.
CREATE TABLE environment_variables (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    scope TEXT NOT NULL CHECK(scope IN ('workspace','service','profile','profile_service')),
    service_id TEXT,
    profile_id TEXT,
    position INTEGER NOT NULL,
    name TEXT NOT NULL,
    value_type TEXT NOT NULL CHECK(value_type IN ('plain','interpolated','secret')),
    value TEXT,
    secret_id TEXT,
    description TEXT NOT NULL CHECK(length(description)<=500),
    required INTEGER NOT NULL CHECK(required IN (0,1)),
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    CHECK((scope IN ('service','profile_service'))=(service_id IS NOT NULL)),
    CHECK((scope IN ('profile','profile_service'))=(profile_id IS NOT NULL)),
    CHECK((value_type='secret')=(secret_id IS NOT NULL)),
    CHECK(value_type<>'secret' OR value IS NULL),
    FOREIGN KEY(workspace_id,service_id) REFERENCES services(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,profile_id) REFERENCES profiles(workspace_id,id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,secret_id) REFERENCES secret_references(workspace_id,id) DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE UNIQUE INDEX environment_scope_key ON environment_variables(workspace_id,scope,ifnull(service_id,''),ifnull(profile_id,''),name);
CREATE INDEX environment_secret ON environment_variables(secret_id);

-- The selected profile is only a choice in the UI. The applied profile shapes
-- launches. Neither records runtime ownership.
CREATE TABLE workspace_settings (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    inheritance TEXT NOT NULL DEFAULT 'developer' CHECK(inheritance IN ('developer','minimal')),
    selected_profile_id TEXT REFERENCES profiles(id) ON DELETE SET NULL,
    applied_profile_id TEXT REFERENCES profiles(id) ON DELETE SET NULL,
    applied_state TEXT NOT NULL DEFAULT '' CHECK(applied_state IN ('','applying','applied','partial'))
) STRICT;
