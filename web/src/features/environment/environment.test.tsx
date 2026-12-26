import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { ActionsContext } from "../workspaces/actions";
import type { Edge } from "../orchestration/useFlow";
import { inherited, resolve, type Override } from "../profiles/api";
import { ProfileBar } from "../profiles/ProfileBar";
import type { Entry, Scope, ServiceOverview, Variable } from "./api";
import EnvironmentPage from "./EnvironmentPage";
import { ImportFile } from "./ImportFile";
import { collect, select } from "./rows";
import { VariableDialog } from "./Variables";

const variable = (key: string, value: string | null, extra = {}): Variable => ({
  key,
  value,
  type: "plain",
  description: "",
  required: false,
  enabled: true,
  ...extra,
});
const entry = (
  key: string,
  value: string,
  source: string,
  extra = {},
): Entry => ({
  key,
  value,
  source,
  type: "plain",
  sensitive: false,
  required: false,
  status: "ok",
  overridden_sources: [],
  history: [],
  ...extra,
});
const scope: Scope = {
  inheritance: "developer",
  revision: "1",
  runtime: [],
  secrets: [
    {
      id: "s1",
      name: "DB",
      description: "",
      storage: "session",
      variable: "",
      status: "missing",
      used_by: ["DB_PASSWORD"],
    },
  ],
  variables: [
    variable("LOG_LEVEL", "info"),
    variable("DB_PASSWORD", null, { type: "secret", secret_id: "s1" }),
    variable("REGION", null, { required: true }),
  ],
};
const overview: ServiceOverview[] = [
  {
    service_id: "a",
    name: "Order API",
    execution_mode: "local",
    eligible: true,
    changed_keys: ["LOG_LEVEL"],
    restart_required: true,
    definitions: [
      variable("LOG_LEVEL", "debug"),
      variable("OLD", "x", { enabled: false }),
    ],
    revision: "a1",
    environment: {
      problems: [],
      files: [],
      inherited_system_count: 0,
      variables: [
        entry("PATH", "/usr/bin", "system"),
        entry("LOG_LEVEL", "debug", "service", {
          overridden_sources: ["workspace"],
        }),
        entry("REGION", "", "workspace", { status: "missing", value: null }),
      ],
    },
  },
];
const client = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false } } });
function wrap(ui: React.ReactNode, notify = vi.fn()) {
  render(
    <MemoryRouter>
      <QueryClientProvider client={client()}>
        <ActionsContext.Provider value={{ show: vi.fn(), notify }}>
          {ui}
        </ActionsContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
  return userEvent.setup();
}
type Call = { path: string; method: string; body: unknown };
function backend(answer: (call: Call) => unknown) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const call = {
        path: url.replace("/api/v1/", ""),
        method: init.method!,
        body: init.body ? JSON.parse(init.body as string) : undefined,
      };
      calls.push(call);
      const result = answer(call);
      return result instanceof Response
        ? result
        : new Response(JSON.stringify(result ?? {}));
    }),
  );
  return calls;
}
afterEach(() => vi.unstubAllGlobals());

describe("Variable rows", () => {
  const rows = collect(scope, overview, scope.secrets);
  const ids = (filter: Parameters<typeof select>[1], search = "") =>
    select(rows, filter, search).map((r) => r.id);
  it("joins definitions with resolved services", () => {
    expect(ids("workspace")).toEqual(["/LOG_LEVEL", "/DB_PASSWORD", "/REGION"]);
    expect(ids("services")).toEqual(["a/LOG_LEVEL", "a/OLD"]);
    expect(ids("secrets")).toEqual(["/DB_PASSWORD"]);
    expect(ids("missing")).toEqual(["/DB_PASSWORD", "/REGION"]);
    expect(ids("overridden")).toEqual(["/LOG_LEVEL", "a/LOG_LEVEL"]);
    expect(ids("all", "order")).toEqual(["a/LOG_LEVEL", "a/OLD"]);
  });
});

describe("Profile resolution", () => {
  const services = ["web", "api", "db", "job"].map((id) => ({
    id,
    name: id,
    execution_mode: (id === "db" ? "external" : "local") as
      "local" | "external",
  }));
  const edge = (source: string, target: string, extra = {}) =>
    ({
      source_service_id: source,
      target_service_id: target,
      relationship_type: "required",
      enabled: true,
      auto_start: target !== "db",
      ...extra,
    }) as Edge;
  const edges = [edge("web", "api"), edge("api", "db"), edge("web", "job")];
  const set = (values: Record<string, Partial<Override>>) =>
    Object.fromEntries(
      Object.entries(values).map(([k, v]) => [k, { ...inherited(k), ...v }]),
    );
  it("includes the dependency chain and reports exclusions", () => {
    const plan = resolve(
      set({ web: { participation: "root" } }),
      services,
      edges,
    );
    expect(plan.roots).toEqual(["web"]);
    expect(plan.dependencies.sort()).toEqual(["api", "db", "job"]);
    const broken = resolve(
      set({
        web: { participation: "root" },
        api: { participation: "excluded" },
      }),
      services,
      edges,
    );
    expect(broken.conflicts).toEqual(["web requires api, which is excluded"]);
    expect(broken.dependencies).toEqual(["job"]);
  });
  it("does not start dependencies of an external override", () => {
    const plan = resolve(
      set({
        web: { participation: "root" },
        api: { execution_mode: "external" },
      }),
      services,
      edges,
    );
    expect(plan.dependencies.sort()).toEqual(["api", "job"]);
  });
});

describe("Variable dialog", () => {
  it("sends a secret once and saves only its reference", async () => {
    const calls = backend(({ path }) =>
      path === "secret-storage" ? { persistent: false } : { id: "new" },
    );
    const save = vi.fn().mockResolvedValue(undefined);
    const close = vi.fn();
    const user = wrap(
      <VariableDialog workspace="w" secrets={[]} save={save} close={close} />,
    );
    await user.type(screen.getByLabelText("Key"), "DB_PASSWORD");
    await user.click(screen.getByRole("button", { name: "Secret" }));
    const input = screen.getByLabelText(/^Secret value/);
    expect(input).toHaveAttribute("type", "password");
    expect(await screen.findByText(/No system keyring/)).toBeVisible();
    await user.type(input, "tiger-lily");
    await user.click(screen.getByRole("button", { name: "Save variable" }));
    await waitFor(() => expect(close).toHaveBeenCalled());
    expect(calls.find((c) => c.path === "workspaces/w/secrets")?.body).toEqual({
      name: "DB_PASSWORD",
      storage: "session",
      variable: "",
      value: "tiger-lily",
    });
    expect(save.mock.calls[0][0]).toMatchObject({
      type: "secret",
      value: null,
      secret_id: "new",
    });
    expect(JSON.stringify(save.mock.calls)).not.toContain("tiger-lily");
    expect(input).not.toBeInTheDocument();
    expect(
      JSON.stringify({ ...localStorage, ...sessionStorage }),
    ).not.toContain("tiger-lily");
  });
});

describe("Environment page", () => {
  function setup() {
    const calls = backend(({ path, method }) => {
      if (method === "PUT") return scope;
      if (path.includes("/overview")) return overview;
      if (path.endsWith("/environment")) return scope;
      if (path.endsWith("/profiles"))
        return {
          selected_profile_id: "",
          applied_profile_id: "",
          applied_state: "",
          profiles: [],
        };
      if (path.endsWith("/services")) return [];
      return { id: "w", name: "Shop", color: "#818CF8", icon: "box" };
    });
    return { calls, user: wrap(<EnvironmentPage id="w" />) };
  }
  it("filters rows, names services to restart and edits inline", async () => {
    const { calls, user } = setup();
    const table = await screen.findByRole("table", {
      name: "Environment variables",
    });
    expect(within(table).getAllByRole("row")).toHaveLength(6);
    expect(
      screen.getByText(/Restart required: Order API \(LOG_LEVEL\)/),
    ).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Missing 2" }));
    expect(screen.getAllByRole("row")).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "All" }));
    await user.click(
      screen.getByRole("button", {
        name: "Edit value of LOG_LEVEL in Order API",
      }),
    );
    const input = screen.getByLabelText("Value of LOG_LEVEL");
    await user.clear(input);
    await user.type(input, "warn{Enter}");
    await waitFor(() =>
      expect(calls.some((c) => c.method === "PUT")).toBe(true),
    );
    const put = calls.find((c) => c.method === "PUT")!;
    expect(put.path).toBe("services/a/environment");
    expect(put.body).toMatchObject({
      revision: "a1",
      variables: [{ key: "LOG_LEVEL", value: "warn" }, { key: "OLD" }],
    });
  });
});

describe("Environment import", () => {
  it("defaults detected credentials to secret storage", async () => {
    const calls = backend(({ path }) =>
      path === "secret-storage"
        ? { persistent: false }
        : path.endsWith("/parse")
          ? {
              diagnostics: [],
              variables: [
                { key: "PORT", value: "80", line: 1, sensitive: false },
                { key: "TOKEN", value: null, line: 2, sensitive: true },
              ],
            }
          : new Response(null, { status: 204 }),
    );
    const close = vi.fn();
    const user = wrap(<ImportFile workspace="w" services={[]} close={close} />);
    await user.type(screen.getByLabelText("Contents"), "PORT=80");
    await user.click(screen.getByRole("button", { name: "Review" }));
    expect(await screen.findByLabelText("Import TOKEN as")).toHaveValue(
      "session",
    );
    await user.click(
      screen.getByRole("button", { name: "Import 2 variables" }),
    );
    await waitFor(() => expect(close).toHaveBeenCalled());
    expect(calls.find((c) => c.path.endsWith("/import"))?.body).toMatchObject({
      items: [
        { key: "PORT", as: "plain" },
        { key: "TOKEN", as: "secret", storage: "session" },
      ],
    });
  });
});

describe("Profile selector", () => {
  it("separates selection from application and previews before changing", async () => {
    const list = {
      selected_profile_id: "b",
      applied_profile_id: "a",
      applied_state: "applied",
      profiles: [
        { id: "a", name: "Full Stack" },
        { id: "b", name: "Backend" },
      ],
    };
    const calls = backend(({ path }) =>
      path.endsWith("/profiles")
        ? list
        : path.endsWith("/preview")
          ? {
              revision: "r1",
              warnings: [],
              steps: [],
              services: [
                {
                  service_id: "1",
                  name: "Order API",
                  changes: [
                    {
                      key: "TOKEN",
                      current: null,
                      target: null,
                      sensitive: true,
                      changed: true,
                    },
                  ],
                },
              ],
              transition: {
                from_name: "Full Stack",
                to_name: "Backend",
                start: [],
                stop: [{ service_id: "2", name: "Storefront" }],
                restart: [],
                keep: [],
                external: [],
                remote: [],
                conflicts: [],
              },
            }
          : path === "profiles/b/apply"
            ? { operation_id: "o" }
            : undefined,
    );
    const user = wrap(<ProfileBar workspace="w" />);
    expect(await screen.findByText("Applied: Full Stack")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Start profile" }));
    expect(
      within(await screen.findByLabelText("Will stop")).getByText("Storefront"),
    ).toBeVisible();
    expect(screen.getByText("•••••••• → ••••••••")).toBeInTheDocument();
    expect(calls.some((c) => c.path === "profiles/b/apply")).toBe(false);
    await user.click(screen.getByRole("button", { name: "Apply Profile" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path === "profiles/b/apply")?.body).toEqual({
        revision: "r1",
        include_manual: false,
      }),
    );
  });
});
