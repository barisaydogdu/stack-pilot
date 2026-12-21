import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { ApiError } from "../../services/api";
import type { Preferences } from "../../hooks/preferences";
import type { Workspace } from "../../types/workspace";
import { Settings } from "../../pages/Settings";
import { ActionsContext } from "../workspaces/actions";
import { Dashboard } from "./Dashboard";
import { docker, matches, resemblance, type Discovered } from "./docker";
import { defaults, services, type Service } from "./model";
import { runtime, type Runtime } from "./runtime";

const container = (
  n: number,
  values: Partial<Discovered> = {},
): Discovered => ({
  id: String(n).repeat(64),
  short_id: String(n).repeat(12),
  name: "example-postgres",
  image: "postgres:17",
  state: "running",
  status: "Running",
  health: "healthy",
  restart_count: 0,
  engine_id: "engine",
  compose_project: "example-stack",
  compose_service: "db",
  registered: [],
  ports: [
    {
      container_port: "5432/tcp",
      protocol: "tcp",
      host_ip: "127.0.0.1",
      host_port: 15432,
      address: "127.0.0.1",
    },
  ],
  suggestion: {
    name: "PostgreSQL",
    category: "database",
    endpoints: [
      {
        name: "PostgreSQL",
        protocol: "postgresql",
        host: "127.0.0.1",
        port: 15432,
        container_port: "5432/tcp",
        path: "",
        is_primary: true,
      },
    ],
  },
  ...values,
});
const time = "2026-12-20T00:00:00Z";
const registered: Service = {
  ...defaults,
  id: "db",
  name: "Main database",
  category: "database",
  project_type: "docker",
  execution_mode: "docker",
  workspace_id: "id",
  created_at: time,
  updated_at: time,
  trusted: false,
  directory_missing: false,
  environment_references: [],
  docker: {
    engine_id: "engine",
    container_id: "1".repeat(64),
    container_name: "example-postgres",
    image_reference: "postgres:17",
    management_mode: "monitor",
    auto_start: false,
    auto_stop: false,
    stop_timeout_seconds: null,
    collect_logs: true,
    native_health: false,
  },
};
const status = (values: Partial<Runtime> = {}): Runtime => ({
  service_id: "db",
  state: "running",
  ownership: "pre_existing",
  pid: null,
  process_group_id: null,
  uptime_seconds: 5,
  started_at: time,
  exited_at: null,
  last_exit_code: null,
  last_exit_signal: null,
  last_error: null,
  restart_required: false,
  stop_requested: false,
  forced: false,
  container: container(1),
  ...values,
});
const workspace: Workspace = {
  id: "id",
  name: "Platform",
  description: "",
  root_directory: "",
  icon: "layers",
  color: "#818CF8",
  is_pinned: false,
  created_at: time,
  updated_at: time,
  last_opened_at: null,
  service_count: 1,
};
const notify = vi.fn();
function setup(node: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <MemoryRouter>
      <QueryClientProvider client={client}>
        <ActionsContext.Provider value={{ show: vi.fn(), notify }}>
          {node}
        </ActionsContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
  return userEvent.setup();
}
const dashboard = (adding = false) =>
  setup(
    <Dashboard workspace={workspace} adding={adding} setAdding={vi.fn()} />,
  );
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const managed = {
  ...registered,
  docker: { ...registered.docker!, management_mode: "managed" as const },
};

beforeEach(() => {
  notify.mockReset();
  vi.spyOn(services, "list").mockResolvedValue([]);
  vi.spyOn(runtime, "list").mockResolvedValue([status()]);
  vi.spyOn(docker, "list").mockResolvedValue([container(1)]);
  vi.spyOn(docker, "inspect").mockResolvedValue(container(1));
});

describe("Container registration", () => {
  it("registers several containers with safe defaults and edited permissions", async () => {
    vi.mocked(docker.list).mockResolvedValue([
      container(1),
      container(2, {
        name: "example-cache",
        image: "valkey/valkey:8",
        health: "not_configured",
        ports: [],
        suggestion: { name: "Valkey", category: "cache", endpoints: null },
        registered: [
          {
            workspace_id: "other",
            workspace_name: "Reports",
            service_id: "x",
            service_name: "Cache",
          },
        ],
      }),
      container(3, {
        name: "example-used",
        registered: [
          {
            workspace_id: "id",
            workspace_name: "Platform",
            service_id: "y",
            service_name: "Existing",
          },
        ],
      }),
    ]);
    const register = vi.spyOn(docker, "register").mockResolvedValue(registered);
    const user = dashboard(true);
    await user.click(
      await screen.findByRole("button", { name: /Docker Cont/ }),
    );
    await user.click(
      await screen.findByLabelText("Select container example-postgres"),
    );
    expect(screen.getByText("Shared with Reports")).toBeVisible();
    expect(
      screen.getByLabelText("Select container example-used"),
    ).toBeDisabled();
    await user.click(screen.getByLabelText("Select container example-cache"));
    await user.click(button("Next"));
    const drafts = screen
      .getByRole("dialog")
      .querySelectorAll<HTMLElement>("details");
    const first = within(drafts[0]);
    expect(first.getByRole("button", { name: /Monitor Only/ })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(first.queryByLabelText("Automatic shutdown")).toBeNull();
    await user.click(first.getByRole("button", { name: /^Managed/ }));
    expect(first.getByLabelText("Automatic shutdown")).not.toBeChecked();
    await user.click(first.getByLabelText("Automatic startup"));
    expect(first.getByLabelText("Port")).toBeDisabled();
    expect(
      within(drafts[1]).getByRole("option", {
        name: /Docker Health Check/,
        hidden: true,
      }),
    ).toBeDisabled();
    await user.click(button("Next"));
    expect(screen.getByText(/No container will be started/)).toBeVisible();
    await user.click(button("Register 2 Containers"));
    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith("2 containers registered"),
    );
    expect(register.mock.calls.map((c) => c[1])).toMatchObject([
      {
        container_id: "1".repeat(64),
        management_mode: "managed",
        auto_start: true,
        auto_stop: false,
        native_health: true,
      },
      { management_mode: "monitor", auto_start: false, native_health: false },
    ]);
  });
  it("keeps only unfinished containers after a partial failure", async () => {
    vi.mocked(docker.list).mockResolvedValue([
      container(1),
      container(2, {
        name: "example-broker",
        suggestion: { name: "Broker", category: "custom", endpoints: [] },
      }),
    ]);
    const register = vi
      .spyOn(docker, "register")
      .mockResolvedValueOnce(registered)
      .mockRejectedValueOnce(new ApiError("Container not found"));
    const user = dashboard(true);
    await user.click(
      await screen.findByRole("button", { name: /Docker Cont/ }),
    );
    for (const name of ["example-postgres", "example-broker"])
      await user.click(
        await screen.findByLabelText("Select container " + name),
      );
    await user.click(button("Next"));
    await user.click(button("Next"));
    await user.click(button("Register 2 Containers"));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Broker: Container not found (1 already registered)",
    );
    register.mockResolvedValue(registered);
    await user.click(button("Register Container"));
    await waitFor(() => expect(register).toHaveBeenCalledTimes(3));
    expect(register.mock.calls[2][1].container_id).toBe("2".repeat(64));
  });
  it("explains an unavailable engine and retries", async () => {
    vi.mocked(docker.list).mockRejectedValueOnce(
      new ApiError("StackPilot does not have permission to access Docker"),
    );
    const user = dashboard(true);
    await user.click(
      await screen.findByRole("button", { name: /Docker Cont/ }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("permission");
    await user.click(button("Retry Connection"));
    expect(await screen.findByText("example-postgres")).toBeVisible();
  });
});

describe("Container services", () => {
  it("offers no lifecycle or selection for Monitor Only", async () => {
    vi.mocked(services.list).mockResolvedValue([registered]);
    dashboard();
    expect(await screen.findByText("Docker · Monitor Only")).toBeVisible();
    expect(screen.queryByTitle("Stop Main database")).toBeNull();
    expect(screen.queryByLabelText("Select Main database")).toBeNull();
  });
  it("keeps Docker unavailable distinct from Stopped", async () => {
    vi.mocked(services.list).mockResolvedValue([managed]);
    vi.mocked(runtime.list).mockResolvedValue([
      status({
        state: "unavailable",
        container: container(1, { state: "unknown" }),
      }),
    ]);
    dashboard();
    expect(await screen.findByText("Docker unavailable")).toBeVisible();
    expect(screen.queryByTitle("Start Main database")).toBeNull();
  });
  it("saves management changes and confirms a replacement", async () => {
    vi.mocked(services.list).mockResolvedValue([managed]);
    vi.mocked(runtime.list).mockResolvedValue([
      status({
        state: "missing",
        container: container(1, { state: "missing" }),
      }),
    ]);
    vi.mocked(docker.list).mockResolvedValue([container(2)]);
    const permit = vi.spyOn(docker, "permit").mockResolvedValue(managed);
    const rebind = vi.spyOn(docker, "rebind").mockResolvedValue(registered);
    const user = dashboard();
    await user.click(await screen.findByText("Main database"));
    await user.click(await screen.findByLabelText("Automatic shutdown"));
    await user.click(button("Save management settings"));
    expect(permit).toHaveBeenCalledWith("db", { auto_stop: true });
    await user.click(button("Reconnect"));
    expect(
      await screen.findByText(/Potential replacement · same name, same image/),
    ).toBeVisible();
    await user.click(
      screen.getByLabelText("Select container example-postgres"),
    );
    expect(button("Reconnect Container")).toBeDisabled();
    await user.click(
      screen.getByLabelText("Use example-postgres for Main database"),
    );
    await user.click(button("Reconnect Container"));
    expect(rebind).toHaveBeenCalledWith("db", "2".repeat(64));
  });
  it("removes only the registration", async () => {
    vi.mocked(services.list).mockResolvedValue([managed]);
    const remove = vi.spyOn(services, "remove").mockResolvedValue();
    const stop = vi.spyOn(runtime, "single");
    const user = dashboard();
    await user.click(
      await screen.findByLabelText("Service actions for Main database"),
    );
    await user.click(await screen.findByText("Remove"));
    expect(
      screen.getByText(/Only the StackPilot registration will be removed/),
    ).toBeVisible();
    await user.click(button("Remove Service"));
    expect(remove).toHaveBeenCalledWith("db");
    expect(stop).not.toHaveBeenCalled();
  });
});

describe("Docker helpers", () => {
  it("searches and filters discovered containers", () => {
    const c = container(1, { state: "exited" });
    for (const text of ["POSTGRES", "111111", "example-stack", ""])
      expect(matches(c, text, "stopped")).toBe(true);
    expect(matches(c, "", "running")).toBe(false);
    expect(matches(c, "", "registered")).toBe(false);
    expect(matches(c, "", "unregistered")).toBe(true);
    expect(matches(c, "other", "")).toBe(false);
  });
  it("describes resemblance without claiming identity", () => {
    const d = registered.docker!;
    expect(resemblance(container(2, { image: "postgres:18" }), d)).toEqual([
      "same name",
      "same image repository",
    ]);
    expect(resemblance(container(2, { name: "x", image: "redis" }), d)).toEqual(
      [],
    );
  });
  it("shows the connection state in Settings and retries", async () => {
    vi.spyOn(docker, "status").mockResolvedValue({
      state: "daemon_unreachable",
      message: "Docker Engine is not reachable",
      containers: null,
      running: null,
      registered: 2,
      checked_at: null,
    });
    const reconnect = vi
      .spyOn(docker, "reconnect")
      .mockImplementation(() => docker.status());
    const user = setup(
      <Settings prefs={{ sidebar: "expanded" } as Preferences} />,
    );
    expect(await screen.findByText("Daemon unreachable")).toBeVisible();
    await user.click(button("Retry Connection"));
    expect(reconnect).toHaveBeenCalledOnce();
  });
});
