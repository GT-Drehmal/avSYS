import type { Browser, Page } from "@playwright/test";
import { generateKeyPairSync, randomUUID } from "node:crypto";
import { type Api, expect, test, turnOnTwoFactor, watchErrors } from "./panel";

// The setup steps of someone in an organization, at the top of its
// servers: each worked out from what the panel holds, ticked once it is
// done, and the whole list gone for good once all are.

const password = "a fine password";
const headers = { "X-Avsys": "1" };

/** A new person, in an organization of the owner's with this role, signed in in a browser of their own. */
async function newPerson(browser: Browser, baseURL: string, owner: Api, slug: string, role: "viewer" | "operator" | "admin", errors: string[], viewport?: { width: number; height: number }) {
  const invite = await owner.post<{ token: string }>(`/orgs/${slug}/invites`, { role, expiresInHours: 1, maxUses: 1 });
  const context = await browser.newContext({ baseURL, viewport });
  const page = await context.newPage();
  watchErrors(page, errors);
  const res = await page.request.post("/api/v1/auth/register", { headers, data: { username: `u${randomUUID().slice(0, 10)}`, password, invite: invite.token } });
  expect(res.ok(), await res.text()).toBe(true);
  return page;
}

const card = (page: Page) => page.getByRole("region", { name: "Finish setting up" });
const step = (page: Page, key: string) => card(page).locator(`[data-step="${key}"]`);

/** A step shown open, with a button that goes to it. */
async function open(page: Page, key: string) {
  await expect(step(page, key)).not.toHaveAttribute("data-done");
  await expect(step(page, key).getByRole("link")).toHaveCount(1);
}

/** A step shown done: ticked, struck through, with nothing to press. */
async function done(page: Page, key: string) {
  await expect(step(page, key)).toHaveAttribute("data-done", "");
  await expect(step(page, key).getByRole("link")).toHaveCount(0);
  await expect(step(page, key).locator(".line-through")).toBeVisible();
}

/** A public key of its own, as ssh-keygen writes one: no two people may add the same. */
function sshKey() {
  const x = Buffer.from(generateKeyPairSync("ed25519").publicKey.export({ format: "jwk" }).x!, "base64url");
  const part = (b: Buffer) => Buffer.concat([Buffer.from([0, 0, 0, b.length]), b]);
  return `ssh-ed25519 ${Buffer.concat([part(Buffer.from("ssh-ed25519")), part(x)]).toString("base64")} test`;
}

test("an admin's steps are ticked and unticked with what the organization has", async ({ page, as, api, org }) => {
  const owner = api("owner");
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}`);
  await expect(step(page, "server")).toContainText("Make your first server");
  await open(page, "server");
  await expect(step(page, "invite")).toContainText("Invite people");
  await open(page, "invite");
  await expect(card(page).getByRole("button", { name: /Finish setting up/ })).toContainText(/\d of \d/);
  // In a fixed order.
  const keys = await card(page).locator("[data-step]").evaluateAll((rows) => rows.map((r) => r.getAttribute("data-step")));
  expect(keys.slice(0, 2)).toEqual(["server", "invite"]);

  // Invite goes straight to the invite, and once there is one the step is done.
  await step(page, "invite").getByRole("link", { name: "Invite" }).click();
  await expect(page).toHaveURL(`/o/${slug}/members?invite`);
  const dialog = page.getByRole("dialog", { name: "Invite people" });
  await dialog.getByRole("button", { name: /Create/ }).click();
  await page.getByRole("button", { name: "Done" }).click();
  await page.goto(`/o/${slug}`);
  await done(page, "invite");
  // Taken back, the step is undone again.
  const [invite] = await owner.get<{ token: string }[]>(`/orgs/${slug}/invites`);
  const revoked = await page.request.delete(`/api/v1/orgs/${slug}/invites/${invite.token}`, { headers });
  expect(revoked.ok(), await revoked.text()).toBe(true);
  await page.reload();
  await open(page, "invite");

  // So is the first server, once made.
  await step(page, "server").getByRole("link", { name: "Create" }).click();
  await expect(page).toHaveURL(`/o/${slug}/new`);
  await owner.post(`/orgs/${slug}/servers`, {
    name: "first",
    spec: { eula: true, loader: "paper", version: "1.21.4", state: "Stopped", resources: { memory: "2Gi" }, storage: { size: "2Gi" } },
  });
  await page.goto(`/o/${slug}`);
  await expect(page.getByRole("link", { name: /first/ }).first()).toBeVisible();
  await done(page, "server");
});

test("a member sees only their own steps, All set once they are done, and then nothing", async ({ browser, baseURL, api, org, pageErrors }) => {
  // An organization with no servers: what an admin would be asked to make.
  const owner = api("owner");
  const slug = await org([]);
  const page = await newPerson(browser, baseURL!, owner, slug, "viewer", pageErrors);
  await page.goto(`/o/${slug}`);
  await expect(card(page)).toContainText("0 of 1");
  await expect(step(page, "minecraft")).toContainText("Link your Minecraft account");
  await open(page, "minecraft");
  // Two-factor is for those who run things.
  for (const other of ["server", "invite", "two-factor"]) await expect(step(page, other)).toHaveCount(0);

  // It goes straight to its place on the account page.
  await step(page, "minecraft").getByRole("link", { name: "Link" }).click();
  await expect(page).toHaveURL("/account#minecraft");
  await expect(page.locator("#minecraft")).toBeInViewport();
  // An anchor that is not one leaves the page standing.
  await page.goto("/account#%");
  await expect(page.getByRole("heading", { name: "Account", exact: true })).toBeVisible();

  const linked = await page.request.post("/api/v1/me/minecraft-accounts", { headers, data: { name: "Notch" } });
  expect(linked.ok(), await linked.text()).toBe(true);
  // Everything done: All set, this once.
  await page.goto(`/o/${slug}`);
  await expect(card(page)).toContainText("All set");
  await expect(card(page).locator("[data-step]")).toHaveCount(0);
  await page.reload();
  await expect(page.getByText("No servers yet")).toBeVisible();
  await expect(card(page)).toHaveCount(0);

  // A step undone again does not bring it back.
  const me = await (await page.request.get("/api/v1/me")).json();
  const unlinked = await page.request.delete(`/api/v1/me/minecraft-accounts/${me.minecraft.uuid}`, { headers });
  expect(unlinked.ok(), await unlinked.text()).toBe(true);
  await page.reload();
  await expect(page.getByText("No servers yet")).toBeVisible();
  await expect(card(page)).toHaveCount(0);
  await page.context().close();
});

test("someone set up already before they ever saw a step open is shown nothing, and never will be", async ({ browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org([]);
  const page = await newPerson(browser, baseURL!, owner, slug, "viewer", pageErrors);
  const linked = await page.request.post("/api/v1/me/minecraft-accounts", { headers, data: { name: "Notch" } });
  expect(linked.ok(), await linked.text()).toBe(true);
  await page.goto(`/o/${slug}`);
  await expect(page.getByText("No servers yet")).toBeVisible();
  // Its answers are in: nothing, not even All set.
  await expect.poll(() => page.evaluate(() => Object.keys(localStorage).some((k) => k.startsWith("avsys.setup.done.")))).toBe(true);
  await expect(card(page)).toHaveCount(0);
  await expect(page.getByText("All set")).toHaveCount(0);

  // Gone for good: a step undone later does not bring it.
  const me = await (await page.request.get("/api/v1/me")).json();
  const unlinked = await page.request.delete(`/api/v1/me/minecraft-accounts/${me.minecraft.uuid}`, { headers });
  expect(unlinked.ok(), await unlinked.text()).toBe(true);
  await page.reload();
  await expect(page.getByText("No servers yet")).toBeVisible();
  await expect(card(page)).toHaveCount(0);
  await page.context().close();
});

test("two-factor is a step for admins, unless their role has to use it", async ({ page, as, browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org([]);
  const admin = await newPerson(browser, baseURL!, owner, slug, "admin", pageErrors);
  await admin.goto(`/o/${slug}`);
  await open(admin, "two-factor");
  await step(admin, "two-factor").getByRole("link", { name: "Turn on" }).click();
  await expect(admin).toHaveURL("/account#two-factor");
  await expect(admin.locator("#two-factor")).toBeInViewport();
  await turnOnTwoFactor(admin.request, baseURL!, password);
  await admin.goto(`/o/${slug}`);
  await done(admin, "two-factor");
  await admin.context().close();

  // Where it is required, it is set up before anything else: no step.
  await as("owner");
  await page.route("**/api/v1/me", async (route) => route.fulfill({ json: { ...(await (await route.fetch()).json()), twoFactor: false, twoFactorRequired: true, mustSetUpTwoFactor: false } }));
  await page.goto(`/o/${slug}`);
  await expect(step(page, "server")).toBeVisible();
  await expect(step(page, "two-factor")).toHaveCount(0);
});

test("an SSH key is a step only for someone who has opened a terminal", async ({ browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org(["box"]);
  const page = await newPerson(browser, baseURL!, owner, slug, "operator", pageErrors);
  await page.goto(`/o/${slug}`);
  await expect(step(page, "minecraft")).toBeVisible();
  await expect(step(page, "ssh-key")).toHaveCount(0);
  // An operator is not asked to do what admins do.
  for (const admin of ["server", "invite", "two-factor"]) await expect(step(page, admin)).toHaveCount(0);

  await page.goto(`/o/${slug}/s/box/terminal`);
  // Nothing runs here, so the shell closes as soon as it is opened.
  await expect(page.getByRole("button", { name: "Reconnect" })).toBeVisible();
  await page.goto(`/o/${slug}`);
  await expect(card(page)).toContainText("0 of 2");
  await step(page, "ssh-key").getByRole("link", { name: "Add key" }).click();
  await expect(page).toHaveURL("/account#ssh-keys");
  await expect(page.locator("#ssh-keys")).toBeInViewport();
  const added = await page.request.post("/api/v1/me/ssh-keys", { headers, data: { name: "laptop", publicKey: sshKey() } });
  expect(added.ok(), await added.text()).toBe(true);
  await page.goto(`/o/${slug}`);
  await open(page, "minecraft");
  await done(page, "ssh-key");
  await expect(card(page)).toContainText("1 of 2");
  await page.context().close();
});

test("folded, the steps stay folded to their heading", async ({ browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org([]);
  const page = await newPerson(browser, baseURL!, owner, slug, "viewer", pageErrors);
  await page.goto(`/o/${slug}`);
  const heading = card(page).getByRole("button", { name: /Finish setting up/ });
  await expect(heading).toHaveAttribute("aria-expanded", "true");
  await heading.click();
  await expect(heading).toHaveAttribute("aria-expanded", "false");
  await expect(card(page).locator("[data-step]")).toHaveCount(0);
  await expect(card(page)).toContainText("0 of 1");
  await page.reload();
  await expect(heading).toHaveAttribute("aria-expanded", "false");
  await expect(card(page).locator("[data-step]")).toHaveCount(0);
  await heading.click();
  await expect(step(page, "minecraft")).toBeVisible();
  await page.reload();
  await expect(step(page, "minecraft")).toBeVisible();
  await page.context().close();
});

test("hidden, the steps stay hidden until Help brings them back", async ({ browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org([]);
  const page = await newPerson(browser, baseURL!, owner, slug, "viewer", pageErrors);
  await page.goto(`/o/${slug}`);
  // Help is the guide alone while the steps are shown.
  await expect(page.getByRole("link", { name: "Help" })).toHaveAttribute("target", "_blank");
  await card(page).getByRole("button", { name: "Hide" }).click();
  await expect(card(page)).toHaveCount(0);
  await page.reload();
  await expect(page.getByText("No servers yet")).toBeVisible();
  await expect(card(page)).toHaveCount(0);

  // Hidden in this organization only.
  const other = await org([]);
  await owner.post(`/orgs/${other}/invites`, { role: "viewer", expiresInHours: 1, maxUses: 1 }).then((i: { token: string }) =>
    page.request.post(`/api/v1/invites/${i.token}/accept`, { headers }),
  );
  await page.goto(`/o/${other}`);
  await expect(step(page, "minecraft")).toBeVisible();

  await page.goto(`/o/${slug}/members`);
  const help = page.getByRole("button", { name: "Help" });
  // Measured before it opens: an open menu hides the rest of the page from roles.
  const helpBox = (await help.boundingBox())!;
  await help.click();
  // It opens up, not over the account menu below it.
  const menu = page.getByRole("menu");
  await expect(menu).toBeVisible();
  const menuBox = (await menu.boundingBox())!;
  expect(menuBox.y).toBeLessThan(helpBox.y);
  expect(menuBox.y + menuBox.height).toBeLessThanOrEqual(helpBox.y);
  // Whole on a short window, and on a phone, where Help is at the top and it opens down.
  for (const size of [{ width: 1280, height: 420 }, { width: 390, height: 844 }]) {
    await page.keyboard.press("Escape");
    await page.setViewportSize(size);
    await help.click();
    await expect(page.getByRole("menuitem", { name: "Setup steps" })).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole("menuitem", { name: "User guide" })).toBeInViewport({ ratio: 1 });
  }
  await page.getByRole("menuitem", { name: "Setup steps" }).click();
  await expect(page).toHaveURL(`/o/${slug}`);
  await expect(step(page, "minecraft")).toBeVisible();
  await page.reload();
  await expect(step(page, "minecraft")).toBeVisible();
  await expect(page.getByRole("link", { name: "Help" })).toBeVisible();
  await page.context().close();
});

test("the steps fit on a phone, each row short", async ({ browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org([]);
  const page = await newPerson(browser, baseURL!, owner, slug, "admin", pageErrors, { width: 390, height: 844 });
  await page.goto(`/o/${slug}`);
  await expect(step(page, "two-factor")).toBeVisible();
  for (const row of await card(page).locator("[data-step]").all()) {
    const box = (await row.boundingBox())!;
    expect(box.height).toBeLessThanOrEqual(32);
    expect(box.x + box.width).toBeLessThanOrEqual(390);
  }
  for (const key of ["server", "minecraft", "two-factor"]) {
    const box = (await step(page, key).getByRole("link").boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(390);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.context().close();
});
