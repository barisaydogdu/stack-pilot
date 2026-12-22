import { useState } from "react";
import { useLocation } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  Copy,
  Ellipsis,
  Pencil,
  Plus,
  Radar,
  Search,
  Star,
  Trash2,
} from "lucide-react";
import { Button } from "../../components/ui/button";
import type { Workspace } from "../../types/workspace";
import { Badge, Modal, useCopy } from "../services/common";
import { services, type Service } from "../services/model";
import { useActions } from "../workspaces/actions";
import { WorkspacePage } from "../workspaces/WorkspacePage";
import {
  addressOf,
  failing,
  primary,
  protocols,
  remote,
  useRemote,
  useRemoteRefresh,
  type RemoteEndpoint,
  type RemoteEnvironment,
  type Result,
} from "./api";
import { Diagnostics, State } from "./Diagnostics";
import { EndpointDialog, strategy } from "./EndpointFields";
import { EnvironmentDialog } from "./EnvironmentDialog";
import "../services/services.css";
import "../orchestration/flow.css";
import "../environment/environment.css";
import "./remote.css";

const filters = {
  all: "All",
  available: "Available",
  unavailable: "Unavailable",
  missing: "Missing configuration",
  unchecked: "Unchecked",
};
type Filter = keyof typeof filters;
type Dialog =
  | { kind: "environment"; item?: RemoteEnvironment }
  | { kind: "remove"; item: RemoteEnvironment };

export function category(
  endpoints: RemoteEndpoint[],
  results: Record<string, Result>,
): Exclude<Filter, "all"> {
  const used = endpoints.filter((e) => e.enabled);
  if (!used.length) return "missing";
  const states = used.map((e) => results[e.id]?.availability);
  if (states.some(failing)) return "unavailable";
  return states.every((s) => s === "available") ? "available" : "unchecked";
}

function Endpoints({
  workspace,
  service,
  environment: env,
  results,
  test,
  testing,
  close,
}: {
  workspace: string;
  service: Service;
  environment: RemoteEnvironment;
  results: Record<string, Result>;
  test: (list: RemoteEndpoint[]) => Promise<void>;
  testing: boolean;
  close: () => void;
}) {
  const [editing, edit] = useState<{ item?: RemoteEndpoint }>();
  const refresh = useRemoteRefresh(workspace);
  const { notify } = useActions();
  const copy = useCopy();
  const list = env.endpoints.filter((e) => e.service_id === service.id);
  const attempt = (work: Promise<unknown>, message: string) =>
    work.then(
      () => {
        notify(message);
        void refresh();
      },
      (e) => notify(e.message),
    );
  return (
    <Modal
      title={service.name + " · " + env.name}
      kind="drawer"
      close={close}
      busy={!!editing}
    >
      <div className="sp-body">
        {!list.length && (
          <p>
            {env.name} does not define an endpoint for {service.name}. It cannot
            run in Remote mode there.
          </p>
        )}
        {list.map((e) => (
          <section
            className="flow-card"
            key={e.id}
            aria-label={"Endpoint " + e.name}
          >
            <div className="sp-row">
              <strong>{e.name}</strong>
              {e.is_primary && <small className="tag">Primary</small>}
              {!e.enabled && <small className="tag">Disabled</small>}
              <span className="ml-auto">
                <State value={results[e.id]} />
              </span>
            </div>
            <code>
              {protocols[e.protocol]} {addressOf(e)}
              {e.base_path}
            </code>
            <small>
              {strategy(e.readiness)}
              {e.readiness && ["http"].includes(e.readiness.type)
                ? " · " + e.readiness.path
                : ""}
              {e.auth_type && " · Uses a stored credential"}
            </small>
            {!e.approved && (
              <p className="sp-warning">
                Not reviewed yet. StackPilot and your applications do not use it
                until you approve the destination.
              </p>
            )}
            {results[e.id]?.checked_at &&
              Date.parse(results[e.id].checked_at) > 0 && (
                <Diagnostics result={results[e.id]} />
              )}
            <div className="sp-row flex-wrap">
              {e.approved ? (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={testing}
                  onClick={() => test([e])}
                >
                  Test Connection
                </Button>
              ) : (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    attempt(
                      remote.edit(e.id, { approved: true }),
                      "Endpoint approved",
                    )
                  }
                >
                  Approve {addressOf(e)}
                </Button>
              )}
              <Button
                size="sm"
                variant="outline"
                onClick={() => edit({ item: e })}
              >
                <Pencil />
                Edit Endpoint
              </Button>
              <Button
                size="icon"
                variant="ghost"
                aria-label={"Copy address of " + e.name}
                onClick={() => copy(addressOf(e))}
              >
                <Copy />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                aria-label={"Remove endpoint " + e.name}
                onClick={() => attempt(remote.drop(e.id), "Endpoint removed")}
              >
                <Trash2 />
              </Button>
            </div>
          </section>
        ))}
        <Button
          variant="outline"
          className="self-start"
          onClick={() => edit({})}
        >
          <Plus />
          Add endpoint
        </Button>
      </div>
      {editing && (
        <EndpointDialog
          workspace={workspace}
          service={service}
          environment={env}
          endpoint={editing.item}
          first={!list.length}
          close={() => edit(undefined)}
        />
      )}
    </Modal>
  );
}

function RemoteEnvironments({ item }: { item: Workspace }) {
  const id = item.id;
  const { data, error } = useRemote(id);
  const { data: items = [] } = useQuery({
    queryKey: ["services", id],
    queryFn: ({ signal }) => services.list(id, signal),
  });
  const refresh = useRemoteRefresh(id);
  const { notify } = useActions();
  const [filter, setFilter] = useState<Filter>("all");
  const [search, setSearch] = useState("");
  const [dialog, show] = useState<Dialog>();
  const [testing, setTesting] = useState(false);
  const [tested, setTested] = useState<Record<string, Result>>({});
  // Another page can ask for the endpoints of one service.
  const requested = useLocation().state as {
    service?: string;
    environment?: string;
  } | null;
  const [open, setOpen] = useState<{ service: string; environment: string }>();
  const [handled, setHandled] = useState(false);
  if (!handled && data && items.length) {
    setHandled(true);
    const target =
      data.environments.find((e) => e.name === requested?.environment) ??
      data.environments.find((e) => e.is_default) ??
      data.environments[0];
    if (requested?.service && target)
      setOpen({ service: requested.service, environment: target.id });
  }
  if (error)
    return (
      <p className="red" role="alert">
        {error.message}
      </p>
    );
  if (!data) return <p role="status">Loading remote environments…</p>;
  const environments = data.environments;
  // A newer observation from the server replaces an older manual test.
  const results = { ...data.availability };
  for (const [key, r] of Object.entries(tested))
    if (
      results[key] &&
      results[key].availability !== "not_approved" &&
      !(Date.parse(results[key].checked_at) > Date.parse(r.checked_at))
    )
      results[key] = r;
  const of = (env: RemoteEnvironment, service: string) =>
    env.endpoints.filter((e) => e.service_id === service);
  const matches = (s: Service, f: Filter) =>
    f === "all" ||
    environments.some((env) => category(of(env, s.id), results) === f);
  const rows = items.filter(
    (s) =>
      matches(s, filter) &&
      [
        s.name,
        ...environments.flatMap((e) => of(e, s.id).map((x) => x.host)),
      ].some((text) =>
        text.toLowerCase().includes(search.trim().toLowerCase()),
      ),
  );
  const approved = environments
    .flatMap((e) => e.endpoints)
    .filter((e) => e.approved && e.enabled);
  async function test(list: RemoteEndpoint[]) {
    setTesting(true);
    const queue = [...list];
    let failures = 0;
    async function worker() {
      for (let e = queue.shift(); e; e = queue.shift()) {
        const key = e.id;
        try {
          const r = await remote.test(key);
          if (failing(r.availability)) failures++;
          setTested((old) => ({ ...old, [key]: r }));
        } catch (problem) {
          failures++;
          notify((problem as Error).message);
        }
      }
    }
    await Promise.all([worker(), worker(), worker()]);
    setTesting(false);
    if (list.length > 1)
      notify(
        list.length -
          failures +
          " of " +
          list.length +
          " approved endpoints responded",
      );
  }
  const attempt = (work: Promise<unknown>, message: string) =>
    work.then(
      () => {
        notify(message);
        void refresh();
      },
      (e) => notify(e.message),
    );
  const service = items.find((s) => s.id === open?.service);
  const current = environments.find((e) => e.id === open?.environment);
  return (
    <section className="service-panel remote-page">
      <div className="service-toolbar">
        <div className="search">
          <Search />
          <input
            type="search"
            aria-label="Search remote services"
            placeholder="Search services or hosts..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        <div
          className="segmented"
          role="group"
          aria-label="Filter remote services"
        >
          {Object.entries(filters).map(([k, label]) => (
            <button
              key={k}
              aria-pressed={filter === k}
              onClick={() => setFilter(k as Filter)}
            >
              {label}
            </button>
          ))}
        </div>
        <div className="sp-row ml-auto">
          <Button
            size="sm"
            variant="outline"
            disabled={testing || !approved.length}
            onClick={() => test(approved)}
          >
            <Radar />
            {testing ? "Testing…" : "Test Approved Connections"}
          </Button>
          <Button size="sm" onClick={() => show({ kind: "environment" })}>
            <Plus />
            New environment
          </Button>
        </div>
      </div>
      {!environments.length ? (
        <section className="empty services">
          <h2>No remote environments yet</h2>
          <p>
            Add one, such as Development or Staging, to use services that are
            already deployed instead of starting them here.
          </p>
          <Button onClick={() => show({ kind: "environment" })}>
            <Plus />
            New environment
          </Button>
        </section>
      ) : (
        <div className="service-table matrix">
          <table aria-label="Remote environments">
            <thead>
              <tr>
                <th>Service</th>
                {environments.map((env) => (
                  <th key={env.id}>
                    <div className="sp-row">
                      <span className="dot" style={{ background: env.color }} />
                      <span className="truncate" title={env.description}>
                        {env.name}
                      </span>
                      {env.is_default && <small className="tag">Default</small>}
                      <Menu.Root>
                        <Menu.Trigger asChild>
                          <Button
                            size="icon"
                            variant="ghost"
                            aria-label={"Actions for " + env.name}
                          >
                            <Ellipsis />
                          </Button>
                        </Menu.Trigger>
                        <Menu.Portal>
                          <Menu.Content className="menu" align="end">
                            <Menu.Item
                              onSelect={() =>
                                show({ kind: "environment", item: env })
                              }
                            >
                              <Pencil />
                              Edit
                            </Menu.Item>
                            <Menu.Item
                              onSelect={() =>
                                attempt(
                                  remote.duplicate(env.id),
                                  "Environment duplicated",
                                )
                              }
                            >
                              <Copy />
                              Duplicate
                            </Menu.Item>
                            {!env.is_default && (
                              <Menu.Item
                                onSelect={() =>
                                  attempt(
                                    remote.update(env.id, {
                                      is_default: true,
                                    }),
                                    "Default environment changed",
                                  )
                                }
                              >
                                <Star />
                                Set as default
                              </Menu.Item>
                            )}
                            <Menu.Separator />
                            <Menu.Item
                              className="red"
                              onSelect={() =>
                                show({ kind: "remove", item: env })
                              }
                            >
                              <Trash2 />
                              Delete
                            </Menu.Item>
                          </Menu.Content>
                        </Menu.Portal>
                      </Menu.Root>
                    </div>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((s) => (
                <tr key={s.id}>
                  <td>
                    <span className="service-name sp-row">
                      <Badge item={s} />
                      <span className="truncate" title={s.name}>
                        {s.name}
                      </span>
                    </span>
                  </td>
                  {environments.map((env) => {
                    const list = of(env, s.id);
                    const main = primary(list.filter((e) => e.enabled));
                    // One failing endpoint matters more than a healthy primary.
                    const worst =
                      list.find(
                        (e) =>
                          e.enabled && failing(results[e.id]?.availability),
                      ) ?? main;
                    return (
                      <td key={env.id}>
                        <button
                          className="cell"
                          aria-label={s.name + " in " + env.name}
                          onClick={() =>
                            setOpen({ service: s.id, environment: env.id })
                          }
                        >
                          {main ? (
                            <>
                              <State value={results[worst!.id]} />
                              <code title={addressOf(main)}>
                                {addressOf(main)}
                                {list.length > 1 && " +" + (list.length - 1)}
                              </code>
                            </>
                          ) : (
                            <span className="flow-unknown">Missing</span>
                          )}
                        </button>
                      </td>
                    );
                  })}
                </tr>
              ))}
              {!rows.length && (
                <tr>
                  <td colSpan={environments.length + 1}>
                    {items.length
                      ? "No matching services"
                      : "Add services to this workspace first"}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}
      <small>
        StackPilot connects only to approved endpoints. It never starts, stops
        or changes a remote service.
      </small>
      {open && service && current && (
        <Endpoints
          key={service.id + current.id}
          workspace={id}
          service={service}
          environment={current}
          results={results}
          test={test}
          testing={testing}
          close={() => setOpen(undefined)}
        />
      )}
      {dialog?.kind === "environment" && (
        <EnvironmentDialog
          workspace={id}
          item={dialog.item}
          first={!environments.length}
          close={(saved) => {
            if (saved) notify("Environment saved");
            show(undefined);
          }}
        />
      )}
      {dialog?.kind === "remove" && (
        <Modal
          title={"Delete “" + dialog.item.name + "”?"}
          kind="confirm-service"
          close={() => show(undefined)}
        >
          <div className="sp-body">
            <p>
              This removes {dialog.item.endpoints.length} endpoint{" "}
              {dialog.item.endpoints.length === 1
                ? "definition"
                : "definitions"}{" "}
              from StackPilot. The remote services are not affected.
            </p>
          </div>
          <footer>
            <Button variant="outline" onClick={() => show(undefined)}>
              Cancel
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                void attempt(
                  remote.remove(dialog.item.id),
                  "Environment deleted",
                );
                show(undefined);
              }}
            >
              Delete Environment
            </Button>
          </footer>
        </Modal>
      )}
    </section>
  );
}
export default function RemotePage({ id }: { id: string }) {
  return (
    <WorkspacePage id={id} active="remote">
      {(item) => <RemoteEnvironments item={item} />}
    </WorkspacePage>
  );
}
