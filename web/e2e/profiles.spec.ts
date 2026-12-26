import { test, expect, type Page } from "./fixture";
import { existsSync, readFileSync, unlinkSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import type { Service } from "../src/features/services/model";
import type { Runtime } from "../src/features/services/runtime";

const hidden = "tiger-lily-e2e";
const sizes = [
  { width: 1366, height: 768 },
  { width: 1440, height: 900 },
  { width: 1920, height: 1080 },
];
async function capture(page: Page, name: string) {
  for (const size of sizes) {
    await page.setViewportSize(size);
    // The document itself must never scroll sideways.
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
    if (process.env.STACKPILOT_SCREENSHOTS)
      await page.screenshot({
        path: join(
          process.env.STACKPILOT_SCREENSHOTS,
          name + "-" + size.width + ".png",
        ),
        animations: "disabled",
      });
  }
  await page.setViewportSize(sizes[1]);
}

test("environment, profiles, selective restart and portable configuration", async ({
  page,
  backend,
}) => {
  test.setTimeout(120000);
  const root = backend.root;
  // Each service records the environment that its real process received.
  writeFileSync(
    join(root, "app.cjs"),
    `const fs=require("node:fs");const name=process.argv[2]
fs.writeFileSync(name+".tmp",JSON.stringify(process.env));fs.renameSync(name+".tmp",name+".json")
setInterval(()=>{},1000)`,
  );
  writeFileSync(join(root, ".env.shared"), "FROM_FILE=loaded\n");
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
  async function received(name: string): Promise<Record<string, string>> {
    const file = join(root, name + ".json");
    await expect.poll(() => existsSync(file), { timeout: 15000 }).toBe(true);
    const data = JSON.parse(readFileSync(file, "utf8"));
    unlinkSync(file);
    return data;
  }
  const infrastructure = createServer((_, res) => res.end("ok"));
  await new Promise<void>((done) =>
    infrastructure.listen(0, "127.0.0.1", done),
  );
  const { port } = infrastructure.address() as AddressInfo;
  const ws = await api("workspaces", { name: "Shop", root_directory: root });
  const base = "workspaces/" + ws.id;
  async function node(name: string, slug: string): Promise<Service> {
    const outside = !slug;
    const n = await api(base + "/services", {
      name,
      category: outside
        ? "infrastructure"
        : slug === "web"
          ? "frontend"
          : "backend",
      execution_mode: outside ? "external" : "local",
      working_directory: outside ? "" : root,
      executable: outside ? "" : "node",
      arguments: outside ? [] : ["app.cjs", slug],
      environment_files: slug === "orders" ? [".env.shared"] : [],
      endpoints: outside
        ? [{ name: "HTTP", host: "127.0.0.1", protocol: "http", port }]
        : [],
    });
    if (outside)
      await api("services/" + n.id + "/health-checks", {
        type: "http",
        endpoint_id: n.endpoints[0].id,
        startup_interval_ms: 100,
      });
    else await api("services/" + n.id + "/trust", { updated_at: n.updated_at });
    return n;
  }
  const web = await node("Storefront", "web");
  const orders = await node("Order API", "orders");
  const stock = await node("Inventory API", "stock");
  const worker = await node("Notification Worker", "worker");
  const infra = await node("Shared Infrastructure", "");
  const edge = (a: Service, b: Service) =>
    api("services/" + a.id + "/dependencies", {
      target_service_id: b.id,
      startup_condition: b === infra ? "ready" : "running",
      target_endpoint_id: b === infra ? infra.endpoints[0].id : "",
      auto_start: b !== infra,
      startup_timeout_ms: 10000,
    });
  await edge(web, orders);
  await edge(orders, stock);
  await edge(orders, infra);
  async function processes() {
    const list: Runtime[] = await api(base + "/runtime", undefined, "GET");
    return Object.fromEntries(list.map((r) => [r.service_id, r]));
  }
  const idle = async () => {
    await expect
      .poll(
        async () =>
          (await api(base + "/operations", undefined, "GET")).every(
            (o: { completed_at_ms: number }) => o.completed_at_ms > 0,
          ),
        { timeout: 20000 },
      )
      .toBe(true);
  };

  // Workspace and service values, a secret and an environment file.
  await page.goto("/workspaces/" + ws.id);
  await page.getByRole("link", { name: "Environment", exact: true }).click();
  const button = (name: string | RegExp) =>
    page.getByRole("button", { name, exact: typeof name === "string" });
  async function add(key: string, value: string, scope = "Workspace") {
    await button("Add variable").first().click();
    const dialog = page.getByRole("dialog", { name: "Add variable" });
    await dialog.getByLabel("Key").fill(key);
    await dialog.getByLabel("Scope").selectOption({ label: scope });
    await dialog.getByRole("textbox", { name: "Value" }).fill(value);
    await dialog.getByRole("button", { name: "Save variable" }).click();
    await expect(dialog).toBeHidden();
  }
  await add("APP_ENV", "development");
  await add("LOG_LEVEL", "info");
  await add("LOG_LEVEL", "debug", "Order API");
  await add("SERVICE_LABEL", "orders-${APP_ENV}", "Order API");
  await button("Add variable").first().click();
  const dialog = page.getByRole("dialog", { name: "Add variable" });
  await dialog.getByLabel("Key").fill("DB_PASSWORD");
  await dialog.getByRole("button", { name: "Secret" }).click();
  await dialog.getByLabel("Secret value").fill(hidden);
  await dialog.getByRole("button", { name: "Save variable" }).click();
  await expect(dialog).toBeHidden();
  const table = page.getByRole("table", { name: "Environment variables" });
  await expect(table.getByText("Overridden in Order API")).toBeVisible();
  await expect(page.locator("body")).not.toContainText(hidden);
  await button("Inspect LOG_LEVEL in Workspace").click();
  await expect(
    page.getByRole("dialog", { name: "Sources of LOG_LEVEL" }),
  ).toContainText("debug");
  await page.keyboard.press("Escape");
  await capture(page, "environment");

  // Two profiles, created through the editor.
  await page.getByRole("link", { name: "Profiles", exact: true }).click();
  await button("New profile").click();
  let editor = page.getByRole("dialog", { name: "New profile" });
  await editor.getByLabel("Name", { exact: true }).fill("Full Stack");
  await editor.getByLabel("Participation of Storefront").selectOption("root");
  await editor
    .getByLabel("Participation of Notification Worker")
    .selectOption("root");
  await expect(editor.getByLabel("Startup preview")).toContainText(
    /Order API.*Inventory API|Inventory API.*Order API/,
  );
  await capture(page, "profile-editor");
  await editor.getByRole("button", { name: "Save profile" }).click();
  await expect(editor).toBeHidden();
  await button("New profile").click();
  editor = page.getByRole("dialog", { name: "New profile" });
  await editor.getByLabel("Name", { exact: true }).fill("Backend Development");
  await editor.getByLabel("Participation of Order API").selectOption("root");
  await editor.getByRole("button", { name: "Overrides of Order API" }).click();
  await editor
    .getByRole("group", { name: "Overrides for Order API" })
    .getByRole("button", { name: "Add variable" })
    .click();
  await dialog.getByLabel("Key").fill("LOG_LEVEL");
  await dialog.getByRole("textbox", { name: "Value" }).fill("warn");
  await dialog.getByRole("button", { name: "Save variable" }).click();
  await editor.getByRole("button", { name: "Save profile" }).click();
  await expect(editor).toBeHidden();
  await expect(page.getByRole("article", { name: "Full Stack" })).toContainText(
    "2 roots · 3 dependencies",
  );
  await capture(page, "profiles");
  expect(
    Object.values(await processes()).every((r) => r.pid === null),
  ).toBeTruthy();

  // Start the first profile and read what the processes received.
  await page
    .getByLabel("Selected profile")
    .selectOption({ label: "Full Stack" });
  await button("Start profile").first().click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Start Profile" })
    .click();
  await idle();
  const first = await received("orders");
  expect(first).toMatchObject({
    APP_ENV: "development",
    LOG_LEVEL: "debug",
    SERVICE_LABEL: "orders-development",
    DB_PASSWORD: hidden,
    FROM_FILE: "loaded",
  });
  expect(first.STACKPILOT_SECRET_STORE).toBeUndefined();
  expect((await received("web")).LOG_LEVEL).toBe("info");
  expect((await received("stock")).FROM_FILE).toBeUndefined();
  await received("worker");
  const before = await processes();

  // Selecting and previewing the second profile changes nothing.
  await page
    .getByLabel("Selected profile")
    .selectOption({ label: "Backend Development" });
  await expect(page.getByText("Applied: Full Stack")).toBeVisible();
  await button("Preview profile changes").click();
  const preview = page.getByRole("dialog", { name: /Apply Profile/ });
  await expect(preview.getByLabel("Will stop")).toContainText("Storefront");
  await expect(preview.getByLabel("Will restart")).toContainText("LOG_LEVEL");
  await expect(preview.getByLabel("Already running")).toContainText(
    "Inventory API",
  );
  await expect(preview.getByText("debug → warn")).toHaveCount(1);
  await capture(page, "transition");
  for (const s of [web, orders, stock, worker])
    expect((await processes())[s.id].pid).toBe(before[s.id].pid);
  await preview.getByRole("button", { name: "Apply Profile" }).click();
  await expect(preview).toBeHidden();
  await idle();
  expect((await received("orders")).LOG_LEVEL).toBe("warn");
  let now = await processes();
  expect(now[web.id].pid).toBeNull();
  expect(now[worker.id].pid).toBeNull();
  expect(now[stock.id].pid).toBe(before[stock.id].pid);
  await expect(page.getByLabel("Development profile")).toContainText("Applied");
  await capture(page, "overview");

  // A shared value only affects services that really receive it.
  await page.getByRole("link", { name: "Environment", exact: true }).click();
  await button("Edit value of LOG_LEVEL in Workspace").click();
  await page.getByLabel("Value of LOG_LEVEL").fill("notice");
  await page.keyboard.press("Enter");
  await expect(
    page.getByText(/Restart required: Inventory API \(LOG_LEVEL\)\./),
  ).toBeVisible();
  now = await processes();
  expect(now[stock.id].pid).toBe(before[stock.id].pid);
  expect(now[orders.id].restart_required).toBe(false);
  await api("services/" + stock.id + "/restart");
  expect((await received("stock")).LOG_LEVEL).toBe("notice");
  await expect(page.getByText(/Restart required/)).toBeHidden();

  // The drawer explains one service.
  await page.getByRole("link", { name: "Overview" }).click();
  await button("Service actions for Order API").click();
  await page.getByRole("menuitem", { name: "Environment" }).click();
  const drawer = page.getByRole("dialog", { name: "Service Details" });
  await expect(drawer.getByText(".env.shared")).toBeVisible();
  await expect(
    drawer.getByRole("button", { name: "Override APP_ENV" }),
  ).toBeVisible();
  await capture(page, "drawer");
  await page.keyboard.press("Escape");

  // Export without secret values, then import into another workspace.
  await button("Export").click();
  const document = page.getByLabel("stackpilot.yaml");
  const yaml = await document.inputValue();
  expect(yaml).not.toContain(hidden);
  expect(yaml).not.toContain(root);
  expect(yaml).toContain("${secret.DB_PASSWORD}");
  const pending = page.waitForEvent("download");
  await button("Download").click();
  const download = await pending;
  expect(download.suggestedFilename()).toBe("stackpilot.yaml");
  const file = join(root, "stackpilot.yaml");
  await download.saveAs(file);
  expect(readFileSync(file, "utf8")).toBe(yaml);
  await page.keyboard.press("Escape");
  await button("Import").click();
  const form = page.getByRole("dialog", { name: "Import workspace" });
  const picker = form.getByLabel("Open a file");
  await form.getByLabel("Document").fill(yaml);
  await picker.setInputFiles({
    name: "large.yaml",
    mimeType: "application/yaml",
    buffer: Buffer.alloc(256 * 1024 + 1),
  });
  await expect(form.getByRole("alert")).toContainText("256 KiB");
  await expect(form.getByRole("button", { name: "Review" })).toBeDisabled();
  await picker.setInputFiles(file);
  await expect(form.getByLabel("Document")).toHaveValue(yaml);
  await form.getByRole("textbox", { name: "Workspace root" }).fill(root);
  await form.getByLabel("Workspace name").fill("Shop Copy");
  await form.getByRole("button", { name: "Review" }).click();
  await expect(
    form.getByText(/commands need your review before their first start: 4/),
  ).toBeVisible();
  await expect(form.getByText(/5 services · 2 profiles/)).toBeVisible();
  await capture(page, "import");
  await form.getByRole("button", { name: "Import Workspace" }).click();
  await page.waitForURL(/\/environment$/);
  const id = page.url().split("/").at(-2)!;
  expect(id).not.toBe(ws.id);
  const copy = "workspaces/" + id;
  const services: Service[] = await api(copy + "/services", undefined, "GET");
  expect(services).toHaveLength(5);
  expect(services.some((s) => s.trusted)).toBe(false);
  const graph = await api(copy + "/graph", undefined, "GET");
  expect(graph.dependencies).toHaveLength(3);
  const list = await api(copy + "/profiles", undefined, "GET");
  expect(
    list.profiles.map((p: { name: string; root_count: number }) => [
      p.name,
      p.root_count,
    ]),
  ).toEqual([
    ["Backend Development", 1],
    ["Full Stack", 2],
  ]);
  expect(
    (await api(copy + "/runtime", undefined, "GET")).every(
      (r: Runtime) => r.pid === null,
    ),
  ).toBe(true);
  expect(existsSync(join(root, "web.json"))).toBe(false);

  // No secret in browser storage, addresses or the database.
  const stored = await page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]),
  );
  expect(stored).not.toContain(hidden);
  for (const file of ["stackpilot.db", "stackpilot.db-wal"]) {
    const path = join(root, "data/stackpilot", file);
    if (existsSync(path))
      expect(readFileSync(path).includes(hidden)).toBe(false);
  }
  infrastructure.close();
});
