import { useQuery } from "@tanstack/react-query";
import { request } from "../../services/api";

type N = number | null;
export type Usage = {
  service_id: string;
  workspace_id: string;
  name: string;
  execution_mode: string;
  state: string;
  measurement:
    "measured" | "pending" | "stopped" | "unavailable" | "unsupported";
  reason?: string;
  shared: boolean;
  cpu_percent: N;
  cpu_host_percent: N;
  memory_bytes: N;
  memory_method?: string;
  memory_pss_bytes: N;
  virtual_bytes: N;
  memory_limit_bytes: N;
  memory_limit_percent: N;
  process_count: N;
  child_count: N;
  thread_count: N;
  open_files: N;
  disk_read_bytes: N;
  disk_write_bytes: N;
  disk_read_rate: N;
  disk_write_rate: N;
  network_receive_bytes: N;
  network_send_bytes: N;
  network_receive_rate: N;
  network_send_rate: N;
  uptime_seconds: N;
  restart_count: N;
  sampled_at: string | null;
  high_usage: boolean;
};
export type ServiceMetrics = Usage & {
  cpu_peak: N;
  cpu_average: N;
  memory_peak: N;
  memory_average: N;
};
export type Totals = {
  cpu_percent: N;
  cpu_host_percent: N;
  memory_bytes: N;
  process_count: number;
  running_services: number;
  running_containers: number;
  unmeasured: number;
  shared_resources: number;
  top_growth_service_id?: string;
  top_growth_bytes: N;
};
export type Warning = {
  id: string;
  rule: string;
  level: "warning" | "critical";
  workspace_id?: string;
  service_id?: string;
  subject: string;
  value: number;
  threshold: number;
  unit: string;
  since: string;
  message: string;
};
export type Host = {
  sampled_at: string | null;
  cpu: {
    logical_cpus: number;
    percent: N;
    user_percent: N;
    system_percent: N;
    iowait_percent: N;
    cores: { id: string; percent: N }[] | null;
  } | null;
  memory: {
    total_bytes: number;
    available_bytes: number;
    used_bytes: number;
    percent: number;
    swap_total_bytes: number;
    swap_used_bytes: number;
  } | null;
  load_average: [number, number, number] | null;
  disks:
    | {
        path: string;
        total_bytes: number;
        used_bytes: number;
        available_bytes: number;
        percent: number;
      }[]
    | null;
  network: { basis: string; receive_rate: N; send_rate: N } | null;
  system: {
    uptime_seconds: N;
    os: string;
    kernel: string;
    architecture: string;
  };
  stackpilot: { cpu_percent: N; memory_bytes: N; goroutines: number };
  unmanaged_cpu_percent: N;
};
export type WorkspaceUsage = {
  workspace_id: string;
  name: string;
  totals: Totals;
  services: Usage[];
  warnings: Warning[] | null;
};
export type Overview = {
  host: Host;
  totals: Totals;
  workspaces: WorkspaceUsage[];
  warnings: Warning[] | null;
};
export const metrics = [
  "cpu_percent",
  "memory_bytes",
  "disk_read_rate",
  "disk_write_rate",
  "network_receive_rate",
  "network_send_rate",
] as const;
export type Metric = (typeof metrics)[number];
export type Point = {
  t: number;
  generation: number;
  gap?: boolean;
  values: Partial<Record<Metric, [number, number, number]>>;
};
export type Series = {
  kind: "host" | "workspace" | "service" | "container";
  id: string;
  name: string;
  restarts: number[] | null;
  points: Point[] | null;
};
export type History = {
  range: string;
  from: number;
  to: number;
  step_ms: number;
  series: Series[];
};
export const ranges = ["1m", "5m", "15m", "30m", "1h"] as const;
export type Range = (typeof ranges)[number];
export type Member = {
  pid: number;
  parent_pid: number;
  name: string;
  cpu_percent: N;
  memory_bytes: number;
  thread_count: number;
  uptime_seconds: number;
  leader: boolean;
  detached: boolean;
};
export type Processes = {
  measurement: Usage["measurement"];
  reason?: string;
  sampled_at: string | null;
  processes: Member[] | null;
};
export type Rule = {
  enabled: boolean;
  warning: number;
  critical: number;
  recovery: number;
  duration_seconds: number;
};
export type MonitoringSettings = {
  enabled: boolean;
  native_interval_seconds: number;
  docker_interval_seconds: number;
  ports_interval_seconds: number;
  git_interval_seconds: number;
  retention_minutes: number;
  history_budget_mib: number;
  cooldown_seconds: number;
  rules: Record<string, Rule>;
};

// Realtime events patch these caches. The slow reread covers missed events
// and the host values on workspace pages.
export const useOverview = (enabled = true) =>
  useQuery({
    queryKey: ["metrics", "all"],
    queryFn: ({ signal }) =>
      request<Overview>("monitoring/overview", "GET", undefined, signal),
    refetchInterval: 10000,
    staleTime: 0,
    enabled,
  });
export const useWorkspaceMetrics = (id: string, enabled = true) =>
  useQuery({
    queryKey: ["metrics", "workspace", id],
    queryFn: ({ signal }) =>
      request<WorkspaceUsage & { host: Host }>(
        "workspaces/" + id + "/metrics",
        "GET",
        undefined,
        signal,
      ),
    refetchInterval: 5000,
    staleTime: 0,
    enabled: enabled && !!id,
  });
export function useHistory(path: string, range: Range, paused = false) {
  return useQuery({
    queryKey: ["history", path, range],
    queryFn: ({ signal }) =>
      request<History>(
        path + (path.includes("?") ? "&" : "?") + "range=" + range,
        "GET",
        undefined,
        signal,
      ),
    enabled: !paused,
    refetchInterval: range === "1m" ? 2000 : range === "5m" ? 3000 : 10000,
    staleTime: 0,
    placeholderData: (previous) => previous,
  });
}

// Zero is a measurement. Only a missing value is unavailable.
export const missing = "N/A";
const fixed = (n: number) =>
  n.toLocaleString("en-US", {
    maximumFractionDigits: n < 10 ? 1 : 0,
    minimumFractionDigits: n > 0 && n < 10 ? 1 : 0,
  });
export const percent = (n: N | undefined) =>
  n == null ? missing : (n > 0 && n < 0.05 ? "<0.1" : fixed(n)) + "%";
export function bytes(n: N | undefined) {
  if (n == null) return missing;
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return (i ? fixed(n) : Math.round(n)) + " " + units[i];
}
export const rate = (n: N | undefined) =>
  n == null ? missing : bytes(n) + "/s";
export const count = (n: N | undefined) =>
  n == null ? missing : n.toLocaleString("en-US");
export function duration(seconds: N | undefined) {
  if (seconds == null) return missing;
  const d = Math.floor(seconds / 86400),
    h = Math.floor(seconds / 3600) % 24,
    m = Math.floor(seconds / 60) % 60;
  if (d) return d + "d " + h + "h";
  if (h) return h + "h " + m + "m";
  return m
    ? m + "m " + (Math.floor(seconds) % 60) + "s"
    : Math.floor(seconds) + "s";
}
export const formats: Record<Metric, (n: N | undefined) => string> = {
  cpu_percent: percent,
  memory_bytes: bytes,
  disk_read_rate: rate,
  disk_write_rate: rate,
  network_receive_rate: rate,
  network_send_rate: rate,
};
export const ruleNames: Record<string, [string, string]> = {
  service_cpu: ["Service CPU", "% of one core"],
  service_memory: ["Service memory", "MiB"],
  workspace_memory: ["Workspace memory", "MiB"],
  host_available_memory: ["Available host memory (below)", "MiB"],
  disk_available: ["Available disk space (below)", "%"],
  service_memory_growth: ["Sustained memory growth", "MiB"],
};
