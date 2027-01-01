import { request } from "../../services/api";
import { states } from "../remote/api";
import { controllable, type Service } from "./model";
import type { Container } from "./docker";
import { useConnection } from "../realtime/client";
import { useState, useEffect } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  keepPreviousData,
} from "@tanstack/react-query";
import { useActions } from "../workspaces/actions";

export type Operation = "start" | "stop" | "restart";
export type Runtime = {
  execution_id?: string;
  instance_id?: string;
  revision?: number;
  service_id: string;
  state:
    | "stopped"
    | "starting"
    | "running"
    | "stopping"
    | "restarting"
    | "failed"
    | "exited"
    | "paused"
    | "missing"
    | "unavailable"
    | "unknown";
  ownership: "managed" | "external" | "stackpilot" | "pre_existing" | "unknown";
  container?: Container;
  pid: number | null;
  process_group_id: number | null;
  uptime_seconds: number | null;
  started_at: string | null;
  exited_at: string | null;
  last_exit_code: number | null;
  last_exit_signal: string | null;
  last_error: string | null;
  restart_required: boolean;
  changed_keys?: string[];
  configuration_state?:
    | "up_to_date"
    | "restart_required"
    | "missing_configuration"
    | "file_unavailable";
  stop_requested: boolean;
  forced: boolean;
  stdout?: string;
  stderr?: string;
};
type Result = { service_id: string; result: string; message?: string };
type Intent = {
  action: Operation;
  scope: "single" | "selected" | "all";
  targets: Service[];
  review: Service[];
};
export const runtime = {
  list: (id: string, details: string, signal: AbortSignal) =>
    request<Runtime[]>(
      "workspaces/" +
        id +
        "/runtime" +
        (details ? "?details=" + encodeURIComponent(details) : ""),
      "GET",
      undefined,
      signal,
    ),
  trust: (s: Service) =>
    request<void>("services/" + s.id + "/trust", "POST", {
      updated_at: s.updated_at,
    }),
  single: (id: string, action: Operation) =>
    request<Runtime>("services/" + id + "/" + action, "POST"),
  bulk: (id: string, action: Operation, ids?: string[]) =>
    request<Result[]>(
      "workspaces/" + id + "/" + (ids ? "services/actions" : action),
      "POST",
      ids ? { action, service_ids: ids } : undefined,
    ),
};
export function uptime(seconds?: number | null) {
  if (seconds == null) return "—";
  if (seconds < 60) return seconds + "s";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return minutes + "m " + (seconds % 60) + "s";
  return Math.floor(minutes / 60) + "h " + (minutes % 60) + "m";
}
// A live native process group, or a container that still holds resources.
export const active = (r?: Runtime) =>
  !!r?.pid ||
  ["running", "paused", "restarting"].includes(r?.container?.state ?? "");
export function label(
  s: Pick<Service, "execution_mode" | "availability">,
  r?: Runtime,
) {
  if (s.execution_mode === "external") return "External";
  if (s.execution_mode === "remote")
    return s.availability === "missing"
      ? "Not configured"
      : states[s.availability ?? "unknown"];
  if (r?.state === "unavailable") return "Docker unavailable";
  return r ? r.state.charAt(0).toUpperCase() + r.state.slice(1) : "Unavailable";
}
export function useRuntime(id: string, items: Service[], details: string) {
  const { notify } = useActions();
  const client = useQueryClient();
  const [selected, select] = useState<string[]>([]);
  const [review, setReview] = useState<Intent>();
  const [results, show] = useState<Result[]>([]);
  const connected = useConnection() === "Connected";
  const [now, tick] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => tick(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const query = useQuery({
    queryKey: ["runtime", id, details],
    queryFn: ({ signal }) => runtime.list(id, details, signal),
    enabled: !!items.length,
    placeholderData: keepPreviousData,
    refetchInterval: connected ? false : 3000,
    refetchIntervalInBackground: false,
    staleTime: 0,
    retry: false,
    gcTime: 0,
  });
  const byId = new Map(
    (query.isError ? [] : query.data)?.map((r) => [
      r.service_id,
      active(r) && r.started_at
        ? {
            ...r,
            uptime_seconds: Math.max(
              0,
              Math.floor((now - Date.parse(r.started_at)) / 1000),
            ),
          }
        : r,
    ]),
  );
  const chosen = items.filter(
    (s) => selected.includes(s.id) && controllable(s),
  );
  const mutation = useMutation({
    mutationFn: async ({ action, scope, targets, review }: Intent) => {
      for (const s of review) await runtime.trust(s);
      if (scope === "single") {
        await runtime.single(targets[0].id, action);
        return [];
      }
      return runtime.bulk(
        id,
        action,
        scope === "all" ? undefined : targets.map((s) => s.id),
      );
    },
    onSuccess: (data) => {
      show(data);
      select([]);
    },
    onError: (e) => notify(e.message),
    onSettled: async () => {
      setReview(undefined);
      await Promise.all(
        ["runtime", "services"].map((k) =>
          client.invalidateQueries({ queryKey: [k, id] }),
        ),
      );
    },
  });
  function run(
    action: Operation,
    s?: Service,
    scope: Intent["scope"] = "single",
  ) {
    if (mutation.isPending) return;
    const targets = s ? [s] : scope === "all" ? items : chosen;
    const review = targets.filter(
      (item) =>
        action !== "stop" &&
        item.execution_mode === "local" &&
        item.enabled &&
        !item.trusted &&
        (action === "restart" || byId.get(item.id)?.state !== "running"),
    );
    const intent = { action, scope, targets, review };
    show([]);
    if (review.length) setReview(intent);
    else mutation.mutate(intent);
  }
  return {
    refresh: query.refetch,
    byId,
    chosen,
    select,
    selected,
    run,
    busy: mutation.isPending,
    unavailable: query.isError,
    review,
    results,
    dismiss: () => show([]),
    cancel: () => setReview(undefined),
    confirm: () => review && mutation.mutate(review),
  };
}
export type Controls = ReturnType<typeof useRuntime>;
