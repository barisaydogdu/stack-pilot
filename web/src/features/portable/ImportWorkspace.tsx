import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { FolderSearch } from "lucide-react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { Modal } from "../services/common";
import { DirectoryBrowser } from "../services/DirectoryBrowser";
import { docker } from "../services/docker";
import { command } from "../services/model";
import { useActions } from "../workspaces/actions";
import { Document, Findings, type Report } from "./Report";
import "../services/services.css";
import "../orchestration/flow.css";
import "../environment/environment.css";

export default function ImportWorkspace({ close }: { close: () => void }) {
  const [content, setContent] = useState("");
  const [name, setName] = useState("");
  const [root, setRoot] = useState("");
  const [directories, setDirectories] = useState<Record<string, string>>({});
  const [containers, setContainers] = useState<Record<string, string>>({});
  const [report, setReport] = useState<Report>();
  const [stale, setStale] = useState(false);
  // An empty key browses for the workspace root.
  const [browsing, browse] = useState<string>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const navigate = useNavigate();
  const client = useQueryClient();
  const { notify } = useActions();
  const linked = report?.services.some((s) => s.container);
  const { data: found = [] } = useQuery({
    queryKey: ["docker", "import"],
    queryFn: ({ signal }) => docker.list(signal),
    enabled: !!linked,
    retry: false,
  });
  async function send(commit: boolean) {
    setBusy(true);
    setProblem("");
    try {
      const result = await request<Report>(
        "workspaces/import" + (commit ? "" : "/preview"),
        "POST",
        { content, name, root_directory: root, directories, containers },
      );
      if (!commit) {
        setReport(result);
        setStale(false);
        return;
      }
      await client.invalidateQueries({ queryKey: ["workspaces"] });
      notify("Workspace imported. Nothing was started.");
      close();
      navigate(
        "/workspaces/" +
          result.workspace_id +
          (result.secrets.length ? "/environment" : ""),
      );
    } catch (e) {
      setProblem((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  // Every mapping changes the result, so it has to be reviewed again.
  function change(work: () => void) {
    work();
    setStale(true);
  }
  return (
    <Modal title="Import workspace" close={close} busy={busy}>
      <div className="sp-body">
        <p>
          Import creates a new workspace. Existing workspaces stay unchanged.
          Review the commands before importing. Nothing starts automatically.
        </p>
        <Document
          busy={busy}
          value={content}
          change={(text) => {
            setContent(text);
            setDirectories({});
            setContainers({});
            setProblem("");
            setReport(undefined);
          }}
        />
        <div className="sp-pair">
          <label>
            Workspace name
            <input
              value={name}
              placeholder={report?.name || "Name from the document"}
              onChange={(e) => change(() => setName(e.target.value))}
            />
          </label>
          <label>
            Workspace root
            <span className="sp-row">
              <input
                className="mono"
                value={root}
                placeholder="/home/user/projects/shop"
                onChange={(e) => change(() => setRoot(e.target.value))}
              />
              <Button
                type="button"
                size="icon"
                variant="outline"
                aria-label="Browse workspace root"
                onClick={() => browse("")}
              >
                <FolderSearch />
              </Button>
            </span>
          </label>
        </div>
        {report && (
          <>
            <h3>
              Import preview · {report.services.length} services ·{" "}
              {report.profiles.length} profiles
            </h3>
            <Findings report={report} />
            {report.services.map((s) => (
              <details
                className="flow-card"
                key={s.key}
                open={!!s.needs || !!directories[s.key] || !!containers[s.key]}
              >
                <summary>
                  <strong>{s.name}</strong> · {s.execution_mode}
                  {s.dependencies.length > 0 &&
                    " · needs " + s.dependencies.join(", ")}
                </summary>
                {s.executable && (
                  <pre>
                    {s.resolved_directory || s.directory || "No directory"}
                    {"\n"}
                    {command(s)}
                  </pre>
                )}
                {s.variables.length > 0 && <p>Sets {s.variables.join(", ")}</p>}
                {s.environment_files.length > 0 && (
                  <p>Reads {s.environment_files.join(", ")}</p>
                )}
                {s.container ? (
                  <label>
                    Container for {s.container.name || s.name}
                    <select
                      value={containers[s.key] ?? ""}
                      onChange={(e) =>
                        change(() =>
                          setContainers({
                            ...containers,
                            [s.key]: e.target.value,
                          }),
                        )
                      }
                    >
                      <option value="">Choose</option>
                      <option value="external">Import as External</option>
                      {found.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.name} · {c.image}
                        </option>
                      ))}
                    </select>
                    <small>Linked containers start as Monitor Only.</small>
                  </label>
                ) : (
                  (s.needs || directories[s.key]) && (
                    <label>
                      Project directory
                      <span className="sp-row">
                        <input
                          className="mono"
                          value={directories[s.key] ?? ""}
                          onChange={(e) =>
                            change(() =>
                              setDirectories({
                                ...directories,
                                [s.key]: e.target.value,
                              }),
                            )
                          }
                        />
                        <Button
                          type="button"
                          size="icon"
                          variant="outline"
                          aria-label={"Browse directory for " + s.name}
                          onClick={() => browse(s.key)}
                        >
                          <FolderSearch />
                        </Button>
                      </span>
                    </label>
                  )
                )}
              </details>
            ))}
            {report.remote_endpoints?.length > 0 && (
              <section className="flow-card" aria-label="Remote endpoints">
                <strong>Remote endpoints</strong>
                <p>
                  StackPilot contacts none of them until you review and approve
                  them under Remote Environments.
                </p>
                {report.remote_endpoints.map((e) => (
                  <div key={e.environment + e.service + e.name}>
                    {e.service} · {e.environment} · {e.name}
                    <code className="block">
                      {e.protocol} {e.host}:{e.port}
                      {e.placeholder && " · Placeholder, enter the real host"}
                    </code>
                  </div>
                ))}
              </section>
            )}
            {report.profiles.length > 0 && (
              <p>Profiles: {report.profiles.map((p) => p.name).join(", ")}</p>
            )}
            {report.secrets.length > 0 && (
              <p>Secrets to set again: {report.secrets.join(", ")}</p>
            )}
          </>
        )}
        {problem && (
          <p className="red" role="alert">
            {problem}
          </p>
        )}
      </div>
      <footer>
        <Button variant="outline" disabled={busy} onClick={close}>
          Cancel
        </Button>
        {report?.valid && !stale ? (
          <Button disabled={busy} onClick={() => send(true)}>
            Import Workspace
          </Button>
        ) : (
          <Button
            disabled={busy || !content.trim()}
            onClick={() => send(false)}
          >
            {report ? "Review again" : "Review"}
          </Button>
        )}
      </footer>
      {browsing !== undefined && (
        <DirectoryBrowser
          root={root}
          close={() => browse(undefined)}
          select={(path) => {
            change(() =>
              browsing
                ? setDirectories({ ...directories, [browsing]: path })
                : setRoot(path),
            );
            browse(undefined);
          }}
        />
      )}
    </Modal>
  );
}
