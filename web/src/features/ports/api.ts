import { useQuery } from "@tanstack/react-query";
import { request } from "../../services/api";

export type Owner = { pid: number; name: string };
export type Associate = {
  service_id: string;
  service_name: string;
  workspace_id: string;
  workspace_name: string;
};
export type Listener = {
  id: string;
  transport: "tcp" | "udp";
  family: string;
  address: string;
  port: number;
  state: string;
  ownership: "visible" | "restricted" | "unknown";
  owners: Owner[] | null;
  services: Associate[] | null;
  container: { id: string; name: string; container_port: string } | null;
  source: "managed" | "docker" | "stackpilot" | "unmanaged";
};
export type Conflict = {
  id: string;
  kind: "occupied" | "configuration" | "bind_failure";
  workspace_id: string;
  service_id: string;
  service_name: string;
  endpoint_id: string;
  endpoint_name: string;
  transport: string;
  host: string;
  port: number;
  certain: boolean;
  message: string;
  other: {
    process?: string;
    pid?: number;
    address: string;
    port: number;
    ownership: string;
    container?: string;
    service_id?: string;
    service_name?: string;
    workspace_id?: string;
    workspace_name?: string;
  };
};
export type EndpointState = Associate & {
  execution_mode: string;
  endpoint_id: string;
  endpoint_name: string;
  protocol: string;
  host: string;
  port: number;
  transport: string;
  status: string;
  message: string;
  listener_ids: string[] | null;
  actual_address?: string;
  conflict_ids: string[] | null;
};
export type PortReport = {
  checked_at: string | null;
  error?: string;
  summary: {
    active_listeners: number;
    published_docker_ports: number;
    conflicts: number;
    unmanaged_listeners: number;
    missing_listeners: number;
  };
  listeners: Listener[] | null;
  endpoints: EndpointState[] | null;
  conflicts: Conflict[] | null;
};
export type Suggestion = {
  requested_port: number;
  alternatives: number[] | null;
  linked_variables: string[] | null;
  literal_variables: string[] | null;
  consumers:
    | {
        service_id: string;
        name: string;
        variables: string[];
        restart_required: boolean;
      }[]
    | null;
  manual_configuration_required: boolean;
  restart_required: boolean;
  profile_override?: string;
  note: string;
};
export const statuses: Record<string, string> = {
  listening: "Listening",
  bound: "Bound",
  published: "Published",
  different_binding: "Different binding",
  missing_listener: "Missing listener",
  available: "Available",
  potential_conflict: "Possible conflict",
  bind_failure: "Bind failure",
  unknown: "Unknown",
};
export const usePorts = (path: string, enabled = true) =>
  useQuery({
    enabled,
    queryKey: ["ports", path],
    queryFn: ({ signal }) =>
      request<PortReport>(path, "GET", undefined, signal),
    refetchInterval: 10000,
    staleTime: 0,
  });
