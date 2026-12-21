import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Problems, shown } from "../environment/ServiceEnvironment";
import { Modal } from "../services/common";
import { command } from "../services/model";
import { runtime } from "../services/runtime";
import { useActions } from "../workspaces/actions";
import {
  profiles,
  useProfileRefresh,
  type Action,
  type Group,
  type Preview,
} from "./api";
import "../orchestration/flow.css";
import "../services/services.css";
import "../environment/environment.css";

const groups: Record<Group, string> = {
  conflicts: "Conflicts",
  stop: "Stop",
  start: "Start",
  restart: "Restart",
  keep: "Keep running",
  external: "External",
};
export const verbs: Record<Action, string> = {
  apply: "Apply Profile",
  start: "Start Profile",
  restart: "Restart Profile",
  stop: "Stop Profile",
};

export function Changes({ item }: { item: Preview["services"][number] }) {
  const rows = item.changes.filter((c) => c.changed);
  if (!rows.length) return null;
  return (
    <details>
      <summary>
        {item.name} · {rows.length} environment{" "}
        {rows.length === 1 ? "change" : "changes"}
      </summary>
      <div className="variables">
        {rows.map((c) => (
          <div className="variable-line" key={c.key}>
            <code>{c.key}</code>
            <code
              className="truncate"
              title={
                c.sensitive
                  ? "Hidden"
                  : (c.current ?? "Not set") + " → " + (c.target ?? "Not set")
              }
            >
              {c.sensitive
                ? "•••••••• → ••••••••"
                : (c.current ?? "Not set") + " → " + (c.target ?? "Not set")}
            </code>
          </div>
        ))}
      </div>
    </details>
  );
}

export function Transition({
  workspace,
  id,
  action,
  edit,
  close,
}: {
  workspace: string;
  id: string;
  action: Action;
  edit?: () => void;
  close: () => void;
}) {
  const [manual, setManual] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const { notify } = useActions();
  const navigate = useNavigate();
  const refresh = useProfileRefresh(workspace);
  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ["transition", workspace, id, action, manual],
    queryFn: () => profiles.preview(workspace, id, action, manual),
    gcTime: 0,
    staleTime: Infinity,
    retry: false,
  });
  useEffect(() => setProblem(""), [manual]);
  const t = data?.transition;
  const reviews = data?.steps.flatMap((s) => s.review ?? []) ?? [];
  const kept = t?.keep.some((i) => i.reason === "Started manually");
  async function submit() {
    setBusy(true);
    setProblem("");
    try {
      for (const s of reviews) await runtime.trust(s);
      await profiles.run(workspace, id, action, data!.revision, manual);
      await refresh();
      notify(verbs[action] + " in progress");
      close();
      navigate("/workspaces/" + workspace);
    } catch (e) {
      setProblem((e as Error).message);
      // The plan went stale or an approval changed it. Show the new one.
      void refetch();
    } finally {
      setBusy(false);
    }
  }
  const empty = t && !t.stop.length && !t.start.length && !t.restart.length;
  return (
    <Modal
      title={verbs[action] + (t ? " · " + t.to_name : "")}
      close={close}
      busy={busy}
      kind="transition"
    >
      <div className="sp-body">
        {t && (
          <div className="sp-row">
            <span>{t.from_name}</span>
            <ArrowRight size={14} />
            <strong>{t.to_name}</strong>
          </div>
        )}
        {!data && !error && <p role="status">Resolving changes…</p>}
        {error && (
          <p className="red" role="alert">
            {error.message}
          </p>
        )}
        {empty && <p>No process needs to start, stop or restart.</p>}
        {t && (
          <div className="transition-groups">
            {(Object.keys(groups) as Group[])
              .filter((g) => t[g].length)
              .map((g) => (
                <section
                  key={g}
                  className={"group-" + g}
                  aria-label={groups[g]}
                >
                  <strong>
                    {groups[g]} · {t[g].length}
                  </strong>
                  {t[g].map((i) => (
                    <div key={i.service_id}>
                      {i.name}
                      {(i.reason || !!i.changed_keys?.length) && (
                        <small className="block">
                          {[i.reason, i.changed_keys?.join(", ")]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                      )}
                    </div>
                  ))}
                </section>
              ))}
          </div>
        )}
        {(kept || manual) && action !== "restart" && (
          <label className="sp-check">
            <input
              type="checkbox"
              checked={manual}
              onChange={(e) => setManual(e.target.checked)}
            />
            Also stop services that were started manually
          </label>
        )}
        {data?.warnings?.map((w) => (
          <p className="sp-warning" key={w}>
            {w}
          </p>
        ))}
        {data?.steps.map((s) =>
          s.configuration?.length ? (
            <div key={s.service_id}>
              <strong>{s.name}</strong>
              <Problems items={s.configuration} />
            </div>
          ) : null,
        )}
        {action !== "stop" &&
          data?.services.map((s) => <Changes key={s.service_id} item={s} />)}
        {action !== "stop" && data && (
          <details>
            <summary>Effective configuration</summary>
            {data.services
              .filter((s) => s.environment)
              .map((s) => (
                <details key={s.service_id} className="flow-card">
                  <summary>
                    {s.name} · {s.execution_mode}
                    {s.dependency && " · Dependency"}
                  </summary>
                  <div className="variables">
                    {s
                      .environment!.variables.filter(
                        (e) => e.source !== "system",
                      )
                      .map((e) => (
                        <div className="variable-line" key={e.key}>
                          <code>{e.key}</code>
                          <code className="truncate" title={shown(e)}>
                            {shown(e)}
                          </code>
                        </div>
                      ))}
                  </div>
                </details>
              ))}
          </details>
        )}
        {reviews.length > 0 && (
          <>
            <p>
              Approve only trusted commands. Each runs with your user
              permissions.
            </p>
            {reviews.map((s) => (
              <div key={s.id}>
                <strong>{s.name}</strong>
                <pre>
                  {s.working_directory}
                  {"\n"}
                  {command(s)}
                </pre>
              </div>
            ))}
          </>
        )}
        {problem && (
          <p className="red" role="alert">
            {problem}
          </p>
        )}
      </div>
      <footer>
        {edit && (
          <Button
            className="mr-auto"
            variant="ghost"
            disabled={busy}
            onClick={edit}
          >
            Edit Profile
          </Button>
        )}
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        <Button disabled={busy || isFetching || !data} onClick={submit}>
          {reviews.length ? "Trust and " : ""}
          {verbs[action]}
        </Button>
      </footer>
    </Modal>
  );
}
