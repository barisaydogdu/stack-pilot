import { lazy, Suspense, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import {
  ArrowUpDown,
  ArrowUpRight,
  ChevronDown,
  Pin,
  SearchX,
  Plus,
  Folder,
  Clock3,
  Unplug,
  Check,
  FileInput,
} from "lucide-react";
import * as Menu from "@radix-ui/react-dropdown-menu";
import type { Workspace } from "../types/workspace";
import type { Preferences } from "../hooks/preferences";
import { Button } from "../components/ui/button";
import { ViewSwitcher } from "../components/layout/controls";
import { useWorkspaces } from "../features/workspaces/queries";
import {
  useActions,
  WorkspaceActions,
  WorkspaceIcon,
} from "../features/workspaces/actions";
import { date, ago } from "../lib/utils";

const ImportWorkspace = lazy(
  () => import("../features/portable/ImportWorkspace"),
);
const orders = {
  recent: "Recent",
  name: "Name A–Z",
  name_desc: "Name Z–A",
  created: "Newest",
  oldest: "Oldest",
  opened: "Last opened",
  pinned: "Pinned",
};
type Order = keyof typeof orders;
function Sort({ order, set }: { order: Order; set: (key: Order) => void }) {
  return (
    <Menu.Root>
      <Menu.Trigger asChild>
        <Button variant="outline" aria-label={"Sort by " + orders[order]}>
          <ArrowUpDown size={15} />
          {orders[order]}
          <ChevronDown size={14} />
        </Button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className="menu" sideOffset={5} align="end">
          {Object.entries(orders).map(([key, label]) => (
            <Menu.Item key={key} onSelect={() => set(key as Order)}>
              {label}
              {order === key && <Check className="ml-auto" />}
            </Menu.Item>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

export function EmptyState({
  search,
  error,
  retry,
}: {
  search?: string;
  error?: string;
  retry?: () => void;
}) {
  const { show } = useActions();
  const navigate = useNavigate();
  return (
    <section className="empty">
      {error ? (
        <>
          <Unplug size={32} />
          <h2>{error}</h2>
          <p>Check that the StackPilot backend is running.</p>
          <Button variant="outline" onClick={retry}>
            Try again
          </Button>
        </>
      ) : search ? (
        <>
          <SearchX size={32} />
          <h2>No workspaces found</h2>
          <p>No results for “{search}”.</p>
          <Button variant="outline" onClick={() => navigate("/workspaces")}>
            Clear search
          </Button>
        </>
      ) : (
        <>
          <div className="illustration" aria-hidden="true">
            <svg width="224" height="118" viewBox="0 0 224 118" fill="none">
              <g
                stroke="currentColor"
                strokeWidth="1.25"
                strokeLinejoin="round"
              >
                <path
                  strokeDasharray="4 4"
                  opacity=".5"
                  d="M24 40h26l27 16M148 67l25-15h32M39 82h12l24-14M153 78l16 9h17"
                />
                <circle cx="22" cy="40" r="3" />
                <circle cx="206" cy="52" r="3" />
                <circle cx="37" cy="82" r="2" />
                <circle cx="188" cy="87" r="2" />
                {[36, 18, 0].map((y, i) => (
                  <g key={y} transform={"translate(0 " + y + ")"}>
                    <path
                      d="M69 39v6q0 2 4 4l34 18q5 3 10 0l34-18q4-2 4-4v-6"
                      fill="var(--side)"
                    />
                    <path
                      d="M72 35l35-18q5-3 10 0l35 18q6 4 0 7l-35 18q-5 3-10 0L72 42q-6-3 0-7Z"
                      fill={i === 2 ? "var(--top)" : "var(--layer)"}
                    />
                  </g>
                ))}
                <path
                  d="m102 39 20-1m-15-5 10 11"
                  strokeWidth="2"
                  strokeLinecap="round"
                  stroke="var(--plus)"
                />
              </g>
            </svg>
          </div>
          <h2>Create your first workspace</h2>
          <p>
            Keep your local projects and their services
            <br /> together in a workspace.
          </p>
          <Button onClick={() => show({ kind: "create" })}>
            <Plus />
            Create Workspace
          </Button>
        </>
      )}
    </section>
  );
}

function WorkspaceCard({ item: w }: { item: Workspace }) {
  return (
    <article className="card">
      <div className="flex items-center gap-3">
        <WorkspaceIcon item={w} />
        <Link
          className="truncate grow"
          title={w.name}
          to={"/workspaces/" + w.id}
        >
          {w.name}
        </Link>
        {w.is_pinned && <Pin className="accent" aria-label="Pinned" />}
        <WorkspaceActions item={w} />
      </div>
      <p className="line-clamp-2">{w.description}</p>
      <div className="path">
        <Folder />
        <span title={w.root_directory} className="truncate mono">
          {w.root_directory || "No directory selected"}
        </span>
      </div>
      <footer>
        <span>
          {w.service_count} {w.service_count === 1 ? "service" : "services"}
        </span>{" "}
        · <Clock3 />
        <span title={w.last_opened_at || undefined}>
          {ago(w.last_opened_at)}
        </span>
        <Link to={"/workspaces/" + w.id}>
          Open <ArrowUpRight />
        </Link>
      </footer>
    </article>
  );
}
function WorkspaceTable({
  items,
  set,
  order,
}: {
  items: Workspace[];
  set: (o: Order) => void;
  order: Order;
}) {
  const navigate = useNavigate();
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>
              <button
                onClick={() => set(order === "name" ? "name_desc" : "name")}
              >
                Workspace <ArrowUpDown />
              </button>
            </th>
            <th>Directory</th>
            <th>
              <button
                onClick={() => set(order === "created" ? "oldest" : "created")}
              >
                Created <ArrowUpDown />
              </button>
            </th>
            <th>
              <button onClick={() => set("opened")}>
                Last Opened <ArrowUpDown />
              </button>
            </th>
            <th>
              <button onClick={() => set("pinned")}>Pinned</button>
            </th>
            <th>Actions</th>
          </tr>
        </thead>
        <tbody>
          {items.map((w) => (
            <tr
              key={w.id}
              onKeyDown={(e) => {
                if (!(e.target instanceof HTMLAnchorElement)) return;
                if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                  e.preventDefault();
                  const row =
                    e.key === "ArrowDown"
                      ? e.currentTarget.nextElementSibling
                      : e.currentTarget.previousElementSibling;
                  row?.querySelector("a")?.focus();
                }
              }}
              onClick={(e) => {
                if (
                  (e.target as HTMLElement).closest("td") &&
                  !(e.target as HTMLElement).closest("button,a")
                )
                  navigate("/workspaces/" + w.id);
              }}
            >
              <td>
                <Link to={"/workspaces/" + w.id}>
                  <WorkspaceIcon item={w} small />
                  <span className="min-w-0">
                    <span title={w.name} className="truncate block">
                      {w.name}
                    </span>
                    <small className="block" style={{ color: "var(--muted)" }}>
                      {w.service_count}{" "}
                      {w.service_count === 1 ? "service" : "services"}
                    </small>
                  </span>
                </Link>
              </td>
              <td className="mono truncate" title={w.root_directory}>
                {w.root_directory || "—"}
              </td>
              <td title={w.created_at}>{date(w.created_at)}</td>
              <td title={w.last_opened_at || undefined}>
                {ago(w.last_opened_at)}
              </td>
              <td>
                {w.is_pinned ? (
                  <Pin className="accent" aria-label="Pinned" />
                ) : (
                  "—"
                )}
              </td>
              <td>
                <WorkspaceActions item={w} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Workspaces({ prefs }: { prefs: Preferences }) {
  const [params] = useSearchParams();
  const search = params.get("search") || "";
  const [order, set] = useState<Order>("recent");
  const [importing, setImporting] = useState(false);
  const { data, isPending, isError, refetch } = useWorkspaces(search, order);
  return (
    <>
      <div className="page-head">
        <div>
          <h1>Workspaces</h1>
          <p>Manage your local development environments.</p>
        </div>
        <div className="tools">
          <Button variant="outline" onClick={() => setImporting(true)}>
            <FileInput size={15} />
            Import
          </Button>
          <Sort order={order} set={set} />
          <ViewSwitcher prefs={prefs} />
        </div>
      </div>
      {isPending ? (
        <div className="skeleton" role="status">
          Loading workspaces…
        </div>
      ) : isError ? (
        <EmptyState error="Backend unavailable" retry={refetch} />
      ) : !data.length ? (
        <EmptyState search={search} />
      ) : prefs.view === "list" ? (
        <WorkspaceTable items={data} order={order} set={set} />
      ) : (
        <div className="cards">
          {data.map((w) => (
            <WorkspaceCard key={w.id} item={w} />
          ))}
        </div>
      )}
      {importing && (
        <Suspense fallback={null}>
          <ImportWorkspace close={() => setImporting(false)} />
        </Suspense>
      )}
    </>
  );
}
