import { useEffect, useRef } from "react";
import {
  Link,
  NavLink,
  useLocation,
  useNavigate,
  useSearchParams,
} from "react-router-dom";
import {
  Activity,
  GitBranch,
  Network,
  PanelLeft,
  ScrollText,
  Plus,
  Search,
  X,
  ChevronRight,
  Settings,
  LayoutGrid,
  Pin,
  History,
  type LucideIcon,
} from "lucide-react";
import type { Preferences } from "../../hooks/preferences";
import type { Workspace } from "../../types/workspace";
import { useHealth, useWorkspaces } from "../../features/workspaces/queries";
import { useActions, WorkspaceIcon } from "../../features/workspaces/actions";
import { Button } from "../ui/button";
import { ThemeSwitcher, ConnectionStatus } from "./controls";

export function AppSidebar({ prefs }: { prefs: Preferences }) {
  const { data } = useWorkspaces();
  const health = useHealth();
  const collapsed = prefs.sidebar === "collapsed";
  const pinned = data?.filter((w) => w.is_pinned);
  const recent = data
    ?.filter((w) => w.last_opened_at)
    .sort((a, b) => b.last_opened_at!.localeCompare(a.last_opened_at!))
    .slice(0, 5);
  function section(title: string, items: Workspace[] | undefined) {
    const SectionIcon = title === "Pinned" ? Pin : History;
    return (
      <section>
        <h2>
          <SectionIcon size={14} />
          {title}
        </h2>
        {items?.length === 0 && (
          <p>
            {title === "Pinned"
              ? "No pinned workspaces"
              : "No recent workspaces"}
          </p>
        )}
        {items?.map((w) => (
          <NavLink key={w.id} title={w.name} to={"/workspaces/" + w.id}>
            <WorkspaceIcon item={w} small />
            <span className="truncate">{w.name}</span>
          </NavLink>
        ))}
      </section>
    );
  }
  return (
    <aside>
      <div className="brand">
        <Link to="/workspaces" aria-label="StackPilot home">
          <img src="/logo.svg" alt="" />
          <strong>StackPilot</strong>
        </Link>
        <Button
          variant="ghost"
          size="icon"
          aria-label="Collapse sidebar"
          title="Collapse sidebar"
          onClick={() => prefs.setSidebar("collapsed")}
        >
          <PanelLeft />
        </Button>
      </div>
      <nav aria-label="Primary">
        <NavLink to="/workspaces" title="Workspaces" aria-label="Workspaces">
          <LayoutGrid />
          <span>Workspaces</span>
        </NavLink>
        <NavLink to="/logs" title="Global Logs" aria-label="Global Logs">
          <ScrollText />
          <span>Global Logs</span>
        </NavLink>
        <NavLink to="/monitoring" title="Monitoring" aria-label="Monitoring">
          <Activity />
          <span>Monitoring</span>
        </NavLink>
        <NavLink to="/ports" title="Ports" aria-label="Ports">
          <Network />
          <span>Ports</span>
        </NavLink>
        <NavLink to="/git" title="Git" aria-label="Git">
          <GitBranch />
          <span>Git</span>
        </NavLink>
        {section("Pinned", pinned)}
        {section("Recent", recent)}
      </nav>
      <div className="bottom">
        <NavLink to="/settings" title="Settings" aria-label="Settings">
          <Settings />
          <span>Settings</span>
        </NavLink>
        <div className="bottom-row">
          <ThemeSwitcher prefs={prefs} />
          <small className="mono">
            {health.data && "v" + health.data.version}
          </small>
        </div>
      </div>
      {collapsed && (
        <Button
          className="expand"
          size="icon"
          variant="ghost"
          title="Expand sidebar"
          aria-label="Expand sidebar"
          onClick={() => prefs.setSidebar("expanded")}
        >
          <PanelLeft />
        </Button>
      )}
    </aside>
  );
}

const pages: Record<string, { name: string; icon: LucideIcon }> = {
  "/logs": { name: "Global Logs", icon: ScrollText },
  "/monitoring": { name: "Monitoring", icon: Activity },
  "/ports": { name: "Ports", icon: Network },
  "/git": { name: "Git", icon: GitBranch },
  "/settings": { name: "Settings", icon: Settings },
};
function Breadcrumbs({ name }: { name?: string }) {
  const { pathname } = useLocation();
  const page = pages[pathname];
  return (
    <nav className="crumbs" aria-label="Breadcrumb">
      {page ? (
        <>
          <page.icon />
          {page.name}
        </>
      ) : (
        <>
          <LayoutGrid />
          <Link to="/workspaces">Workspaces</Link>
          {name && (
            <>
              <ChevronRight size={14} />
              <span className="truncate" title={name}>
                {name}
              </span>
            </>
          )}
        </>
      )}
    </nav>
  );
}
export function AppHeader({ name }: { name?: string }) {
  const { show } = useActions();
  const { pathname } = useLocation();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const search = params.get("search") || "";
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    function shortcut(e: KeyboardEvent) {
      if (e.key === "k" && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        input.current?.focus();
      }
    }
    window.addEventListener("keydown", shortcut);
    return () => window.removeEventListener("keydown", shortcut);
  }, []);
  function setSearch(value: string) {
    navigate(
      "/workspaces" +
        (value ? "?" + new URLSearchParams({ search: value }) : ""),
      { replace: pathname === "/workspaces" },
    );
  }
  return (
    <header>
      <Breadcrumbs name={name} />
      <div className="search">
        <Search />
        <input
          ref={input}
          value={search}
          aria-label="Search workspaces"
          placeholder="Search workspaces..."
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") setSearch("");
          }}
        />
        {search ? (
          <button aria-label="Clear search" onClick={() => setSearch("")}>
            <X />
          </button>
        ) : (
          <kbd>Ctrl K</kbd>
        )}
      </div>
      <ConnectionStatus />
      <Button
        onClick={() => show({ kind: "create" })}
        title="New Workspace"
        aria-label="New Workspace"
      >
        <Plus size={17} />
        <span>New Workspace</span>
      </Button>
    </header>
  );
}
