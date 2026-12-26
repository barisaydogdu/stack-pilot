import { useState } from "react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { categories, mapping, type Service } from "../services/model";
import { label } from "../services/runtime";
import { useFlow, type Edge } from "./useFlow";

const startable = (n: Service) =>
  n.execution_mode === "local" || !!n.docker?.auto_start;

export function Links({
  source,
  initial,
  update,
}: {
  source?: string;
  initial: Edge[];
  update: (next: Edge[]) => void;
}) {
  const f = useFlow();
  const [filter, search] = useState("");
  const [selected, set] = useState<string[]>([]);
  const choices = f.items.filter(
    (n) =>
      n.id !== source &&
      [n.name, n.category, n.execution_mode, ...n.endpoints.map(mapping)]
        .join(" ")
        .toLowerCase()
        .includes(filter.toLowerCase()),
  );
  function add() {
    update([
      ...initial,
      ...selected.map((id) => {
        const n = f.items.find((i) => i.id === id)!;
        const local = n.execution_mode !== "external";
        return {
          target_service_id: id,
          target_endpoint_id: local
            ? ""
            : (n.endpoints.find((e) => f.checks[e.id!]?.enabled)?.id ?? ""),
          relationship_type: "required",
          startup_condition: local ? "running" : "ready",
          enabled: true,
          auto_start: startable(n),
          startup_timeout_ms: 30000,
        };
      }),
    ]);
    set([]);
    search("");
  }
  return (
    <div className="flow-stack">
      {initial.map((d, i) => (
        <LinkCard
          key={d.id ?? i}
          d={d}
          patch={(changes) =>
            update(initial.map((v, j) => (i === j ? { ...v, ...changes } : v)))
          }
          remove={() => update(initial.filter((_, j) => j !== i))}
        />
      ))}
      {!initial.length && (
        <p>No dependencies configured. Choose one or more services below.</p>
      )}
      <input
        placeholder="Find services or endpoints"
        aria-label="Find dependency"
        value={filter}
        onChange={(e) => search(e.target.value)}
      />
      <div className="flow-choices">
        {choices.map((n) => (
          <label key={n.id} className="sp-check">
            <input
              type="checkbox"
              checked={selected.includes(n.id)}
              onChange={(e) =>
                set(
                  e.target.checked
                    ? [...selected, n.id]
                    : selected.filter((i) => i !== n.id),
                )
              }
            />
            <span>
              {n.name} · {categories[n.category]}
              <small className="block">
                {n.execution_mode} · {label(n, f.controls.byId.get(n.id))} ·{" "}
                {n.endpoints.map(mapping).join(", ") || "No endpoints"}
              </small>
            </span>
          </label>
        ))}
        {!choices.length && <p>No other matching services</p>}
      </div>
      <Button
        disabled={!selected.length}
        variant="outline"
        size="sm"
        onClick={add}
      >
        Add dependencies {selected.length || ""}
      </Button>
    </div>
  );
}

function LinkCard({
  d,
  patch,
  remove,
}: {
  d: Edge;
  patch: (changes: Partial<Edge>) => void;
  remove?: () => void;
}) {
  const f = useFlow();
  const n = f.items.find((x) => x.id === d.target_service_id);
  if (!n) return <p>Target removed. Reload the configuration.</p>;
  const local = n.execution_mode !== "external";
  const auto = startable(n);
  const info = d.relationship_type === "informational";
  return (
    <div className="flow-card">
      <div className="sp-row">
        <strong>{n.name}</strong>
        <small>
          {n.execution_mode} ·{" "}
          {info ? "Communication" : f.ready(d) ? "Available" : "Not ready"}
        </small>
        {remove && (
          <Button
            size="sm"
            className="ml-auto"
            variant="ghost"
            onClick={remove}
          >
            Remove
          </Button>
        )}
      </div>
      <div className="sp-pair">
        <label>
          Relationship
          <select
            value={d.relationship_type}
            onChange={(e) =>
              patch({
                relationship_type: e.target.value,
                auto_start:
                  e.target.value === "informational" ? false : d.auto_start,
              })
            }
          >
            <option value="required">Required</option>
            <option value="optional">Optional</option>
            <option value="informational">Informational</option>
          </select>
        </label>
        <label>
          Target endpoint
          <select
            value={d.target_endpoint_id}
            onChange={(e) =>
              patch({
                target_endpoint_id: e.target.value,
                startup_condition: !e.target.value
                  ? "running"
                  : local
                    ? d.startup_condition
                    : "ready",
              })
            }
          >
            <option value="" disabled={!local && !info}>
              {info
                ? "No endpoint"
                : local
                  ? n.execution_mode === "remote"
                    ? "Remote endpoint · Availability"
                    : (n.docker ? "Container" : "Process") + " · Running"
                  : "Choose endpoint"}
            </option>
            {n.endpoints.map((ep) => (
              <option key={ep.id} value={ep.id}>
                {ep.name} · {mapping(ep)}
                {!info &&
                  (!f.checks[ep.id!]?.enabled
                    ? " · No check"
                    : " · Check enabled")}
              </option>
            ))}
          </select>
        </label>
      </div>
      {info ? (
        <small>Communication only. No startup or ordering.</small>
      ) : (
        <>
          <div className="sp-pair">
            <label>
              Startup condition
              <select
                value={d.startup_condition}
                onChange={(e) =>
                  patch({
                    startup_condition: e.target.value,
                    target_endpoint_id:
                      d.target_endpoint_id ||
                      (e.target.value === "ready"
                        ? (n.endpoints.find((ep) => f.checks[ep.id!]?.enabled)
                            ?.id ??
                          n.endpoints[0]?.id ??
                          "")
                        : ""),
                  })
                }
              >
                <option value="running" disabled={!local}>
                  Running
                </option>
                <option value="ready">Ready</option>
              </select>
            </label>
            <label>
              Startup timeout (ms)
              <input
                type="number"
                min="100"
                max="600000"
                value={d.startup_timeout_ms}
                onChange={(e) =>
                  patch({ startup_timeout_ms: Number(e.target.value) })
                }
              />
            </label>
          </div>
          {d.startup_condition === "running" &&
            d.target_endpoint_id &&
            n.execution_mode !== "remote" && (
              <small>
                Running keeps the selected endpoint without waiting for its
                health check.
              </small>
            )}
          {d.startup_condition === "ready" &&
            !f.checks[d.target_endpoint_id]?.enabled && (
              <p className="sp-warning">
                Select an endpoint with a check. Configure Health Checks on{" "}
                {n.name} first.
              </p>
            )}
          <label className="sp-check">
            <input
              type="checkbox"
              checked={d.auto_start}
              disabled={!auto && !d.auto_start}
              onChange={(e) => patch({ auto_start: e.target.checked })}
            />
            Auto-start{" "}
            {auto
              ? ""
              : n.execution_mode === "remote"
                ? "disabled · Managed remotely"
                : local
                  ? "disabled · Allow automatic startup under Management"
                  : "disabled · Externally managed"}
          </label>
        </>
      )}
      <label className="sp-check">
        <input
          type="checkbox"
          checked={d.enabled}
          onChange={(e) => patch({ enabled: e.target.checked })}
        />
        Enabled
      </label>
    </div>
  );
}

function DependentRow({
  edge,
  status,
}: {
  edge: Edge;
  status: React.ReactNode;
}) {
  const f = useFlow();
  const [action, setAction] = useState<"edit" | "remove">();
  const [draft, setDraft] = useState(edge);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const source = f.name(edge.source_service_id!);
  const target = f.name(edge.target_service_id);
  const endpoint = f.items
    .find((n) => n.id === edge.target_service_id)
    ?.endpoints.find((ep) => ep.id === edge.target_endpoint_id);
  const description =
    source +
    " → " +
    target +
    (endpoint ? " · " + endpoint.name + " · " + mapping(endpoint) : "");
  async function submit() {
    setSaving(true);
    setError("");
    try {
      const path = "dependencies/" + edge.id;
      if (action === "remove") await request(path, "DELETE");
      else await request(path, "PATCH", draft);
      await f.refresh();
      setAction(undefined);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  }
  return (
    <div className="border-b border-[var(--border)] py-2">
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1 break-words">
          {target} ← {source}
          {endpoint && (
            <small className="block">
              {endpoint.name} · {mapping(endpoint)}
            </small>
          )}
          {status}
        </div>
        {!action && (
          <>
            <Button
              size="sm"
              variant="outline"
              aria-label={"Edit " + description}
              onClick={() => {
                setDraft(edge);
                setAction("edit");
              }}
            >
              Edit
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="red"
              aria-label={"Remove " + description}
              onClick={() => setAction("remove")}
            >
              Remove
            </Button>
          </>
        )}
      </div>
      {action && (
        <fieldset disabled={saving} className="flow-stack mt-2">
          {action === "remove" ? (
            <p>Remove dependency {description}? Both services will be kept.</p>
          ) : (
            <LinkCard
              d={draft}
              patch={(changes) => {
                setError("");
                setDraft({ ...draft, ...changes });
              }}
            />
          )}
          {error && (
            <p role="alert" className="red">
              {error}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                setAction(undefined);
                setError("");
              }}
            >
              Cancel
            </Button>
            <Button
              size="sm"
              variant={action === "remove" ? "destructive" : "default"}
              onClick={submit}
            >
              {action === "remove" ? "Confirm removal" : "Save changes"}
            </Button>
          </div>
        </fieldset>
      )}
    </div>
  );
}

function Overview({ item, reverse }: { item: Service; reverse: boolean }) {
  const f = useFlow();
  const seen = new Set([item.id]);
  const rows = [];
  const queue = [item.id];
  for (const id of queue) {
    for (const d of reverse ? f.incoming(id) : f.outgoing(id)) {
      const next = reverse ? d.source_service_id! : d.target_service_id;
      const status = (
        <small className="block">
          {d.relationship_type} · {f.view(next)?.execution_mode}{" "}
          {f.incoming(next).length > 1 ? "· Shared" : ""}{" "}
          {!d.enabled
            ? "· Disabled"
            : d.relationship_type === "informational"
              ? ""
              : f.ready(d)
                ? "· Ready"
                : "· Unavailable"}
        </small>
      );
      rows.push(
        reverse ? (
          <DependentRow key={d.id} edge={d} status={status} />
        ) : (
          <div className="flow-line" key={d.id}>
            {f.name(id)} → {f.name(next)}
            {status}
          </div>
        ),
      );
      if (!seen.has(next)) {
        seen.add(next);
        queue.push(next);
      }
    }
  }
  return (
    <details>
      <summary>
        {reverse ? "Dependents" : "Dependency overview"} · {rows.length}
      </summary>
      {rows.length ? rows : <p>No relationships</p>}
    </details>
  );
}
export function Dependencies({ item }: { item: Service }) {
  const f = useFlow();
  const [draft, set] = useState<Edge[]>();
  const [error, fail] = useState("");
  const [saving, busy] = useState(false);
  async function save() {
    busy(true);
    fail("");
    try {
      await request("services/" + item.id + "/dependencies", "PUT", draft);
      await f.refresh();
      set(undefined);
    } catch (e) {
      fail((e as Error).message);
    } finally {
      busy(false);
    }
  }
  return (
    <div className="flow-stack">
      <Overview item={item} reverse />
      <Overview item={item} reverse={false} />
      <Links
        source={item.id}
        initial={draft ?? f.outgoing(item.id)}
        update={(next) => {
          fail("");
          set(next);
        }}
      />
      {(error || f.problem) && (
        <p role="alert" className="red">
          {error || f.problem}
        </p>
      )}
      <Button onClick={save} disabled={!draft || saving}>
        Save dependencies
      </Button>
    </div>
  );
}
