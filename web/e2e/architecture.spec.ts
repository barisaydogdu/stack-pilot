import { test, expect } from "./fixture";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Service } from "../src/features/services/model";

test("architecture graph, details, saved links and exports", async ({
  page,
  backend,
}) => {
  const root = backend.root;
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
  const shots = process.env.STACKPILOT_SCREENSHOTS;
  async function shot(name: string) {
    if (!shots) return;
    for (const theme of ["dark", "light"]) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
      }, theme);
      await page.screenshot({
        path: join(shots, "architecture-" + name + "-" + theme + ".png"),
        animations: "disabled",
      });
    }
  }
  const ws = await api("workspaces", { name: "Shop" });
  async function add(
    name: string,
    category: string,
    project_type: string,
    protocol: string,
    port: number,
    files: string[] = [],
  ): Promise<Service> {
    return api("workspaces/" + ws.id + "/services", {
      name,
      category,
      project_type,
      execution_mode: "local",
      working_directory: root,
      executable: "sleep",
      arguments: ["60"],
      environment_files: files,
      endpoints: [
        { name: "Main", protocol, host: "127.0.0.1", port, path: "" },
      ],
    });
  }
  writeFileSync(
    join(root, "orders.env"),
    "DATABASE_URL=postgres://app:sesame@localhost:25432/shop\nREDIS_HOST=localhost\nREDIS_PORT=26379\n",
  );
  const db = await add("PostgreSQL", "database", "custom", "postgresql", 25432);
  await add("Redis", "cache", "custom", "redis", 26379);
  const orders = await add("Order API", "backend", "go", "http", 28080, [
    "orders.env",
  ]);
  const users = await add("User API", "backend", "go", "http", 28081);
  const gateway = await add("Gateway", "gateway", "go", "http", 28000);
  const web = await add("Storefront", "frontend", "react", "http", 23000);
  const link = (from: Service, to: Service, type = "required") =>
    api("services/" + from.id + "/dependencies", {
      target_service_id: to.id,
      target_endpoint_id: to.endpoints[0].id,
      relationship_type: type,
      startup_condition: "running",
      auto_start: type !== "informational",
    });
  await link(web, gateway);
  await link(gateway, orders);
  await link(gateway, users, "optional");
  await link(users, db);

  await page.goto("/workspaces/" + ws.id);
  await page.getByRole("link", { name: "Architecture" }).click();
  await expect(
    page.getByRole("heading", { name: "Shop Architecture" }),
  ).toBeVisible();
  const boxes = page.locator(".react-flow__node");
  await expect(boxes).toHaveCount(6);
  await expect(page.locator(".react-flow__edge")).toHaveCount(6);
  await expect(page.locator(".react-flow__edge.inferred")).toHaveCount(2);
  const left = async (name: string) =>
    (await boxes.filter({ hasText: name }).boundingBox())!.x;
  expect(await left("Storefront")).toBeLessThan(await left("Gateway"));
  expect(await left("Gateway")).toBeLessThan(await left("Order API"));
  expect(await left("Order API")).toBeLessThan(await left("PostgreSQL"));
  await shot("overview");

  // The selection follows the keyboard as well as the mouse.
  await boxes.filter({ hasText: "Order API" }).focus();
  await page.keyboard.press("Enter");
  const panel = page.getByRole("region", {
    name: "Architecture details",
  });
  await expect(panel).toContainText("Affected if it stops");
  await expect(panel).toContainText("Gateway, Storefront");
  await expect(page.locator(".arch-node.faded")).toHaveCount(1);
  await shot("service");

  await page.getByRole("button", { name: "Close details" }).click();
  await expect(page.locator(".arch-node.faded")).toHaveCount(0);
  await page
    .locator('.react-flow__edge[aria-label="Order API uses PostgreSQL"]')
    .focus();
  await page.keyboard.press("Enter");
  await expect(panel).toContainText("Matching address in DATABASE_URL");
  await expect(page.locator("body")).not.toContainText("sesame");
  await panel
    .getByRole("button", { name: "Save as informational link" })
    .click();
  await expect(page.locator(".react-flow__edge.inferred")).toHaveCount(1);
  await expect(panel).toContainText("Informational link");
  const saved = await api(
    "services/" + orders.id + "/dependencies",
    undefined,
    "GET",
  );
  expect(saved).toHaveLength(1);
  expect(saved[0]).toMatchObject({
    target_service_id: db.id,
    target_endpoint_id: db.endpoints[0].id,
    relationship_type: "informational",
  });

  // Dragging lasts until the layout is reset.
  const box = boxes.filter({ hasText: "Redis" });
  const start = (await box.boundingBox())!;
  await page.mouse.move(start.x + 40, start.y + 20);
  await page.mouse.down();
  await page.mouse.move(start.x + 40, start.y + 90, { steps: 5 });
  await page.mouse.up();
  expect((await box.boundingBox())!.y).toBeGreaterThan(start.y + 30);
  await page.getByRole("button", { name: "Reset layout" }).click();
  await expect
    .poll(async () => Math.abs((await box.boundingBox())!.y - start.y))
    .toBeLessThan(2);

  for (const [item, ending, content] of [
    ["Download SVG", ".svg", "<svg"],
    ["Download Mermaid", ".mmd", "flowchart LR"],
  ]) {
    await page.getByRole("button", { name: "Export" }).click();
    const waiting = page.waitForEvent("download");
    await page.getByRole("menuitem", { name: item }).click();
    const file = await waiting;
    expect(file.suggestedFilename()).toBe("Shop-architecture" + ending);
    const text = readFileSync(await file.path(), "utf8");
    expect(text).toContain(content);
    expect(text).toContain("Order API");
    expect(text).not.toContain("sesame");
  }

  await page.getByLabel("Found in settings").uncheck();
  await expect(page.locator(".react-flow__edge")).toHaveCount(5);
  await page.setViewportSize({ width: 800, height: 900 });
  await expect(panel).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBeTruthy();
});
