import { services } from "../features/services/model";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, within, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClientProvider, QueryClient } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { App } from "./App";
import { api, ApiError } from "../services/api";
import type { Workspace } from "../types/workspace";

const workspace: Workspace = {
  id: "test",
  service_count: 0,
  name: "Pilot",
  description: "A local project",
  root_directory: "/tmp",
  is_pinned: false,
  color: "#818CF8",
  icon: "layers",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
  last_opened_at: null,
};
beforeEach(() => {
  vi.spyOn(services, "list").mockResolvedValue([]);
  vi.spyOn(api, "health").mockResolvedValue({
    status: "ok",
    os: "linux",
    version: "0.1.0",
  });
  vi.spyOn(api, "list").mockImplementation(async (search) =>
    workspace.name.toLowerCase().includes(search) ? [workspace] : [],
  );
  vi.spyOn(api, "get").mockResolvedValue(workspace);
  vi.spyOn(api, "open").mockResolvedValue(workspace);
});
function setup() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 10000 } },
  });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/workspaces"]}>
        <App />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return userEvent.setup();
}
const button = (name: string) => screen.getByRole("button", { name });
async function form() {
  const user = setup();
  await user.click(button("New Workspace"));
  return { user, dialog: within(await screen.findByRole("dialog")) };
}

describe("Workspace management", () => {
  it("shows persisted workspaces and directories", async () => {
    setup();
    expect(await screen.findByRole("link", { name: "Pilot" })).toBeVisible();
    expect(screen.getByText("/tmp")).toBeVisible();
  });
  it("renders the first-workspace state", async () => {
    vi.mocked(api.list).mockResolvedValue([]);
    setup();
    expect(
      await screen.findByText("Create your first workspace"),
    ).toBeVisible();
  });
  it("creates a workspace and opens the detail screen", async () => {
    const create = vi.spyOn(api, "create").mockResolvedValue(workspace);
    const { user, dialog } = await form();
    await user.type(dialog.getByPlaceholderText("My Workspace"), "Pilot");
    await user.click(dialog.getByLabelText("Pin Workspace"));
    await user.click(dialog.getByText("Create Workspace"));
    expect(await screen.findByText("No services configured")).toBeVisible();
    expect(create).toHaveBeenCalledWith(
      expect.objectContaining({ name: "Pilot", is_pinned: true }),
    );
    await waitFor(() => expect(api.open).toHaveBeenCalledTimes(1));
  });
  it("rejects blank names and overly long descriptions", async () => {
    const { user, dialog } = await form();
    await user.click(dialog.getByLabelText(/Description/));
    await user.paste("x".repeat(501));
    await user.click(dialog.getByText("Create Workspace"));
    expect(await dialog.findByText("Workspace name is required")).toBeVisible();
    expect(dialog.getByText("Use up to 500 characters")).toBeVisible();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
  it("shows server field errors in the create form", async () => {
    vi.spyOn(api, "create").mockRejectedValue(
      new ApiError("Conflict", { name: "Already used" }, 409),
    );
    const { user, dialog } = await form();
    await user.type(
      dialog.getByPlaceholderText("My Workspace"),
      "Pilot{Enter}",
    );
    expect(await dialog.findByText("Already used")).toBeVisible();
  });
  it("edits only the changed field", async () => {
    const update = vi.spyOn(api, "update").mockResolvedValue(workspace);
    const user = setup();
    await user.click(await screen.findByLabelText("Actions for Pilot"));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    expect(screen.getByPlaceholderText("My Workspace")).toHaveValue("Pilot");
    await user.type(screen.getByPlaceholderText("My Workspace"), " II");
    await user.click(button("Save Changes"));
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith("test", { name: "Pilot II" }),
    );
  });
  it("requires confirmation before deletion", async () => {
    const remove = vi.spyOn(api, "remove").mockResolvedValue(undefined);
    const user = setup();
    await user.click(await screen.findByLabelText("Actions for Pilot"));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    expect(screen.getByText(/Your local project files/)).toBeVisible();
    expect(remove).not.toHaveBeenCalled();
    await user.click(button("Delete Workspace"));
    await waitFor(() => expect(remove).toHaveBeenCalledOnce());
  });
  it("switches between grid and table and persists the preference", async () => {
    const user = setup();
    await user.click(button("list view"));
    expect(await screen.findByRole("table")).toBeVisible();
    expect(localStorage.getItem("stackpilot.view")).toBe("list");
    await user.click(button("grid view"));
    expect(screen.getByRole("article")).toBeVisible();
  });
  it("searches and resets an empty result", async () => {
    const user = setup();
    await user.type(screen.getByLabelText("Search workspaces"), "none");
    expect(await screen.findByText("No workspaces found")).toBeVisible();
    await user.click(
      within(screen.getByRole("main")).getByText("Clear search"),
    );
    expect(await screen.findByRole("article")).toBeVisible();
  });
  it("distinguishes a failed backend from an empty list", async () => {
    vi.mocked(api.list).mockRejectedValue(new Error("Unavailable"));
    vi.mocked(api.health).mockRejectedValue(new Error("Unavailable"));
    setup();
    expect(await screen.findByText("Disconnected")).toBeVisible();
    expect(await screen.findByText("Backend unavailable")).toBeVisible();
  });
  it("changes theme and sidebar preferences", async () => {
    const user = setup();
    await user.click(button("light theme"));
    expect(document.documentElement.dataset.theme).toBe("light");
    await user.click(button("Collapse sidebar"));
    expect(localStorage.getItem("stackpilot.sidebar")).toBe("collapsed");
    await user.click(button("Expand sidebar"));
    await user.click(button("system theme"));
    expect(document.documentElement.dataset.theme).toBe("dark");
  });
});
