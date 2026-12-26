import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../components/ui/button";
import type { ApiError } from "../../services/api";
import {
  environment,
  storages,
  useEnvironment,
  type Secret,
} from "../environment/api";
import {
  Problem,
  SecretFields,
  useSecretDraft,
} from "../environment/Variables";
import { Modal, Options } from "../services/common";
import {
  addressOf,
  hasPath,
  networks,
  optionalTLS,
  ports,
  protocols,
  remote,
  useRemoteRefresh,
  type Readiness,
  type RemoteEndpoint,
  type RemoteEnvironment,
  type RemoteInput,
} from "./api";
import "../orchestration/flow.css";
import "../environment/environment.css";
import "./remote.css";

export type Errors = Record<string, string>;
export const blankEndpoint = (environment_id = ""): RemoteInput => ({
  environment_id,
  endpoint_key: "",
  name: "",
  protocol: "https",
  host: "",
  port: 443,
  base_path: "",
  tls_enabled: true,
  is_primary: true,
  enabled: true,
  approved: false,
  network_access: "public",
  readiness: null,
  auth_type: "",
  auth_name: "",
  secret_id: "",
});
const inputOf = (e: RemoteEndpoint): RemoteInput => ({
  ...blankEndpoint(e.environment_id),
  ...Object.fromEntries(
    Object.keys(blankEndpoint()).map((k) => [k, e[k as keyof RemoteEndpoint]]),
  ),
});

const checks: Record<string, string> = {
  http: "HTTP request",
  grpc: "gRPC health",
  websocket: "WebSocket handshake",
  postgresql: "PostgreSQL SELECT 1",
  redis: "Redis / Valkey PING",
  amqp: "RabbitMQ channel",
  tcp: "Network connection only",
};
const kinds = (protocol: string) =>
  ({
    http: ["http", "tcp"],
    https: ["http", "tcp"],
    ws: ["websocket", "http", "tcp"],
    wss: ["websocket", "http", "tcp"],
    grpc: ["grpc", "tcp"],
    grpc_tls: ["grpc", "tcp"],
    postgresql: ["postgresql", "tcp"],
    redis: ["redis", "tcp"],
    valkey: ["redis", "tcp"],
    amqp: ["amqp", "tcp"],
    amqps: ["amqp", "tcp"],
  })[protocol] ?? ["tcp"];
const auths: Record<string, string> = {
  bearer: "Bearer token",
  header: "Request header",
  basic: "Username and password",
  password: "Password",
};
const authsOf = (protocol: string) =>
  hasPath(protocol)
    ? ["bearer", "header", "basic"]
    : protocol.startsWith("grpc")
      ? ["bearer"]
      : protocol === "tcp"
        ? []
        : ["password"];
// Slower than local checks, because the environment is shared.
export const readinessOf = (type: string, path = ""): Readiness => ({
  type,
  enabled: true,
  timeout_ms: 5000,
  startup_timeout_ms: 15000,
  interval_ms: 30000,
  startup_interval_ms: 2000,
  initial_delay_ms: 0,
  failure_threshold: 3,
  success_threshold: 1,
  path: type === "http" ? path + "/health" : path,
  expected_status: "200",
  method: "GET",
  tls: false,
  grpc_service: "",
  database: "",
  username: "",
  password_env: "",
  virtual_host: "/",
});
export const strategy = (r: Readiness | null) =>
  r ? checks[r.type] : "No check";

type Set = (change: Partial<RemoteInput>) => void;
// A destination change needs a new review, also on the server.
export function withReview(e: RemoteInput, change: Partial<RemoteInput>) {
  const next = { ...e, ...change };
  const moved = (
    [
      "protocol",
      "host",
      "port",
      "tls_enabled",
      "network_access",
      "auth_type",
      "secret_id",
    ] as const
  ).some((k) => next[k] !== e[k]);
  if (moved && !("approved" in change)) next.approved = false;
  return next;
}

export function AddressFields({
  value: e,
  set,
  errors = {},
  environments,
}: {
  value: RemoteInput;
  set: Set;
  errors?: Errors;
  environments?: RemoteEnvironment[];
}) {
  function protocol(next: string) {
    set({
      protocol: next,
      port: ports[next] ?? 0,
      tls_enabled:
        ["https", "wss", "grpc_tls", "amqps"].includes(next) ||
        optionalTLS(next),
      base_path: hasPath(next) ? e.base_path : "",
      auth_type: "",
      auth_name: "",
      secret_id: "",
      readiness:
        e.readiness && kinds(next).includes(e.readiness.type)
          ? e.readiness
          : null,
    });
  }
  return (
    <>
      {environments && (
        <label>
          Remote environment
          <select
            value={e.environment_id}
            onChange={(ev) => set({ environment_id: ev.target.value })}
          >
            <option value="">Choose</option>
            {environments.map((x) => (
              <option key={x.id} value={x.id}>
                {x.name}
              </option>
            ))}
          </select>
          <Problem text={errors.environment_id} />
        </label>
      )}
      <div className="sp-pair">
        <label>
          Endpoint name
          <input
            placeholder="HTTP"
            value={e.name}
            onChange={(ev) => set({ name: ev.target.value })}
          />
          <Problem text={errors.name ?? errors.endpoint_key} />
        </label>
        <label>
          Protocol
          <select
            value={e.protocol}
            onChange={(ev) => protocol(ev.target.value)}
          >
            <Options values={protocols} />
          </select>
          <Problem text={errors.protocol} />
        </label>
        <label>
          Host
          <input
            className="mono"
            spellCheck={false}
            placeholder="orders.staging.example.com"
            value={e.host}
            onChange={(ev) => set({ host: ev.target.value })}
          />
          <Problem text={errors.host} />
        </label>
        <label>
          Port
          <input
            className="mono"
            type="number"
            min="1"
            max="65535"
            value={e.port || ""}
            onChange={(ev) => set({ port: Number(ev.target.value) })}
          />
          <Problem text={errors.port} />
        </label>
        {hasPath(e.protocol) && (
          <label>
            Base path
            <input
              className="mono"
              placeholder="/api"
              value={e.base_path}
              onChange={(ev) => set({ base_path: ev.target.value })}
            />
            <Problem text={errors.base_path} />
          </label>
        )}
        <label>
          Network access
          <select
            value={e.network_access}
            onChange={(ev) =>
              set({
                network_access: ev.target
                  .value as RemoteInput["network_access"],
              })
            }
          >
            <Options values={networks} />
          </select>
          <Problem text={errors.network_access} />
        </label>
      </div>
      <div className="sp-row flex-wrap">
        {optionalTLS(e.protocol) && (
          <label className="sp-check">
            <input
              type="checkbox"
              checked={e.tls_enabled}
              onChange={(ev) => set({ tls_enabled: ev.target.checked })}
            />
            Use TLS
          </label>
        )}
        <label className="sp-check">
          <input
            type="checkbox"
            checked={e.is_primary}
            onChange={(ev) => set({ is_primary: ev.target.checked })}
          />
          Primary endpoint
        </label>
        <label className="sp-check">
          <input
            type="checkbox"
            checked={e.enabled}
            onChange={(ev) => set({ enabled: ev.target.checked })}
          />
          Enabled
        </label>
      </div>
      <small>
        Enter no credentials in the host or path. Link-local and metadata
        addresses are always blocked.
      </small>
    </>
  );
}

function SecretPicker({
  workspace,
  value,
  set,
  error,
}: {
  workspace: string;
  value: string;
  set: (id: string) => void;
  error?: string;
}) {
  const { data } = useEnvironment(workspace);
  const client = useQueryClient();
  const draft = useSecretDraft("REMOTE_CHECK_TOKEN");
  const [creating, create] = useState(false);
  const [problem, setProblem] = useState<ApiError>();
  async function save() {
    setProblem(undefined);
    try {
      const made: Secret = await environment.createSecret(
        workspace,
        draft.body(),
      );
      await client.invalidateQueries({ queryKey: ["environment", workspace] });
      set(made.id);
      create(false);
    } catch (e) {
      setProblem(e as ApiError);
    } finally {
      draft.clear();
    }
  }
  return (
    <>
      <label>
        Credential
        <select
          value={creating ? "new" : value}
          onChange={(e) => {
            create(e.target.value === "new");
            set(e.target.value === "new" ? "" : e.target.value);
          }}
        >
          <option value="">Choose a secret</option>
          {data?.secrets.map((s) => (
            <option key={s.id} value={s.id}>
              {s.name} · {storages[s.storage]}
            </option>
          ))}
          <option value="new">Create a new secret</option>
        </select>
        <Problem text={error} />
      </label>
      {creating && (
        <div className="flow-card">
          <SecretFields draft={draft} errors={problem?.fields ?? {}} />
          {problem && !problem.fields && <Problem text={problem.message} />}
          <Button type="button" size="sm" variant="outline" onClick={save}>
            Save secret
          </Button>
        </div>
      )}
    </>
  );
}

export function AvailabilityFields({
  workspace,
  value: e,
  set,
  errors = {},
}: {
  workspace: string;
  value: RemoteInput;
  set: Set;
  errors?: Errors;
}) {
  const r = e.readiness;
  const patch = (p: Partial<Readiness>) => set({ readiness: { ...r!, ...p } });
  const text = (key: keyof Readiness, title: string, hint?: string) => (
    <label>
      {title}
      <input
        className="mono"
        placeholder={hint}
        value={String(r?.[key] ?? "")}
        onChange={(ev) => patch({ [key]: ev.target.value })}
      />
    </label>
  );
  const number = (key: keyof Readiness, title: string, min: number) => (
    <label>
      {title}
      <input
        type="number"
        min={min}
        value={Number(r?.[key]) / 1000}
        onChange={(ev) => patch({ [key]: Number(ev.target.value) * 1000 })}
      />
    </label>
  );
  return (
    <>
      <label>
        Availability strategy
        <select
          value={r?.type ?? ""}
          onChange={(ev) =>
            set({
              readiness: ev.target.value
                ? readinessOf(ev.target.value, e.base_path)
                : null,
              ...(["", "tcp"].includes(ev.target.value) && {
                auth_type: "" as const,
                auth_name: "",
                secret_id: "",
              }),
            })
          }
        >
          <option value="">No check</option>
          {kinds(e.protocol).map((k) => (
            <option key={k} value={k}>
              {checks[k]}
            </option>
          ))}
        </select>
        <Problem text={errors.readiness} />
      </label>
      {!r && (
        <small>
          Without a check this endpoint stays Unchecked, and services that need
          it start without waiting.
        </small>
      )}
      {r && (
        <>
          <div className="sp-pair">
            {["http", "websocket"].includes(r.type) &&
              text("path", "Health endpoint", "/health")}
            {r.type === "http" && text("expected_status", "Expected status")}
            {r.type === "grpc" &&
              text("grpc_service", "gRPC service (optional)")}
            {["postgresql", "redis"].includes(r.type) &&
              text("database", "Database")}
            {["postgresql", "redis", "amqp"].includes(r.type) &&
              text("username", "Username")}
            {r.type === "amqp" && text("virtual_host", "Virtual host")}
            {number("timeout_ms", "Timeout (seconds)", 1)}
            {number("interval_ms", "Check every (seconds)", 10)}
          </div>
          {r.type !== "tcp" && authsOf(e.protocol).length > 0 && (
            <>
              <div className="sp-pair">
                <label>
                  Health check authentication
                  <select
                    value={e.auth_type}
                    onChange={(ev) =>
                      set({
                        auth_type: ev.target.value as RemoteInput["auth_type"],
                        ...(!ev.target.value && {
                          auth_name: "",
                          secret_id: "",
                        }),
                      })
                    }
                  >
                    <option value="">None</option>
                    {authsOf(e.protocol).map((k) => (
                      <option key={k} value={k}>
                        {auths[k]}
                      </option>
                    ))}
                  </select>
                  <Problem text={errors.auth_type} />
                </label>
                {["header", "basic"].includes(e.auth_type) && (
                  <label>
                    {e.auth_type === "header" ? "Header name" : "Username"}
                    <input
                      className="mono"
                      value={e.auth_name}
                      onChange={(ev) => set({ auth_name: ev.target.value })}
                    />
                    <Problem text={errors.auth_name} />
                  </label>
                )}
              </div>
              {e.auth_type && (
                <SecretPicker
                  workspace={workspace}
                  value={e.secret_id}
                  set={(secret_id) => set({ secret_id })}
                  error={errors.secret_id}
                />
              )}
              <small>
                Used only for this check. Applications receive credentials
                through their own environment.
              </small>
            </>
          )}
        </>
      )}
    </>
  );
}

export function Approval({ value: e, set }: { value: RemoteInput; set: Set }) {
  return (
    <label className="sp-check approval">
      <input
        type="checkbox"
        checked={e.approved}
        disabled={!e.host}
        onChange={(ev) => set({ approved: ev.target.checked })}
      />
      <span>
        I reviewed this destination. StackPilot may connect to{" "}
        <code>{e.host ? addressOf(e) : "this endpoint"}</code>
      </span>
    </label>
  );
}

export function EndpointDialog({
  workspace,
  service,
  environment: env,
  endpoint,
  first = true,
  close,
}: {
  workspace: string;
  service: { id: string; name: string };
  environment: RemoteEnvironment;
  endpoint?: RemoteEndpoint;
  first?: boolean;
  close: () => void;
}) {
  const [value, setValue] = useState<RemoteInput>(() =>
    endpoint
      ? inputOf(endpoint)
      : { ...blankEndpoint(env.id), is_primary: first },
  );
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const refresh = useRemoteRefresh(workspace);
  const set: Set = (change) => {
    setError(undefined);
    setValue((old) => withReview(old, change));
  };
  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      if (endpoint) await remote.edit(endpoint.id, value);
      else await remote.add(service.id, value);
      await refresh();
      close();
    } catch (e) {
      setError(e as ApiError);
    } finally {
      setBusy(false);
    }
  }
  const errors = error?.fields ?? {};
  return (
    <Modal
      title={
        (endpoint ? "Edit endpoint" : "Add endpoint") +
        " · " +
        service.name +
        " · " +
        env.name
      }
      kind="stacked"
      close={close}
      busy={busy}
    >
      <form
        className="contents"
        onSubmit={(e) => {
          e.preventDefault();
          e.stopPropagation();
          void save();
        }}
      >
        <div className="sp-body">
          <AddressFields value={value} set={set} errors={errors} />
          <AvailabilityFields
            workspace={workspace}
            value={value}
            set={set}
            errors={errors}
          />
          <Approval value={value} set={set} />
          {error && !Object.keys(errors).length && (
            <Problem text={error.message} />
          )}
        </div>
        <footer>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={close}
          >
            Cancel
          </Button>
          <Button disabled={busy}>Save endpoint</Button>
        </footer>
      </form>
    </Modal>
  );
}
