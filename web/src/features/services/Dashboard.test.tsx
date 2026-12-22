import { runtime, uptime, type Runtime } from "./runtime";
import { beforeEach, describe, it, expect, vi } from "vitest";
import { render, screen, within, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import userEvent from "@testing-library/user-event";
import { QueryClientProvider, QueryClient } from "@tanstack/react-query";
import { ActionsContext } from "../workspaces/actions";
import { Dashboard } from "./Dashboard";
import {
  services,
  defaults,
  command,
  type Service,
  type Detection,
} from "./model";
import { ApiError } from "../../services/api";
import type { Workspace } from "../../types/workspace";

const app: Service = {
  ...defaults,
  trusted: false,
  id: "one",
  name: "Main API",
  description: "Local API",
  category: "backend",
  working_directory: "/projects/api",
  project_type: "go",
  workspace_id: "id",
  directory_missing: false,
  created_at: "2026-12-14T00:00:00Z",
  updated_at: "2026-12-14T00:00:00Z",
  executable: "make",
  arguments: ["run", "dev"],
  environment_references: [],
};
const workspace: Workspace = {
  id: "id",
  name: "Platform",
  description: "",
  root_directory: "/projects",
  icon: "layers",
  color: "#818CF8",
  is_pinned: false,
  created_at: app.created_at,
  updated_at: app.updated_at,
  last_opened_at: null,
  service_count: 1,
};
const detected: Detection = {
  name: "api",
  category: "backend",
  working_directory: "/projects/api",
  project_type: "go",
  project_types: ["go"],
  commands: ["make run"],
  make_targets: ["run", "test"],
  module: "example/api",
  package_manager: "",
  files: ["Makefile", "go.mod"],
  scripts: [],
  environment_files: [".env.dev"],
  ports: [],
  warnings: [],
};
beforeEach(() => {
  vi.spyOn(runtime, "list").mockResolvedValue([idle]);
  vi.spyOn(services, "list").mockResolvedValue([app]);
  vi.spyOn(services, "browse").mockResolvedValue({
    path: "/projects",
    home: "/home/test",
    parent: "",
    directories: [{ path: "/projects/api", name: "api" }],
    roots: ["/projects"],
  });
  vi.spyOn(services, "detect").mockResolvedValue(detected);
  vi.spyOn(services, "parse").mockResolvedValue({
    executable: "make",
    arguments: ["run", "dev"],
  });
  vi.spyOn(services, "references").mockResolvedValue({ ".env.dev": true });
});
function setup(adding = false) {
  const notify = vi.fn();
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <MemoryRouter>
      <QueryClientProvider client={client}>
        <ActionsContext.Provider value={{ show: vi.fn(), notify }}>
          <Dashboard
            workspace={workspace}
            adding={adding}
            setAdding={vi.fn()}
          />
        </ActionsContext.Provider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
  return userEvent.setup();
}
const button = (name: string) => screen.getByRole("button", { name });
const next = () => button("Next");
describe("Service configuration", () => {
  it("shows the empty state and configuration count", async () => {
    vi.mocked(services.list).mockResolvedValue([]);
    setup();
    expect(await screen.findByText("No services configured")).toBeVisible();
    expect(screen.getByText("0")).toBeVisible();
  });
  it("shows a retry action on backend failure", async () => {
    vi.mocked(services.list).mockRejectedValue(new Error("offline"));
    setup();
    expect(await screen.findByText("Could not load services")).toBeVisible();
    expect(button("Try again")).toBeVisible();
  });
  it("browses, detects metadata and saves a manual command and two endpoints", async () => {
    const save = vi.spyOn(services, "create").mockResolvedValue(app);
    const user = setup(true);
    await user.click(await screen.findByText("Browse"));
    await user.click(await screen.findByText("api"));
    await user.click(button("Select Directory"));
    expect(await screen.findByText("Go project detected")).toBeVisible();
    await user.click(next());
    expect(screen.getByLabelText("Service name")).toHaveValue("api");
    expect(screen.getByText("make test")).toBeInTheDocument();
    await user.type(screen.getByLabelText("Start command"), "make run dev");
    expect(await screen.findByText('["run","dev"]')).toBeVisible();
    await user.click(next());
    expect(screen.getByLabelText(".env.dev")).not.toBeChecked();
    await user.click(screen.getByLabelText(".env.dev"));
    for (const [i, name] of ["API", "RPC"].entries()) {
      await user.click(button("Add Endpoint"));
      await user.type(screen.getAllByLabelText("Endpoint name")[i], name);
      await user.type(
        screen.getAllByLabelText("Port")[i],
        i ? "50051" : "8080",
      );
    }
    await user.selectOptions(screen.getAllByLabelText("Protocol")[1], "grpc");
    await user.click(next());
    await user.click(button("Save Service"));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith(
        "id",
        expect.objectContaining({
          arguments: ["run", "dev"],
          environment_files: [".env.dev"],
          endpoints: [
            expect.objectContaining({ port: 8080 }),
            expect.objectContaining({ protocol: "grpc", port: 50051 }),
          ],
        }),
      ),
    );
  }, 12000);
  it("allows manual External configuration without a directory or command", async () => {
    const save = vi.spyOn(services, "create").mockResolvedValue(app);
    const user = setup(true);
    await user.click(await screen.findByText("External Service"));
    await user.click(next());
    await user.type(screen.getByLabelText("Service name"), "IDE");
    await user.click(next());
    await user.click(next());
    await user.click(button("Save Service"));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith(
        "id",
        expect.objectContaining({
          execution_mode: "external",
          executable: "",
          endpoints: [],
        }),
      ),
    );
  });
  it("preserves edits when detection is late and presents server conflicts", async () => {
    let finish!: (value: Detection) => void;
    vi.mocked(services.detect).mockReturnValue(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
    vi.spyOn(services, "create").mockRejectedValue(
      new ApiError("Conflict", { name: "Name already used" }, 409),
    );
    const user = setup(true);
    await user.type(
      await screen.findByLabelText("Working directory"),
      "/projects/api",
    );
    await user.click(next());
    await user.type(screen.getByLabelText("Service name"), "Worker");
    await user.selectOptions(screen.getByLabelText("Category"), "worker");
    finish(detected);
    await screen.findByText("Suggested commands");
    expect(screen.getByLabelText("Service name")).toHaveValue("Worker");
    expect(screen.getByLabelText("Category")).toHaveValue("worker");
    await user.type(screen.getByLabelText("Start command"), "make run dev");
    await screen.findByText('["run","dev"]');
    await user.click(next());
    await user.click(next());
    await user.click(button("Save Service"));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Name already used",
    );
  });
  it("filters, opens details and edits ordered arguments", async () => {
    const edit = vi.spyOn(services, "edit").mockResolvedValue(app);
    const user = setup();
    await screen.findByText("Main API");
    await user.type(screen.getByLabelText("Search services"), "none");
    await user.click(button("Clear filters"));
    await user.selectOptions(
      screen.getByLabelText("Filter by category"),
      "frontend",
    );
    await user.click(button("Clear filters"));
    await user.click(button("Main API"));
    expect(
      within(screen.getByRole("dialog")).getByText("make run dev"),
    ).toBeVisible();
    await user.click(button("Edit Service"));
    await user.click(next());
    await user.click(button("Advanced"));
    await user.click(button("Move Argument 2 up"));
    await user.click(next());
    await user.click(next());
    await user.click(button("Save Service"));
    await waitFor(() =>
      expect(edit).toHaveBeenCalledWith(
        "one",
        expect.objectContaining({ arguments: ["dev", "run"] }),
      ),
    );
  });
  it("duplicates and confirms before removal", async () => {
    const duplicate = vi
      .spyOn(services, "duplicate")
      .mockResolvedValue({ ...app, id: "copy" });
    const remove = vi.spyOn(services, "remove").mockResolvedValue(undefined);
    const user = setup();
    await user.click(await screen.findByText("Main API"));
    await user.click(button("Duplicate Service"));
    await waitFor(() => expect(duplicate).toHaveBeenCalledWith("one"));
    await user.click(button("Main API"));
    await user.click(button("Remove Service"));
    expect(remove).not.toHaveBeenCalled();
    await user.click(button("Remove Service"));
    await waitFor(() => expect(remove).toHaveBeenCalledWith("one"));
  });
  it("quotes literal values for copying without reordering", () => {
    expect(
      command({
        executable: "./start here",
        arguments: ["one", "two words", "", "a'b"],
      }),
    ).toBe("'./start here' one 'two words' '' 'a'\\''b'");
  });
});

const idle: Runtime = {
  service_id: "one",
  state: "stopped",
  ownership: "unknown",
  started_at: null,
  exited_at: null,
  pid: null,
  process_group_id: null,
  uptime_seconds: null,
  last_error: null,
  last_exit_code: null,
  last_exit_signal: null,
  restart_required: false,
  forced: false,
  stop_requested: false,
};
const running: Runtime = {
  ...idle,
  state: "running",
  ownership: "managed",
  pid: 18234,
  process_group_id: 18234,
  uptime_seconds: 147,
};
describe("Runtime", () => {
  it("reviews once, prevents duplicate launch and refreshes the workspace after restart and stop", async () => {
    const trust = vi.spyOn(runtime, "trust").mockResolvedValue(undefined);
    let finish!: () => void;
    const single = vi
      .spyOn(runtime, "single")
      .mockImplementation(async (_, op) => {
        if (op === "start")
          await new Promise<void>((resolve) => (finish = resolve));
        const state = op === "stop" ? idle : running;
        vi.mocked(services.list).mockResolvedValue([{ ...app, trusted: true }]);
        vi.mocked(runtime.list).mockResolvedValue([state]);
        return state;
      });
    const user = setup();
    await user.click(
      await screen.findByRole("button", { name: "Start Main API" }),
    );
    expect(screen.getByRole("dialog")).toHaveTextContent("/projects/api");
    expect(single).not.toHaveBeenCalled();
    await user.click(button("Trust and Start"));
    expect(trust).toHaveBeenCalledWith(app);
    expect(button("Trust and Start")).toBeDisabled();
    finish();
    expect(await screen.findByText("18234")).toBeVisible();
    expect(screen.getByText("2m 27s")).toBeVisible();
    expect(screen.getByText("Running")).toBeVisible();
    await user.click(button("Restart Main API"));
    await waitFor(() => expect(single).toHaveBeenCalledWith("one", "restart"));
    await waitFor(() => expect(button("Stop Main API")).toBeEnabled());
    await user.click(button("Stop Main API"));
    expect(await screen.findByText("Stopped")).toBeVisible();
    expect(single).toHaveBeenCalledTimes(3);
    expect(trust).toHaveBeenCalledTimes(1);
    expect(uptime(3700)).toBe("1h 1m");
    expect(uptime(null)).toBe("—");
  });
  it("shows errors, plain text diagnostics, retry and restart required", async () => {
    vi.mocked(services.list).mockResolvedValue([{ ...app, trusted: true }]);
    vi.mocked(runtime.list).mockResolvedValue([
      {
        ...idle,
        state: "failed",
        last_error: "Exited with code 7",
        last_exit_code: 7,
        stderr: "<b>error</b>",
      },
    ]);
    const retry = vi.spyOn(runtime, "single").mockImplementation(async () => {
      vi.mocked(runtime.list).mockResolvedValue([
        { ...running, restart_required: true },
      ]);
      return running;
    });
    const user = setup();
    await user.click(await screen.findByText("View Error"));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("Exited with code 7");
    expect(dialog).toHaveTextContent("<b>error</b>");
    await user.click(button("Retry"));
    await waitFor(() => expect(retry).toHaveBeenCalledWith("one", "start"));
    expect(await screen.findByText(/Restart required to apply/)).toBeVisible();
    expect(button("Copy PID")).toBeInTheDocument();
  });
  it("keeps disabled managed services stoppable and hides external actions", async () => {
    vi.mocked(services.list).mockResolvedValue([
      { ...app, enabled: false },
      { ...app, id: "two", name: "IDE", execution_mode: "external" },
    ]);
    vi.mocked(runtime.list).mockResolvedValue([
      running,
      { ...idle, service_id: "two", state: "unknown", ownership: "external" },
    ]);
    setup();
    expect(
      await screen.findByRole("button", { name: "Stop Main API" }),
    ).toBeEnabled();
    expect(
      screen.queryByRole("button", { name: "Restart Main API" }),
    ).toBeNull();
    expect(
      screen.queryByRole("button", { name: /^(Stop|Start|Restart) IDE/ }),
    ).toBeNull();
    expect(button("Start All")).toBeDisabled();
  });
  it("targets selected records and reports independent workspace results", async () => {
    vi.mocked(services.list).mockResolvedValue([{ ...app, trusted: true }]);
    const bulk = vi
      .spyOn(runtime, "bulk")
      .mockResolvedValue([{ service_id: "one", result: "started" }]);
    const user = setup();
    await user.click(await screen.findByLabelText("Select Main API"));
    await user.click(button("Start Selected"));
    await waitFor(() =>
      expect(bulk).toHaveBeenCalledWith("id", "start", ["one"]),
    );
    expect(await screen.findByText("1 requested")).toBeVisible();
    await user.click(button("Restart All"));
    await waitFor(() =>
      expect(bulk).toHaveBeenCalledWith("id", "restart", undefined),
    );
  });
  it("shows unavailable instead of inventing a stopped state", async () => {
    vi.mocked(runtime.list).mockRejectedValue(new Error("offline"));
    setup();
    expect(await screen.findByText("Runtime unavailable")).toBeVisible();
    expect(screen.queryByText("Stopped")).toBeNull();
    expect(button("Start All")).toBeDisabled();
  });
});

describe("Readiness and dependencies", () => {
  function withGraph(health: string) {
    const external: Service = {
      ...app,
      id: "outside",
      execution_mode: "external",
      name: "Dev cache",
      endpoints: [
        {
          id: "socket",
          host: "127.0.0.1",
          port: 6380,
          protocol: "redis",
          is_primary: true,
          path: "",
          name: "RESP",
        },
      ],
    };
    vi.mocked(services.list).mockResolvedValue([app, external]);
    vi.mocked(runtime.list).mockResolvedValue([
      running,
      {
        ...idle,
        service_id: "outside",
        state: "unknown",
        ownership: "external",
      },
    ]);
    const graph = {
      checks: { socket: { id: "ping", type: "redis", enabled: true } },
      dependencies: [
        {
          id: "link",
          source_service_id: app.id,
          target_service_id: external.id,
          target_endpoint_id: "socket",
          startup_condition: "ready",
          enabled: true,
          relationship_type: "required",
          startup_timeout_ms: 30000,
          auto_start: false,
        },
      ],
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (url) => {
      const path = String(url);
      return Response.json(
        path.endsWith("/graph")
          ? graph
          : path.endsWith("/health")
            ? { socket: { state: health } }
            : path.endsWith("/metrics")
              ? { services: [] }
              : path.endsWith("/git")
                ? { repositories: [] }
                : [],
      );
    });
    return setup();
  }
  it("separates dependency degradation from a running process", async () => {
    const user = withGraph("unhealthy");
    await user.click(
      await screen.findByRole("button", { name: "Degraded · 0/1 ready" }),
    );
    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.getByRole("combobox", { name: "Relationship" })).toHaveValue(
      "required",
    );
    expect(dialog.getByRole("checkbox", { name: /Auto-start/ })).toBeDisabled();
    expect(
      dialog.getByRole("combobox", { name: "Startup condition" }),
    ).toHaveValue("ready");
    expect(dialog.queryByRole("checkbox", { name: /Main API/ })).toBeNull();
  });
  it("opens the protocol check from a health cell", async () => {
    const user = withGraph("healthy");
    await screen.findByText("1/1 ready");
    await user.click(button("healthy"));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("Redis / Valkey PING");
    expect(
      within(dialog).getByRole("button", { name: "Test Connection" }),
    ).toBeEnabled();
  });
});
