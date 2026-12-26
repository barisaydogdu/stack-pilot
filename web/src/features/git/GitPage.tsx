import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { RefreshCw, Search } from "lucide-react";
import { Button } from "../../components/ui/button";
import { SortHead, useSort } from "../../components/ui/table";
import { date } from "../../lib/utils";
import { request } from "../../services/api";
import { Card, PageTitle } from "../monitoring/Card";
import { useWorkspace } from "../workspaces/queries";
import {
  branchName,
  repositoryPath,
  stateText,
  upstreamText,
  useGit,
  type Repository,
} from "./api";
import { RepositoryDrawer } from "./RepositoryDrawer";
import "../monitoring/monitoring.css";
import "../services/services.css";
import "./git.css";

const filters = {
  all: ["All", () => true],
  clean: ["Clean", (r) => r.state === "clean"],
  modified: ["Modified", (r) => r.counts.changed > 0],
  conflicted: ["Conflicted", (r) => r.state === "conflicted"],
  detached: ["Detached HEAD", (r) => r.detached],
  untracked: ["No upstream", (r) => r.upstream.state === "none"],
} satisfies Record<string, [string, (r: Repository) => boolean]>;
type Key =
  | "name"
  | "branch"
  | "state"
  | "modified"
  | "staged"
  | "untracked"
  | "conflicted"
  | "ahead"
  | "behind"
  | "stashes"
  | "commit";
const heads: [Key, string, boolean][] = [
  ["name", "Repository", false],
  ["branch", "Branch", false],
  ["state", "Status", false],
  ["modified", "Unstaged", true],
  ["staged", "Staged", true],
  ["untracked", "Untracked", true],
  ["conflicted", "Conflicts", true],
  ["ahead", "Ahead", true],
  ["behind", "Behind", true],
  ["stashes", "Stashes", true],
  ["commit", "Last Commit", false],
];
function value(r: Repository, k: Key) {
  switch (k) {
    case "name":
      return r.name;
    case "branch":
      return branchName(r);
    case "state":
      return r.counts.changed;
    case "ahead":
    case "behind":
      return r.upstream[k];
    case "stashes":
      return r.stash_count;
    case "commit":
      return r.commit?.committed_at;
    case "modified":
      return r.counts.unstaged;
    default:
      return r.counts[k];
  }
}

export default function GitPage({ workspace }: { workspace: string }) {
  const client = useQueryClient();
  const { data: home } = useWorkspace(workspace);
  const { data, error } = useGit(
    workspace ? "workspaces/" + workspace + "/git" : "git/repositories",
  );
  const [filter, choose] = useState<keyof typeof filters>("all");
  const [search, setSearch] = useState("");
  const [branch, setBranch] = useState("");
  const [open, show] = useState("");
  const sort = useSort<Repository, Key>(value, "name");
  const refresh = useMutation({
    mutationFn: (id?: string) =>
      request(id ? repositoryPath(id) + "refresh" : "git/refresh", "POST"),
    onSettled: () =>
      Promise.all([
        client.invalidateQueries({ queryKey: ["git"] }),
        client.invalidateQueries({ queryKey: ["git-item"] }),
      ]),
  });
  const all = data?.repositories ?? [];
  const branches = [...new Set(all.map(branchName))].sort();
  const rows = sort.apply(
    all.filter(
      (r) =>
        filters[filter][1](r) &&
        (!branch || branchName(r) === branch) &&
        [r.name, r.path, ...r.services.map((s) => s.name)].some((v) =>
          v.toLowerCase().includes(search.toLowerCase()),
        ),
    ),
  );
  const s = data?.summary;
  const selected = all.find((r) => r.id === open);
  return (
    <div className="monitoring">
      <PageTitle workspace={workspace} name={home?.name} title="Git">
        <Button
          variant="outline"
          disabled={refresh.isPending || data?.available === false}
          onClick={() => refresh.mutate(undefined)}
        >
          <RefreshCw className={refresh.isPending ? "animate-spin" : ""} />
          Refresh All
        </Button>
      </PageTitle>
      <p className="hint">
        Read-only view of repositories that your services use. Ahead and behind
        compare with the locally known upstream. StackPilot never fetches.
      </p>
      {(error || data?.error || refresh.error) && (
        <p role="alert" className="sp-warning">
          {error?.message ?? data?.error ?? refresh.error?.message}
        </p>
      )}
      {s && data.available && (
        <>
          <div className="metric-cards">
            <Card label="Repositories" value={s.repositories} />
            <Card label="Clean" value={s.clean} />
            <Card label="Modified" value={s.modified} />
            <Card
              label="Conflicts"
              value={s.conflicted}
              alert={s.conflicted > 0}
            />
            <Card label="Behind upstream" value={s.behind} />
            <Card label="Changed files" value={s.changed_files} />
            <Card label="Stashes" value={s.stashes} />
          </div>
          <div className="service-toolbar">
            <div className="search">
              <Search />
              <input
                aria-label="Search repositories"
                placeholder="Repository, path or service..."
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
            <select
              aria-label="Branch"
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
            >
              <option value="">All branches</option>
              {branches.map((b) => (
                <option key={b}>{b}</option>
              ))}
            </select>
            <div className="chips" role="group" aria-label="Repository filter">
              {(Object.keys(filters) as (keyof typeof filters)[]).map((k) => (
                <button
                  key={k}
                  aria-pressed={filter === k}
                  onClick={() => choose(k)}
                >
                  {filters[k][0]}
                </button>
              ))}
            </div>
          </div>
          <div className="service-table data-table">
            <table aria-label="Repositories">
              <thead>
                <tr>
                  {heads.map(([k, v, n]) => (
                    <SortHead key={k} id={k} sort={sort} numeric={n}>
                      {v}
                    </SortHead>
                  ))}
                  <th>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr
                    key={r.id}
                    className={r.state === "conflicted" ? "high" : ""}
                  >
                    <td>
                      <button
                        className="service-name"
                        title={r.path}
                        onClick={() => show(r.id)}
                      >
                        <span className="truncate">{r.name}</span>
                      </button>
                      <small className="truncate block associated">
                        {r.services.map((s, i) => (
                          <span key={s.service_id}>
                            {i > 0 && ", "}
                            <Link
                              to={"/workspaces/" + s.workspace_id}
                              state={{ service: s.service_id, tab: "git" }}
                            >
                              {s.name}
                            </Link>
                          </span>
                        ))}
                      </small>
                    </td>
                    <td>
                      <code className="truncate block" title={branchName(r)}>
                        {branchName(r)}
                      </code>
                    </td>
                    <td>
                      <span className={"git-state " + r.state}>
                        {stateText(r)}
                      </span>
                      {(r.operation || r.stale) && (
                        <small className="block" title={r.error}>
                          {[
                            r.operation && r.operation + " in progress",
                            r.stale && "Outdated",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                      )}
                    </td>
                    {(
                      ["modified", "staged", "untracked", "conflicted"] as const
                    ).map((k) => (
                      <td className="num" key={k}>
                        {value(r, k)}
                      </td>
                    ))}
                    {r.upstream.state === "tracking" ? (
                      <>
                        <td className="num">{r.upstream.ahead}</td>
                        <td className="num">{r.upstream.behind}</td>
                      </>
                    ) : (
                      <td colSpan={2} className="num">
                        <small>{upstreamText(r)}</small>
                      </td>
                    )}
                    <td className="num">{r.stash_count}</td>
                    <td>
                      {r.commit ? (
                        <span title={r.commit.subject}>
                          <span className="truncate block subject">
                            {r.commit.subject}
                          </span>
                          <small>
                            <code>{r.commit.short_hash}</code> ·{" "}
                            {date(r.commit.committed_at)}
                          </small>
                        </span>
                      ) : (
                        "No commits"
                      )}
                    </td>
                    <td>
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={"Refresh " + r.name}
                        title="Refresh"
                        disabled={refresh.isPending}
                        onClick={() => refresh.mutate(r.id)}
                      >
                        <RefreshCw />
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {!rows.length && (
              <p className="chart-empty">
                {all.length
                  ? "No matching repositories"
                  : "No service uses a directory inside a Git repository"}
              </p>
            )}
          </div>
        </>
      )}
      {!data && !error && <p role="status">Loading repositories…</p>}
      {selected && <RepositoryDrawer item={selected} close={() => show("")} />}
    </div>
  );
}
