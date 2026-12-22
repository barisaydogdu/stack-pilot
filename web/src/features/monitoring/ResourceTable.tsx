import { Fragment, useState } from "react";
import { Link } from "react-router-dom";
import { ChevronRight, Search, TriangleAlert } from "lucide-react";
import {
  ColumnMenu,
  SortHead,
  useSort,
  useStoredList,
} from "../../components/ui/table";
import {
  bytes,
  count,
  duration,
  missing,
  percent,
  rate,
  type Usage,
} from "./api";

const columns = {
  name: "Service",
  workspace: "Workspace",
  execution_mode: "Mode",
  state: "Runtime",
  cpu_percent: "CPU",
  memory_bytes: "Memory",
  process_count: "Processes",
  thread_count: "Threads",
  disk_read_rate: "Disk Read",
  disk_write_rate: "Disk Write",
  network_receive_rate: "Network RX",
  network_send_rate: "Network TX",
  uptime_seconds: "Uptime",
  restart_count: "Restarts",
};
type Column = keyof typeof columns;
const keys = Object.keys(columns) as Column[];
const texts: Column[] = ["name", "workspace", "execution_mode", "state"];
export const modes: Record<string, string> = {
  local: "Local",
  docker: "Docker",
  external: "External",
  remote: "Remote",
};
export const reason = (u: Usage) =>
  u.reason ||
  {
    measured: "",
    pending: "Waiting for a second sample",
    stopped: "Not running",
    unavailable: "Measurement unavailable",
    unsupported: "Not measured on this computer",
  }[u.measurement];

function show(u: Usage, k: Column, workspace: string) {
  switch (k) {
    case "name":
      return u.name;
    case "workspace":
      return workspace;
    case "execution_mode":
      return modes[u.execution_mode] ?? u.execution_mode;
    case "state":
      return u.state;
    case "cpu_percent":
      return percent(u.cpu_percent);
    case "memory_bytes":
      return bytes(u.memory_bytes);
    case "uptime_seconds":
      return duration(u.uptime_seconds);
    case "process_count":
    case "thread_count":
    case "restart_count":
      return count(u[k]);
    default:
      return rate(u[k]);
  }
}

function More({ u }: { u: Usage }) {
  const facts: [string, string][] = [
    ["Share of host CPU", percent(u.cpu_host_percent)],
    [
      "Memory method",
      u.memory_method === "rss"
        ? "Resident set, shared pages counted per process"
        : u.memory_method === "container"
          ? "Container memory without inactive file cache"
          : missing,
    ],
    ["Proportional memory (estimate)", bytes(u.memory_pss_bytes)],
    [
      "Memory limit",
      u.memory_limit_bytes == null
        ? missing
        : bytes(u.memory_limit_bytes) +
          " · " +
          percent(u.memory_limit_percent) +
          " used",
    ],
    ["Child processes", count(u.child_count)],
    ["Open files", count(u.open_files)],
    ["Disk read in total", bytes(u.disk_read_bytes)],
    ["Disk written in total", bytes(u.disk_write_bytes)],
    ["Network received in total", bytes(u.network_receive_bytes)],
    ["Network sent in total", bytes(u.network_send_bytes)],
  ];
  return (
    <>
      {reason(u) && <p>{reason(u)}</p>}
      {u.shared && (
        <p>Several services use this container. Totals count it only once.</p>
      )}
      <dl className="facts">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}

export function ResourceTable({
  items,
  names,
  global,
}: {
  items: Usage[];
  names: Map<string, string>;
  global: boolean;
}) {
  const [hidden, hide] = useStoredList<Column>("monitoring-columns", keys, [
    "thread_count",
    "restart_count",
  ]);
  const [search, setSearch] = useState("");
  const [mode, setMode] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [open, expand] = useState<string[]>([]);
  const title = (u: Usage) => names.get(u.workspace_id) ?? "";
  const sort = useSort<Usage, Column>(
    (u, k) => (k === "workspace" ? title(u) : u[k]),
    "cpu_percent",
    true,
  );
  const visible = keys.filter(
    (k) => !hidden.includes(k) && (global || k !== "workspace"),
  );
  const rows = sort.apply(
    items.filter(
      (u) =>
        (!mode || u.execution_mode === mode) &&
        (!workspace || u.workspace_id === workspace) &&
        (u.name + " " + title(u)).toLowerCase().includes(search.toLowerCase()),
    ),
  );
  return (
    <section aria-label="Service resources">
      <div className="service-toolbar">
        <h2>Services</h2>
        <div className="search">
          <Search />
          <input
            aria-label="Search resources"
            placeholder="Search services..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        <select
          aria-label="Execution mode"
          value={mode}
          onChange={(e) => setMode(e.target.value)}
        >
          <option value="">All modes</option>
          {Object.entries(modes).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
        {global && (
          <select
            aria-label="Workspace"
            value={workspace}
            onChange={(e) => setWorkspace(e.target.value)}
          >
            <option value="">All workspaces</option>
            {[...names].map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        )}
        <ColumnMenu
          names={keys
            .slice(1)
            .filter((k) => global || k !== "workspace")
            .map((k) => [k, columns[k]])}
          hidden={hidden}
          hide={hide}
        />
      </div>
      <div className="service-table data-table">
        <table>
          <thead>
            <tr>
              {visible.map((k) => (
                <SortHead
                  key={k}
                  id={k}
                  sort={sort}
                  numeric={!texts.includes(k)}
                >
                  {columns[k]}
                </SortHead>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((u) => {
              const on = open.includes(u.service_id);
              return (
                <Fragment key={u.service_id}>
                  <tr className={u.high_usage ? "high" : ""}>
                    {visible.map((k) => (
                      <td
                        key={k}
                        className={texts.includes(k) ? "" : "num"}
                        title={
                          !texts.includes(k) && show(u, k, "") === missing
                            ? reason(u) || "Not available for this runtime"
                            : undefined
                        }
                      >
                        {k === "name" ? (
                          <span className="sp-row">
                            <button
                              aria-label={
                                (on ? "Collapse " : "Expand ") + u.name
                              }
                              aria-expanded={on}
                              onClick={() =>
                                expand(
                                  on
                                    ? open.filter((x) => x !== u.service_id)
                                    : [...open, u.service_id],
                                )
                              }
                            >
                              <ChevronRight className={on ? "turned" : ""} />
                            </button>
                            <Link
                              to={"/workspaces/" + u.workspace_id}
                              state={{
                                service: u.service_id,
                                tab: "monitoring",
                              }}
                            >
                              {u.name}
                            </Link>
                            {u.high_usage && (
                              <span className="sp-status red">
                                <TriangleAlert size={13} />
                                High usage
                              </span>
                            )}
                          </span>
                        ) : (
                          show(u, k, title(u))
                        )}
                      </td>
                    ))}
                  </tr>
                  {on && (
                    <tr className="more">
                      <td colSpan={visible.length}>
                        <More u={u} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
        {!rows.length && (
          <p className="chart-empty">
            {items.length ? "No matching services" : "No services configured"}
          </p>
        )}
      </div>
    </section>
  );
}
