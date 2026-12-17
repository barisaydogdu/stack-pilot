import { useEffect, useRef, useState, type PointerEvent } from "react";
import { Link } from "react-router-dom";
import {
  Columns2,
  Maximize2,
  Minimize2,
  ChevronDown,
  ChevronUp,
  Pin,
  X,
  ArrowUpRight,
  SquareTerminal,
} from "lucide-react";
import { listen } from "../realtime/client";
import { Viewer, type Props, type Selection } from "./Viewer";

type Tab = { id: string; pinned: boolean };
type PanelProps = Omit<Props, "selection" | "select"> & {
  request?: { id: string };
  close?: () => void;
  onWorkspace?: (id: string) => void;
};
export default function Panel({
  workspace,
  items,
  names,
  global,
  request,
  close,
  onWorkspace,
}: PanelProps) {
  const [left, setLeft] = useState<Selection>({ services: [] });
  const [right, setRight] = useState<Selection>();
  const [tabs, setTabs] = useState<Tab[]>([]);
  const [max, maximize] = useState(false);
  const [collapsed, collapse] = useState(false);
  const [height, resize] = useState(
    () => Number(localStorage.getItem("log-height")) || 0,
  );
  const [ratio, split] = useState(50);
  const [unread, mark] = useState(new Set<string>());
  const container = useRef<HTMLDivElement>(null);
  const current = left.services.length === 1 ? left.services[0] : "";
  const selectedScope = useRef(workspace);
  useEffect(() => {
    if (selectedScope.current !== workspace) {
      setLeft({ services: [] });
      setRight(undefined);
      setTabs([]);
      selectedScope.current = workspace;
    }
  }, [workspace]);
  function choose(next: Selection, id?: string) {
    if (id && global && workspace !== id) {
      selectedScope.current = id;
      setRight(undefined);
      setTabs([]);
    }
    if (id && global) onWorkspace?.(id);
    setLeft(next);
  }
  useEffect(() => {
    if (!request) return;
    collapse(false);
    setLeft({ services: request.id ? [request.id] : [] });
  }, [request]);
  useEffect(() => {
    if (!current) return;
    setTabs((old) => {
      if (old.some((t) => t.id === current)) return old;
      const remaining = old.filter((t) =>
        items.some((item) => item.id === t.id),
      );
      if (remaining.length >= 8) {
        const i = remaining.findIndex((t) => !t.pinned);
        if (i < 0) return remaining;
        remaining.splice(i, 1);
      }
      return [...remaining, { id: current, pinned: false }];
    });
    mark((old) => {
      const next = new Set(old);
      next.delete(current);
      return next;
    });
  }, [current, items]);
  useEffect(() => {
    const seen = new Set(unread);
    return listen((e) => {
      if (
        e.type === "service.log" &&
        current &&
        e.service_id !== current &&
        !seen.has(e.service_id) &&
        tabs.some((t) => t.id === e.service_id)
      ) {
        seen.add(e.service_id);
        mark(new Set(seen));
      }
    });
  }, [current, tabs, unread]);
  function size(h: number) {
    const next = Math.round(
      Math.max(185, Math.min(window.innerHeight * 0.64, h)),
    );
    resize(next);
    localStorage.setItem("log-height", String(next));
  }
  function drag(e: PointerEvent) {
    if (e.currentTarget.hasPointerCapture(e.pointerId))
      size(window.innerHeight - e.clientY);
  }
  const common = { workspace, items, names, global };
  return (
    <div
      ref={container}
      className={
        "log-panel" + (max ? " maximized" : "") + (collapsed ? " folded" : "")
      }
      style={
        close && !max && !collapsed ? { height: height || "29dvh" } : undefined
      }
    >
      {close && !max && !collapsed && (
        <div
          className="log-resize"
          role="separator"
          aria-label="Resize log panel"
          tabIndex={0}
          onPointerDown={(e) => e.currentTarget.setPointerCapture(e.pointerId)}
          onPointerMove={drag}
          onKeyDown={(e) => {
            if (e.key === "ArrowUp" || e.key === "ArrowDown") {
              e.preventDefault();
              size(
                (height || window.innerHeight * 0.29) +
                  (e.key === "ArrowUp" ? 20 : -20),
              );
            }
          }}
        />
      )}
      <div className="log-head">
        <SquareTerminal size={16} />
        <strong>Logs</strong>
        <div className="log-tabs">
          <button
            aria-pressed={!left.services.length}
            onClick={() => {
              collapse(false);
              choose({ services: [] });
            }}
          >
            All Services
          </button>
          {left.services.length > 1 && (
            <button aria-pressed onClick={() => collapse(false)}>
              {left.services.length} selected
            </button>
          )}
          {tabs.map((tab) => {
            const item = items.find((i) => i.id === tab.id);
            if (!item) return null;
            return (
              <div key={tab.id} className={current === tab.id ? "active" : ""}>
                <button
                  onClick={() => {
                    collapse(false);
                    choose({ services: [tab.id] });
                  }}
                >
                  {unread.has(tab.id) && <i />}
                  {item.name}
                </button>
                <button
                  title={(tab.pinned ? "Unpin " : "Pin ") + item.name}
                  aria-pressed={tab.pinned}
                  onClick={() =>
                    setTabs(
                      tabs.map((t) =>
                        t === tab ? { ...t, pinned: !t.pinned } : t,
                      ),
                    )
                  }
                >
                  <Pin size={12} />
                </button>
                <button
                  title={"Close " + item.name}
                  onClick={() => {
                    setTabs(tabs.filter((t) => t !== tab));
                    if (current === tab.id) choose({ services: [] });
                  }}
                >
                  <X size={12} />
                </button>
              </div>
            );
          })}
        </div>
        {!collapsed && (
          <>
            <button
              title={right ? "Close split" : "Split vertically"}
              aria-pressed={!!right}
              onClick={() => {
                const next = items.find((i) => i.id !== current);
                setRight(
                  right ? undefined : { services: next ? [next.id] : [] },
                );
              }}
            >
              <Columns2 />
            </button>
            {close && (
              <Link
                title="Open workspace logs"
                to={"/workspaces/" + workspace + "/logs"}
              >
                <ArrowUpRight />
              </Link>
            )}
            <button
              title={max ? "Restore panel" : "Maximize panel"}
              onClick={() => maximize(!max)}
            >
              {max ? <Minimize2 /> : <Maximize2 />}
            </button>
          </>
        )}
        {close && (
          <>
            <button
              title={collapsed ? "Expand panel" : "Collapse panel"}
              onClick={() => {
                maximize(false);
                collapse(!collapsed);
              }}
            >
              {collapsed ? <ChevronUp /> : <ChevronDown />}
            </button>
            <button title="Close log panel" onClick={close}>
              <X />
            </button>
          </>
        )}
      </div>
      <div
        className="log-panes"
        style={
          right
            ? { gridTemplateColumns: ratio + "% 6px minmax(0,1fr)" }
            : undefined
        }
      >
        <Viewer {...common} selection={left} select={choose} />
        {right && (
          <>
            <div
              className="log-divider"
              role="separator"
              aria-orientation="vertical"
              aria-label="Resize split"
              tabIndex={0}
              onKeyDown={(e) => {
                if (e.key === "ArrowLeft" || e.key === "ArrowRight")
                  split(
                    Math.max(
                      25,
                      Math.min(75, ratio + (e.key === "ArrowRight" ? 5 : -5)),
                    ),
                  );
              }}
              onPointerDown={(e) =>
                e.currentTarget.setPointerCapture(e.pointerId)
              }
              onPointerMove={(e) => {
                const box = container.current?.getBoundingClientRect();
                if (box && e.currentTarget.hasPointerCapture(e.pointerId))
                  split(
                    Math.max(
                      25,
                      Math.min(75, ((e.clientX - box.left) * 100) / box.width),
                    ),
                  );
              }}
            />
            <Viewer
              {...common}
              selection={right}
              select={(s, id) => {
                if (id && global && id !== workspace) {
                  choose(s, id);
                  return;
                }
                setRight(s);
              }}
            />
          </>
        )}
      </div>
    </div>
  );
}
