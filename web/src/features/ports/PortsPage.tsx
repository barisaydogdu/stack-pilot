import { useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import * as Menu from "@radix-ui/react-dropdown-menu";
import { Ellipsis, RefreshCw, Search, X } from "lucide-react";
import { Button } from "../../components/ui/button";
import { SortHead, useSort } from "../../components/ui/table";
import { request } from "../../services/api";
import { Card, PageTitle } from "../monitoring/Card";
import { useCopy } from "../services/common";
import { useWorkspace } from "../workspaces/queries";
import { statuses, usePorts, type Associate, type PortReport } from "./api";
import { ConflictNote } from "./Resolve";
import "../monitoring/monitoring.css";
import "../services/services.css";

export type PortRow = {
  id: string;
  port: number;
  transport: string;
  address: string;
  process: string;
  pid: number | null;
  services: Associate[];
  container: string;
  source: string;
  status: string;
  detail: string;
  web: string;
  conflict: boolean;
};
const sources: Record<string, string> = {
  managed: "Managed",
  docker: "Docker",
  stackpilot: "StackPilot",
  unmanaged: "Unmanaged",
  configuration: "Configuration",
};
const wildcard = ["0.0.0.0", "::", "*"];
export const join = (host: string, port: number) =>
  (host.includes(":") ? "[" + host + "]" : host) + ":" + port;

// Sockets that exist, then configured endpoints that nothing serves.
export function portRows(r: PortReport): PortRow[] {
  const endpoints = r.endpoints ?? [];
  const list: PortRow[] = (r.listeners ?? []).map((l) => {
    const used = endpoints.filter((e) => e.listener_ids?.includes(l.id));
    const main =
      used.find((e) => e.conflict_ids?.length) ??
      used.find((e) => ["http", "https"].includes(e.protocol)) ??
      used[0];
    const owner = l.owners?.[0];
    const http = used.find((e) => ["http", "https"].includes(e.protocol));
    return {
      id: l.id,
      port: l.port,
      transport: l.transport,
      address: l.address,
      process:
        owner?.name ??
        (l.ownership === "restricted" ? "Permission required" : ""),
      pid: owner?.pid ?? null,
      services: l.services ?? [],
      container: l.container?.name ?? "",
      source: l.source,
      status: main?.status ?? (l.transport === "udp" ? "bound" : "listening"),
      detail: main?.message ?? "",
      web: http
        ? http.protocol +
          "://" +
          join(wildcard.includes(l.address) ? "localhost" : l.address, l.port)
        : "",
      conflict: used.some((e) => e.conflict_ids?.length),
    };
  });
  for (const e of endpoints)
    if (!e.listener_ids?.length)
      list.push({
        id: e.service_id + e.endpoint_id,
        port: e.port,
        transport: e.transport,
        address: e.host,
        process: "",
        pid: null,
        services: [e],
        container: "",
        source: "configuration",
        status: e.status,
        detail: e.message,
        web: "",
        conflict: !!e.conflict_ids?.length,
      });
  return list;
}
const filters = {
  all: ["All", () => true],
  tcp: ["TCP", (p) => p.transport === "tcp"],
  udp: ["UDP", (p) => p.transport === "udp"],
  docker: ["Docker", (p) => p.source === "docker"],
  listening: ["Listening", (p) => p.source !== "configuration"],
  conflicts: ["Conflicts", (p) => p.conflict],
  unmanaged: ["Unmanaged", (p) => p.source === "unmanaged"],
  missing: ["Missing listener", (p) => p.status === "missing_listener"],
} satisfies Record<string, [string, (p: PortRow) => boolean]>;
type Key =
  | "port"
  | "transport"
  | "address"
  | "process"
  | "pid"
  | "service"
  | "workspace"
  | "source"
  | "status";

export function PortTable({ rows }: { rows: PortRow[] }) {
  const copy = useCopy();
  const sort = useSort<PortRow, Key>(
    (p, k) =>
      k === "service"
        ? p.services[0]?.service_name
        : k === "workspace"
          ? p.services[0]?.workspace_name
          : p[k] || null,
    "port",
  );
  const heads: [Key, string][] = [
    ["port", "Port"],
    ["transport", "Protocol"],
    ["address", "Listening Address"],
    ["process", "Process"],
    ["pid", "PID"],
    ["service", "Service"],
    ["workspace", "Workspace"],
    ["source", "Source"],
    ["status", "Status"],
  ];
  return (
    <div className="service-table data-table">
      <table aria-label="Ports">
        <thead>
          <tr>
            {heads.map(([k, v]) => (
              <SortHead key={k} id={k} sort={sort}>
                {v}
              </SortHead>
            ))}
            <th>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {sort.apply(rows).map((p) => (
            <tr key={p.id} className={p.conflict ? "high" : ""}>
              <td>
                <strong className="mono">{p.port}</strong>
              </td>
              <td>{p.transport.toUpperCase()}</td>
              <td>
                <code>{p.address}</code>
              </td>
              <td>{p.process || (p.container ? p.container : "—")}</td>
              <td className="mono">{p.pid ?? "—"}</td>
              <td>
                {p.services.length
                  ? p.services.map((s) => (
                      <Link
                        key={s.service_id}
                        className="block"
                        to={"/workspaces/" + s.workspace_id}
                        state={{ service: s.service_id, tab: "ports" }}
                      >
                        {s.service_name}
                      </Link>
                    ))
                  : "—"}
              </td>
              <td>{p.services[0]?.workspace_name ?? "—"}</td>
              <td>{sources[p.source] ?? p.source}</td>
              <td title={p.detail}>
                <span className={"port-status " + p.status}>
                  {statuses[p.status] ?? p.status}
                </span>
              </td>
              <td>
                <Menu.Root>
                  <Menu.Trigger asChild>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label={"Actions for port " + p.port}
                    >
                      <Ellipsis />
                    </Button>
                  </Menu.Trigger>
                  <Menu.Portal>
                    <Menu.Content className="menu" align="end">
                      <Menu.Item onSelect={() => copy(join(p.address, p.port))}>
                        Copy Address
                      </Menu.Item>
                      <Menu.Item onSelect={() => copy(String(p.port))}>
                        Copy Port
                      </Menu.Item>
                      {p.pid !== null && (
                        <Menu.Item onSelect={() => copy(String(p.pid))}>
                          Copy PID
                        </Menu.Item>
                      )}
                      {p.web && (
                        <Menu.Item asChild>
                          <a href={p.web} target="_blank" rel="noreferrer">
                            Open in Browser
                          </a>
                        </Menu.Item>
                      )}
                    </Menu.Content>
                  </Menu.Portal>
                </Menu.Root>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {!rows.length && <p className="chart-empty">No matching ports</p>}
    </div>
  );
}

export default function PortsPage({ workspace }: { workspace: string }) {
  const client = useQueryClient();
  const { data: home } = useWorkspace(workspace);
  const [params, setParams] = useSearchParams();
  const search = params.get("search") ?? "";
  const [filter, choose] = useState<keyof typeof filters>("all");
  // A workspace page can still show everything that listens on this computer.
  const [mine, limit] = useState(true);
  const scoped = !!workspace && mine;
  const { data, error } = usePorts(
    scoped ? "workspaces/" + workspace + "/ports" : "ports",
  );
  const refresh = useMutation({
    mutationFn: () => request("ports/refresh", "POST"),
    onSettled: () => client.invalidateQueries({ queryKey: ["ports"] }),
  });
  const find = (text: string) =>
    setParams(text ? { search: text } : {}, { replace: true });
  const needle = search.toLowerCase();
  const rows = data
    ? portRows(data).filter(
        (p) =>
          filters[filter][1](p) &&
          [
            p.port,
            p.process,
            p.container,
            p.address,
            ...p.services.map((s) => s.service_name),
          ].some((v) => String(v).toLowerCase().includes(needle)),
      )
    : [];
  const s = data?.summary;
  return (
    <div className="monitoring">
      <PageTitle workspace={workspace} name={home?.name} title="Ports">
        <div className="sp-row">
          {data?.checked_at && (
            <small>
              Checked {new Date(data.checked_at).toLocaleTimeString()}
            </small>
          )}
          <Button
            variant="outline"
            disabled={refresh.isPending}
            onClick={() => refresh.mutate()}
          >
            <RefreshCw className={refresh.isPending ? "animate-spin" : ""} />
            Refresh
          </Button>
        </div>
      </PageTitle>
      {(error || data?.error) && (
        <p role="alert" className="sp-warning">
          {error?.message ?? data?.error}
        </p>
      )}
      {s && (
        <div className="metric-cards">
          <Card label="Active listeners" value={s.active_listeners} />
          <Card
            label="Published Docker ports"
            value={s.published_docker_ports}
          />
          <Card label="Conflicts" value={s.conflicts} alert={s.conflicts > 0} />
          <Card label="Unmanaged listeners" value={s.unmanaged_listeners} />
          <Card label="Missing listeners" value={s.missing_listeners} />
        </div>
      )}
      {!!data?.conflicts?.length && (
        <section className="warnings" aria-label="Port conflicts">
          {data.conflicts.map((c) => (
            <ConflictNote
              key={c.id}
              item={c}
              refresh={() => refresh.mutate()}
            />
          ))}
        </section>
      )}
      <div className="service-toolbar">
        <div className="search">
          <Search />
          <input
            aria-label="Search ports"
            placeholder="Port, process or service..."
            value={search}
            onChange={(e) => find(e.target.value)}
          />
          {search && (
            <button aria-label="Clear port search" onClick={() => find("")}>
              <X />
            </button>
          )}
        </div>
        <div className="chips" role="group" aria-label="Port filter">
          {(Object.keys(filters) as (keyof typeof filters)[]).map((k) => (
            <button
              key={k}
              aria-pressed={filter === k}
              onClick={() => choose(k)}
            >
              {filters[k][0]}
            </button>
          ))}
          {workspace && (
            <button aria-pressed={mine} onClick={() => limit(!mine)}>
              Current workspace
            </button>
          )}
        </div>
      </div>
      {data ? (
        <PortTable rows={rows} />
      ) : (
        !error && <p role="status">Loading ports…</p>
      )}
    </div>
  );
}
