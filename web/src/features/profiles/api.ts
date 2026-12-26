import type { Conflict } from "../ports/api";
import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { request } from "../../services/api";
import type {
  Difference,
  Problem,
  Resolution,
  Variable,
} from "../environment/api";
import type { Edge, Item } from "../orchestration/useFlow";
import { useConnection } from "../realtime/client";
import type { Service } from "../services/model";

export type Participation = "inherit" | "root" | "available" | "excluded";
export type Override = {
  service_id: string;
  participation: Participation;
  execution_mode: string;
  startup_condition: string;
  endpoints: { endpoint_id: string; host: string; port: number }[];
  variables: Variable[];
};
export type Profile = {
  id: string;
  name: string;
  description: string;
  icon: string;
  color: string;
  is_default: boolean;
  remote_environment_id: string;
  services: Override[];
  variables: Variable[];
};
export type Summary = Profile & {
  root_count: number;
  dependency_count: number;
  override_count: number;
  problems: string[];
};
export type ProfileList = {
  selected_profile_id: string;
  applied_profile_id: string;
  applied_state: "" | "applying" | "applied" | "partial";
  profiles: Summary[];
};
export type Group =
  "stop" | "start" | "restart" | "keep" | "external" | "remote" | "conflicts";
export type Preview = {
  revision: string;
  warnings: string[] | null;
  steps: {
    service_id: string;
    name: string;
    execution_mode: string;
    review?: Service;
    configuration?: Problem[];
    port_conflicts?: Conflict[];
  }[];
  skipped?: Item[] | null;
  transition: Record<Group, Item[]> & {
    from_name: string;
    to_name: string;
    from_remote_environment?: string;
    to_remote_environment?: string;
  };
  services: {
    service_id: string;
    name: string;
    base_mode: string;
    execution_mode: string;
    participation: Participation;
    dependency: boolean;
    problem?: string;
    environment?: Resolution;
    changes: Difference[];
  }[];
};
export type Action = "apply" | "start" | "restart" | "stop";

export const participation: Record<Participation, string> = {
  inherit: "Automatic",
  root: "Root",
  available: "Available",
  excluded: "Excluded",
};
export const inherited = (id: string): Override => ({
  service_id: id,
  participation: "inherit",
  execution_mode: "",
  startup_condition: "",
  endpoints: [],
  variables: [],
});
export const changed = (o: Override) =>
  o.participation !== "inherit" ||
  !!o.execution_mode ||
  !!o.startup_condition ||
  o.endpoints.length + o.variables.length > 0;

const list = (id: string) =>
  "workspaces/" + encodeURIComponent(id) + "/profiles";
const item = (id: string) => "profiles/" + encodeURIComponent(id);
// The base workspace has routes for its transitions but no record.
const target = (workspace: string, id: string) =>
  id ? item(id) : list(workspace) + "/base";
export const profiles = {
  create: (id: string, body: object) =>
    request<Profile>(list(id), "POST", body),
  update: (id: string, body: object) =>
    request<Profile>(item(id), "PATCH", body),
  duplicate: (id: string) => request<Profile>(item(id) + "/duplicate", "POST"),
  remove: (id: string) => request<void>(item(id), "DELETE"),
  select: (workspace: string, id: string) =>
    request<void>(list(workspace) + "/selected", "PUT", { profile_id: id }),
  preview: (workspace: string, id: string, action: Action, manual: boolean) =>
    request<Preview>(target(workspace, id) + "/preview", "POST", {
      action,
      include_manual: manual,
    }),
  run: (
    workspace: string,
    id: string,
    action: Action,
    revision: string,
    manual: boolean,
  ) =>
    request<{ operation_id: string }>(
      target(workspace, id) + "/" + action,
      "POST",
      { revision, include_manual: manual },
    ),
};
export function useProfiles(id: string) {
  const connected = useConnection() === "Connected";
  return useQuery({
    queryKey: ["profiles", id],
    queryFn: ({ signal }) =>
      request<ProfileList>(list(id), "GET", undefined, signal),
    // A short poll covers the time between submission and the final event.
    refetchInterval: (q) =>
      q.state.data?.applied_state === "applying"
        ? 2000
        : connected
          ? false
          : 10000,
    placeholderData: keepPreviousData,
    retry: false,
    staleTime: 0,
  });
}
export function useProfileRefresh(id: string) {
  const client = useQueryClient();
  return () =>
    Promise.all(
      ["profiles", "environment", "runtime", "flow", "remote"].map((key) =>
        client.invalidateQueries({ queryKey: [key, id] }),
      ),
    );
}

// Services that a start would involve. The server repeats this calculation
// for every plan, so this only informs the editor before a save.
export function resolve(
  overrides: Record<string, Override>,
  services: Pick<Service, "id" | "name" | "execution_mode">[],
  edges: Edge[],
) {
  const get = (id: string) => overrides[id] ?? inherited(id);
  const mode = (id: string) =>
    get(id).execution_mode ||
    services.find((s) => s.id === id)?.execution_mode ||
    "";
  const name = (id: string) =>
    services.find((s) => s.id === id)?.name ?? "Removed service";
  const roots = services
    .filter((s) => get(s.id).participation === "root")
    .map((s) => s.id);
  const included = new Set<string>();
  const expanded = new Set<string>();
  const conflicts: string[] = [];
  const queue = [...roots];
  while (queue.length) {
    const id = queue.shift()!;
    if (expanded.has(id)) continue;
    expanded.add(id);
    included.add(id);
    if (mode(id) === "remote") continue;
    for (const e of edges) {
      if (
        e.source_service_id !== id ||
        !e.enabled ||
        e.relationship_type === "informational"
      )
        continue;
      const next = e.target_service_id;
      if (get(next).participation === "excluded") {
        if (e.relationship_type === "required")
          conflicts.push(
            name(id) + " requires " + name(next) + ", which is excluded",
          );
        continue;
      }
      included.add(next);
      const to = mode(next);
      const base = services.find((s) => s.id === next)?.execution_mode;
      // A remote service runs elsewhere together with its own dependencies.
      if (
        !["external", "remote"].includes(to) &&
        (e.auto_start || ["external", "remote"].includes(base ?? ""))
      )
        queue.push(next);
    }
  }
  return {
    roots,
    dependencies: [...included].filter((id) => !roots.includes(id)),
    conflicts,
  };
}
