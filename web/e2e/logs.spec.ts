import { test, expect } from "./fixture";
import { writeFileSync, readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { join } from "node:path";

test("live logs, correlation, split, recovery and retained export across tabs", async ({
  page,
  context,
  backend,
}) => {
  test.setTimeout(125000);
  const root = backend.root;
  writeFileSync(
    join(root, "fixture.go"),
    `package main
import("time";"os";"fmt")
func main(){
 name:=os.Args[1]
 if name=="Burst"{
 for i:=0;i<10000;i++{fmt.Println("INFO load",i)}
 time.Sleep(2*time.Second)
 fmt.Println("INFO burst complete")
 }else{
 for i:=0;;i++{
 fmt.Printf(\`{"msg":"%s checkout %d","level":"ERROR","request_id":"shared-123","extra":{"token":"never-visible","count":%d}}\`+"\\n",name,i,i)
 fmt.Fprintln(os.Stderr,"DEBUG",name,"diagnostic")
 fmt.Println("INFO",name,"heartbeat")
 time.Sleep(350*time.Millisecond)
 }
 }
 time.Sleep(time.Minute)
}`,
  );
  execFileSync("go", ["build", "-o", "fixture", "fixture.go"], { cwd: root });
  const token = readFileSync(
    join(root, "config/stackpilot/api-token"),
    "utf8",
  ).trim();
  async function api(path: string, body?: object) {
    const response = await page.request.post("/api/v1/" + path, {
      headers: { Authorization: "Bearer " + token },
      data: body,
    });
    expect(response.ok(), await response.text()).toBeTruthy();
    return response.status() === 204 ? null : response.json();
  }
  const ws = await api("workspaces", { name: "Local apps" });
  const base = "workspaces/" + ws.id;
  const create = async (name: string) => {
    const item = await api(base + "/services", {
      name,
      executable: "./fixture",
      arguments: [name],
      working_directory: root,
    });
    await api("services/" + item.id + "/trust", {
      updated_at: item.updated_at,
    });
    return item.id;
  };
  const a = await create("Alpha"),
    b = await create("Beta");
  await create("Burst");
  const url = "/" + base;
  let sockets = 0;
  page.on("websocket", (socket) => {
    if (socket.url().endsWith("/api/v1/events")) sockets++;
  });
  await page.setViewportSize({ width: 1366, height: 768 });
  await page.goto(url);
  const view = page.locator(".log-view").first(),
    rows = view.locator(".log-scroll");
  const btn = (name: string) =>
    page.getByRole("button", { name, exact: true }).first();
  await expect(view.locator(".live")).toHaveText("Connected");
  await btn("Start Alpha").click();
  await expect(btn("Stop Alpha")).toBeEnabled();
  await btn("Start Beta").click();
  await expect(page.getByText("2 Running")).toBeVisible();
  await expect(rows).toContainText("Alpha checkout");
  await expect(rows).toContainText("Beta checkout");
  await expect(rows).toContainText("stderr");
  const shots = process.env.STACKPILOT_SCREENSHOTS;
  for (const [width, height] of [
    [1366, 768],
    [1440, 900],
    [1920, 1080],
  ]) {
    await page.setViewportSize({ width, height });
    await expect(btn("Stop Alpha")).toBeInViewport();
    if (shots)
      await page.screenshot({ path: join(shots, "logs-" + width + ".png") });
  }
  const grip = page.getByRole("separator", { name: "Resize log panel" });
  const box = (await grip.boundingBox())!;
  await page.mouse.move(box.x + 15, box.y + 2);
  await page.mouse.down();
  await page.mouse.move(box.x + 15, box.y - 90);
  await page.mouse.up();
  await expect
    .poll(async () => (await grip.boundingBox())!.y)
    .toBeLessThan(box.y - 50);
  await page.getByTitle("Maximize panel").click();
  await expect(page.locator(".maximized")).toBeVisible();
  await page.getByTitle("Restore panel").click();
  await view.getByLabel("Select log services").click();
  for (const name of ["Alpha", "Beta"])
    await page.getByRole("menuitem", { name }).click();
  await page.keyboard.press("Escape");
  await expect(view.getByLabel("Select log services")).toContainText(
    "2 services",
  );
  await view.getByLabel("Log stream").selectOption("stderr");
  await expect(rows).toContainText("diagnostic");
  await expect(rows).not.toContainText("stdout");
  await page.getByTitle("Collapse panel").click();
  await page.getByTitle("Expand panel").click();
  await page.getByTitle("Close log panel").click();
  await btn("Service actions for Alpha").click();
  await page.getByRole("menuitem", { name: "View Logs" }).click();
  await expect(rows).toContainText("Alpha checkout");
  await expect(rows).not.toContainText("Beta checkout");
  await page.getByTitle("Pin Alpha").click();
  await view.getByLabel("Log level").selectOption("error");
  await view.getByLabel("Search retained logs").fill("CHECKOUT");
  await expect(rows.locator("mark").first()).toHaveText("checkout");
  await expect(rows).not.toContainText("diagnostic");
  await view.getByTitle("Regex search").click();
  await view.getByLabel("Search retained logs").fill("(");
  await expect(view.getByRole("alert")).toContainText(
    "Invalid Go regular expression",
  );
  await view.getByLabel("Search retained logs").fill("checkout [0-9]+");
  await expect(rows.locator("mark").last()).toHaveText(/checkout [0-9]+/);
  await view.getByTitle("Previous match").click();
  await expect(rows.locator(".focused")).toHaveCount(1);
  await view.getByLabel("Inspect log").last().click();
  await expect(page.getByRole("dialog")).toContainText("[redacted]");
  await expect(page.getByRole("dialog")).not.toContainText("never-visible");
  await page.keyboard.press("Escape");
  await rows.getByTitle("Filter by Request ID").last().click();
  await expect(rows).toContainText("Beta checkout");
  await expect(rows).toContainText("Alpha checkout");
  await page.locator(".log-chips button").click();
  await view.getByTitle("Pause", { exact: true }).click();
  const before = await rows.textContent();
  await expect(view.locator(".log-foot")).toContainText(/Paused · [1-9]/);
  expect(await rows.textContent()).toBe(before);
  await view.getByTitle("Resume").click();
  await expect.poll(() => rows.textContent()).not.toBe(before);
  await page.locator(".log-tabs").getByText("Alpha", { exact: true }).click();
  await page.getByTitle("Split vertically").click();
  const second = page.locator(".log-view").nth(1);
  await expect(second.locator(".log-scroll")).toContainText("Beta checkout");
  await expect(rows).not.toContainText("Beta checkout");
  await second.getByLabel("Search retained logs").fill("diagnostic");
  await expect(second.locator("mark").first()).toBeVisible();
  if (shots) await page.screenshot({ path: join(shots, "split.png") });
  await page.getByTitle("Close split").click();
  const tab = await context.newPage();
  await tab.goto(url);
  await tab.getByRole("button", { name: "Stop Alpha", exact: true }).click();
  await expect(btn("Start Alpha")).toBeEnabled();
  await tab.getByRole("button", { name: "Start Alpha", exact: true }).click();
  await expect(btn("Stop Alpha")).toBeEnabled();
  await expect
    .poll(async () =>
      (
        await page.request.get("/api/v1/services/" + a + "/logs", {
          headers: { Authorization: "Bearer " + token },
        })
      )
        .json()
        .then((p) => p.executions.length),
    )
    .toBe(2);
  await tab.close();
  await view.getByTitle("More filters").click();
  await expect(page.getByRole("dialog").locator("option")).toHaveCount(3);
  await page
    .getByRole("dialog")
    .locator("select[name=execution_id]")
    .selectOption({ index: 2 });
  await btn("Apply filters").click();
  await expect(rows).toContainText("Process stopped");

  await page.locator(".tabs").getByText("Logs").click();
  await expect(rows).toContainText("Alpha checkout");
  await page.getByRole("link", { name: "Global Logs" }).click();
  await expect(rows).toContainText("Local apps");
  await view.getByTitle("Wrap lines").click();
  await page.getByLabel("Workspace scope").selectOption(ws.id);
  await expect(rows).toContainText("Beta checkout");
  await expect.poll(() => sockets).toBe(1);
  await page.goto(url);
  await page.reload();
  await expect(rows).toContainText("Alpha checkout");
  await expect(view.locator(".live")).toBeVisible();
  const connections = sockets;
  await context.setOffline(true);
  await expect(view.locator(".live")).toHaveCount(0, { timeout: 5000 });
  await context.setOffline(false);
  await expect
    .poll(() => sockets, { timeout: 20000 })
    .toBeGreaterThan(connections);
  await expect(view.locator(".live")).toHaveText("Connected");
  await expect(page.getByText("2 Running")).toBeVisible();
  await btn("Start Burst").click();
  await expect(view.locator(".log-foot")).toContainText(/History gap|dropped/, {
    timeout: 10000,
  });
  await expect(rows).toContainText("burst complete", { timeout: 7000 });
  expect(await rows.locator(".log-line").count()).toBeLessThan(100);
  await rows.evaluate((el) => {
    el.scrollTop = 0;
  });
  await view.getByText("Jump to Latest").click();
  await view.getByLabel("Log level").selectOption("error");
  await expect(rows).toContainText("Alpha checkout");
  await view.getByTitle("Export Logs").click();
  const downloaded = page.waitForEvent("download");
  await page.getByRole("menuitem", { name: "JSON Lines" }).click();
  const output = readFileSync(await (await downloaded).path(), "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line));
  expect(new Set(output.map((e) => e.service_id))).toEqual(new Set([a, b]));
  expect(
    output.every(
      (e) =>
        e.data.level === "error" &&
        !JSON.stringify(e).includes("never-visible"),
    ),
  ).toBe(true);
  await view.getByTitle("Clear View").click();
  await btn("Stop All").click();
  await expect(page.getByText("3 Stopped", { exact: true })).toBeVisible();
  await backend.restart();
  await expect(view.locator(".live")).toHaveText("Connected", {
    timeout: 25000,
  });
  await expect(view.locator(".log-foot")).toContainText("History gap");
});

test("fallback polling observes a real exit when WebSocket is unavailable", async ({
  page,
  backend,
}) => {
  const root = backend.root;
  const token = readFileSync(
    join(root, "config/stackpilot/api-token"),
    "utf8",
  ).trim();
  const post = async (path: string, data: object) => {
    const response = await page.request.post("/api/v1/" + path, {
      headers: { Authorization: "Bearer " + token },
      data,
    });
    expect(response.ok(), await response.text()).toBeTruthy();
    return response.status() === 204 ? null : response.json();
  };
  const ws = await post("workspaces", { name: "Offline" });
  const base = "workspaces/" + ws.id;
  const service = await post(base + "/services", {
    name: "Short",
    executable: "sleep",
    arguments: ["1"],
    working_directory: root,
  });
  await post("services/" + service.id + "/trust", {
    updated_at: service.updated_at,
  });
  await page.routeWebSocket("**/api/v1/events", (socket) => socket.close());
  await page.goto("/" + base);
  await page.getByRole("button", { name: "Start Short", exact: true }).click();
  await expect(page.locator("tbody")).toContainText("Running");
  await expect(page.locator("tbody")).toContainText("Exited", {
    timeout: 9000,
  });
  await expect(page.locator(".log-view")).toContainText(
    "Process exited with code 0",
    { timeout: 9000 },
  );
});
