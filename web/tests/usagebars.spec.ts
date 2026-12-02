import type { Page } from "@playwright/test";
import { expect, test, withMetrics } from "./panel";

// The bars at the foot of the sidebar: how much of the whole cluster's
// memory, CPU and disk the nodes really use, the same for everyone signed in,
// with avSYS's own share when pointed at. On the panel with a metrics API,
// the nodes pc and pi5 have 40 GB of memory, 20 cores and 1.1 TB of disk, of
// which about 11 GB, a few cores and 430 GB are in use.

const bars = (page: Page) => page.getByRole("region", { name: "Cluster usage" });
const bar = (page: Page, name: string) => bars(page).locator(`[role=meter][aria-label="${name}"]`);
const row = (page: Page, name: string) => bars(page).getByTestId("usage-bar").filter({ hasText: name });
const segment = (page: Page, name: string, which: "used" | "servers") => bar(page, name).locator(`[data-segment="${which}"]`);

/** How much of its bar's track a segment covers, from 0 to 1. */
async function widthOf(page: Page, name: string, which: "used" | "servers") {
  const track = await bar(page, name).boundingBox();
  const part = await segment(page, name, which).boundingBox();
  if (!track || !part) throw new Error(`no ${which} segment in ${name}`);
  return part.width / track.width;
}

test.describe("with a metrics API", () => {
  test.use({ baseURL: withMetrics });

  test("the instance admin sees memory, CPU and storage, and each opens the Nodes page", async ({ page, as, api }) => {
    const GiB = 1024 ** 3;
    await as("owner");
    // What the nodes use, not what is given to servers.
    const u = await api("owner").get("/usage");
    expect(u.memory.used).toBeGreaterThan(10 * GiB);
    expect(u.storage.disk).toBeGreaterThan(400 * GiB);
    expect(u.storage.total).toBe(1152 * GiB);
    expect(u.storage.used).toBe(u.storage.servers + u.storage.snapshots);
    // What the servers' pods use, game and workspace, of what the nodes use.
    expect(u.memory.servers).toBeGreaterThan(0);
    expect(u.memory.servers).toBeLessThan(u.memory.used);
    expect(u.cpu.servers).toBeGreaterThan(0);
    expect(u.cpu.servers).toBeLessThan(u.cpu.used);
    await page.goto("/o/friends");
    await expect(row(page, "Memory")).toContainText(/^Memory\d+(\.\d)? \/ 40 GB$/);
    await expect(row(page, "CPU")).toContainText(/^CPU\d+(\.\d)? \/ 20 cores$/);
    await expect(row(page, "Storage")).toContainText(/^Storage\d+(\.\d)? \/ 1\.1 TB$/);
    for (const name of ["Memory", "CPU", "Storage"]) {
      await expect(bar(page, name)).toHaveAttribute("aria-valuenow", /^\d+$/);
    }
    // avSYS's servers' part of each is drawn bright over the rest, and
    // pointing at a bar says what it is.
    for (const name of ["Memory", "CPU", "Storage"]) {
      await expect(segment(page, name, "used")).toBeVisible();
      await expect(segment(page, name, "servers")).toBeVisible();
      expect(await widthOf(page, name, "servers")).toBeLessThanOrEqual(await widthOf(page, name, "used"));
    }
    await expect(row(page, "Memory")).toHaveAttribute(
      "title",
      /^In use: [\d.]+ GB of 40 GB\. avSYS servers: [\d.]+ GB \(given [\d.]+ GB\)\.$/,
    );
    await expect(row(page, "CPU")).toHaveAttribute("title", /^In use: [\d.]+ of 20 cores\. avSYS servers: [\d.]+ cores\.$/);
    await expect(row(page, "Storage")).toHaveAttribute(
      "title",
      /^In use: 4\d\d GB of 1\.1 TB\. Given to avSYS servers: [\d.]+ GB\. Snapshots: [\d.]+ GB\.$/,
    );
    await expect(row(page, "Storage")).toContainText(/^Storage0\.4 \/ 1\.1 TB$/);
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
    await expect(row(page, "Memory")).toHaveAttribute("title", /^In use: .* avSYS servers: .* \(given /);
    // What they are told is what the instance admin is told.
    const theirs = await api("viewer").get("/usage");
    const admins = await api("owner").get("/usage");
    expect(theirs.memory).toEqual(admins.memory);
    expect(theirs.storage).toEqual(admins.storage);
    expect(Object.keys(theirs).sort()).toEqual(["available", "cpu", "memory", "storage"]);
  });

  test("a bar turns amber from 80% and red from 95%, and storage is left out where the disks are not known", async ({ page, as }) => {
    const GiB = 1024 ** 3;
    await page.route("**/api/v1/usage", (route) =>
      route.fulfill({
        json: {
          available: true,
          memory: { given: 4 * GiB, used: 33 * GiB, total: 40 * GiB },
          cpu: { used: 19_500, total: 20_000 },
          // A node's disk not known: no disk or total.
          storage: { used: 86 * GiB, servers: 80 * GiB, snapshots: 6 * GiB },
        },
      }),
    );
    await as("viewer");
    await page.goto("/o/friends");
    await expect(bar(page, "Memory")).toHaveAttribute("data-level", "high");
    await expect(bar(page, "Memory")).toHaveAttribute("aria-valuenow", "83");
    await expect(row(page, "Memory")).toContainText("33 / 40 GB");
    // Servers' use not known: one tone, and what is given said instead.
    await expect(row(page, "Memory")).toHaveAttribute("title", "In use: 33 GB of 40 GB. Given to servers: 4.0 GB.");
    await expect(segment(page, "Memory", "servers")).toHaveCount(0);
    await expect(segment(page, "CPU", "servers")).toHaveCount(0);
    await expect(row(page, "CPU")).toHaveAttribute("title", "In use: 20 of 20 cores.");
    await expect(bar(page, "CPU")).toHaveAttribute("data-level", "full");
    await expect(row(page, "CPU")).toContainText("20 / 20 cores");
    await expect(bars(page).getByTestId("usage-bar")).toHaveCount(2);
    await expect(row(page, "Storage")).toHaveCount(0);

    await page.unrouteAll();
    await page.route("**/api/v1/usage", (route) =>
      route.fulfill({
        json: {
          available: true,
          memory: { given: 8 * GiB, used: 6 * GiB, total: 40 * GiB },
          cpu: { used: 3_200, total: 24_000 },
          storage: {
            used: 2.1 * 1024 * GiB,
            servers: 2 * 1024 * GiB,
            snapshots: 100 * GiB,
            disk: 3.5 * 1024 * GiB,
            total: 3.6 * 1024 * GiB,
          },
        },
      }),
    );
    await page.reload();
    await expect(bar(page, "Memory")).toHaveAttribute("data-level", "normal");
    await expect(row(page, "CPU")).toContainText("3.2 / 24 cores");
    // The disks' use, not avSYS's share of it.
    await expect(row(page, "Storage")).toContainText("3.5 / 3.6 TB");
    await expect(bar(page, "Storage")).toHaveAttribute("data-level", "full");
    await expect(row(page, "Storage")).toHaveAttribute(
      "title",
      "In use: 3.5 TB of 3.6 TB. Given to avSYS servers: 2.0 TB. Snapshots: 100 GB.",
    );
  });

  test("avSYS's servers' part of each bar is drawn bright over the rest of what is in use", async ({ page, as }) => {
    const GiB = 1024 ** 3;
    await page.route("**/api/v1/usage", (route) =>
      route.fulfill({
        json: {
          available: true,
          memory: { given: 8 * GiB, used: 20 * GiB, total: 40 * GiB, servers: 6.1 * GiB },
          cpu: { used: 8_000, total: 20_000, servers: 2_000 },
          // Given more than the disks hold: drawn no further than what is in use.
          storage: { used: 300 * GiB, servers: 280 * GiB, snapshots: 20 * GiB, disk: 200 * GiB, total: 1000 * GiB },
        },
      }),
    );
    await as("viewer");
    await page.goto("/o/friends");
    await expect(row(page, "Memory")).toHaveAttribute("title", "In use: 20 GB of 40 GB. avSYS servers: 6.1 GB (given 8.0 GB).");
    await expect(row(page, "CPU")).toHaveAttribute("title", "In use: 8.0 of 20 cores. avSYS servers: 2.0 cores.");
    await expect(row(page, "Storage")).toHaveAttribute(
      "title",
      "In use: 200 GB of 1000 GB. Given to avSYS servers: 280 GB. Snapshots: 20 GB.",
    );
    const near = (got: number, want: number) => expect(Math.abs(got - want)).toBeLessThan(0.02);
    near(await widthOf(page, "Memory", "used"), 0.5);
    near(await widthOf(page, "Memory", "servers"), 6.1 / 40);
    near(await widthOf(page, "CPU", "used"), 0.4);
    near(await widthOf(page, "CPU", "servers"), 0.1);
    near(await widthOf(page, "Storage", "used"), 0.2);
    near(await widthOf(page, "Storage", "servers"), 0.2);
    // Bright over dim, in the same colour.
    const background = (which: "used" | "servers") =>
      segment(page, "Memory", which).evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(await background("servers")).not.toBe(await background("used"));
  });

  test("the dim part stands out from the track in every theme and accent", async ({ page, as }) => {
    await as("viewer");
    await page.goto("/o/friends");
    await expect(segment(page, "Memory", "used")).toBeVisible();
    for (const theme of ["dark", "light"]) {
      for (const accent of ["amethyst", "gold", "teal", "blue", "rose"]) {
        const ratios = await page.evaluate(
          ([theme, accent]) => {
            const html = document.documentElement;
            html.setAttribute("data-theme", theme);
            html.setAttribute("data-accent", accent);
            // A colour as drawn, whatever form the browser gives it in.
            const canvas = document.createElement("canvas");
            canvas.width = canvas.height = 1;
            const ctx = canvas.getContext("2d", { willReadFrequently: true });
            if (!ctx) throw new Error("no canvas");
            const drawn = (css: string) => {
              const probe = document.createElement("span");
              probe.style.background = css;
              document.body.append(probe);
              const got = getComputedStyle(probe).backgroundColor;
              probe.remove();
              ctx.clearRect(0, 0, 1, 1);
              ctx.fillStyle = got;
              ctx.fillRect(0, 0, 1, 1);
              const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
              return [r, g, b];
            };
            const luminance = (rgb: number[]) => {
              const [r, g, b] = rgb.map((c) => {
                const s = c / 255;
                return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
              });
              return 0.2126 * r + 0.7152 * g + 0.0722 * b;
            };
            const contrast = (a: number[], b: number[]) => {
              const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
              return (x + 0.05) / (y + 0.05);
            };
            const track = drawn("var(--color-raised)");
            const out: Record<string, number> = {};
            for (const tone of ["accent", "warn", "danger"]) {
              out[tone] = contrast(drawn(`color-mix(in srgb, var(--color-${tone}) var(--usage-dim), var(--color-raised))`), track);
            }
            // The bar itself draws its dim part so.
            const used = document.querySelector('[role=meter][aria-label="Memory"] [data-segment="used"]');
            if (used) out.drawn = contrast(drawn(getComputedStyle(used).backgroundColor), track);
            return out;
          },
          [theme, accent],
        );
        for (const [tone, ratio] of Object.entries(ratios)) {
          expect(ratio, `${theme} ${accent} ${tone}`).toBeGreaterThanOrEqual(3);
        }
      }
    }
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
