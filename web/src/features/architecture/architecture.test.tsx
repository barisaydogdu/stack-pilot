import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ActionsContext } from "../workspaces/actions";
import ArchitecturePage from "./ArchitecturePage";
import {
  arrange,
  mermaid,
  reach,
  relations,
  size,
  svg,
  type Architecture,
  type Connection,
  type Node,
} from "./graph";

const node = (id: string, category: string, port = 0): Node => ({
  service_id: id,
  name: id.toUpperCase(),
  category,
  project_type: "go",
  execution_mode: "local",
  enabled: true,
  endpoints: port
    ? [
        {
          id: id + "-ep",
          key: "main",
          name: "Main",
          protocol: "http",
          host: "127.0.0.1",
          port,
          path: "",
          is_primary: true,
        },
      ]
    : [],
});
const needs = (source: string, target: string, type = "required") => ({
  id: source + target,
  source_service_id: source,
  target_service_id: target,
  target_endpoint_id: "",
  relationship_type: type,
  startup_condition: "running",
  auto_start: true,
  startup_timeout_ms: 30000,
  enabled: true,
});
const found = (
  source: string,
  target: string,
  patch: Partial<Connection> = {},
): Connection => ({
  source_service_id: source,
  target_service_id: target,
  target_endpoint_key: "main",
  kind: "address",
  variables: ["DATABASE_URL"],
  shared: false,
  ...patch,
});
const shop: Architecture = {
  profile_id: "",
  services: [
    node("db", "database", 5432),
    node("api", "backend", 8080),
    node("web", "frontend", 3000),
    node("jobs", "worker"),
  ],
  dependencies: [needs("web", "api"), needs("jobs", "api", "optional")],
  connections: [
    found("api", "db"),
    found("web", "api", { kind: "reference", variables: ["API_URL"] }),
    found("jobs", "db", { shared: true }),
  ],
};
const all = { inferred: true, shared: true };

describe("relations", () => {
  it("merges saved and found links of one pair", () => {
    const list = relations(shop, { inferred: true, shared: false });
    expect(list.map((r) => [r.id, r.style, r.label])).toEqual([
      ["web>api", "required", "HTTP :8080"],
      ["jobs>api", "optional", ""],
      ["api>db", "inferred", "HTTP :5432"],
    ]);
  });
  it("hides found links on request", () => {
    expect(relations(shop, { inferred: false, shared: false })).toHaveLength(2);
    expect(relations(shop, all)).toHaveLength(4);
  });
  it("shows a disabled dependency as disabled", () => {
    const a = {
      ...shop,
      connections: [],
      dependencies: [{ ...needs("web", "api"), enabled: false }],
    };
    expect(relations(a, all)[0].style).toBe("disabled");
  });
});

describe("arrange", () => {
  it("keeps tiers in order, also for links that point backwards", () => {
    const a = {
      ...shop,
      dependencies: [
        ...shop.dependencies,
        needs("db", "web", "informational"),
        needs("api", "jobs", "informational"),
      ],
    };
    const at = arrange(a.services, relations(a, all));
    expect(at.web.x + size.width).toBeLessThan(at.api.x);
    expect(at.web.x + size.width).toBeLessThan(at.jobs.x);
    expect(at.api.x + size.width).toBeLessThan(at.db.x);
    expect(at.jobs.x + size.width).toBeLessThan(at.db.x);
  });
  it("places unconnected services without overlap", () => {
    const list = [1, 2, 3].map((n) => node("s" + n, "backend"));
    const y = Object.values(arrange(list, [])).map((p) => p.y);
    y.sort((a, b) => a - b);
    expect(y[1] - y[0]).toBeGreaterThanOrEqual(size.height);
    expect(y[2] - y[1]).toBeGreaterThanOrEqual(size.height);
  });
});

it("follows arrows transitively and survives cycles", () => {
  const list = relations(
    { ...shop, dependencies: [...shop.dependencies, needs("db", "web")] },
    all,
  );
  expect([...reach(list, "web", "source")].sort()).toEqual(["api", "db"]);
  expect([
    ...reach(list, "api", "target", (r) => r.style === "required"),
  ]).toEqual(["web", "db"]);
});

describe("export", () => {
  const a = {
    ...shop,
    services: shop.services.map((n) =>
      n.service_id === "api" ? { ...n, name: 'A"<b>&#' } : n,
    ),
  };
  const list = relations(a, all);
  it("writes Mermaid with escaped names", () => {
    const text = mermaid(a, list);
    expect(text).toContain('subgraph t0["Frontend"]');
    expect(text).toContain('s2["A#34;#60;b#62;#38;#35; (Backend · Go)"]');
    expect(text).toContain('s3 -->|"HTTP :8080"| s2');
    expect(text).toContain('s2 -.->|"HTTP :5432"| s1');
  });
  it("writes well-formed SVG", () => {
    const doc = new DOMParser().parseFromString(
      svg(a, list, arrange(a.services, list)),
      "image/svg+xml",
    );
    expect(doc.querySelector("parsererror")).toBeNull();
    expect(doc.querySelectorAll("g")).toHaveLength(4);
    expect(doc.documentElement.textContent).toContain('A"<b>&#');
  });
});

describe("page", () => {
  const calls: { path: string; body?: unknown }[] = [];
  let reply: unknown = shop;
  const notify = vi.fn();
  beforeEach(() => {
    calls.length = 0;
    reply = shop;
    vi.stubGlobal(
      "ResizeObserver",
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
      const path = String(url).replace("/api/v1/", "");
      calls.push({
        path,
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
      });
      if (path.includes("/architecture")) return Response.json(reply);
      if (path.endsWith("/profiles"))
        return Response.json({
          selected_profile_id: "",
          applied_profile_id: "",
          applied_state: "",
          profiles: [{ id: "lean", name: "Lean" }],
        });
      if (path.endsWith("/health"))
        return Response.json({ "api-ep": { state: "unhealthy" } });
      if (path.endsWith("/runtime"))
        return Response.json([{ service_id: "api", state: "running" }]);
      if (path.endsWith("/connections")) return Response.json([]);
      return Response.json({ id: "ws", name: "Shop" });
    });
  });
  function show() {
    render(
      <MemoryRouter>
        <QueryClientProvider
          client={
            new QueryClient({ defaultOptions: { queries: { retry: false } } })
          }
        >
          <ActionsContext.Provider value={{ show: vi.fn(), notify }}>
            <ArchitecturePage id="ws" />
          </ActionsContext.Provider>
        </QueryClientProvider>
      </MemoryRouter>,
    );
    return userEvent.setup();
  }

  it("explains a service and saves a found connection", async () => {
    const user = show();
    // jsdom events have no view, which the drag handler of the canvas needs.
    fireEvent.click(await screen.findByText("API"));
    const panel = screen.getByRole("region");
    expect(panel).toHaveTextContent("Running · Unhealthy");
    expect(panel).toHaveTextContent("Affected if it stopsWEB");
    await user.click(within(panel).getByRole("button", { name: "DB" }));
    expect(screen.getByRole("region")).toHaveTextContent(
      "Matching address in DATABASE_URL",
    );
    await user.click(
      screen.getByRole("button", { name: "Save as informational link" }),
    );
    await waitFor(() => expect(notify).toHaveBeenCalledWith("Link saved"));
    expect(
      calls.find((c) => c.path === "services/api/dependencies")?.body,
    ).toMatchObject({
      target_service_id: "db",
      target_endpoint_id: "db-ep",
      relationship_type: "informational",
      auto_start: false,
    });
  });

  it("shows no live status for a profile that is not applied", async () => {
    const user = show();
    expect(await screen.findByText("Running · Unhealthy")).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Profile"), "Lean");
    await waitFor(() =>
      expect(calls.at(-1)?.path).toBe(
        "workspaces/ws/architecture?profile=lean",
      ),
    );
    await screen.findByText("API");
    expect(screen.queryByText("Running · Unhealthy")).toBeNull();
  });

  it("handles a workspace without services", async () => {
    reply = { ...shop, services: [], dependencies: [], connections: [] };
    show();
    expect(await screen.findByText("No services yet")).toBeInTheDocument();
  });
});
