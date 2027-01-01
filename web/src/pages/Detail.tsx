import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { Link, useLocation, useParams } from "react-router-dom";
import {
  Plus,
  Pencil,
  Trash2,
  Folder,
  Clock3,
  Pin,
  CalendarDays,
  Download,
  FileInput,
} from "lucide-react";
import { Button } from "../components/ui/button";
import {
  useWorkspace,
  useWorkspaceMutation,
} from "../features/workspaces/queries";
import {
  WorkspaceActions,
  WorkspaceIcon,
  useActions,
} from "../features/workspaces/actions";
import { date } from "../lib/utils";
import { api, ApiError } from "../services/api";
import { ExportDialog } from "../features/portable/ExportDialog";
import { ProfileBar } from "../features/profiles/ProfileBar";
import { Dashboard } from "../features/services/Dashboard";
import "../features/environment/environment.css";
import { EmptyState } from "./Workspaces";

const ImportWorkspace = lazy(
  () => import("../features/portable/ImportWorkspace"),
);

export function Detail() {
  const id = useParams().workspaceId!;
  const { data: item, isPending, error, refetch } = useWorkspace(id);
  const { show, notify } = useActions();
  const [adding, setAdding] = useState(false);
  const requested = useLocation().state as { settings?: boolean } | null;
  const [settings, setSettings] = useState(!!requested?.settings);
  const [transfer, setTransfer] = useState<"export" | "import">();
  const [dock, setDock] = useState<HTMLDivElement | null>(null);
  const opened = useRef("");
  const { mutate: open } = useWorkspaceMutation(api.open);
  useEffect(() => {
    if (item && opened.current !== id) {
      opened.current = id;
      open(id, {
        onError: () => notify("Could not record workspace open time"),
      });
    }
  }, [id, item, open, notify]);
  if (isPending) return <div className="skeleton">Loading workspace…</div>;
  if (error instanceof ApiError && error.status === 404)
    return (
      <div className="empty">
        <h2>Workspace not found</h2>
        <Link to="/workspaces">Back to Workspaces</Link>
      </div>
    );
  if (!item) return <EmptyState error="Backend unavailable" retry={refetch} />;
  const edit = () => show({ kind: "edit", workspace: item });
  return (
    <div className="workspace-layout">
      <div className="workspace-scroll">
        <div className="page-head detail-head">
          <WorkspaceIcon item={item} />
          <div className="min-w-0 grow">
            <h1 title={item.name} className="truncate">
              {item.name}
            </h1>
            <p>{item.description || "No description"}</p>
          </div>
          <ProfileBar workspace={id} />
          <div className="tools">
            <Button variant="outline" onClick={edit}>
              <Pencil />
              Edit Workspace
            </Button>
            <Button
              onClick={() => {
                setSettings(false);
                setAdding(true);
              }}
            >
              <Plus />
              Add Service
            </Button>
            <WorkspaceActions item={item} detail />
          </div>
        </div>
        <div className="tabs">
          <button aria-pressed={!settings} onClick={() => setSettings(false)}>
            Overview
          </button>
          <Link to={"/workspaces/" + id + "/architecture"}>Architecture</Link>
          <Link to={"/workspaces/" + id + "/environment"}>Environment</Link>
          <Link to={"/workspaces/" + id + "/remote-environments"}>
            Remote Environments
          </Link>
          <Link to={"/workspaces/" + id + "/profiles"}>Profiles</Link>
          <button aria-pressed={settings} onClick={() => setSettings(true)}>
            Settings
          </button>
          <Link to={"/workspaces/" + id + "/logs"}>Logs</Link>
          <Link to={"/workspaces/" + id + "/monitoring"}>Monitoring</Link>
          <Link to={"/workspaces/" + id + "/ports"}>Ports</Link>
          <Link to={"/workspaces/" + id + "/git"}>Git</Link>
        </div>
        {settings ? (
          <>
            <h2>Workspace Settings</h2>
            <div className="panel">
              <div>
                <span>Edit name, directory and appearance</span>
                <Button variant="outline" onClick={edit}>
                  Edit Workspace
                </Button>
              </div>
              <div>
                <span>Export services, environment and profiles as YAML</span>
                <Button variant="outline" onClick={() => setTransfer("export")}>
                  <Download />
                  Export
                </Button>
              </div>
              <div>
                <span>Remove this workspace from StackPilot</span>
                <Button
                  variant="destructive"
                  onClick={() => show({ kind: "delete", workspace: item })}
                >
                  <Trash2 />
                  Delete Workspace
                </Button>
              </div>
            </div>
          </>
        ) : (
          <>
            <dl>
              {[
                [
                  Folder,
                  "Root directory",
                  item.root_directory || "No directory selected",
                ],
                [CalendarDays, "Created", date(item.created_at)],
                [Clock3, "Last opened", date(item.last_opened_at)],
                [Pin, "Pinned", item.is_pinned ? "Yes" : "No"],
              ].map(([Icon, label, value]) => (
                <div key={String(label)}>
                  <dt>
                    <Icon />
                    {String(label)}
                  </dt>
                  <dd className="truncate" title={String(value)}>
                    {String(value)}
                  </dd>
                </div>
              ))}
            </dl>
            <Dashboard
              workspaceActions={
                <>
                  <Button
                    size="sm"
                    variant="outline"
                    title="Export this workspace as YAML"
                    onClick={() => setTransfer("export")}
                  >
                    <Download /> Export
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    title="Import YAML into a new workspace"
                    onClick={() => setTransfer("import")}
                  >
                    <FileInput /> Import
                  </Button>
                </>
              }
              dock={dock}
              workspace={item}
              adding={adding}
              setAdding={setAdding}
            />
          </>
        )}
      </div>
      <div ref={setDock} className="log-dock" />
      {transfer === "import" && (
        <Suspense fallback={<div role="status">Loading import…</div>}>
          <ImportWorkspace close={() => setTransfer(undefined)} />
        </Suspense>
      )}
      {transfer === "export" && (
        <ExportDialog
          path={"workspaces/" + id + "/export"}
          withoutRoot={!item.root_directory && item.service_count > 0}
          close={() => setTransfer(undefined)}
        />
      )}
    </div>
  );
}
