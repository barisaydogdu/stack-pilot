import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Eye, RefreshCw, Settings2 } from "lucide-react";
import { useState } from "react";
import { Button } from "../../components/ui/button";
import {
  docker,
  filters,
  healthLabels,
  matches,
  portLabel,
  type Discovered,
  type Permissions,
} from "./docker";
import { Options } from "./common";

export function useContainers() {
  return useQuery({
    queryKey: ["docker", "containers"],
    queryFn: ({ signal }) => docker.list(signal),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}

export function ContainerTable({
  selected,
  toggle,
  disabled,
  note,
  single = false,
}: {
  selected: string[];
  toggle: (c: Discovered) => void;
  disabled?: (c: Discovered) => string | undefined;
  note?: (c: Discovered) => string;
  single?: boolean;
}) {
  const client = useQueryClient();
  const query = useContainers();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("");
  const items = query.data ?? [];
  const rows = items.filter((c) => matches(c, search, filter));
  async function refresh() {
    await query.refetch();
    void client.invalidateQueries({ queryKey: ["docker", "status"] });
  }
  if (query.isError)
    return (
      <div className="detection" role="alert">
        <strong>Docker containers are unavailable</strong>
        <p>{query.error.message}</p>
        <p>
          Local projects and external services keep working. StackPilot never
          changes Docker permissions or starts Docker for you.
        </p>
        <Button
          variant="outline"
          size="sm"
          className="justify-self-start"
          disabled={query.isFetching}
          onClick={refresh}
        >
          <RefreshCw /> Retry Connection
        </Button>
      </div>
    );
  return (
    <>
      <div className="sp-row">
        <input
          type="search"
          aria-label="Search containers"
          placeholder="Name, image, ID or Compose project"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <select
          className="container-filter"
          aria-label="Filter containers"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        >
          <Options values={filters} />
        </select>
        <Button
          variant="outline"
          size="icon"
          title="Refresh containers"
          aria-label="Refresh containers"
          disabled={query.isFetching}
          onClick={refresh}
        >
          <RefreshCw />
        </Button>
      </div>
      <div className="container-table">
        <table aria-label="Docker containers">
          <thead>
            <tr>
              <th>
                <span className="sr-only">Select</span>
              </th>
              <th>Container</th>
              <th>Image</th>
              <th>State</th>
              <th>Published ports</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((c) => {
              const reason = disabled?.(c);
              const published = c.ports.filter((p) => p.host_port || p.dynamic);
              const hint = reason ?? note?.(c);
              return (
                <tr
                  key={c.id}
                  aria-disabled={!!reason}
                  onClick={(e) => {
                    if (
                      !reason &&
                      (e.target as HTMLElement).tagName !== "INPUT"
                    )
                      toggle(c);
                  }}
                >
                  <td>
                    <input
                      type={single ? "radio" : "checkbox"}
                      name={single ? "container" : undefined}
                      aria-label={"Select container " + c.name}
                      disabled={!!reason}
                      checked={selected.includes(c.id)}
                      onChange={() => toggle(c)}
                    />
                  </td>
                  <td>
                    <strong className="truncate block" title={c.name}>
                      {c.name}
                    </strong>
                    <small>
                      <code>{c.short_id}</code>
                      {c.compose_project && " · " + c.compose_project}
                    </small>
                    {hint && <small className="block hint">{hint}</small>}
                  </td>
                  <td>
                    <code className="truncate block" title={c.image}>
                      {c.image}
                    </code>
                  </td>
                  <td>
                    <span className={"runtime " + c.state}>{c.status}</span>
                    {c.state === "running" && c.health !== "not_configured" && (
                      <small className="block">
                        Health {healthLabels[c.health].toLowerCase()}
                      </small>
                    )}
                  </td>
                  <td>
                    {published.slice(0, 2).map((p, i) => (
                      <code className="block" key={i}>
                        {portLabel(p)}
                      </code>
                    ))}
                    {published.length > 2 && (
                      <small>+{published.length - 2} more</small>
                    )}
                    {!published.length && <small>None</small>}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
        {query.isPending ? (
          <p role="status">Reading containers…</p>
        ) : (
          !rows.length && (
            <p>
              {items.length
                ? "No matching containers"
                : "This Docker Engine has no containers. Create one with Docker, then refresh."}
            </p>
          )
        )}
      </div>
    </>
  );
}

export const initialPermissions: Permissions = {
  management_mode: "monitor",
  auto_start: false,
  auto_stop: false,
  stop_timeout_seconds: 0,
  collect_logs: true,
  native_health: false,
};
export function PermissionFields({
  value: v,
  set,
}: {
  value: Permissions;
  set: (change: Partial<Permissions>) => void;
}) {
  const managed = v.management_mode === "managed";
  return (
    <>
      <div className="mode-cards" role="group" aria-label="Management mode">
        <button
          type="button"
          aria-pressed={!managed}
          onClick={() =>
            set({
              management_mode: "monitor",
              auto_start: false,
              auto_stop: false,
            })
          }
        >
          <Eye />
          <span>
            <strong>Monitor Only</strong>
            <small>
              Observe this container without controlling its lifecycle.
            </small>
          </span>
        </button>
        <button
          type="button"
          aria-pressed={managed}
          onClick={() => set({ management_mode: "managed" })}
        >
          <Settings2 />
          <span>
            <strong>Managed</strong>
            <small>
              Allow StackPilot to start, stop and restart this container.
            </small>
          </span>
        </button>
      </div>
      {managed && (
        <div className="permissions">
          <label className="sp-check">
            <input
              type="checkbox"
              checked={v.auto_start}
              onChange={(e) => set({ auto_start: e.target.checked })}
            />
            Automatic startup
          </label>
          <small>Start this container when a dependent service needs it.</small>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={v.auto_stop}
              onChange={(e) => set({ auto_stop: e.target.checked })}
            />
            Automatic shutdown
          </label>
          <small>
            Stop this container when it is no longer required, only if
            StackPilot started it and ownership remains verified.
          </small>
          <label>
            Stop timeout (seconds)
            <input
              type="number"
              min="0"
              max="120"
              value={v.stop_timeout_seconds}
              onChange={(e) =>
                set({ stop_timeout_seconds: Number(e.target.value) })
              }
            />
          </label>
          <small>0 uses the container's own stop timeout.</small>
        </div>
      )}
      <label className="sp-check">
        <input
          type="checkbox"
          checked={v.collect_logs}
          onChange={(e) => set({ collect_logs: e.target.checked })}
        />
        Collect logs
      </label>
    </>
  );
}
