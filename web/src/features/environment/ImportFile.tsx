import { useState } from "react";
import { Button } from "../../components/ui/button";
import { Modal } from "../services/common";
import { useActions } from "../workspaces/actions";
import {
  environment,
  storages,
  useRefresh,
  useStorage,
  type Parsed,
  type Source,
} from "./api";
import { StorageNotice } from "./Variables";

type Choice = {
  selected: boolean;
  as: "plain" | "secret";
  storage: "keyring" | "session";
  not_sensitive: boolean;
};
export function ImportFile({
  workspace,
  services,
  close,
}: {
  workspace: string;
  services: { id: string; name: string; files: string[] }[];
  close: () => void;
}) {
  const [text, setText] = useState("");
  const [file, setFile] = useState("");
  const [target, setTarget] = useState("");
  const [parsed, setParsed] = useState<Parsed>();
  const [choices, choose] = useState<Record<string, Choice>>({});
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const { data: storage } = useStorage();
  const refresh = useRefresh(workspace);
  const { notify } = useActions();
  const [owner, path] = file.split("\n");
  const source: Source = file ? { service_id: owner, path } : { content: text };
  async function attempt(work: () => Promise<void>) {
    setBusy(true);
    setProblem("");
    try {
      await work();
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const review = () =>
    attempt(async () => {
      const result = await environment.parse(workspace, source);
      setParsed(result);
      choose(
        Object.fromEntries(
          result.variables.map((v) => [
            v.key,
            {
              selected: true,
              as: v.sensitive ? "secret" : "plain",
              storage: storage?.persistent ? "keyring" : "session",
              not_sensitive: false,
            },
          ]),
        ),
      );
    });
  const picked = parsed?.variables.filter((v) => choices[v.key]?.selected);
  const save = () =>
    attempt(async () => {
      await environment.import(workspace, {
        ...source,
        target_service_id: target,
        items: picked!.map(({ key, sensitive }) => {
          const c = choices[key];
          return {
            key,
            as: c.as,
            storage: c.as === "secret" ? c.storage : "",
            not_sensitive: sensitive && c.as === "plain",
          };
        }),
      });
      await refresh();
      notify(picked!.length + " variables imported");
      close();
    });
  const set = (key: string, p: Partial<Choice>) =>
    choose({ ...choices, [key]: { ...choices[key], ...p } });
  return (
    <Modal title="Import .env" close={close} busy={busy}>
      <div className="sp-body">
        {!parsed ? (
          <>
            <p>
              Importing copies values into StackPilot. The original file is not
              changed. To keep a file as the source, reference it in the service
              configuration instead.
            </p>
            <label>
              Source
              <select value={file} onChange={(e) => setFile(e.target.value)}>
                <option value="">Paste or open a file</option>
                {services.flatMap((s) =>
                  s.files.map((f) => (
                    <option key={s.id + f} value={s.id + "\n" + f}>
                      {s.name} · {f}
                    </option>
                  )),
                )}
              </select>
            </label>
            {!file && (
              <>
                <label>
                  Contents
                  <textarea
                    className="mono"
                    rows={8}
                    spellCheck={false}
                    autoComplete="off"
                    placeholder={"APP_ENV=development\nLOG_LEVEL=info"}
                    value={text}
                    onChange={(e) => setText(e.target.value)}
                  />
                </label>
                <label>
                  Open a file
                  <input
                    type="file"
                    onChange={async (e) => {
                      const chosen = e.target.files?.[0];
                      if (!chosen) return;
                      if (chosen.size > 256 * 1024)
                        setProblem("Choose a file of at most 256 KiB");
                      else setText(await chosen.text());
                    }}
                  />
                </label>
              </>
            )}
          </>
        ) : (
          <>
            <label>
              Save to
              <select
                value={target}
                onChange={(e) => setTarget(e.target.value)}
              >
                <option value="">Workspace</option>
                {services.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </label>
            {parsed.diagnostics.map((d) => (
              <p className="sp-warning" key={d.line + d.message}>
                Line {d.line}: {d.message}
              </p>
            ))}
            {!parsed.variables.length && <p>No variables found.</p>}
            <div className="variables">
              {parsed.variables.map((v) => {
                const c = choices[v.key];
                return (
                  <div className="variable-line" key={v.key + v.line}>
                    <label className="sp-check">
                      <input
                        type="checkbox"
                        checked={c.selected}
                        onChange={(e) =>
                          set(v.key, { selected: e.target.checked })
                        }
                      />
                      <code>{v.key}</code>
                    </label>
                    <code className="truncate" title={v.value ?? undefined}>
                      {v.sensitive ? "••••••••" : v.value || "Empty"}
                    </code>
                    <select
                      aria-label={"Import " + v.key + " as"}
                      value={c.as === "secret" ? c.storage : "plain"}
                      onChange={(e) => {
                        const next = e.target.value;
                        set(
                          v.key,
                          next === "plain"
                            ? { as: "plain" }
                            : {
                                as: "secret",
                                storage: next as Choice["storage"],
                              },
                        );
                      }}
                    >
                      <option value="plain">
                        {v.sensitive ? "Not a credential" : "Value"}
                      </option>
                      {(["keyring", "session"] as const).map((k) => (
                        <option
                          key={k}
                          value={k}
                          disabled={k === "keyring" && !storage?.persistent}
                        >
                          Secret · {storages[k]}
                        </option>
                      ))}
                    </select>
                  </div>
                );
              })}
            </div>
            <small>
              Existing variables with the same key are replaced in the selected
              scope.
            </small>
            <StorageNotice />
          </>
        )}
        {problem && (
          <p className="red" role="alert">
            {problem}
          </p>
        )}
      </div>
      <footer>
        {parsed && (
          <Button
            className="mr-auto"
            variant="ghost"
            disabled={busy}
            onClick={() => setParsed(undefined)}
          >
            Back
          </Button>
        )}
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        {parsed ? (
          <Button disabled={busy || !picked?.length} onClick={save}>
            Import {picked?.length} variables
          </Button>
        ) : (
          <Button disabled={busy || (!file && !text.trim())} onClick={review}>
            Review
          </Button>
        )}
      </footer>
    </Modal>
  );
}
