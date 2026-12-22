import { ConflictNote } from "../ports/Resolve";
import "../monitoring/monitoring.css";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { Button } from "../../components/ui/button";
import { Problems, shown } from "../environment/ServiceEnvironment";
import { Skipped } from "../orchestration/Operations";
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
import "../remote/remote.css";

const groups: Record<Group, string> = {
  conflicts: "Conflicts",
  start: "Will start locally",
  restart: "Will restart",
  stop: "Will stop",
  keep: "Already running",
  remote: "Using remote services",
  external: "External services",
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
  const containers = new Set(
    data?.steps
      .filter((s) => s.execution_mode === "docker")
      .map((s) => s.service_id),
  );
  const sections = t
    ? (Object.keys(groups) as Group[]).flatMap((g) =>
        g !== "start"
          ? [{ key: g as string, label: groups[g], items: t[g] }]
          : [
              {
                key: "start",
                label: groups.start,
                items: t.start.filter((i) => !containers.has(i.service_id)),
              },
              {
                key: "containers",
                label: "Will start Docker containers",
                items: t.start.filter((i) => containers.has(i.service_id)),
              },
            ],
      )
    : [];
  const [before, after] = [
    t?.from_remote_environment,
    t?.to_remote_environment,
  ];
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
        {(before || after) && action !== "stop" && (
          <p className="environment-banner" aria-label="Remote environment">
            Remote environment
            {before !== after && (
              <>
                <span>{before ?? "None"}</span>
                <ArrowRight size={14} />
              </>
            )}
            <strong>{after ?? "None"}</strong>
          </p>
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
            {sections
              .filter((g) => g.items.length)
              .map((g) => (
                <section
                  key={g.key}
                  className={"group-" + g.key}
                  aria-label={g.label}
                >
                  <strong>
                    {g.label} · {g.items.length}
                  </strong>
                  {g.items.map((i) => (
                    <div key={i.service_id}>
                      {i.name}
                      {i.endpoint && (
                        <code className="block">{i.endpoint}</code>
                      )}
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
        <Skipped items={data?.skipped} />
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
        {data?.steps.map((s) =>
          s.port_conflicts?.map((c) => <ConflictNote key={c.id} item={c} />),
        )}
        {action !== "stop" &&
          data?.services.some((s) => s.changes.some((c) => c.changed)) && (
            <section aria-label="Environment changes">
              <strong>Environment changes</strong>
              {data.services.map((s) => (
                <Changes key={s.service_id} item={s} />
              ))}
            </section>
          )}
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
