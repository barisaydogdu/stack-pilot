import { request } from "../../services/api";
import type { Edge } from "../orchestration/useFlow";
import type { DockerConfig, Endpoint, Service } from "./model";

export type Port = {
  container_port: string;
  protocol: string;
  host_ip: string;
  host_port: number;
  address: string;
  dynamic?: boolean;
};
export type Container = {
  id: string;
  short_id: string;
  name: string;
  image: string;
  state: string;
  health: "healthy" | "unhealthy" | "starting" | "unknown" | "not_configured";
  restart_count: number;
  ports: Port[];
  log_error?: string;
};
export type Discovered = Container & {
  engine_id: string;
  status: string;
  compose_project: string;
  compose_service: string;
  suggestion: { name: string; category: string; endpoints: Endpoint[] | null };
  registered: {
    workspace_id: string;
    workspace_name: string;
    service_id: string;
    service_name: string;
  }[];
};
export type Availability = {
  state:
    | "available"
    | "unavailable"
    | "daemon_unreachable"
    | "permission_denied"
    | "configuration_error"
    | "unknown";
  message: string;
  engine_version?: string;
  api_version?: string;
  containers: number | null;
  running: number | null;
  registered: number;
  checked_at: string | null;
};
export type Permissions = Pick<
  DockerConfig,
  | "management_mode"
  | "auto_start"
  | "auto_stop"
  | "collect_logs"
  | "native_health"
> & { stop_timeout_seconds: number };
export type Registration = Permissions & {
  container_id: string;
  name: string;
  description: string;
  category: string;
  tags: string[];
  endpoints: Endpoint[];
};

export const docker = {
  status: (signal?: AbortSignal) =>
    request<Availability>("docker/status", "GET", undefined, signal),
  reconnect: () => request<Availability>("docker/reconnect", "POST"),
  list: (signal?: AbortSignal) =>
    request<Discovered[]>("docker/containers", "GET", undefined, signal),
  inspect: (id: string, signal?: AbortSignal) =>
    request<Discovered>("docker/containers/" + id, "GET", undefined, signal),
  register: (workspace: string, data: Registration) =>
    request<Service>(
      "workspaces/" + workspace + "/docker-services",
      "POST",
      data,
    ),
  permit: (id: string, data: Partial<Permissions>) =>
    request<Service>("services/" + id + "/docker", "PATCH", data),
  rebind: (id: string, container: string) =>
    request<Service>("services/" + id + "/docker/rebind", "POST", {
      container_id: container,
      confirm: true,
    }),
  check: (id: string, data: object) =>
    request<Edge>("services/" + id + "/health-checks", "POST", data),
};

export const availability: Record<Availability["state"], string> = {
  available: "Available",
  unavailable: "Not available",
  daemon_unreachable: "Daemon unreachable",
  permission_denied: "Permission denied",
  configuration_error: "Configuration error",
  unknown: "Unknown",
};
export const healthLabels: Record<Container["health"], string> = {
  healthy: "Healthy",
  unhealthy: "Unhealthy",
  starting: "Starting",
  unknown: "Unknown",
  not_configured: "Not configured",
};
export const portLabel = (p: Port) =>
  p.host_port
    ? (p.address.includes(":") ? "[" + p.address + "]" : p.address) +
      ":" +
      p.host_port +
      " → " +
      p.container_port
    : p.container_port +
      (p.dynamic ? " · assigned at start" : " · not published");

export const filters = {
  "": "All containers",
  running: "Running",
  stopped: "Stopped",
  paused: "Paused",
  restarting: "Restarting",
  registered: "Registered",
  unregistered: "Not registered",
};
export function matches(c: Discovered, search: string, filter: string) {
  const text = [c.name, c.image, c.short_id, c.compose_project]
    .join(" ")
    .toLowerCase();
  const state =
    !filter ||
    (filter === "registered"
      ? c.registered.length > 0
      : filter === "unregistered"
        ? !c.registered.length
        : filter === "stopped"
          ? ["exited", "created", "dead"].includes(c.state)
          : c.state === filter);
  return state && text.includes(search.trim().toLowerCase());
}
// A name or image match is only a hint. The user confirms the identity.
export function resemblance(c: Discovered, d: DockerConfig) {
  const repository = (image: string) => image.replace(/[:@][^/]*$/, "");
  const reasons = [];
  if (c.name === d.container_name) reasons.push("same name");
  if (c.image === d.image_reference) reasons.push("same image");
  else if (repository(c.image) === repository(d.image_reference))
    reasons.push("same image repository");
  return reasons;
}
