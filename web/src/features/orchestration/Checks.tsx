import { useState } from "react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { mapping, type Endpoint, type Service } from "../services/model";
import { Options } from "../services/common";
import { useFlow, type Sample, type Check } from "./useFlow";
const types: Record<string, string> = {
  http: "HTTP status",
  tcp: "TCP connection",
  grpc: "gRPC Health",
  websocket: "WebSocket handshake",
  postgresql: "PostgreSQL SELECT 1",
  redis: "Redis / Valkey PING",
  amqp: "RabbitMQ channel",
};
export function suggest(e: Endpoint): Check {
  const lookup: Record<string, string> = {
    https: "http",
    ws: "websocket",
    wss: "websocket",
    grpc_tls: "grpc",
    amqps: "amqp",
  };
  return {
    endpoint_id: e.id!,
    type: lookup[e.protocol] ?? (types[e.protocol] ? e.protocol : "tcp"),
    enabled: true,
    timeout_ms: 2000,
    startup_timeout_ms: 30000,
    interval_ms: 10000,
    startup_interval_ms: 1000,
    initial_delay_ms: 0,
    failure_threshold: 3,
    success_threshold: 1,
    path: e.path,
    expected_status: "200",
    method: "GET",
    tls: ["https", "wss", "grpc_tls", "amqps"].includes(e.protocol),
    grpc_service: "",
    database: "",
    username: "",
    password_env: "",
    virtual_host: "/",
  };
}
const numeric = {
  initial_delay_ms: "Initial delay (ms)",
  timeout_ms: "Probe timeout (ms)",
  interval_ms: "Monitor interval (ms)",
  startup_interval_ms: "Startup interval (ms)",
  startup_timeout_ms: "Startup timeout (ms)",
  failure_threshold: "Failure threshold",
  success_threshold: "Success threshold",
};
export function Checks({ item }: { item: Service }) {
  const f = useFlow();
  const [draft, set] = useState<Check>();
  const [issue, error] = useState("");
  const [busy, wait] = useState(false);
  const [tests, tested] = useState<Record<string, Sample>>({});
  const available = item.endpoints.filter((e) => !f.checks[e.id!]);
  async function act(c: Check, action: string) {
    wait(true);
    error("");
    const path = "health-checks/" + c.id;
    try {
      if (action === "test") {
        const result = await request<Sample>(path + "/test", "POST");
        tested({ ...tests, [c.endpoint_id]: result });
      } else {
        if (action === "remove") await request(path, "DELETE");
        else
          await request(
            c.id ? path : "services/" + item.id + "/health-checks",
            c.id ? "PATCH" : "POST",
            c,
          );
        set(undefined);
        tested({});
        await f.refresh();
      }
    } catch (e) {
      error((e as Error).message);
    } finally {
      wait(false);
    }
  }
  const c = draft;
  function patch(values: Partial<Check>) {
    if (c) set({ ...c, ...values });
  }
  function field(key: keyof Check, title: string) {
    return (
      <label>
        {title}
        <input
          value={String(c?.[key] ?? "")}
          onChange={(e) => patch({ [key]: e.target.value })}
        />
      </label>
    );
  }
  return (
    <div className="flow-stack">
      <p>
        Host and port come from the service endpoints. Edit Service to change
        them. Each endpoint can have one check.
      </p>
      {!item.endpoints.length && (
        <p>Add an endpoint before configuring readiness.</p>
      )}
      {item.endpoints.map((ep) => {
        const id = ep.id!,
          check = f.checks[id],
          sample = tests[id] ?? f.health[id];
        return (
          <div className="flow-card" key={id}>
            <strong>{ep.name}</strong> · {mapping(ep)}
            <small>{check ? types[check.type] : "No health check"}</small>
            {sample && (
              <div role="status" className={"flow-" + sample.state}>
                {sample.state}{" "}
                {Date.parse(sample.checked_at) > 0 &&
                  " · " +
                    sample.duration_ms.toFixed(1) +
                    " ms · " +
                    new Date(sample.checked_at).toLocaleTimeString()}{" "}
                {sample.error}
              </div>
            )}
            <div className="sp-row flex-wrap">
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  error("");
                  set(check ?? suggest(ep));
                }}
              >
                {check ? "Edit check" : "Add health check"}
              </Button>
              {check && (
                <>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy || !check.enabled}
                    onClick={() => act(check, "test")}
                  >
                    Test Connection
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() => act(check, "remove")}
                  >
                    Remove
                  </Button>
                </>
              )}
            </div>
          </div>
        );
      })}
      {c && (
        <form
          className="flow-card"
          onSubmit={(e) => {
            e.preventDefault();
            void act(c, "save");
          }}
        >
          <label>
            Target endpoint
            <select
              value={c.endpoint_id}
              onChange={(e) => patch({ endpoint_id: e.target.value })}
            >
              {item.endpoints
                .filter(
                  (e) => available.includes(e) || f.checks[e.id!]?.id === c.id,
                )
                .map((ep) => (
                  <option key={ep.id} value={ep.id}>
                    {ep.name} · {mapping(ep)}
                  </option>
                ))}
            </select>
          </label>
          <label>
            Check type
            <select
              value={c.type}
              onChange={(e) => patch({ type: e.target.value })}
            >
              <Options values={types} />
            </select>
          </label>
          {c.type === "http" && (
            <div className="sp-pair">
              <label>
                HTTP method
                <select
                  value={c.method}
                  onChange={(e) => patch({ method: e.target.value })}
                >
                  <option>GET</option>
                  <option>HEAD</option>
                </select>
              </label>
              {field("expected_status", "Expected status")}
            </div>
          )}
          {["http", "websocket"].includes(c.type) && field("path", "Path")}
          {c.type === "grpc" &&
            field("grpc_service", "gRPC service (optional)")}
          {["postgresql", "redis"].includes(c.type) &&
            field("database", "Database")}
          {c.type === "amqp" && field("virtual_host", "Virtual host")}
          {["postgresql", "redis", "amqp"].includes(c.type) && (
            <>
              {field("username", "Username")}
              {field("password_env", "Password environment variable")}
              <small>
                Use a STACKPILOT_HEALTH_ variable name. Never enter its value.
              </small>
            </>
          )}
          {c.type !== "tcp" && (
            <label className="sp-check">
              <input
                type="checkbox"
                checked={c.tls}
                onChange={(e) => patch({ tls: e.target.checked })}
              />
              Verify TLS (always on for secure protocols)
            </label>
          )}
          <div className="flow-grid">
            {(Object.keys(numeric) as (keyof typeof numeric)[]).map((k) => (
              <label key={k}>
                {numeric[k]}
                <input
                  required
                  type="number"
                  min={k === "initial_delay_ms" ? 0 : 1}
                  value={c[k]}
                  onChange={(e) => patch({ [k]: Number(e.target.value) })}
                />
              </label>
            ))}
          </div>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={c.enabled}
              onChange={(e) => patch({ enabled: e.target.checked })}
            />
            Enabled
          </label>
          <div className="sp-row">
            <Button type="submit" disabled={busy}>
              Save check
            </Button>
            <Button
              variant="ghost"
              type="button"
              onClick={() => set(undefined)}
            >
              Cancel
            </Button>
          </div>
        </form>
      )}
      {issue && (
        <p role="alert" className="red">
          {issue}
        </p>
      )}
    </div>
  );
}
