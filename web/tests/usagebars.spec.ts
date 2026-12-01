import type { Page } from "@playwright/test";
import { expect, test, withMetrics } from "./panel";

// The bars at the foot of the sidebar: how much of the whole cluster is
// taken, the same for everyone signed in. On the panel with a metrics API,
// the nodes pc and pi5 have 40 GB of memory, 20 cores and 1.1 TB of disk.

const bars = (page: Page) => page.getByRole("region", { name: "Cluster usage" });
const bar = (page: Page, name: string) => bars(page).locator(`[role=meter][aria-label="${name}"]`);
const row = (page: Page, name: string) => bars(page).getByTestId("usage-bar").filter({ hasText: name });

test.describe("with a metrics API", () => {
  test.use({ baseURL: withMetrics });

  test("the instance admin sees memory, CPU and storage, and each opens the Nodes page", async ({ page, as }) => {
    await as("owner");
    await page.goto("/o/friends");
    await expect(row(page, "Memory")).toContainText(/^Memory\d+(\.\d)? \/ 40 GB$/);
    await expect(row(page, "CPU")).toContainText(/^CPU\d+(\.\d)? \/ 20 cores$/);
    await expect(row(page, "Storage")).toContainText(/^Storage\d+(\.\d)? \/ 1\.1 TB$/);
    for (const name of ["Memory", "CPU", "Storage"]) {
      await expect(bar(page, name)).toHaveAttribute("aria-valuenow", /^\d+$/);
    }
    // Pointing at memory says what is in use, beside what is given.
    await expect(row(page, "Memory")).toHaveAttribute("title", /^Given to servers: [\d.]+ GB\. In use: [\d.]+ GB\. In all: 40 GB\.$/);
    await expect(row(page, "Storage")).toHaveAttribute("title", /^Servers: [\d.]+ GB\. Snapshots: [\d.]+ GB\. In all: 1\.1 TB\.$/);
    await row(page, "CPU").click();
    await expect(page).toHaveURL(/\/nodes$/);
  });

  test("a member of an organization sees the same whole-cluster figures, not as links", async ({ page, as, api }) => {
    await as("viewer");
    await page.goto("/o/friends");
    await expect(row(page, "Memory")).toContainText(/ \/ 40 GB$/);
    await expect(row(page, "CPU")).toContainText(/ \/ 20 cores$/);
    await expect(row(page, "Storage")).toContainText(/ \/ 1\.1 TB$/);
    await expect(bars(page).getByRole("link")).toHaveCount(0);
    await expect(row(page, "Memory")).toHaveAttribute("title", /^Given to servers: /);
    // What they are told is what the instance admin is told.
    const theirs = await api("viewer").get("/usage");
    const admins = await api("owner").get("/usage");
    expect(theirs.memory).toEqual(admins.memory);
    expect(theirs.storage).toEqual(admins.storage);
    expect(Object.keys(theirs).sort()).toEqual(["available", "cpu", "memory", "storage"]);
  });

  test("a bar turns amber from 80% and red from 95%, and storage with no total is a figure alone", async ({ page, as }) => {
    const GiB = 1024 ** 3;
    await page.route("**/api/v1/usage", (route) =>
      route.fulfill({
        json: {
          available: true,
          memory: { given: 33 * GiB, used: 20 * GiB, total: 40 * GiB },
          cpu: { used: 19_500, total: 20_000 },
          storage: { used: 86 * GiB, servers: 80 * GiB, snapshots: 6 * GiB },
        },
      }),
    );
    await as("viewer");
    await page.goto("/o/friends");
    await expect(bar(page, "Memory")).toHaveAttribute("data-level", "high");
    await expect(bar(page, "Memory")).toHaveAttribute("aria-valuenow", "83");
    await expect(row(page, "Memory")).toContainText("33 / 40 GB");
    await expect(bar(page, "CPU")).toHaveAttribute("data-level", "full");
    await expect(row(page, "CPU")).toContainText("20 / 20 cores");
    await expect(row(page, "Storage")).toContainText(/^Storage86 GB$/);
    await expect(bar(page, "Storage")).toHaveCount(0);

    await page.unrouteAll();
    await page.route("**/api/v1/usage", (route) =>
      route.fulfill({
        json: {
          available: true,
          memory: { given: 8 * GiB, used: 6 * GiB, total: 40 * GiB },
          cpu: { used: 3_200, total: 24_000 },
          storage: { used: 2.1 * 1024 * GiB, servers: 2 * 1024 * GiB, snapshots: 100 * GiB, total: 3.6 * 1024 * GiB },
        },
      }),
    );
    await page.reload();
    await expect(bar(page, "Memory")).toHaveAttribute("data-level", "normal");
    await expect(row(page, "CPU")).toContainText("3.2 / 24 cores");
    await expect(row(page, "Storage")).toContainText("2.1 / 3.6 TB");
    await expect(bar(page, "Storage")).toHaveAttribute("data-level", "normal");
  });

  test("on a phone, the bars are left out and nothing scrolls sideways", async ({ page, as }) => {
    await as("owner");
    await page.setViewportSize({ width: 375, height: 800 });
    await page.goto("/o/friends");
    await expect(page.getByRole("link", { name: "Help" })).toBeVisible();
    await expect(bars(page)).toBeHidden();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375);
  });
});

test("without a metrics API, no bars are shown rather than zeros", async ({ page, as, api }) => {
  await as("owner");
  expect(await api("owner").get("/usage")).toEqual({ available: false });
  const asked = page.waitForResponse((r) => r.url().endsWith("/api/v1/usage"));
  await page.goto("/o/friends");
  await asked;
  await expect(page.getByRole("link", { name: "Help" })).toBeVisible();
  await expect(bars(page)).toHaveCount(0);
});
