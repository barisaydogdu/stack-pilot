import { Graph, layout } from "@dagrejs/dagre";
import { getBezierPath, Position } from "@xyflow/react";
import type { Edge as Dependency } from "../orchestration/useFlow";
import { categories, protocols, types, type Service } from "../services/model";

export type Node = Pick<
  Service,
  | "name"
  | "category"
  | "project_type"
  | "execution_mode"
  | "enabled"
  | "endpoints"
> & { service_id: string };
export type Connection = {
  source_service_id: string;
  target_service_id: string;
  target_endpoint_key: string;
  kind: "reference" | "address";
  variables: string[];
  shared: boolean;
};
export type Architecture = {
  profile_id: string;
  services: Node[];
  dependencies: Dependency[];
  connections: Connection[];
};
export type Style =
  "required" | "optional" | "informational" | "disabled" | "inferred";
// One arrow per pair of services, however many links it stands for.
export type Relation = {
  id: string;
  source: string;
  target: string;
  style: Style;
  label: string;
  dependencies: Dependency[];
  connections: Connection[];
};
export type Point = { x: number; y: number };
export type Positions = Record<string, Point>;

export const size = { width: 224, height: 88 };
export const styles: Record<Style, string> = {
  required: "Required dependency",
  optional: "Optional dependency",
  informational: "Informational link",
  disabled: "Disabled dependency",
  inferred: "Found in settings",
};
export const tiers = [
  { name: "Frontend", categories: ["frontend"], color: "#257de0" },
  { name: "Gateway", categories: ["gateway"], color: "#d28e05" },
  {
    name: "Services",
    categories: ["backend", "worker", "consumer", "scheduler", "custom"],
    color: "#6a4ce2",
  },
  {
    name: "Data and infrastructure",
    categories: ["database", "cache", "message_broker", "infrastructure"],
    color: "#00966f",
  },
];
export const tierOf = (n: Node) =>
  Math.max(
    0,
    tiers.findIndex((t) => t.categories.includes(n.category)),
  );

const order: Style[] = ["required", "optional", "informational", "disabled"];
const styleOf = (d: Dependency) =>
  d.enabled ? (d.relationship_type as Style) : "disabled";
export const describe = (e: Node["endpoints"][number]) =>
  (protocols[e.protocol] ?? e.protocol) + " :" + e.port;

export function relations(
  a: Architecture,
  show: { inferred: boolean; shared: boolean },
): Relation[] {
  const nodes = new Map(a.services.map((n) => [n.service_id, n]));
  const found = new Map<string, Relation>();
  const at = (source: string, target: string) => {
    const id = source + ">" + target;
    let r = found.get(id);
    if (!r) {
      r = {
        id,
        source,
        target,
        style: "inferred",
        label: "",
        dependencies: [],
        connections: [],
      };
      found.set(id, r);
    }
    return r;
  };
  for (const d of a.dependencies)
    at(d.source_service_id!, d.target_service_id).dependencies.push(d);
  for (const c of a.connections)
    if (c.shared ? show.shared : show.inferred)
      at(c.source_service_id, c.target_service_id).connections.push(c);
  return [...found.values()].map((r) => {
    const endpoints = nodes.get(r.target)?.endpoints ?? [];
    const used = endpoints.filter(
      (e) =>
        r.dependencies.some((d) => d.target_endpoint_id === e.id) ||
        r.connections.some((c) => c.target_endpoint_key === e.key),
    );
    return {
      ...r,
      style:
        order.find((s) => r.dependencies.some((d) => styleOf(d) === s)) ??
        "inferred",
      label: used.map(describe).join(", "),
    };
  });
}

// Tiers run from left to right. Invisible anchors between them keep every
// service inside its tier, and dagre orders the rest.
export function arrange(services: Node[], list: Relation[]): Positions {
  const g = new Graph();
  g.setGraph({ rankdir: "LR", nodesep: 28, ranksep: 20 });
  const tier = new Map(services.map((n) => [n.service_id, tierOf(n)]));
  for (const n of services) g.setNode(n.service_id, { ...size });
  const used = tiers
    .map((_, i) => i)
    .filter((i) => [...tier.values()].includes(i));
  used.slice(1).forEach((next, i) => {
    const anchor = "tier " + next;
    g.setNode(anchor, { width: 1, height: 1 });
    for (const [id, t] of tier)
      if (t === used[i]) g.setEdge(id, anchor, { weight: 1 });
      else if (t === next) g.setEdge(anchor, id, { weight: 1 });
  });
  for (const r of list) {
    const back = tier.get(r.source)! > tier.get(r.target)!;
    const [v, w] = back ? [r.target, r.source] : [r.source, r.target];
    g.setEdge(v, w, {
      weight: 8,
      width: r.label.length * 6.5,
      height: 16,
      labelpos: "c",
    });
  }
  layout(g);
  return Object.fromEntries(
    services.map((n) => {
      const { x, y } = g.node(n.service_id) as Point;
      return [n.service_id, { x: x - size.width / 2, y: y - size.height / 2 }];
    }),
  );
}

// Every service that can be reached by following arrows in one direction.
export function reach(
  list: Relation[],
  id: string,
  from: "source" | "target",
  follow: (r: Relation) => boolean = () => true,
) {
  const to = from === "source" ? "target" : "source";
  const seen = new Set<string>();
  const queue = [id];
  for (let next = queue.pop(); next; next = queue.pop())
    for (const r of list)
      if (r[from] === next && r[to] !== id && !seen.has(r[to]) && follow(r)) {
        seen.add(r[to]);
        queue.push(r[to]);
      }
  return seen;
}

export const subtitle = (n: Node) =>
  (categories[n.category] ?? n.category) +
  " · " +
  (types[n.project_type] ?? n.project_type);

// Mermaid reads entity codes inside quoted labels.
const quoted = (s: string) =>
  '"' + s.replace(/[#"<>&`]/g, (c) => "#" + c.charCodeAt(0) + ";") + '"';

export function mermaid(a: Architecture, list: Relation[]) {
  const key = new Map(a.services.map((n, i) => [n.service_id, "s" + (i + 1)]));
  const lines = ["flowchart LR"];
  tiers.forEach((t, i) => {
    const members = a.services.filter((n) => tierOf(n) === i);
    if (!members.length) return;
    lines.push("  subgraph t" + i + "[" + quoted(t.name) + "]");
    for (const n of members)
      lines.push(
        "    " +
          key.get(n.service_id) +
          "[" +
          quoted(n.name + " (" + subtitle(n) + ")") +
          "]",
      );
    lines.push("  end");
  });
  for (const r of list)
    lines.push(
      "  " +
        key.get(r.source) +
        (r.style === "required" ? " -->" : " -.->") +
        (r.label ? "|" + quoted(r.label) + "|" : "") +
        " " +
        key.get(r.target),
    );
  return lines.join("\n") + "\n";
}

const escaped = (s: string) =>
  s.replace(/[&<>"']/g, (c) => "&#" + c.charCodeAt(0) + ";");
const short = (s: string, max: number) =>
  s.length > max ? s.slice(0, max - 1) + "…" : s;
const dashes: Record<Style, string> = {
  required: "",
  optional: "9 5",
  informational: "3 4",
  disabled: "2 7",
  inferred: "6 4",
};

// A standalone drawing with a light background. It needs no fonts or styles
// of this application.
export function svg(a: Architecture, list: Relation[], at: Positions) {
  const margin = 32;
  const all = a.services.map((n) => at[n.service_id]);
  const left = Math.min(...all.map((p) => p.x)) - margin;
  const top = Math.min(...all.map((p) => p.y)) - margin;
  const width = Math.max(...all.map((p) => p.x)) + size.width + margin - left;
  const height = Math.max(...all.map((p) => p.y)) + size.height + margin - top;
  const lines = list.map((r) => {
    const from = at[r.source];
    const to = at[r.target];
    const [path, x, y] = getBezierPath({
      sourceX: from.x + size.width,
      sourceY: from.y + size.height / 2,
      sourcePosition: Position.Right,
      targetX: to.x,
      targetY: to.y + size.height / 2,
      targetPosition: Position.Left,
    });
    const color = r.style === "required" ? "#515a70" : "#8a93a8";
    const label = escaped(short(r.label, 40));
    return (
      `<path d="${path}" fill="none" stroke="${color}" stroke-width="1.5" stroke-dasharray="${dashes[r.style]}" marker-end="url(#arrow)"/>` +
      (label &&
        `<text x="${x}" y="${y - 5}" text-anchor="middle" font-size="11" fill="#515a70" stroke="white" stroke-width="4" paint-order="stroke">${label}</text>`)
    );
  });
  const boxes = a.services.map((n) => {
    const { x, y } = at[n.service_id];
    const ports = n.endpoints.map(describe).join(", ");
    return (
      `<g transform="translate(${x} ${y})"${n.enabled ? "" : ' opacity="0.5"'}>` +
      `<rect width="${size.width}" height="${size.height}" rx="9" fill="white" stroke="#cbd0dd"/>` +
      `<rect width="4" height="${size.height - 18}" y="9" rx="2" fill="${tiers[tierOf(n)].color}"/>` +
      `<text x="16" y="28" font-size="14" font-weight="600" fill="#1c2030">${escaped(short(n.name, 25))}</text>` +
      `<text x="16" y="48" font-size="11" fill="#636c80">${escaped(short(subtitle(n), 34))}</text>` +
      `<text x="16" y="68" font-size="11" fill="#515a70">${escaped(short(ports, 34))}</text></g>`
    );
  });
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${left} ${top} ${width} ${height}" width="${width}" height="${height}" font-family="system-ui, sans-serif">` +
    `<defs><marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0L10 5L0 10z" fill="#515a70"/></marker></defs>` +
    `<rect x="${left}" y="${top}" width="${width}" height="${height}" fill="white"/>` +
    lines.join("") +
    boxes.join("") +
    "</svg>\n"
  );
}
