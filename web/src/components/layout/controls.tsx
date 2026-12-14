import { LayoutGrid, List, Sun, Moon, Monitor } from "lucide-react";
import type { Preferences } from "../../hooks/preferences";
import { useHealth } from "../../features/workspaces/queries";

export function ThemeSwitcher({
  prefs,
  labels = false,
}: {
  prefs: Preferences;
  labels?: boolean;
}) {
  return (
    <div className="segmented" aria-label="Theme" role="group">
      {(
        [
          ["dark", Moon],
          ["light", Sun],
          ["system", Monitor],
        ] as const
      ).map(([theme, Icon]) => (
        <button
          key={theme}
          title={theme + " theme"}
          aria-label={theme + " theme"}
          aria-pressed={prefs.theme === theme}
          onClick={() => prefs.setTheme(theme)}
        >
          <Icon />
          {labels && theme}
        </button>
      ))}
    </div>
  );
}
export function ViewSwitcher({ prefs }: { prefs: Preferences }) {
  return (
    <div className="segmented" aria-label="Workspace view" role="group">
      {(
        [
          ["grid", LayoutGrid],
          ["list", List],
        ] as const
      ).map(([view, Icon]) => (
        <button
          key={view}
          title={view + " view"}
          aria-label={view + " view"}
          aria-pressed={prefs.view === view}
          onClick={() => prefs.setView(view)}
        >
          <Icon />
        </button>
      ))}
    </div>
  );
}
export function ConnectionStatus() {
  const health = useHealth();
  const status = health.isPending
    ? "Checking"
    : health.isSuccess && health.data.status === "ok"
      ? "Connected"
      : "Disconnected";
  return (
    <span
      role="status"
      title={"Backend: " + status}
      className={"connection " + status}
    >
      <i />
      {status}
    </span>
  );
}
