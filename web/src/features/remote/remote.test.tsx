import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { ActionsContext } from "../workspaces/actions";
import { Editor } from "../profiles/Editor";
import { inherited, resolve } from "../profiles/api";
import { Transition } from "../profiles/Transition";
import { Dashboard } from "../services/Dashboard";
import { defaults, type Service } from "../services/model";
import {
  effective,
  formatsOf,
  suggestKeys,
  type Connection,
  type RemoteEndpoint,
} from "./api";
import { withReview, blankEndpoint } from "./EndpointFields";
import RemotePage, { category } from "./RemotePage";

const service = (id: string, name: string, extra = {}): Service => ({
  ...defaults,
  id,
  key: name.toLowerCase().replaceAll(" ", "-"),
  name,
  category: "backend",
  workspace_id: "w",
  trusted: true,
  working_directory: "/projects/" + id,
  executable: "make",
  directory_missing: false,
  created_at: "2026-12-14T00:00:00Z",
  updated_at: "2026-12-14T00:00:00Z",
  environment_references: [],
  ...extra,
});
const local = (id: string, port: number) => ({
  id,
  key: "http",
  name: "HTTP",
  protocol: "http",
  host: "127.0.0.1",
  port,
  path: "",
  is_primary: true,
});
const order = service("o", "Order API", { endpoints: [local("oe", 8080)] });
const inventory = service("i", "Inventory API", {
  endpoints: [local("ie", 8081)],
});
const shop = service("s", "Storefront", {
  category: "frontend",
  project_type: "react",
});
const endpoint = (extra = {}): RemoteEndpoint => ({
  ...blankEndpoint("staging"),
  id: "r1",
  service_id: "i",
  endpoint_key: "http",
  name: "HTTP",
  host: "inventory.staging.example.com",
  approved: true,
  ...extra,
});
const result = (availability: string, extra = {}) => ({
  state: "unknown",
  checked_at: "0001-01-01T00:00:00Z",
  duration_ms: 0,
  availability,
  ...extra,
});
const environments = [
  {
    id: "dev",
    workspace_id: "w",
    name: "Development",
    description: "",
    color: "#38BDF8",
    is_default: true,
    ca_certificates: "",
    endpoints: [
      endpoint({
        id: "r2",
        environment_id: "dev",
        host: "inventory.dev.example.com",
        approved: false,
      }),
    ],
  },
  {
    id: "staging",
    workspace_id: "w",
    name: "Staging",
    description: "",
    color: "#F5AC54",
    is_default: false,
    ca_certificates: "",
    endpoints: [endpoint()],
  },
];
const connection = (s: Service, extra = {}): Connection => ({
  service_id: s.id,
  service_key: s.key!,
  name: s.name,
  execution_mode: s.execution_mode,
  base_mode: s.execution_mode,
  endpoints: s.endpoints.map((e) => ({
    endpoint_id: e.id!,
    endpoint_key: e.key!,
    name: e.name,
    protocol: e.protocol,
    host: e.host,
    port: e.port,
    address: e.host + ":" + e.port,
    url: "http://" + e.host + ":" + e.port,
    base_path: "",
    tls_enabled: false,
    is_primary: true,
    source: "service",
  })),
  problems: [],
  mappings: [],
  consumers: [],
  degraded_dependencies: [],
  warnings: [],
  restart_required: false,
  ...extra,
});
const remoteInventory = (availability: string) =>
  connection(inventory, {
    execution_mode: "remote",
    remote_environment: "Staging",
    endpoints: [
      {
        endpoint_id: "r1",
        endpoint_key: "http",
        name: "HTTP",
        protocol: "https",
        host: "inventory.staging.example.com",
        port: 443,
        address: "inventory.staging.example.com:443",
        url: "https://inventory.staging.example.com",
        base_path: "",
        tls_enabled: true,
        is_primary: true,
        source: "remote_environment",
        check: result(availability, {
          checked_at: "2026-12-20T10:00:00Z",
          duration_ms: 86,
          error:
            availability === "dns_failed" ? "Host name not found" : undefined,
        }),
      },
    ],
    consumers: [
      {
        service_id: "o",
        name: "Order API",
        execution_mode: "local",
        keys: ["INVENTORY_API_URL"],
        dependency: "required",
        running: true,
        restart_required: false,
      },
    ],
  });

type Call = { path: string; method: string; body: Record<string, unknown> };
function backend(answer: (call: Call) => unknown) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const call = {
        path: url.replace("/api/v1/", ""),
        method: init.method ?? "GET",
        body: init.body ? JSON.parse(String(init.body)) : undefined,
      };
      calls.push(call);
      const data = answer(call) ?? fallback(call.path);
      return new Response(JSON.stringify(data), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  return calls;
}
const scope = {
  inheritance: "developer",
  variables: [],
  secrets: [],
  runtime: [],
  revision: "7",
};
function fallback(path: string): unknown {
  if (path.endsWith("/services")) return [order, inventory, shop];
  if (path.endsWith("/metrics")) return { services: [] };
  if (path.endsWith("/git")) return { repositories: [] };
  if (path.endsWith("/remote-environments"))
    return {
      environments,
      availability: {
        r1: result("dns_failed", {
          checked_at: "2026-12-20T10:00:00Z",
          error: "The host name could not be resolved",
        }),
        r2: result("not_approved"),
      },
    };
  if (path.endsWith("/profiles"))
    return {
      selected_profile_id: "",
      applied_profile_id: "",
      applied_state: "",
      profiles: [],
    };
  if (path.endsWith("/graph")) return { checks: {}, dependencies: [] };
  if (path.endsWith("/health")) return {};
  if (path.endsWith("/environment")) return scope;
  if (path.includes("/connections"))
    return [connection(order), connection(inventory), connection(shop)];
  if (path === "workspaces/w")
    return { id: "w", name: "Shop", color: "#818CF8", icon: "box" };
  return [];
}
function wrap(ui: React.ReactNode, state?: object) {
  const notify = vi.fn();
  render(
    <MemoryRouter initialEntries={[{ pathname: "/", state }]}>
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <ActionsContext.Provider value={{ show: vi.fn(), notify }}>
          {ui}
        </ActionsContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
  return { user: userEvent.setup(), notify };
}
const dashboard = (adding = false) => (
  <Dashboard
    workspace={{
      id: "w",
      name: "Shop",
      description: "",
      root_directory: "/projects",
      icon: "box",
      color: "#818CF8",
      is_pinned: false,
      created_at: "",
      updated_at: "",
      last_opened_at: null,
      service_count: 3,
    }}
    adding={adding}
    setAdding={vi.fn()}
  />
);
const button = (name: string | RegExp) => screen.getByRole("button", { name });
afterEach(() => vi.unstubAllGlobals());

describe("Remote helpers", () => {
  it("withdraws approval when the destination changes", () => {
    const e = { ...blankEndpoint(), host: "a.example.com", approved: true };
    expect(withReview(e, { name: "API" }).approved).toBe(true);
    expect(withReview(e, { host: "b.example.com" }).approved).toBe(false);
    expect(withReview(e, { network_access: "private" }).approved).toBe(false);
  });
  it("suggests names for the consumer and formats for the protocol", () => {
    expect(suggestKeys(shop, "order-api", "url")).toEqual([
      "VITE_ORDER_API_URL",
      "REACT_APP_ORDER_API_URL",
      "ORDER_API_URL",
    ]);
    expect(suggestKeys(order, "auth", "address")).toEqual(["AUTH_ADDR"]);
    expect(Object.keys(formatsOf("grpc_tls"))).not.toContain("url");
    expect(Object.keys(formatsOf("postgresql"))).not.toContain("path");
  });
  it("replaces endpoints only for the effective remote view", () => {
    const seen = effective(inventory, remoteInventory("available"));
    expect(seen.execution_mode).toBe("remote");
    expect(seen.endpoints[0].host).toBe("inventory.staging.example.com");
    expect(inventory.endpoints[0].host).toBe("127.0.0.1");
    expect(effective(inventory, connection(inventory))).toBe(inventory);
  });
  it("classifies a service by its worst endpoint", () => {
    const list = [endpoint(), endpoint({ id: "r9" })];
    const all = { r1: result("available"), r9: result("timeout") };
    expect(category(list, all)).toBe("unavailable");
    expect(category(list.slice(0, 1), all)).toBe("available");
    expect(category([endpoint({ enabled: false })], all)).toBe("missing");
    expect(category(list, {})).toBe("unchecked");
  });
  it("treats a remote service as a startup boundary", () => {
    const edge = (source: string, target: string) => ({
      source_service_id: source,
      target_service_id: target,
      target_endpoint_id: "",
      relationship_type: "required",
      startup_condition: "running",
      auto_start: true,
      startup_timeout_ms: 1000,
      enabled: true,
    });
    const edges = [edge("s", "o"), edge("o", "i")];
    const roots = { s: { ...inherited("s"), participation: "root" as const } };
    const all = [shop, order, inventory];
    expect(resolve(roots, all, edges).dependencies).toEqual(["o", "i"]);
    const hybrid = {
      ...roots,
      o: { ...inherited("o"), execution_mode: "remote" },
    };
    expect(resolve(hybrid, all, edges).dependencies).toEqual(["o"]);
  });
});

describe("Remote environments page", () => {
  it("shows the matrix, filters it and explains a failed connection", async () => {
    backend(() => undefined);
    const { user } = wrap(<RemotePage id="w" />);
    const cell = await screen.findByRole("button", {
      name: "Inventory API in Staging",
    });
    expect(cell).toHaveTextContent("DNS resolution failed");
    expect(button("Inventory API in Development")).toHaveTextContent(
      "Review required",
    );
    expect(button("Order API in Staging")).toHaveTextContent("Missing");
    await user.click(button("Unavailable"));
    expect(screen.getAllByRole("row")).toHaveLength(2);
    await user.click(button("Available"));
    expect(screen.getByText("No matching services")).toBeVisible();
    await user.click(button("All"));
    await user.click(button("Inventory API in Staging"));
    expect(
      await screen.findByText("The host name could not be resolved"),
    ).toBeVisible();
  });
  it("creates, edits and deletes environments", async () => {
    const calls = backend(({ method }) =>
      method === "GET" ? undefined : environments[0],
    );
    const { user } = wrap(<RemotePage id="w" />);
    await user.click(
      await screen.findByRole("button", { name: "New environment" }),
    );
    await user.type(screen.getByLabelText("Name"), "QA");
    await user.click(button("Save environment"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({
        name: "QA",
        is_default: false,
      }),
    );
    await user.click(button("Actions for Staging"));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    await user.type(screen.getByLabelText("Description"), "Shared");
    await user.click(button("Save environment"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PATCH")).toMatchObject({
        path: "remote-environments/staging",
        body: { description: "Shared" },
      }),
    );
    await user.click(button("Actions for Staging"));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(button("Delete Environment"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "DELETE")?.path).toBe(
        "remote-environments/staging",
      ),
    );
  });
  it("tests only approved endpoints and shows the diagnostics", async () => {
    const calls = backend(({ path }) =>
      path.endsWith("/test")
        ? result("available", {
            checked_at: "2026-12-21T10:00:00Z",
            duration_ms: 86,
            dns: "resolved",
            tls: "verified",
            http_status: 200,
          })
        : undefined,
    );
    const { user } = wrap(<RemotePage id="w" />, {
      service: "i",
      environment: "Staging",
    });
    const card = await screen.findByRole("region", { name: "Endpoint HTTP" });
    await user.click(
      within(card).getByRole("button", { name: "Test Connection" }),
    );
    const report = await within(card).findByText("86 ms");
    expect(report).toBeVisible();
    expect(within(card).getByText("200")).toBeVisible();
    expect(calls.filter((c) => c.path.endsWith("/test"))).toHaveLength(1);
    await user.click(button("Close"));
    await user.click(button("Inventory API in Development"));
    expect(
      screen.queryByRole("button", { name: "Test Connection" }),
    ).not.toBeInTheDocument();
    await user.click(button("Approve inventory.dev.example.com:443"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PATCH")).toMatchObject({
        path: "remote-endpoints/r2",
        body: { approved: true },
      }),
    );
  });
});

describe("Remote services in the workspace", () => {
  const hybrid = (availability: string) => (call: Call) =>
    call.path.endsWith("/connections")
      ? [connection(order), remoteInventory(availability), connection(shop)]
      : undefined;
  it("shows availability and address without lifecycle controls", async () => {
    let state = "dns_failed";
    backend((call) =>
      call.path.endsWith("/test") ? result("available") : hybrid(state)(call),
    );
    const { user } = wrap(dashboard());
    const cell = await screen.findByText("DNS resolution failed");
    const row = cell.closest("tr")!;
    expect(
      within(row).getByText("inventory.staging.example.com:443"),
    ).toBeVisible();
    expect(within(row).queryByRole("checkbox")).not.toBeInTheDocument();
    expect(
      within(row).queryByRole("button", { name: /^(Start|Stop|Restart)/ }),
    ).not.toBeInTheDocument();
    await user.click(
      within(row).getByRole("button", {
        name: "Service actions for Inventory API",
      }),
    );
    const names = (await screen.findAllByRole("menuitem")).map(
      (i) => i.textContent,
    );
    expect(names).toEqual(
      expect.arrayContaining([
        "Test Connection",
        "Edit Endpoint",
        "Copy Address",
        "Open in Browser",
        "View Dependencies",
      ]),
    );
    expect(names.join()).not.toMatch(/Start|Stop|Restart|Logs/);
    // A later observation replaces the failure.
    state = "available";
    await user.click(screen.getByRole("menuitem", { name: "Test Connection" }));
    await waitFor(() =>
      expect(screen.queryByText("DNS resolution failed")).toBeNull(),
    );
    expect(within(row).getByText("Available")).toBeVisible();
  });
  it("stages a mode change with its impact before saving", async () => {
    const calls = backend((call) =>
      call.path.endsWith("/connections")
        ? [
            connection(order),
            connection(inventory, {
              consumers: remoteInventory("available").consumers,
            }),
            connection(shop),
          ]
        : call.path.endsWith("/profiles")
          ? {
              selected_profile_id: "p",
              applied_profile_id: "p",
              applied_state: "applied",
              profiles: [
                {
                  id: "p",
                  name: "Order Development",
                  remote_environment_id: "",
                  services: [],
                },
              ],
            }
          : undefined,
    );
    const { user } = wrap(dashboard());
    await user.selectOptions(
      await screen.findByLabelText("Mode of Inventory API"),
      "remote",
    );
    const impact = await screen.findByRole("region", { name: "Impact" });
    expect(within(impact).getByText(/INVENTORY_API_URL/)).toHaveTextContent(
      "Restart required",
    );
    expect(button("Save and preview")).toBeDisabled();
    const picker = await screen.findByLabelText(
      "Remote environment of Order Development",
    );
    await user.selectOptions(picker, "dev");
    expect(screen.getByText(/Review and approve/)).toBeVisible();
    await user.selectOptions(picker, "staging");
    expect(
      within(impact).getByText("inventory.staging.example.com:443"),
    ).toBeVisible();
    expect(calls.some((c) => c.method !== "GET")).toBe(false);
    await user.click(button("Save only"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PATCH")).toMatchObject({
        path: "profiles/p",
        body: {
          remote_environment_id: "staging",
          services: [{ service_id: "i", execution_mode: "remote" }],
        },
      }),
    );
  });
  it("adds a mapping as a service variable with a resolved preview", async () => {
    const calls = backend(hybrid("available"));
    const { user } = wrap(dashboard());
    await user.click(
      await screen.findByRole("button", {
        name: "Service actions for Storefront",
      }),
    );
    await user.click(
      await screen.findByRole("menuitem", { name: "Connections" }),
    );
    await user.click(
      await screen.findByRole("button", { name: "Add mapping" }),
    );
    await user.selectOptions(screen.getByLabelText("Target service"), "i");
    expect(screen.getByLabelText("Resolved value")).toHaveTextContent(
      "https://inventory.staging.example.com",
    );
    await user.selectOptions(screen.getByLabelText("Value format"), "address");
    expect(screen.getByLabelText("Resolved value")).toHaveTextContent(
      "inventory.staging.example.com:443",
    );
    await user.click(button("VITE_INVENTORY_API_ADDR"));
    expect(screen.getByText(/Every browser user can read/)).toBeVisible();
    await user.click(button("Save mapping"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PUT")).toMatchObject({
        path: "services/s/environment",
        body: {
          revision: "7",
          variables: [
            {
              key: "VITE_INVENTORY_API_ADDR",
              type: "interpolated",
              value: "${services.inventory-api.address}",
            },
          ],
        },
      }),
    );
  });
  it("registers a remote service without a project after review", async () => {
    const calls = backend(({ method, path }) =>
      method === "POST" && path.endsWith("/services")
        ? service("n", "Auth API")
        : undefined,
    );
    const { user } = wrap(dashboard(true));
    await user.click(
      await screen.findByRole("button", { name: /Remote Service/ }),
    );
    await user.click(await screen.findByRole("button", { name: "Next" }));
    expect(screen.getByRole("alert")).toHaveTextContent("service name");
    await user.type(screen.getByLabelText("Service name"), "Auth API");
    await user.click(button("Next"));
    await user.type(
      await screen.findByLabelText("Host"),
      "auth.dev.example.com",
    );
    await user.click(button("Add another endpoint"));
    const second = screen.getByRole("region", { name: "Remote endpoint 2" });
    expect(within(second).getByLabelText("Remote environment")).toHaveValue(
      "staging",
    );
    await user.click(
      within(second).getByRole("button", { name: "Remove endpoint 2" }),
    );
    await user.click(button("Next"));
    await user.selectOptions(
      screen.getByLabelText("Availability strategy"),
      "http",
    );
    await user.click(button("Next"));
    expect(button("Save Service")).toBeDisabled();
    await user.click(screen.getByLabelText(/I reviewed this destination/));
    await user.click(button("Save Service"));
    await waitFor(() =>
      expect(
        calls.find((c) => c.method === "POST" && c.path.endsWith("/services"))
          ?.body,
      ).toMatchObject({
        name: "Auth API",
        execution_mode: "remote",
        working_directory: "",
        executable: "",
        remote_endpoints: [
          {
            environment_id: "dev",
            host: "auth.dev.example.com",
            approved: true,
            readiness: { type: "http", path: "/health" },
          },
        ],
      }),
    );
  });
});

describe("Hybrid profiles", () => {
  it("selects an environment, switches services and shows gaps", async () => {
    const calls = backend(({ method }) =>
      method === "POST" ? { id: "p", name: "Order Development" } : undefined,
    );
    const { user } = wrap(
      <Editor
        workspace="w"
        items={[order, inventory]}
        close={vi.fn()}
        saved={vi.fn()}
      />,
    );
    await user.type(screen.getByLabelText("Name"), "Order Development");
    await user.selectOptions(
      screen.getByLabelText("Set mode of listed services"),
      "remote",
    );
    expect(screen.getAllByText("Select a remote environment")).toHaveLength(2);
    await user.selectOptions(
      await screen.findByLabelText("Remote environment"),
      "staging",
    );
    expect(screen.getAllByText("No endpoint in Staging")).toHaveLength(1);
    await user.selectOptions(screen.getByLabelText("Mode of Order API"), "");
    expect(screen.queryByText("No endpoint in Staging")).toBeNull();
    await user.click(button("Save profile"));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({
        remote_environment_id: "staging",
        services: [{ service_id: "i", execution_mode: "remote" }],
      }),
    );
  });
  it("previews the target environment and excluded dependencies", async () => {
    const group = (name: string, extra = {}) => ({
      service_id: name,
      name,
      ...extra,
    });
    backend(({ path }) =>
      path.endsWith("/preview")
        ? {
            revision: "r",
            warnings: [],
            steps: [
              { ...group("PostgreSQL"), execution_mode: "docker" },
              { ...group("Order API"), execution_mode: "local" },
            ],
            skipped: [
              group("Stock Database", {
                reason: "Needed only by Inventory API, which is remote",
              }),
            ],
            services: [],
            transition: {
              from_name: "Full Local",
              to_name: "Order Development",
              to_remote_environment: "Staging",
              start: [group("PostgreSQL"), group("Order API")],
              stop: [],
              restart: [],
              keep: [],
              external: [],
              conflicts: [],
              remote: [
                group("Inventory API", {
                  endpoint: "inventory.staging.example.com:443",
                }),
              ],
            },
          }
        : undefined,
    );
    wrap(<Transition workspace="w" id="p" action="apply" close={vi.fn()} />);
    expect(
      await screen.findByLabelText("Remote environment"),
    ).toHaveTextContent("Staging");
    for (const [name, text] of [
      ["Will start locally", "Order API"],
      ["Will start Docker containers", "PostgreSQL"],
      ["Using remote services", "inventory.staging.example.com:443"],
      ["Excluded local dependencies", "Needed only by Inventory API"],
    ])
      expect(screen.getByRole("region", { name })).toHaveTextContent(text);
  });
});
