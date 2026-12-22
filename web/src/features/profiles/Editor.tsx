import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, Search } from "lucide-react";
import { Button } from "../../components/ui/button";
import { request, type ApiError } from "../../services/api";
import { useEnvironment } from "../environment/api";
import { Problem, VariableList } from "../environment/Variables";
import type { Edge } from "../orchestration/useFlow";
import { Badge, Modal, Options } from "../services/common";
import { categories, type Service } from "../services/model";
import { icons } from "../workspaces/actions";
import {
  changed,
  inherited,
  participation,
  profiles,
  resolve,
  type Override,
  type Participation,
  type Profile,
} from "./api";
import { modes, useRemote } from "../remote/api";
import { supported } from "../remote/ModeDialog";
import "../environment/environment.css";

const palette = ["#818CF8", "#F174B5", "#F5AC54", "#4DCE96", "#40C6D9"];

function Details({
  item: s,
  value: o,
  workspace,
  change,
}: {
  item: Service;
  value: Override;
  workspace: string;
  change: (p: Partial<Override>) => void;
}) {
  const { data } = useEnvironment(workspace);
  return (
    <div className="override-details">
      <div>
        <small>Environment overrides for {s.name}</small>
        <VariableList
          label={"Overrides for " + s.name}
          workspace={workspace}
          variables={o.variables}
          secrets={data?.secrets ?? []}
          change={async (variables) => change({ variables })}
        />
      </div>
      <div className="flow-stack">
        <label>
          Dependents wait until
          <select
            value={o.startup_condition}
            onChange={(e) => change({ startup_condition: e.target.value })}
          >
            <option value="">Saved condition</option>
            <option value="running">Running</option>
            <option value="ready">Ready</option>
          </select>
        </label>
        {s.endpoints.map((ep) => {
          const own = o.endpoints.find((x) => x.endpoint_id === ep.id);
          const set = (p: { host?: string; port?: number }) =>
            change({
              endpoints: [
                ...o.endpoints.filter((x) => x.endpoint_id !== ep.id),
                {
                  endpoint_id: ep.id!,
                  host: own?.host ?? ep.host,
                  port: own?.port ?? ep.port,
                  ...p,
                },
              ],
            });
          return (
            <div className="sp-row endpoint-override" key={ep.id}>
              <label className="grow">
                {ep.name} host
                <input
                  className="mono"
                  value={own?.host ?? ep.host}
                  onChange={(e) => set({ host: e.target.value })}
                />
              </label>
              <label>
                Port
                <input
                  className="mono"
                  type="number"
                  value={own?.port ?? ep.port}
                  onChange={(e) => set({ port: Number(e.target.value) })}
                />
              </label>
              {own && (
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    change({
                      endpoints: o.endpoints.filter(
                        (x) => x.endpoint_id !== ep.id,
                      ),
                    })
                  }
                >
                  Reset
                </Button>
              )}
            </div>
          );
        })}
        {!!s.endpoints.length && (
          <small>
            Endpoints tell StackPilot where to check. They do not change where
            the application listens.
          </small>
        )}
      </div>
    </div>
  );
}

export function Editor({
  workspace,
  items,
  profile,
  close,
  saved,
}: {
  workspace: string;
  items: Service[];
  profile?: Profile;
  close: () => void;
  saved: (p: Profile, preview: boolean) => void;
}) {
  const [form, setForm] = useState({
    name: profile?.name ?? "",
    description: profile?.description ?? "",
    icon: profile?.icon ?? "layers",
    color: profile?.color ?? palette[0],
    is_default: profile?.is_default ?? false,
    remote_environment_id: profile?.remote_environment_id ?? "",
    variables: profile?.variables ?? [],
  });
  const [overrides, setOverrides] = useState<Record<string, Override>>(() =>
    Object.fromEntries((profile?.services ?? []).map((o) => [o.service_id, o])),
  );
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("");
  const [open, toggle] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError>();
  const { data: scope } = useEnvironment(workspace);
  const { data: graph } = useQuery({
    queryKey: ["flow", workspace, "graph"],
    queryFn: () =>
      request<{ dependencies: Edge[] }>("workspaces/" + workspace + "/graph"),
  });
  const { data: remotes } = useRemote(workspace);
  const environments = remotes?.environments ?? [];
  const environment = environments.find(
    (e) => e.id === form.remote_environment_id,
  );
  const get = (id: string) => overrides[id] ?? inherited(id);
  // Explains why a remote service cannot be used in this profile yet.
  const gap = (s: Service) => {
    if ((get(s.id).execution_mode || s.execution_mode) !== "remote") return "";
    if (!environment) return "Select a remote environment";
    const own = environment.endpoints.filter(
      (e) => e.service_id === s.id && e.enabled,
    );
    return !own.length
      ? "No endpoint in " + environment.name
      : own.some((e) => !e.approved)
        ? "Endpoint needs review"
        : "";
  };
  const patch = (id: string, p: Partial<Override>) =>
    setOverrides((all) => ({
      ...all,
      [id]: { ...(all[id] ?? inherited(id)), ...p },
    }));
  const plan = resolve(overrides, items, graph?.dependencies ?? []);
  const name = (id: string) => items.find((s) => s.id === id)?.name ?? id;
  const visible = items.filter(
    (s) =>
      (!category || s.category === category) &&
      s.name.toLowerCase().includes(search.trim().toLowerCase()),
  );
  const mark = (value: Participation) =>
    setOverrides((all) => ({
      ...all,
      ...Object.fromEntries(
        visible
          .filter((s) => value === "root" || get(s.id).participation === "root")
          .map((s) => [
            s.id,
            { ...(all[s.id] ?? inherited(s.id)), participation: value },
          ]),
      ),
    }));
  // Applies one mode to every listed service that supports it.
  const switchAll = (mode: string) =>
    setOverrides((all) => ({
      ...all,
      ...Object.fromEntries(
        visible
          .filter((s) => !mode || supported(s, true).includes(mode))
          .map((s) => [
            s.id,
            {
              ...(all[s.id] ?? inherited(s.id)),
              execution_mode: mode === s.execution_mode ? "" : mode,
            },
          ]),
      ),
    }));
  async function submit(preview: boolean) {
    setBusy(true);
    setError(undefined);
    const body = {
      ...form,
      services: items.map((s) => get(s.id)).filter(changed),
    };
    try {
      saved(
        profile
          ? await profiles.update(profile.id, body)
          : await profiles.create(workspace, body),
        preview,
      );
    } catch (e) {
      setError(e as ApiError);
    } finally {
      setBusy(false);
    }
  }
  const fields = error?.fields ?? {};
  const other = Object.entries(fields)
    .filter(
      ([k]) => !["name", "description", "remote_environment_id"].includes(k),
    )
    .map(([, v]) => v);
  return (
    <Modal
      title={profile ? "Edit profile" : "New profile"}
      kind="profile-editor"
      close={close}
      busy={busy}
    >
      <div className="sp-body">
        <div className="sp-pair">
          <label>
            Name
            <input
              autoFocus={!profile}
              placeholder="Backend Development"
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
            <Problem text={fields.name} />
          </label>
          <label>
            Description
            <input
              value={form.description}
              onChange={(e) =>
                setForm({ ...form, description: e.target.value })
              }
            />
            <Problem text={fields.description} />
          </label>
        </div>
        <div className="sp-row flex-wrap">
          <select
            aria-label="Icon"
            className="narrow"
            value={form.icon}
            onChange={(e) => setForm({ ...form, icon: e.target.value })}
          >
            {Object.keys(icons).map((k) => (
              <option key={k}>{k}</option>
            ))}
          </select>
          <div className="choices colors">
            {palette.map((c) => (
              <button
                type="button"
                key={c}
                aria-label={c}
                aria-pressed={form.color === c}
                onClick={() => setForm({ ...form, color: c })}
              >
                <span style={{ background: c }} />
              </button>
            ))}
          </div>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={form.is_default}
              onChange={(e) =>
                setForm({ ...form, is_default: e.target.checked })
              }
            />
            Default profile
          </label>
        </div>
        <label>
          Remote environment
          <select
            value={form.remote_environment_id}
            onChange={(e) =>
              setForm({ ...form, remote_environment_id: e.target.value })
            }
          >
            <option value="">None</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
          <Problem text={fields.remote_environment_id} />
        </label>
        <details>
          <summary>
            Profile environment · {form.variables.length} variables
          </summary>
          <VariableList
            label="Profile variables"
            workspace={workspace}
            variables={form.variables}
            secrets={scope?.secrets ?? []}
            change={async (variables) => setForm((f) => ({ ...f, variables }))}
          />
        </details>
        <div className="service-toolbar">
          <div className="search">
            <Search />
            <input
              type="search"
              aria-label="Search profile services"
              placeholder="Search services..."
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
          <select
            aria-label="Filter profile services by category"
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            <option value="">All categories</option>
            <Options values={categories} />
          </select>
          <Button
            type="button"
            size="sm"
            variant="ghost"
            className="text-button"
            onClick={() => mark("root")}
          >
            Select all as roots
          </Button>
          <Button
            type="button"
            size="sm"
            variant="ghost"
            className="text-button"
            onClick={() => mark("inherit")}
          >
            Clear roots
          </Button>
          <select
            aria-label="Set mode of listed services"
            value=""
            onChange={(e) =>
              switchAll(e.target.value === "saved" ? "" : e.target.value)
            }
          >
            <option value="">Set listed to…</option>
            <option value="local">Local</option>
            <option value="remote">Remote</option>
            <option value="saved">Saved mode</option>
          </select>
        </div>
        <div className="service-table profile-services">
          <table aria-label="Profile services">
            <thead>
              <tr>
                <th>Service</th>
                <th>Category</th>
                <th>Participation</th>
                <th>Mode</th>
                <th>Overrides</th>
                <th>Dependencies</th>
                <th>
                  <span className="sr-only">Details</span>
                </th>
              </tr>
            </thead>
            {visible.map((s) => {
              const o = get(s.id);
              const links = (graph?.dependencies ?? []).filter(
                (e) =>
                  e.source_service_id === s.id &&
                  e.enabled &&
                  e.relationship_type !== "informational",
              );
              const count = o.variables.length + o.endpoints.length;
              return (
                <tbody key={s.id}>
                  <tr>
                    <td>
                      <span className="service-name">
                        <Badge item={s} />
                        <span className="truncate" title={s.name}>
                          {s.name}
                        </span>
                      </span>
                    </td>
                    <td>{categories[s.category]}</td>
                    <td>
                      <select
                        aria-label={"Participation of " + s.name}
                        value={o.participation}
                        onChange={(e) =>
                          patch(s.id, {
                            participation: e.target.value as Participation,
                          })
                        }
                      >
                        <Options values={participation} />
                      </select>
                      {plan.dependencies.includes(s.id) && (
                        <small className="tag">Dependency</small>
                      )}
                    </td>
                    <td>
                      <select
                        aria-label={"Mode of " + s.name}
                        value={o.execution_mode}
                        onChange={(e) =>
                          patch(s.id, { execution_mode: e.target.value })
                        }
                      >
                        <option value="">
                          {modes[s.execution_mode]} (saved)
                        </option>
                        {Object.entries(modes)
                          .filter(
                            ([k]) =>
                              k !== s.execution_mode &&
                              supported(s, true).includes(k),
                          )
                          .map(([k, label]) => (
                            <option key={k} value={k}>
                              {label}
                            </option>
                          ))}
                      </select>
                      {gap(s) && (
                        <small className="block flow-checking">{gap(s)}</small>
                      )}
                    </td>
                    <td>{count || "None"}</td>
                    <td
                      title={links
                        .map((e) => name(e.target_service_id))
                        .join(", ")}
                    >
                      {links.length || "None"}
                    </td>
                    <td>
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        aria-expanded={open === s.id}
                        aria-label={"Overrides of " + s.name}
                        onClick={() => toggle(open === s.id ? "" : s.id)}
                      >
                        <ChevronDown />
                      </Button>
                    </td>
                  </tr>
                  {open === s.id && (
                    <tr>
                      <td colSpan={7}>
                        <Details
                          item={s}
                          value={o}
                          workspace={workspace}
                          change={(p) => patch(s.id, p)}
                        />
                      </td>
                    </tr>
                  )}
                </tbody>
              );
            })}
          </table>
        </div>
        <p role="status" aria-label="Startup preview">
          <strong>{plan.roots.length}</strong>{" "}
          {plan.roots.length === 1 ? "root" : "roots"}
          {plan.dependencies.length > 0 &&
            " · Also starts or checks " +
              plan.dependencies.map(name).join(", ")}
        </p>
        {plan.conflicts.map((c) => (
          <p className="sp-warning blocking" key={c}>
            {c}
          </p>
        ))}
        {other.map((m, i) => (
          <p className="red" role="alert" key={i}>
            {m}
          </p>
        ))}
        {error && !Object.keys(fields).length && (
          <p className="red" role="alert">
            {error.message}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        <Button variant="outline" disabled={busy} onClick={() => submit(true)}>
          Save and preview
        </Button>
        <Button disabled={busy} onClick={() => submit(false)}>
          Save profile
        </Button>
      </footer>
    </Modal>
  );
}
