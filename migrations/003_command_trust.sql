ALTER TABLE services ADD COLUMN trusted INTEGER NOT NULL DEFAULT 0 CHECK(trusted IN (0,1));

CREATE TRIGGER revoke_command_trust
AFTER UPDATE OF execution_mode, working_directory, executable, arguments_json ON services
WHEN NEW.execution_mode != OLD.execution_mode
  OR NEW.working_directory != OLD.working_directory
  OR NEW.executable != OLD.executable
  OR NEW.arguments_json != OLD.arguments_json
BEGIN
    UPDATE services SET trusted=0 WHERE id=NEW.id;
END;
