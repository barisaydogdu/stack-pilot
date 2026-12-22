import { useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight } from "lucide-react";
import { Button } from "../../components/ui/button";
import type { ApiError } from "../../services/api";
import { useFlow } from "../orchestration/useFlow";
import { inherited, profiles, useProfiles } from "../profiles/api";
import { Transition } from "../profiles/Transition";
import { Modal } from "../services/common";
import { services, type Service } from "../services/model";
import { active } from "../services/runtime";
import {
  addressOf,
  modes,
  primary,
  useConnections,
  useRemote,
  useRemoteRefresh,
} from "./api";
import "./remote.css";

// Modes that the saved configuration of a service can support.
export const supported = (s: Service, profile: boolean) =>
  Object.keys(modes).filter((k) =>
    k === "local"
      ? !s.docker && !!s.executable && !!s.working_directory
      : k === "docker"
        ? !!s.docker
        : profile || !s.docker,
  );

export function ModeDialog({
  item: s,
  initial,
  saved,
  close,
}: {
  item: Service;
  initial: string;
  saved: () => Promise<unknown>;
  close: () => void;
}) {
  const id = s.workspace_id;
  const f = useFlow();
  const { data: list } = useProfiles(id);
  const { data: remotes } = useRemote(id);
  const { data: connections } = useConnections(id);
  const refresh = useRemoteRefresh(id);
  const [picked, pick] = useState<string>();
  const [mode, setMode] = useState(initial);
  const [target, setTarget] = useState<string>();
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const [applying, apply] = useState(false);
  const scope = picked ?? list?.applied_profile_id ?? "";
  const profile = list?.profiles.find((p) => p.id === scope);
  const environments = remotes?.environments ?? [];
  const environment = profile
    ? environments.find(
        (e) => e.id === (target ?? profile.remote_environment_id),
      )
    : environments.find((e) => e.is_default);
  const connection = connections?.find((c) => c.service_id === s.id);
  const now = connection?.endpoints.length
    ? primary(connection.endpoints)
    : undefined;
  const wanted =
    environment?.endpoints.filter((e) => e.service_id === s.id && e.enabled) ??
    [];
  const next = mode === "remote" ? primary(wanted) : primary(s.endpoints);
  const running = active(f.controls.byId.get(s.id));
  const allowed = supported(s, !!profile);
  const problem = !allowed.includes(mode)
    ? "Use a profile to change the mode of a registered container."
    : mode !== "remote"
      ? ""
      : !environment
        ? profile
          ? "Select a remote environment for this profile."
          : "Set a default remote environment for the base workspace first."
        : !wanted.length
          ? "The " +
            environment.name +
            " environment does not define an endpoint for " +
            s.name +
            "."
          : wanted.some((e) => !e.approved)
            ? "Review and approve the " + environment.name + " endpoint first."
            : "";
  const blocked =
    !profile && running && mode !== s.execution_mode
      ? "Stop " +
        s.name +
        " before you change its saved mode, or choose a profile to switch it without a gap."
      : "";
  const links = f
    .outgoing(s.id)
    .filter((e) => e.enabled && e.relationship_type !== "informational");
  async function save(preview: boolean) {
    setBusy(true);
    setError(undefined);
    try {
      if (profile) {
        const own =
          profile.services.find((o) => o.service_id === s.id) ??
          inherited(s.id);
        await profiles.update(profile.id, {
          ...(mode === "remote" &&
            environment && { remote_environment_id: environment.id }),
          services: [
            ...profile.services.filter((o) => o.service_id !== s.id),
            {
              ...own,
              execution_mode: mode === s.execution_mode ? "" : mode,
            },
          ],
        });
      } else
        await services.edit(s.id, {
          execution_mode: mode as Service["execution_mode"],
        });
      await Promise.all([refresh(), saved()]);
      if (preview) apply(true);
      else close();
    } catch (e) {
      setError(e as ApiError);
    } finally {
      setBusy(false);
    }
  }
  if (applying)
    return (
      <Transition workspace={id} id={scope} action="apply" close={close} />
    );
  return (
    <Modal title={"Change mode · " + s.name} close={close} busy={busy}>
      <div className="sp-body">
        <div className="sp-pair">
          <label>
            Mode
            <select value={mode} onChange={(e) => setMode(e.target.value)}>
              {Object.entries(modes)
                .filter(([k]) => supported(s, true).includes(k))
                .map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
            </select>
          </label>
          <label>
            Change it in
            <select value={scope} onChange={(e) => pick(e.target.value)}>
              <option value="">Base workspace</option>
              {list?.profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                  {p.id === list.applied_profile_id && " (applied)"}
                </option>
              ))}
            </select>
          </label>
          {mode === "remote" && profile && (
            <label>
              Remote environment of {profile.name}
              <select
                value={environment?.id ?? ""}
                onChange={(e) => setTarget(e.target.value)}
              >
                <option value="">Choose</option>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
        <section className="flow-card" aria-label="Impact">
          <div className="sp-row flex-wrap">
            <code>{now ? now.address : "No endpoint"}</code>
            <ArrowRight size={14} />
            <code>{next ? addressOf(next) : "No endpoint"}</code>
            {mode === "remote" && environment && (
              <small className="tag">{environment.name}</small>
            )}
          </div>
          {connection?.consumers.map((c) => (
            <div key={c.service_id}>
              {c.name}
              <small className="block">
                {[
                  c.keys.join(", ") || "No environment mapping",
                  c.running &&
                    c.keys.length > 0 &&
                    "Restart required to use the new address",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </small>
            </div>
          ))}
          {!connection?.consumers.length && (
            <small>No other service uses {s.name}.</small>
          )}
          {mode === "remote" && links.length > 0 && (
            <small>
              {s.name} no longer needs these here:{" "}
              {links.map((e) => f.name(e.target_service_id)).join(", ")}. They
              stay included when another local service needs them.
            </small>
          )}
        </section>
        {(problem || blocked) && (
          <p className="sp-warning blocking">
            <span>
              {problem || blocked}{" "}
              {mode === "remote" && problem && (
                <Link
                  className="flow-link"
                  to={"/workspaces/" + id + "/remote-environments"}
                  state={{ service: s.id, environment: environment?.name }}
                >
                  Open Remote Environments
                </Link>
              )}
            </span>
          </p>
        )}
        <p>
          Saving changes the configuration only. Running applications keep their
          current addresses until you apply the change.
        </p>
        {error && (
          <p className="red" role="alert">
            {Object.values(error.fields ?? {})[0] ?? error.message}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        <Button
          variant="outline"
          disabled={busy || !!problem || !!blocked}
          onClick={() => save(false)}
        >
          Save only
        </Button>
        <Button
          disabled={busy || !!problem || !!blocked}
          onClick={() => save(true)}
        >
          Save and preview
        </Button>
      </footer>
    </Modal>
  );
}
