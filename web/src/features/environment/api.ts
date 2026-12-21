import {
  useMutation,
  useQuery,
  useQueryClient,
  keepPreviousData,
} from "@tanstack/react-query";
import { request } from "../../services/api";
import { useConnection } from "../realtime/client";

export type Kind = "plain" | "interpolated" | "secret";
export type Variable = {
  id?: string;
  key: string;
  type: Kind;
  value: string | null;
  secret_id?: string;
  description: string;
  required: boolean;
  enabled: boolean;
  not_sensitive?: boolean;
};
export type Storage = "keyring" | "session" | "environment";
export type Secret = {
  id: string;
  name: string;
  description: string;
  storage: Storage;
  variable: string;
  status: "stored" | "available" | "missing" | "unavailable";
  used_by: string[];
};
export type Problem = {
  code: string;
  key?: string;
  message: string;
  action?: string;
  blocking: boolean;
};
export type Entry = {
  key: string;
  value: string | null;
  source: string;
  detail?: string;
  type: Kind;
  sensitive: boolean;
  required: boolean;
  status: "ok" | "empty" | "missing" | "unresolved";
  overridden_sources: string[];
  history: {
    source: string;
    detail?: string;
    type: Kind;
    value: string | null;
    masked: boolean;
  }[];
};
export type Resolution = {
  variables: Entry[];
  problems: Problem[];
  files: {
    path: string;
    required: boolean;
    state: string;
    variables: number;
  }[];
  inherited_system_count: number;
};
export type Difference = {
  key: string;
  current: string | null;
  target: string | null;
  sensitive: boolean;
  changed: boolean;
  source: string;
};
export type Scope = {
  inheritance: "developer" | "minimal";
  variables: Variable[];
  secrets: Secret[];
  runtime: Entry[];
  revision: string;
};
export type ServiceOverview = {
  service_id: string;
  name: string;
  execution_mode: string;
  eligible: boolean;
  changed_keys: string[];
  restart_required: boolean;
  environment?: Resolution;
  definitions: Variable[];
  revision: string;
};
export type Effective = Resolution & {
  execution_mode: string;
  eligible: boolean;
  note?: string;
  valid: boolean;
  error?: string;
};
export type Source = { content: string } | { service_id: string; path: string };
export type Parsed = {
  variables: {
    key: string;
    value: string | null;
    line: number;
    sensitive: boolean;
    type: Kind;
  }[];
  diagnostics: { line: number; message: string }[];
};

export const sources: Record<string, string> = {
  system: "System",
  workspace: "Workspace",
  environment_file: "Environment file",
  service: "Service",
  profile: "Profile",
  profile_service: "Profile override",
  runtime: "Runtime override",
};
export const storages: Record<Storage, string> = {
  keyring: "System keyring",
  session: "This session only",
  environment: "Host variable",
};
export const blank: Variable = {
  key: "",
  type: "plain",
  value: "",
  description: "",
  required: false,
  enabled: true,
};
// The server decides what a value means. This only picks the stored type.
export const classify = (value: string): Kind =>
  value.includes("${") ? "interpolated" : "plain";
export const replace = (list: Variable[], next: Variable, previous?: string) =>
  previous !== undefined && list.some((v) => v.key === previous)
    ? list.map((v) => (v.key === previous ? next : v))
    : [...list, next];

const workspace = (id: string) => "workspaces/" + encodeURIComponent(id);
const service = (id: string) =>
  "services/" + encodeURIComponent(id) + "/environment";
export const environment = {
  save: (id: string, variables: Variable[], revision?: string) =>
    request<Scope>(workspace(id) + "/environment", "PUT", {
      variables,
      revision,
    }),
  inherit: (id: string, inheritance: string) =>
    request<Scope>(workspace(id) + "/environment", "PUT", { inheritance }),
  saveService: (id: string, variables: Variable[], revision?: string) =>
    request<Scope>(service(id), "PUT", { variables, revision }),
  runtime: (id: string, variables: Record<string, string | null>) =>
    request<Scope>(service(id) + "/runtime", "PUT", { variables }),
  parse: (id: string, source: Source) =>
    request<Parsed>(workspace(id) + "/environment/parse", "POST", source),
  import: (id: string, body: object) =>
    request<void>(workspace(id) + "/environment/import", "POST", body),
  createSecret: (id: string, body: object) =>
    request<Secret>(workspace(id) + "/secrets", "POST", body),
  updateSecret: (id: string, body: object) =>
    request<Secret>("secrets/" + id, "PATCH", body),
  removeSecret: (id: string) => request<void>("secrets/" + id, "DELETE"),
  verify: (id: string) =>
    request<{ available: boolean; message: string }>(
      "secrets/" + id + "/verify",
      "POST",
    ),
};

function useRead<T>(key: string[], path: string, enabled = true) {
  const connected = useConnection() === "Connected";
  return useQuery({
    queryKey: ["environment", ...key],
    queryFn: ({ signal }) => request<T>(path, "GET", undefined, signal),
    enabled,
    // Events invalidate these reads. Poll slowly only without a connection.
    refetchInterval: connected ? false : 10000,
    retry: false,
    staleTime: 0,
    placeholderData: keepPreviousData,
  });
}
export const useEnvironment = (id: string) =>
  useRead<Scope>([id, "scope"], workspace(id) + "/environment");
export const useOverview = (id: string, profile: string) =>
  useRead<ServiceOverview[]>(
    [id, "overview", profile],
    workspace(id) +
      "/environment/overview" +
      (profile ? "?" + new URLSearchParams({ profile }) : ""),
  );
export const useServiceScope = (id: string, item: string) =>
  useRead<Scope>([id, "service", item], service(item));
export const useEffective = (id: string, item: string) =>
  useRead<Effective>([id, "effective", item], service(item) + "/effective");
export const useStorage = () =>
  useQuery({
    queryKey: ["secret-storage"],
    queryFn: () => request<{ persistent: boolean }>("secret-storage"),
    staleTime: 30000,
    retry: false,
  });

// Saving never restarts a process, so runtime reads only refresh the
// Restart Required markers.
export function useRefresh(id: string) {
  const client = useQueryClient();
  return () =>
    Promise.all(
      ["environment", "profiles", "runtime"].map((key) =>
        client.invalidateQueries({ queryKey: [key, id] }),
      ),
    );
}
export function useChange<T>(
  id: string,
  change: (input: T) => Promise<unknown>,
) {
  const refresh = useRefresh(id);
  return useMutation({ mutationFn: change, onSettled: () => void refresh() });
}
