import { useState } from "react";
import { Link } from "react-router-dom";
import { Copy, Pencil, Plus, Trash2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { environment, sources, useServiceScope } from "../environment/api";
import { Problem } from "../environment/Variables";
import { Technical, useCopy } from "../services/common";
import { mapping as describe, type Service } from "../services/model";
import type { Action } from "../services/ServiceDetails";
import {
  addressOf,
  formats,
  modes,
  protocols,
  remote,
  useConnections,
  useRemote,
  useRemoteRefresh,
  type Mapping,
  type Result,
} from "./api";
import { Diagnostics, State } from "./Diagnostics";
import { MappingDialog } from "./MappingDialog";
import "./remote.css";

export function Connections({
  item,
  visit,
}: {
  item: Service;
  visit: (service: string, action: Action) => void;
}) {
  const id = item.workspace_id;
  const { data: list, error } = useConnections(id);
  const { data: remotes } = useRemote(id);
  const { data: scope } = useServiceScope(id, item.id);
  const refresh = useRemoteRefresh(id);
  const copy = useCopy();
  const [editing, edit] = useState<{ item?: Mapping }>();
  const [tested, setTested] = useState<Record<string, Result>>({});
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState("");
  if (error) return <p className="red">{error.message}</p>;
  const c = list?.find((x) => x.service_id === item.id);
  if (!list || !c) return <p role="status">Loading connections…</p>;
  async function attempt(key: string, work: () => Promise<unknown>) {
    setBusy(key);
    setProblem("");
    try {
      await work();
      await refresh();
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setBusy("");
    }
  }
  const environments = remotes?.environments ?? [];
  return (
    <>
      <div className="review">
        <div>
          <span>Mode</span>
          <div>
            {modes[c.execution_mode]}
            {c.execution_mode !== c.base_mode &&
              " · saved as " + modes[c.base_mode] + ", changed by the profile"}
          </div>
        </div>
        {c.execution_mode === "remote" && (
          <div>
            <span>Remote environment</span>
            {c.remote_environment || "None selected"}
          </div>
        )}
      </div>
      {c.restart_required && (
        <p className="sp-warning">
          {item.name} must restart to apply its current connections. The running
          process still uses the previous values.
        </p>
      )}
      {c.degraded_dependencies.length > 0 && (
        <p className="sp-warning">
          Degraded. Not reachable: {c.degraded_dependencies.join(", ")}
        </p>
      )}
      {c.problems.map((p) => (
        <p className="sp-warning blocking" key={p}>
          {p}
        </p>
      ))}
      {c.warnings.map((w) => (
        <p className="sp-warning" key={w}>
          {w}
        </p>
      ))}
      <h3>Effective endpoints</h3>
      {!c.endpoints.length && <p>None</p>}
      {c.endpoints.map((e) => {
        const result = tested[e.endpoint_id] ?? e.check;
        const isRemote = c.execution_mode === "remote";
        return (
          <section
            className="flow-card"
            key={e.endpoint_id}
            aria-label={"Effective endpoint " + e.name}
          >
            <div className="sp-row">
              <strong>{e.name}</strong>
              <small>{protocols[e.protocol] ?? e.protocol}</small>
              {e.is_primary && <small className="tag">Primary</small>}
              {isRemote && (
                <span className="ml-auto">
                  <State value={result} />
                </span>
              )}
            </div>
            <Technical value={e.url || e.address} />
            {isRemote && result && <Diagnostics result={result} />}
            {isRemote && (
              <Button
                className="self-start"
                size="sm"
                variant="outline"
                disabled={!!busy}
                onClick={() =>
                  attempt(e.endpoint_id, async () => {
                    const r = await remote.test(e.endpoint_id);
                    setTested((old) => ({ ...old, [e.endpoint_id]: r }));
                  })
                }
              >
                {busy === e.endpoint_id ? "Testing…" : "Test Connection"}
              </Button>
            )}
          </section>
        );
      })}
      <details>
        <summary>All configured endpoints</summary>
        <div className="variables">
          {item.endpoints.map((e) => (
            <div className="variable-line" key={e.id}>
              <code className="truncate">{describe(e)}</code>
              <small className="ml-auto">
                {item.docker ? "Docker" : "This computer"} · {e.name}
              </small>
            </div>
          ))}
          {environments.flatMap((env) =>
            env.endpoints
              .filter((e) => e.service_id === item.id)
              .map((e) => (
                <div className="variable-line" key={e.id}>
                  <code className="truncate">
                    {protocols[e.protocol]} {addressOf(e)}
                    {e.base_path}
                  </code>
                  <small className="ml-auto">
                    {env.name} · {e.name}
                    {!e.approved && " · Review required"}
                  </small>
                </div>
              )),
          )}
        </div>
        <Link
          className="flow-link"
          to={"/workspaces/" + id + "/remote-environments"}
          state={{ service: item.id, environment: c.remote_environment }}
        >
          Edit remote endpoints
        </Link>
      </details>
      <h3>Environment mappings</h3>
      <div role="group" aria-label="Environment mappings">
        {!c.mappings.length && <p>{item.name} references no other service.</p>}
        {c.mappings.map((m) => {
          const own = m.scope === "service";
          return (
            <div
              className="mapping"
              key={m.scope + m.key + m.reference}
              aria-label={"Mapping " + m.key}
              role="group"
            >
              <div className="sp-row">
                <code>{m.key}</code>
                <span className="ml-auto sp-row">
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={"Copy reference of " + m.key}
                    onClick={() => copy(m.reference)}
                  >
                    <Copy />
                  </Button>
                  {own && m.exact && (
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={"Edit mapping " + m.key}
                      onClick={() => edit({ item: m })}
                    >
                      <Pencil />
                    </Button>
                  )}
                  {own && (
                    <Button
                      size="icon"
                      variant="ghost"
                      disabled={!scope || !!busy}
                      aria-label={"Remove mapping " + m.key}
                      onClick={() =>
                        attempt(m.key, () =>
                          environment.saveService(
                            item.id,
                            scope!.variables.filter((v) => v.key !== m.key),
                            scope!.revision,
                          ),
                        )
                      }
                    >
                      <Trash2 />
                    </Button>
                  )}
                </span>
              </div>
              <small>
                <button
                  className="flow-link"
                  disabled={!m.target_service_id}
                  onClick={() => visit(m.target_service_id, "connections")}
                >
                  {m.target_name}
                </button>{" "}
                · {m.target_endpoint_key || "Primary endpoint"} ·{" "}
                {formats[m.field] ?? m.field} · {sources[m.scope] ?? m.scope}
                {!m.exact && " · Part of a longer value"}
              </small>
              {m.problem ? (
                <Problem text={m.problem} />
              ) : (
                <code>{m.value || "Empty"}</code>
              )}
              {m.overridden && (
                <small className="flow-checking">
                  Not used. {sources[m.effective_source] ?? m.effective_source}{" "}
                  sets another value.
                </small>
              )}
            </div>
          );
        })}
      </div>
      <Problem text={problem} />
      <Button
        className="self-start"
        size="sm"
        variant="outline"
        onClick={() => edit({})}
      >
        <Plus />
        Add mapping
      </Button>
      <h3>Used by</h3>
      {!c.consumers.length && <p>No other service</p>}
      {c.consumers.map((x) => (
        <div className="mapping" key={x.service_id}>
          <div className="sp-row">
            <button
              className="flow-link"
              onClick={() => visit(x.service_id, "connections")}
            >
              {x.name}
            </button>
            <small>
              {modes[x.execution_mode]}
              {x.dependency && " · " + x.dependency}
              {x.restart_required && " · Restart required"}
            </small>
            {x.keys.length > 0 && (
              <button
                className="flow-link ml-auto"
                onClick={() => visit(x.service_id, "environment")}
              >
                Environment
              </button>
            )}
          </div>
          {x.keys.length > 0 ? (
            <code>{x.keys.join(", ")}</code>
          ) : (
            <small>
              No environment mapping. StackPilot cannot redirect its requests.
            </small>
          )}
        </div>
      ))}
      {editing && (
        <MappingDialog
          consumer={item}
          connections={list}
          initial={editing.item}
          close={() => edit(undefined)}
        />
      )}
    </>
  );
}
