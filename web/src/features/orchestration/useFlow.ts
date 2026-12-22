import type { Conflict } from "../ports/api";
import { createContext, useContext, useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { request } from "../../services/api";
import { listen, useConnection } from "../realtime/client";
import { runtime, type Controls } from "../services/runtime";
import type { Service } from "../services/model";
import { effective, useConnections } from "../remote/api";
import { useActions } from "../workspaces/actions";

export type Edge = {
  id?: string;
  source_service_id?: string;
  target_service_id: string;
  target_endpoint_id: string;
  relationship_type: string;
  startup_condition: string;
  auto_start: boolean;
  startup_timeout_ms: number;
  enabled: boolean;
};
export type Check = {
  id?: string;
  service_id?: string;
  endpoint_id: string;
  type: string;
  enabled: boolean;
  timeout_ms: number;
  startup_timeout_ms: number;
  interval_ms: number;
  startup_interval_ms: number;
  initial_delay_ms: number;
  failure_threshold: number;
  success_threshold: number;
  path: string;
  expected_status: string;
  method: string;
  tls: boolean;
  grpc_service: string;
  database: string;
  username: string;
  password_env: string;
  virtual_host: string;
};
export type Sample = {
  state: string;
  error?: string;
  checked_at: string;
  duration_ms: number;
};
type Graph = {
  checks: Record<string, Check>;
  dependencies: Edge[];
  revision: string;
};
export type Item = {
  service_id: string;
  name: string;
  reason?: string;
  endpoint?: string;
  changed_keys?: string[];
};
type Step = {
  service_id: string;
  name: string;
  execution_mode: string;
  intent: string;
  state: string;
  message?: string;
  problem?: string;
  port_conflicts?: Conflict[];
  optional: boolean;
  shared: boolean;
  root: boolean;
  ready: boolean;
  gates: Edge[] | null;
  requires: Edge[] | null;
  review?: Service;
  started_at_ms: number;
  completed_at_ms: number;
};
export type Plan = {
  preserved?: { service_id: string; name: string; reason: string }[];
  action: string;
  service_ids: string[];
  steps: Step[];
  revision: string;
  excluded: string[] | null;
  warnings: string[] | null;
  transition?: { to_name: string };
  remote_environment?: string;
  skipped?: Item[] | null;
};
export type Operation = Plan & {
  operation_id: string;
  state: string;
  done: number;
  successful: number;
  created_at_ms: number;
  completed_at_ms: number;
};
export function useWorkspaceFlow(
  id: string,
  items: Service[],
  controls: Controls,
  close: () => void,
) {
  const base = "workspaces/" + id + "/";
  const client = useQueryClient();
  const { notify } = useActions();
  const connected = useConnection() === "Connected";
  const options = {
    enabled: items.length > 0,
    refetchInterval: connected ? (false as const) : 3000,
    retry: false,
  };
  const graph = useQuery({
    ...options,
    queryKey: ["flow", id, "graph"],
    queryFn: () => request<Graph>(base + "graph"),
  });
  const { data: health = {} } = useQuery({
    ...options,
    queryKey: ["flow", id, "health"],
    queryFn: () => request<Record<string, Sample>>(base + "health"),
  });
  const { data: operations = [] } = useQuery({
    ...options,
    queryKey: ["flow", id, "operations"],
    queryFn: () => request<Operation[]>(base + "operations"),
  });
  useEffect(() => {
    let timer: number | undefined;
    const keys = new Set<string>();
    const off = listen((e) => {
      if (e.workspace_id && e.workspace_id !== id) return;
      if (e.type.startsWith("orchestration.")) keys.add("operations");
      else if (
        e.type === "health.changed" ||
        e.type === "service.status.changed"
      )
        keys.add("health");
      else if (
        [
          "dependency.changed",
          "health.configuration.changed",
          "service.configuration.changed",
          "remote.environment.updated",
          "remote.endpoint.updated",
          "profile.applied",
          "profile.application.failed",
          "subscribed",
          "resync.required",
        ].includes(e.type)
      )
        keys.add("all");
      else return;
      timer ??= window.setTimeout(() => {
        for (const k of keys)
          void client.invalidateQueries({
            queryKey: k === "all" ? ["flow", id] : ["flow", id, k],
          });
        keys.clear();
        timer = undefined;
      }, 100);
    });
    return () => {
      off();
      clearTimeout(timer);
    };
  }, [id, client]);
  const { data: connections } = useConnections(id, items.length > 0);
  const edges = graph.data?.dependencies ?? [];
  const checks = graph.data?.checks ?? {};
  const [plan, setPlan] = useState<Plan>();
  const [busy, setBusy] = useState(false);
  const [issue, setIssue] = useState("");
  const [fast, setFast] = useState(
    () => localStorage.getItem("sp-fast") === "true",
  );
  const [focus, setFocus] = useState("");
  const name = (key: string) =>
    items.find((i) => i.id === key)?.name ?? "Removed service";
  const outgoing = (key: string) =>
    edges.filter((d) => d.source_service_id === key);
  const incoming = (key: string) =>
    edges.filter((d) => d.target_service_id === key);
  // The target of a link with the applied profile on top.
  const view = (key: string) => {
    const n = items.find((i) => i.id === key);
    return (
      n &&
      effective(
        n,
        connections?.find((c) => c.service_id === key),
      )
    );
  };
  function remote(d: Edge) {
    const n = view(d.target_service_id);
    if (n?.execution_mode !== "remote") return "";
    const own = items
      .find((i) => i.id === n.id)
      ?.endpoints.find((e) => e.id === d.target_endpoint_id);
    const list = connections?.find((c) => c.service_id === n.id)?.endpoints;
    const e = own
      ? list?.find((e) => e.endpoint_key === own.key)
      : list && (list.find((e) => e.is_primary) ?? list[0]);
    return e?.check?.availability ?? "missing";
  }
  function ready(d: Edge) {
    const seen = remote(d);
    if (seen) return seen === "available";
    const n = view(d.target_service_id);
    const r = n && controls.byId.get(n.id);
    return (
      n?.enabled &&
      (n.execution_mode === "external" || r?.state === "running") &&
      ((d.startup_condition === "running" &&
        (!n.docker?.native_health || r?.container?.health === "healthy")) ||
        health[d.target_endpoint_id]?.state === "healthy")
    );
  }
  function summary(n: Service) {
    const links = outgoing(n.id).filter(
      (e) => e.enabled && e.relationship_type !== "informational",
    );
    const good = links.filter(ready).length;
    const open = links.filter((d) => remote(d) === "unchecked").length;
    const native = controls.byId.get(n.id)?.container?.health;
    const states = n.endpoints.flatMap((e) => health[e.id!]?.state ?? []);
    const shown = view(n.id)?.availability;
    return {
      health: shown
        ? shown === "available"
          ? "healthy"
          : ["unchecked", "unknown", "checking", "not_approved"].includes(shown)
            ? shown.replace("_", " ")
            : "unhealthy"
        : (["unhealthy", "checking", "unknown", "healthy", "disabled"].find(
            (x) => states.includes(x),
          ) ??
          // Docker's own health is not a StackPilot readiness check.
          (["healthy", "unhealthy"].includes(native ?? "")
            ? "docker " + native
            : "unknown")),
      dependencies: !links.length
        ? "None"
        : shown
          ? // Local dependencies do not serve a remote service.
            "Not used"
          : good + "/" + links.length + " ready",
      degraded:
        good + open < links.length &&
        controls.byId.get(n.id)?.state === "running",
    };
  }
  async function refresh() {
    await client.invalidateQueries({ queryKey: ["flow", id] });
  }
  async function submit(p: Plan) {
    setBusy(true);
    setIssue("");
    try {
      for (const step of p.steps)
        if (step.review) await runtime.trust(step.review);
      const op = await request<Operation>(base + "operations", "POST", {
        action: p.action,
        service_ids: p.service_ids,
        revision: p.revision,
      });
      setFocus(op.operation_id);
      setPlan(undefined);
      controls.select([]);
      await refresh();
    } catch (e) {
      if (plan) setIssue((e as Error).message);
      else notify((e as Error).message);
    } finally {
      setBusy(false);
      void client.invalidateQueries({ queryKey: ["services", id] });
    }
  }
  async function preview(action: string, ids?: string[], force = true) {
    setIssue("");
    setBusy(true);
    try {
      const p = await request<Plan>(base + "plans", "POST", {
        action,
        service_ids: ids,
      });
      close();
      if (
        !force &&
        fast &&
        action === "start" &&
        !p.warnings?.length &&
        !p.steps.some((t) => t.review || t.problem || t.port_conflicts?.length)
      )
        await submit(p);
      else setPlan(p);
    } catch (e) {
      notify((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  function only(n: Service) {
    const missing = outgoing(n.id).filter(
      (e) => e.enabled && e.relationship_type === "required" && !ready(e),
    );
    if (missing.length)
      notify(
        "Starting only " +
          n.name +
          ". Unavailable or unchecked: " +
          missing.map((e) => name(e.target_service_id)).join(", "),
      );
    controls.run("start", n);
  }
  return {
    items,
    view,
    controls,
    edges,
    checks,
    health,
    operations,
    issue,
    busy,
    plan,
    setPlan,
    preview,
    submit,
    refresh,
    name,
    outgoing,
    incoming,
    ready,
    summary,
    only,
    base,
    focus,
    setFocus,
    fast,
    setFast,
    problem: graph.error?.message,
  };
}
export type Flow = ReturnType<typeof useWorkspaceFlow>;
export const FlowContext = createContext<Flow | null>(null);
export const useFlow = () => useContext(FlowContext)!;
