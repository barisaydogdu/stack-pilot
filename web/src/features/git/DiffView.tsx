import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Clipboard, Search } from "lucide-react";
import { Button } from "../../components/ui/button";
import { request } from "../../services/api";
import { Modal, useCopy } from "../services/common";
import type { Diff } from "./api";

const signs: Record<string, string> = { added: "+", removed: "−" };
type Line = Diff["lines"][number];

// Every line is plain text. Repository content is never interpreted.
export function DiffBody({ diff: d }: { diff: Diff }) {
  const copy = useCopy();
  const [search, setSearch] = useState("");
  const [closed, close] = useState<number[]>([]);
  if (d.protected || d.binary || (!d.lines.length && d.message))
    return (
      <p className="sp-warning">
        {d.protected
          ? d.message
          : d.binary
            ? "Binary file. Its content is not shown."
            : d.message}
      </p>
    );
  const hunks: { head?: Line; lines: Line[] }[] = [];
  for (const l of d.lines)
    if (l.kind === "hunk") hunks.push({ head: l, lines: [] });
    else {
      if (!hunks.length) hunks.push({ lines: [] });
      hunks[hunks.length - 1].lines.push(l);
    }
  const needle = search.toLowerCase();
  const found = (l: Line) => !!needle && l.text.toLowerCase().includes(needle);
  const matches = d.lines.filter(found).length;
  const all = hunks.map((_, i) => i);
  return (
    <>
      <div className="service-toolbar">
        <span>
          <b className="added">+{d.added}</b>{" "}
          <b className="removed">−{d.removed}</b>
        </span>
        <div className="search">
          <Search />
          <input
            aria-label="Search in diff"
            placeholder="Search in diff..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          {needle && <small role="status">{matches} lines</small>}
        </div>
        <Button
          className="text-btn"
          variant="outline"
          size="sm"
          onClick={() => close(closed.length ? [] : all)}
        >
          {closed.length ? "Expand All" : "Collapse All"}
        </Button>
        <Button
          className="text-btn"
          variant="outline"
          size="sm"
          onClick={() =>
            copy(
              d.lines
                .map(
                  (l) =>
                    ({ added: "+", removed: "-", context: " " })[l.kind] ?? "",
                )
                .map((sign, i) => sign + d.lines[i].text)
                .join("\n"),
            )
          }
        >
          <Clipboard />
          Copy
        </Button>
      </div>
      {d.truncated && (
        <p className="sp-warning">
          This diff is too large. Only its first part is shown.
        </p>
      )}
      {!d.lines.length && <p>No textual change, for example only a rename.</p>}
      <div className="diff" tabIndex={0} role="region" aria-label="Diff">
        {hunks.map((h, i) => {
          const hide = closed.includes(i);
          return (
            <div key={i}>
              {h.head && (
                <button
                  className="hunk"
                  aria-expanded={!hide}
                  onClick={() =>
                    close(hide ? closed.filter((x) => x !== i) : [...closed, i])
                  }
                >
                  {hide ? <ChevronRight /> : <ChevronDown />}
                  {h.head.text}
                </button>
              )}
              {!hide && (
                <table>
                  <tbody>
                    {h.lines.map((l, n) => (
                      <tr
                        key={n}
                        className={l.kind + (found(l) ? " match" : "")}
                      >
                        <td className="line">{l.old || ""}</td>
                        <td className="line">{l.new || ""}</td>
                        <td className="sign">
                          <span aria-hidden="true">{signs[l.kind] ?? ""}</span>
                          {signs[l.kind] && (
                            <span className="sr-only">{l.kind}</span>
                          )}
                        </td>
                        <td>
                          <code>{l.text}</code>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
          );
        })}
      </div>
    </>
  );
}

export function DiffDialog({
  path,
  title,
  close,
}: {
  path: string;
  title: string;
  close: () => void;
}) {
  const { data, error } = useQuery({
    queryKey: ["git-diff", path],
    queryFn: ({ signal }) => request<Diff>(path, "GET", undefined, signal),
    staleTime: 0,
    gcTime: 0, // source code leaves memory with the dialog
  });
  return (
    <Modal title={title} close={close} kind="diff-modal">
      <div className="sp-body">
        {data?.original_path && <p>Renamed from {data.original_path}</p>}
        {data ? (
          <DiffBody diff={data} />
        ) : error ? (
          <p role="alert" className="red">
            {error.message}
          </p>
        ) : (
          <p role="status">Loading diff…</p>
        )}
      </div>
    </Modal>
  );
}
