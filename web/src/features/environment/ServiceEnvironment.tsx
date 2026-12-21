import { useState } from "react";
import { X } from "lucide-react";
import { Button } from "../../components/ui/button";
import type { Service } from "../services/model";
import {
  blank,
  environment,
  replace,
  sources,
  useChange,
  useEffective,
  useServiceScope,
  type Entry,
  type Problem,
  type Variable,
} from "./api";
import {
  Problem as FieldProblem,
  VariableDialog,
  VariableList,
} from "./Variables";
import "./environment.css";

export const shown = (e: {
  value: string | null;
  sensitive: boolean;
  status?: string;
}) =>
  e.status === "missing"
    ? "Not set"
    : e.status === "unresolved"
      ? "Unresolved"
      : e.sensitive || e.value === null
        ? "••••••••"
        : e.value || "Empty";

export function Problems({ items }: { items: Problem[] }) {
  return items.map((p, i) => (
    <p key={i} className={p.blocking ? "sp-warning blocking" : "sp-warning"}>
      <span>
        {p.key && <code>{p.key}</code>} {p.message}
        {p.action && <small className="block">{p.action}</small>}
      </span>
    </p>
  ));
}
export function EntryLine({
  e,
  children,
}: {
  e: Entry;
  children?: React.ReactNode;
}) {
  return (
    <div className="variable-line">
      <code>{e.key}</code>
      <code className="truncate" title={shown(e)}>
        {shown(e)}
      </code>
      <small title={e.detail}>{sources[e.source]}</small>
      {children}
    </div>
  );
}

export function ServiceEnvironment({ item }: { item: Service }) {
  const id = item.workspace_id;
  const { data: scope, error } = useServiceScope(id, item.id);
  const { data: effective } = useEffective(id, item.id);
  const [override, setOverride] = useState<Variable>();
  const [run, setRun] = useState({ key: "", value: "" });
  const save = useChange(id, (list: Variable[]) =>
    environment.saveService(item.id, list, scope?.revision),
  );
  const runtime = useChange(id, (values: Record<string, string | null>) =>
    environment.runtime(item.id, values),
  );
  if (error) return <p className="red">{error.message}</p>;
  if (!scope || !effective) return <p role="status">Loading environment…</p>;
  const inherited = effective.variables.filter((e) =>
    ["workspace", "environment_file", "profile"].includes(e.source),
  );
  function add() {
    runtime.mutate(
      { [run.key.trim()]: run.value },
      { onSuccess: () => setRun({ key: "", value: "" }) },
    );
  }
  return (
    <>
      {effective.note && <p className="sp-warning">{effective.note}</p>}
      <Problems items={effective.problems} />
      <h3>Defined for this service</h3>
      <VariableList
        label="Service variables"
        workspace={id}
        variables={scope.variables}
        secrets={scope.secrets}
        change={save.mutateAsync}
      />
      <h3>Inherited</h3>
      <div className="variables">
        {!inherited.length && (
          <p>Nothing from the workspace, files or profile</p>
        )}
        {inherited.map((e) => (
          <EntryLine key={e.key} e={e}>
            <Button
              size="sm"
              variant="ghost"
              aria-label={"Override " + e.key}
              onClick={() =>
                setOverride({ ...blank, key: e.key, value: e.value ?? "" })
              }
            >
              Override
            </Button>
          </EntryLine>
        ))}
        {!!effective.files.length &&
          effective.files.map((f) => (
            <small key={f.path}>
              <code>{f.path}</code> · {f.state.replaceAll("_", " ")}
              {f.state === "loaded" &&
                " · " +
                  f.variables +
                  (f.variables === 1 ? " variable" : " variables")}
              {f.required && " · Required"}
            </small>
          ))}
      </div>
      {effective.eligible && (
        <>
          <h3>Runtime overrides</h3>
          <div className="variables">
            <small>
              Highest precedence. Kept in memory until StackPilot stops.
            </small>
            {scope.runtime.map((e) => (
              <EntryLine key={e.key} e={e}>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={"Remove runtime override " + e.key}
                  onClick={() => runtime.mutate({ [e.key]: null })}
                >
                  <X />
                </Button>
              </EntryLine>
            ))}
            <div className="sp-row">
              <input
                className="mono"
                aria-label="Runtime key"
                placeholder="KEY"
                value={run.key}
                onChange={(e) => setRun({ ...run, key: e.target.value })}
              />
              <input
                className="mono"
                aria-label="Runtime value"
                placeholder="Value"
                value={run.value}
                onChange={(e) => setRun({ ...run, value: e.target.value })}
              />
              <Button
                size="sm"
                variant="outline"
                disabled={!run.key.trim() || runtime.isPending}
                onClick={add}
              >
                Set
              </Button>
            </div>
            <FieldProblem text={runtime.error?.message} />
          </div>
          <details>
            <summary>
              Effective environment · {effective.variables.length} visible
              {effective.inherited_system_count > 0 &&
                " · " +
                  effective.inherited_system_count +
                  " more inherited from the system"}
            </summary>
            <div className="variables">
              {effective.variables.map((e) => (
                <EntryLine key={e.key} e={e} />
              ))}
            </div>
          </details>
        </>
      )}
      {override && (
        <VariableDialog
          workspace={id}
          initial={override}
          secrets={scope.secrets}
          save={(next) =>
            save.mutateAsync(replace(scope.variables, next, next.key))
          }
          close={() => setOverride(undefined)}
        />
      )}
    </>
  );
}
