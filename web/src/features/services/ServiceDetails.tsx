import { lazy, Suspense, useState } from "react";
import { FlowActions } from "../orchestration/Operations";
import { Checks } from "../orchestration/Checks";
import { Dependencies } from "../orchestration/Dependencies";
import { Connections } from "../remote/Connections";
import { ServiceEnvironment } from "../environment/ServiceEnvironment";
import { RuntimeDetails } from "./RuntimeControls";
import { ContainerDetails } from "./ContainerDetails";
import type { Controls } from "./runtime";
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  Ellipsis,
  SquareTerminal,
  Terminal,
  PanelRightOpen,
  Pencil,
  Copy,
  Power,
  Clipboard,
  Folder,
  Trash2,
  TriangleAlert,
  Check,
  Monitor,
  ExternalLink,
  Network,
  Container,
  Variable,
  Cable,
  Globe,
  Radar,
} from "lucide-react";
import { Button } from "../../components/ui/button";
import { date } from "../../lib/utils";
import { AddressLabel, Badge, Modal, Technical, useCopy } from "./common";
import {
  categories,
  types,
  techIcons,
  command,
  conflicts,
  launch,
  mapping,
  type Service,
} from "./model";
import { addressOf, primary, type Resolved } from "../remote/api";
import type { Column } from "./Dashboard";

const ServiceMonitoring = lazy(() =>
  import("../monitoring/ServiceMonitoring").then((m) => ({
    default: m.ServiceMonitoring,
  })),
);
const ProcessTree = lazy(() =>
  import("../monitoring/ServiceMonitoring").then((m) => ({
    default: m.ProcessTree,
  })),
);
const ServicePorts = lazy(() =>
  import("../ports/ServicePorts").then((m) => ({ default: m.ServicePorts })),
);
const ServiceGit = lazy(() =>
  import("../git/RepositoryDrawer").then((m) => ({ default: m.ServiceGit })),
);

export type Action =
  | "environment"
  | "connections"
  | "endpoint"
  | "test"
  | "dependencies"
  | "health"
  | "terminal"
  | "logs"
  | "view"
  | "edit"
  | "remove"
  | "duplicate"
  | "toggle"
  | "monitoring"
  | "processes"
  | "ports"
  | "git";
const tabs = {
  view: "Details",
  connections: "Connections",
  environment: "Environment",
  dependencies: "Dependencies",
  health: "Health Checks",
  monitoring: "Monitoring",
  processes: "Processes",
  ports: "Ports",
  git: "Git",
};
export type Tab = keyof typeof tabs;
export const isTab = (action: string): action is Tab => action in tabs;
// Remote services have nothing to measure on this computer. Only StackPilot's
// own processes have a process tree.
const relevant = (s: Service, k: Tab) =>
  k === "monitoring"
    ? s.execution_mode === "local" || !!s.docker
    : k === "processes"
      ? s.execution_mode === "local" && !s.docker
      : k === "ports"
        ? s.execution_mode !== "remote"
        : k === "git"
          ? s.execution_mode !== "remote" && !s.docker && !!s.working_directory
          : true;
export type Run = (action: Action, item: Service) => void;
export const status = (s: Service) =>
  s.directory_missing
    ? "Directory Missing"
    : s.enabled
      ? "Configured"
      : "Disabled";
export const mode = (s: Service) =>
  s.docker
    ? "Docker · " +
      (s.docker.management_mode === "managed" ? "Managed" : "Monitor Only")
    : { local: "Local", external: "External", remote: "Remote", docker: "" }[
        s.execution_mode
      ];

export function Cell({
  column,
  resolved,
  item: s,
  items,
}: {
  column: Column;
  resolved?: Resolved[];
  item: Service;
  items: Service[];
}) {
  const Tech = techIcons[s.project_type] || techIcons.custom;
  switch (column) {
    case "category":
      return categories[s.category];
    case "project_type":
      return (
        <span className="sp-row">
          <Tech size={14} />
          {types[s.project_type]}
        </span>
      );
    case "execution_mode":
      return (
        <span className="sp-row">
          {s.execution_mode === "local" ? (
            <Monitor size={14} />
          ) : s.docker ? (
            <Container size={14} />
          ) : s.execution_mode === "remote" ? (
            <Globe size={14} />
          ) : (
            <ExternalLink size={14} />
          )}
          {mode(s)}
        </span>
      );
    case "executable":
      return (
        <code className="truncate block" title={launch(s)}>
          {launch(s)}
        </code>
      );
    case "endpoints": {
      const browser = s.execution_mode !== "remote" && s.browser_url;
      if (!s.endpoints.length && !browser)
        return s.execution_mode === "remote"
          ? "Not configured"
          : "No endpoints";
      return (
        <span className="sp-endpoints">
          {s.endpoints.map((e) => {
            const endpoint = resolved?.find((r) => r.endpoint_id === e.id);
            const address = endpoint?.address || addressOf(e);
            // Remote URLs omit standard ports, which the overview should keep visible.
            const value =
              s.execution_mode === "remote"
                ? address
                : endpoint?.url || address + e.path;
            return (
              <span className="sp-row" key={e.id ?? e.name}>
                <AddressLabel protocol={e.protocol} />
                <code
                  className="truncate"
                  title={e.name + " · " + (endpoint?.url || value)}
                >
                  {value}
                </code>
              </span>
            );
          })}
          {browser && (
            <span className="sp-row">
              <AddressLabel protocol="browser" />
              <code className="truncate" title={browser}>
                {browser}
              </code>
            </span>
          )}
        </span>
      );
    }
    case "enabled": {
      const warnings = conflicts(s, items, s.id);
      return (
        <span className="sp-status" title={warnings.join("\n")}>
          {s.directory_missing || warnings.length ? (
            <TriangleAlert size={14} />
          ) : s.enabled ? (
            <Check size={14} />
          ) : (
            <Power size={14} />
          )}
          {status(s)}
        </span>
      );
    }
  }
}
const webAddress = (item: Service) => {
  const e = primary(item.endpoints.filter((e) => /^https?$/.test(e.protocol)));
  return e && e.protocol + "://" + addressOf(e) + e.path;
};
export function Actions({ item, run }: { item: Service; run: Run }) {
  const copy = useCopy();
  const remote = item.execution_mode === "remote";
  const address = primary(item.endpoints);
  const web = item.browser_url || webAddress(item);
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label={"Service actions for " + item.name}
        >
          <Ellipsis />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className="menu" align="end" sideOffset={4}>
          <Menu.Item onSelect={() => run("view", item)}>
            <PanelRightOpen />
            View Details
          </Menu.Item>
          {item.working_directory && !item.directory_missing && (
            <Menu.Item
              title={item.working_directory}
              onSelect={() => run("terminal", item)}
            >
              <Terminal /> Open Terminal
            </Menu.Item>
          )}
          {remote ? (
            <>
              <Menu.Item
                disabled={!address || item.availability === "not_approved"}
                onSelect={() => run("test", item)}
              >
                <Radar />
                Test Connection
              </Menu.Item>
              <Menu.Item onSelect={() => run("endpoint", item)}>
                <Pencil />
                Edit Endpoint
              </Menu.Item>
              {address && (
                <Menu.Item onSelect={() => copy(addressOf(address))}>
                  <Clipboard />
                  Copy Address
                </Menu.Item>
              )}
              {web && (
                <Menu.Item asChild>
                  <a href={web} target="_blank" rel="noopener noreferrer">
                    <ExternalLink />
                    Open in Browser
                  </a>
                </Menu.Item>
              )}
            </>
          ) : (
            <Menu.Item onSelect={() => run("logs", item)}>
              <SquareTerminal />
              View Logs
            </Menu.Item>
          )}
          <Menu.Item onSelect={() => run("connections", item)}>
            <Cable />
            Connections
          </Menu.Item>
          <Menu.Item onSelect={() => run("environment", item)}>
            <Variable />
            Environment
          </Menu.Item>
          <FlowActions item={item} run={run} />
          <Menu.Item onSelect={() => run("edit", item)}>
            <Pencil />
            {remote ? "Edit Service" : "Edit"}
          </Menu.Item>
          {!item.docker && (
            <Menu.Item onSelect={() => run("duplicate", item)}>
              <Copy />
              Duplicate
            </Menu.Item>
          )}
          <Menu.Item onSelect={() => run("toggle", item)}>
            <Power />
            {item.enabled ? "Disable" : "Enable"}
          </Menu.Item>
          {item.executable && !remote && (
            <Menu.Item onSelect={() => copy(command(item))}>
              <Clipboard />
              Copy Start Command
            </Menu.Item>
          )}
          {item.working_directory && (
            <Menu.Item onSelect={() => copy(item.working_directory)}>
              <Folder />
              Copy Working Directory
            </Menu.Item>
          )}
          <Menu.Separator />
          <Menu.Item className="red" onSelect={() => run("remove", item)}>
            <Trash2 />
            Remove
          </Menu.Item>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

export function Drawer({
  initial,
  controls,
  item: s,
  saved,
  items,
  run,
  close,
}: {
  item: Service; // with the applied profile
  saved: Service;
  items: Service[];
  run: Run;
  initial: Action;
  controls: Controls;
  close: () => void;
}) {
  const [tab, select] = useState(initial);
  return (
    <Modal title="Service Details" kind="drawer wide-drawer" close={close}>
      <div className="sp-body">
        <div className="sp-row">
          <Badge item={s} />
          <h2>{s.name}</h2>
        </div>
        <div className="flow-tabs">
          {(Object.keys(tabs) as Tab[])
            .filter((k) => relevant(s, k))
            .map((k) => (
              <button
                key={k}
                aria-pressed={tab === k}
                onClick={() => select(k)}
              >
                {tabs[k]}
              </button>
            ))}
        </div>
        {tab === "environment" ? (
          <ServiceEnvironment item={s} />
        ) : tab === "connections" ? (
          <Connections
            item={saved}
            visit={(id, action) => {
              const next = items.find((x) => x.id === id);
              if (next) run(action, next);
            }}
          />
        ) : tab === "health" ? (
          <>
            {s.execution_mode === "remote" && (
              <p className="sp-warning">
                {s.name} is remote now. Its availability check belongs to the
                remote endpoint. The checks below apply to its own endpoints on
                this computer.
              </p>
            )}
            <Checks item={saved} />
          </>
        ) : tab === "dependencies" ? (
          <Dependencies item={saved} />
        ) : ["monitoring", "processes", "ports", "git"].includes(tab) ? (
          <Suspense fallback={<p role="status">Loading…</p>}>
            {tab === "monitoring" ? (
              <ServiceMonitoring item={s} />
            ) : tab === "processes" ? (
              <ProcessTree item={s} />
            ) : tab === "ports" ? (
              <ServicePorts item={s} edit={() => run("edit", saved)} />
            ) : (
              <ServiceGit item={s} />
            )}
          </Suspense>
        ) : (
          <>
            {s.description && <p>{s.description}</p>}
            {s.directory_missing && (
              <p className="sp-warning">
                Directory unavailable. Edit this service to update its location.
              </p>
            )}
            {conflicts(s, items, s.id).map((message) => (
              <p className="sp-warning" key={message}>
                {message}
              </p>
            ))}
            {s.docker ? (
              <ContainerDetails item={s} controls={controls} />
            ) : (
              <RuntimeDetails item={s} controls={controls} />
            )}
            {s.execution_mode !== "remote" && (
              <Button variant="outline" onClick={() => run("logs", s)}>
                <SquareTerminal />
                View Logs
              </Button>
            )}
            {!s.docker && (
              <>
                <h3>Overview</h3>
                <div className="review">
                  {[
                    ["Category", categories[s.category]],
                    ["Project type", types[s.project_type]],
                    ["Mode", mode(s)],
                    ["Enabled", s.enabled ? "Yes" : "No"],
                    ["Created", date(s.created_at)],
                    ["Updated", date(s.updated_at)],
                    ["Tags", s.tags.join(", ") || "None"],
                  ].map(([label, value]) => (
                    <div key={label}>
                      <span>{label}</span>
                      {value}
                    </div>
                  ))}
                </div>
                <h3>Configuration</h3>
                {s.working_directory && (
                  <div>
                    <small>Working directory</small>
                    <Technical value={s.working_directory} />
                  </div>
                )}
                {s.executable ? (
                  <>
                    <div>
                      <small>Start command</small>
                      <Technical value={command(s)} />
                    </div>
                    <div className="review">
                      <div>
                        <span>Executable</span>
                        <code>{s.executable}</code>
                      </div>
                      <div>
                        <span>Arguments</span>
                        <code>{JSON.stringify(s.arguments)}</code>
                      </div>
                    </div>
                  </>
                ) : (
                  <p>
                    {s.execution_mode === "remote"
                      ? "No local command"
                      : "Managed externally"}
                  </p>
                )}
                <div>
                  <small>Environment files</small>
                  {s.environment_references.length ? (
                    s.environment_references.map((f) => (
                      <div className="sp-row justify-between" key={f.id}>
                        <code>{f.path}</code>
                        {f.required && "Required · "}
                        {f.exists ? "Exists" : "Missing"}
                      </div>
                    ))
                  ) : (
                    <p>None</p>
                  )}
                </div>
                <h3>
                  <Network size={15} />
                  Network
                </h3>
                {!s.endpoints.length && <p>No endpoints</p>}
                {s.endpoints.map((e) => (
                  <div key={e.id}>
                    <small>
                      {e.name}
                      {e.is_primary ? " · Primary" : ""}
                    </small>
                    <Technical value={mapping(e)} />
                  </div>
                ))}
              </>
            )}
            {s.browser_url && (
              <div>
                <small>Browser URL</small>
                <Technical value={s.browser_url} />
              </div>
            )}
          </>
        )}{" "}
      </div>
      <footer>
        <Button
          className="mr-auto"
          variant="ghost"
          size="icon"
          aria-label="Remove Service"
          title="Remove Service"
          onClick={() => run("remove", s)}
        >
          <Trash2 />
        </Button>
        {!s.docker && (
          <Button variant="outline" onClick={() => run("duplicate", s)}>
            <Copy />
            Duplicate Service
          </Button>
        )}
        <Button onClick={() => run("edit", s)}>
          <Pencil />
          Edit Service
        </Button>
      </footer>
    </Modal>
  );
}
