import { test, expect, type Page } from "@playwright/test";
import { mkdtempSync, writeFileSync, rmSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const sizes = [
  [1366, 768],
  [1440, 900],
  [1920, 1080],
  [1024, 768],
  [768, 1024],
];
async function layouts(page: Page, stage: string) {
  for (const [width, height] of sizes) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => document.fonts.ready);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
      stage + " at " + width,
    ).toBe(true);
    const clipped = await page
      .locator("button:visible")
      .evaluateAll((buttons) =>
        buttons
          .filter((button) => {
            const rect = button.getBoundingClientRect();
            return (
              rect.right > innerWidth + 1 ||
              rect.left < 0 ||
              button.scrollWidth > button.clientWidth + 2
            );
          })
          .map((b) => b.outerHTML),
      );
    expect(clipped, stage + " at " + width).toEqual([]);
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
test("real API workspace lifecycle and responsive layouts", async ({
  page,
}) => {
  const dir = mkdtempSync(
    join(tmpdir(), "stackpilot-" + "local-project-".repeat(6)),
  );
  const file = join(dir, "main.go");
  writeFileSync(file, "package main");
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("response", (response) => {
    if (response.status() >= 400 && response.status() !== 422) {
      errors.push(response.status() + " " + response.url());
    }
  });
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true });
  const main = page.getByRole("main");
  const dialog = page.getByRole("dialog");
  const list = () =>
    page
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: "Workspaces", exact: true })
      .click();
  const long = "Development Platform " + "A".repeat(59);
  try {
    await page.goto("/");
    await expect(page.getByText("Create your first workspace")).toBeVisible();
    await expect(page.getByText("Connected")).toBeVisible();
    await layouts(page, "empty");
    await button("New Workspace").click();
    const name = dialog.getByPlaceholder("My Workspace");
    await expect(name).toBeFocused();
    await name.fill("Local App");
    await dialog.getByLabel(/Root Directory/).fill(file);
    await name.press("Enter");
    await expect(dialog.getByText("Enter an existing directory")).toBeVisible();
    await dialog.getByLabel(/Root Directory/).fill(dir);
    await dialog
      .getByLabel(/Description/)
      .fill("Local development environment");
    await dialog.getByRole("button", { name: "rocket" }).click();
    await layouts(page, "dialog");
    await name.press("Enter");
    await expect(
      main.getByRole("heading", { name: "Local App" }),
    ).toBeVisible();
    await expect(main.getByText("No services configured")).toBeVisible();
    await list();
    await main.getByRole("link", { name: "Open" }).click();
    await button("Edit Workspace").click();
    await name.fill(long);
    await button("Save Changes").click();
    await expect(main.getByRole("heading", { name: long })).toBeVisible();
    await expect(main.getByText(dir)).toBeVisible();
    await layouts(page, "detail");
    await list();
    await button("Actions for " + long).click();
    await page.getByRole("menuitem", { name: "Pin" }).click();
    await expect(page.getByText("Workspace pinned")).toBeVisible();
    await button("Actions for " + long).click();
    await page.getByRole("menuitem", { name: "Duplicate" }).click();
    await expect(main.locator("article")).toHaveCount(2);
    await layouts(page, "grid");
    const search = page.getByRole("textbox", { name: "Search workspaces" });
    await search.fill("Copy");
    await expect(main.locator("article")).toHaveCount(1);
    await search.fill("none-exists");
    await button("Clear search").last().click();
    await button("list view").click();
    await expect(page.locator("tbody tr")).toHaveCount(2);
    await page.reload();
    await expect(page.locator("tbody tr")).toHaveCount(2);
    await expect(
      page.getByRole("columnheader", { name: "Created" }),
    ).toBeVisible();
    await layouts(page, "list");
    await expect(
      page.getByRole("columnheader", { name: "Created" }),
    ).toBeVisible();
    await page.locator("td a").first().focus();
    await page.keyboard.press("ArrowDown");
    await expect(page.locator("td a").nth(1)).toBeFocused();
    await button("Sort by Recent").click();
    await page.getByRole("menuitem", { name: "Name A–Z" }).click();
    await expect(button("Sort by Name A–Z")).toBeVisible();
    await button("Collapse sidebar").click();
    await page.reload();
    await button("Expand sidebar").click();
    await button("light theme").click();
    await page.getByRole("link", { name: "Settings" }).click();
    await expect(main.getByText("linux")).toBeVisible();
    await layouts(page, "settings");
    await page.reload();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await list();
    await button("Actions for " + long).click();
    await page.getByRole("menuitem", { name: "Delete" }).click();
    await expect(
      dialog.getByText(/Your local project files will not be deleted/),
    ).toBeVisible();
    await button("Delete Workspace").click();
    await expect(page.locator("tbody tr")).toHaveCount(1);
    await page.locator("td a").click();
    await main.getByRole("button", { name: "Settings" }).click();
    await main.getByRole("button", { name: "Delete Workspace" }).click();
    await dialog.getByRole("button", { name: "Delete Workspace" }).click();
    await expect(main.getByText("Create your first workspace")).toBeVisible();
    expect(readFileSync(file, "utf8")).toBe("package main");
    expect(errors).toEqual([]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("backend connection loss and recovery", async ({ page }) => {
  await page.route("**/api/v1/**", (route) => route.abort());
  await page.goto("/");
  await expect(page.getByText("Disconnected")).toBeVisible();
  await expect(page.getByText("Backend unavailable")).toBeVisible();
  await page.unroute("**/api/v1/**");
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByText("Connected", { exact: true })).toBeVisible({
    timeout: 10000,
  });
  await expect(page.getByText("Backend unavailable")).toHaveCount(0);
});
