import { useEffect, useRef, useState } from "react";
import { ApiError, request } from "../../services/api";
import { connected, listen, type Envelope } from "../realtime/client";

export const ids = ["request_id", "trace_id", "correlation_id"] as const;
export type Field = (typeof ids)[number];
export type RecordData = {
  service_name: string;
  level: string;
  stream: string;
  message: string;
  original?: string;
  structured?: boolean;
  truncated?: boolean;
  source_timestamp?: string;
  dropped?: number;
} & Partial<Record<Field, string>>;
export type Entry = Envelope<RecordData> & { matches?: [number, number][] };
export type Filters = Partial<
  Record<
    | Field
    | "search"
    | "execution_id"
    | "stream"
    | "level"
    | "from"
    | "to"
    | "regex"
    | "case_sensitive",
    string
  >
>;
type History = {
  entries: Entry[];
  through: number;
  instance_id: string;
  next_cursor: number;
  has_more: boolean;
  history_truncated: boolean;
  executions?: string[];
};
export function pathFor(
  workspace: string,
  services: string[],
  filters: Filters,
) {
  const v = new URLSearchParams();
  services.forEach((id) => v.append("service_id", id));
  for (const [key, value] of Object.entries(filters)) {
    if (value)
      v.set(
        key,
        key === "from" || key === "to" ? new Date(value).toISOString() : value,
      );
  }
  return (workspace ? "workspaces/" + workspace + "/" : "") + "logs?" + v;
}

export function bounded(rows: Entry[], older = false) {
  let bytes = 0,
    count = 0;
  for (let i = 0; i < Math.min(rows.length, 3000); i++) {
    const r = rows[older ? i : rows.length - 1 - i].data;
    bytes +=
      1024 +
      2 *
        (r.message.length +
          (r.original?.length ?? 0) +
          (r.request_id?.length ?? 0) +
          (r.trace_id?.length ?? 0) +
          (r.correlation_id?.length ?? 0));
    if (bytes > 12 * 1024 * 1024) break;
    count++;
  }
  return older ? rows.slice(0, count) : rows.slice(rows.length - count);
}

const empty = {
  rows: [] as Entry[],
  executions: [] as string[],
  more: false,
  gap: false,
  lost: 0,
  incoming: 0,
  error: "",
  loading: true,
  paused: false,
};
type View = typeof empty;
// The snapshot cursor covers all publications, including nonmatching logs.
// A bounded pending list bridges the HTTP request. Overflow replays from
// the last committed cursor. Regex searches always run on the backend.
export function useFeed(path: string) {
  const [view, set] = useState<View>(empty);
  const actions = useRef({
    pause: () => {},
    clear: () => {},
    older: () => {},
    retry: () => {},
  });
  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams(path.split("?")[1]);
    const services = params.getAll("service_id");
    let v = { ...empty },
      instance = "",
      cursor = 0,
      minimum = 0;
    let lastSeen = 0;
    let busy = false,
      dirty = true,
      replay = true,
      initial = true,
      older = false;
    let pending: Entry[] = [],
      bytes = 0;
    const workspace = path.startsWith("workspaces/") ? path.split("/")[1] : "";
    const publish = () => {
      set({ ...v });
      dirty = false;
    };
    const reset = () => {
      v = { ...empty };
      pending = [];
      bytes = 0;
      lastSeen = cursor = minimum = 0;
      instance = "";
      initial = replay = dirty = true;
      older = false;
    };
    const off = listen((e) => {
      if (
        e.type === "subscribed" ||
        e.type === "resync.required" ||
        e.type === "service.configuration.changed"
      ) {
        replay = true;
        if (e.type === "service.configuration.changed") initial = true;
      }
      if (e.type === "logs.dropped") {
        if ((e.data as { reason: string }).reason === "ingestion") v.gap = true;
        v.lost += (e.data as { count: number }).count;
        dirty = replay = true;
      }
      if (
        e.type !== "service.log" ||
        (workspace && e.workspace_id !== workspace) ||
        (services.length && !services.includes(e.service_id))
      )
        return;
      const row = e as Entry;
      if (e.instance_id === instance) lastSeen = Math.max(lastSeen, e.sequence);
      if (v.paused) {
        v.incoming++;
        dirty = true;
        return;
      }
      if (params.has("search") || params.has("from") || params.has("to")) {
        replay = true;
        return;
      }
      bytes +=
        1024 + 2 * (row.data.message.length + (row.data.original?.length ?? 0));
      if (bytes > 4 * 1024 * 1024 || pending.length >= 1500) {
        replay = true;
        return;
      }
      pending.push(row);
    });
    function merge() {
      if (!pending.length) return;
      const fresh: Entry[] = [];
      for (const e of pending) {
        if (e.instance_id !== instance || e.sequence <= cursor) continue;
        cursor = e.sequence;
        if (services.length === 1 && v.executions[0] !== e.execution_id) {
          dirty = true;
          v.executions = [
            e.execution_id,
            ...v.executions.filter((x) => x !== e.execution_id),
          ].slice(0, 5000);
        }
        if (
          params.has("execution_id") &&
          params.get("execution_id") !== e.execution_id
        )
          continue;
        if (
          [...ids, "level", "stream"].some(
            (k) =>
              params.has(k) && params.get(k) !== e.data[k as keyof RecordData],
          )
        )
          continue;
        fresh.push(e);
      }
      pending = [];
      bytes = 0;
      if (fresh.length) {
        const rows = v.rows.concat(fresh);
        v.rows = bounded(rows);
        v.more ||= rows.length > v.rows.length;
        dirty = true;
      }
    }
    async function tick() {
      if (busy) return;
      if (v.paused && !older) {
        if (dirty) publish();
        return;
      }
      if (!replay && !older) {
        if (v.error) return;
        merge();
        if (dirty) publish();
        return;
      }
      busy = true;
      replay = false;
      const back = older,
        start = initial;
      older = false;
      initial = false;
      const from = back ? v.rows[0]?.sequence : cursor;
      const suffix = start
        ? ""
        : (back ? "&before=" : "&after=") + from + "&instance_id=" + instance;
      try {
        const page = await request<History>(
          path + "&limit=600" + suffix,
          "GET",
          undefined,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        if (v.paused && !back) {
          initial = start;
          replay = true;
          return;
        }
        if (instance && page.instance_id !== instance) {
          reset();
          v.gap = true;
        }
        instance = page.instance_id;
        v.error = "";
        v.loading = false;
        v.gap ||= page.history_truncated;
        v.executions = page.executions ?? [];
        const incoming = page.entries.filter((e) => e.sequence > minimum);
        if (back) {
          v.rows = bounded([...incoming, ...v.rows], true);
          v.more = page.has_more && v.rows[0]?.sequence > minimum;
          // Older browsing freezes the window. Resume from its newest row.
          cursor = v.rows.at(-1)?.sequence ?? cursor;
        } else {
          const rows = start ? incoming : v.rows.concat(incoming);
          v.rows = bounded(rows);
          v.more =
            (start ? page.has_more : v.more) || v.rows.length < rows.length;
          cursor = Math.max(
            minimum,
            !start && page.has_more ? page.next_cursor : page.through,
          );
          if (!start && page.has_more) replay = true;
          else if (!replay) merge();
        }
        publish();
      } catch (err) {
        if (controller.signal.aborted) return;
        if (err instanceof ApiError && err.status === 409) {
          reset();
          v.gap = true;
        } else {
          v.error = err instanceof Error ? err.message : "History unavailable";
          v.loading = false;
          initial = start;
        }
        publish();
      } finally {
        busy = false;
      }
    }
    actions.current = {
      pause() {
        v.paused = !v.paused;
        v.incoming = 0;
        pending = [];
        bytes = 0;
        replay = true;
        publish();
      },
      clear() {
        minimum = Math.max(cursor, lastSeen, pending.at(-1)?.sequence ?? 0);
        cursor = minimum;
        v.rows = [];
        pending = [];
        bytes = 0;
        v.more = false;
        v.gap = false;
        v.lost = 0;
        v.incoming = 0;
        publish();
      },
      older() {
        if (!busy && v.more) {
          v.paused = true;
          older = true;
          void tick();
        }
      },
      retry() {
        replay = true;
        void tick();
      },
    };
    publish();
    void tick();
    const timer = setInterval(tick, params.has("search") ? 300 : 120);
    const fallback = setInterval(() => {
      if (!connected() || (v.error && !v.error.includes("regular expression")))
        replay = true;
    }, 4000);
    return () => {
      controller.abort();
      off();
      clearInterval(timer);
      clearInterval(fallback);
    };
  }, [path]);
  return { view, actions };
}

export async function download(path: string, format: string) {
  const response = await fetch("/api/v1/" + path + "&format=" + format, {
    headers: {
      Authorization: "Bearer " + sessionStorage.getItem("stackpilot-token"),
    },
    redirect: "error",
  });
  if (!response.ok)
    throw Error("Could not export retained logs. Check the filters.");
  const url = URL.createObjectURL(await response.blob());
  const link = document.createElement("a");
  link.href = url;
  link.download =
    response.headers.get("Content-Disposition")?.split('"')[1] ??
    "stackpilot.log";
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 30000);
}
