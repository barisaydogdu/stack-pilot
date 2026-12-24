import { FlowContext, useWorkspaceFlow } from "../orchestration/useFlow";
import { Preview, Progress } from "../orchestration/Operations";
import "../orchestration/flow.css";
import { createPortal } from "react-dom";
import "../logs/logs.css";
import { ServiceURLs } from "./ServiceURLs";
import { Link2, RefreshCw, SquareTerminal } from "lucide-react";
import { runtime, useRuntime, label, uptime } from "./runtime";
import {
  Buttons,
  Selection,
  Indicator,
  RuntimeBar,
  Review,
} from "./RuntimeControls";
import { useLocation, useNavigate } from "react-router-dom";
import { useEffect, useState, lazy, Suspense } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  Box,
  Plus,
  Search,
  List,
  LayoutGrid,
  Columns3,
  Group,
  ArrowUpDown,
  Check,
} from "lucide-react";
import type { Workspace } from "../../types/workspace";
import { Button } from "../../components/ui/button";
import { useActions } from "../workspaces/actions";
import {
  Actions,
  Cell,
  Drawer,
  mode,
  status,
  type Action,
  type Run,
  isTab,
} from "./ServiceDetails";
import { useStoredList } from "../../components/ui/table";
import { usePorts } from "../ports/api";
import { overviewPorts } from "./overviewPorts";
import { bytes, percent, useWorkspaceMetrics } from "../monitoring/api";
import { branchName, stateText, upstreamText, useGit } from "../git/api";
import "../monitoring/monitoring.css";
import "../git/git.css";
import { Badge, Modal, Options } from "./common";
import {
  categories,
  types,
  services,
  launch,
  conflicts,
  mapping,
  type Service,
  type Config,
} from "./model";
import {
  effective,
  failing,
  modes,
  primary,
  remote,
  states,
  useConnections,
} from "../remote/api";
import { ModeDialog, supported } from "../remote/ModeDialog";
import "../remote/remote.css";
import "./services.css";
const Panel = lazy(() => import("../logs/Panel"));
const Wizard = lazy(() => import("./Wizard"));
const ContainerWizard = lazy(() => import("./ContainerWizard"));
const RemoteWizard = lazy(() => import("../remote/RemoteWizard"));
const columns = {
  name: "Service",
  execution_mode: "Mode",
  runtime: "Runtime / Availability",
  port: "Port",
  health: "Health",
  cpu: "CPU",
  memory: "Memory",
  endpoints: "Effective Endpoint",
  dependencies: "Dependencies",
  branch: "Branch",
  changes: "Git Changes",
  uptime: "Uptime",
  category: "Category",
  project_type: "Project Type",
  executable: "Command / Container",
  enabled: "Configuration",
  pid: "PID",
};
export type Column = keyof typeof columns;
// Container ports resolve on the server, so prefer the resolved address.
function Effective({ item: s, address }: { item: Service; address?: string }) {
  const main = primary(s.endpoints);
  if (!main) return "No endpoints";
  return (
    <code
      className="truncate block effective"
      title={s.endpoints.map(mapping).join("\n")}
    >
      {address ?? main.host + ":" + main.port}
      {s.endpoints.length > 1 && " +" + (s.endpoints.length - 1)}
    </code>
  );
}
const keys = Object.keys(columns) as Column[];
const infra = [
  "database",
  "cache",
  "message_broker",
  "gateway",
  "infrastructure",
];
export function Dashboard({
  dock,
  workspaceActions,
  workspace,
  adding,
  setAdding,
}: {
  workspaceActions?: React.ReactNode;
  dock?: HTMLDivElement | null;
  workspace: Workspace;
  adding: boolean;
  setAdding: (open: boolean) => void;
}) {
  const id = workspace.id;
  const [showURLs, setShowURLs] = useState(false);
  const [panel, showPanel] = useState(true);
  const [logRequest, openLogs] = useState<{ id: string }>();
  function logs(service: string) {
    showPanel(true);
    openLogs({ id: service });
    close();
  }
  const { notify } = useActions();
  const client = useQueryClient();
  const {
    data: saved = [],
    isPending,
    isError,
    refetch,
  } = useQuery({
    queryKey: ["services", id],
    queryFn: ({ signal }) => services.list(id, signal),
    staleTime: 0,
  });
  const { data: connections } = useConnections(id, saved.length > 0);
  const connection = (key: string) =>
    connections?.find((c) => c.service_id === key);
  const items = saved.map((s) => effective(s, connection(s.id)));
  const original = (s: Service) => saved.find((x) => x.id === s.id) ?? s;
  const [hidden, hide] = useStoredList<Column>("service-columns", keys, [
    "project_type",
    "category",
  ]);
  const { data: resources } = useWorkspaceMetrics(
    id,
    saved.length > 0 && !(hidden.includes("cpu") && hidden.includes("memory")),
  );
  const usage = (s: Service) =>
    resources?.services.find((u) => u.service_id === s.id);
  const measured = (s: Service) => usage(s)?.measurement === "measured";
  const { data: git } = useGit(
    "workspaces/" + id + "/git",
    saved.length > 0 &&
      !(hidden.includes("branch") && hidden.includes("changes")),
  );
  const repository = (s: Service) =>
    git?.repositories.find((r) =>
      r.services.some((x) => x.service_id === s.id),
    );
  const navigate = useNavigate();
  const [switching, stage] = useState<{ item: Service; mode: string }>();
  const [active, setActive] = useState<{ action: Action; item: Service }>();
  const controls = useRuntime(
    id,
    items,
    active?.action === "view" ? active.item.id : "",
  );
  const [picking, pick] = useState<"container" | "remote">();
  const flow = useWorkspaceFlow(id, saved, controls, close);
  const removing =
    active?.action === "remove" &&
    !!controls.byId.get(active.item.id)?.process_group_id;
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("");
  const [type, setType] = useState("");
  const [execution, setMode] = useState("");
  const [group, setGroup] = useState(false);
  const [grid, setGrid] = useState(false);
  const [sort, setSort] = useState<Column>("name");
  const [desc, reverse] = useState(false);
  const visible = keys.filter((k) => !hidden.includes(k));
  const { data: portReport } = usePorts(
    "workspaces/" + id + "/ports",
    saved.length > 0 && (visible.includes("port") || sort === "port"),
  );
  const ports = overviewPorts(items, portReport?.listeners);
  function reset() {
    setSearch("");
    setCategory("");
    setType("");
    setMode("");
  }
  function close() {
    setActive(undefined);
    setAdding(false);
    pick(undefined);
  }
  const mutate = useMutation({
    mutationFn: (change: () => Promise<Service | void>) => change(),
    onSuccess: refresh,
  });
  async function refresh() {
    await Promise.all([
      client.invalidateQueries({ queryKey: ["services", id] }),
      client.invalidateQueries({ queryKey: ["runtime", id] }),
      client.invalidateQueries({ queryKey: ["remote", id] }),
      client.invalidateQueries({ queryKey: ["workspaces"] }),
    ]);
  }
  async function done(message: string) {
    await refresh();
    notify(message);
    reset();
    close();
  }
  const run: Run = async (action, item) => {
    if (mutate.isPending) return;
    if (action === "logs") {
      logs(item.id);
      return;
    }
    if (action === "endpoint") {
      navigate("/workspaces/" + id + "/remote-environments", {
        state: {
          service: item.id,
          environment: connection(item.id)?.remote_environment,
        },
      });
      return;
    }
    if (action === "test") {
      const target = primary(item.endpoints);
      try {
        const r = await remote.test(target!.id!);
        const state = r.availability ?? "unknown";
        notify(
          item.name +
            ": " +
            states[state] +
            (failing(state)
              ? ". " + (r.advice ?? r.error ?? "")
              : " · " + r.duration_ms.toFixed(0) + " ms"),
        );
        await refresh();
      } catch (e) {
        notify((e as Error).message);
      }
      return;
    }
    mutate.reset();
    if (isTab(action) || action === "edit" || action === "remove") {
      setActive({ action, item });
      return;
    }
    try {
      if (action === "duplicate") {
        const copy = await mutate.mutateAsync(() =>
          services.duplicate(item.id),
        );
        reset();
        notify(
          copy && conflicts(copy, items).length
            ? "Service duplicated. Check shared endpoint mappings."
            : "Service duplicated",
        );
      } else {
        await mutate.mutateAsync(() =>
          services.edit(item.id, { enabled: !item.enabled }),
        );
        notify(item.enabled ? "Service disabled" : "Service enabled");
      }
      close();
    } catch (e) {
      notify(e instanceof Error ? e.message : "Unable to update service");
    }
  };
  // Other pages link to one tab of a service.
  const { state: link, pathname } = useLocation();
  const target = (link as { service?: string; tab?: Action } | null) ?? {};
  const linked = target.tab && items.find((s) => s.id === target.service);
  useEffect(() => {
    if (!linked) return;
    setActive({ action: target.tab!, item: linked });
    navigate(pathname, { replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [linked?.id, target.tab]);
  const edit = active?.action === "edit" ? original(active.item) : undefined;
  async function save(config: Config) {
    await mutate.mutateAsync(() =>
      edit ? services.edit(edit.id, config) : services.create(id, config),
    );
    notify(edit ? "Service updated" : "Service added");
    reset();
    close();
  }
  const filtered = items.filter(
    (s) =>
      (!category || s.category === category) &&
      (!type || s.project_type === type) &&
      (!execution || s.execution_mode === execution) &&
      [
        s.name,
        s.description,
        s.working_directory,
        launch(s),
        s.tags.join(" "),
        categories[s.category],
        types[s.project_type],
        ports.get(s.id)?.text,
        ...s.endpoints.map(mapping),
      ]
        .join(" ")
        .toLocaleLowerCase()
        .includes(search.trim().toLocaleLowerCase()),
  );
  function field(s: Service) {
    const r = controls.byId.get(s.id);
    switch (sort) {
      case "health":
      case "dependencies":
        return flow.summary(s)[sort];
      case "enabled":
        return status(s);
      case "executable":
        return launch(s);
      case "endpoints":
        return s.endpoints.map(mapping).join(" ");
      case "runtime":
        return label(s, r);
      case "port":
        return ports.get(s.id)?.text ?? "";
      case "pid":
        return String(r?.pid ?? "");
      case "uptime":
        return String(r?.uptime_seconds ?? "");
      case "cpu":
        return (usage(s)?.cpu_percent ?? -1).toFixed(3);
      case "memory":
        return String(usage(s)?.memory_bytes ?? -1);
      case "branch":
        return repository(s) ? branchName(repository(s)!) : "";
      case "changes":
        return String(repository(s)?.counts.changed ?? -1);
      default:
        return s[sort];
    }
  }
  filtered.sort(
    (a, b) =>
      (desc ? -1 : 1) *
      field(a).localeCompare(field(b), undefined, { numeric: true }),
  );
  const groups = group
    ? Object.keys(categories)
        .map((k) => ({
          label: categories[k],
          rows: filtered.filter((s) => s.category === k),
        }))
        .filter((g) => g.rows.length)
    : [{ label: "", rows: filtered }];
  const counts = [0, 0, 0, 0];
  for (const item of items)
    counts[
      item.category === "frontend"
        ? 0
        : item.category === "backend"
          ? 1
          : infra.includes(item.category)
            ? 2
            : 3
    ]++;
  const changes = (s: Service) =>
    controls.byId.get(s.id)?.changed_keys?.join(", ");
  function order(key: Column) {
    reverse(sort === key && !desc);
    setSort(key);
  }
  function add() {
    setActive(undefined);
    setAdding(true);
  }
  const addButton = (
    <Button onClick={add}>
      <Plus />
      Add Service
    </Button>
  );
  return (
    <FlowContext.Provider value={flow}>
      <section className="service-panel">
        <div className="sp-row service-title">
          <h2>
            Services{" "}
            <span>
              {isPending || isError ? workspace.service_count : items.length}
            </span>
          </h2>
          {!!items.length &&
            ["Frontend", "Backend", "Infrastructure", "Other"].map(
              (label, i) => (
                <small key={label}>
                  {counts[i]} {label}
                </small>
              ),
            )}
          <div className="sp-row ml-auto flex-wrap">
            {!!saved.length && (
              <Button
                size="sm"
                variant="outline"
                onClick={() => setShowURLs(true)}
              >
                <Link2 /> Service URLs
              </Button>
            )}
            {workspaceActions}
            <Button
              size="icon"
              variant="ghost"
              title="Refresh runtime"
              aria-label="Refresh runtime"
              onClick={() => controls.refresh()}
            >
              <RefreshCw />
            </Button>
            {dock && !!items.length && (
              <Button size="sm" variant="outline" onClick={() => logs("")}>
                <SquareTerminal /> View Logs
              </Button>
            )}
          </div>
        </div>
        {showURLs && (
          <ServiceURLs
            workspace={id}
            services={saved}
            close={() => setShowURLs(false)}
          />
        )}
        {dock &&
          panel &&
          !!items.length &&
          createPortal(
            <Suspense fallback={<div role="status">Loading logs…</div>}>
              <Panel
                workspace={id}
                items={items}
                names={new Map([[id, workspace.name]])}
                global={false}
                close={() => showPanel(false)}
                request={logRequest}
              />
            </Suspense>,
            dock,
          )}
        {isPending ? (
          <p role="status">Loading services…</p>
        ) : isError ? (
          <div className="empty services">
            <h2>Could not load services</h2>
            <Button variant="outline" onClick={() => refetch()}>
              Try again
            </Button>
          </div>
        ) : !items.length ? (
          <section className="empty services">
            <Box size={30} />
            <h2>No services configured</h2>
            <p>
              Add a local project, a Docker container, an externally managed
              service or a remote one.
            </p>
            {addButton}
          </section>
        ) : (
          <>
            <RuntimeBar items={items} controls={controls} />
            <Progress run={run} />
            <div className="service-toolbar">
              <div className="search">
                <Search />
                <input
                  type="search"
                  aria-label="Search services"
                  placeholder="Search services..."
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
              </div>
              <select
                aria-label="Filter by category"
                value={category}
                onChange={(e) => setCategory(e.target.value)}
              >
                <option value="">All categories</option>
                <Options values={categories} />
              </select>
              <select
                aria-label="Filter by project type"
                value={type}
                onChange={(e) => setType(e.target.value)}
              >
                <option value="">All project types</option>
                <Options values={types} />
              </select>
              <select
                aria-label="Filter by mode"
                value={execution}
                onChange={(e) => setMode(e.target.value)}
              >
                <option value="">All modes</option>
                <option value="local">Local</option>
                <option value="external">External</option>
                <option value="docker">Docker</option>
                <option value="remote">Remote</option>
              </select>
              <div className="sp-row">
                <Button
                  variant="outline"
                  size="icon"
                  aria-pressed={group}
                  title="Group by category"
                  aria-label="Group by category"
                  onClick={() => setGroup(!group)}
                >
                  <Group />
                </Button>
                <Menu.Root>
                  <Menu.Trigger asChild>
                    <Button
                      variant="outline"
                      size="icon"
                      title="Sort services"
                      aria-label="Sort services"
                    >
                      <ArrowUpDown />
                    </Button>
                  </Menu.Trigger>
                  <Menu.Portal>
                    <Menu.Content className="menu" align="end">
                      {keys.map((k) => (
                        <Menu.Item key={k} onSelect={() => order(k)}>
                          {columns[k]}
                          {sort === k && (desc ? " ↓" : " ↑")}
                        </Menu.Item>
                      ))}
                    </Menu.Content>
                  </Menu.Portal>
                </Menu.Root>
                {!grid && (
                  <Menu.Root>
                    <Menu.Trigger asChild>
                      <Button
                        variant="outline"
                        size="icon"
                        aria-label="Columns"
                        title="Columns"
                      >
                        <Columns3 />
                      </Button>
                    </Menu.Trigger>
                    <Menu.Portal>
                      <Menu.Content className="menu" align="end">
                        {keys.slice(1).map((k) => (
                          <Menu.CheckboxItem
                            key={k}
                            checked={!hidden.includes(k)}
                            onSelect={(e) => e.preventDefault()}
                            onCheckedChange={(on) =>
                              hide(
                                on
                                  ? hidden.filter((v) => v !== k)
                                  : [...hidden, k],
                              )
                            }
                          >
                            {columns[k]}
                            <Menu.ItemIndicator className="ml-auto">
                              <Check />
                            </Menu.ItemIndicator>
                          </Menu.CheckboxItem>
                        ))}
                      </Menu.Content>
                    </Menu.Portal>
                  </Menu.Root>
                )}
                <div className="segmented">
                  <button
                    aria-label="Service table"
                    aria-pressed={!grid}
                    onClick={() => setGrid(false)}
                  >
                    <List />
                  </button>
                  <button
                    aria-label="Service grid"
                    aria-pressed={grid}
                    onClick={() => setGrid(true)}
                  >
                    <LayoutGrid />
                  </button>
                </div>
              </div>
            </div>
            {!filtered.length ? (
              <section className="empty services">
                <h2>No matching services</h2>
                <Button variant="outline" onClick={reset}>
                  Clear filters
                </Button>
              </section>
            ) : (
              groups.map(({ label, rows }) => (
                <div key={label}>
                  {label && (
                    <h3>
                      {label} · {rows.length}
                    </h3>
                  )}
                  {grid ? (
                    <div className="cards">
                      {rows.map((s) => (
                        <article key={s.id} className="service-tile">
                          <div className="sp-row">
                            <Selection item={s} controls={controls} />
                            <Badge item={s} />
                            <button
                              className="truncate grow text-left"
                              onClick={() => run("view", s)}
                              title={s.name}
                            >
                              {s.name}
                            </button>
                            <Actions item={s} run={run} />
                          </div>
                          <div className="sp-row justify-between">
                            <Indicator item={s} r={controls.byId.get(s.id)} />
                            {controls.byId.get(s.id)?.restart_required && (
                              <small title={changes(s)}>Restart required</small>
                            )}
                            <Buttons item={s} controls={controls} />
                          </div>
                          <p>
                            {categories[s.category]} · {types[s.project_type]} ·{" "}
                            {mode(s)}
                          </p>
                          <code className="truncate" title={launch(s)}>
                            {launch(s)}
                          </code>
                          <div className="sp-row justify-between">
                            <Cell item={s} column="endpoints" items={items} />
                            <Cell item={s} column="enabled" items={items} />
                          </div>
                        </article>
                      ))}
                    </div>
                  ) : (
                    <div className="service-table">
                      <table aria-label={label || "Services"}>
                        <thead>
                          <tr>
                            <th>
                              <span className="sr-only">Select</span>
                            </th>
                            {visible.map((k) => (
                              <th
                                key={k}
                                className={"col-" + k}
                                aria-sort={
                                  sort === k
                                    ? desc
                                      ? "descending"
                                      : "ascending"
                                    : undefined
                                }
                              >
                                <button onClick={() => order(k)}>
                                  {columns[k]}
                                  {sort === k && (desc ? " ↓" : " ↑")}
                                </button>
                              </th>
                            ))}
                            <th className="col-actions">
                              <span className="sr-only">Actions</span>
                            </th>
                          </tr>
                        </thead>
                        <tbody>
                          {rows.map((s) => (
                            <tr
                              key={s.id}
                              onClick={(e) => {
                                if (
                                  (e.target as HTMLElement).closest("td") &&
                                  !(e.target as HTMLElement).closest(
                                    "button,input,select",
                                  )
                                )
                                  run("view", s);
                              }}
                              onKeyDown={(e) => {
                                if (
                                  (e.key !== "ArrowDown" &&
                                    e.key !== "ArrowUp") ||
                                  !(e.target as HTMLElement).closest("td")
                                )
                                  return;
                                e.preventDefault();
                                const row =
                                  e.key === "ArrowDown"
                                    ? e.currentTarget.nextElementSibling
                                    : e.currentTarget.previousElementSibling;
                                row?.querySelector("button")?.focus();
                              }}
                            >
                              <td>
                                <Selection item={s} controls={controls} />
                              </td>
                              {visible.map((k) => (
                                <td key={k}>
                                  {k === "name" ? (
                                    <button
                                      className="service-name"
                                      onClick={() => run("view", s)}
                                    >
                                      <Badge item={s} />
                                      <span className="truncate" title={s.name}>
                                        {s.name}
                                      </span>
                                    </button>
                                  ) : k === "runtime" ? (
                                    <>
                                      <Indicator
                                        item={s}
                                        r={controls.byId.get(s.id)}
                                      />
                                      {controls.byId.get(s.id)
                                        ?.restart_required && (
                                        <small
                                          className="block"
                                          title={changes(s)}
                                        >
                                          Restart required
                                        </small>
                                      )}
                                      {controls.byId.get(s.id)?.last_error && (
                                        <button
                                          className="block red"
                                          onClick={() => run("view", s)}
                                        >
                                          {controls.byId.get(s.id)?.forced
                                            ? "View Warning"
                                            : "View Error"}
                                        </button>
                                      )}
                                    </>
                                  ) : k === "port" ? (
                                    <code
                                      className="truncate block"
                                      title={ports.get(s.id)?.title}
                                    >
                                      {ports.get(s.id)?.text ?? "—"}
                                    </code>
                                  ) : k === "health" ? (
                                    <button
                                      className={
                                        "flow-" +
                                        flow
                                          .summary(s)
                                          .health.replace("docker ", "")
                                      }
                                      onClick={() => run("health", s)}
                                    >
                                      {flow.summary(s).health}
                                    </button>
                                  ) : k === "dependencies" ? (
                                    <button
                                      className={
                                        flow.summary(s).degraded
                                          ? "flow-degraded"
                                          : "flow-link"
                                      }
                                      onClick={() => run("dependencies", s)}
                                    >
                                      {flow.summary(s).degraded
                                        ? "Degraded · "
                                        : ""}
                                      {flow.summary(s).dependencies}
                                    </button>
                                  ) : k === "execution_mode" ? (
                                    <select
                                      className="mode-select"
                                      aria-label={"Mode of " + s.name}
                                      title="Change the mode"
                                      value={s.execution_mode}
                                      onChange={(e) =>
                                        stage({
                                          item: original(s),
                                          mode: e.target.value,
                                        })
                                      }
                                    >
                                      <option value={s.execution_mode}>
                                        {mode(s)}
                                      </option>
                                      {supported(original(s), true)
                                        .filter((m) => m !== s.execution_mode)
                                        .map((m) => (
                                          <option key={m} value={m}>
                                            {modes[m]}
                                          </option>
                                        ))}
                                    </select>
                                  ) : k === "endpoints" &&
                                    s.execution_mode !== "remote" ? (
                                    <button
                                      className="flow-link"
                                      aria-label={"Ports of " + s.name}
                                      onClick={() => run("ports", s)}
                                    >
                                      <Effective
                                        item={s}
                                        address={
                                          primary(
                                            connection(s.id)?.endpoints ?? [],
                                          )?.address
                                        }
                                      />
                                    </button>
                                  ) : k === "branch" || k === "changes" ? (
                                    repository(s) ? (
                                      <button
                                        className={
                                          k === "branch"
                                            ? "flow-link"
                                            : "git-state " +
                                              repository(s)!.state
                                        }
                                        title={
                                          k === "branch"
                                            ? "Against locally known upstream: " +
                                              upstreamText(repository(s)!)
                                            : undefined
                                        }
                                        onClick={() => run("git", s)}
                                      >
                                        {k === "branch"
                                          ? branchName(repository(s)!)
                                          : repository(s)!.counts.changed ||
                                            stateText(repository(s)!)}
                                      </button>
                                    ) : (
                                      "—"
                                    )
                                  ) : k === "cpu" || k === "memory" ? (
                                    measured(s) ? (
                                      <button
                                        className={
                                          "mono" +
                                          (usage(s)?.high_usage ? " red" : "")
                                        }
                                        title={
                                          k === "cpu"
                                            ? "100% is one core"
                                            : undefined
                                        }
                                        onClick={() => run("monitoring", s)}
                                      >
                                        {k === "cpu"
                                          ? percent(usage(s)?.cpu_percent)
                                          : bytes(usage(s)?.memory_bytes)}
                                      </button>
                                    ) : (
                                      "N/A"
                                    )
                                  ) : k === "pid" ? (
                                    (controls.byId.get(s.id)?.pid ?? "—")
                                  ) : k === "uptime" ? (
                                    uptime(
                                      controls.byId.get(s.id)?.uptime_seconds,
                                    )
                                  ) : (
                                    <Cell item={s} column={k} items={items} />
                                  )}
                                </td>
                              ))}
                              <td>
                                <div className="sp-row runtime-actions">
                                  <Buttons item={s} controls={controls} />
                                  <Actions item={s} run={run} />
                                </div>
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  )}
                </div>
              ))
            )}
          </>
        )}
        {(adding || edit) && (
          <Suspense fallback={<p>Loading configuration…</p>}>
            {picking === "remote" ? (
              <RemoteWizard
                workspace={workspace}
                items={items}
                back={() => pick(undefined)}
                close={close}
                done={done}
              />
            ) : picking || edit?.docker ? (
              <ContainerWizard
                workspace={workspace}
                items={items}
                item={edit}
                ports={edit && controls.byId.get(edit.id)?.container?.ports}
                back={() => pick(undefined)}
                close={close}
                done={done}
              />
            ) : (
              <Wizard
                workspace={workspace}
                items={items}
                item={edit}
                save={save}
                close={close}
                containers={() => pick("container")}
                remote={() => pick("remote")}
              />
            )}
          </Suspense>
        )}
        {active && isTab(active.action) && (
          <Drawer
            key={active.item.id + active.action}
            initial={active.action}
            controls={controls}
            item={items.find((s) => s.id === active.item.id) ?? active.item}
            saved={original(active.item)}
            items={items}
            run={run}
            close={close}
          />
        )}
        {active?.action === "remove" && (
          <Modal
            title={"Remove " + active.item.name + " from this workspace?"}
            close={close}
            busy={mutate.isPending}
            kind="confirm-service"
          >
            <div className="sp-body">
              <p>
                {active.item.docker
                  ? "Only the StackPilot registration will be removed. The Docker container keeps its current state. Its image, volumes and networks are not changed."
                  : "Only the StackPilot configuration will be removed. Your project files and local repository will not be deleted."}
              </p>
              {removing && (
                <p className="sp-warning">
                  The managed process group will be stopped before removal.
                </p>
              )}
              {mutate.error && (
                <p role="alert" className="red">
                  {mutate.error.message}
                </p>
              )}
            </div>
            <footer>
              <Button
                variant="outline"
                disabled={mutate.isPending}
                onClick={close}
              >
                Cancel
              </Button>
              <Button
                variant="destructive"
                disabled={mutate.isPending}
                onClick={() =>
                  mutate.mutate(
                    async () => {
                      if (removing)
                        await runtime.single(active.item.id, "stop");
                      return services.remove(active.item.id);
                    },
                    {
                      onSuccess: () => {
                        close();
                        notify("Service removed");
                      },
                    },
                  )
                }
              >
                {removing ? "Stop and Remove" : "Remove Service"}
              </Button>
            </footer>
          </Modal>
        )}
        {switching && (
          <ModeDialog
            item={switching.item}
            initial={switching.mode}
            saved={refresh}
            close={() => stage(undefined)}
          />
        )}
        <Review controls={controls} />
        <Preview run={run} />
      </section>
    </FlowContext.Provider>
  );
}
