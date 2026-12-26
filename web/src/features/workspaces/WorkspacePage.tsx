import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { ApiError } from "../../services/api";
import type { Workspace } from "../../types/workspace";
import { ProfileBar } from "../profiles/ProfileBar";
import { WorkspaceIcon } from "./actions";
import { useWorkspace } from "./queries";

type Page = "environment" | "remote" | "profiles";
export function WorkspaceTabs({ id, active }: { id: string; active: Page }) {
  const base = "/workspaces/" + id;
  const current = (page: string) => (page === active ? "page" : undefined);
  return (
    <nav className="tabs" aria-label="Workspace">
      <Link to={base}>Overview</Link>
      <Link to={base + "/environment"} aria-current={current("environment")}>
        Environment
      </Link>
      <Link to={base + "/remote-environments"} aria-current={current("remote")}>
        Remote Environments
      </Link>
      <Link to={base + "/profiles"} aria-current={current("profiles")}>
        Profiles
      </Link>
      <Link to={base} state={{ settings: true }}>
        Settings
      </Link>
      <Link to={base + "/logs"}>Logs</Link>
    </nav>
  );
}

export function WorkspacePage({
  id,
  active,
  children,
}: {
  id: string;
  active: Page;
  children: (item: Workspace) => ReactNode;
}) {
  const { data: item, isPending, error, refetch } = useWorkspace(id);
  if (isPending) return <div className="skeleton">Loading workspace…</div>;
  if (!item)
    return (
      <div className="empty">
        <h2>
          {error instanceof ApiError && error.status === 404
            ? "Workspace not found"
            : "Backend unavailable"}
        </h2>
        <button onClick={() => refetch()}>Try again</button>
        <Link to="/workspaces">Back to Workspaces</Link>
      </div>
    );
  return (
    <>
      <div className="page-head detail-head">
        <WorkspaceIcon item={item} />
        <div className="min-w-0 grow">
          <h1 title={item.name} className="truncate">
            {item.name}
          </h1>
          <p>{item.description || "No description"}</p>
        </div>
        <ProfileBar workspace={id} />
      </div>
      <WorkspaceTabs id={id} active={active} />
      {children(item)}
    </>
  );
}
