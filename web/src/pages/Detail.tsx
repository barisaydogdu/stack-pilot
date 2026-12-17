import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router-dom";
import {
  Plus,
  Pencil,
  Trash2,
  Folder,
  Clock3,
  Pin,
  CalendarDays,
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
import { Dashboard } from "../features/services/Dashboard";
import { EmptyState } from "./Workspaces";

export function Detail() {
  const id = useParams().workspaceId!;
  const { data: item, isPending, error, refetch } = useWorkspace(id);
  const { show, notify } = useActions();
  const [adding, setAdding] = useState(false);
  const [settings, setSettings] = useState(false);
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
          <button aria-pressed={settings} onClick={() => setSettings(true)}>
            Settings
          </button>
          <Link to={"/workspaces/" + id + "/logs"}>Logs</Link>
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
              dock={dock}
              workspace={item}
              adding={adding}
              setAdding={setAdding}
            />
          </>
        )}
      </div>
      <div ref={setDock} className="log-dock" />
    </div>
  );
}
