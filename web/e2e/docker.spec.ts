import { test, expect, type Page } from "./fixture";
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { once } from "node:events";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Service } from "../src/features/services/model";

// The real SDK talks to a fake Docker Engine on a private socket. These tests
// never contact a Docker daemon on this machine.
function engine(root: string) {
  const child = spawn("../bin/fakedocker", [join(root, "docker.sock")], {
    stdio: ["pipe", "pipe", "inherit"],
  });
  const lines = createInterface({ input: child.stdout });
  async function send(command: object) {
    const reply = once(lines, "line", { signal: AbortSignal.timeout(5000) });
    child.stdin.write(JSON.stringify(command) + "\n");
    return JSON.parse((await reply)[0]);
  }
  return {
    add: (number: number, container: object): Promise<string> =>
      send({ op: "add", number, container }),
    act: (id: string, value: string) => send({ op: "act", id, value }),
    log: (id: string, value: string, text: string) =>
      send({ op: "log", id, value, text }),
    get: (id: string) => send({ op: "get", id }),
    down: () => send({ op: "down" }),
    up: () => send({ op: "up" }),
    close: async () => {
      const done = once(child, "exit");
      child.stdin.end();
      await done;
    },
  };
}

async function inspect(page: Page, stage: string) {
  for (const [width, height] of [
    [1366, 768],
    [1440, 900],
    [1920, 1080],
  ]) {
    await page.setViewportSize({ width, height });
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    const clipped = await page.locator("button:visible").evaluateAll((all) =>
      all
        .filter((e) => {
          const box = e.getBoundingClientRect();
          return (
            !e.closest(".service-table") &&
            (box.right > innerWidth + 1 || box.left < 0)
          );
        })
        .map((e) => e.textContent),
    );
    expect(clipped).toEqual([]);
    if (process.env.STACKPILOT_SCREENSHOTS)
      await page.screenshot({
        path: join(
          process.env.STACKPILOT_SCREENSHOTS,
          "docker-" + stage + "-" + width + ".png",
        ),
        animations: "disabled",
      });
  }
}

test("register, orchestrate, share and recover containers", async ({
  page,
  backend,
}) => {
  test.setTimeout(120000);
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const headers = {
    Authorization:
      "Bearer " +
      readFileSync(
        join(backend.root, "config/stackpilot/api-token"),
        "utf8",
      ).trim(),
  };
  async function api(path: string, data?: object, method = "POST") {
    const r = await page.request.fetch("/api/v1/" + path, {
      method,
      headers,
      data,
    });
    expect(r.ok(), await r.text()).toBeTruthy();
    return r.status() === 204 ? null : r.json();
  }

  // Without Docker everything else works, and Settings explains the state.
  await page.goto("/settings");
  const integration = page.getByLabel("Docker Integration");
  await expect(integration).toContainText("Not available");
  await inspect(page, "unavailable");
  const docker = engine(backend.root);
  try {
    const database = await docker.add(1, {
      name: "example-postgres",
      image: "postgres:17",
      state: "exited",
      health: "starting",
      healthyAfter: 3e8,
      env: ["POSTGRES_PASSWORD=browser-secret"],
      bindings: [{ container: "5432/tcp", ip: "127.0.0.1" }],
      serve: true,
      project: "example-stack",
    });
    const broker = await docker.add(2, {
      name: "example-rabbitmq",
      image: "rabbitmq:4-management",
      state: "running",
      bindings: [{ container: "5672/tcp", ip: "127.0.0.1", port: 35672 }],
    });
    const cache = await docker.add(3, {
      name: "example-valkey",
      image: "valkey/valkey:8",
      state: "running",
      bindings: [{ container: "6379/tcp", ip: "127.0.0.1", port: 36379 }],
    });
    await expect(async () => {
      await page.getByRole("button", { name: "Retry Connection" }).click();
      await expect(integration).toContainText("Available", { timeout: 500 });
    }).toPass();
    await expect(integration).toContainText("3 total · 2 running");
    await inspect(page, "settings");

    const first = await api("workspaces", { name: "Example Platform" });
    const second = await api("workspaces", { name: "Example Reports" });
    writeFileSync(
      join(backend.root, "app.cjs"),
      `console.log("application ready");setInterval(()=>{},1000)`,
    );
    async function app(workspace: string, name: string): Promise<Service> {
      const n = await api("workspaces/" + workspace + "/services", {
        name,
        category: "backend",
        working_directory: backend.root,
        executable: "node",
        arguments: ["app.cjs"],
      });
      await api("services/" + n.id + "/trust", { updated_at: n.updated_at });
      return n;
    }
    const main = await app(first.id, "Main API");
    const reports = await app(second.id, "Reports API");

    await page.goto("/workspaces/" + first.id);
    await page.getByRole("button", { name: "Add Service" }).first().click();
    await page.getByRole("button", { name: /Docker Container/ }).click();
    const wizard = page.getByRole("dialog");
    await expect(wizard.getByText("example-postgres")).toBeVisible();
    await inspect(page, "discovery");
    await wizard.getByLabel("Search containers").fill("example-stack");
    await expect(wizard.getByText("example-rabbitmq")).toBeHidden();
    await wizard.getByLabel("Search containers").fill("");
    await wizard.getByLabel("Filter containers").selectOption("running");
    await expect(wizard.getByText("example-postgres")).toBeHidden();
    await wizard.getByLabel("Filter containers").selectOption("");
    for (const name of [
      "example-postgres",
      "example-rabbitmq",
      "example-valkey",
    ])
      await wizard.getByLabel("Select container " + name).check();
    await wizard.getByRole("button", { name: "Next" }).click();
    const draft = wizard.locator("details").first();
    await expect(draft.getByLabel("Service name")).toHaveValue("PostgreSQL");
    await expect(
      draft.getByText(
        "Observe this container without controlling its lifecycle.",
      ),
    ).toBeVisible();
    await draft.getByRole("button", { name: /^Managed/ }).click();
    await draft.getByLabel("Automatic startup").check();
    await expect(draft.getByLabel("Automatic shutdown")).not.toBeChecked();
    await draft.getByLabel("Automatic shutdown").check();
    await draft.getByRole("button", { name: "Add Endpoint" }).click();
    await draft.getByLabel("Endpoint name").fill("SQL");
    await draft.getByLabel("Protocol").selectOption("postgresql");
    await draft.getByLabel("Published container port").selectOption("5432/tcp");
    await expect(draft.getByLabel("Readiness")).toHaveValue("docker");
    await inspect(page, "configuration");
    await wizard.getByRole("button", { name: "Next" }).click();
    await expect(
      wizard.getByText("No container will be started"),
    ).toBeVisible();
    await inspect(page, "review");
    await wizard.getByRole("button", { name: "Register 3 Containers" }).click();
    await expect(wizard).toBeHidden();
    const row = (name: string) =>
      page.getByRole("row").filter({ hasText: name });
    await expect(row("PostgreSQL")).toContainText("Stopped");
    await expect(row("RabbitMQ")).toContainText("Running");
    await expect(row("RabbitMQ")).toContainText("Monitor Only");
    await expect(row("RabbitMQ").getByTitle("Stop RabbitMQ")).toHaveCount(0);
    expect((await docker.get(database)).starts).toBe(0);
    await inspect(page, "dashboard");

    const services: Service[] = await api(
      "workspaces/" + first.id + "/services",
      undefined,
      "GET",
    );
    const sql = services.find((s) => s.docker?.container_id === database)!;
    const other = await api("workspaces/" + second.id + "/docker-services", {
      container_id: database,
      name: "Shared database",
      management_mode: "managed",
      auto_start: true,
      auto_stop: true,
    });
    for (const [source, target] of [
      [main, sql],
      [reports, other],
    ])
      await api("services/" + source.id + "/dependencies", {
        target_service_id: target.id,
        startup_condition: "running",
        auto_start: true,
        startup_timeout_ms: 15000,
      });
    await page.reload();

    // One action starts the container, waits for Docker health, then the app.
    await row("Main API").getByTitle("Start with Dependencies").first().click();
    const plan = page.getByRole("dialog");
    await expect(plan).toContainText("PostgreSQL");
    await inspect(page, "startup-plan");
    await plan.getByRole("button", { name: /^Start/ }).click();
    await expect(row("Main API")).toContainText("Running");
    await expect(row("PostgreSQL")).toContainText("Running");
    expect((await docker.get(database)).starts).toBe(1);

    // Runtime details and unified logs.
    await docker.log(database, "stderr", "slow query example");
    await row("PostgreSQL")
      .getByRole("button", { name: "PostgreSQL" })
      .first()
      .click();
    const drawer = page.getByRole("dialog");
    await expect(drawer).toContainText("Started by StackPilot");
    await expect(drawer).toContainText("Example Reports");
    await expect(drawer).toContainText("Healthy");
    await expect(drawer).not.toContainText("browser-secret");
    await inspect(page, "details");
    await drawer.getByRole("button", { name: "View Logs" }).click();
    await expect(page.getByText("slow query example").first()).toBeVisible();

    // The other workspace needs the container, so this one preserves it.
    const op = await api("workspaces/" + second.id + "/operations", {
      action: "start",
      service_ids: [reports.id],
    });
    await expect(async () => {
      const state = await api(
        "operations/" + op.operation_id,
        undefined,
        "GET",
      );
      expect(state.state).toBe("completed");
    }).toPass();
    await page.getByRole("button", { name: "Stop All", exact: true }).click();
    const shutdown = page.getByRole("dialog");
    await expect(shutdown).toContainText("Containers that keep running");
    await expect(shutdown).toContainText(
      "Required by Reports API in another workspace",
    );
    await expect(shutdown).toContainText("RabbitMQ · Monitor Only");
    await inspect(page, "shutdown-plan");
    await shutdown.getByRole("button", { name: "Stop", exact: true }).click();
    await expect(row("Main API")).toContainText("Stopped");
    expect((await docker.get(database)).state).toBe("running");

    // The last consumer releases it.
    await page.goto("/workspaces/" + second.id);
    await page.getByRole("button", { name: "Stop All", exact: true }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Stop", exact: true })
      .click();
    await expect(row("Shared database")).toContainText("Stopped");
    expect((await docker.get(database)).state).toBe("exited");
    for (const id of [broker, cache])
      expect((await docker.get(id)).stops).toBe(0);

    // Configuration survives a backend restart. Containers are untouched.
    await page.goto("/workspaces/" + first.id);
    await backend.restart();
    await page.reload();
    await expect(row("RabbitMQ")).toContainText("Running");

    // Docker disappears, then returns without a restart.
    await docker.down();
    await expect(row("RabbitMQ")).toContainText("Docker unavailable");
    await expect(row("Main API")).toContainText("Stopped");
    await inspect(page, "daemon-down");
    await docker.up();
    await expect(row("RabbitMQ")).toContainText("Running", { timeout: 40000 });

    // A removed container is Missing until the user reconnects it.
    await docker.act(cache, "remove");
    await expect(row("example-valkey")).toContainText("Missing");
    const next = await docker.add(4, {
      name: "example-valkey",
      image: "valkey/valkey:8",
      state: "running",
    });
    await row("example-valkey")
      .getByRole("button", { name: "Valkey" })
      .first()
      .click();
    await page.getByRole("button", { name: "Reconnect", exact: true }).click();
    const rebind = page.getByRole("dialog", { name: /^Reconnect/ });
    await expect(rebind).toContainText("Potential replacement · same name");
    const submit = rebind.getByRole("button", { name: "Reconnect Container" });
    await rebind.getByLabel("Select container example-valkey").check();
    await expect(submit).toBeDisabled();
    await rebind.getByLabel(/^Use example-valkey/).check();
    await inspect(page, "rebind");
    await submit.click();
    await expect(rebind).toBeHidden();
    await page.getByRole("button", { name: "Close" }).click();
    await expect(row("example-valkey")).toContainText("Running");

    // Removing the registration leaves the container alone.
    await page
      .getByRole("button", { name: "Service actions for Valkey" })
      .click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    await expect(page.getByRole("dialog")).toContainText(
      "Only the StackPilot registration will be removed",
    );
    await page.getByRole("button", { name: "Remove Service" }).click();
    await expect(row("example-valkey")).toHaveCount(0);
    expect(await docker.get(next)).toMatchObject({
      exists: true,
      state: "running",
      stops: 0,
    });
    expect(errors).toEqual([]);
  } finally {
    await docker.close();
  }
});
