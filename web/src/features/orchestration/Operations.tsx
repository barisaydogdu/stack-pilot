import { useState } from "react";
import { ChevronDown, Network, SquareTerminal, X } from "lucide-react";
import * as Menu from "@radix-ui/react-dropdown-menu";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { useActions } from "../workspaces/actions";
import { Modal } from "../services/common";
import {
  command,
  controllable,
  mapping,
  type Service,
} from "../services/model";
import { active } from "../services/runtime";
import { ConflictNote } from "../ports/Resolve";
import "../monitoring/monitoring.css";
import type { Run } from "../services/ServiceDetails";
import { useFlow, type Item, type Operation, type Plan } from "./useFlow";
const title: Record<string, string> = {
  start: "Start",
  restart: "Restart",
  stop: "Stop",
  stop_all: "Stop All",
  stop_unused: "Stop with Unused Dependencies",
  stop_dependents: "Stop with Dependents",
  profile_start: "Start Profile",
  profile_apply: "Apply Profile",
  profile_restart: "Restart Profile",
  profile_stop: "Stop Profile",
};
export function FlowActions({ item, run }: { item: Service; run: Run }) {
  const f = useFlow();
  const r = f.controls.byId.get(item.id);
  const ids = [item.id];
  const local = controllable(item);
  return (
    <>
      <Menu.Item onSelect={() => run("dependencies", item)}>
        <Network />
        View Dependencies
      </Menu.Item>
      <Menu.Item onSelect={() => run("health", item)}>
        {item.execution_mode === "external"
          ? "Check Availability"
          : "Health Checks"}
      </Menu.Item>
      {local && (
        <>
          <Menu.Separator />
          <Menu.Item
            disabled={!item.enabled}
            onSelect={() => f.preview("start", ids, false)}
          >
            Start with Dependencies
          </Menu.Item>
          <Menu.Item
            disabled={!item.enabled || active(r)}
            onSelect={() => f.only(item)}
          >
            Start Only
          </Menu.Item>
          <Menu.Item onSelect={() => f.preview("start", ids)}>
            Preview Startup Plan
          </Menu.Item>
          <Menu.Item
            disabled={!item.enabled}
            onSelect={() => f.preview("restart", ids)}
          >
            Restart with Dependency Checks
          </Menu.Item>
          {active(r) &&
            (["stop", "stop_unused", "stop_dependents"] as const).map((k) => (
              <Menu.Item key={k} onSelect={() => f.preview(k, ids)}>
                {k === "stop" ? "Stop Only" : title[k]}
              </Menu.Item>
            ))}
        </>
      )}
    </>
  );
}
export function Batch() {
  const f = useFlow();
  const { notify } = useActions();
  const ids = f.controls.selected.length ? f.controls.selected : undefined;
  const scope = ids ? "Selected" : "All";
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button variant="outline" size="icon" aria-label="Startup options">
          <ChevronDown size={14} />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className="menu" align="end">
          <Menu.Item onSelect={() => f.preview("start", ids, false)}>
            Start {scope} with Dependencies
          </Menu.Item>
          <Menu.Item
            onSelect={() =>
              f.controls.run("start", undefined, ids ? "selected" : "all")
            }
          >
            Start {scope} Only
          </Menu.Item>
          <Menu.Item onSelect={() => f.preview("start", ids)}>
            Preview Startup Plan
          </Menu.Item>
          <Menu.Item onSelect={() => f.preview(ids ? "stop" : "stop_all", ids)}>
            Preview shutdown
          </Menu.Item>
          <Menu.Item
            onSelect={() =>
              request(f.base + "dependencies/validate", "POST").then(
                () => notify("Workspace dependencies are valid"),
                (e) => notify(e.message),
              )
            }
          >
            Validate Dependencies
          </Menu.Item>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}
// Groups a plan by what StackPilot does with each service.
function section(t: Plan["steps"][number]) {
  if (t.execution_mode === "remote" && t.intent !== "retire")
    return "Using remote services";
  if (t.intent === "reuse") return "Already running";
  if (t.execution_mode === "external") return "External services";
  if (t.intent === "stop" || t.intent === "retire") return "Will stop";
  if (t.intent === "restart") return "Will restart";
  return t.execution_mode === "docker"
    ? "Will start Docker containers"
    : "Will start locally";
}
export function Skipped({ items }: { items?: Item[] | null }) {
  if (!items?.length) return null;
  return (
    <section className="flow-card" aria-label="Excluded local dependencies">
      <strong>Excluded local dependencies</strong>
      {items.map((i) => (
        <div key={i.service_id}>
          {i.name}
          <small className="block">{i.reason}</small>
        </div>
      ))}
    </section>
  );
}
export function Preview({ run }: { run: Run }) {
  const f = useFlow(),
    p = f.plan;
  if (!p) return null;
  const stop = p.action.startsWith("stop");
  const review = p.steps.some((t) => t.review);
  const close = () => f.setPlan(undefined);
  const roots = p.service_ids.map(f.name).join(", ");
  return (
    <Modal title={title[p.action] + " · " + roots} close={close} busy={f.busy}>
      <div className="sp-body">
        <div className="flow-line">
          <strong>{p.steps.length} affected</strong>
          <small>
            {p.steps.filter((t) => t.intent === "reuse").length} running ·{" "}
            {p.steps.filter((t) => t.execution_mode === "external").length}{" "}
            external ·{" "}
            {p.steps.filter((t) => t.execution_mode === "remote").length} remote
            · {p.steps.filter((t) => t.optional).length} optional
          </small>
        </div>
        {p.remote_environment && (
          <p className="environment-banner">
            Remote environment <strong>{p.remote_environment}</strong>
          </p>
        )}
        {p.warnings?.map((w, i) => (
          <p key={i} className="sp-warning">
            {w}
          </p>
        ))}
        {Array.from(new Set(p.steps.map(section))).map((name) => (
          <section className="flow-stack" key={name} aria-label={name}>
            <h3>{name}</h3>
            {p.steps
              .filter((t) => section(t) === name)
              .map((t) => {
                const n = t.review ?? f.view(t.service_id);
                return (
                  <details
                    className="flow-card"
                    key={t.service_id}
                    open={!!(t.review || t.problem || t.port_conflicts?.length)}
                  >
                    <summary>
                      <strong>{t.name}</strong> · {t.execution_mode} ·{" "}
                      {t.intent}
                      {t.root && " · Requested"}
                      {t.shared && " · Shared"}
                      {t.optional && " · Optional"}
                      {t.ready && " · Ready"}
                      {t.review && " · Review command"}
                      {t.port_conflicts?.length && " · Port conflict"}
                    </summary>
                    {t.problem && <p className="red">{t.problem}</p>}
                    {t.port_conflicts?.map((c) => (
                      <ConflictNote
                        key={c.id}
                        item={c}
                        refresh={() => f.preview(p.action, p.service_ids)}
                        edit={() => {
                          close();
                          run("edit", f.view(t.service_id)!);
                        }}
                      />
                    ))}
                    {t.gates?.map((e) => (
                      <p key={e.id}>
                        {e.source_service_id
                          ? f.name(e.source_service_id)
                          : "Requested service"}{" "}
                        · {e.startup_condition}{" "}
                        {n?.endpoints
                          .filter((ep) => ep.id === e.target_endpoint_id)
                          .map(mapping)}{" "}
                        · {e.startup_timeout_ms} ms
                      </p>
                    ))}
                    {t.requires?.map((d) => (
                      <p key={d.id}>
                        Wait for{" "}
                        {f.name(
                          stop ? d.source_service_id! : d.target_service_id,
                        )}
                      </p>
                    ))}
                    {n && (
                      <>
                        {n.executable && (
                          <pre>
                            {n.working_directory}
                            {"\n"}
                            {command(n)}
                          </pre>
                        )}
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => {
                            close();
                            run("edit", n);
                          }}
                        >
                          Edit Configuration
                        </Button>
                      </>
                    )}
                  </details>
                );
              })}
          </section>
        ))}
        <Skipped items={p.skipped} />
        {!!p.preserved?.length && (
          <div className="flow-card">
            <strong>Containers that keep running</strong>
            {p.preserved.map((c) => (
              <p key={c.service_id}>
                {c.name} · {c.reason}
              </p>
            ))}
          </div>
        )}
        {!!p.excluded?.length && (
          <details>
            <summary>
              {stop ? "Unaffected" : "Excluded"} · {p.excluded.length}
            </summary>
            {p.excluded.map((id) => (
              <p key={id}>
                {f.name(id)} · {f.view(id)?.execution_mode} ·{" "}
                {f.controls.byId.get(id)?.state}
                {f.incoming(id).length > 1 ? " · Shared" : ""}
              </p>
            ))}
          </details>
        )}
        {p.steps.some(
          (t) => t.execution_mode === "docker" && t.intent !== "check",
        ) && (
          <p>
            Containers are started, stopped or restarted in place. StackPilot
            never deletes a container, image, volume or network.
          </p>
        )}
        {review && (
          <p>
            Approve only trusted commands. Each runs with your user permissions
            and environment.
          </p>
        )}
        {p.action === "start" && (
          <label className="sp-check">
            <input
              type="checkbox"
              checked={f.fast}
              onChange={(e) => {
                f.setFast(e.target.checked);
                localStorage.setItem("sp-fast", String(e.target.checked));
              }}
            />
            Skip preview for trusted starts without warnings
          </label>
        )}
        {f.issue && (
          <p className="red" role="alert">
            {f.issue}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" disabled={f.busy} onClick={close}>
          Cancel
        </Button>
        <Button disabled={f.busy} onClick={() => f.submit(p)}>
          {review ? "Trust and " : ""}
          {stop ? "Stop" : title[p.action]}
        </Button>
      </footer>
    </Modal>
  );
}
function seconds(start: number, end: number) {
  return (Math.max(0, (end || Date.now()) - start) / 1000).toFixed(1) + "s";
}
export function Progress({ run }: { run: Run }) {
  const f = useFlow();
  const { notify } = useActions();
  const [hidden, hide] = useState<string[]>([]);
  const [compact, minimize] = useState<string>();
  const ops = f.operations.filter((o) => !hidden.includes(o.operation_id));
  const op = ops.find((o) => o.operation_id === f.focus) ?? ops[0];
  if (!op) return null;
  const id = op.operation_id;
  const active = !op.completed_at_ms;
  const folded =
    compact === id || (compact === undefined && !active && !f.focus);
  const failed = op.steps.filter((t) =>
    ["blocked", "failed"].includes(t.state),
  ).length;
  async function act(action: string, options: object) {
    try {
      const result = await request<Operation>(
        "operations/" + id + "/" + action,
        "POST",
        options,
      );
      f.setFocus(result.operation_id);
      await f.refresh();
    } catch (e) {
      notify((e as Error).message);
    }
  }
  return (
    <section className="flow-progress" aria-label="Operations">
      <div className="sp-row flex-wrap">
        <button
          onClick={() => minimize(folded ? "" : id)}
          aria-label={folded ? "Expand operation" : "Minimize operation"}
        >
          <ChevronDown size={16} className={folded ? "-rotate-90" : ""} />
        </button>
        <select
          aria-label="Operation history"
          value={id}
          onChange={(e) => f.setFocus(e.target.value)}
        >
          {ops.map((o) => (
            <option key={o.operation_id} value={o.operation_id}>
              {title[o.action]} ·{" "}
              {o.transition?.to_name ?? o.service_ids.map(f.name).join(", ")} ·{" "}
              {new Date(o.created_at_ms).toLocaleTimeString()}
            </option>
          ))}
        </select>
        <progress max={op.steps.length} value={op.done} />
        <strong className={"flow-" + op.state}>
          {op.state.replaceAll("_", " ")}
        </strong>
        <small>
          {op.successful} successful · {failed} failed / blocked ·{" "}
          {op.steps.length - op.done} pending ·{" "}
          {seconds(op.created_at_ms, op.completed_at_ms)}
        </small>
        {!active && (
          <button
            className="ml-auto"
            aria-label="Dismiss operation"
            onClick={() => hide([...hidden, id])}
          >
            <X size={15} />
          </button>
        )}
      </div>
      {!folded && (
        <>
          <div className="flow-list">
            {op.steps.map((t) => {
              const n = f.items.find((i) => i.id === t.service_id);
              return (
                <div key={t.service_id} className="flow-step">
                  <button
                    className="truncate text-left"
                    onClick={() => n && run("view", n)}
                  >
                    {t.name}
                  </button>
                  <span className={"flow-" + t.state}>
                    {t.state.replaceAll("_", " ")}
                  </span>
                  <small>
                    {t.message || t.execution_mode}
                    {t.optional && " · Optional"}
                  </small>
                  <small>
                    {t.started_at_ms
                      ? seconds(t.started_at_ms, t.completed_at_ms)
                      : "—"}
                  </small>
                  {n && (
                    <div className="sp-row">
                      {t.execution_mode !== "remote" &&
                        ["failed", "checking", "blocked"].includes(t.state) && (
                          <button onClick={() => run("health", n)}>
                            Inspect
                          </button>
                        )}
                      {t.execution_mode === "remote" ? (
                        <button onClick={() => run("connections", n)}>
                          Connections
                        </button>
                      ) : (
                        <button
                          title="View Logs"
                          aria-label={"View Logs for " + t.name}
                          onClick={() => run("logs", n)}
                        >
                          <SquareTerminal size={16} />
                        </button>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
          {op.warnings?.map((x, i) => (
            <p className="sp-warning" key={i}>
              {x}
            </p>
          ))}
          <div className="sp-row flex-wrap">
            {active ? (
              <>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => act("cancel", {})}
                >
                  Cancel pending
                </Button>
                {!op.action.includes("stop") && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => act("cancel", { stop_new: true })}
                  >
                    Cancel and stop new services
                  </Button>
                )}
              </>
            ) : (
              <>
                {(op.steps.some(
                  (t) => t.root && ["failed", "blocked"].includes(t.state),
                ) ||
                  op.state === "cancelled") && (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => act("retry", { failed_only: true })}
                  >
                    Retry failed steps
                  </Button>
                )}
                {op.state !== "completed" && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => act("retry", {})}
                  >
                    Retry operation
                  </Button>
                )}
              </>
            )}
          </div>
        </>
      )}
    </section>
  );
}
