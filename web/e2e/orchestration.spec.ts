import { test, expect } from "./fixture";
import { writeFileSync, readFileSync, existsSync, unlinkSync } from "node:fs";
import { join } from "node:path";
import { createServer } from "node:http";
import { once } from "node:events";
import type { Service } from "../src/features/services/model";
import type { Operation } from "../src/features/orchestration/useFlow";

test("shared stack, external readiness, failure, cleanup and recovery", async ({
  page,
  backend,
}) => {
  test.setTimeout(100000);
  const root = backend.root;
  writeFileSync(
    join(root, "server.cjs"),
    `
const fs=require('node:fs'),http=require('node:http')
const [name,port]=process.argv.slice(2)
fs.appendFileSync("starts",name+"\\n")
console.log("live output from",name)
http.createServer((req,res)=>{
 const ok=name!=="Shared"||fs.existsSync("release")
 if(!ok)fs.writeFileSync("waiting","")
 res.writeHead(ok?200:503);res.end()
}).listen(+port,"127.0.0.1")
`,
  );
  const headers = {
    Authorization:
      "Bearer " +
      readFileSync(join(root, "config/stackpilot/api-token"), "utf8").trim(),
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
  const ws = await api("workspaces", { name: "Local checkout" });
  const base = "workspaces/" + ws.id;
  const used = new Set<number>();
  async function port() {
    for (;;) {
      const listener = createServer().listen(0, "127.0.0.1");
      await once(listener, "listening");
      const n = (listener.address() as { port: number }).port;
      listener.close();
      await once(listener, "close");
      if (!used.has(n)) {
        used.add(n);
        return n;
      }
    }
  }
  const external = createServer((_, res) => res.end("online"));
  const ext = await port();
  async function node(name: string): Promise<Service> {
    const outside = name === "IDE";
    const number = outside ? ext : await port();
    const n = await api(base + "/services", {
      name,
      execution_mode: outside ? "external" : "local",
      working_directory: root,
      executable: outside ? "" : name === "Logger" ? "missing-logger" : "node",
      arguments: outside ? [] : ["server.cjs", name, String(number)],
      endpoints: [
        { name: "HTTP", host: "127.0.0.1", protocol: "http", port: number },
      ],
    });
    if (!outside)
      await api("services/" + n.id + "/trust", { updated_at: n.updated_at });
    if (name !== "Logger" && name !== "Admin")
      await api("services/" + n.id + "/health-checks", {
        type: "http",
        endpoint_id: n.endpoints[0].id,
        interval_ms: 1000,
        startup_interval_ms: 100,
        failure_threshold: 1,
        timeout_ms: 500,
      });
    return n;
  }
  const [web, main, pay, comm, infra, logger, ide, admin] = await Promise.all(
    [
      "WebApp",
      "Main API",
      "Payment API",
      "Communication",
      "Shared",
      "Logger",
      "IDE",
      "Admin",
    ].map(node),
  );
  async function edge(a: Service, b: Service, optional = false) {
    return api("services/" + a.id + "/dependencies", {
      target_service_id: b.id,
      relationship_type: optional ? "optional" : "required",
      startup_condition: optional ? "running" : "ready",
      target_endpoint_id: optional ? "" : b.endpoints[0].id,
      auto_start: b.execution_mode === "local",
      startup_timeout_ms: 15000,
    });
  }
  await edge(web, main);
  await edge(web, pay);
  await edge(web, comm);
  const shared = await edge(main, infra);
  await edge(main, logger, true);
  await edge(pay, infra);
  await edge(comm, ide);
  const starts = () =>
    existsSync(join(root, "starts"))
      ? readFileSync(join(root, "starts"), "utf8").trim().split("\n")
      : [];
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true }).first();
  const menu = async (name: string, action: string) => {
    await button("Service actions for " + name).click();
    await page.getByRole("menuitem", { name: action, exact: true }).click();
  };
  const launch = async () => {
    await menu("WebApp", "Start with Dependencies");
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Start", exact: true })
      .click();
  };
  const op = page.locator(".flow-progress");
  const status = async (n: Service) =>
    (await api("services/" + n.id + "/runtime", undefined, "GET")).state;
  const done = async (operation: Operation) => {
    await expect
      .poll(
        async () =>
          (await api("operations/" + operation.operation_id, undefined, "GET"))
            .state,
      )
      .toMatch(/^completed/);
  };
  try {
    await page.setViewportSize({ width: 1366, height: 768 });
    await page.goto("/" + base);
    await menu("WebApp", "Preview Startup Plan");
    await expect(page.getByRole("dialog")).toContainText("7 affected");
    await expect(page.getByRole("dialog").getByText(/Excluded/)).toBeVisible();
    expect(starts()).toEqual([]);
    await button("Start").click();
    await expect.poll(() => existsSync(join(root, "waiting"))).toBe(true);
    expect(starts()).toEqual(["Shared"]);
    await expect(op).toContainText("Waiting for");
    writeFileSync(join(root, "release"), "ok");
    await expect
      .poll(() => starts())
      .toEqual(expect.arrayContaining(["Main API", "Payment API"]));
    expect(starts()).not.toContain("Communication");
    expect(starts()).not.toContain("WebApp");
    external.listen(ext, "127.0.0.1");
    await once(external, "listening");
    await expect(op).toContainText("completed with warnings");
    expect(starts().at(-1)).toBe("WebApp");
    expect(starts().filter((n) => n === "Shared")).toHaveLength(1);
    expect(await status(admin)).toBe("stopped");
    await button("View Logs for WebApp").click();
    await expect(page.locator(".log-scroll").first()).toContainText(
      "live output from WebApp",
    );
    await page.reload();
    await expect(op).toContainText("completed with warnings");
    await expect(page.locator(".log-view .live").first()).toHaveText(
      "Connected",
    );
    await expect(button("Stop WebApp")).toBeEnabled();
    for (const [width, height] of [
      [1366, 768],
      [1440, 900],
      [1920, 1080],
    ]) {
      await page.setViewportSize({ width, height });
      if (process.env.STACKPILOT_SCREENSHOTS)
        await page.screenshot({
          path: join(
            process.env.STACKPILOT_SCREENSHOTS,
            "flow-" + width + ".png",
          ),
        });
    }
    await button("Expand operation").click();
    await expect(op).toContainText("Optional Logger unavailable");
    await button("Minimize operation").click();
    await menu("WebApp", "Stop with Unused Dependencies");
    await button("Stop").click();
    await expect.poll(() => status(infra)).toBe("stopped");
    expect((await fetch("http://127.0.0.1:" + ext)).ok).toBe(true);
    unlinkSync(join(root, "release"));
    await api(
      "dependencies/" + shared.id,
      { startup_timeout_ms: 650 },
      "PATCH",
    );
    await launch();
    await expect(op).toContainText("Main API → Shared → Timeout");
    writeFileSync(join(root, "release"), "ok");
    await button("Retry failed steps").click();
    await expect.poll(() => status(web)).toBe("running");
    await expect(op).toContainText("completed with warnings");
    await edge(admin, infra);
    await done(
      await api(base + "/operations", {
        action: "start",
        service_ids: [admin.id],
      }),
    );
    await menu("WebApp", "Stop with Unused Dependencies");
    await expect(page.getByRole("dialog")).toContainText("Shared");
    await button("Stop").click();
    await expect.poll(() => status(main)).toBe("stopped");
    expect(await status(infra)).toBe("running");
    await done(
      await api(base + "/operations", {
        action: "stop_unused",
        service_ids: [admin.id],
      }),
    );
    await menu("Shared", "View Dependencies");
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Find dependency").fill("WebApp");
    await dialog.getByRole("checkbox", { name: /WebApp/ }).check();
    await dialog.getByRole("button", { name: /Add dependencies/ }).click();
    await button("Save dependencies").click();
    await expect(dialog.getByRole("alert")).toContainText(
      "Circular startup dependency",
    );
    await button("Close").click();
    unlinkSync(join(root, "release"));
    await api(
      "dependencies/" + shared.id,
      { startup_timeout_ms: 15000 },
      "PATCH",
    );
    await launch();
    await expect.poll(() => status(infra)).toBe("running");
    await button("Cancel and stop new services").click();
    await expect(op).toContainText("cancelled");
    await expect.poll(() => status(infra)).toBe("stopped");
  } finally {
    external.closeAllConnections();
    external.close();
  }
});

test("configure and test an External dependency in the drawer", async ({
  page,
  backend,
}) => {
  const headers = {
    Authorization:
      "Bearer " +
      readFileSync(
        join(backend.root, "config/stackpilot/api-token"),
        "utf8",
      ).trim(),
  };
  async function add(path: string, data: object) {
    const res = await page.request.post("/api/v1/" + path, { data, headers });
    expect(res.ok()).toBeTruthy();
    return res.json();
  }
  const { id } = await add("workspaces", { name: "Checks" });
  const base = "workspaces/" + id;
  const external = createServer((req, res) => {
    res.writeHead(req.url === "/ready" ? 204 : 503);
    res.end();
  }).listen(0, "127.0.0.1");
  await once(external, "listening");
  try {
    const port = (external.address() as { port: number }).port;
    await add(base + "/services", {
      name: "Local worker",
      working_directory: backend.root,
      executable: "sleep",
      arguments: ["60"],
    });
    await add(base + "/services", {
      name: "External API",
      execution_mode: "external",
      endpoints: [{ name: "Rest", protocol: "http", host: "127.0.0.1", port }],
    });
    await page.goto("/" + base);
    const drawer = page.getByRole("dialog");
    const btn = (label: string) =>
      drawer.getByRole("button", { name: label, exact: true });
    await page
      .getByRole("button", { name: "External API", exact: true })
      .click();
    await btn("Health Checks").click();
    await btn("Add health check").click();
    await drawer.getByLabel("Expected status").fill("999");
    await btn("Save check").click();
    await expect(drawer.getByRole("alert")).toContainText("HTTP codes");
    await drawer.getByLabel("Expected status").fill("204");
    await btn("Save check").click();
    await btn("Test Connection").click();
    await expect(drawer.getByRole("status")).toContainText("HTTP 503");
    await btn("Edit check").click();
    await drawer.getByLabel("Path", { exact: true }).fill("/ready");
    await btn("Save check").click();
    await expect(btn("Save check")).toHaveCount(0);
    await btn("Test Connection").click();
    await expect(drawer.getByRole("status")).toContainText(/^healthy +· .* ms/);
    await btn("Close").click();
    await page
      .getByRole("button", { name: "Local worker", exact: true })
      .click();
    await btn("Dependencies").click();
    await drawer.getByRole("checkbox", { name: /External API/ }).check();
    await drawer.getByRole("button", { name: /Add dependencies/ }).click();
    await expect(drawer.getByLabel(/Auto-start/)).toBeDisabled();
    await expect(drawer.getByLabel("Startup condition")).toHaveValue("ready");
    await drawer.getByLabel("Target endpoint").selectOption({ index: 1 });
    await btn("Save dependencies").click();
    await expect(btn("Save dependencies")).toBeDisabled();
    await drawer
      .getByRole("combobox", { name: "Relationship" })
      .selectOption("optional");
    await btn("Save dependencies").click();
    await expect(btn("Save dependencies")).toBeDisabled();
    await btn("Close").click();
    await page
      .getByRole("button", { name: "Service actions for Local worker" })
      .click();
    await page.getByRole("menuitem", { name: "Start Only" }).click();
    await btn("Trust and Start").click();
    await expect(
      page.getByRole("button", { name: "Stop Local worker" }),
    ).toBeEnabled();
    await page
      .getByRole("button", { name: "Local worker", exact: true })
      .click();
    await btn("Dependencies").click();
    await expect(
      drawer.getByRole("combobox", { name: "Relationship" }),
    ).toHaveValue("optional");
    await btn("Remove").click();
    await btn("Save dependencies").click();
    await expect(drawer).toContainText("No dependencies configured");
  } finally {
    external.closeAllConnections();
    external.close();
  }
});

test("Running keeps a selected gRPC endpoint without a health check", async ({
  page,
  backend,
}) => {
  const headers = {
    Authorization:
      "Bearer " +
      readFileSync(
        join(backend.root, "config/stackpilot/api-token"),
        "utf8",
      ).trim(),
  };
  async function add(path: string, data: object) {
    const response = await page.request.post("/api/v1/" + path, {
      headers,
      data,
    });
    expect(response.ok()).toBeTruthy();
    return response.json();
  }
  const { id } = await add("workspaces", { name: "Local RPC" });
  const base = "workspaces/" + id;
  const local = {
    working_directory: backend.root,
    executable: "sleep",
    arguments: ["60"],
  };
  const payment: Service = await add(base + "/services", {
    ...local,
    name: "Payment",
    endpoints: [
      { name: "HTTP", protocol: "http", host: "127.0.0.1", port: 50010 },
      { name: "Payment RPC", protocol: "grpc", host: "127.0.0.1", port: 50002 },
    ],
  });
  await add(base + "/services", { ...local, name: "Consumer" });
  async function open() {
    await page.goto("/" + base);
    await page.getByRole("button", { name: "Consumer", exact: true }).click();
    await drawer
      .getByRole("button", { name: "Dependencies", exact: true })
      .click();
  }
  const drawer = page.getByRole("dialog");
  const endpoint = drawer.getByLabel("Target endpoint");
  const condition = drawer.getByLabel("Startup condition");
  const save = drawer.getByRole("button", { name: "Save dependencies" });
  const rpc = payment.endpoints[1].id!;
  await open();
  await drawer.getByRole("checkbox", { name: /Payment/ }).check();
  await drawer.getByRole("button", { name: /Add dependencies/ }).click();
  await endpoint.selectOption(rpc);
  await expect(condition).toHaveValue("running");
  await condition.selectOption("ready");
  await expect(endpoint).toHaveValue(rpc);
  await expect(drawer.getByText(/Configure Health Checks/)).toBeVisible();
  await save.click();
  await expect(drawer.getByRole("alert")).toContainText(
    "requires an enabled readiness check",
  );
  await condition.selectOption("running");
  await expect(drawer.getByRole("alert")).toHaveCount(0);
  await expect(endpoint).toHaveValue(rpc);
  await expect(drawer.getByText(/Configure Health Checks/)).toHaveCount(0);
  await save.click();
  await expect(drawer.getByText(/keeps the selected endpoint/)).toBeVisible();
  await expect(save).toBeDisabled();
  await open();
  await expect(endpoint).toHaveValue(rpc);
  await expect(condition).toHaveValue("running");
  await expect(drawer.getByLabel(/Auto-start/)).toBeChecked();
});

test("Dependents edits and removes individual direct and indirect links", async ({
  page,
  backend,
}) => {
  const headers = {
    Authorization:
      "Bearer " +
      readFileSync(
        join(backend.root, "config/stackpilot/api-token"),
        "utf8",
      ).trim(),
  };
  async function add(path: string, data: object) {
    const response = await page.request.post("/api/v1/" + path, {
      headers,
      data,
    });
    expect(response.ok()).toBeTruthy();
    return response.json();
  }
  const workspace = await add("workspaces", { name: "Incoming links" });
  const base = "workspaces/" + workspace.id;
  function service(name: string, ports: number[] = []): Promise<Service> {
    return add(base + "/services", {
      name,
      working_directory: backend.root,
      executable: "sleep",
      arguments: ["60"],
      endpoints: ports.map((port) => ({
        name: "RPC " + port,
        protocol: "grpc",
        host: "127.0.0.1",
        port,
      })),
    });
  }
  const policy = await service("Policy", [50045, 50003]);
  const api = await service("API");
  const job = await service("Job");
  for (const ep of policy.endpoints)
    await add("services/" + api.id + "/dependencies", {
      target_service_id: policy.id,
      target_endpoint_id: ep.id,
      auto_start: true,
    });
  await add("services/" + job.id + "/dependencies", {
    target_service_id: api.id,
  });
  const drawer = page.getByRole("dialog");
  const button = (name: RegExp) => drawer.getByRole("button", { name });
  async function open() {
    await page.goto("/" + base);
    await page.getByRole("button", { name: "Policy", exact: true }).click();
    await button(/^Dependencies$/).click();
    await drawer.getByText(/^Dependents ·/).click();
  }
  await open();
  await button(/^Edit API → Policy · RPC 50045/).click();
  await drawer.getByLabel("Startup condition").selectOption("ready");
  await button(/^Save changes$/).click();
  await expect(drawer.getByRole("alert")).toContainText("readiness check");
  await drawer.getByLabel("Relationship").selectOption("informational");
  await button(/^Save changes$/).click();
  await expect(drawer.getByText(/informational · local/)).toBeVisible();
  await button(/^Remove Job → API/).click();
  await button(/^Cancel$/).click();
  await button(/^Remove Job → API/).click();
  await button(/^Confirm removal$/).click();
  await expect(drawer.getByText("Dependents · 2")).toBeVisible();
  await button(/^Remove API → Policy · RPC 50003/).click();
  await button(/^Confirm removal$/).click();
  await expect(drawer.getByText("Dependents · 1")).toBeVisible();
  await open();
  await expect(drawer.getByText("Dependents · 1")).toBeVisible();
  await button(/^Edit API → Policy · RPC 50045/).click();
  await expect(drawer.getByLabel("Relationship")).toHaveValue("informational");
  await expect(drawer.getByLabel("Target endpoint")).toHaveValue(
    policy.endpoints[0].id!,
  );
});
