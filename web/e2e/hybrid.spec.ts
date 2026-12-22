import { test, expect, engine, type Page } from "./fixture";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import type { Service } from "../src/features/services/model";
import type { Runtime } from "../src/features/services/runtime";

const credential = "tiger-lily-hybrid";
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
      await page.screenshot({
        path: join(
          process.env.STACKPILOT_SCREENSHOTS,
          "hybrid-" + name + "-" + width + ".png",
        ),
        animations: "disabled",
      });
  }
}
async function freePort() {
  const s = createServer();
  await new Promise<void>((done) => s.listen(0, "127.0.0.1", done));
  const { port } = s.address() as AddressInfo;
  await new Promise((done) => s.close(done));
  return port;
}
// An independently managed application that StackPilot can reach but never
// controls. It counts the application requests that really arrive.
async function deployed(instance: string, token = "") {
  let server: Server;
  const seen: string[] = [];
  let port = 0;
  const up = async () => {
    server = createServer((req, res) => {
      if (token && req.url === "/health")
        res.statusCode =
          req.headers.authorization === "Bearer " + token ? 200 : 401;
      if (req.url !== "/health") seen.push(req.url!);
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ instance }));
    });
    await new Promise<void>((done) => server.listen(port, "127.0.0.1", done));
    port = (server.address() as AddressInfo).port;
  };
  const down = async () => {
    server.closeAllConnections();
    await new Promise((done) => server.close(done));
  };
  await up();
  return { seen, up, down, port: () => port };
}
// One program plays every local application. It calls the addresses from its
// own environment, so a response proves where the traffic went.
const app = `const http=require("node:http"),fs=require("node:fs");const name=process.argv[2]
fs.writeFileSync(name+".json",JSON.stringify(process.env))
const get=(base,path)=>fetch(base+path).then(r=>r.json()).catch(e=>({error:String(e)}))
http.createServer(async(req,res)=>{const body={instance:"local-"+name,pid:process.pid}
if(req.url!=="/health"){const e=process.env
if(e.INVENTORY_API_URL)body.inventory=await get(e.INVENTORY_API_URL,"/stock")
if(e.AUTH_API_URL)body.auth=await get(e.AUTH_API_URL,"/session")
if(e.VITE_ORDER_API_URL)body.orders=await get(e.VITE_ORDER_API_URL,"/orders")}
res.setHeader("Content-Type","application/json");res.end(JSON.stringify(body))}).listen(Number(process.env.PORT),"127.0.0.1")`;

test("hybrid local and remote development with real traffic", async ({
  page,
  backend,
}) => {
  test.setTimeout(170000);
  page.setDefaultTimeout(12000);
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const root = backend.root;
  writeFileSync(join(root, "app.cjs"), app);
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
  const read = (path: string) => api(path, undefined, "GET");
  const docker = engine(root);
  const stagingInventory = await deployed("staging-inventory", credential);
  const stagingAuth = await deployed("staging-auth");
  const developmentInventory = await deployed("development-inventory");
  const outside = await deployed("external-logger");
  try {
    const container = await docker.add(1, {
      name: "example-shared",
      image: "example/shared:1",
      state: "exited",
      bindings: [{ container: "5432/tcp", ip: "127.0.0.1" }],
      serve: true,
    });
    await expect
      .poll(async () => (await read("docker/containers")).length, {
        timeout: 15000,
      })
      .toBe(1);
    const ws = await api("workspaces", { name: "Shop", root_directory: root });
    const base = "workspaces/" + ws.id;
    const ports: Record<string, number> = {};
    async function local(name: string, slug: string, category = "backend") {
      const port = (ports[slug] = await freePort());
      const n: Service = await api(base + "/services", {
        name,
        category,
        project_type: slug === "web" ? "react" : "node",
        execution_mode: "local",
        working_directory: root,
        executable: "node",
        arguments: ["app.cjs", slug],
        endpoints: [
          {
            name: "HTTP",
            host: "127.0.0.1",
            protocol: "http",
            port,
            is_primary: true,
          },
        ],
      });
      await api("services/" + n.id + "/health-checks", {
        type: "http",
        path: "/health",
        endpoint_id: n.endpoints[0].id,
        startup_interval_ms: 100,
        startup_timeout_ms: 15000,
      });
      await api("services/" + n.id + "/trust", { updated_at: n.updated_at });
      return n;
    }
    const web = await local("Storefront", "web", "frontend");
    const orders = await local("Order API", "orders");
    const inventory = await local("Inventory API", "inventory");
    const auth = await local("Auth API", "auth");
    const cache = await local("Stock Cache", "cache", "cache");
    const infra: Service = await api(base + "/docker-services", {
      container_id: container,
      name: "Shared Infrastructure",
      category: "infrastructure",
      management_mode: "managed",
      auto_start: true,
      auto_stop: false,
      collect_logs: false,
      stop_timeout_seconds: 1,
      endpoints: [],
    });
    const logger: Service = await api(base + "/services", {
      name: "Logger Service",
      category: "custom",
      execution_mode: "external",
      endpoints: [
        {
          name: "HTTP",
          host: "127.0.0.1",
          protocol: "http",
          port: outside.port(),
        },
      ],
    });
    const link = (a: Service, b: Service) =>
      api("services/" + a.id + "/dependencies", {
        target_service_id: b.id,
        startup_condition: b === infra ? "running" : "ready",
        target_endpoint_id: b === infra ? "" : b.endpoints[0].id,
        auto_start: true,
        startup_timeout_ms: 20000,
      });
    await link(web, orders);
    for (const target of [inventory, auth, infra]) await link(orders, target);
    await link(inventory, cache);
    await link(inventory, infra);
    const variables = (s: Service, values: Record<string, string>) =>
      api(
        "services/" + s.id + "/environment",
        {
          variables: Object.entries(values).map(([key, value]) => ({
            key,
            value,
            type: value.includes("${") ? "interpolated" : "plain",
            enabled: true,
          })),
        },
        "PUT",
      );
    await variables(web, {
      PORT: String(ports.web),
      VITE_ORDER_API_URL: "${services.order-api.url}",
    });
    await variables(orders, {
      PORT: "${services.order-api.port}",
      AUTH_API_URL: "${services.auth-api.url}",
    });
    for (const [s, slug] of [
      [inventory, "inventory"],
      [auth, "auth"],
      [cache, "cache"],
    ] as const)
      await variables(s, { PORT: String(ports[slug]) });

    const runtime = async () =>
      Object.fromEntries(
        ((await read(base + "/runtime")) as Runtime[]).map((r) => [
          r.service_id,
          r,
        ]),
      );
    const settled = async () => {
      await expect
        .poll(
          async () =>
            (await read(base + "/operations")).every(
              (o: { completed_at_ms: number }) => o.completed_at_ms > 0,
            ),
          { timeout: 45000 },
        )
        .toBe(true);
      const [last] = await read(base + "/operations");
      return last;
    };
    const visit = async () =>
      (await fetch("http://127.0.0.1:" + ports.web + "/")).json();
    const received = (slug: string): Record<string, string> =>
      JSON.parse(readFileSync(join(root, slug + ".json"), "utf8"));
    const button = (name: string | RegExp) =>
      page.getByRole("button", { name, exact: typeof name === "string" });

    // Remote environments, created and reviewed in the browser.
    await page.goto("/workspaces/" + ws.id);
    await page.getByRole("link", { name: "Remote Environments" }).click();
    for (const name of ["Development", "Staging"]) {
      await button("New environment").first().click();
      const dialog = page.getByRole("dialog", {
        name: "New remote environment",
      });
      await dialog.getByLabel("Name").fill(name);
      await dialog.getByRole("button", { name: "Save environment" }).click();
      await expect(dialog).toBeHidden();
    }
    async function endpoint(
      service: string,
      environment: string,
      port: number,
      secret = "",
    ) {
      await button(service + " in " + environment).click();
      await button("Add endpoint").click();
      const dialog = page.getByRole("dialog", { name: /Add endpoint/ });
      await dialog.getByLabel("Endpoint name").fill("HTTP");
      await dialog.getByLabel("Protocol").selectOption("http");
      await dialog.getByLabel("Host").fill("127.0.0.1");
      await dialog.getByLabel("Port").fill(String(port));
      await dialog.getByLabel("Availability strategy").selectOption("http");
      await dialog.getByLabel("Check every (seconds)").fill("10");
      // The default approval does not cover this computer.
      await dialog.getByRole("button", { name: "Save endpoint" }).click();
      await expect(dialog.getByRole("alert").first()).toContainText("loopback");
      await dialog.getByLabel("Network access").selectOption("loopback");
      if (secret) {
        await dialog
          .getByLabel("Health check authentication")
          .selectOption("bearer");
        await dialog.getByLabel("Credential").selectOption("new");
        await dialog.getByLabel("Secret value").fill(secret);
        await dialog.getByRole("button", { name: "Save secret" }).click();
        await expect(dialog.getByLabel("Secret value")).toBeHidden();
      }
      await dialog.getByLabel(/I reviewed this destination/).check();
      if (secret) await capture(page, "endpoint");
      await dialog.getByRole("button", { name: "Save endpoint" }).click();
      await expect(dialog).toBeHidden();
      await page.keyboard.press("Escape");
    }
    await endpoint(
      "Inventory API",
      "Staging",
      stagingInventory.port(),
      credential,
    );
    await endpoint("Auth API", "Staging", stagingAuth.port());
    await endpoint("Inventory API", "Development", developmentInventory.port());
    await expect(button("Auth API in Development")).toHaveText("Missing");
    await button("Test Approved Connections").click();
    for (const name of [
      "Inventory API in Staging",
      "Auth API in Staging",
      "Inventory API in Development",
    ])
      await expect(button(name)).toContainText("Available");
    await capture(page, "environments");

    // The mapping dialog stores an ordinary variable with a reference.
    await page.getByRole("link", { name: "Overview" }).click();
    await button("Service actions for Order API").click();
    await page.getByRole("menuitem", { name: "Connections" }).click();
    const drawer = page.getByRole("dialog", { name: "Service Details" });
    await drawer.getByRole("button", { name: "Add mapping" }).click();
    const mapping = page.getByRole("dialog", { name: "Add mapping" });
    await mapping
      .getByLabel("Target service")
      .selectOption({ label: "Inventory API" });
    await mapping
      .getByRole("button", { name: "INVENTORY_API_URL", exact: true })
      .click();
    await expect(mapping.getByLabel("Resolved value")).toHaveText(
      "http://127.0.0.1:" + ports.inventory,
    );
    await capture(page, "mapping");
    await mapping.getByRole("button", { name: "Save mapping" }).click();
    await expect(
      drawer.getByRole("group", { name: "Mapping INVENTORY_API_URL" }),
    ).toContainText("127.0.0.1:" + ports.inventory);
    await page.keyboard.press("Escape");

    // Two profiles. The editor explains what is missing.
    await page.getByRole("link", { name: "Profiles", exact: true }).click();
    await button("New profile").click();
    const editor = page.getByRole("dialog", { name: "New profile" });
    await editor.getByLabel("Name", { exact: true }).fill("Full Local");
    await editor.getByLabel("Participation of Storefront").selectOption("root");
    await editor.getByRole("button", { name: "Save profile" }).click();
    await expect(editor).toBeHidden();
    await button("New profile").click();
    await editor.getByLabel("Name", { exact: true }).fill("Order Development");
    await editor.getByLabel("Participation of Storefront").selectOption("root");
    await editor.getByLabel("Mode of Inventory API").selectOption("remote");
    await editor.getByLabel("Mode of Auth API").selectOption("remote");
    await expect(editor.getByText("Select a remote environment")).toHaveCount(
      2,
    );
    await editor
      .getByLabel("Remote environment")
      .selectOption({ label: "Development" });
    await expect(editor.getByText("No endpoint in Development")).toHaveCount(1);
    await editor
      .getByLabel("Remote environment")
      .selectOption({ label: "Staging" });
    await expect(editor.getByText(/No endpoint in/)).toHaveCount(0);
    await expect(editor.getByLabel("Startup preview")).not.toContainText(
      "Stock Cache",
    );
    await capture(page, "profile-editor");
    await editor.getByRole("button", { name: "Save profile" }).click();
    await expect(editor).toBeHidden();
    await page.getByText("Compare service modes").click();
    await capture(page, "profiles");

    // Scenario A: everything eligible runs on this computer.
    await page.getByRole("link", { name: "Overview" }).click();
    // The Profiles page has the same profile bar until this page replaces it.
    await expect(
      page.getByRole("heading", { name: /^Services/ }),
    ).toBeVisible();
    const profile = page.getByLabel("Selected profile");
    await profile.selectOption({ label: "Full Local" });
    await button("Start profile").click();
    const transition = page.getByRole("dialog", { name: /Profile/ });
    await expect(
      transition.getByLabel("Will start Docker containers"),
    ).toContainText("Shared Infrastructure");
    await transition.getByRole("button", { name: "Start Profile" }).click();
    await expect(transition).toBeHidden();
    expect((await settled()).state).toBe("completed");
    const first = await runtime();
    for (const s of [web, orders, inventory, auth, cache])
      expect(first[s.id].state).toBe("running");
    expect(received("orders").INVENTORY_API_URL).toBe(
      "http://127.0.0.1:" + ports.inventory,
    );
    expect(await visit()).toMatchObject({
      instance: "local-web",
      orders: {
        instance: "local-orders",
        inventory: { instance: "local-inventory" },
        auth: { instance: "local-auth" },
      },
    });
    expect(stagingInventory.seen).toEqual([]);

    // Scenario B: two services move to Staging, the rest stays local.
    await profile.selectOption({ label: "Order Development" });
    await button("Preview profile changes").click();
    await expect(transition.getByLabel("Remote environment")).toContainText(
      "Staging",
    );
    const remotes = transition.getByLabel("Using remote services");
    await expect(remotes).toContainText("Inventory API");
    await expect(remotes).toContainText("127.0.0.1:" + stagingAuth.port());
    await expect(transition.getByLabel("Will restart")).toContainText(
      "Order API",
    );
    await expect(transition.getByLabel("Will stop")).toContainText(
      "Stock Cache",
    );
    await expect(transition.getByLabel("Already running")).toContainText(
      "Storefront",
    );
    await expect(
      transition.getByLabel("Excluded local dependencies"),
    ).toContainText("Needed only by Inventory API");
    await transition.getByText(/Order API · 2 environment changes/).click();
    await expect(
      transition.getByText(
        "http://127.0.0.1:" +
          ports.inventory +
          " → http://127.0.0.1:" +
          stagingInventory.port(),
      ),
    ).toBeVisible();
    await capture(page, "transition");
    expect((await runtime())[orders.id].pid).toBe(first[orders.id].pid);
    await transition.getByRole("button", { name: "Apply Profile" }).click();
    await expect(transition).toBeHidden();
    expect(await settled()).toMatchObject({
      state: "completed_with_warnings",
      warnings: ["Storefront depends on Order API and may lose connectivity"],
    });
    const hybrid = await runtime();
    expect(hybrid[orders.id].pid).not.toBe(first[orders.id].pid);
    expect(hybrid[web.id].pid).toBe(first[web.id].pid);
    for (const s of [inventory, auth, cache])
      expect(hybrid[s.id].pid).toBeNull();
    expect((await docker.get(container)).state).toBe("running");
    expect(received("orders")).toMatchObject({
      INVENTORY_API_URL: "http://127.0.0.1:" + stagingInventory.port(),
      AUTH_API_URL: "http://127.0.0.1:" + stagingAuth.port(),
    });
    expect(readFileSync(join(root, "orders.json"), "utf8")).not.toContain(
      credential,
    );
    expect(await visit()).toMatchObject({
      instance: "local-web",
      orders: {
        instance: "local-orders",
        inventory: { instance: "staging-inventory" },
        auth: { instance: "staging-auth" },
      },
    });
    expect(stagingInventory.seen).toEqual(["/stock"]);
    expect(stagingAuth.seen).toEqual(["/session"]);
    expect(developmentInventory.seen).toEqual([]);

    // The table shows availability and no lifecycle control.
    const row = page.getByRole("row", { name: /Inventory API/ });
    await expect(row).toContainText("Available");
    await expect(row).toContainText("127.0.0.1:" + stagingInventory.port());
    await expect(
      row.getByRole("button", { name: /^(Start|Stop|Restart) / }),
    ).toHaveCount(0);
    const refused = await page.request.post(
      "/api/v1/services/" + inventory.id + "/start",
      { headers },
    );
    expect(refused.status()).toBe(409);
    await button("Service actions for Inventory API").click();
    await expect(
      page.getByRole("menuitem", { name: "Test Connection" }),
    ).toBeVisible();
    await expect(
      page.getByRole("menuitem", { name: /Start|Stop|Restart|Logs/ }),
    ).toHaveCount(0);
    await page.getByRole("menuitem", { name: "Connections" }).click();
    await expect(drawer).toContainText("INVENTORY_API_URL");
    await expect(drawer).toContainText("Staging");
    await capture(page, "connections");
    await page.keyboard.press("Escape");
    await capture(page, "workspace");

    // Scenario C: an outage degrades consumers but stops nothing.
    await stagingInventory.down();
    await expect(row).toContainText("Unavailable", { timeout: 60000 });
    await expect(page.getByRole("row", { name: /Order API/ })).toContainText(
      "Degraded",
    );
    const outage = await runtime();
    expect(outage[orders.id].pid).toBe(hybrid[orders.id].pid);
    expect(outage[web.id].pid).toBe(hybrid[web.id].pid);
    expect(outage[inventory.id].pid).toBeNull();
    expect((await visit()).orders.inventory.error).toBeTruthy();
    await capture(page, "outage");
    await stagingInventory.up();
    await expect(row).toContainText("Available", { timeout: 30000 });
    await expect(
      page.getByRole("row", { name: /Order API/ }),
    ).not.toContainText("Degraded");
    expect((await visit()).orders.inventory.instance).toBe("staging-inventory");

    // Scenario D: back to local. The consumer switches after readiness.
    await profile.selectOption({ label: "Full Local" });
    await button("Preview profile changes").click();
    await expect(transition.getByLabel("Will start locally")).toContainText(
      "Stock Cache",
    );
    await transition.getByRole("button", { name: "Apply Profile" }).click();
    await expect(transition).toBeHidden();
    expect(await settled()).toMatchObject({
      state: "completed_with_warnings",
      warnings: ["Storefront depends on Order API and may lose connectivity"],
    });
    const back = await runtime();
    for (const s of [web, orders, inventory, auth, cache])
      expect(back[s.id].state).toBe("running");
    expect(back[web.id].pid).toBe(first[web.id].pid);
    expect(received("orders").INVENTORY_API_URL).toBe(
      "http://127.0.0.1:" + ports.inventory,
    );
    const arrived = stagingInventory.seen.length;
    expect((await visit()).orders).toMatchObject({
      inventory: { instance: "local-inventory" },
      auth: { instance: "local-auth" },
    });
    expect(stagingInventory.seen).toHaveLength(arrived);

    // Scenario E: only resources that StackPilot owns stop.
    await button("Stop All").click();
    const stopping = page.getByRole("dialog", { name: /Stop All/ });
    await stopping.getByRole("button", { name: "Stop" }).click();
    await expect(stopping).toBeHidden();
    await settled();
    for (const r of Object.values(await runtime())) expect(r.pid).toBeNull();
    for (const [server, path] of [
      [stagingInventory, "/stock"],
      [stagingAuth, "/session"],
      [outside, "/"],
    ] as const)
      expect((await fetch("http://127.0.0.1:" + server.port() + path)).ok).toBe(
        true,
      );
    // Its policy says not to stop it automatically.
    expect((await docker.get(container)).state).toBe("running");
    expect((await read("services/" + logger.id)).execution_mode).toBe(
      "external",
    );

    // A remote-only service, registered without a project.
    await button("Add Service").first().click();
    await button(/^Remote Service/).click();
    const wizard = page.getByRole("dialog", { name: "Add Remote Service" });
    const next = () => wizard.getByRole("button", { name: "Next" }).click();
    await wizard.getByLabel("Service name").fill("Pricing API");
    await next();
    await wizard
      .getByLabel("Remote environment")
      .selectOption({ label: "Development" });
    await wizard.getByLabel("Protocol").selectOption("http");
    await wizard.getByLabel("Host").fill("127.0.0.1");
    await wizard.getByLabel("Port").fill(String(developmentInventory.port()));
    await wizard.getByLabel("Network access").selectOption("loopback");
    await next();
    await wizard.getByLabel("Availability strategy").selectOption("http");
    await next();
    await wizard.getByLabel(/I reviewed this destination/).check();
    await wizard
      .getByRole("button", { name: "Save and Test Connection" })
      .click();
    await expect(wizard.getByLabel("Connection result")).toContainText(
      "Available",
    );
    await capture(page, "wizard");
    await wizard.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("row", { name: /Pricing API/ })).toContainText(
      "Remote",
    );

    // The export names no credential and can hide every remote address.
    await page.getByRole("link", { name: "Environment", exact: true }).click();
    await button("Export configuration").click();
    const document = page.getByLabel("stackpilot.yaml");
    await expect(document).toHaveValue(/remote_environments:/);
    expect(await document.inputValue()).not.toContain(credential);
    await page
      .getByLabel("Replace remote host names with placeholders")
      .check();
    await expect(document).toHaveValue(/placeholder\.invalid/);
    const yaml = await document.inputValue();
    expect(yaml).toContain("inventory-api.staging.placeholder.invalid");
    await page.keyboard.press("Escape");
    await page.goto("/workspaces");
    await button("Import").click();
    const form = page.getByRole("dialog", { name: "Import workspace" });
    await form.getByLabel("Document").fill(yaml);
    await form.getByRole("textbox", { name: "Workspace root" }).fill(root);
    await form.getByLabel("Workspace name").fill("Shop Copy");
    await form.getByRole("button", { name: "Review" }).click();
    await expect(form.getByLabel("Remote endpoints")).toContainText(
      "Placeholder",
    );
    await capture(page, "import");
    await page.keyboard.press("Escape");

    const stored = await page.evaluate(() =>
      JSON.stringify([{ ...localStorage }, { ...sessionStorage }]),
    );
    expect(stored).not.toContain(credential);
    for (const file of ["stackpilot.db", "stackpilot.db-wal"]) {
      const path = join(root, "data/stackpilot", file);
      if (existsSync(path))
        expect(readFileSync(path).includes(credential)).toBe(false);
    }
    expect(errors).toEqual([]);
  } finally {
    for (const s of [
      stagingInventory,
      stagingAuth,
      developmentInventory,
      outside,
    ])
      await s.down().catch(() => undefined);
    await docker.close();
  }
});
