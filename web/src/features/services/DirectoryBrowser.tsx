import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowUp,
  House,
  Folder,
  FolderRoot,
  RefreshCw,
  ChevronRight,
  ArrowRight,
  Check,
} from "lucide-react";
import { Button } from "../../components/ui/button";
import { services } from "./model";
import { Modal } from "./common";

export function DirectoryBrowser({
  root,
  select,
  close,
}: {
  root: string;
  select: (path: string) => void;
  close: () => void;
}) {
  const [path, setPath] = useState(root);
  const [initial, setInitial] = useState(true);
  const [draft, setDraft] = useState<string>();
  const [hidden, setHidden] = useState(false);
  const [search, setSearch] = useState("");
  const [chosen, choose] = useState("");
  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ["directories", path, hidden, initial],
    queryFn: async ({ signal }) => {
      try {
        return await services.browse(path, hidden, signal);
      } catch (error) {
        if (!initial || !path || signal.aborted) throw error;
        return {
          ...(await services.browse("", hidden, signal)),
          fallback: true,
        };
      }
    },
    staleTime: 0,
    gcTime: 0,
  });
  const current = data?.path || path;
  const dirs = data?.directories.filter((d) =>
    d.name.toLocaleLowerCase().includes(search.toLocaleLowerCase()),
  );
  function go(value: string) {
    setInitial(false);
    setPath(value);
    setDraft(undefined);
    setSearch("");
    choose("");
    if (!initial && value === path) void refetch();
  }
  const parts = current.split("/").filter(Boolean);
  return (
    <Modal title="Select Directory" kind="browser" close={close}>
      <div className="sp-body">
        <div className="sp-row">
          <Button variant="outline" size="sm" onClick={() => go("")}>
            <House />
            Home
          </Button>
          {root && (
            <Button variant="outline" size="sm" onClick={() => go(root)}>
              <FolderRoot />
              Workspace root
            </Button>
          )}
          {data && data.roots.length > 1 && (
            <select
              aria-label="Additional project roots"
              value=""
              onChange={(e) => go(e.target.value)}
            >
              <option value="" disabled>
                Project roots
              </option>
              {data.roots.slice(1).map((base) => (
                <option key={base} value={base}>
                  {base}
                </option>
              ))}
            </select>
          )}
          <Button
            variant="ghost"
            size="icon"
            title="Parent directory"
            aria-label="Parent directory"
            disabled={!data?.parent}
            onClick={() => go(data!.parent)}
          >
            <ArrowUp />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            title="Refresh"
            aria-label="Refresh"
            onClick={() => go(current)}
          >
            <RefreshCw className={isFetching ? "animate-spin" : ""} />
          </Button>
        </div>
        <form
          className="sp-row"
          onSubmit={(e) => {
            e.preventDefault();
            go(draft ?? current);
          }}
        >
          <input
            className="mono"
            aria-label="Directory path"
            value={draft ?? current}
            onChange={(e) => {
              setDraft(e.target.value);
              choose("");
            }}
          />
          <Button variant="outline" size="icon" aria-label="Go to path">
            <ArrowRight />
          </Button>
        </form>
        {data && "fallback" in data && (
          <p className="sp-warning">
            Workspace root unavailable. Showing your home directory.
          </p>
        )}
        <nav className="sp-trail" aria-label="Directory breadcrumbs">
          {parts.map((part, i) => {
            const dest = "/" + parts.slice(0, i + 1).join("/");
            return (
              <span key={dest}>
                <ChevronRight size={13} />
                <button
                  disabled={
                    !data?.roots.some(
                      (base) => dest === base || dest.startsWith(base + "/"),
                    )
                  }
                  onClick={() => go(dest)}
                >
                  {part}
                </button>
              </span>
            );
          })}
        </nav>
        <div className="sp-row">
          <input
            type="search"
            aria-label="Search directories"
            placeholder="Search directories..."
            value={search}
            onChange={(e) => {
              setSearch(e.target.value);
              choose("");
            }}
          />
          <label className="sp-check">
            <input
              type="checkbox"
              checked={hidden}
              onChange={(e) => {
                setHidden(e.target.checked);
                choose("");
              }}
            />
            Show hidden
          </label>
        </div>
        <div className="dir-list">
          {isFetching ? (
            <p role="status">Loading directories…</p>
          ) : error ? (
            <p role="alert" className="red">
              {error.message}. Try Home or check your permitted roots.
            </p>
          ) : !dirs?.length ? (
            <p>No directories found.</p>
          ) : (
            dirs.map((d) => (
              <div key={d.name} className={chosen === d.path ? "picked" : ""}>
                <button
                  onClick={() => choose(d.path)}
                  onDoubleClick={() => go(d.path)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") go(d.path);
                  }}
                >
                  <Folder />
                  <span className="truncate" title={d.name}>
                    {d.name}
                  </span>
                  {chosen === d.path && <Check />}
                </button>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={"Open " + d.name}
                  onClick={() => go(d.path)}
                >
                  <ChevronRight />
                </Button>
              </div>
            ))
          )}
        </div>
        <p className="mono truncate" title={chosen || current}>
          {chosen || current}
        </p>
      </div>
      <footer>
        <Button variant="outline" onClick={close}>
          Cancel
        </Button>
        <Button
          disabled={
            !data ||
            isFetching ||
            !!error ||
            (draft !== undefined && draft !== current)
          }
          onClick={() => select(chosen || current)}
        >
          Select Directory
        </Button>
      </footer>
    </Modal>
  );
}
