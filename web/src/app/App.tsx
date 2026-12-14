import { lazy, Suspense, useEffect, useState } from "react";
import { Navigate, Route, Routes, useMatch } from "react-router-dom";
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

const WorkspaceDialog = lazy(() => import("../features/workspaces/dialog"));

export function App() {
  const prefs = usePreferences();
  const [dialog, show] = useState<DialogState>();
  const [message, notify] = useState("");
  const id = useMatch("/workspaces/:id")?.params.id || "";
  const { data } = useWorkspace(id);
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
            <Routes>
              <Route
                path="/workspaces"
                element={<Workspaces prefs={prefs} />}
              />
              <Route
                path="/workspaces/:workspaceId"
                element={<Detail key={id} />}
              />
              <Route path="/settings" element={<Settings prefs={prefs} />} />
              <Route path="*" element={<Navigate to="/workspaces" replace />} />
            </Routes>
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
