import type { Page } from "@playwright/test";
import { expect, test } from "./panel";

// The picker's results scroll inside it by wheel, under a search box that
// stays put, however small the screen and however much the filters take.

/** Modrinth's search answers with this many results at once, more than fit. */
async function results(page: Page, count: number) {
  await page.route("**/api/v1/catalog/modrinth/search?*", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.hits = Array.from({ length: count }, (_, i) => ({ ...body.hits[0], project_id: `P${i}`, slug: `project-${i}`, title: `Project ${i}` }));
    body.total_hits = count;
    body.limit = count;
    await route.fulfill({ response, json: body });
  });
}

async function openPicker(page: Page) {
  await page.goto("/o/friends/s/creative/content");
  await page.getByRole("button", { name: /^Add/ }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText(/^60 results/)).toBeVisible();
  return dialog;
}

/** Turns the mouse wheel over the results until what is looked for is in sight. */
async function wheelTo(page: Page, what: ReturnType<Page["locator"]>, from: ReturnType<Page["locator"]>, down = true) {
  const box = (await from.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height + 40);
  await expect(async () => {
    await page.mouse.wheel(0, down ? 400 : -400);
    await expect(what).toBeInViewport({ timeout: 100 });
  }).toPass({ intervals: [50], timeout: 10_000 });
}

for (const [screen, size] of [
  ["a computer", { width: 1280, height: 900 }],
  ["a phone", { width: 390, height: 700 }],
  ["a phone on its side", { width: 844, height: 390 }],
] as const) {
  test(`on ${screen}, the last result is reached by wheel with the filters open, and the search box stays in sight`, async ({ page, as }) => {
    await page.setViewportSize(size);
    await as("owner");
    await results(page, 60);
    const dialog = await openPicker(page);
    const search = dialog.getByPlaceholder(/Search mods/);
    await dialog.getByRole("button", { name: /Filters/ }).click();
    await expect(dialog.getByRole("group", { name: "Categories" })).toBeVisible();

    const last = dialog.getByRole("button", { name: "About Project 59" });
    await expect(last).not.toBeInViewport();
    await wheelTo(page, last, search);
    await expect(search).toBeInViewport({ ratio: 1 });
    await expect(dialog.getByRole("heading", { name: "Add mods" })).toBeInViewport({ ratio: 1 });
    // The page behind stays where it was.
    expect(await page.evaluate(() => document.scrollingElement!.scrollTop)).toBe(0);

    // And back up to the filters.
    await wheelTo(page, dialog.getByRole("button", { name: "Adventure", exact: true }), search, false);

    await wheelTo(page, last, search);
    await last.click();
    await expect(dialog.getByRole("button", { name: "Results" })).toBeVisible();
    await expect(dialog.getByText("Project 59", { exact: true })).toBeVisible();
  });
}

test("a new search starts at the top of its results", async ({ page, as }) => {
  await as("owner");
  await results(page, 60);
  const dialog = await openPicker(page);
  const search = dialog.getByPlaceholder(/Search mods/);
  await wheelTo(page, dialog.getByRole("button", { name: "About Project 59" }), search);
  await search.fill("project");
  await expect(dialog.getByRole("button", { name: "About Project 0" })).toBeInViewport();
});
