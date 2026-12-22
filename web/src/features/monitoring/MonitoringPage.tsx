import { useState } from "react";
import { TriangleAlert } from "lucide-react";
import {
  bytes,
  count,
  duration,
  percent,
  rate,
  useHistory,
  useOverview,
  useWorkspaceMetrics,
  type Host,
  type Range,
  type Usage,
  type Warning,
} from "./api";
import { Charts, maxSeries, RangeControls } from "./Charts";
import { Card, PageTitle } from "./Card";
import { ResourceTable } from "./ResourceTable";
import "./monitoring.css";
import "../services/services.css";

function Warnings({ items }: { items: Warning[] }) {
  if (!items.length) return null;
  return (
    <section className="warnings" aria-label="Active warnings">
      {items.map((w) => (
        <p key={w.id} className={"sp-warning " + w.level}>
          <TriangleAlert size={15} />
          <span>
            <strong>{w.level === "critical" ? "Critical" : "Warning"}</strong>{" "}
            {w.message}
          </span>
        </p>
      ))}
    </section>
  );
}

function HostDetails({ host }: { host: Host }) {
  const { cpu, memory, load_average: load, network, system } = host;
  const facts: [string, string][] = [
    [
      "CPU user / system",
      percent(cpu?.user_percent) + " / " + percent(cpu?.system_percent),
    ],
    ["CPU waiting for I/O", percent(cpu?.iowait_percent)],
    [
      "CPU used outside StackPilot services",
      percent(host.unmanaged_cpu_percent),
    ],
    ["Load average", load ? load.map((n) => n.toFixed(2)).join(" · ") : "N/A"],
    [
      "Memory used",
      memory
        ? bytes(memory.used_bytes) + " of " + bytes(memory.total_bytes)
        : "N/A",
    ],
    [
      "Swap used",
      memory?.swap_total_bytes
        ? bytes(memory.swap_used_bytes) +
          " of " +
          bytes(memory.swap_total_bytes)
        : "No swap",
    ],
    ...(host.disks ?? []).map((d): [string, string] => [
      "Disk " + d.path,
      bytes(d.available_bytes) + " available of " + bytes(d.total_bytes),
    ]),
    [
      "Network receive / transmit",
      rate(network?.receive_rate) + " / " + rate(network?.send_rate),
    ],
    ["Uptime", duration(system.uptime_seconds)],
    ["System", system.os + " · " + system.kernel + " · " + system.architecture],
    [
      "StackPilot itself",
      percent(host.stackpilot.cpu_percent) +
        " · " +
        bytes(host.stackpilot.memory_bytes),
    ],
  ];
  return (
    <details className="panel host-details">
      <summary>Host details</summary>
      <dl className="facts">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      <h3>Logical CPUs</h3>
      <ul className="cores">
        {(cpu?.cores ?? []).map((c) => (
          <li key={c.id}>
            <span>CPU {c.id}</span>
            <meter
              min={0}
              max={100}
              value={c.percent ?? 0}
              aria-label={"CPU " + c.id}
            />
            <b>{percent(c.percent)}</b>
          </li>
        ))}
      </ul>
    </details>
  );
}

// A color stays with its series until the series is removed.
function useSlots(first: string[]) {
  const [slots, set] = useState<(string | undefined)[]>();
  const all = [...(slots ?? [])];
  for (const id of slots ? [] : first)
    if (!all.includes(id) && all.filter(Boolean).length < maxSeries) {
      const free = all.findIndex((x) => !x);
      all[free < 0 ? all.length : free] = id;
    }
  return {
    ids: all.filter((x): x is string => !!x),
    color: (id: string) => "var(--series-" + (all.indexOf(id) + 1) + ")",
    toggle(id: string) {
      const next = all.includes(id)
        ? all.map((x) => (x === id ? undefined : x))
        : all;
      if (!all.includes(id)) {
        const free = next.findIndex((x) => !x);
        next[free < 0 ? next.length : free] = id;
      }
      set(next);
    },
  };
}

export default function MonitoringPage({ workspace }: { workspace: string }) {
  const overview = useOverviewOf(workspace);
  const [range, choose] = useState<Range>("5m");
  const [paused, pause] = useState(false);
  const [scope, setScope] = useState<"services" | "host">("services");
  const { data, isError, error, refetch } = overview;
  const names = new Map(data?.workspaces.map((w) => [w.workspace_id, w.name]));
  const items: Usage[] = data?.workspaces.flatMap((w) => w.services) ?? [];
  const slots = useSlots(workspace ? [workspace] : [...names.keys()]);
  const chosen = slots.ids.filter((id) => !names.has(id));
  const { data: history } = useHistory(
    workspace
      ? "workspaces/" +
          workspace +
          "/metrics/history" +
          (chosen.length
            ? "?" + chosen.map((id) => "service=" + id).join("&")
            : "")
      : "monitoring/history",
    range,
    paused,
  );
  if (isError && !data)
    return (
      <div className="empty">
        <h2>Monitoring unavailable</h2>
        <p>{error?.message}</p>
        <button className="accent" onClick={() => refetch()}>
          Try again
        </button>
      </div>
    );
  if (!data) return <p role="status">Loading measurements…</p>;
  const { host, totals } = data;
  const warnings = data.warnings ?? [];
  const cores = host.cpu?.logical_cpus;
  const label = workspace ? "Workspace" : "Services";
  const shown = history && {
    ...history,
    series: history.series.filter((s) =>
      scope === "host" ? s.kind === "host" : slots.ids.includes(s.id),
    ),
  };
  return (
    <div className="monitoring">
      <PageTitle
        workspace={workspace}
        name={names.get(workspace)}
        title="Monitoring"
      />
      <div className="metric-cards">
        <Card
          label={label + " CPU"}
          value={percent(totals.cpu_percent)}
          note={
            "100% is one core · " +
            percent(totals.cpu_host_percent) +
            " of host"
          }
        />
        <Card
          label={label + " memory"}
          value={bytes(totals.memory_bytes)}
          note={
            totals.unmeasured
              ? totals.unmeasured + " running not measured"
              : undefined
          }
        />
        <Card
          label="Host CPU"
          value={percent(host.cpu?.percent)}
          note={cores ? "of " + cores + " logical CPUs" : undefined}
        />
        <Card
          label="Host memory available"
          value={bytes(host.memory?.available_bytes)}
          note={
            host.memory ? "of " + bytes(host.memory.total_bytes) : undefined
          }
        />
        <Card
          label="Processes"
          value={count(totals.process_count)}
          note="local services"
        />
        <Card
          label="Containers"
          value={count(totals.running_containers)}
          note="running"
        />
        <Card
          label="Active warnings"
          value={warnings.length}
          alert={warnings.length > 0}
        />
      </div>
      <Warnings items={warnings} />
      <section aria-label="Resource history">
        <div className="service-toolbar">
          <h2>History</h2>
          <div className="segmented" role="group" aria-label="Chart scope">
            {(["services", "host"] as const).map((s) => (
              <button
                key={s}
                aria-pressed={scope === s}
                onClick={() => setScope(s)}
              >
                {s}
              </button>
            ))}
          </div>
          <span className="grow" />
          <RangeControls
            range={range}
            choose={choose}
            paused={paused}
            pause={pause}
          />
        </div>
        {scope === "services" && (
          <fieldset className="chips">
            <legend className="sr-only">Compare</legend>
            {(workspace
              ? [
                  [workspace, "Workspace total"],
                  ...items.map((u) => [u.service_id, u.name]),
                ]
              : [...names]
            ).map(([id, name]) => (
              <button
                key={id}
                aria-pressed={slots.ids.includes(id)}
                disabled={
                  !slots.ids.includes(id) && slots.ids.length >= maxSeries
                }
                onClick={() => slots.toggle(id)}
              >
                {name}
              </button>
            ))}
          </fieldset>
        )}
        {shown ? (
          <Charts
            key={scope}
            history={shown}
            color={scope === "host" ? () => "var(--series-1)" : slots.color}
            notes={{
              cpu_percent:
                scope === "host" ? "of all logical CPUs" : "100% is one core",
              memory_bytes: scope === "host" ? "total minus available" : "",
              network_receive_rate:
                scope === "host" ? "" : "Docker containers only",
              network_send_rate:
                scope === "host" ? "" : "Docker containers only",
            }}
          />
        ) : (
          <p role="status">Loading history…</p>
        )}
      </section>
      <ResourceTable items={items} names={names} global={!workspace} />
      <HostDetails host={host} />
    </div>
  );
}

// Both scopes render the same shape.
function useOverviewOf(workspace: string) {
  const one = useWorkspaceMetrics(workspace);
  const all = useOverview(!workspace);
  const query = workspace ? one : all;
  const d = one.data;
  return {
    isError: query.isError,
    error: query.error,
    refetch: query.refetch,
    data: workspace
      ? d && {
          host: d.host,
          totals: d.totals,
          warnings: d.warnings,
          workspaces: [d],
        }
      : all.data,
  };
}
