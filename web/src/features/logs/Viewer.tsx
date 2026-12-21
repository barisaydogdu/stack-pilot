import { useState, useEffect, useMemo, type ReactNode } from "react";
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  Check,
  ChevronDown,
  ChevronUp,
  Pause,
  Play,
  Search,
  SlidersHorizontal,
  Download,
  Trash2,
  WrapText,
  ArrowDownToLine,
  X,
  Settings2,
} from "lucide-react";
import { useActions } from "../workspaces/actions";
import { Modal } from "../services/common";
import { useConnection } from "../realtime/client";
import {
  download,
  ids,
  pathFor,
  useFeed,
  type Entry,
  type Filters,
  type Field,
} from "./feed";
import { Rows, type Context, type Display } from "./Rows";
import type { Service } from "../services/model";

export type Selection = {
  services: string[];
  correlation?: Partial<Record<Field, string>>;
};
export type Props = {
  workspace: string;
  items: Service[];
  global: boolean;
  names: Map<string, string>;
  selection: Selection;
  select: (value: Selection, workspace?: string) => void;
};

export function Popup({
  title,
  label,
  children,
}: {
  title: string;
  label: ReactNode;
  children: ReactNode;
}) {
  return (
    <Menu.Root>
      <Menu.Trigger title={title} aria-label={title}>
        {label}
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className="menu log-menu" align="start" sideOffset={5}>
          {children}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

export function Viewer({
  workspace,
  items,
  global,
  names,
  selection,
  select,
}: Props) {
  const connection = useConnection();
  const { notify } = useActions();
  const [search, setSearch] = useState("");
  const [filters, filter] = useState<Filters>({});
  const [advanced, open] = useState(false);
  const [display, show] = useState<Display>({
    wrap: false,
    service: true,
    stream: true,
    timestamp: true,
  });
  const [follow, track] = useState(true);
  const [target, focus] = useState<Entry>();
  const selected = selection.services;
  const correlation = selection.correlation ?? {};
  const scopeKey = selected.join(",");
  useEffect(() => {
    change({ execution_id: "" });
    track(true);
    focus(undefined);
  }, [scopeKey, workspace]);
  function change(patch: Filters) {
    filter((old) => ({ ...old, ...patch }));
  }
  useEffect(() => {
    const timer = setTimeout(() => filter((old) => ({ ...old, search })), 250);
    return () => clearTimeout(timer);
  }, [search]);
  const path = pathFor(workspace, selected, { ...filters, ...correlation });
  const { view: v, actions } = useFeed(path);
  const context = useMemo<Context>(
    () => ({
      names,
      global,
      services: new Map(items.map((i) => [i.id, i.name])),
      correlate(key, value, id) {
        setSearch("");
        filter({});
        select({ services: [], correlation: { [key]: value } }, id);
      },
    }),
    [names, global, items, select],
  );
  const label =
    selected.length === 0
      ? "All Services"
      : selected.length === 1
        ? (context.services.get(selected[0]) ?? "Unknown service")
        : selected.length + " services";
  function jump(direction: number) {
    const i = target ? v.rows.indexOf(target) : -1;
    track(false);
    focus(
      v.rows[
        i < 0
          ? direction > 0
            ? 0
            : v.rows.length - 1
          : (i + direction + v.rows.length) % v.rows.length
      ],
    );
  }
  function toggle(k: keyof Display) {
    show({ ...display, [k]: !display[k] });
  }
  function setFollow(on: boolean) {
    track(on);
    if (on) focus(undefined);
  }
  function choose(services: string[]) {
    change({ execution_id: "" });
    select({ ...selection, services });
  }
  const advancedCount = [
    filters.from,
    filters.to,
    filters.execution_id,
    ...Object.values(correlation),
  ].filter(Boolean).length;
  return (
    <div className="log-view" aria-label="Log viewer">
      <div className="log-tools">
        <Popup
          title="Select log services"
          label={
            <>
              <span className="truncate">{label}</span>
              <ChevronDown size={13} />
            </>
          }
        >
          <Menu.Item onSelect={() => choose([])}>
            All Services {!selected.length && <Check />}
          </Menu.Item>
          {items.map((i) => (
            <Menu.Item
              key={i.id}
              onSelect={(e) => {
                e.preventDefault();
                choose(
                  selected.includes(i.id)
                    ? selected.filter((id) => id !== i.id)
                    : [...selected, i.id],
                );
              }}
            >
              {global && names.get(i.workspace_id) + " / "}
              {i.name}
              {selected.includes(i.id) && <Check />}
            </Menu.Item>
          ))}
        </Popup>
        <div className="log-search">
          <Search size={14} />
          <input
            aria-label="Search retained logs"
            placeholder="Search retained logs"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && v.rows.length) jump(e.shiftKey ? -1 : 1);
            }}
          />
          {search && (
            <button title="Clear search" onClick={() => setSearch("")}>
              <X size={13} />
            </button>
          )}
          <button
            title="Case sensitive"
            aria-pressed={!!filters.case_sensitive}
            onClick={() =>
              change({ case_sensitive: filters.case_sensitive ? "" : "true" })
            }
          >
            Aa
          </button>
          <button
            title="Regex search"
            aria-pressed={!!filters.regex}
            onClick={() => change({ regex: filters.regex ? "" : "true" })}
          >
            .*
          </button>
          {search && v.rows.length > 0 && (
            <>
              <button title="Previous match" onClick={() => jump(-1)}>
                <ChevronUp />
              </button>
              <button title="Next match" onClick={() => jump(1)}>
                <ChevronDown />
              </button>
            </>
          )}
        </div>
        <select
          aria-label="Log level"
          value={filters.level ?? ""}
          onChange={(e) => change({ level: e.target.value })}
        >
          <option value="">All levels</option>
          {["trace", "debug", "info", "warn", "error", "fatal", "unknown"].map(
            (l) => (
              <option key={l} value={l}>
                {l.toUpperCase()}
              </option>
            ),
          )}
        </select>
        <select
          aria-label="Log stream"
          value={filters.stream ?? ""}
          onChange={(e) => change({ stream: e.target.value })}
        >
          <option value="">All streams</option>
          {["stdout", "stderr", "combined", "system"].map((l) => (
            <option key={l}>{l}</option>
          ))}
        </select>
        <button
          title="More filters"
          aria-pressed={advancedCount > 0}
          onClick={() => open(true)}
        >
          <SlidersHorizontal />
          {advancedCount || null}
        </button>
        <button
          title={v.paused ? "Resume" : "Pause"}
          aria-pressed={v.paused}
          onClick={() => {
            actions.current.pause();
            if (v.paused) setFollow(true);
          }}
        >
          {v.paused ? <Play /> : <Pause />}
        </button>
        <button
          title="Auto-scroll"
          aria-pressed={follow}
          onClick={() => setFollow(!follow)}
        >
          <ArrowDownToLine />
        </button>
        <button
          title="Wrap lines"
          aria-pressed={display.wrap}
          onClick={() => toggle("wrap")}
        >
          <WrapText />
        </button>
        <Popup title="Display options" label={<Settings2 />}>
          {(["timestamp", "service", "stream"] as const).map((k) => (
            <Menu.Item
              key={k}
              onSelect={(e) => {
                e.preventDefault();
                toggle(k);
              }}
            >
              Show {k}
              {display[k] && <Check />}
            </Menu.Item>
          ))}
        </Popup>
        <button title="Clear View" onClick={() => actions.current.clear()}>
          <Trash2 />
        </button>
        <Popup title="Export Logs" label={<Download />}>
          <Menu.Label>Retained logs · current filters</Menu.Label>
          {Object.entries({
            text: "Plain text",
            json: "JSON",
            jsonl: "JSON Lines",
          }).map(([key, name]) => (
            <Menu.Item
              key={key}
              onSelect={() =>
                download(path, key).catch((e) => notify(e.message))
              }
            >
              {name}
            </Menu.Item>
          ))}
        </Popup>
      </div>
      {ids.some((k) => correlation[k]) && (
        <div className="log-chips">
          {ids.map(
            (k) =>
              correlation[k] && (
                <button
                  key={k}
                  onClick={() =>
                    select({
                      ...selection,
                      correlation: { ...correlation, [k]: "" },
                    })
                  }
                >
                  {k} = {correlation[k]} <X size={12} />
                </button>
              ),
          )}
        </div>
      )}
      {v.error ? (
        <div className="log-empty red" role="alert">
          {v.error}{" "}
          <button onClick={() => actions.current.retry()}>Retry</button>
        </div>
      ) : v.rows.length ? (
        <Rows
          rows={v.rows}
          context={context}
          display={display}
          follow={follow}
          setFollow={setFollow}
          target={target}
        />
      ) : (
        <div className="log-empty">
          {v.loading
            ? "Loading history…"
            : search || filters.level || filters.stream || advancedCount
              ? "No retained logs match these filters."
              : "Waiting for service output"}
        </div>
      )}
      <div className="log-foot">
        <span className={connection === "Connected" ? "live" : ""}>
          {connection}
        </span>
        {v.paused && <strong>Paused · {v.incoming} incoming</strong>}
        <span>
          {v.rows.length} {filters.search ? "matches" : "entries"} loaded
        </span>
        {v.more && (
          <button
            onClick={() => {
              setFollow(false);
              actions.current.older();
            }}
          >
            Load older
          </button>
        )}
        {v.gap && <strong>History gap · earlier output unavailable</strong>}
        {v.lost > 0 && <strong>{v.lost} dropped</strong>}
        <span className="ml-auto">UTC · In memory</span>
      </div>
      {advanced && (
        <Modal title="Log filters" close={() => open(false)} kind="log-filters">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const values = Object.fromEntries(
                new FormData(e.currentTarget),
              ) as Filters;
              const { from, to, execution_id } = values;
              change({ from, to, execution_id });
              select({
                ...selection,
                correlation: Object.fromEntries(ids.map((k) => [k, values[k]])),
              });
              open(false);
            }}
          >
            <div className="sp-body">
              {selected.length === 1 && (
                <label>
                  Execution
                  <select
                    name="execution_id"
                    aria-label="Execution"
                    defaultValue={filters.execution_id ?? ""}
                  >
                    <option value="">All retained executions</option>
                    {v.executions.map((id, i) => (
                      <option key={id} value={id}>
                        {i === 0
                          ? "Current / latest"
                          : i === 1
                            ? "Previous"
                            : "Earlier"}{" "}
                        · {id}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {(["from", "to"] as const).map((k) => (
                <label key={k}>
                  {k === "from" ? "From" : "To"} · local time
                  <input
                    type="datetime-local"
                    name={k}
                    defaultValue={filters[k]}
                  />
                </label>
              ))}
              {ids.map((k, i) => (
                <label key={k}>
                  {["Request ID", "Trace ID", "Correlation ID"][i]}
                  <input
                    name={k}
                    maxLength={512}
                    defaultValue={correlation[k]}
                  />
                </label>
              ))}
            </div>
            <footer>
              <button
                type="button"
                onClick={() => {
                  filter({});
                  setSearch("");
                  select({ services: selected });
                  open(false);
                }}
              >
                Reset filters
              </button>
              <button className="primary" type="submit">
                Apply filters
              </button>
            </footer>
          </form>
        </Modal>
      )}
    </div>
  );
}
