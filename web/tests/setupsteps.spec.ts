import type { Browser, Page } from "@playwright/test";
import { generateKeyPairSync, randomUUID } from "node:crypto";
import { type Api, expect, test, turnOnTwoFactor, watchErrors } from "./panel";

// The setup steps someone has left, at the top of an organization's
// servers: each worked out from what the panel holds, each gone once it is
// done, and the whole list gone for good once all are.

const password = "a fine password";
const headers = { "X-Avsys": "1" };

/** A new person, in an organization of the owner's with this role, signed in in a browser of their own. */
async function newPerson(browser: Browser, baseURL: string, owner: Api, slug: string, role: "viewer" | "operator", errors: string[], viewport?: { width: number; height: number }) {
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

/** A public key of its own, as ssh-keygen writes one: no two people may add the same. */
function sshKey() {
  const x = Buffer.from(generateKeyPairSync("ed25519").publicKey.export({ format: "jwk" }).x!, "base64url");
  const part = (b: Buffer) => Buffer.concat([Buffer.from([0, 0, 0, b.length]), b]);
  return `ssh-ed25519 ${Buffer.concat([part(Buffer.from("ssh-ed25519")), part(x)]).toString("base64")} test`;
}

test("an admin's steps come and go with what the organization has", async ({ page, as, api, org }) => {
  const owner = api("owner");
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}`);
  await expect(step(page, "server")).toContainText("Make your first server");
  await expect(step(page, "invite")).toContainText("Invite people");
  // Daily snapshots are on in a new organization.
  await expect(step(page, "snapshots")).toHaveCount(0);

  // Turned off, they are a step; turned on, it is gone.
  const policy = await owner.get(`/orgs/${slug}/backup-policy`);
  await owner.put(`/orgs/${slug}/backup-policy`, { ...policy, enabled: false });
  await page.reload();
  await step(page, "snapshots").getByRole("link", { name: "Set up" }).click();
  await expect(page).toHaveURL(`/o/${slug}/backups#schedule`);
  await expect(page.locator("#schedule")).toBeInViewport();
  await page.getByText("Daily snapshots").click();
  await expect.poll(async () => (await owner.get(`/orgs/${slug}/backup-policy`)).enabled).toBe(true);
  await page.goto(`/o/${slug}`);
  await expect(step(page, "server")).toBeVisible();
  await expect(step(page, "snapshots")).toHaveCount(0);

  // Invite goes straight to the invite, and once there is one the step is gone.
  await step(page, "invite").getByRole("link", { name: "Invite" }).click();
  await expect(page).toHaveURL(`/o/${slug}/members?invite`);
  const dialog = page.getByRole("dialog", { name: "Invite people" });
  await dialog.getByRole("button", { name: /Create/ }).click();
  await page.getByRole("button", { name: "Done" }).click();
  await page.goto(`/o/${slug}`);
  await expect(step(page, "server")).toBeVisible();
  await expect(step(page, "invite")).toHaveCount(0);

  // So is the first server, once made.
  await step(page, "server").getByRole("link", { name: "Create" }).click();
  await expect(page).toHaveURL(`/o/${slug}/new`);
  await owner.post(`/orgs/${slug}/servers`, {
    name: "first",
    spec: { eula: true, loader: "paper", version: "1.21.4", state: "Stopped", resources: { memory: "2Gi" }, storage: { size: "2Gi" } },
  });
  await page.goto(`/o/${slug}`);
  await expect(page.getByRole("link", { name: /first/ }).first()).toBeVisible();
  await expect(step(page, "server")).toHaveCount(0);
});

test("a member sees only their own steps, and once all are done the list is gone for good", async ({ browser, baseURL, api, org, pageErrors }) => {
  // An organization with no servers and no daily snapshots: what an admin would be asked to do.
  const owner = api("owner");
  const slug = await org([]);
  await owner.put(`/orgs/${slug}/backup-policy`, { ...(await owner.get(`/orgs/${slug}/backup-policy`)), enabled: false });
  const page = await newPerson(browser, baseURL!, owner, slug, "viewer", pageErrors);
  await page.goto(`/o/${slug}`);
  await expect(card(page)).toContainText("2 left");
  await expect(step(page, "minecraft")).toContainText("Link your Minecraft account");
  await expect(step(page, "two-factor")).toContainText("Turn on two-factor");
  for (const admin of ["server", "invite", "snapshots"]) await expect(step(page, admin)).toHaveCount(0);

  // Each goes straight to its place on the account page.
  await step(page, "minecraft").getByRole("link", { name: "Link" }).click();
  await expect(page).toHaveURL("/account#minecraft");
  await expect(page.locator("#minecraft")).toBeInViewport();
  const linked = await page.request.post("/api/v1/me/minecraft-accounts", { headers, data: { name: "Notch" } });
  expect(linked.ok(), await linked.text()).toBe(true);
  await page.goto(`/o/${slug}`);
  await expect(card(page)).toContainText("1 left");
  await expect(step(page, "minecraft")).toHaveCount(0);

  await step(page, "two-factor").getByRole("link", { name: "Turn on" }).click();
  await expect(page).toHaveURL("/account#two-factor");
  await expect(page.locator("#two-factor")).toBeInViewport();
  await turnOnTwoFactor(page.request, baseURL!, password);
  await page.goto(`/o/${slug}`);
  await expect(page.getByText("No servers yet")).toBeVisible();
  await expect(card(page)).toHaveCount(0);

  // A step undone again does not bring it back.
  const me = await (await page.request.get("/api/v1/me")).json();
  const unlinked = await page.request.delete(`/api/v1/me/minecraft-accounts/${me.minecraft.uuid}`, { headers });
  expect(unlinked.ok(), await unlinked.text()).toBe(true);
  await page.reload();
  await expect(page.getByText("No servers yet")).toBeVisible();
  await expect(card(page)).toHaveCount(0);

  // An anchor that is not one leaves the page standing.
  await page.goto("/account#%");
  await expect(page.getByRole("heading", { name: "Account", exact: true })).toBeVisible();
  await page.context().close();
});

test("two-factor is no step where everyone like them has to use it", async ({ page, as, org }) => {
  const slug = await org([]);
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
  for (const admin of ["server", "invite", "snapshots"]) await expect(step(page, admin)).toHaveCount(0);

  await page.goto(`/o/${slug}/s/box/terminal`);
  // Nothing runs here, so the shell closes as soon as it is opened.
  await expect(page.getByRole("button", { name: "Reconnect" })).toBeVisible();
  await page.goto(`/o/${slug}`);
  await step(page, "ssh-key").getByRole("link", { name: "Add key" }).click();
  await expect(page).toHaveURL("/account#ssh-keys");
  await expect(page.locator("#ssh-keys")).toBeInViewport();
  const added = await page.request.post("/api/v1/me/ssh-keys", { headers, data: { name: "laptop", publicKey: sshKey() } });
  expect(added.ok(), await added.text()).toBe(true);
  await page.goto(`/o/${slug}`);
  await expect(step(page, "minecraft")).toBeVisible();
  await expect(step(page, "ssh-key")).toHaveCount(0);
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
  await page.getByRole("button", { name: "Help" }).click();
  await page.getByRole("menuitem", { name: "Setup steps" }).click();
  await expect(page).toHaveURL(`/o/${slug}`);
  await expect(step(page, "minecraft")).toBeVisible();
  await page.reload();
  await expect(step(page, "minecraft")).toBeVisible();
  await expect(page.getByRole("link", { name: "Help" })).toBeVisible();
  await page.context().close();
});

test("the steps fit on a phone", async ({ browser, baseURL, api, org, pageErrors }) => {
  const owner = api("owner");
  const slug = await org([]);
  const page = await newPerson(browser, baseURL!, owner, slug, "viewer", pageErrors, { width: 390, height: 844 });
  await page.goto(`/o/${slug}`);
  await expect(step(page, "two-factor")).toBeVisible();
  for (const key of ["minecraft", "two-factor"]) {
    const box = (await step(page, key).getByRole("link").boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(390);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.context().close();
});
