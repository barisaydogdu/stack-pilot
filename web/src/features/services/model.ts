import {
  AppWindow,
  Server,
  Workflow,
  Inbox,
  Clock3,
  Database,
  Layers,
  MessagesSquare,
  Network,
  Boxes,
  Terminal,
  Braces,
  FileCode2,
  Atom,
  Container,
  SquareTerminal,
  CodeXml,
} from "lucide-react";
import { request } from "../../services/api";

export const categories: Record<string, string> = {
  frontend: "Frontend",
  backend: "Backend",
  worker: "Worker",
  consumer: "Consumer",
  scheduler: "Scheduler",
  database: "Database",
  cache: "Cache",
  message_broker: "Message Broker",
  gateway: "Gateway",
  infrastructure: "Infrastructure",
  custom: "Custom",
};
export const types: Record<string, string> = {
  go: "Go",
  node: "Node.js",
  react: "React",
  vue: "Vue",
  next: "Next.js",
  nuxt: "Nuxt",
  python: "Python",
  java: "Java",
  dotnet: ".NET",
  rust: "Rust",
  docker: "Docker",
  compose: "Docker Compose",
  shell: "Shell Script",
  custom: "Custom",
};
export const protocols: Record<string, string> = {
  http: "HTTP",
  https: "HTTPS",
  grpc: "gRPC",
  grpc_tls: "gRPC TLS",
  ws: "WebSocket",
  wss: "Secure WebSocket",
  tcp: "TCP",
  udp: "UDP",
  amqp: "AMQP",
  amqps: "AMQPS",
  postgresql: "PostgreSQL",
  redis: "Redis / RESP",
  valkey: "Valkey",
  kafka: "Kafka",
  custom: "Custom",
};
export const categoryIcons: Record<string, typeof Server> = {
  frontend: AppWindow,
  backend: Server,
  worker: Workflow,
  consumer: Inbox,
  scheduler: Clock3,
  database: Database,
  cache: Layers,
  message_broker: MessagesSquare,
  gateway: Network,
  infrastructure: Boxes,
  custom: Terminal,
};
export const techIcons: Record<string, typeof Server> = {
  react: Atom,
  vue: CodeXml,
  go: Braces,
  node: Braces,
  docker: Container,
  compose: Container,
  shell: SquareTerminal,
  custom: FileCode2,
};
export type Endpoint = {
  id?: string;
  key?: string;
  name: string;
  protocol: string;
  host: string;
  port: number;
  path: string;
  is_primary: boolean;
  container_port?: string;
};
export type DockerConfig = {
  engine_id: string;
  container_id: string;
  container_name: string;
  image_reference: string;
  management_mode: "monitor" | "managed";
  auto_start: boolean;
  auto_stop: boolean;
  stop_timeout_seconds: number | null;
  collect_logs: boolean;
  native_health: boolean;
};
export type Command = { executable: string; arguments: string[] };
export type Config = Command & {
  dependencies?: import("../orchestration/useFlow").Edge[];
  name: string;
  description: string;
  category: string;
  project_type: string;
  execution_mode: "local" | "external" | "docker" | "remote";
  working_directory: string;
  environment_files: string[];
  required_environment_files?: string[];
  endpoints: Endpoint[];
  browser_url: string;
  tags: string[];
  enabled: boolean;
};
export type Service = Config & {
  key?: string;
  // Only on the effective view of a remote service.
  availability?: string;
  docker?: DockerConfig;
  trusted: boolean;
  id: string;
  workspace_id: string;
  created_at: string;
  updated_at: string;
  directory_missing: boolean;
  environment_references: {
    id: string;
    path: string;
    exists: boolean;
    required?: boolean;
  }[];
};
export type Detection = Pick<
  Config,
  | "name"
  | "category"
  | "project_type"
  | "working_directory"
  | "environment_files"
> & {
  module: string;
  package_manager: string;
  files: string[];
  commands: string[];
  make_targets: string[];
  scripts: string[];
  warnings: string[];
  ports: number[];
  project_types: string[];
};
export type Listing = {
  path: string;
  home: string;
  parent: string;
  roots: string[];
  directories: { name: string; path: string }[];
};
export const defaults: Config = {
  name: "",
  description: "",
  category: "custom",
  project_type: "custom",
  execution_mode: "local",
  working_directory: "",
  executable: "",
  arguments: [],
  environment_files: [],
  required_environment_files: [],
  endpoints: [],
  browser_url: "",
  tags: [],
  enabled: true,
};
export function configOf(s: Service): Config {
  return Object.fromEntries(
    Object.keys(defaults).map((k) => [k, s[k as keyof Config]]),
  ) as Config;
}
function quote(value: string) {
  return /^[\w@%+:,./=-]+$/.test(value)
    ? value
    : "'" + value.replaceAll("'", "'\\''") + "'";
}
export function command(c: Command) {
  return c.executable
    ? [c.executable, ...c.arguments].map(quote).join(" ")
    : "";
}
// A short description of what runs, for tables and search.
export const launch = (s: Service) =>
  s.docker
    ? s.docker.container_name + " · " + s.docker.image_reference
    : s.execution_mode === "remote"
      ? "Managed remotely"
      : command(s) || "Managed externally";
export const controllable = (s: Service) =>
  s.execution_mode === "local" || s.docker?.management_mode === "managed";
export function endpointProblem(endpoints: Endpoint[]) {
  const names = new Set<string>();
  for (const e of endpoints) {
    const key = e.name.trim().toLowerCase();
    if (!key || names.has(key)) return "Each endpoint needs a unique name.";
    names.add(key);
    if (
      !e.host.trim() ||
      !Number.isInteger(e.port) ||
      e.port < 1 ||
      e.port > 65535
    )
      return "Provide a host and a port between 1 and 65535.";
    if (e.path && !e.path.startsWith("/"))
      return "Endpoint paths must start with /.";
  }
  return "";
}
export const mapping = (e: Endpoint) =>
  protocols[e.protocol] +
  " " +
  (e.host.includes(":") ? "[" + e.host + "]" : e.host) +
  ":" +
  e.port +
  e.path;
export function conflicts(config: Config, items: Service[], id?: string) {
  const key = (e: Endpoint) =>
    [e.protocol, e.host.toLowerCase(), e.port, e.path || "/"].join("|");
  const warnings = new Set<string>();
  const seen = new Set<string>();
  for (const e of config.endpoints) {
    if (seen.has(key(e)))
      warnings.add("Repeated endpoint mapping: " + mapping(e));
    seen.add(key(e));
    for (const item of items)
      if (
        item.id !== id &&
        item.endpoints.some((other) => key(other) === key(e))
      )
        warnings.add(mapping(e) + " is also configured for " + item.name + ".");
  }
  return [...warnings];
}
const collection = (id: string) =>
  "workspaces/" + encodeURIComponent(id) + "/services";
const item = (id: string) => "services/" + encodeURIComponent(id);
export const services = {
  list: (id: string, signal: AbortSignal) =>
    request<Service[]>(collection(id), "GET", undefined, signal),
  create: (
    id: string,
    data: Config & {
      remote_endpoints?: import("../remote/api").RemoteInput[];
    },
  ) => request<Service>(collection(id), "POST", data),
  edit: (id: string, data: Partial<Config>) =>
    request<Service>(item(id), "PATCH", data),
  remove: (id: string) => request<void>(item(id), "DELETE"),
  openTerminal: (id: string) => request<void>(item(id) + "/terminal", "POST"),
  duplicate: (id: string) => request<Service>(item(id) + "/duplicate", "POST"),
  browse: (path: string, hidden: boolean, signal: AbortSignal) =>
    request<Listing>(
      "filesystem/directories",
      "POST",
      { path, show_hidden: hidden },
      signal,
    ),
  detect: (path: string, signal: AbortSignal) =>
    request<Detection>("projects/detect", "POST", { path }, signal),
  parse: (command: string, signal: AbortSignal) =>
    request<Command>("commands/parse", "POST", { command }, signal),
  references: (path: string, files: string[], signal: AbortSignal) =>
    request<Record<string, boolean>>(
      "projects/references",
      "POST",
      { path, environment_files: files },
      signal,
    ),
};
