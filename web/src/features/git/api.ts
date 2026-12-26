import { useQuery } from "@tanstack/react-query";
import { request } from "../../services/api";

export type Commit = {
  hash: string;
  short_hash: string;
  author: string;
  committed_at: string | null;
  subject: string;
};
export type Counts = Record<
  | "changed"
  | "staged"
  | "unstaged"
  | "modified"
  | "untracked"
  | "deleted"
  | "renamed"
  | "conflicted",
  number
>;
export type Repository = {
  id: string;
  name: string;
  path: string;
  services: { service_id: string; name: string; workspace_id: string }[];
  linked_worktree: boolean;
  state: "clean" | "modified" | "conflicted" | "unavailable";
  branch: string;
  detached: boolean;
  unborn: boolean;
  head: string;
  short_head: string;
  upstream: {
    state: "tracking" | "none" | "unavailable" | "detached";
    name?: string;
    ahead: number | null;
    behind: number | null;
    last_fetch_at: string | null;
  };
  remotes: { name: string; url: string; browser_url?: string }[];
  counts: Counts;
  stash_count: number;
  commit: Commit | null;
  operation: string;
  checked_at: string | null;
  duration_ms: number;
  stale: boolean;
  error?: string;
  filters_disabled: boolean;
};
export type GitReport = {
  available: boolean;
  error?: string;
  summary: {
    repositories: number;
    clean: number;
    modified: number;
    conflicted: number;
    behind: number;
    changed_files: number;
    stashes: number;
  };
  repositories: Repository[];
};
export type ChangedFile = {
  id: string;
  path: string;
  original_path?: string;
  staged: string;
  unstaged: string;
  untracked: boolean;
  conflicted: boolean;
  protected: boolean;
};
export type ObjectFile = {
  id: string;
  path: string;
  original_path?: string;
  change: string;
  added: number | null;
  removed: number | null;
  protected: boolean;
};
export type Stash = {
  index: number;
  hash: string;
  message: string;
  branch: string;
  created_at: string | null;
};
export type Diff = {
  path: string;
  original_path?: string;
  added: number;
  removed: number;
  binary: boolean;
  protected: boolean;
  truncated: boolean;
  message?: string;
  lines: { kind: string; old?: number; new?: number; text: string }[];
};
export const repositoryPath = (id: string) => "git/repositories/" + id + "/";
export const useGit = (path: string, enabled = true) =>
  useQuery({
    queryKey: ["git", path],
    queryFn: ({ signal }) => request<GitReport>(path, "GET", undefined, signal),
    refetchInterval: 30000,
    staleTime: 0,
    enabled,
  });
export const branchName = (r: Repository) =>
  r.detached
    ? "Detached HEAD" + (r.short_head ? " · " + r.short_head : "")
    : r.branch || "Unknown";
export function upstreamText(r: Repository) {
  switch (r.upstream.state) {
    case "tracking":
      return "↑" + (r.upstream.ahead ?? 0) + " ↓" + (r.upstream.behind ?? 0);
    case "none":
      return "No Upstream";
    case "unavailable":
      return "Upstream Unavailable";
    default:
      return "Detached HEAD";
  }
}
export function stateText(r: Repository) {
  if (r.state === "unavailable") return "Unavailable";
  if (r.state === "conflicted") return "Conflicts";
  return r.state === "clean" ? "Clean" : "Modified";
}
