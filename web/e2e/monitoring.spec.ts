import { test, expect, type Page } from "./fixture";
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { createSocket } from "node:dgram";
import { once } from "node:events";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import type { Service } from "../src/features/services/model";
import type { ServiceMetrics } from "../src/features/monitoring/api";
import type { PortReport } from "../src/features/ports/api";
import type { GitReport } from "../src/features/git/api";

async function capture(page: Page, name: string) {
  for (const [width, height] of [
    [1366, 768],
    [1920, 1080],
    [1440, 900],
  ]) {
    await page.setViewportSize({ width, height });
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    if (process.env.STACKPILOT_SCREENSHOTS)
      for (const theme of ["dark", "light"]) {
        await page.evaluate(
          (t) => (document.documentElement.dataset.theme = t),
          theme,
        );
        await page.screenshot({
          path: join(
            process.env.STACKPILOT_SCREENSHOTS,
            ["monitoring", name, width, theme].join("-") + ".png",
          ),
          animations: "disabled",
        });
      }
  }
}
async function occupy(port = 0) {
  const server = createServer((_, res) => res.end("unrelated"));
  await new Promise<void>((done) => server.listen(port, "127.0.0.1", done));
  return {
    port: (server.address() as AddressInfo).port,
    close: () => new Promise((done) => server.close(done)),
  };
}
// Real processes with a small and bounded load.
const app = `const http=require("node:http"),fs=require("node:fs"),{spawn}=require("node:child_process")
const kind=process.argv[2]
if(kind==="worker"){spawn(process.execPath,[__filename,"child"],{stdio:"inherit"})
setInterval(()=>{fs.writeFileSync("worker.tmp",Buffer.alloc(1<<20,1));fs.fsyncSync(fs.openSync("worker.tmp","r+"))},400)}
if(kind==="child")http.createServer().listen(0,"127.0.0.1")
if(kind==="child")setInterval(()=>{const end=Date.now()+60;while(Date.now()<end);},200)
if(kind==="api")http.createServer((q,r)=>r.end("ok")).listen(Number(process.env.PORT),"127.0.0.1")
if(kind==="api")console.log("ready")`;

test("resource, port and Git monitoring with real processes", async ({
  page,
  backend,
}) => {
  test.setTimeout(170000);
  const problems: string[] = [];
  page.on("pageerror", (e) => problems.push(e.message));
  const token = readFileSync(
    join(backend.root, "config/stackpilot/api-token"),
    "utf8",
  ).trim();
  async function api<T>(path: string, method = "GET", body?: object) {
    const r = await fetch("http://127.0.0.1:19473/api/v1/" + path, {
      method,
      headers: {
        Authorization: "Bearer " + token,
        ...(body ? { "Content-Type": "application/json" } : {}),
      },
      body: body && JSON.stringify(body),
    });
    const text = await r.text();
    expect(r.ok, method + " " + path + " " + text).toBe(true);
    return (text ? JSON.parse(text) : undefined) as T;
  }

  // Isolated temporary repositories. StackPilot itself never writes to them.
  const git = (dir: string, ...args: string[]) => {
    try {
      return execFileSync("git", args, {
        cwd: dir,
        stdio: ["ignore", "pipe", "pipe"],
        env: {
          PATH: process.env.PATH,
          HOME: backend.root,
          GIT_AUTHOR_NAME: "Example Developer",
          GIT_AUTHOR_EMAIL: "dev@example.test",
          GIT_COMMITTER_NAME: "Example Developer",
          GIT_COMMITTER_EMAIL: "dev@example.test",
        },
      }).toString();
    } catch (e) {
      if (args[0] === "merge") return "";
      throw e;
    }
  };
  function repository(name: string) {
    const dir = join(backend.root, name);
    mkdirSync(dir);
    writeFileSync(join(dir, "app.cjs"), app);
    writeFileSync(join(dir, "stock.txt"), "base\n");
    writeFileSync(join(dir, ".gitignore"), "worker.tmp\n");
    git(dir, "init", "-q", "-b", "main");
    git(dir, "add", "-A");
    git(dir, "commit", "-q", "-m", "Add " + name);
    return dir;
  }
  const shop = repository("shop"),
    inventoryDir = repository("inventory"),
    workerDir = repository("worker");

  const home = await api<{ id: string }>("workspaces", "POST", {
    name: "Example Shop",
  });
  await api("monitoring/settings", "PATCH", {
    native_interval_seconds: 1,
    ports_interval_seconds: 1,
    git_interval_seconds: 2,
  });
  const busy = await occupy();
  const spare = await occupy();
  await spare.close();
  const add = async (name: string, dir: string, kind: string, port = 0) => {
    const s = await api<Service>(
      "workspaces/" + home.id + "/services",
      "POST",
      {
        name,
        working_directory: dir,
        project_type: "node",
        executable: process.execPath,
        arguments: ["app.cjs", kind],
        endpoints: port
          ? [{ name: "HTTP", protocol: "http", host: "127.0.0.1", port }]
          : [],
      },
    );
    if (port)
      await api("services/" + s.id + "/environment", "PUT", {
        variables: [
          {
            key: "PORT",
            value: "${services." + s.key + ".port}",
            type: "interpolated",
            enabled: true,
          },
        ],
      });
    const [current] = (
      await api<Service[]>("workspaces/" + home.id + "/services")
    ).filter((x) => x.id === s.id);
    await api("services/" + s.id + "/trust", "POST", {
      updated_at: current.updated_at,
    });
    return s;
  };
  const storefront = await add("Storefront", shop, "api", spare.port);
  const order = await add("Order API", shop, "api", busy.port);
  await add("Inventory API", inventoryDir, "idle");
  const worker = await add("Background Worker", workerDir, "worker");

  await api("services/" + storefront.id + "/start", "POST");
  await api("services/" + worker.id + "/start", "POST");
  // The worker's child does the work, so its CPU proves the attribution.
  await expect
    .poll(
      async () =>
        (await api<ServiceMetrics>("services/" + worker.id + "/metrics"))
          .cpu_percent ?? 0,
      { timeout: 15000 },
    )
    .toBeGreaterThan(10);

  await page.goto("/workspaces/" + home.id);
  const table = page.locator(".service-table");
  const row = (name: string) =>
    table.getByRole("row").filter({
      has: page.getByRole("button", { name, exact: true }),
    });
  await expect(row("Background Worker")).toContainText("%");
  await expect(
    table.getByRole("columnheader", { name: "Port", exact: true }),
  ).toBeVisible();
  await expect(
    row("Background Worker").getByTitle(/^Detected ports:/),
  ).toHaveText(/^\d+$/, { timeout: 15000 });
  await expect(
    row("Order API").getByTitle("Endpoint ports: " + busy.port),
  ).toHaveText(String(busy.port));
  await expect(row("Storefront")).toContainText("main");
  await expect(row("Order API")).toContainText("N/A");
  await capture(page, "dashboard");

  // Resource page with real history.
  await page.getByRole("link", { name: "Monitoring" }).last().click();
  await expect(
    page.getByRole("heading", { name: "Example Shop Monitoring" }),
  ).toBeVisible();
  const resources = page.getByRole("region", { name: "Service resources" });
  await expect(resources.getByRole("link").first()).toHaveText(
    "Background Worker",
  );
  await page
    .getByRole("group", { name: "Compare" })
    .getByRole("button", { name: "Background Worker" })
    .click();
  const cpu = page.getByRole("region", { name: "CPU history" });
  await expect(cpu.locator(".recharts-line-curve")).toHaveCount(2, {
    timeout: 15000,
  });
  await page.waitForTimeout(6000); // collect a visible amount of history
  await cpu.locator(".chart-plot").hover();
  await expect(cpu.locator(".chart-tip")).toContainText("Background Worker");
  await capture(page, "resources");
  await page.getByRole("button", { name: "Pause" }).click();
  await page.getByRole("button", { name: "1h", exact: true }).click();
  await resources
    .getByRole("button", { name: "Expand Background Worker" })
    .click();
  await expect(resources).toContainText("Proportional memory");

  // Process tree of one service.
  await resources.getByRole("link", { name: "Background Worker" }).click();
  const drawer = page.getByRole("dialog", { name: "Service Details" });
  await expect(drawer.getByText("CPU average / peak")).toBeVisible();
  await capture(page, "service");
  await drawer.getByRole("button", { name: "Processes" }).click();
  const tree = drawer.getByRole("table", { name: "Process tree" });
  await expect(tree.getByRole("row")).toHaveCount(3);
  await expect(tree).not.toContainText("app.cjs");
  await drawer.getByRole("button", { name: "Close" }).click();

  const datagrams = createSocket("udp4");
  datagrams.bind(0, "127.0.0.1");
  await once(datagrams, "listening");
  const all = await api<PortReport>("ports/refresh", "POST");
  expect(
    all.listeners?.find(
      (l) => l.transport === "udp" && l.port === datagrams.address().port,
    ),
  ).toMatchObject({ state: "bound" });
  datagrams.close();

  // A controlled conflict. Only the StackPilot configuration changes.
  await page.goto("/workspaces/" + home.id + "/ports");
  const conflict = page.getByRole("group", { name: "Port " + busy.port });
  await expect(conflict).toContainText("PID " + process.pid);
  await expect(page.getByRole("table", { name: "Ports" })).toContainText(
    String(spare.port),
  );
  await capture(page, "ports");
  await page.goto("/workspaces/" + home.id);
  await page.getByRole("button", { name: "Startup options" }).click();
  await page.getByRole("menuitem", { name: "Preview Startup Plan" }).click();
  const plan = page.getByRole("dialog");
  await expect(
    plan.getByText("Port conflict", { exact: false }).first(),
  ).toBeVisible();
  await capture(page, "plan");
  await plan.getByRole("button", { name: "Suggest Available Port" }).click();
  const suggestion = page.getByRole("dialog", {
    name: "Available port for Order API",
  });
  await expect(suggestion).toContainText("Follows the new port: PORT");
  await suggestion.getByRole("button", { name: /^Use Port \d+/ }).click();
  await expect(suggestion).toBeHidden();
  const report = await api<PortReport>("workspaces/" + home.id + "/ports");
  expect(report.conflicts).toHaveLength(0);
  expect(await (await fetch("http://127.0.0.1:" + busy.port)).text()).toBe(
    "unrelated",
  );
  const moved = report.endpoints!.find((e) => e.service_id === order.id)!.port;
  await api("services/" + order.id + "/start", "POST");
  await expect
    .poll(async () => {
      const r = await api<PortReport>("services/" + order.id + "/ports");
      return r.endpoints![0].status;
    })
    .toBe("listening");
  expect(await (await fetch("http://127.0.0.1:" + moved)).text()).toBe("ok");

  // Git: working tree changes arrive without a manual refresh.
  await page.goto("/git");
  const repositories = page.getByRole("table", { name: "Repositories" });
  await expect(repositories.getByRole("row")).toHaveCount(4);
  const line = (name: string) =>
    repositories.getByRole("row").filter({
      has: page.getByRole("button", { name, exact: true }),
    });
  await expect(line("shop")).toContainText("Order API, Storefront");
  writeFileSync(join(shop, "stock.txt"), "changed <b>line</b>\n");
  writeFileSync(join(shop, ".env"), "TOKEN=very-private-value\n");
  await expect(line("shop")).toContainText("Modified", { timeout: 15000 });
  writeFileSync(join(shop, "staged.txt"), "staged\n");
  git(shop, "add", "staged.txt");
  await expect(line("shop").getByRole("cell").nth(4)).toHaveText("1", {
    timeout: 15000,
  });
  git(inventoryDir, "checkout", "-q", "-b", "feature/stock");
  writeFileSync(join(inventoryDir, "stock.txt"), "theirs\n");
  git(inventoryDir, "commit", "-qam", "Change stock");
  git(inventoryDir, "checkout", "-q", "main");
  writeFileSync(join(inventoryDir, "stock.txt"), "ours\n");
  git(inventoryDir, "commit", "-qam", "Keep stock");
  git(inventoryDir, "merge", "feature/stock");
  await page.getByRole("button", { name: "Refresh All" }).click();
  await expect(line("inventory")).toContainText("merge in progress");
  await capture(page, "git");

  const index = statSync(join(shop, ".git/index")).mtimeMs;
  await repositories.getByRole("button", { name: "shop", exact: true }).click();
  const details = page.getByRole("dialog", { name: "Repository" });
  await details.getByRole("button", { name: /^Changes/ }).click();
  await details.getByRole("button", { name: /stock.txt/ }).click();
  const diff = page.getByRole("dialog", { name: "stock.txt" });
  await expect(diff.getByText("changed <b>line</b>")).toBeVisible();
  await capture(page, "diff");
  await diff.getByRole("button", { name: "Close" }).click();
  await details.getByRole("button", { name: /\.env/ }).click();
  const secret = page.getByRole("dialog", { name: ".env" });
  await expect(secret).toContainText("can contain secrets");
  await expect(page.locator("body")).not.toContainText("very-private-value");
  await secret.getByRole("button", { name: "Close" }).click();
  await details.getByRole("button", { name: "Commits" }).click();
  await details.getByRole("button", { name: /Add shop/ }).click();
  await expect(details.getByRole("button", { name: /app.cjs/ })).toBeVisible();
  await capture(page, "repository");
  await details.getByRole("button", { name: "Close" }).click();
  expect(statSync(join(shop, ".git/index")).mtimeMs).toBe(index);
  const state = await api<GitReport>("git/repositories");
  expect(state.summary).toMatchObject({ repositories: 3, conflicted: 1 });

  // A browser reload keeps the history, because the backend owns it.
  await page.goto("/monitoring");
  await expect(
    page
      .getByRole("region", { name: "CPU history" })
      .locator("tbody td")
      .first(),
  ).toContainText("%");
  await page.reload();
  await expect(
    page.getByRole("region", { name: "Service resources" }),
  ).toContainText("Background Worker");
  await capture(page, "global");
  await page.goto("/settings");
  await expect(
    page.getByRole("form", { name: "Monitoring settings" }),
  ).toBeVisible();
  await page.getByText("Warnings never stop").scrollIntoViewIfNeeded();
  await capture(page, "settings");

  await api("workspaces/" + home.id + "/stop", "POST");
  await expect
    .poll(
      async () =>
        (await api<ServiceMetrics>("services/" + worker.id + "/metrics"))
          .measurement,
    )
    .toBe("stopped");
  await busy.close();
  expect(problems).toEqual([]);
});
