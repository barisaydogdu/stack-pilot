import { lazy, Suspense, useEffect, useState } from "react";
import {
  Navigate,
  Route,
  Routes,
  useLocation,
  useMatch,
  useSearchParams,
} from "react-router-dom";
import { X } from "lucide-react";
import { AppHeader, AppSidebar } from "../components/layout/shell";
import { usePreferences } from "../hooks/preferences";
import {
  ActionsContext,
  type DialogState,
} from "../features/workspaces/actions";

import { useWorkspace } from "../features/workspaces/queries";
import { Workspaces } from "../pages/Workspaces";
import { Settings } from "../pages/Settings";
import { Detail } from "../pages/Detail";

import { useRealtime } from "../features/realtime/client";
const LogsPage = lazy(() => import("../features/logs/LogsPage"));
const EnvironmentPage = lazy(
  () => import("../features/environment/EnvironmentPage"),
);
const ProfilesPage = lazy(() => import("../features/profiles/ProfilesPage"));
const MonitoringPage = lazy(
  () => import("../features/monitoring/MonitoringPage"),
);
const ArchitecturePage = lazy(
  () => import("../features/architecture/ArchitecturePage"),
);
const PortsPage = lazy(() => import("../features/ports/PortsPage"));
const GitPage = lazy(() => import("../features/git/GitPage"));
const RemotePage = lazy(() => import("../features/remote/RemotePage"));
const WorkspaceDialog = lazy(() => import("../features/workspaces/dialog"));

export function App() {
  const prefs = usePreferences();
  const [dialog, show] = useState<DialogState>();
  const [message, notify] = useState("");
  const id = useMatch("/workspaces/:id/*")?.params.id || "";
  const { data } = useWorkspace(id);
  const [params] = useSearchParams();
  const { pathname } = useLocation();
  useRealtime(
    pathname === "/logs"
      ? params.get("workspace") || "*"
      : ["/monitoring", "/ports", "/git"].includes(pathname)
        ? "*"
        : id,
  );
  useEffect(() => {
    if (!message) return;
    const timer = setTimeout(() => notify(""), 3500);
    return () => clearTimeout(timer);
  }, [message]);
  return (
    <ActionsContext.Provider value={{ show, notify }}>
      <div className={"shell " + prefs.sidebar}>
        <AppSidebar prefs={prefs} />
        <div className="min-w-0">
          <AppHeader name={data?.name} />
          <main>
            <Suspense fallback={<p role="status">Loading…</p>}>
              <Routes>
                <Route
                  path="/workspaces"
                  element={<Workspaces prefs={prefs} />}
                />
                <Route
                  path="/workspaces/:workspaceId"
                  element={<Detail key={id} />}
                />
                <Route
                  path="/workspaces/:id/logs"
                  element={<LogsPage key={id} workspace={id} />}
                />
                <Route
                  path="/workspaces/:id/architecture"
                  element={<ArchitecturePage key={id} id={id} />}
                />
                <Route
                  path="/workspaces/:id/environment"
                  element={<EnvironmentPage key={id} id={id} />}
                />
                <Route
                  path="/workspaces/:id/profiles"
                  element={<ProfilesPage key={id} id={id} />}
                />
                <Route
                  path="/workspaces/:id/remote-environments"
                  element={<RemotePage key={id} id={id} />}
                />
                <Route
                  path="/workspaces/:id/monitoring"
                  element={<MonitoringPage key={id} workspace={id} />}
                />
                <Route
                  path="/workspaces/:id/ports"
                  element={<PortsPage key={id} workspace={id} />}
                />
                <Route
                  path="/workspaces/:id/git"
                  element={<GitPage key={id} workspace={id} />}
                />
                <Route
                  path="/monitoring"
                  element={<MonitoringPage key="all" workspace="" />}
                />
                <Route
                  path="/ports"
                  element={<PortsPage key="all" workspace="" />}
                />
                <Route
                  path="/git"
                  element={<GitPage key="all" workspace="" />}
                />
                <Route path="/logs" element={<LogsPage workspace="" />} />
                <Route path="/settings" element={<Settings prefs={prefs} />} />
                <Route
                  path="*"
                  element={<Navigate to="/workspaces" replace />}
                />
              </Routes>
            </Suspense>
          </main>
        </div>
      </div>
      {dialog && (
        <Suspense
          fallback={
            <div className="toast" role="status">
              Loading form…
            </div>
          }
        >
          <WorkspaceDialog state={dialog} close={() => show(undefined)} />
        </Suspense>
      )}
      {message && (
        <div className="toast" role="status">
          {message}
          <button aria-label="Dismiss" onClick={() => notify("")}>
            <X />
          </button>
        </div>
      )}
    </ActionsContext.Provider>
  );
}
