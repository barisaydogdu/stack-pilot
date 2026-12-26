import { useQueries } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { ArrowLeft } from "lucide-react";
import { useWorkspaces } from "../workspaces/queries";
import { services } from "../services/model";
import Panel from "./Panel";
export default function LogsPage({ workspace }: { workspace: string }) {
  const [params, set] = useSearchParams();
  const scope = workspace || params.get("workspace") || "";
  function choose(id: string) {
    set(id ? { workspace: id } : {}, { replace: true });
  }
  const { data: workspaces = [] } = useWorkspaces();
  const names = new Map(workspaces.map((w) => [w.id, w.name]));
  const result = useQueries({
    queries: (scope ? [scope] : [...names.keys()]).map((id) => ({
      queryKey: ["services", id],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        services.list(id, signal),
    })),
  });
  return (
    <div className="logs-page">
      <div className="sp-row">
        {workspace && (
          <Link
            className="accent"
            title="Back to overview"
            to={"/workspaces/" + workspace}
          >
            <ArrowLeft />
          </Link>
        )}
        <h1>
          {workspace
            ? (names.get(workspace) ?? "Workspace") + " logs"
            : "Global Logs"}
        </h1>
        {!workspace && (
          <select
            aria-label="Workspace scope"
            value={scope}
            onChange={(e) => choose(e.target.value)}
          >
            <option value="">All workspaces</option>
            {workspaces.map((w) => (
              <option key={w.id} value={w.id}>
                {w.name}
              </option>
            ))}
          </select>
        )}
      </div>
      <Panel
        key={workspace}
        workspace={scope}
        onWorkspace={choose}
        names={names}
        items={result.flatMap((q) => q.data ?? [])}
        global={!workspace}
      />
    </div>
  );
}
