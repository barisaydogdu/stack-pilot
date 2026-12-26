import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import type { Preferences } from "../hooks/preferences";
import {
  ConnectionStatus,
  ThemeSwitcher,
  ViewSwitcher,
} from "../components/layout/controls";
import { Button } from "../components/ui/button";
import { availability, docker } from "../features/services/docker";
import { MonitoringPreferences } from "../features/monitoring/MonitoringSettings";
import { useHealth } from "../features/workspaces/queries";

function DockerIntegration() {
  const client = useQueryClient();
  const query = useQuery({
    queryKey: ["docker", "status"],
    queryFn: ({ signal }) => docker.status(signal),
    refetchInterval: 15000,
    staleTime: 0,
    retry: false,
  });
  const retry = useMutation({
    mutationFn: docker.reconnect,
    onSettled: () => client.invalidateQueries({ queryKey: ["docker"] }),
  });
  const d = query.data;
  const ok = d?.state === "available";
  return (
    <>
      <h2>Docker Integration</h2>
      <div className="panel" aria-label="Docker Integration">
        <div>
          <span>
            Connection
            <p>
              {query.isError
                ? "Backend unavailable"
                : (d?.message ?? "Checking Docker…")}
            </p>
          </span>
          <span className={"runtime " + (ok ? "running" : "")} role="status">
            {query.isError ? "Unknown" : d ? availability[d.state] : "Checking"}
          </span>
        </div>
        {ok ? (
          <>
            <div>
              Engine version<span className="mono">{d.engine_version}</span>
            </div>
            <div>
              API version<span className="mono">{d.api_version}</span>
            </div>
            <div>
              Containers
              <span>
                {d.containers} total · {d.running} running
              </span>
            </div>
          </>
        ) : (
          <div>
            <p>
              Docker is optional. Local projects and external services work
              without it. StackPilot never starts Docker, changes its
              configuration or adjusts your permissions.
            </p>
          </div>
        )}
        <div>
          Registered containers<span>{d?.registered ?? "—"}</span>
        </div>
        <div>
          <span>
            {d?.checked_at &&
              "Last checked " + new Date(d.checked_at).toLocaleTimeString()}
          </span>
          <Button
            variant="outline"
            disabled={retry.isPending}
            onClick={() => retry.mutate()}
          >
            <RefreshCw className={retry.isPending ? "animate-spin" : ""} />
            Retry Connection
          </Button>
        </div>
      </div>
    </>
  );
}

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
      <DockerIntegration />
      <MonitoringPreferences />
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
