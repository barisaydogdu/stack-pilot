import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { request } from "../../services/api";
import type { Check, Sample } from "../orchestration/useFlow";
import { useConnection } from "../realtime/client";
import type { Service } from "../services/model";

export type Readiness = Omit<Check, "id" | "endpoint_id"> & {
  endpoint_id?: string;
};
export type RemoteEndpoint = {
  id: string;
  environment_id: string;
  service_id: string;
  endpoint_key: string;
  name: string;
  protocol: string;
  host: string;
  port: number;
  base_path: string;
  tls_enabled: boolean;
  is_primary: boolean;
  enabled: boolean;
  approved: boolean;
  network_access: "public" | "private" | "loopback";
  readiness: Readiness | null;
  auth_type: "" | "bearer" | "header" | "basic" | "password";
  auth_name: string;
  secret_id: string;
};
export type RemoteInput = Omit<RemoteEndpoint, "id" | "service_id">;
export type RemoteEnvironment = {
  id: string;
  workspace_id: string;
  name: string;
  description: string;
  color: string;
  is_default: boolean;
  ca_certificates: string;
  endpoints: RemoteEndpoint[];
};
export type Result = Sample & {
  code?: string;
  availability?: string;
  dns?: string;
  tls?: string;
  http_status?: number;
  advice?: string;
  monitored?: boolean;
};
export type Remote = {
  environments: RemoteEnvironment[];
  availability: Record<string, Result>;
};
export type Resolved = {
  endpoint_id: string;
  endpoint_key: string;
  name: string;
  protocol: string;
  host: string;
  port: number;
  address: string;
  url?: string;
  base_path: string;
  tls_enabled: boolean;
  is_primary: boolean;
  source: string;
  check?: Result;
};
export type Mapping = {
  key: string;
  scope: string;
  reference: string;
  exact: boolean;
  target_service_id: string;
  target_name: string;
  target_endpoint_key: string;
  field: string;
  value: string | null;
  problem?: string;
  effective_source: string;
  overridden: boolean;
};
export type Consumer = {
  service_id: string;
  name: string;
  execution_mode: string;
  keys: string[];
  dependency?: string;
  running: boolean;
  restart_required: boolean;
};
export type Connection = {
  service_id: string;
  service_key: string;
  name: string;
  execution_mode: Service["execution_mode"];
  base_mode: Service["execution_mode"];
  remote_environment?: string;
  endpoints: Resolved[];
  problems: string[];
  mappings: Mapping[];
  consumers: Consumer[];
  degraded_dependencies: string[];
  warnings: string[];
  restart_required: boolean;
};

export const modes: Record<string, string> = {
  local: "Local",
  docker: "Docker",
  external: "External",
  remote: "Remote",
};
export const protocols: Record<string, string> = {
  https: "HTTPS",
  http: "HTTP",
  grpc_tls: "gRPC TLS",
  grpc: "gRPC",
  wss: "Secure WebSocket",
  ws: "WebSocket",
  postgresql: "PostgreSQL",
  redis: "Redis",
  valkey: "Valkey",
  amqps: "AMQPS",
  amqp: "AMQP",
  tcp: "TCP",
};
export const ports: Record<string, number> = {
  https: 443,
  http: 80,
  grpc_tls: 443,
  wss: 443,
  ws: 80,
  postgresql: 5432,
  redis: 6379,
  valkey: 6379,
  amqps: 5671,
  amqp: 5672,
};
export const hasPath = (protocol: string) =>
  ["http", "https", "ws", "wss"].includes(protocol);
export const optionalTLS = (protocol: string) =>
  ["tcp", "postgresql", "redis", "valkey"].includes(protocol);
export const networks = {
  public: "Public addresses only",
  private: "Private network or VPN",
  loopback: "This computer",
};
export const states: Record<string, string> = {
  unknown: "Unknown",
  checking: "Checking",
  available: "Available",
  unavailable: "Unavailable",
  degraded: "Degraded",
  authentication_required: "Authentication required",
  tls_error: "TLS error",
  timeout: "Timeout",
  dns_failed: "DNS resolution failed",
  unchecked: "Unchecked",
  not_approved: "Review required",
};
export const failing = (state = "") =>
  [
    "unavailable",
    "authentication_required",
    "tls_error",
    "timeout",
    "dns_failed",
  ].includes(state);

export const formats: Record<string, string> = {
  url: "Full URL",
  address: "Host and port",
  host: "Host",
  port: "Port",
  protocol: "Protocol",
  path: "Base path",
};
// Fields that a protocol cannot provide would never resolve.
export const formatsOf = (protocol: string) =>
  Object.fromEntries(
    Object.entries(formats).filter(
      ([k]) =>
        (k !== "url" || !["grpc", "grpc_tls", "tcp"].includes(protocol)) &&
        (k !== "path" || hasPath(protocol)),
    ),
  );
export const reference = (service: string, endpoint: string, field: string) =>
  "${services." +
  service +
  (endpoint ? ".endpoints." + endpoint : "") +
  "." +
  field +
  "}";

const prefixes = [
  "VITE_",
  "VUE_APP_",
  "NEXT_PUBLIC_",
  "REACT_APP_",
  "NUXT_PUBLIC_",
];
export const clientExposed = (key: string) =>
  prefixes.some((p) => key.startsWith(p));
const typePrefix: Record<string, string> = {
  react: "VITE_",
  node: "VITE_",
  vue: "VITE_",
  next: "NEXT_PUBLIC_",
  nuxt: "NUXT_PUBLIC_",
};
export function endpointVariable(target: string, field: string) {
  const suffix: Record<string, string> = {
    url: "_URL",
    address: "_ADDR",
    host: "_HOST",
    port: "_PORT",
    protocol: "_PROTOCOL",
    path: "_BASE_PATH",
  };
  return (
    target
      .toUpperCase()
      .replace(/[^A-Z0-9]+/g, "_")
      .replace(/^_+|_+$/g, "")
      .replace(/^(?=\d)/, "SERVICE_") + suffix[field]
  );
}

// Suggestions only. A bundler decides which prefix it exposes to browsers.
export function suggestKeys(
  consumer: Pick<Service, "category" | "project_type">,
  target: string,
  field: string,
) {
  const base = endpointVariable(target, field);
  if (consumer.category !== "frontend") return [base];
  const first = typePrefix[consumer.project_type] ?? "VITE_";
  const others =
    consumer.project_type === "react"
      ? ["REACT_APP_"]
      : consumer.project_type === "vue"
        ? ["VUE_APP_"]
        : [];
  return [first, ...others].map((p) => p + base).concat(base);
}

export const addressOf = (e: { host: string; port: number }) =>
  (e.host.includes(":") ? "[" + e.host + "]" : e.host) + ":" + e.port;
export const primary = <T extends { is_primary: boolean }>(list: T[]) =>
  list.find((e) => e.is_primary) ?? list[0];

const workspace = (id: string) => "workspaces/" + encodeURIComponent(id);
const environment = (id: string) =>
  "remote-environments/" + encodeURIComponent(id);
const endpoint = (id: string) => "remote-endpoints/" + encodeURIComponent(id);
export type EnvironmentInput = Partial<
  Pick<
    RemoteEnvironment,
    "name" | "description" | "color" | "is_default" | "ca_certificates"
  >
>;
export const remote = {
  list: (id: string) => request<Remote>(workspace(id) + "/remote-environments"),
  create: (id: string, body: EnvironmentInput) =>
    request<RemoteEnvironment>(
      workspace(id) + "/remote-environments",
      "POST",
      body,
    ),
  update: (id: string, body: EnvironmentInput) =>
    request<RemoteEnvironment>(environment(id), "PATCH", body),
  duplicate: (id: string) =>
    request<RemoteEnvironment>(environment(id) + "/duplicate", "POST"),
  remove: (id: string) => request<void>(environment(id), "DELETE"),
  add: (service: string, body: RemoteInput) =>
    request<RemoteEndpoint>(
      "services/" + encodeURIComponent(service) + "/remote-endpoints",
      "POST",
      body,
    ),
  edit: (id: string, body: Partial<RemoteInput>) =>
    request<RemoteEndpoint>(endpoint(id), "PATCH", body),
  drop: (id: string) => request<void>(endpoint(id), "DELETE"),
  test: (id: string) => request<Result>(endpoint(id) + "/test", "POST"),
};

function useRead<T>(key: string[], path: string, enabled: boolean) {
  const connected = useConnection() === "Connected";
  return useQuery({
    queryKey: ["remote", ...key],
    queryFn: ({ signal }) => request<T>(path, "GET", undefined, signal),
    enabled,
    refetchInterval: connected ? false : 10000,
    placeholderData: keepPreviousData,
    retry: false,
    staleTime: 0,
  });
}
export const useRemote = (id: string, enabled = true) =>
  useRead<Remote>(
    [id, "environments"],
    workspace(id) + "/remote-environments",
    enabled,
  );
export const useConnections = (id: string, enabled = true, profile = "") =>
  useRead<Connection[]>(
    [id, "connections", profile],
    workspace(id) +
      "/connections" +
      (profile ? "?" + new URLSearchParams({ profile }) : ""),
    enabled,
  );
export function useRemoteRefresh(id: string) {
  const client = useQueryClient();
  return () =>
    Promise.all(
      ["remote", "environment", "profiles", "runtime", "flow"].map((key) =>
        client.invalidateQueries({ queryKey: [key, id] }),
      ),
    );
}

// The state that a remote service shows in place of a process state.
export function availability(c: Connection) {
  if (!c.endpoints.length) return "missing";
  const list = c.endpoints.map((e) => e.check?.availability ?? "unknown");
  return (
    list.find(failing) ?? primary(c.endpoints).check?.availability ?? "unknown"
  );
}
// Applies the active profile to a saved service. Lists and actions use this
// view, while editors keep working on the saved configuration.
export function effective(s: Service, c?: Connection): Service {
  if (
    !c ||
    (c.execution_mode === s.execution_mode && s.execution_mode !== "remote")
  )
    return s;
  return {
    ...s,
    execution_mode: c.execution_mode,
    docker: c.execution_mode === "docker" ? s.docker : undefined,
    ...(c.execution_mode === "remote" && {
      availability: availability(c),
      endpoints: c.endpoints.map((e) => ({
        id: e.endpoint_id,
        key: e.endpoint_key,
        name: e.name,
        protocol: e.protocol,
        host: e.host,
        port: e.port,
        path: e.base_path,
        is_primary: e.is_primary,
      })),
    }),
  };
}
