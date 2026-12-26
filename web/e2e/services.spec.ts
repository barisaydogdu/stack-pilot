import { test, expect, type Page } from "./fixture";
import {
  mkdirSync,
  writeFileSync,
  readFileSync,
  existsSync,
  renameSync,
} from "node:fs";
import { join } from "node:path";

async function inspect(page: Page, stage: string) {
  for (const [width, height] of [
    [1366, 768],
    [1440, 900],
    [1920, 1080],
  ]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => document.fonts.ready);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
    // The service table scrolls sideways. Its row actions stay pinned.
    const clipped = await page
      .locator("button:visible:not(.service-table thead button)")
      .evaluateAll((elements) =>
        elements
          .filter(
            (e) =>
              e.getBoundingClientRect().right > innerWidth + 1 ||
              e.getBoundingClientRect().left < 0,
          )
          .map((e) => e.textContent),
      );
    expect(clipped).toEqual([]);
    if (process.env.STACKPILOT_SCREENSHOTS)
      await page.screenshot({
        path: join(
          process.env.STACKPILOT_SCREENSHOTS,
          stage + "-" + width + ".png",
        ),
        animations: "disabled",
      });
  }
}

test("configure four local projects and persist across restart", async ({
  page,
  backend,
}) => {
  test.setTimeout(120000);
  const root = join(backend.root, "example projects");
  const marker = join(backend.root, "executed");
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  const projects = ["webapp", "main-api", "payment-api", "communication-api"];
  for (const name of projects) {
    const dir = join(root, name);
    mkdirSync(dir, { recursive: true });
    if (name === "webapp") {
      writeFileSync(
        join(dir, "package.json"),
        JSON.stringify({
          name,
          scripts: { dev: "touch " + marker },
          dependencies: { vue: "3" },
        }),
      );
    } else {
      writeFileSync(join(dir, "go.mod"), "module example/" + name + "\n");
      writeFileSync(
        join(dir, "Makefile"),
        "CHECK := $(shell touch " +
          marker +
          ")\nrun:\n\ttouch " +
          marker +
          "\ndev:\n\ttouch " +
          marker +
          "\n",
      );
    }
  }
  const api = join(root, "main-api");
  mkdirSync(join(api, "cmd/api"), { recursive: true });
  writeFileSync(join(api, "cmd/api/main.go"), "package main");
  writeFileSync(join(api, ".env.dev"), "TOKEN=DO_NOT_RETURN");
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true }).first();
  const dialog = page.getByRole("dialog");
  const next = () => button("Next").click();
  const rows = page.locator(".service-table tbody tr");
  await page.goto("/");
  await button("New Workspace").click();
  await dialog.getByPlaceholder("My Workspace").fill("Example Platform");
  await dialog.getByLabel(/Root Directory/).fill(root);
  await dialog.getByRole("button", { name: "Create Workspace" }).click();
  await expect(page.getByText("No services configured")).toBeVisible();
  for (const [i, name] of projects.entries()) {
    await button("Add Service").click();
    await button("Browse").click();
    const browser = page.getByRole("dialog", { name: "Select Directory" });
    await browser.getByRole("button", { name, exact: true }).click();
    if (i === 0) await inspect(page, "directory");
    await button("Select Directory").click();
    await expect(
      page.getByText((i ? "Go" : "Vue") + " project detected"),
    ).toBeVisible();
    if (i === 1) await inspect(page, "discovery");
    await next();
    await expect(dialog.getByLabel("Service name")).toHaveValue(name);
    if (i === 1) {
      await dialog
        .getByLabel("Start command", { exact: true })
        .fill("make run dev");
      await expect(dialog.getByText('["run","dev"]')).toBeVisible();
      await inspect(page, "configuration");
    } else await button(i ? "make run" : "npm run dev").click();
    await next();
    if (i < 2) {
      await button("Add Endpoint").click();
      await dialog.getByLabel("Endpoint name").first().fill("REST API");
      await dialog
        .getByLabel("Port", { exact: true })
        .first()
        .fill(i ? "8080" : "5173");
    }
    if (i === 1) {
      await dialog.getByLabel("Browser URL").fill("http://localhost:8080/docs");
      await button("Add Endpoint").click();
      await dialog.getByLabel("Endpoint name").last().fill("Internal RPC");
      await dialog.getByLabel("Protocol").last().selectOption("grpc");
      await dialog.getByLabel("Port", { exact: true }).last().fill("50051");
      await dialog.getByLabel(".env.dev", { exact: true }).check();
      await expect(dialog.getByText("Exists")).toBeVisible();
      await inspect(page, "network");
    }
    await next();
    if (i === 1) await inspect(page, "review");
    await button("Save Service").click();
    await expect(rows).toHaveCount(i + 1);
  }
  const addresses = rows
    .filter({ hasText: "main-api" })
    .getByRole("cell")
    .filter({ hasText: "http://localhost:8080/docs" });
  await expect(addresses).toContainText("APIhttp://127.0.0.1:8080");
  await expect(addresses).toContainText("gRPC127.0.0.1:50051");
  await expect(addresses).toContainText("Browserhttp://localhost:8080/docs");
  await inspect(page, "dashboard");
  // Exercise the menu without opening a desktop application on the test host.
  await page.route("**/services/*/terminal", (route) =>
    route.fulfill({
      status: 503,
      json: { error: { message: "Terminal unavailable in this session" } },
    }),
  );
  await button("Service actions for main-api").click();
  const terminal = page.getByRole("menuitem", { name: "Open Terminal" });
  await expect(terminal).toHaveAttribute("title", api);
  const opening = page.waitForRequest((r) => r.url().endsWith("/terminal"));
  await terminal.click();
  const request = await opening;
  expect(request.method()).toBe("POST");
  expect(request.postData()).toBeNull();
  await expect(
    page.getByText("Terminal unavailable in this session"),
  ).toBeVisible();
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await button("Service URLs").click();
  const http = "MAIN_API_URL=http://127.0.0.1:8080";
  await expect(dialog.getByText(http, { exact: true })).toBeVisible();
  await expect(dialog.getByText("gRPC", { exact: true })).toBeVisible();
  await expect(dialog.getByText(/No address configured/)).toHaveCount(2);
  await button("Copy " + http).click();
  const clipboard = () => page.evaluate(() => navigator.clipboard.readText());
  await expect.poll(clipboard).toBe(http);
  await button("Copy all").click();
  await expect
    .poll(async () => (await clipboard()).split("\n").sort())
    .toEqual([
      "MAIN_API_ADDR=127.0.0.1:50051",
      http,
      "WEBAPP_URL=http://127.0.0.1:5173",
    ]);
  await button("Done").click();
  await button("main-api").click();
  await expect(dialog.getByText("make run dev")).toBeVisible();
  await inspect(page, "drawer");
  await button("Edit Service").click();
  await next();
  await expect(dialog.getByLabel("Start command", { exact: true })).toHaveValue(
    "make run dev",
  );
  await button("Advanced").click();
  await expect(dialog.getByLabel("Argument 2", { exact: true })).toHaveValue(
    "dev",
  );
  await dialog.getByLabel("Description").fill("Primary API");
  await next();
  await next();
  await button("Save Service").click();
  await expect(dialog).toHaveCount(0);
  await page.reload();
  await expect(rows).toHaveCount(4);
  await backend.restart();
  await page.reload();
  await expect(rows).toHaveCount(4);
  await button("main-api").click();
  await expect(dialog.getByText("Primary API")).toBeVisible();
  await expect(dialog.getByText("make run dev")).toBeVisible();
  await expect(dialog.getByText(/50051/)).toBeVisible();
  await expect(dialog.getByText(".env.dev")).toBeVisible();
  await expect(page.locator("body")).not.toContainText("DO_NOT_RETURN");
  await button("Duplicate Service").click();
  await expect(rows).toHaveCount(5);
  await button("main-api Copy").click();
  await expect(dialog.getByText(/also configured/).first()).toBeVisible();
  await button("Remove Service").click();
  await button("Remove Service").click();
  await expect(rows).toHaveCount(4);
  await page.getByLabel("Search services").fill("payment");
  await expect(rows).toHaveCount(1);
  await page.getByLabel("Search services").clear();
  await page.getByLabel("Filter by category").selectOption("frontend");
  await expect(rows).toHaveCount(1);
  await page.getByLabel("Filter by category").selectOption("");
  await button("Group by category").click();
  await button("Service grid").click();
  await expect(page.locator(".service-tile")).toHaveCount(4);
  await inspect(page, "service-grid");
  await page
    .getByRole("navigation", { name: "Primary" })
    .getByRole("link", { name: "Workspaces" })
    .click();
  await expect(page.getByText("4 services")).toBeVisible();
  await button("Actions for Example Platform").click();
  await page.getByRole("menuitem", { name: "Duplicate" }).click();
  await expect(page.getByText("4 services")).toHaveCount(2);
  expect(readFileSync(join(api, ".env.dev"), "utf8")).toBe(
    "TOKEN=DO_NOT_RETURN",
  );
  expect(readFileSync(join(api, "cmd/api/main.go"), "utf8")).toBe(
    "package main",
  );
  expect(existsSync(marker)).toBe(false);
  expect(errors).toEqual([]);
  renameSync(api, api + " moved");
  await page
    .getByRole("main")
    .getByRole("link", { name: "Example Platform", exact: true })
    .click();
  await expect(page.getByText("Directory Missing")).toBeVisible();
});

test("manual External service, validation, filtering and enablement", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true }).first();
  await button("New Workspace").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByPlaceholder("My Workspace").fill("External tools");
  await dialog.getByRole("button", { name: "Create Workspace" }).click();
  await button("Add Service").click();
  await page.getByText("External Service", { exact: true }).click();
  await button("Next").click();
  await dialog.getByLabel("Service name").fill("IDE worker");
  await dialog.getByLabel("Category").selectOption("worker");
  await dialog.getByLabel("Project type").selectOption("go");
  const command = dialog.getByLabel("Start command");
  const top = () => command.evaluate((el) => el.getBoundingClientRect().top);
  await command.focus();
  const initialTop = await top();
  await command.pressSequentially("make");
  await expect(dialog.getByText("make", { exact: true })).toBeVisible();
  expect(await top()).toBe(initialTop);

  // Hold a response so the pending layout is tested even on a fast machine.
  let release!: () => void;
  const pending = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    "**/commands/parse",
    async (route) => {
      await pending;
      await route.continue();
    },
    { times: 1 },
  );
  await command.fill("make run dev");
  await expect(button("Advanced")).toBeDisabled();
  await expect(button("Next")).toBeDisabled();
  expect(await top()).toBe(initialTop);
  release();
  await expect(dialog.getByText('["run","dev"]')).toBeVisible();
  expect(await top()).toBe(initialTop);
  const longArg = "a".repeat(200);
  await command.fill("make " + longArg);
  await expect(dialog.getByText(longArg)).toBeVisible();
  expect(await top()).toBe(initialTop);
  await command.fill("make run | tee log");
  await expect(dialog.getByRole("alert")).toContainText("Shell operators");
  expect(await top()).toBe(initialTop);
  await command.clear();
  expect(await top()).toBe(initialTop);
  await button("Next").click();
  const browserUrl = dialog.getByLabel("Browser URL");
  await browserUrl.press("Shift+Tab");
  await expect(browserUrl).not.toBeFocused();
  await expect(browserUrl).toHaveValue("");
  await browserUrl.press("Tab");
  await expect(browserUrl).toBeFocused();
  await expect(browserUrl).toHaveValue("http://localhost:");
  await page.keyboard.type("8080");
  await page.keyboard.press("Tab");
  await expect(browserUrl).not.toBeFocused();
  await expect(browserUrl).toHaveValue("http://localhost:8080");
  await button("Next").click();
  await expect(dialog.getByText("http://localhost:8080")).toBeVisible();
  await button("Save Service").click();
  await expect(page.locator("tbody")).toContainText("Managed externally");
  await expect(page.getByTitle("Browser URL: 8080")).toHaveText("8080");
  await expect(
    page.locator("tbody").getByText("Browser", { exact: true }),
  ).toBeVisible();
  await button("Service URLs").click();
  await expect(dialog.getByText("Browser", { exact: true })).toBeVisible();
  await expect(
    dialog.getByText("IDE_WORKER_URL=http://localhost:8080"),
  ).toBeVisible();
  await button("Done").click();
  await button("Service actions for IDE worker").click();
  await expect(
    page.getByRole("menuitem", { name: "Open Terminal" }),
  ).toHaveCount(0);
  await page.getByRole("menuitem", { name: "Disable" }).click();
  await expect(page.locator("tbody")).toContainText("Disabled");
  await button("Service actions for IDE worker").click();
  await page.getByRole("menuitem", { name: "Enable" }).click();
  await expect(page.locator("tbody")).toContainText("Configured");
  await page.getByLabel("Filter by mode").selectOption("local");
  await expect(page.getByText("No matching services")).toBeVisible();
  await button("Clear filters").click();
  await button("Columns").click();
  await page
    .getByRole("menuitemcheckbox", { name: "Command / Container" })
    .click();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("columnheader", { name: "Command / Container" }),
  ).toHaveCount(0);
  await button("IDE worker").focus();
  await page.keyboard.press("Enter");
  await expect(dialog.getByText("No endpoints")).toBeVisible();
  await button("Edit Service").click();
  await button("Next").click();
  await dialog.getByLabel("Service name").fill("Payment-api");
  await button("Next").click();
  await button("Next").click();
  await button("Save Service").click();
  await button("Service URLs").click();
  await expect(
    dialog.getByText("PAYMENT_API_URL=http://localhost:8080"),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
});

test("manage real make, Go and npm groups across reload, tab close and shutdown", async ({
  page,
  backend,
  context,
}) => {
  test.setTimeout(150000);
  const { createServer } = await import("node:net");
  async function freePort() {
    const socket = createServer();
    await new Promise<void>((resolve) =>
      socket.listen(0, "127.0.0.1", resolve),
    );
    const address = socket.address();
    if (!address || typeof address === "string") throw Error("No test port");
    await new Promise<void>((resolve) => socket.close(() => resolve()));
    return address.port;
  }
  const goPort = await freePort();
  let nodePort = await freePort();
  while (nodePort === goPort) nodePort = await freePort();
  const files: Record<string, string> = {
    "api/go.mod": "module example/api\n\ngo 1.26\n",
    "api/main.go": `package main
import ("net/http";"os";"fmt";"log")
func main(){
 http.HandleFunc("/",func(w http.ResponseWriter,r *http.Request){fmt.Fprint(w,os.Getpid())})
 log.Fatal(http.ListenAndServe("127.0.0.1:${goPort}",nil))
}`,
    "api/Makefile":
      '.PHONY: run dev\nrun:\n\t@test "$(MAKECMDGOALS)" = "run dev"\n\tgo run .\ndev:\n\t@:\n',
    "web/package.json": JSON.stringify({
      name: "web",
      scripts: { dev: "node serve.cjs" },
    }),
    "web/serve.cjs": `require("node:http").createServer((req,res)=>res.end(String(process.pid))).listen(${nodePort},"127.0.0.1")`,
  };
  for (const name of ["api", "web"]) mkdirSync(join(backend.root, name));
  for (const [path, body] of Object.entries(files))
    writeFileSync(join(backend.root, path), body);
  const response = async (port: number) => {
    try {
      return Number(
        await (
          await fetch("http://127.0.0.1:" + port, {
            signal: AbortSignal.timeout(1000),
          })
        ).text(),
      );
    } catch {
      return 0;
    }
  };
  const gone = (pid: number) => {
    expect(pid).toBeGreaterThan(1);
    expect(() => process.kill(pid, 0)).toThrow(/ESRCH/);
  };
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true }).first();
  const dialog = page.getByRole("dialog");
  await page.goto("/");
  await button("New Workspace").click();
  await dialog.getByPlaceholder("My Workspace").fill("Native");
  await dialog.getByLabel(/Root Directory/).fill(backend.root);
  await button("Create Workspace").click();
  await expect(page.getByText("No services configured")).toBeVisible();
  async function register(name: string, cmd: string) {
    await button("Add Service").click();
    await button("Browse").click();
    await page
      .getByRole("dialog", { name: "Select Directory" })
      .getByRole("button", { name, exact: true })
      .click();
    await button("Select Directory").click();
    await expect(dialog.getByText(/project detected/)).toBeVisible();
    await button("Next").click();
    await dialog.getByLabel("Service name").fill(name);
    await dialog.getByLabel("Start command", { exact: true }).fill(cmd);
    await button("Next").click();
    await button("Next").click();
    await button("Save Service").click();
    await expect(button("Start " + name)).toBeEnabled();
  }
  await register("api", "make run dev");
  await button("Start api").click();
  await expect(dialog).toContainText("make run dev");
  await button("Trust and Start").click();
  const row = page.locator("tbody tr").first();
  await expect(row).toContainText("Running");
  await expect
    .poll(() => response(goPort), { timeout: 70000 })
    .toBeGreaterThan(1);
  const child = await response(goPort);
  const leader = Number(await row.locator("td").nth(-2).innerText());
  expect(leader).toBeGreaterThan(1);
  await expect(row.locator("td").nth(-5)).toHaveText(/[1-9]\d*s/);
  await page.reload();
  await expect(row).toContainText(String(leader));
  await button("api").click();
  await expect(dialog).toContainText("Runtime");
  await expect(dialog).toContainText(String(leader));
  await button("Restart").click();
  await expect(dialog.getByText(String(leader), { exact: true })).toHaveCount(
    0,
  );
  await expect.poll(() => response(goPort)).toBeGreaterThan(1);
  expect(await response(goPort)).not.toBe(child);
  gone(leader);
  gone(child);
  await page.keyboard.press("Escape");
  await register("web", "npm run dev");
  await button("Start All").click();
  await button("Trust and Start").click();
  await expect(page.getByText("2 Running")).toBeVisible();
  await expect.poll(() => response(nodePort)).toBeGreaterThan(1);
  const pids = [await response(goPort), await response(nodePort)];
  await inspect(page, "runtime");
  const url = page.url();
  await page.close();
  expect(await response(goPort)).toBe(pids[0]);
  page = await context.newPage();
  await page.goto(url);
  await expect(page.getByText("2 Running")).toBeVisible();
  await button("Stop All").click();
  await expect(page.getByText("2 Stopped", { exact: true })).toBeVisible();
  for (const pid of pids) gone(pid);
  for (const port of [goPort, nodePort]) expect(await response(port)).toBe(0);
  await button("Start All").click();
  for (const port of [goPort, nodePort])
    await expect.poll(() => response(port)).toBeGreaterThan(1);
  await backend.restart();
  for (const port of [goPort, nodePort]) expect(await response(port)).toBe(0);
  await page.reload();
  await button("Start All").click();
  await expect(page.getByText("2 Running")).toBeVisible();
  for (const port of [goPort, nodePort])
    await expect.poll(() => response(port)).toBeGreaterThan(1);
  await button("api").click();
  await button("Remove Service").click();
  await button("Stop and Remove").click();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  expect(await response(goPort)).toBe(0);
  expect(await response(nodePort)).toBeGreaterThan(1);
  await button("Actions for Native").click();
  await page.getByRole("menuitem", { name: "Delete" }).click();
  await button("Delete Workspace").click();
  await button("Stop All and Delete").click();
  await expect(page).toHaveURL(/\/workspaces$/);
  expect(await response(nodePort)).toBe(0);
  for (const [path, body] of Object.entries(files))
    expect(readFileSync(join(backend.root, path), "utf8")).toBe(body);
});

test("unlock from the local token file and reject a stale token", async ({
  page,
  backend,
}) => {
  await page.goto("/workspaces");
  await page.evaluate(() =>
    sessionStorage.setItem("stackpilot-token", "stale"),
  );
  await page.reload();
  const input = page.getByLabel("Local API token");
  await expect(input).toBeVisible();
  await input.fill(
    readFileSync(
      join(backend.root, "config/stackpilot/api-token"),
      "utf8",
    ).trim(),
  );
  await page.getByRole("button", { name: "Unlock" }).click();
  await expect(
    page.getByRole("button", { name: "New Workspace" }).first(),
  ).toBeVisible();
});
