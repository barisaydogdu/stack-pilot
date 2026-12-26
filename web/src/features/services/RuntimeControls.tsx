import { Batch } from "../orchestration/Operations";
import { useFlow } from "../orchestration/useFlow";
import { useState, useEffect } from "react";
import { listen } from "../realtime/client";
import type { RecordData } from "../logs/feed";
import { Play, Square, RotateCw, Copy, X } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Modal, useCopy } from "./common";
import { command, controllable, type Service } from "./model";
import { failing } from "../remote/api";
import { active, label, uptime, type Controls, type Runtime } from "./runtime";
const operations = { start: Play, stop: Square, restart: RotateCw };
const actions = ["start", "stop", "restart"] as const;
const title = (word: string) => word.charAt(0).toUpperCase() + word.slice(1);

export function Indicator({ item, r }: { item: Service; r?: Runtime }) {
  const text = label(item, r);
  const state = item.availability;
  return (
    <span
      className={
        "runtime " +
        (item.execution_mode !== "remote"
          ? text.toLowerCase()
          : state === "available"
            ? "available"
            : state === "missing" || failing(state)
              ? "failing"
              : ["degraded", "not_approved"].includes(state ?? "")
                ? "attention"
                : "")
      }
      title={
        r?.last_error ??
        (text === "Unknown" ? "No reliable runtime information" : undefined)
      }
    >
      {text}
    </span>
  );
}

type Props = { item: Service; controls: Controls };
export function Buttons({
  item,
  controls,
  full = false,
}: Props & { full?: boolean }) {
  const f = useFlow();
  const linked = f
    .outgoing(item.id)
    .some((e) => e.enabled && e.relationship_type !== "informational");
  const affected = f
    .incoming(item.id)
    .some(
      (e) =>
        e.enabled &&
        e.relationship_type === "required" &&
        active(controls.byId.get(e.source_service_id!)),
    );
  const r = controls.byId.get(item.id);
  if (!r) return null;
  if (!controllable(item)) {
    // The local process may outlive a switch to Remote until it is applied.
    if (item.execution_mode !== "remote" || !active(r)) return null;
    return (
      <Button
        variant={full ? "outline" : "ghost"}
        size={full ? "sm" : "icon"}
        title={"Stop the local process of " + item.name}
        aria-label={"Stop the local process of " + item.name}
        disabled={controls.busy}
        onClick={() => controls.run("stop", item)}
      >
        <Square />
        {full && "Stop local process"}
      </Button>
    );
  }
  const available = {
    start: item.enabled && ["stopped", "failed", "exited"].includes(r.state),
    stop: ["running", "starting"].includes(r.state),
    restart: item.enabled && r.state === "running",
  };
  return (
    <div className="sp-row runtime-actions">
      {actions.map((action) => {
        if (!available[action]) return null;
        const Icon = operations[action];
        const name =
          action === "start" && linked
            ? "Start with Dependencies"
            : action === "start" && r.state === "failed"
              ? "Retry"
              : title(action);
        return (
          <Button
            key={action}
            variant={full ? "outline" : "ghost"}
            size={full ? "sm" : "icon"}
            title={name + " " + item.name}
            aria-label={full ? name : name + " " + item.name}
            disabled={controls.busy}
            onClick={() =>
              action === "start" && linked
                ? f.preview(action, [item.id], false)
                : action !== "start" && (affected || item.docker)
                  ? f.preview(action, [item.id])
                  : controls.run(action, item)
            }
          >
            <Icon />
            {full && name}
          </Button>
        );
      })}
    </div>
  );
}
export function Selection({ item, controls }: Props) {
  if (!controllable(item)) return null;
  return (
    <input
      aria-label={"Select " + item.name}
      type="checkbox"
      checked={controls.selected.includes(item.id)}
      onChange={(e) =>
        controls.select(
          e.target.checked
            ? [...controls.selected, item.id]
            : controls.selected.filter((id) => id !== item.id),
        )
      }
    />
  );
}

export function RuntimeBar({
  items,
  controls: c,
}: {
  items: Service[];
  controls: Controls;
}) {
  const f = useFlow();
  // Containers follow a shutdown policy, so bulk actions always show a plan.
  const planned =
    items.some((s) => s.docker) ||
    f.edges.some((e) => e.enabled && e.relationship_type !== "informational") ||
    Object.keys(f.checks).length > 0;
  const remote = items.filter((s) => s.execution_mode === "remote");
  const down = remote.filter(
    (s) => s.availability === "missing" || failing(s.availability),
  ).length;
  const states = items
    .filter((s) => s.execution_mode !== "remote")
    .map((s) => label(s, c.byId.get(s.id)));
  const summary = [
    "Running",
    "Stopped",
    "Failed",
    "Starting",
    "Restarting",
    "Stopping",
    "Exited",
    "Paused",
    "Missing",
    "External",
    "Docker unavailable",
    "Unknown",
    "Unavailable",
  ];
  const chosen = c.chosen.length > 0;
  const targets = chosen ? c.chosen : items;
  return (
    <>
      <div className="runtime-bar">
        <div className="sp-row flex-wrap">
          {summary.map((name) => {
            const count = states.filter((s) => s === name).length;
            return (count ||
              (summary.indexOf(name) < 3 && !states.includes("Unavailable"))) &&
              !c.unavailable ? (
              <span className={"runtime " + name.toLowerCase()} key={name}>
                {count} {name}
              </span>
            ) : null;
          })}
          {remote.length > 0 && (
            <span className={"runtime " + (down ? "failing" : "external")}>
              {remote.length} Remote
              {down > 0 && " · " + down + " unavailable"}
            </span>
          )}
          {c.unavailable && <span role="alert">Runtime unavailable</span>}
        </div>
        <div className="sp-row flex-wrap">
          {chosen && (
            <Button variant="ghost" size="sm" onClick={() => c.select([])}>
              Clear {c.chosen.length}
            </Button>
          )}
          {actions.map((action) => {
            const Icon = operations[action];
            const eligible = targets.some((s) => {
              const r = c.byId.get(s.id);
              return (
                controllable(s) &&
                r &&
                (action === "stop"
                  ? !!r.process_group_id || active(r)
                  : s.enabled &&
                    (action === "restart"
                      ? chosen || !s.docker
                      : r.state !== "running"))
              );
            });
            const review =
              planned &&
              (action !== "restart" ||
                (chosen && targets.some((s) => s.docker)));
            return (
              <Button
                key={action}
                size="sm"
                variant="outline"
                title={review ? "Review dependency plan" : "Run independently"}
                disabled={c.busy || !eligible}
                onClick={() =>
                  review
                    ? f.preview(
                        !chosen && action === "stop" ? "stop_all" : action,
                        chosen ? c.selected : undefined,
                        action !== "start",
                      )
                    : c.run(action, undefined, chosen ? "selected" : "all")
                }
              >
                <Icon />
                {title(action)} {chosen ? "Selected" : "All"}
              </Button>
            );
          })}
          <Batch />{" "}
        </div>
      </div>
      {!!c.results.length && (
        <div className="bulk-results" role="status">
          <Button
            className="float-right"
            variant="ghost"
            size="icon"
            aria-label="Dismiss results"
            onClick={c.dismiss}
          >
            <X />
          </Button>
          <strong>{c.results.length} requested</strong>
          {Array.from(new Set(c.results.map((r) => r.result))).map((key) => (
            <span key={key}>
              {" "}
              · {c.results.filter((r) => r.result === key).length}{" "}
              {key.replaceAll("_", " ")}
            </span>
          ))}
          <details>
            <summary>Service results</summary>
            {c.results.map((r) => (
              <p key={r.service_id}>
                {items.find((s) => s.id === r.service_id)?.name} ·{" "}
                {r.message ?? r.result.replaceAll("_", " ")}
              </p>
            ))}
          </details>
        </div>
      )}
    </>
  );
}

export function Review({ controls: c }: { controls: Controls }) {
  if (!c.review) return null;
  return (
    <Modal
      title="Review local commands"
      close={c.cancel}
      busy={c.busy}
      kind="review-commands"
    >
      <div className="sp-body">
        <p>
          Only approve projects you trust. Commands run with your user
          permissions and environment. StackPilot remembers this approval until
          the command or directory changes.
        </p>
        {c.review.review.map((s) => (
          <div key={s.id}>
            <strong>{s.name}</strong>
            <pre>
              {s.working_directory}
              {"\n"}
              {command(s)}
            </pre>
          </div>
        ))}
      </div>
      <footer>
        <Button variant="outline" disabled={c.busy} onClick={c.cancel}>
          Cancel
        </Button>
        <Button onClick={c.confirm} disabled={c.busy}>
          Trust and {title(c.review.action)}
        </Button>
      </footer>
    </Modal>
  );
}
export function RuntimeDetails({ item, controls }: Props) {
  const snapshot = controls.byId.get(item.id);
  const diagnostics = useDiagnostics(snapshot);
  const r = snapshot && { ...snapshot, ...diagnostics };
  const copy = useCopy();
  return (
    <>
      <h3>Runtime</h3>
      <div className="sp-row flex-wrap">
        <Indicator item={item} r={r} />
        <Buttons item={item} controls={controls} full />
        {r?.pid && (
          <Button size="sm" variant="ghost" onClick={() => copy(String(r.pid))}>
            <Copy />
            Copy PID
          </Button>
        )}
      </div>
      {item.execution_mode === "remote" ? (
        <p>
          Remote services are managed outside StackPilot. Open Connections for
          its endpoint, availability and consumers.
        </p>
      ) : item.execution_mode === "external" ? (
        <p>Managed externally. Configure availability under Health Checks.</p>
      ) : (
        r && (
          <>
            {r.restart_required && (
              <p className="sp-warning">
                Restart required to apply saved changes.
                {!!r.changed_keys?.length &&
                  " Changed: " + r.changed_keys.join(", ") + "."}
              </p>
            )}
            {r.last_error && (
              <div className="sp-row justify-between">
                <p className={r.forced ? "sp-warning" : "red"}>
                  {r.last_error}
                </p>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => copy(r.last_error!)}
                >
                  {r.forced ? "Copy Warning" : "Copy Error"}
                </Button>
              </div>
            )}
            <div className="review">
              {[
                ["Ownership", title(r.ownership)],
                ["Managed PID", r.pid],
                ["Process group", r.process_group_id],
                ["Uptime", uptime(r.uptime_seconds)],
                [
                  "Started",
                  r.started_at && new Date(r.started_at).toLocaleString(),
                ],
                [
                  "Last exit",
                  r.exited_at && new Date(r.exited_at).toLocaleString(),
                ],
                ["Exit code", r.last_exit_code],
                ["Exit signal", r.last_exit_signal],
              ].map(([k, v]) => (
                <div key={k}>
                  <span>{k}</span>
                  {v ?? "—"}
                </div>
              ))}
            </div>
            <h3>Recent diagnostics</h3>
            {(["stdout", "stderr"] as const).map((key) => (
              <div key={key}>
                <div className="sp-row justify-between">
                  <small>{key}</small>
                  {r[key] && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => copy(r[key]!)}
                    >
                      <Copy />
                      Copy {key}
                    </Button>
                  )}
                </div>
                <pre>{r[key] || "No output"}</pre>
              </div>
            ))}
          </>
        )
      )}
    </>
  );
}

// The drawer starts with HTTP diagnostics, then follows this execution
// only. Limit updates to the drawer even when the underlying stream is hot.
function useDiagnostics(snapshot?: Runtime) {
  const { execution_id, stdout, stderr } = snapshot ?? {};
  const [tail, set] = useState({ stdout, stderr });
  useEffect(() => {
    const buffer = { stdout, stderr };
    set({ ...buffer });
    if (!execution_id) return;
    let scheduled: number | undefined;
    const off = listen((event) => {
      if (event.type !== "service.log" || event.execution_id !== execution_id)
        return;
      const r = event.data as RecordData;
      const key = r.stream;
      if (key !== "stdout" && key !== "stderr") return;
      buffer[key] = (
        (buffer[key] ?? "") +
        (r.original ?? r.message) +
        "\n"
      ).slice(-16384);
      scheduled ??= window.setTimeout(() => {
        scheduled = undefined;
        set({ ...buffer });
      }, 250);
    });
    return () => {
      off();
      clearTimeout(scheduled);
    };
  }, [execution_id, stdout, stderr]);
  return tail;
}
