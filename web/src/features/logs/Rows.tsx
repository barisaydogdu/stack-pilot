import { memo, useLayoutEffect, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Copy, ChevronRight, ArrowDownToLine } from "lucide-react";
import { Modal, useCopy } from "../services/common";
import { ids, type Field, type Entry } from "./feed";

export type Context = {
  global: boolean;
  names: Map<string, string>;
  services: Map<string, string>;
  correlate: (key: Field, value: string, workspace: string) => void;
};
export type Display = {
  wrap: boolean;
  timestamp: boolean;
  service: boolean;
  stream: boolean;
};
const labels = {
  request_id: "Request ID",
  trace_id: "Trace ID",
  correlation_id: "Correlation ID",
};

function Tree({ value }: { value: unknown }) {
  if (!value || typeof value !== "object") return <>{JSON.stringify(value)}</>;
  return (
    <details>
      <summary>
        {Array.isArray(value) ? "Array" : "Object"} ·{" "}
        {Object.keys(value).length}
      </summary>
      {Object.entries(value).map(([key, v]) => (
        <div key={key} className="pl-4">
          <b>{key}</b> <Tree value={v} />
        </div>
      ))}
    </details>
  );
}

function Inspector({
  row,
  context,
  close,
}: {
  row: Entry;
  context: Context;
  close: () => void;
}) {
  const copy = useCopy(),
    r = row.data,
    original = r.original ?? r.message;
  const fields = r.structured ? JSON.parse(original) : null;
  const json = JSON.stringify(fields ?? row, null, 2);
  return (
    <Modal title="Log details" kind="drawer log-inspector" close={close}>
      <div className="sp-body">
        <div className="review">
          {Object.entries({
            Timestamp: row.timestamp,
            Workspace: context.names.get(row.workspace_id) ?? row.workspace_id,
            Service: context.services.get(row.service_id) ?? r.service_name,
            Execution: row.execution_id,
            Level: r.level,
            Stream: r.stream,
            "Source time": r.source_timestamp,
          }).map(
            ([key, value]) =>
              value && (
                <div key={key}>
                  <span>{key}</span>
                  <code>{value}</code>
                </div>
              ),
          )}
        </div>
        {ids.map(
          (key) =>
            r[key] && (
              <div key={key} className="sp-row">
                <button
                  className="accent"
                  onClick={() => {
                    context.correlate(key, r[key]!, row.workspace_id);
                    close();
                  }}
                >
                  Filter by {labels[key]} · {r[key]}
                </button>
                <button
                  title={"Copy " + labels[key]}
                  onClick={() => copy(r[key]!)}
                >
                  <Copy />
                </button>
              </div>
            ),
        )}
        <h3>Message</h3>
        <pre>{r.message}</pre>
        <button onClick={() => copy(r.message)}>Copy message</button>
        {fields && (
          <>
            <h3>Fields</h3>
            <Tree value={fields} />
          </>
        )}
        <h3>Formatted JSON</h3>
        <pre>{json}</pre>
        <button onClick={() => copy(json)}>Copy JSON</button>
        <h3>Sanitized original</h3>
        <pre>{original}</pre>
        <button onClick={() => copy(original)}>Copy original</button>
      </div>
    </Modal>
  );
}
function highlighted(row: Entry) {
  const { message } = row.data;
  if (!row.matches?.length) return message;
  let end = 0;
  const parts = row.matches.map(([a, b]) => {
    const part = (
      <span key={a}>
        {message.slice(end, a)}
        <mark>{message.slice(a, b)}</mark>
      </span>
    );
    end = b;
    return part;
  });
  return (
    <>
      {parts}
      {message.slice(end)}
    </>
  );
}
const Line = memo(function Line({
  row,
  context,
  display,
  inspect,
}: {
  row: Entry;
  context: Context;
  display: Display;
  inspect: (r: Entry) => void;
}) {
  const r = row.data,
    name = context.services.get(row.service_id) ?? r.service_name;
  const workspace = context.names.get(row.workspace_id) ?? row.workspace_id;
  return (
    <div
      className={
        "log-line " + r.level + (r.stream === "system" ? " system" : "")
      }
      data-sequence={row.sequence}
    >
      <button aria-label="Inspect log" onClick={() => inspect(row)}>
        <ChevronRight size={13} />
      </button>
      {display.timestamp && (
        <time title={row.timestamp}>
          {new Date(row.timestamp).toISOString().slice(11, 23)}
        </time>
      )}
      {context.global && (
        <span className="log-name" title={workspace}>
          {workspace}
        </span>
      )}
      {display.service && (
        <span title={name} className="log-name">
          <i
            style={{
              backgroundColor:
                "hsl(" +
                ((row.service_id.charCodeAt(0) * 17 +
                  row.service_id.charCodeAt(1) * 5) %
                  360) +
                " 60% 63%)",
            }}
          />
          {name}
        </span>
      )}
      {display.stream && <span className="log-stream">{r.stream}</span>}
      <b>{r.level}</b>
      <span
        className="log-content"
        onClick={() => {
          if (!window.getSelection()?.toString()) inspect(row);
        }}
      >
        {highlighted(row)}
        {r.truncated && <strong> [truncated]</strong>}
        {ids.map(
          (key) =>
            r[key] && (
              <button
                key={key}
                title={"Filter by " + labels[key]}
                onClick={(e) => {
                  e.stopPropagation();
                  context.correlate(key, r[key]!, row.workspace_id);
                }}
              >
                {r[key]}
              </button>
            ),
        )}
      </span>
    </div>
  );
});

type Props = {
  rows: Entry[];
  context: Context;
  display: Display;
  follow: boolean;
  setFollow: (value: boolean) => void;
  target?: Entry;
};
export function Rows({
  rows,
  context,
  display,
  follow,
  setFollow,
  target,
}: Props) {
  const parent = useRef<HTMLDivElement>(null);
  const [selected, inspect] = useState<Entry>();
  const list = useVirtualizer({
    count: rows.length,
    getScrollElement: () => parent.current,
    estimateSize: () => 22,
    overscan: 10,
    getItemKey: (i) => rows[i].instance_id + rows[i].sequence,
  });
  const total = list.getTotalSize();
  useLayoutEffect(() => {
    list.measure();
  }, [display, list]);
  useLayoutEffect(() => {
    if (follow && parent.current) parent.current.scrollTop = total;
  }, [total, follow, rows, list]);
  useLayoutEffect(() => {
    if (target) {
      const index = rows.indexOf(target);
      if (index >= 0) list.scrollToIndex(index, { align: "center" });
    }
  }, [target, list, rows]);
  const previous = useRef(0);
  return (
    <>
      <div
        className={"log-scroll mono" + (display.wrap ? " wrap" : "")}
        ref={parent}
        onScroll={(e) => {
          const { scrollTop, scrollHeight, clientHeight } = e.currentTarget;
          if (
            scrollTop < previous.current &&
            scrollHeight - clientHeight - scrollTop > 4
          )
            setFollow(false);
          previous.current = scrollTop;
        }}
      >
        <div style={{ height: total, position: "relative" }}>
          {list.getVirtualItems().map((item) => (
            <div
              key={item.key}
              data-index={item.index}
              ref={list.measureElement}
              className={
                "log-item" + (target === rows[item.index] ? " focused" : "")
              }
              style={{ transform: "translateY(" + item.start + "px)" }}
            >
              <Line
                row={rows[item.index]}
                context={context}
                display={display}
                inspect={inspect}
              />
            </div>
          ))}
        </div>
      </div>
      {!follow && (
        <button className="log-jump" onClick={() => setFollow(true)}>
          <ArrowDownToLine /> Jump to Latest
        </button>
      )}
      {selected && (
        <Inspector
          row={selected}
          context={context}
          close={() => inspect(undefined)}
        />
      )}
    </>
  );
}
