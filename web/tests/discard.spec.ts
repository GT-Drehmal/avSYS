import type { Page } from "@playwright/test";
import type { Server } from "../src/lib/api";
import { expect, test } from "./panel";

// Settings changed while a server runs wait for a restart. Discard, beside
// Restart now, puts them back as the running game started with them, and
// nothing waits any more. Content and a new picture cannot be put back:
// their files changed already.

/** The server's facts under its name. */
const facts = (page: Page) => page.locator("dl").first();

/**
 * Stands in for the controller, which does not run here: the status of
 * server says it waits for a restart while its memory is not the 2 GB it
 * started with, and that memory can be put back.
 */
async function controllerFor(page: Page, slug: string, server: string) {
  await page.route(new RegExp(`/api/v1/orgs/${slug}/servers(/${server})?$`), async (route) => {
    const answer = await route.fetch();
    const body = await answer.json();
    for (const s of (Array.isArray(body) ? body : [body]) as Server[]) {
      if (s?.name !== server || !s.status) continue;
      const waits = s.spec.resources.memory !== "2Gi";
      Object.assign(s.status, { observedGeneration: s.generation, pendingRestart: waits, discardable: waits ? ["resources"] : undefined });
    }
    await route.fulfill({ response: answer, json: body });
  });
  // What the panel hears of the server would be without the stand-in.
  await page.route("**/api/v1/events", (route) => route.fulfill({ status: 204 }));
}

test("memory changed on a running server is discarded: the bar goes and Settings has the memory it started with", async ({ page, as, api, org, request }) => {
  const slug = await org(["hub"]);
  expect((await request.post(`/uitest/started?org=${slug}&server=hub`)).ok()).toBe(true);
  await controllerFor(page, slug, "hub");
  await as("owner");
  await page.goto(`/o/${slug}/s/hub`);
  const bar = page.getByText("Restart to apply pending changes.");
  await expect(facts(page)).toContainText("2 GB");
  await expect(bar).toHaveCount(0);

  await facts(page).getByRole("button", { name: "Edit memory" }).click();
  const memory = page.getByRole("spinbutton", { name: "Memory in GB" });
  await memory.fill("3");
  await memory.press("Enter");
  await expect(facts(page)).toContainText("3 GB");
  await expect(bar).toBeVisible();

  await page.getByRole("button", { name: "Discard", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Discard all pending changes?" });
  await expect(dialog).toContainText("Back to how the server started: memory.");
  // Cancelled, nothing changes.
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.resources.memory).toBe("3Gi");

  await page.getByRole("button", { name: "Discard", exact: true }).click();
  await dialog.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toBeHidden();
  await expect(bar).toBeHidden();
  await expect(facts(page)).toContainText("2 GB");
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.resources.memory).toBe("2Gi");
  // Said nowhere else: no toast.
  await expect(page.getByRole("status").filter({ hasText: /discard/i })).toHaveCount(0);

  await page.getByRole("main").getByRole("link", { name: "Settings" }).click();
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("2");
  // In the activity log, as who did it.
  await page.goto(`/o/${slug}/s/hub`);
  await expect(page.getByText("discarded pending changes")).toBeVisible();
});

/** The status of friends/survival, as the controller would say it. */
async function survivalSays(page: Page, status: Record<string, unknown>) {
  await page.route(/\/api\/v1\/orgs\/friends\/servers(\/survival)?$/, async (route) => {
    const answer = await route.fetch();
    const body = await answer.json();
    for (const s of (Array.isArray(body) ? body : [body]) as Server[]) {
      if (s?.name === "survival" && s.status) Object.assign(s.status, status);
    }
    await route.fulfill({ response: answer, json: body });
  });
  await page.route("**/api/v1/events", (route) => route.fulfill({ status: 204 }));
}

test("discard is for admins and up, and only for settings: not for a new picture alone", async ({ page, as }) => {
  const bar = page.getByText("Restart to apply pending changes.");
  const discard = page.getByRole("button", { name: "Discard", exact: true });

  // Settings and the picture: settings go back, the picture still waits.
  await survivalSays(page, { pendingRestart: true, pendingPicture: true, discardable: ["resources", "properties", "jvm"] });
  await as("owner");
  await page.goto("/o/friends/s/survival");
  await expect(bar).toBeVisible();
  await discard.click();
  const dialog = page.getByRole("dialog", { name: "Discard all pending changes?" });
  await expect(dialog).toContainText("Back to how the server started: memory, properties and JVM flags. The picture still waits for a restart.");
  await page.keyboard.press("Escape");

  // An operator restarts it, but does not change its settings.
  await as("operator");
  await page.goto("/o/friends/s/survival");
  await expect(bar).toBeVisible();
  await expect(page.getByRole("button", { name: "Restart now" })).toBeVisible();
  await expect(discard).toHaveCount(0);

  // Only the picture: nothing to put back.
  await page.unrouteAll({ behavior: "ignoreErrors" });
  await survivalSays(page, { pendingRestart: true, pendingPicture: true, discardable: undefined });
  await as("owner");
  await page.goto("/o/friends/s/survival");
  await expect(bar).toBeVisible();
  await expect(discard).toHaveCount(0);
});
