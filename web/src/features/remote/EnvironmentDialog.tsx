import { useState } from "react";
import { Button } from "../../components/ui/button";
import type { ApiError } from "../../services/api";
import { Problem } from "../environment/Variables";
import { Modal } from "../services/common";
import { remote, useRemoteRefresh, type RemoteEnvironment } from "./api";
import "../environment/environment.css";

const palette = ["#38BDF8", "#F5AC54", "#4DCE96", "#F174B5", "#818CF8"];
export function EnvironmentDialog({
  workspace,
  item,
  first = false,
  close,
}: {
  workspace: string;
  item?: RemoteEnvironment;
  first?: boolean;
  close: (saved?: RemoteEnvironment) => void;
}) {
  const [form, set] = useState({
    name: item?.name ?? "",
    description: item?.description ?? "",
    color: item?.color ?? palette[0],
    is_default: item?.is_default ?? first,
    ca_certificates: item?.ca_certificates ?? "",
  });
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const refresh = useRemoteRefresh(workspace);
  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      const saved = item
        ? await remote.update(item.id, form)
        : await remote.create(workspace, form);
      await refresh();
      close(saved);
    } catch (e) {
      setError(e as ApiError);
      setBusy(false);
    }
  }
  const errors = error?.fields ?? {};
  return (
    <Modal
      title={item ? "Edit remote environment" : "New remote environment"}
      kind="stacked"
      close={() => close()}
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
          <label>
            Name
            <input
              autoFocus
              placeholder="Staging"
              value={form.name}
              onChange={(e) => set({ ...form, name: e.target.value })}
            />
            <Problem text={errors.name} />
          </label>
          <label>
            Description
            <input
              value={form.description}
              onChange={(e) => set({ ...form, description: e.target.value })}
            />
            <Problem text={errors.description} />
          </label>
          <div className="choices colors">
            {palette.map((c) => (
              <button
                type="button"
                key={c}
                aria-label={c}
                aria-pressed={form.color === c}
                onClick={() => set({ ...form, color: c })}
              >
                <span style={{ background: c }} />
              </button>
            ))}
          </div>
          <label className="sp-check">
            <input
              type="checkbox"
              checked={form.is_default}
              onChange={(e) => set({ ...form, is_default: e.target.checked })}
            />
            Default for the base workspace
          </label>
          <details open={!!form.ca_certificates}>
            <summary>Development CA certificates</summary>
            <label>
              Certificates (PEM)
              <textarea
                className="mono"
                rows={5}
                spellCheck={false}
                value={form.ca_certificates}
                placeholder="-----BEGIN CERTIFICATE-----"
                onChange={(e) =>
                  set({ ...form, ca_certificates: e.target.value })
                }
              />
              <small>
                Trusted only for checks in this environment. Certificates are
                always verified. Applications need their own trust settings.
              </small>
              <Problem text={errors.ca_certificates} />
            </label>
          </details>
          {error && !Object.keys(errors).length && (
            <Problem text={error.message} />
          )}
        </div>
        <footer>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => close()}
          >
            Cancel
          </Button>
          <Button disabled={busy}>Save environment</Button>
        </footer>
      </form>
    </Modal>
  );
}
