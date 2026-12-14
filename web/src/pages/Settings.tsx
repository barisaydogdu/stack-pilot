import type { Preferences } from "../hooks/preferences";
import {
  ConnectionStatus,
  ThemeSwitcher,
  ViewSwitcher,
} from "../components/layout/controls";
import { useHealth } from "../features/workspaces/queries";

export function Settings({ prefs }: { prefs: Preferences }) {
  const { data } = useHealth();
  return (
    <div className="settings">
      <h1>Settings</h1>
      <h2>Appearance</h2>
      <div className="panel">
        <div>
          Theme
          <ThemeSwitcher prefs={prefs} labels />
        </div>
        <div>
          Default workspace view
          <ViewSwitcher prefs={prefs} />
        </div>
        <div>
          Sidebar
          <div className="segmented">
            {(["expanded", "collapsed"] as const).map((x) => (
              <button
                key={x}
                aria-pressed={prefs.sidebar === x}
                onClick={() => prefs.setSidebar(x)}
              >
                {x}
              </button>
            ))}
          </div>
        </div>
      </div>
      <h2>Application information</h2>
      <div className="panel">
        <div>
          Application version
          <span className="mono">
            {data ? "v" + data.version : "Unavailable"}
          </span>
        </div>
        <div>
          Operating system
          <span className="capitalize">{data?.os || "Unavailable"}</span>
        </div>
        <div>
          Backend
          <ConnectionStatus />
        </div>
      </div>
    </div>
  );
}
