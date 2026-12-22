import { useState, type ReactNode } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Clipboard, ExternalLink, FileLock2 } from "lucide-react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { Modal, useCopy } from "../services/common";
import type { Service } from "../services/model";
import {
  branchName,
  repositoryPath,
  stateText,
  upstreamText,
  useGit,
  type ChangedFile,
  type Commit,
  type ObjectFile,
  type Repository,
  type Stash,
} from "./api";
import { DiffDialog } from "./DiffView";
import "./git.css";

const moment = (value: string | null) =>
  value ? new Date(value).toLocaleString() : "Never";
type Show = (path: string, title: string) => void;

function useItem<T>(r: Repository, part: string) {
  return useQuery({
    queryKey: ["git-item", r.id, part],
    queryFn: ({ signal }) =>
      request<T>(repositoryPath(r.id) + part, "GET", undefined, signal),
    staleTime: 0,
    placeholderData: keepPreviousData,
  });
}
function Load({
  query,
  children,
}: {
  query: { error: Error | null; data: unknown };
  children: ReactNode;
}) {
  if (query.data) return children;
  return query.error ? (
    <p role="alert" className="red">
      {query.error.message}
    </p>
  ) : (
    <p role="status">Loading…</p>
  );
}

function CopyValue({ label, value }: { label: string; value: string }) {
  const copy = useCopy();
  return (
    <span className="sp-row">
      <code className="truncate" title={value}>
        {value}
      </code>
      <Button
        variant="ghost"
        size="icon"
        aria-label={"Copy " + label}
        title={"Copy " + label}
        onClick={() => copy(value)}
      >
        <Clipboard />
      </Button>
    </span>
  );
}

function Overview({ r }: { r: Repository }) {
  const facts: [string, ReactNode][] = [
    [
      "Branch",
      r.branch ? <CopyValue label="branch" value={r.branch} /> : branchName(r),
    ],
    [
      "HEAD",
      r.head ? <CopyValue label="commit hash" value={r.head} /> : "No commits",
    ],
    ["Path", <CopyValue key="path" label="path" value={r.path} />],
    ["Upstream", r.upstream.name || upstreamText(r)],
    ...(r.upstream.state === "tracking"
      ? [
          [
            "Against locally known upstream",
            upstreamText(r) +
              " · last fetch " +
              moment(r.upstream.last_fetch_at),
          ] as [string, ReactNode],
        ]
      : []),
    [
      "Last commit",
      r.commit
        ? r.commit.subject +
          " · " +
          r.commit.author +
          " · " +
          moment(r.commit.committed_at)
        : "No commits",
    ],
    ...r.remotes.map((m): [string, ReactNode] => [
      "Remote " + m.name,
      m.browser_url ? (
        <a
          key={m.name}
          className="accent sp-row"
          href={m.browser_url}
          target="_blank"
          rel="noreferrer"
        >
          {m.url}
          <ExternalLink size={13} />
        </a>
      ) : (
        m.url
      ),
    ]),
    ["Used by", r.services.map((s) => s.name).join(", ") || "No service"],
    [
      "Checked",
      moment(r.checked_at) + " · " + Math.round(r.duration_ms) + " ms",
    ],
  ];
  return (
    <>
      {r.linked_worktree && <p>This is a linked worktree.</p>}
      {r.filters_disabled && (
        <p className="sp-warning">
          This repository defines its own content filters. StackPilot does not
          run them, so filtered files can appear as modified.
        </p>
      )}
      <dl className="facts wide">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
    </>
  );
}

function FileButton({
  file,
  change,
  open,
}: {
  file: { path: string; original_path?: string; protected: boolean };
  change: string;
  open: () => void;
}) {
  return (
    <button className="git-file" onClick={open}>
      <span className={"git-change " + change}>{change.replace("_", " ")}</span>
      <span className="truncate" title={file.path}>
        {file.original_path && file.original_path + " → "}
        {file.path}
      </span>
      {file.protected && <FileLock2 size={13} aria-label="Protected content" />}
    </button>
  );
}

function Changes({ r, show }: { r: Repository; show: Show }) {
  const query = useItem<{ files: ChangedFile[]; truncated: boolean }>(
    r,
    "changes",
  );
  const files = query.data?.files ?? [];
  const groups: [string, ChangedFile[], (f: ChangedFile) => string, string][] =
    [
      [
        "Staged",
        files.filter((f) => f.staged),
        (f) => f.staged,
        "&staged=true",
      ],
      ["Not staged", files.filter((f) => f.unstaged), (f) => f.unstaged, ""],
      ["Untracked", files.filter((f) => f.untracked), () => "untracked", ""],
      ["Conflicts", files.filter((f) => f.conflicted), () => "conflict", ""],
    ];
  return (
    <Load query={query}>
      {!files.length && <p>The working tree is clean.</p>}
      {groups.map(
        ([name, list, change, extra]) =>
          list.length > 0 && (
            <section key={name} aria-label={name}>
              <h3>
                {name} · {list.length}
              </h3>
              {list.map((f) => (
                <FileButton
                  key={f.id}
                  file={f}
                  change={change(f)}
                  open={() =>
                    show(
                      repositoryPath(r.id) + "diff?file=" + f.id + extra,
                      f.path,
                    )
                  }
                />
              ))}
            </section>
          ),
      )}
      {query.data?.truncated && (
        <p className="sp-warning">Only the first files are listed.</p>
      )}
    </Load>
  );
}

function ObjectFiles({
  r,
  hash,
  show,
}: {
  r: Repository;
  hash: string;
  show: Show;
}) {
  const base = "objects/" + hash;
  const query = useItem<{ files: ObjectFile[]; truncated: boolean }>(
    r,
    base + "/files",
  );
  return (
    <Load query={query}>
      {query.data?.files.map((f) => (
        <FileButton
          key={f.id}
          file={f}
          change={f.change || "modified"}
          open={() =>
            show(
              repositoryPath(r.id) + base + "/diff?file=" + f.id,
              f.path + " · " + hash.slice(0, 7),
            )
          }
        />
      ))}
      {query.data?.files.length === 0 && <p>No changed files</p>}
      {query.data?.truncated && (
        <p className="sp-warning">Only the first files are listed.</p>
      )}
    </Load>
  );
}

function Entry({
  title,
  note,
  children,
}: {
  title: string;
  note: ReactNode;
  children: ReactNode;
}) {
  const [open, toggle] = useState(false);
  return (
    <div className="git-entry">
      <button aria-expanded={open} onClick={() => toggle(!open)}>
        <strong className="truncate" title={title}>
          {title || "No message"}
        </strong>
        <small>{note}</small>
      </button>
      {open && children}
    </div>
  );
}

function Commits({ r, show }: { r: Repository; show: Show }) {
  const [limit, extend] = useState(20);
  const query = useItem<{ commits: Commit[]; more: boolean }>(
    r,
    "commits?limit=" + limit,
  );
  return (
    <Load query={query}>
      {query.data?.commits.length === 0 && <p>No commits yet.</p>}
      {query.data?.commits.map((c) => (
        <Entry
          key={c.hash}
          title={c.subject}
          note={
            <>
              <code>{c.short_hash}</code> · {c.author} ·{" "}
              {moment(c.committed_at)}
            </>
          }
        >
          <CopyValue label="commit hash" value={c.hash} />
          <ObjectFiles r={r} hash={c.hash} show={show} />
        </Entry>
      ))}
      {query.data?.more && limit < 100 && (
        <Button variant="outline" onClick={() => extend(limit + 20)}>
          Show More
        </Button>
      )}
    </Load>
  );
}

function Stashes({ r, show }: { r: Repository; show: Show }) {
  const query = useItem<{ stashes: Stash[] }>(r, "stashes");
  return (
    <Load query={query}>
      {query.data?.stashes.length === 0 && <p>No stashes.</p>}
      {query.data?.stashes.map((s) => (
        <Entry
          key={s.hash}
          title={s.message}
          note={
            "stash@{" +
            s.index +
            "}" +
            (s.branch ? " · " + s.branch : "") +
            " · " +
            moment(s.created_at)
          }
        >
          <ObjectFiles r={r} hash={s.hash} show={show} />
        </Entry>
      ))}
    </Load>
  );
}

function Conflicts({ r, show }: { r: Repository; show: Show }) {
  const query = useItem<{ operation: string; files: ChangedFile[] }>(
    r,
    "conflicts",
  );
  return (
    <Load query={query}>
      {query.data?.operation && (
        <p className="sp-warning">
          A {query.data.operation} is in progress. Finish or abort it with Git.
          StackPilot does not change repositories.
        </p>
      )}
      {query.data?.files.length === 0 && <p>No conflicts.</p>}
      {query.data?.files.map((f) => (
        <FileButton
          key={f.id}
          file={f}
          change="conflict"
          open={() => show(repositoryPath(r.id) + "diff?file=" + f.id, f.path)}
        />
      ))}
    </Load>
  );
}

const tabs = ["Overview", "Changes", "Commits", "Stashes", "Conflicts"];

export function RepositoryView({ item: r }: { item: Repository }) {
  const [tab, select] = useState(tabs[0]);
  const [diff, show] = useState<{ path: string; title: string }>();
  const open: Show = (path, title) => show({ path, title });
  const counts: Record<string, number> = {
    Changes: r.counts.changed,
    Stashes: r.stash_count,
    Conflicts: r.counts.conflicted,
  };
  return (
    <>
      <div className="sp-row">
        <span className={"git-state " + r.state}>{stateText(r)}</span>
        <code className="truncate">{branchName(r)}</code>
        <span>{upstreamText(r)}</span>
      </div>
      {(r.stale || r.error) && (
        <p className="sp-warning">
          {r.error}
          {r.stale && " Showing the last result from " + moment(r.checked_at)}
        </p>
      )}
      <div className="flow-tabs">
        {tabs.map((t) => (
          <button key={t} aria-pressed={tab === t} onClick={() => select(t)}>
            {t}
            {counts[t] ? " " + counts[t] : ""}
          </button>
        ))}
      </div>
      {tab === "Overview" ? (
        <Overview r={r} />
      ) : tab === "Changes" ? (
        <Changes r={r} show={open} />
      ) : tab === "Commits" ? (
        <Commits r={r} show={open} />
      ) : tab === "Stashes" ? (
        <Stashes r={r} show={open} />
      ) : (
        <Conflicts r={r} show={open} />
      )}
      {diff && <DiffDialog {...diff} close={() => show(undefined)} />}
    </>
  );
}

export function RepositoryDrawer({
  item,
  close,
}: {
  item: Repository;
  close: () => void;
}) {
  return (
    <Modal title="Repository" kind="drawer wide-drawer" close={close}>
      <div className="sp-body">
        <h2>{item.name}</h2>
        <RepositoryView item={item} />
      </div>
    </Modal>
  );
}

export function ServiceGit({ item }: { item: Service }) {
  const { data, error } = useGit("services/" + item.id + "/git");
  if (!data)
    return error ? (
      <p role="alert" className="red">
        {error.message}
      </p>
    ) : (
      <p role="status">Loading repository…</p>
    );
  if (!data.available) return <p className="sp-warning">{data.error}</p>;
  const r = data.repositories[0];
  return r ? (
    <>
      <h3>{r.name}</h3>
      <RepositoryView item={r} />
    </>
  ) : (
    <p>The working directory is not inside a Git repository.</p>
  );
}
