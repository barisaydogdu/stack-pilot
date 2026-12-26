import type {
  Entry,
  Kind,
  Scope,
  Secret,
  ServiceOverview,
  Variable,
} from "./api";

export type Row = {
  id: string;
  key: string;
  owner: string; // empty for the workspace, otherwise a service ID
  label: string;
  source: string;
  detail?: string;
  type: Kind;
  value: string | null;
  masked: boolean;
  required: boolean;
  status: "ok" | "empty" | "missing" | "unresolved" | "disabled";
  overrides: string[]; // sources this row wins over
  overriddenIn: string[]; // services that replace a workspace value
  definition?: Variable;
};
export const filters = {
  all: "All",
  workspace: "Workspace",
  services: "Services",
  secrets: "Secrets",
  missing: "Missing",
  overridden: "Overridden",
};
export type Filter = keyof typeof filters;

const find = (o: ServiceOverview, key: string) =>
  o.environment?.variables.find((e) => e.key === key);
const broken = (s: string) => s === "missing" || s === "unresolved";

export function collect(
  scope: Scope,
  overview: ServiceOverview[],
  secrets: Secret[],
): Row[] {
  const available = (v: Variable) =>
    ["stored", "available"].includes(
      secrets.find((s) => s.id === v.secret_id)?.status ?? "",
    );
  const own = (v: Variable): Row["status"] =>
    !v.enabled
      ? "disabled"
      : v.type === "secret"
        ? available(v)
          ? "ok"
          : "missing"
        : v.value === null
          ? v.required
            ? "missing"
            : "ok"
          : v.value === ""
            ? "empty"
            : "ok";
  const rows: Row[] = scope.variables.map((v) => {
    const entries = overview
      .filter((o) => o.eligible)
      .flatMap((o) => {
        const entry = find(o, v.key);
        return entry ? [{ name: o.name, entry }] : [];
      });
    let status = own(v);
    // Another scope can supply a value that is only declared here.
    if (v.enabled && entries.length) {
      if (status === "missing" && v.type !== "secret")
        status = entries.some((x) => broken(x.entry.status)) ? "missing" : "ok";
      else if (status !== "missing")
        status =
          entries.find(
            (x) => x.entry.source === "workspace" && broken(x.entry.status),
          )?.entry.status ?? status;
    }
    return {
      id: "/" + v.key,
      key: v.key,
      owner: "",
      label: "Workspace",
      source: "workspace",
      type: v.type,
      value: v.value,
      masked: v.type === "secret",
      required: v.required,
      status,
      overrides: [],
      overriddenIn: entries
        .filter((x) => !["system", "workspace"].includes(x.entry.source))
        .map((x) => x.name),
      definition: v,
    };
  });
  for (const o of overview) {
    const seen = new Set<string>();
    const add = (key: string, entry?: Entry) => {
      const definition = o.definitions.find((v) => v.key === key);
      seen.add(key);
      const current = definition && (!entry || entry.source === "service");
      rows.push({
        id: o.service_id + "/" + key,
        key,
        owner: o.service_id,
        label: o.name,
        source: entry?.source ?? "service",
        detail: entry?.detail,
        type: entry?.type ?? definition!.type,
        // Show the expression that was saved. The inspector resolves it.
        value: current ? definition.value : (entry?.value ?? null),
        masked: current ? definition.type === "secret" : !!entry?.sensitive,
        required: !!(entry?.required || definition?.required),
        status: entry?.status ?? own(definition!),
        overrides: entry?.overridden_sources ?? [],
        overriddenIn: [],
        definition,
      });
    };
    for (const e of o.environment?.variables ?? [])
      if (!["system", "workspace"].includes(e.source)) add(e.key, e);
    for (const v of o.definitions) if (!seen.has(v.key)) add(v.key);
  }
  return rows;
}

export function select(rows: Row[], filter: Filter, search: string) {
  const text = search.trim().toLowerCase();
  return rows.filter(
    (r) =>
      (filter === "all" ||
        (filter === "workspace" && !r.owner) ||
        (filter === "services" && !!r.owner) ||
        (filter === "secrets" && r.type === "secret") ||
        (filter === "missing" && broken(r.status)) ||
        (filter === "overridden" &&
          r.overrides.length + r.overriddenIn.length > 0)) &&
      [r.key, r.label, r.masked ? "" : r.value, r.definition?.description]
        .join(" ")
        .toLowerCase()
        .includes(text),
  );
}
