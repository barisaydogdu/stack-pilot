import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Copy,
  Download,
  FileInput,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  SearchCode,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { Button } from "../../components/ui/button";
import type { Workspace } from "../../types/workspace";
import { ExportDialog } from "../portable/ExportDialog";
import { useProfiles } from "../profiles/api";
import { Modal, useCopy } from "../services/common";
import { services } from "../services/model";
import { useActions } from "../workspaces/actions";
import { WorkspacePage } from "../workspaces/WorkspacePage";
import {
  classify,
  environment,
  replace,
  sources,
  useEnvironment,
  useOverview,
  useRefresh,
  type Scope,
  type ServiceOverview,
  type Variable,
} from "./api";
import { ImportFile } from "./ImportFile";
import { collect, filters, select, type Filter, type Row } from "./rows";
import { Secrets } from "./Secrets";
import { Problems, shown } from "./ServiceEnvironment";
import { describe, VariableDialog } from "./Variables";
import "../orchestration/flow.css";
import "../services/services.css";
import "./environment.css";

const columns = {
  key: "Key",
  value: "Value",
  label: "Scope",
  status: "Status",
};
type Column = keyof typeof columns;
const labels: Record<Row["status"], string> = {
  ok: "Set",
  empty: "Empty",
  missing: "Missing",
  unresolved: "Unresolved",
  disabled: "Disabled",
};

function Inspect({
  name,
  overview,
  close,
}: {
  name: string;
  overview: ServiceOverview[];
  close: () => void;
}) {
  const found = overview.flatMap((o) => {
    const entry = o.environment?.variables.find((e) => e.key === name);
    return entry ? [{ o, entry }] : [];
  });
  return (
    <Modal title={"Sources of " + name} close={close}>
      <div className="sp-body">
        {!found.length && <p>No local service receives this variable.</p>}
        {found.map(({ o, entry }) => (
          <div className="flow-card" key={o.service_id}>
            <strong>{o.name}</strong>
            <div className="variable-line">
              <small>{sources[entry.source]}</small>
              <code className="truncate" title={shown(entry)}>
                {shown(entry)}
              </code>
              <small>{entry.detail && entry.detail + " · "}Effective</small>
            </div>
            {[...entry.history].reverse().map((h, i) => (
              <div className="variable-line muted" key={i}>
                <small>{sources[h.source]}</small>
                <code className="truncate" title={h.value ?? undefined}>
                  {h.masked ? "••••••••" : (h.value ?? "Not set")}
                </code>
                <small>{h.detail}</small>
              </div>
            ))}
          </div>
        ))}
      </div>
    </Modal>
  );
}

function ValueCell({
  row,
  scope,
  save,
}: {
  row: Row;
  scope: Scope;
  save: (v: Variable) => Promise<unknown>;
}) {
  const [draft, setDraft] = useState<string>();
  const [error, setError] = useState("");
  const v = row.definition;
  const editable =
    v && v.type !== "secret" && ["workspace", "service"].includes(row.source);
  const text =
    v && ["workspace", "service"].includes(row.source)
      ? describe(v, scope.secrets)
      : shown({ value: row.value, sensitive: row.masked, status: row.status });
  if (!editable || draft === undefined)
    return editable ? (
      <button
        className="value"
        title={text}
        aria-label={"Edit value of " + row.key + " in " + row.label}
        onClick={() => setDraft(v.value ?? "")}
      >
        <code className="truncate">{text}</code>
      </button>
    ) : (
      <code className="truncate block" title={text}>
        {text}
      </code>
    );
  async function commit() {
    if (draft === v!.value) return setDraft(undefined);
    try {
      await save({ ...v!, value: draft!, type: classify(draft!) });
      setDraft(undefined);
      setError("");
    } catch (e) {
      const fields = (e as { fields?: Record<string, string> }).fields;
      setError(Object.values(fields ?? {})[0] ?? (e as Error).message);
    }
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void commit();
      }}
    >
      <input
        autoFocus
        className="mono"
        aria-label={"Value of " + row.key}
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            setDraft(undefined);
            setError("");
          }
        }}
      />
      {error && (
        <small className="red block" role="alert">
          {error}
        </small>
      )}
    </form>
  );
}

function Environment({ item }: { item: Workspace }) {
  const id = item.id;
  const [profile, setProfile] = useState("");
  const { data: scope, error } = useEnvironment(id);
  const { data: overview = [], error: failed } = useOverview(id, profile);
  const { data: profiles } = useProfiles(id);
  const { data: items = [] } = useQuery({
    queryKey: ["services", id],
    queryFn: ({ signal }) => services.list(id, signal),
  });
  const refresh = useRefresh(id);
  const { notify } = useActions();
  const copy = useCopy();
  const [filter, setFilter] = useState<Filter>("all");
  const [search, setSearch] = useState("");
  const [sort, setSort] = useState<Column>("key");
  const [desc, reverse] = useState(false);
  const [dialog, show] = useState<"add" | "import" | "secrets" | "export">();
  const [editing, edit] = useState<Row>();
  const [inspecting, inspect] = useState("");
  const [checked, setChecked] = useState(false);
  if (error ?? failed)
    return (
      <p className="red" role="alert">
        {(error ?? failed)!.message}
      </p>
    );
  if (!scope) return <p role="status">Loading environment…</p>;
  const current = scope;
  const all = collect(scope, overview, scope.secrets);
  const rows = select(all, filter, search).sort(
    (a, b) =>
      (desc ? -1 : 1) *
      (String(a[sort] ?? "").localeCompare(String(b[sort] ?? "")) ||
        a.key.localeCompare(b.key)),
  );
  const waiting = overview.filter((o) => o.restart_required);
  const broken = overview.filter((o) =>
    o.environment?.problems.some((p) => p.blocking),
  );
  // Change one variable inside the freshest list of its scope.
  async function put(
    owner: string,
    change: (list: Variable[]) => Variable[],
  ): Promise<void> {
    if (owner) {
      const o = overview.find((x) => x.service_id === owner)!;
      await environment.saveService(owner, change(o.definitions), o.revision);
    } else
      await environment.save(id, change(current.variables), current.revision);
    await refresh();
  }
  const attempt = (work: Promise<void>, message: string) =>
    work.then(
      () => notify(message),
      (e) => notify(e.message),
    );
  function order(key: Column) {
    reverse(sort === key && !desc);
    setSort(key);
  }
  const names = overview.map((o) => ({ id: o.service_id, name: o.name }));
  return (
    <section className="service-panel environment-page">
      <div className="service-toolbar">
        <div className="search">
          <Search />
          <input
            type="search"
            aria-label="Search variables"
            placeholder="Search variables..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        <div className="segmented" role="group" aria-label="Filter variables">
          {Object.entries(filters).map(([k, label]) => (
            <button
              key={k}
              aria-pressed={filter === k}
              onClick={() => setFilter(k as Filter)}
            >
              {label}
              {(k === "missing" || k === "overridden") &&
                " " + select(all, k, "").length}
            </button>
          ))}
        </div>
        <select
          aria-label="Resolve for profile"
          value={profile}
          onChange={(e) => setProfile(e.target.value)}
        >
          <option value="">Applied configuration</option>
          <option value="base">Base workspace</option>
          {profiles?.profiles.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <div className="sp-row ml-auto environment-actions">
          <Button
            size="icon"
            variant="outline"
            title="Refresh"
            aria-label="Refresh environment"
            onClick={() => void refresh()}
          >
            <RefreshCw />
          </Button>
          <Button
            size="icon"
            variant="outline"
            title="Validate"
            aria-label="Validate environment"
            onClick={async () => {
              await refresh();
              setChecked(true);
            }}
          >
            <ShieldCheck />
          </Button>
          <Button
            size="icon"
            variant="outline"
            title="Secrets"
            aria-label="Manage secrets"
            onClick={() => show("secrets")}
          >
            <KeyRound />
          </Button>
          <Button
            size="icon"
            variant="outline"
            title="Import .env"
            aria-label="Import .env"
            onClick={() => show("import")}
          >
            <FileInput />
          </Button>
          <Button
            size="icon"
            variant="outline"
            title="Export configuration"
            aria-label="Export configuration"
            onClick={() => show("export")}
          >
            <Download />
          </Button>
          <Button size="sm" onClick={() => show("add")}>
            <Plus />
            Add variable
          </Button>
        </div>
      </div>
      {waiting.length > 0 && (
        <p className="sp-warning" role="status">
          <span>
            Restart required:{" "}
            {waiting
              .map(
                (o) =>
                  o.name +
                  (o.changed_keys.length
                    ? " (" + o.changed_keys.join(", ") + ")"
                    : ""),
              )
              .join(", ")}
            . Running processes keep their old values until you restart them.
          </span>
        </p>
      )}
      {checked && (
        <div className="flow-card" role="status">
          <div className="sp-row justify-between">
            <strong>
              {broken.length
                ? broken.length + " services cannot start"
                : "All local services resolve"}
            </strong>
            <Button size="sm" variant="ghost" onClick={() => setChecked(false)}>
              Dismiss
            </Button>
          </div>
          {overview
            .filter((o) => o.environment?.problems.length)
            .map((o) => (
              <div key={o.service_id}>
                <strong>{o.name}</strong>
                <Problems items={o.environment!.problems} />
              </div>
            ))}
        </div>
      )}
      {rows.length ? (
        <div className="service-table variables-table">
          <table aria-label="Environment variables">
            <thead>
              <tr>
                {(Object.keys(columns) as Column[]).map((k) => (
                  <th
                    key={k}
                    className={"col-" + k}
                    aria-sort={
                      sort === k
                        ? desc
                          ? "descending"
                          : "ascending"
                        : undefined
                    }
                  >
                    <button onClick={() => order(k)}>
                      {columns[k]}
                      {sort === k && (desc ? " ↓" : " ↑")}
                    </button>
                  </th>
                ))}
                <th className="col-actions">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr
                  key={r.id}
                  className={r.status === "disabled" ? "muted" : ""}
                >
                  <td>
                    <code title={r.definition?.description || r.key}>
                      {r.key}
                    </code>
                    {r.required && <small className="tag">Required</small>}
                    {r.type === "secret" && (
                      <small className="tag">Secret</small>
                    )}
                  </td>
                  <td>
                    <ValueCell
                      row={r}
                      scope={scope}
                      save={(v) =>
                        put(r.owner, (list) => replace(list, v, r.key))
                      }
                    />
                  </td>
                  <td>
                    {r.label}
                    {r.owner && r.source !== "service" && (
                      <small className="block truncate" title={r.detail}>
                        {sources[r.source]}
                        {r.detail && " · " + r.detail}
                      </small>
                    )}
                  </td>
                  <td>
                    <span className={"variable-state " + r.status}>
                      {labels[r.status]}
                    </span>
                    {r.overrides.length > 0 && (
                      <small className="block">
                        Overrides{" "}
                        {[...new Set(r.overrides)]
                          .map((s) => sources[s].toLowerCase())
                          .join(", ")}
                      </small>
                    )}
                    {r.overriddenIn.length > 0 && (
                      <small
                        className="block truncate"
                        title={r.overriddenIn.join(", ")}
                      >
                        Overridden in {r.overriddenIn.join(", ")}
                      </small>
                    )}
                  </td>
                  <td>
                    <div className="sp-row justify-end">
                      {r.definition && (
                        <input
                          type="checkbox"
                          title={r.definition.enabled ? "Disable" : "Enable"}
                          aria-label={"Enable " + r.key + " in " + r.label}
                          checked={r.definition.enabled}
                          onChange={(e) =>
                            attempt(
                              put(r.owner, (list) =>
                                replace(
                                  list,
                                  {
                                    ...r.definition!,
                                    enabled: e.target.checked,
                                  },
                                  r.key,
                                ),
                              ),
                              "Variable updated",
                            )
                          }
                        />
                      )}
                      {!r.masked && r.value !== null && (
                        <Button
                          size="icon"
                          variant="ghost"
                          title="Copy value"
                          aria-label={"Copy " + r.key + " from " + r.label}
                          onClick={() => copy(r.value!)}
                        >
                          <Copy />
                        </Button>
                      )}
                      <Button
                        size="icon"
                        variant="ghost"
                        title="Inspect sources"
                        aria-label={"Inspect " + r.key + " in " + r.label}
                        onClick={() => inspect(r.key)}
                      >
                        <SearchCode />
                      </Button>
                      {r.definition && (
                        <>
                          <Button
                            size="icon"
                            variant="ghost"
                            title="Edit"
                            aria-label={"Edit " + r.key + " in " + r.label}
                            onClick={() => edit(r)}
                          >
                            <Pencil />
                          </Button>
                          <Button
                            size="icon"
                            variant="ghost"
                            title="Remove"
                            aria-label={"Remove " + r.key + " from " + r.label}
                            onClick={() =>
                              attempt(
                                put(r.owner, (list) =>
                                  list.filter((v) => v.key !== r.key),
                                ),
                                "Variable removed",
                              )
                            }
                          >
                            <Trash2 />
                          </Button>
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <section className="empty services">
          <h2>{all.length ? "No matching variables" : "No variables yet"}</h2>
          <p>
            {all.length
              ? "Change the filter or search."
              : "Add shared values here, or override them for one service."}
          </p>
          {!all.length && (
            <Button onClick={() => show("add")}>
              <Plus />
              Add variable
            </Button>
          )}
        </section>
      )}
      <label className="sp-row inheritance">
        System variables passed to local services
        <select
          value={scope.inheritance}
          onChange={(e) =>
            attempt(
              environment
                .inherit(id, e.target.value)
                .then(() => void refresh()),
              "Inheritance updated",
            )
          }
        >
          <option value="developer">All, without StackPilot settings</option>
          <option value="minimal">Toolchain and desktop only</option>
        </select>
      </label>
      {(dialog === "add" || editing) && (
        <VariableDialog
          workspace={id}
          initial={editing?.definition}
          scope={editing?.owner}
          scopes={editing ? undefined : names}
          secrets={scope.secrets}
          save={(v, owner) =>
            put(owner, (list) => replace(list, v, editing?.key))
          }
          close={() => {
            show(undefined);
            edit(undefined);
          }}
        />
      )}
      {dialog === "import" && (
        <ImportFile
          workspace={id}
          services={items.map((s) => ({
            id: s.id,
            name: s.name,
            files: s.environment_files,
          }))}
          close={() => show(undefined)}
        />
      )}
      {dialog === "secrets" && (
        <Secrets
          workspace={id}
          items={scope.secrets}
          close={() => show(undefined)}
        />
      )}
      {dialog === "export" && (
        <ExportDialog
          path={"workspaces/" + id + "/export"}
          close={() => show(undefined)}
        />
      )}
      {inspecting && (
        <Inspect
          name={inspecting}
          overview={overview}
          close={() => inspect("")}
        />
      )}
    </section>
  );
}
export default function EnvironmentPage({ id }: { id: string }) {
  return (
    <WorkspacePage id={id} active="environment">
      {(item) => <Environment item={item} />}
    </WorkspacePage>
  );
}
