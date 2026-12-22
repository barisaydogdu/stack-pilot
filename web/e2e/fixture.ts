import { test as base } from "@playwright/test";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, rmSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";

export { expect, type Page } from "@playwright/test";

// The real SDK talks to a fake Docker Engine on a private socket. These tests
// never contact a Docker daemon on this machine.
export function engine(root: string) {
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

type Backend = { root: string; restart: () => Promise<void> };
export const test = base.extend<{ backend: Backend }>({
  backend: [
    async ({ baseURL, context }, provide) => {
      const root = mkdtempSync(join(tmpdir(), "stackpilot-browser-"));
      const launch = () => {
        const processHandle = spawn("../bin/stackpilot", [], {
          env: {
            ...process.env,
            STACKPILOT_PORT: "19473",
            STACKPILOT_PROJECT_ROOTS: root,
            HOME: root,
            // Never let browser tests reach the developer's Docker Engine.
            STACKPILOT_DOCKER_SOCKET: join(root, "docker.sock"),
            // Nor their system keyring.
            STACKPILOT_SECRET_STORE: "session",
            XDG_DATA_HOME: root + "/data",
            XDG_CONFIG_HOME: root + "/config",
            XDG_CACHE_HOME: root + "/cache",
          },
        });
        processHandle.stderr.setEncoding("utf8");
        return processHandle;
      };
      let child = launch();
      async function ready() {
        const [line] = await once(child.stderr, "data", {
          signal: AbortSignal.timeout(10000),
        });
        if (!line.includes("StackPilot listening")) throw new Error(line);
        if (!(await fetch(baseURL + "/api/v1/health")).ok)
          throw new Error("Test API unavailable");
        child.stderr.resume();
      }
      async function stop() {
        if (child.exitCode !== null || child.signalCode !== null) return;
        const done = once(child, "exit");
        child.kill("SIGTERM");
        await done;
      }
      try {
        await ready();
        await context.addInitScript(
          (token) => {
            if (
              location.origin === "http://127.0.0.1:5173" &&
              !sessionStorage.getItem("stackpilot-token")
            )
              sessionStorage.setItem("stackpilot-token", token);
          },
          readFileSync(
            join(root, "config/stackpilot/api-token"),
            "utf8",
          ).trim(),
        );
        await provide({
          root,
          restart: async () => {
            await stop();
            child = launch();
            await ready();
          },
        });
      } finally {
        await stop();
        rmSync(root, { recursive: true, force: true });
      }
    },
    { auto: true },
  ],
});
