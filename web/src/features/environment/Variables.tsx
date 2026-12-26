import { useState } from "react";
import { KeyRound, Pencil, Plus, Trash2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { ApiError } from "../../services/api";
import { Modal } from "../services/common";
import { clientExposed } from "../remote/api";
import { useActions } from "../workspaces/actions";
import {
  blank,
  classify,
  environment,
  replace,
  storages,
  useStorage,
  type Secret,
  type Storage,
  type Variable,
} from "./api";

export function StorageNotice() {
  const { data } = useStorage();
  return data && !data.persistent ? (
    <p className="sp-warning">
      No system keyring is available. Session secrets are lost when StackPilot
      stops. Values are never saved as plain text.
    </p>
  ) : null;
}

export type SecretDraft = {
  name: string;
  storage: Storage;
  variable: string;
  value: string;
};
export function useSecretDraft(name = "") {
  const { data } = useStorage();
  const [draft, set] = useState<Partial<SecretDraft>>({});
  const value: SecretDraft = {
    name,
    storage: data?.persistent ? "keyring" : "session",
    variable: "",
    value: "",
    ...draft,
  };
  return {
    value,
    patch: (p: Partial<SecretDraft>) => set({ ...draft, ...p }),
    persistent: !!data?.persistent,
    // Only the reference survives a submission. The input is always cleared.
    body: () => ({
      name: value.name,
      storage: value.storage,
      variable: value.variable,
      ...(value.storage !== "environment" && value.value
        ? { value: value.value }
        : {}),
    }),
    clear: () => set({ ...draft, value: "" }),
  };
}
export function SecretFields({
  draft: { value: d, patch, persistent },
  errors,
  replacing = false,
}: {
  draft: ReturnType<typeof useSecretDraft>;
  errors: Record<string, string>;
  replacing?: boolean;
}) {
  return (
    <>
      <div className="sp-pair">
        <label>
          Secret name
          <input
            className="mono"
            value={d.name}
            onChange={(e) => patch({ name: e.target.value })}
          />
          <Problem text={errors.name} />
        </label>
        <label>
          Storage
          <select
            value={d.storage}
            onChange={(e) => patch({ storage: e.target.value as Storage })}
          >
            {Object.entries(storages).map(([k, label]) => (
              <option
                key={k}
                value={k}
                disabled={k === "keyring" && !persistent}
              >
                {label}
              </option>
            ))}
          </select>
          <Problem text={errors.storage} />
        </label>
      </div>
      {d.storage === "environment" ? (
        <label>
          Host variable
          <input
            className="mono"
            placeholder="SHOP_DB_PASSWORD"
            value={d.variable}
            onChange={(e) => patch({ variable: e.target.value })}
          />
          <Problem text={errors.variable} />
        </label>
      ) : (
        <label>
          {replacing ? "New value" : "Secret value"}
          <input
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={d.value}
            onChange={(e) => patch({ value: e.target.value })}
          />
          <small>Write-only. StackPilot never shows this value again.</small>
          <Problem text={errors.value} />
        </label>
      )}
      <StorageNotice />
    </>
  );
}
export function Problem({ text }: { text?: string }) {
  return text ? (
    <span className="red" role="alert">
      {text}
    </span>
  ) : null;
}

type Scopes = { id: string; name: string }[];
export function VariableDialog({
  workspace,
  initial,
  secrets,
  scopes,
  scope: first = "",
  save,
  close,
}: {
  workspace: string;
  initial?: Variable;
  secrets: Secret[];
  scopes?: Scopes;
  scope?: string;
  save: (next: Variable, scope: string) => Promise<unknown>;
  close: () => void;
}) {
  const [v, set] = useState<Variable>(initial ?? blank);
  const [secret, setSecret] = useState(initial?.type === "secret");
  const [scope, setScope] = useState(first);
  const draft = useSecretDraft(v.key);
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const creating = secret && !v.secret_id;
  // Fields arrive as variables.N.name or services.N.variables.N.name.
  const errors: Record<string, string> = {};
  for (const [k, text] of Object.entries(error?.fields ?? {}))
    errors[k.split(".").at(-1)!] = text;
  const flagged = !secret && errors.value?.includes("credential");
  const patch = (p: Partial<Variable>) => set({ ...v, ...p });
  async function submit() {
    setBusy(true);
    setError(undefined);
    try {
      let next: Variable = secret
        ? { ...v, type: "secret", value: null }
        : {
            ...v,
            type: v.value === null ? "plain" : classify(v.value),
            secret_id: undefined,
          };
      if (creating) {
        const made = await environment.createSecret(workspace, draft.body());
        next = { ...next, secret_id: made.id };
        // Keep the new reference if saving the variable fails afterwards.
        set(next);
      }
      await save(next, scope);
      close();
    } catch (e) {
      setError(e as ApiError);
    } finally {
      draft.clear();
      setBusy(false);
    }
  }
  return (
    <Modal
      title={initial ? "Edit variable" : "Add variable"}
      kind="stacked variable"
      close={close}
      busy={busy}
    >
      <form
        className="contents"
        onSubmit={(e) => {
          e.preventDefault();
          // A portal still bubbles React events to an outer form.
          e.stopPropagation();
          void submit();
        }}
      >
        <div className="sp-body">
          <div className="sp-pair">
            <label>
              Key
              <input
                className="mono"
                autoFocus={!initial}
                spellCheck={false}
                value={v.key}
                onChange={(e) => patch({ key: e.target.value })}
              />
              <Problem text={errors.key} />
            </label>
            {scopes ? (
              <label>
                Scope
                <select
                  value={scope}
                  onChange={(e) => setScope(e.target.value)}
                >
                  <option value="">Workspace</option>
                  {scopes.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </label>
            ) : (
              <label>
                Description
                <input
                  value={v.description}
                  onChange={(e) => patch({ description: e.target.value })}
                />
              </label>
            )}
          </div>
          <div className="segmented self-start" role="group" aria-label="Type">
            <button
              type="button"
              aria-pressed={!secret}
              onClick={() => setSecret(false)}
            >
              Value
            </button>
            <button
              type="button"
              aria-pressed={secret}
              onClick={() => setSecret(true)}
            >
              <KeyRound size={14} /> Secret
            </button>
          </div>
          {secret ? (
            <>
              <label>
                Secret reference
                <select
                  value={v.secret_id ?? ""}
                  onChange={(e) =>
                    patch({ secret_id: e.target.value || undefined })
                  }
                >
                  <option value="">Create a new secret</option>
                  {secrets.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name} · {storages[s.storage]}
                    </option>
                  ))}
                </select>
                <Problem text={errors.secret_id} />
              </label>
              {creating && <SecretFields draft={draft} errors={errors} />}
            </>
          ) : (
            <label>
              Value
              <textarea
                className="mono"
                rows={3}
                spellCheck={false}
                disabled={v.value === null}
                value={v.value ?? ""}
                placeholder="http://localhost:${PORT:-8080}"
                onChange={(e) =>
                  patch({ value: e.target.value, not_sensitive: false })
                }
              />
              <small>
                Use {"${NAME}"}, {"${NAME:-default}"} or {"${secret.NAME}"}.
                Write {"$${"} for a literal {"${"}.
              </small>
              <Problem text={errors.value} />
            </label>
          )}
          {clientExposed(v.key.trim()) && (
            <p className="sp-warning">
              Every browser user can read {v.key.trim()}. Do not use a secret
              here.
            </p>
          )}
          {flagged && (
            <div className="sp-row flex-wrap">
              <label className="sp-check">
                <input
                  type="checkbox"
                  checked={!!v.not_sensitive}
                  onChange={(e) => patch({ not_sensitive: e.target.checked })}
                />
                This value is not a credential
              </label>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => {
                  setSecret(true);
                  draft.patch({ value: v.value ?? "" });
                  patch({ value: null, secret_id: undefined });
                  setError(undefined);
                }}
              >
                Store as a secret
              </Button>
            </div>
          )}
          <div className="sp-row flex-wrap">
            <label className="sp-check">
              <input
                type="checkbox"
                checked={v.required}
                onChange={(e) => patch({ required: e.target.checked })}
              />
              Required
            </label>
            {!secret && (
              <label className="sp-check">
                <input
                  type="checkbox"
                  checked={v.value === null}
                  onChange={(e) =>
                    patch({ value: e.target.checked ? null : "" })
                  }
                />
                Declare without a value
              </label>
            )}
            <label className="sp-check">
              <input
                type="checkbox"
                checked={v.enabled}
                onChange={(e) => patch({ enabled: e.target.checked })}
              />
              Enabled
            </label>
          </div>
          {scopes && (
            <label>
              Description
              <input
                value={v.description}
                onChange={(e) => patch({ description: e.target.value })}
              />
            </label>
          )}
          {error && !Object.keys(errors).length && (
            <p className="red" role="alert">
              {error.message}
            </p>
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
          <Button disabled={busy}>Save variable</Button>
        </footer>
      </form>
    </Modal>
  );
}

export function describe(v: Variable, secrets: Secret[]) {
  if (v.type === "secret")
    return (
      "Secret · " +
      (secrets.find((s) => s.id === v.secret_id)?.name ?? "Unknown")
    );
  return v.value === null ? "Not set" : v.value === "" ? "Empty" : v.value;
}
// A compact editor for one scope. The caller decides when changes persist.
export function VariableList({
  workspace,
  variables,
  secrets,
  change,
  label,
}: {
  workspace: string;
  variables: Variable[];
  secrets: Secret[];
  change: (next: Variable[]) => Promise<unknown>;
  label: string;
}) {
  const [editing, edit] = useState<{ item?: Variable }>();
  const { notify } = useActions();
  return (
    <div className="variables" role="group" aria-label={label}>
      {variables.map((v) => (
        <div
          key={v.key}
          className={"variable-line" + (v.enabled ? "" : " muted")}
        >
          <code title={v.description}>{v.key}</code>
          <code className="truncate" title={describe(v, secrets)}>
            {describe(v, secrets)}
          </code>
          {v.required && <small>Required</small>}
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={"Edit " + v.key}
            onClick={() => edit({ item: v })}
          >
            <Pencil />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={"Remove " + v.key}
            onClick={() =>
              change(variables.filter((x) => x.key !== v.key)).catch((e) =>
                notify(e.message),
              )
            }
          >
            <Trash2 />
          </Button>
        </div>
      ))}
      {!variables.length && <p>None</p>}
      <Button
        type="button"
        size="sm"
        variant="outline"
        onClick={() => edit({})}
      >
        <Plus />
        Add variable
      </Button>
      {editing && (
        <VariableDialog
          workspace={workspace}
          initial={editing.item}
          secrets={secrets}
          save={(next) => change(replace(variables, next, editing.item?.key))}
          close={() => edit(undefined)}
        />
      )}
    </div>
  );
}
