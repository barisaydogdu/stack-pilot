import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ActionsContext } from "../workspaces/actions";
import { defaults, type Service } from "../services/model";
import {
  bytes,
  duration,
  percent,
  rate,
  type Overview,
  type Series,
  type Usage,
} from "./api";
import { rows, sampleAt, summary } from "./Charts";
import { MonitoringPreferences } from "./MonitoringSettings";
import MonitoringPage from "./MonitoringPage";
import { ProcessTree } from "./ServiceMonitoring";
import PortsPage, { portRows } from "../ports/PortsPage";
import type { PortReport } from "../ports/api";
import GitPage from "../git/GitPage";
import type { GitReport, Repository } from "../git/api";

const replies: Record<string, unknown> = {};
const calls: { path: string; method: string; body?: unknown }[] = [];
beforeEach(() => {
  for (const key of Object.keys(replies)) delete replies[key];
  calls.length = 0;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
    const path = String(url).replace("/api/v1/", "");
    calls.push({
      path,
      method: init?.method ?? "GET",
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
    });
    const key = Object.keys(replies)
      .sort((a, b) => b.length - a.length)
      .find((k) => path.startsWith(k));
    return key
      ? Response.json(replies[key])
      : Response.json({ error: { message: "Not found" } }, { status: 404 });
  });
});
const notify = vi.fn();
function show(node: ReactNode, at = "/") {
  render(
    <MemoryRouter initialEntries={[at]}>
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <ActionsContext.Provider value={{ show: vi.fn(), notify }}>
          {node}
        </ActionsContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
  return userEvent.setup();
}

const point = (t: number, cpu?: number, gap = false) => ({
  t,
  generation: 1,
  ...(gap ? { gap } : {}),
  values: cpu === undefined ? {} : { cpu_percent: [cpu, cpu, cpu] },
});
const line = (id: string, points: ReturnType<typeof point>[]) =>
  ({ kind: "service", id, name: id, restarts: [], points }) as Series;
const usage = (patch: Partial<Usage>) =>
  ({
    service_id: "api",
    workspace_id: "w",
    name: "Order API",
    execution_mode: "local",
    state: "running",
    measurement: "measured",
    shared: false,
    high_usage: false,
    cpu_percent: 0,
    memory_bytes: 104857600,
    network_receive_rate: null,
    ...patch,
  }) as Usage;
const host = {
  cpu: { logical_cpus: 8, percent: 12, cores: [{ id: "0", percent: 5 }] },
  memory: { total_bytes: 8 << 30, available_bytes: 4 << 28, used_bytes: 1 },
  system: { os: "Linux", kernel: "6", architecture: "amd64" },
  stackpilot: {},
};
const overview = (services: Usage[], warnings: unknown[] = []) =>
  ({
    host,
    totals: { cpu_percent: 260, memory_bytes: 1, process_count: 3 },
    warnings,
    workspaces: [
      { workspace_id: "w", name: "Shop", totals: {}, services, warnings: [] },
    ],
  }) as unknown as Overview;

describe("Measurement values", () => {
  it("keeps zero and unavailable apart", () => {
    expect(percent(0)).toBe("0%");
    expect(percent(null)).toBe("N/A");
    expect(percent(0.01)).toBe("<0.1%");
    expect(percent(250)).toBe("250%");
    expect(bytes(0)).toBe("0 B");
    expect(bytes(1536)).toBe("1.5 KiB");
    expect(bytes(3 * 1024 ** 3)).toBe("3.0 GiB");
    expect(rate(undefined)).toBe("N/A");
    expect(duration(3700)).toBe("1h 1m");
  });
  it("leaves gaps open and mixes sampling intervals", () => {
    const a = line("a", [
      point(1, 5),
      point(3, 7),
      point(4, undefined, true),
      point(9, 1),
    ]);
    const b = line("b", [point(2, 9)]);
    const { data, lines } = rows([a, b], "cpu_percent");
    expect(data.map((r) => r.t)).toEqual([1, 2, 3, 9]);
    expect(lines.filter((l) => l.id === "a")).toHaveLength(2);
    expect(sampleAt(a, "cpu_percent", 2, 10)).toBe(5);
    expect(sampleAt(a, "cpu_percent", 8, 10)).toBeUndefined();
    expect(summary(a, "cpu_percent")).toEqual({
      latest: 1,
      peak: 7,
      average: 13 / 3,
    });
    expect(summary(line("c", []), "cpu_percent")).toBeNull();
  });
});

describe("Monitoring page", () => {
  it("sorts, filters, expands and explains missing values", async () => {
    replies["monitoring/overview"] = overview(
      [
        usage({}),
        usage({
          service_id: "worker",
          name: "Background Worker",
          cpu_percent: 260,
          high_usage: true,
        }),
        usage({
          service_id: "old",
          name: "Legacy",
          execution_mode: "external",
          measurement: "unavailable",
          reason: "Not started by StackPilot",
          cpu_percent: null,
          memory_bytes: null,
        }),
      ],
      [
        {
          id: "1",
          level: "critical",
          message: "Background Worker uses 260% CPU",
        },
      ],
    );
    replies["monitoring/history"] = {
      from: 0,
      to: 9,
      step_ms: 1,
      series: [line("w", [point(1, 50)])],
    };
    const user = show(<MonitoringPage workspace="" />);
    const table = await screen.findByRole("region", {
      name: "Service resources",
    });
    const names = () =>
      within(table)
        .getAllByRole("link")
        .map((x) => x.textContent);
    expect(names()).toEqual(["Background Worker", "Order API", "Legacy"]);
    expect(screen.getByText("Background Worker uses 260% CPU")).toBeVisible();
    await user.click(within(table).getByRole("button", { name: "CPU" }));
    expect(names()).toEqual(["Order API", "Background Worker", "Legacy"]);
    expect(within(table).getByText("0%")).toBeVisible();
    await user.click(
      within(table).getByRole("button", { name: "Expand Legacy" }),
    );
    expect(within(table).getByText("Not started by StackPilot")).toBeVisible();
    await user.selectOptions(
      within(table).getByLabelText("Execution mode"),
      "external",
    );
    expect(names()).toEqual(["Legacy"]);
    const chart = await screen.findByRole("region", { name: "CPU history" });
    const toggle = within(chart).getByRole("button", { name: "w" });
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    await user.click(screen.getByRole("button", { name: "Pause" }));
    expect(screen.getByRole("button", { name: "Resume" })).toBeVisible();
  });
  it("stores column visibility", async () => {
    replies["monitoring/overview"] = overview([usage({})]);
    const user = show(<MonitoringPage workspace="" />);
    await user.click(await screen.findByRole("button", { name: "Columns" }));
    await user.click(screen.getByRole("menuitemcheckbox", { name: "Uptime" }));
    expect(
      JSON.parse(localStorage.getItem("stackpilot.monitoring-columns")!),
    ).toContain("uptime_seconds");
  });
  it("offers a retry when the backend is unavailable", async () => {
    show(<MonitoringPage workspace="" />);
    expect(await screen.findByText("Monitoring unavailable")).toBeVisible();
  });
});

const service = { ...defaults, id: "api", name: "Order API" } as Service;
it("shows a process tree without arguments", async () => {
  const p = {
    memory_bytes: 1024,
    thread_count: 1,
    uptime_seconds: 3,
    cpu_percent: 1,
    leader: false,
    detached: false,
  };
  replies["services/api/processes"] = {
    measurement: "measured",
    processes: [
      { ...p, pid: 11, parent_pid: 10, name: "<img src=x>" },
      { ...p, pid: 10, parent_pid: 1, name: "node", leader: true },
    ],
  };
  const user = show(<ProcessTree item={service} />);
  expect(await screen.findByText("<img src=x>")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Collapse 10" }));
  expect(screen.queryByText("<img src=x>")).toBeNull();
});

it("saves settings and shows field errors", async () => {
  const rule = {
    enabled: true,
    warning: 150,
    critical: 300,
    recovery: 100,
    duration_seconds: 30,
  };
  const settings = {
    enabled: true,
    native_interval_seconds: 2,
    docker_interval_seconds: 3,
    ports_interval_seconds: 5,
    git_interval_seconds: 10,
    retention_minutes: 60,
    history_budget_mib: 16,
    cooldown_seconds: 300,
    rules: { service_cpu: rule },
  };
  replies["monitoring/settings"] = { ...settings, defaults: settings };
  const user = show(<MonitoringPreferences />);
  const field = await screen.findByLabelText("Local process interval");
  await user.clear(field);
  await user.type(field, "5");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Saved")).toBeVisible();
  const sent = calls.find((c) => c.method === "PATCH")!.body as object;
  expect(sent).toMatchObject({ native_interval_seconds: 5 });
  expect(sent).not.toHaveProperty("defaults");
});

const owner = {
  service_id: "api",
  service_name: "Order API",
  workspace_id: "w",
  workspace_name: "Shop",
};
const report: PortReport = {
  checked_at: null,
  summary: {
    active_listeners: 2,
    published_docker_ports: 0,
    conflicts: 1,
    unmanaged_listeners: 1,
    missing_listeners: 1,
  },
  listeners: [
    {
      id: "a",
      transport: "tcp",
      family: "ipv4",
      address: "0.0.0.0",
      port: 8080,
      state: "listen",
      ownership: "visible",
      owners: [{ pid: 77, name: "python3" }],
      services: [],
      container: null,
      source: "unmanaged",
    },
    {
      id: "b",
      transport: "udp",
      family: "ipv6",
      address: "::1",
      port: 5353,
      state: "bound",
      ownership: "restricted",
      owners: null,
      services: null,
      container: null,
      source: "unmanaged",
    },
  ],
  endpoints: [
    {
      ...owner,
      execution_mode: "local",
      endpoint_id: "e",
      endpoint_name: "API",
      protocol: "http",
      host: "127.0.0.1",
      port: 8080,
      transport: "tcp",
      status: "potential_conflict",
      message: "In use",
      listener_ids: ["a"],
      conflict_ids: ["c"],
    },
    {
      ...owner,
      execution_mode: "local",
      endpoint_id: "f",
      endpoint_name: "Admin",
      protocol: "http",
      host: "127.0.0.1",
      port: 9090,
      transport: "tcp",
      status: "missing_listener",
      message: "Nothing listens",
      listener_ids: [],
      conflict_ids: [],
    },
  ],
  conflicts: [
    {
      id: "c",
      kind: "occupied",
      workspace_id: "w",
      service_id: "api",
      service_name: "Order API",
      endpoint_id: "e",
      endpoint_name: "API",
      transport: "tcp",
      host: "127.0.0.1",
      port: 8080,
      certain: true,
      message: "Port 8080 is in use",
      other: {
        process: "python3",
        pid: 77,
        address: "0.0.0.0",
        port: 8080,
        ownership: "visible",
      },
    },
  ],
};
describe("Ports", () => {
  it("combines sockets with endpoints that nothing serves", () => {
    const list = portRows(report);
    expect(list.map((p) => [p.port, p.status, p.process])).toEqual([
      [8080, "potential_conflict", "python3"],
      [5353, "bound", "Permission required"],
      [9090, "missing_listener", ""],
    ]);
    expect(list[0].web).toBe("http://localhost:8080");
  });
  it("filters ports and applies a suggestion only after review", async () => {
    replies["ports"] = report;
    replies["services/api/ports/suggest"] = {
      requested_port: 8080,
      alternatives: [8081, 8082],
      linked_variables: ["PORT"],
      literal_variables: [],
      consumers: [],
      manual_configuration_required: true,
      restart_required: false,
      note: "Free at this moment",
    };
    replies["services/api/ports/apply"] = {};
    const user = show(<PortsPage workspace="" />);
    const table = await screen.findByRole("table", { name: "Ports" });
    await user.click(screen.getByRole("button", { name: "Missing listener" }));
    expect(within(table).getByText("9090")).toBeVisible();
    expect(within(table).queryByText("8080")).toBeNull();
    await user.click(screen.getByRole("button", { name: "All" }));
    await user.type(screen.getByLabelText("Search ports"), "python");
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    await user.click(
      screen.getByRole("button", { name: "Suggest Available Port" }),
    );
    expect(await screen.findByText(/does not edit your source/)).toBeVisible();
    expect(calls.some((c) => c.path.endsWith("/apply"))).toBe(false);
    await user.click(screen.getByRole("button", { name: "8082" }));
    await user.click(screen.getByRole("button", { name: "Use Port 8082" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path.endsWith("/apply"))?.body).toEqual({
        endpoint_id: "e",
        port: 8082,
      }),
    );
  });
});

const repository: Repository = {
  id: "r1",
  name: "shop",
  path: "/projects/shop",
  services: [{ service_id: "api", name: "Order API", workspace_id: "w" }],
  linked_worktree: false,
  state: "modified",
  branch: "feature/cart",
  detached: false,
  unborn: false,
  head: "a".repeat(40),
  short_head: "aaaaaaa",
  upstream: {
    state: "tracking",
    name: "origin/main",
    ahead: 3,
    behind: 2,
    last_fetch_at: null,
  },
  remotes: [
    {
      name: "origin",
      url: "git.example.test/shop",
      browser_url: "https://git.example.test/shop",
    },
  ],
  counts: {
    changed: 2,
    staged: 1,
    unstaged: 0,
    modified: 1,
    untracked: 1,
    deleted: 0,
    renamed: 0,
    conflicted: 0,
  },
  stash_count: 0,
  commit: {
    hash: "a".repeat(40),
    short_hash: "aaaaaaa",
    author: "Example",
    committed_at: null,
    subject: "<script>alert(1)</script>",
  },
  operation: "",
  checked_at: null,
  duration_ms: 4,
  stale: false,
  filters_disabled: false,
};
const git: GitReport = {
  available: true,
  summary: {
    repositories: 2,
    clean: 1,
    modified: 1,
    conflicted: 0,
    behind: 1,
    changed_files: 2,
    stashes: 0,
  },
  repositories: [
    repository,
    {
      ...repository,
      id: "r2",
      name: "worker",
      state: "clean",
      branch: "",
      detached: true,
      upstream: {
        state: "detached",
        ahead: null,
        behind: null,
        last_fetch_at: null,
      },
      counts: { ...repository.counts, changed: 0 },
    },
  ],
};
describe("Git", () => {
  it("lists, filters and opens repositories with a safe diff", async () => {
    replies["git/repositories"] = git;
    replies["git/repositories/r1/changes"] = {
      truncated: false,
      files: [
        {
          id: "f1",
          path: "src/<b>cart</b>.ts",
          staged: "modified",
          unstaged: "",
          untracked: false,
          conflicted: false,
          protected: false,
        },
        {
          id: "f2",
          path: ".env",
          staged: "",
          unstaged: "",
          untracked: true,
          conflicted: false,
          protected: true,
        },
      ],
    };
    replies["git/repositories/r1/diff?file=f1&staged=true"] = {
      path: "cart.ts",
      added: 1,
      removed: 1,
      binary: false,
      protected: false,
      truncated: true,
      lines: [
        { kind: "hunk", text: "@@ -1 +1 @@" },
        { kind: "removed", old: 1, text: "old" },
        { kind: "added", new: 1, text: "<img src=x onerror=alert(1)>" },
      ],
    };
    replies["git/repositories/r1/diff?file=f2"] = {
      path: ".env",
      added: 0,
      removed: 0,
      binary: false,
      protected: true,
      truncated: false,
      message: "This file can contain secrets",
      lines: [],
    };
    const user = show(<GitPage workspace="" />);
    expect(
      (
        await screen.findAllByText("<script>alert(1)</script>", {
          selector: ".subject",
        })
      )[0],
    ).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Detached HEAD" }));
    expect(screen.queryByRole("button", { name: "shop" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "All" }));
    await user.click(screen.getByRole("button", { name: "shop" }));
    const drawer = await screen.findByRole("dialog", { name: "Repository" });
    expect(within(drawer).getByText("↑3 ↓2")).toBeVisible();
    await user.click(within(drawer).getByRole("button", { name: "Changes 2" }));
    await user.click(
      await within(drawer).findByRole("button", { name: /cart/ }),
    );
    const diff = await screen.findByRole("dialog", { name: /cart/ });
    expect(
      await within(diff).findByText("<img src=x onerror=alert(1)>"),
    ).toBeVisible();
    expect(within(diff).getByText(/Only its first part/)).toBeVisible();
    await user.type(within(diff).getByLabelText("Search in diff"), "onerror");
    expect(within(diff).getByText("1 lines")).toBeVisible();
    await user.click(
      within(diff).getByRole("button", { name: "Collapse All" }),
    );
    expect(within(diff).queryByText("old")).toBeNull();
    await user.click(within(diff).getByRole("button", { name: "Close" }));
    await user.click(within(drawer).getByRole("button", { name: /\.env/ }));
    expect(
      await screen.findByText("This file can contain secrets"),
    ).toBeVisible();
  });
  it("explains a missing Git installation", async () => {
    replies["git/repositories"] = {
      available: false,
      error: "Git is not installed",
      summary: git.summary,
      repositories: [],
    };
    show(<GitPage workspace="" />);
    expect(await screen.findByText("Git is not installed")).toBeVisible();
    expect(screen.getByRole("button", { name: "Refresh All" })).toBeDisabled();
  });
});
