import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Clipboard, RefreshCw } from "lucide-react";
import { Button } from "../../components/ui/button";
import { SortHead, useSort } from "../../components/ui/table";
import { request } from "../../services/api";
import { useCopy } from "../services/common";
import type { Service } from "../services/model";
import {
  bytes,
  count,
  duration,
  percent,
  rate,
  useHistory,
  type Member,
  type Processes,
  type Range,
  type ServiceMetrics,
} from "./api";
import { Charts, RangeControls } from "./Charts";
import { reason } from "./ResourceTable";
import "./monitoring.css";

export function ServiceMonitoring({ item }: { item: Service }) {
  const base = "services/" + item.id + "/metrics";
  const [range, choose] = useState<Range>("5m");
  const [paused, pause] = useState(false);
  const { data: u, error } = useQuery({
    queryKey: ["metrics", "service", item.id],
    queryFn: ({ signal }) =>
      request<ServiceMetrics>(base, "GET", undefined, signal),
    refetchInterval: paused ? false : 3000,
    staleTime: 0,
  });
  const { data: history } = useHistory(base + "/history", range, paused);
  if (error && !u)
    return (
      <p role="alert" className="red">
        {error.message}
      </p>
    );
  if (!u) return <p role="status">Loading measurements…</p>;
  const facts: [string, string][] = [
    ["CPU now", percent(u.cpu_percent) + " of one core"],
    ["Share of host CPU", percent(u.cpu_host_percent)],
    [
      "CPU average / peak",
      percent(u.cpu_average) + " / " + percent(u.cpu_peak),
    ],
    ["Memory now", bytes(u.memory_bytes)],
    [
      "Memory average / peak",
      bytes(u.memory_average) + " / " + bytes(u.memory_peak),
    ],
    item.docker
      ? [
          "Memory limit",
          u.memory_limit_bytes == null
            ? "No limit"
            : bytes(u.memory_limit_bytes) +
              " · " +
              percent(u.memory_limit_percent) +
              " used",
        ]
      : ["Proportional memory (estimate)", bytes(u.memory_pss_bytes)],
    ["Processes", count(u.process_count)],
    ...(item.docker
      ? []
      : ([
          ["Threads", count(u.thread_count)],
          ["Open files", count(u.open_files)],
        ] as [string, string][])),
    [
      "Disk read / write",
      rate(u.disk_read_rate) + " / " + rate(u.disk_write_rate),
    ],
    [
      "Network receive / transmit",
      item.docker
        ? rate(u.network_receive_rate) + " / " + rate(u.network_send_rate)
        : "N/A for local processes",
    ],
    ["Uptime", duration(u.uptime_seconds)],
    ["Restarts", count(u.restart_count)],
  ];
  return (
    <div className="monitoring">
      {reason(u) && <p className="sp-warning">{reason(u)}</p>}
      <dl className="facts">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      <RangeControls
        range={range}
        choose={choose}
        paused={paused}
        pause={pause}
      />
      {history && (
        <Charts
          history={history}
          color={() => "var(--series-1)"}
          notes={{ cpu_percent: "100% is one core" }}
        />
      )}
    </div>
  );
}

type Key = "pid" | "name" | "cpu_percent" | "memory_bytes" | "thread_count";

export function ProcessTree({ item }: { item: Service }) {
  const copy = useCopy();
  const [closed, close] = useState<number[]>([]);
  const sort = useSort<Member, Key>((p, k) => p[k], "pid");
  const { data, error, refetch, isFetching } = useQuery({
    queryKey: ["processes", item.id],
    queryFn: ({ signal }) =>
      request<Processes>(
        "services/" + item.id + "/processes",
        "GET",
        undefined,
        signal,
      ),
    refetchInterval: 5000,
    staleTime: 0,
  });
  const list = data?.processes ?? [];
  const known = new Set(list.map((p) => p.pid));
  const lines: { p: Member; depth: number; children: number }[] = [];
  const visit = (parent: number | undefined, depth: number) => {
    const level = list.filter((p) =>
      parent === undefined ? !known.has(p.parent_pid) : p.parent_pid === parent,
    );
    for (const p of sort.apply(level)) {
      const children = list.filter((x) => x.parent_pid === p.pid).length;
      lines.push({ p, depth, children });
      if (!closed.includes(p.pid)) visit(p.pid, depth + 1);
    }
  };
  visit(undefined, 0);
  return (
    <>
      <div className="sp-row">
        <p className="grow">
          Processes that StackPilot started for this service. Arguments are not
          shown, because they can contain secrets.
        </p>
        <Button
          variant="outline"
          size="sm"
          disabled={isFetching}
          onClick={() => refetch()}
        >
          <RefreshCw />
          Refresh
        </Button>
      </div>
      {error && (
        <p role="alert" className="red">
          {error.message}
        </p>
      )}
      {data && !list.length ? (
        <p>{data.reason || "No running process"}</p>
      ) : (
        <div className="service-table data-table">
          <table aria-label="Process tree">
            <thead>
              <tr>
                <SortHead id="name" sort={sort}>
                  Process
                </SortHead>
                <SortHead id="pid" sort={sort} numeric>
                  PID
                </SortHead>
                <SortHead id="cpu_percent" sort={sort} numeric>
                  CPU
                </SortHead>
                <SortHead id="memory_bytes" sort={sort} numeric>
                  Memory
                </SortHead>
                <SortHead id="thread_count" sort={sort} numeric>
                  Threads
                </SortHead>
                <th className="num">Uptime</th>
              </tr>
            </thead>
            <tbody>
              {lines.map(({ p, depth, children }) => (
                <tr key={p.pid}>
                  <td>
                    <span
                      className="sp-row"
                      style={{ paddingLeft: Math.min(depth, 8) * 16 }}
                    >
                      {children > 0 ? (
                        <button
                          aria-label={
                            (closed.includes(p.pid) ? "Expand " : "Collapse ") +
                            p.pid
                          }
                          aria-expanded={!closed.includes(p.pid)}
                          onClick={() =>
                            close(
                              closed.includes(p.pid)
                                ? closed.filter((x) => x !== p.pid)
                                : [...closed, p.pid],
                            )
                          }
                        >
                          <ChevronRight
                            className={closed.includes(p.pid) ? "" : "turned"}
                          />
                        </button>
                      ) : (
                        <i className="leaf" />
                      )}
                      <code>{p.name}</code>
                      {p.leader && <small>main</small>}
                      {p.detached && <small>own process group</small>}
                    </span>
                  </td>
                  <td className="num">
                    <button
                      className="sp-row"
                      title="Copy PID"
                      aria-label={"Copy PID " + p.pid}
                      onClick={() => copy(String(p.pid))}
                    >
                      {p.pid}
                      <Clipboard size={12} />
                    </button>
                  </td>
                  <td className="num">{percent(p.cpu_percent)}</td>
                  <td className="num">{bytes(p.memory_bytes)}</td>
                  <td className="num">{count(p.thread_count)}</td>
                  <td className="num">{duration(p.uptime_seconds)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
