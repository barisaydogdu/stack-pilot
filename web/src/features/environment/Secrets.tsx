import { useState } from "react";
import { ApiError } from "../../services/api";
import { Button } from "../../components/ui/button";
import { Modal } from "../services/common";
import { useActions } from "../workspaces/actions";
import {
  environment,
  storages,
  useRefresh,
  type Secret,
  type Storage,
} from "./api";
import { SecretFields, StorageNotice, useSecretDraft } from "./Variables";

const states = {
  stored: "Stored in keyring",
  available: "Available",
  missing: "Value missing",
  unavailable: "Keyring unavailable",
};
function SecretForm({
  workspace,
  item,
  done,
}: {
  workspace: string;
  item?: Secret;
  done: () => void;
}) {
  const draft = useSecretDraft(item?.name);
  const [error, setError] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const refresh = useRefresh(workspace);
  // Seed the editable fields once. A stored value is never part of them.
  const [seeded, seed] = useState(!item);
  if (!seeded && item) {
    seed(true);
    draft.patch({
      name: item.name,
      storage: item.storage as Storage,
      variable: item.variable,
    });
  }
  return (
    <form
      className="flow-card"
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        setError(undefined);
        try {
          if (item) await environment.updateSecret(item.id, draft.body());
          else await environment.createSecret(workspace, draft.body());
          await refresh();
          done();
        } catch (e) {
          setError(e as ApiError);
        } finally {
          draft.clear();
          setBusy(false);
        }
      }}
    >
      <SecretFields
        draft={draft}
        errors={error?.fields ?? {}}
        replacing={!!item}
      />
      {error && !error.fields && (
        <p className="red" role="alert">
          {error.message}
        </p>
      )}
      <div className="sp-row justify-end">
        <Button type="button" size="sm" variant="ghost" onClick={done}>
          Cancel
        </Button>
        <Button size="sm" disabled={busy}>
          Save secret
        </Button>
      </div>
    </form>
  );
}
export function Secrets({
  workspace,
  items,
  close,
}: {
  workspace: string;
  items: Secret[];
  close: () => void;
}) {
  const [editing, edit] = useState<string>();
  const { notify } = useActions();
  const refresh = useRefresh(workspace);
  const act = (work: Promise<string>) =>
    work.then(
      (message) => {
        notify(message);
        void refresh();
      },
      (e) => notify(e.message),
    );
  return (
    <Modal title="Workspace secrets" close={close}>
      <div className="sp-body">
        <p>
          Variables reference secrets by name. Values are write-only and never
          appear in exports, logs or this page.
        </p>
        <StorageNotice />
        {items.map((s) =>
          editing === s.id ? (
            <SecretForm
              key={s.id}
              workspace={workspace}
              item={s}
              done={() => edit(undefined)}
            />
          ) : (
            <div className="variable-line" key={s.id}>
              <code>{s.name}</code>
              <small className="grow">
                {storages[s.storage]}
                {s.variable && " · " + s.variable}
                {" · "}
                <span
                  className={
                    ["missing", "unavailable"].includes(s.status) ? "red" : ""
                  }
                >
                  {states[s.status]}
                </span>
                {s.used_by.length > 0 && " · Used by " + s.used_by.join(", ")}
              </small>
              <Button
                size="sm"
                variant="ghost"
                aria-label={"Test " + s.name}
                onClick={() =>
                  act(environment.verify(s.id).then((r) => r.message))
                }
              >
                Test
              </Button>
              <Button
                size="sm"
                variant="ghost"
                aria-label={"Replace " + s.name}
                onClick={() => edit(s.id)}
              >
                Replace
              </Button>
              <Button
                size="sm"
                variant="ghost"
                aria-label={"Delete " + s.name}
                onClick={() =>
                  act(
                    environment.removeSecret(s.id).then(() => "Secret deleted"),
                  )
                }
              >
                Delete
              </Button>
            </div>
          ),
        )}
        {!items.length && <p>No secrets configured</p>}
        {editing === "" ? (
          <SecretForm workspace={workspace} done={() => edit(undefined)} />
        ) : (
          <Button
            className="self-start"
            variant="outline"
            size="sm"
            onClick={() => edit("")}
          >
            Add secret
          </Button>
        )}
      </div>
    </Modal>
  );
}
