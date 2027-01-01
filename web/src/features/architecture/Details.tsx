import type { ReactNode } from "react";
import { X } from "lucide-react";
import { Button } from "../../components/ui/button";
import { modes } from "../remote/api";
import type { Status } from "./api";
import {
  describe,
  reach,
  styles,
  subtitle,
  type Architecture,
  type Node,
  type Relation,
  type Style,
} from "./graph";

const unique = (list: string[]) => [...new Set(list)].join(", ");

function Panel({
  title,
  close,
  children,
}: {
  title: string;
  close?: () => void;
  children: ReactNode;
}) {
  return (
    <section className="arch-panel" aria-label="Architecture details">
      <div className="sp-row">
        <h2 className="grow">{title}</h2>
        {close && (
          <Button
            size="icon"
            variant="ghost"
            title="Close details"
            aria-label="Close details"
            onClick={close}
          >
            <X />
          </Button>
        )}
      </div>
      {children}
    </section>
  );
}

export function Legend({ a, list }: { a: Architecture; list: Relation[] }) {
  return (
    <Panel title="Legend">
      <p>
        {a.services.length} services, {list.length} connections. Select a
        service or an arrow for details. An arrow points to the service that is
        used.
      </p>
      <ul className="arch-legend">
        {(Object.keys(styles) as Style[]).map((s) => (
          <li key={s}>
            <svg width="44" height="8" aria-hidden="true">
              <path d="M0 4H44" className={"arch-line " + s} />
            </svg>
            {styles[s]}
          </li>
        ))}
      </ul>
      <p>
        Connections found in settings come from variables and environment files.
        They are suggestions and never change how services start.
      </p>
    </Panel>
  );
}

export function NodeDetails({
  node,
  status,
  list,
  name,
  open,
  close,
}: {
  node: Node;
  status?: Status;
  list: Relation[];
  name: (id: string) => string;
  open: (r: Relation) => void;
  close: () => void;
}) {
  const id = node.service_id;
  const affected = reach(list, id, "target", (r) => r.style === "required");
  const links = (
    title: string,
    items: Relation[],
    end: "source" | "target",
  ) => (
    <>
      <h3>{title}</h3>
      {items.length ? (
        <ul>
          {items.map((r) => (
            <li key={r.id}>
              <button className="flow-link" onClick={() => open(r)}>
                {name(r[end])}
              </button>
              <small>{styles[r.style]}</small>
            </li>
          ))}
        </ul>
      ) : (
        <p>None</p>
      )}
    </>
  );
  return (
    <Panel title={node.name} close={close}>
      <p>
        {subtitle(node)} · {modes[node.execution_mode]}
        {status && " · " + status.text}
      </p>
      <h3>Endpoints</h3>
      {node.endpoints.length ? (
        <ul>
          {node.endpoints.map((e) => (
            <li key={e.id}>
              {e.name} <code>{describe(e)}</code>
            </li>
          ))}
        </ul>
      ) : (
        <p>None</p>
      )}
      {links(
        "Uses",
        list.filter((r) => r.source === id),
        "target",
      )}
      {links(
        "Used by",
        list.filter((r) => r.target === id),
        "source",
      )}
      <h3>Affected if it stops</h3>
      <p>
        {affected.size
          ? [...affected].map(name).join(", ")
          : "No service requires it"}
      </p>
    </Panel>
  );
}

export function RelationDetails({
  relation: r,
  target,
  name,
  saving,
  save,
  close,
}: {
  relation: Relation;
  target: Node;
  name: (id: string) => string;
  saving: boolean;
  save: () => void;
  close: () => void;
}) {
  const endpoint = (match: (e: Node["endpoints"][number]) => boolean) => {
    const e = target.endpoints.find(match);
    return e ? e.name + " (" + describe(e) + ")" : "no specific endpoint";
  };
  return (
    <Panel title={name(r.source) + " → " + name(r.target)} close={close}>
      {r.dependencies.map((d) => (
        <section key={d.id}>
          <h3>
            {d.enabled
              ? styles[d.relationship_type as Style]
              : styles.disabled + " (" + d.relationship_type + ")"}
          </h3>
          <p>Uses {endpoint((e) => e.id === d.target_endpoint_id)}</p>
          {d.enabled && d.relationship_type !== "informational" && (
            <p>
              Waits until {name(r.target)} is {d.startup_condition}
              {d.auto_start && ". Starts it automatically"}
            </p>
          )}
        </section>
      ))}
      {r.connections.map((c) => (
        <section key={c.target_endpoint_key}>
          <h3>{styles.inferred}</h3>
          <p>Uses {endpoint((e) => e.key === c.target_endpoint_key)}</p>
          <p>
            {c.kind === "reference"
              ? "Service reference in "
              : "Matching address in "}
            <code>{unique(c.variables)}</code>
          </p>
          {c.shared && (
            <p>
              This variable is shared by all local services, so {name(r.source)}{" "}
              may not use it.
            </p>
          )}
        </section>
      ))}
      {!r.dependencies.length && (
        <>
          <Button size="sm" disabled={saving} onClick={save}>
            Save as informational link
          </Button>
          <p>
            Documents the connection without changing the startup order. You can
            make it a required dependency in the service details.
          </p>
        </>
      )}
    </Panel>
  );
}
