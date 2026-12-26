import { useId, useState } from "react";
import { Copy } from "lucide-react";
import { Button } from "../../components/ui/button";
import type { ApiError } from "../../services/api";
import {
  blank,
  environment,
  replace,
  useServiceScope,
} from "../environment/api";
import { Problem } from "../environment/Variables";
import { Modal, useCopy } from "../services/common";
import type { Service } from "../services/model";
import {
  clientExposed,
  formatsOf,
  primary,
  reference,
  suggestKeys,
  useRemoteRefresh,
  type Connection,
  type Mapping,
  type Resolved,
} from "./api";

const fieldOf = (e: Resolved | undefined, field: string) =>
  e &&
  ({
    url: e.url,
    address: e.address,
    host: e.host,
    port: String(e.port),
    protocol: e.protocol,
    path: e.base_path,
  }[field] ??
    "");

// A mapping is an ordinary service variable that holds a service reference.
export function MappingDialog({
  consumer,
  connections,
  initial,
  close,
}: {
  consumer: Service;
  connections: Connection[];
  initial?: Mapping;
  close: () => void;
}) {
  const workspace = consumer.workspace_id;
  const { data: scope } = useServiceScope(workspace, consumer.id);
  const refresh = useRemoteRefresh(workspace);
  const copy = useCopy();
  const suggestions = useId();
  const targets = connections.filter((c) => c.service_id !== consumer.id);
  const [form, set] = useState({
    target: initial?.target_service_id ?? "",
    endpoint: initial?.target_endpoint_key ?? "",
    field: initial?.field ?? "url",
    key: initial?.key ?? "",
  });
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const target = targets.find((c) => c.service_id === form.target);
  const endpoint = !target?.endpoints.length
    ? undefined
    : form.endpoint
      ? target.endpoints.find((e) => e.endpoint_key === form.endpoint)
      : primary(target.endpoints);
  const formats = formatsOf(endpoint?.protocol ?? "https");
  const field = formats[form.field] ? form.field : "address";
  const text = target && reference(target.service_key, form.endpoint, field);
  const value = fieldOf(endpoint, field);
  const keys = target ? suggestKeys(consumer, target.service_key, field) : [];
  const taken =
    form.key.trim() !== initial?.key &&
    scope?.variables.some((v) => v.key === form.key.trim());
  async function save() {
    if (!text || !scope) return;
    setBusy(true);
    setError(undefined);
    const key = form.key.trim();
    const previous = scope.variables.find(
      (v) => v.key === (initial?.key ?? key),
    );
    try {
      await environment.saveService(
        consumer.id,
        replace(
          scope.variables,
          {
            ...blank,
            ...previous,
            key,
            type: "interpolated",
            value: text,
            secret_id: undefined,
          },
          previous?.key,
        ),
        scope.revision,
      );
      await refresh();
      close();
    } catch (e) {
      setError(e as ApiError);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={initial ? "Edit mapping" : "Add mapping"}
      kind="stacked"
      close={close}
      busy={busy}
    >
      <form
        className="contents"
        onSubmit={(e) => {
          e.preventDefault();
          e.stopPropagation();
          void save();
        }}
      >
        <div className="sp-body">
          <div className="sp-pair">
            <label>
              Target service
              <select
                value={form.target}
                onChange={(e) =>
                  set({ ...form, target: e.target.value, endpoint: "" })
                }
              >
                <option value="">Choose</option>
                {targets.map((c) => (
                  <option key={c.service_id} value={c.service_id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Target endpoint
              <select
                value={form.endpoint}
                disabled={!target}
                onChange={(e) => set({ ...form, endpoint: e.target.value })}
              >
                <option value="">Primary endpoint</option>
                {form.endpoint && !endpoint && (
                  <option value={form.endpoint}>
                    {form.endpoint} (not defined)
                  </option>
                )}
                {target?.endpoints.map((e) => (
                  <option key={e.endpoint_id} value={e.endpoint_key}>
                    {e.name}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Value format
              <select
                value={field}
                onChange={(e) => set({ ...form, field: e.target.value })}
              >
                {Object.entries(formats).map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Environment variable
              <input
                className="mono"
                list={suggestions}
                spellCheck={false}
                placeholder={keys[0]}
                value={form.key}
                onChange={(e) => set({ ...form, key: e.target.value })}
              />
              <datalist id={suggestions}>
                {keys.map((k) => (
                  <option key={k} value={k} />
                ))}
              </datalist>
            </label>
          </div>
          {keys.length > 0 && !form.key && (
            <div>
              <small>
                Suggestions only. Use the name that {consumer.name} reads.
              </small>
              <div className="chips">
                {keys.map((k) => (
                  <button
                    type="button"
                    className="mono"
                    key={k}
                    onClick={() => set({ ...form, key: k })}
                  >
                    {k}
                  </button>
                ))}
              </div>
            </div>
          )}
          {text && (
            <div className="review">
              <div>
                <span>Reference</span>
                <div className="sp-row">
                  <code>{text}</code>
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    aria-label="Copy reference"
                    onClick={() => copy(text)}
                  >
                    <Copy />
                  </Button>
                </div>
              </div>
              <div>
                <span>Resolves to</span>
                <code aria-label="Resolved value">
                  {endpoint ? value || "Empty" : "Unresolved"}
                </code>
              </div>
            </div>
          )}
          {target && !endpoint && (
            <p className="sp-warning">
              {target.problems[0] ??
                target.name + " has no matching endpoint in its current mode."}
            </p>
          )}
          {taken && (
            <p className="sp-warning">
              {form.key.trim()} already exists for {consumer.name}. Saving
              replaces its value.
            </p>
          )}
          {clientExposed(form.key.trim()) && (
            <p className="sp-warning">
              Every browser user can read {form.key.trim()}. Never put
              credentials in it. Restart the development server to apply a new
              value.
            </p>
          )}
          {error && (
            <Problem
              text={Object.values(error.fields ?? {})[0] ?? error.message}
            />
          )}
        </div>
        <footer>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={close}
          >
            Cancel
          </Button>
          <Button disabled={busy || !text || !form.key.trim() || !scope}>
            Save mapping
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
