import { useEffect, useSyncExternalStore } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { Runtime } from "../services/runtime";
import type { Host, Overview, WorkspaceUsage } from "../monitoring/api";

export type Envelope<T = unknown> = {
  type: string;
  instance_id: string;
  workspace_id: string;
  service_id: string;
  execution_id: string;
  sequence: number;
  timestamp: string;
  data: T;
};
type State = "Connecting" | "Connected" | "Reconnecting" | "Disconnected";
type Listener = (e: Envelope) => void;
const events = new Set<Listener>();
export function listen(fn: Listener) {
  events.add(fn);
  return () => {
    events.delete(fn);
  };
}
let state: State = "Disconnected";
const changes = new Set<() => void>();
function update(next: State) {
  state = next;
  changes.forEach((f) => f());
}
function subscribe(fn: () => void) {
  changes.add(fn);
  return () => {
    changes.delete(fn);
  };
}
export function connected() {
  return state === "Connected";
}
export function useConnection() {
  return useSyncExternalStore(subscribe, () => state);
}

export function applyStatus(current: Runtime, snapshot: Runtime) {
  if (snapshot.service_id !== current.service_id) return current;
  if (
    snapshot.instance_id === current.instance_id &&
    (snapshot.revision ?? 0) <= (current.revision ?? 0)
  )
    return current;
  return {
    ...snapshot,
    restart_required: current.restart_required,
    changed_keys: current.changed_keys,
    configuration_state: current.configuration_state,
  };
}

let selectScope: ((scope: string) => void) | undefined;
// One owner above the router. Delay the initial dial until after StrictMode's
// setup/cleanup cycle. Scope changes replace the subscription on that socket.
export function useRealtime(scope: string) {
  const client = useQueryClient();
  useEffect(() => {
    const token = sessionStorage.getItem("stackpilot-token");
    if (!token) return;
    let closed = false,
      active = "",
      accepted = false,
      serial = 0,
      attempt = 0,
      last = 0;
    let ws: WebSocket | undefined;
    let retry: number,
      stable: number,
      watch: number,
      refresh: number | undefined;
    function synchronize() {
      if (refresh !== undefined) return;
      refresh = window.setTimeout(() => {
        refresh = undefined;
        if (active && active !== "*")
          // A new execution also changes which values await a restart.
          for (const key of ["runtime", "environment", "remote"])
            void client.invalidateQueries({ queryKey: [key, active] });
      }, 100);
    }
    function invalidateConfiguration(workspace: string) {
      for (const key of ["environment", "profiles"])
        void client.invalidateQueries({
          queryKey: [key, ...(workspace ? [workspace] : [])],
        });
    }
    function choose(next: string) {
      active = next;
      accepted = false;
      if (ws?.readyState !== WebSocket.OPEN) return;
      update("Connecting");
      ws.send(
        JSON.stringify({
          type: active ? "subscribe" : "unsubscribe",
          request_id: String(++serial),
          ...(active === "*" ? { global: true } : { workspace_id: active }),
        }),
      );
    }
    selectScope = choose;
    function receive(e: Envelope) {
      if (e.type === "connection.ready" || e.type === "heartbeat") return;
      if (["subscribed", "unsubscribed", "error"].includes(e.type)) {
        if ((e.data as { request_id: string }).request_id !== String(serial))
          return;
        if (e.type === "error") {
          update("Disconnected");
          return;
        }
        accepted = true;
        last = 0;
        update("Connected");
        synchronize();
        if (active)
          void client.invalidateQueries({
            queryKey: ["services", ...(active === "*" ? [] : [active])],
          });
      } else if (
        !accepted ||
        !active ||
        (e.workspace_id && active !== "*" && e.workspace_id !== active)
      )
        return;
      if (e.type === "service.status.changed" && e.sequence > last) {
        last = e.sequence;
        const snapshot = e.data as Runtime;
        // Cancel superseded HTTP reads. A coalesced authoritative read also
        // reconciles details and command edits outside the process registry.
        const key = { queryKey: ["runtime", active] };
        void client.cancelQueries(key);
        client.setQueriesData<Runtime[]>(key, (old) =>
          old?.map((r) => applyStatus(r, snapshot)),
        );
        synchronize();
      }
      if (
        e.type === "resync.required" ||
        e.type === "service.configuration.changed"
      ) {
        synchronize();
        void client.invalidateQueries({
          queryKey: ["services", ...(e.workspace_id ? [e.workspace_id] : [])],
        });
        void client.invalidateQueries({ queryKey: ["workspaces"] });
        invalidateConfiguration(e.workspace_id);
      }
      if (
        e.type === "environment.updated" ||
        e.type === "service.restart.required" ||
        e.type.startsWith("profile.")
      ) {
        invalidateConfiguration(e.workspace_id);
        synchronize();
        // An applied profile can change the mode of a service.
        if (e.type.startsWith("profile.appli"))
          void client.invalidateQueries({
            queryKey: ["services", e.workspace_id],
          });
      }
      if (e.type === "monitoring.workspace.updated") {
        const next = e.data as WorkspaceUsage;
        client.setQueryData<WorkspaceUsage>(
          ["metrics", "workspace", next.workspace_id],
          (old) => old && { ...old, ...next },
        );
        client.setQueryData<Overview>(
          ["metrics", "all"],
          (old) =>
            old && {
              ...old,
              workspaces: old.workspaces.map((w) =>
                w.workspace_id === next.workspace_id ? next : w,
              ),
            },
        );
      }
      if (e.type === "monitoring.host.updated")
        client.setQueryData<Overview>(
          ["metrics", "all"],
          (old) => old && { ...old, host: e.data as Host },
        );
      if (e.type.startsWith("monitoring.threshold."))
        void client.invalidateQueries({ queryKey: ["metrics"] });
      if (e.type === "ports.changed" || e.type.startsWith("port.conflict."))
        void client.invalidateQueries({ queryKey: ["ports"] });
      if (e.type.startsWith("git."))
        for (const key of ["git", "git-item"])
          void client.invalidateQueries({ queryKey: [key] });
      if (e.type === "health.changed")
        void client.invalidateQueries({ queryKey: ["remote", e.workspace_id] });
      if (e.type.startsWith("remote.")) {
        invalidateConfiguration(e.workspace_id);
        synchronize();
      }
      if (e.type.startsWith("docker.")) {
        // Ports and names resolve on the server, so reread both views.
        synchronize();
        void client.invalidateQueries({ queryKey: ["docker"] });
        if (e.type.startsWith("docker.container."))
          void client.invalidateQueries({
            queryKey: ["services", e.workspace_id],
          });
      }
      events.forEach((fn) => fn(e));
    }
    function connect() {
      if (closed) return;
      update(attempt ? "Reconnecting" : "Connecting");
      const socket = new WebSocket("/api/v1/events", [
        "stackpilot.v1",
        "bearer." + token,
      ]);
      ws = socket;
      function arm() {
        clearTimeout(watch);
        watch = window.setTimeout(() => socket.close(), 40000);
      }
      arm();
      socket.onopen = () => {
        choose(active);
        stable = window.setTimeout(() => {
          attempt = 0;
        }, 10000);
      };
      socket.onmessage = ({ data }) => {
        arm();
        const frame = JSON.parse(data);
        if (Array.isArray(frame)) frame.forEach(receive);
        else receive(frame);
      };
      socket.onclose = () => {
        clearTimeout(stable);
        clearTimeout(watch);
        if (closed) return;
        accepted = false;
        update(navigator.onLine ? "Reconnecting" : "Disconnected");
        const delay = Math.min(16000, 1000 * 2 ** Math.min(4, attempt++));
        retry = window.setTimeout(connect, delay * (0.8 + Math.random() * 0.4));
      };
    }
    function disconnect() {
      ws?.close();
    }
    window.addEventListener("offline", disconnect);
    retry = window.setTimeout(connect, 0);
    return () => {
      window.removeEventListener("offline", disconnect);
      closed = true;
      selectScope = undefined;
      for (const id of [retry, stable, watch, refresh]) clearTimeout(id);
      if (ws) {
        ws.onmessage = null;
        ws.onopen = null;
        ws.close();
      }
      update("Disconnected");
    };
  }, [client]);
  useEffect(() => {
    selectScope?.(scope);
  }, [scope]);
}
