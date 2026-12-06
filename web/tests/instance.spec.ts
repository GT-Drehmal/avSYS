import type { Page } from "@playwright/test";
import { expect, noTwoFactor, test } from "./panel";

// Instance settings: what the panel's administrator sets for the whole
// panel. What each part does is tested where it is (release.spec.ts,
// security.spec.ts, curseforge.spec.ts); here, the page itself.

test("the administrator opens Instance settings from the menu, with updates, sign-in, users, deleted snapshots, storage, CurseForge and the accent", async ({ page, as }) => {
  await as("owner");
  await page.goto("/o/friends");
  await page.getByRole("button", { name: /owner/ }).click();
  await page.getByRole("menuitem", { name: "Instance settings" }).click();
  await expect(page).toHaveURL(/\/settings$/);
  await expect(page.getByRole("heading", { name: "Instance settings" })).toBeVisible();
  await expect(page.locator("main").getByRole("heading", { level: 2 })).toHaveText(["Updates", "Sign-in", "Users", "Deleted snapshots", "Storage", "CurseForge", "Accent"]);
  // How long a deleted snapshot is kept, for every organization: a week unless changed.
  await expect(page.getByRole("region", { name: "Deleted snapshots" }).getByRole("button", { name: "Keep deleted snapshots for" })).toHaveText("7 days");

  await expect(page.getByRole("region", { name: "Updates" })).toContainText("This is avSYS v0.1.0.");
  await expect(page.getByRole("switch", { name: "Install fixes by itself" })).toBeVisible();

  // How people sign in is as the install has it: shown, not changed here.
  const signIn = page.getByRole("region", { name: "Sign-in" });
  await expect(signIn).toContainText("Set when avSYS is installed.");
  await expect(signIn.getByRole("definition")).toHaveText(["On", "Test ID", "By invite"]);
  // The test panel has nobody having to use two-factor.
  await expect(signIn.getByRole("button", { name: "Require two-factor for" })).toHaveText("Nobody");

  await expect(page.getByRole("region", { name: "CurseForge" }).getByLabel("API key")).toBeVisible();
});

test("with passwords off, who has to use two-factor is still chosen", async ({ page, as }) => {
  await as("owner");
  await page.route("**/api/v1/meta", async (route) => {
    const meta = await (await route.fetch()).json();
    await route.fulfill({ json: { ...meta, passwords: false, allowSignups: true } });
  });
  await page.goto("/settings");
  const signIn = page.getByRole("region", { name: "Sign-in" });
  await expect(signIn.getByRole("definition")).toHaveText(["Off", "Test ID", "Anyone can sign up"]);
  await expect(signIn.getByRole("button", { name: "Require two-factor for" })).toBeVisible();
});

test("nobody else is offered Instance settings, and the page is for admins only", async ({ page, as }) => {
  for (const who of ["admin", "viewer"] as const) {
    await as(who);
    await page.goto("/o/friends");
    await page.getByRole("button", { name: new RegExp(who) }).click();
    await expect(page.getByRole("menuitem", { name: "Account" })).toBeVisible();
    await expect(page.getByRole("menuitem", { name: "Instance settings" })).toHaveCount(0);
    await page.keyboard.press("Escape");

    await page.goto("/settings");
    await expect(page.getByText("Admins only")).toBeVisible();
    await expect(page.locator("main").getByRole("region")).toHaveCount(0);
    await expect(page.locator("main").getByRole("switch")).toHaveCount(0);
  }
});

test("the panel's settings are for its administrator alone", async ({ api }) => {
  expect((await api("owner").get("/panel")).panel).toMatchObject({ version: "v0.1.0" });
  for (const who of ["admin", "viewer"] as const) {
    await expect(api(who).get("/panel")).rejects.toThrow(/403/);
  }
  // The nodes no longer carry them.
  const nodes = await api("owner").get("/nodes");
  expect(nodes.panel).toBeUndefined();
  expect(nodes.update).toBeUndefined();
});

const password = "a password long enough";

/** Makes the first account on a fresh panel, its administrator, signed in on page, with an organization. */
async function founder(page: Page, url: string) {
  const headers = { "X-Avsys": "1" };
  const res = await page.request.post(`${url}/api/v1/auth/register`, { headers, data: { username: "founder", password } });
  expect(res.ok(), await res.text()).toBe(true);
  await noTwoFactor(page.request, url, password);
  expect((await page.request.post(`${url}/api/v1/orgs`, { headers, data: { name: "Home", slug: "home" } })).ok()).toBe(true);
}

// On a panel of its own: the class is the whole panel's, and would reach
// the servers other tests make.
test("new servers are made on the storage class picked, and servers made before keep theirs", async ({ page, freshPanel }) => {
  const url = await freshPanel();
  await founder(page, url);
  const headers = { "X-Avsys": "1" };
  const make = async (name: string) => {
    const res = await page.request.post(`${url}/api/v1/orgs/home/servers`, { headers, data: { name, spec: { eula: true, loader: "paper", version: "1.21.4", state: "Stopped" } } });
    expect(res.ok(), await res.text()).toBe(true);
    return (await res.json()).spec.storage.storageClassName as string | undefined;
  };
  expect(await make("before")).toBeUndefined();

  await page.goto(`${url}/settings`);
  const storage = page.getByRole("region", { name: "Storage" });
  const pick = storage.getByRole("button", { name: "Storage class for new servers" });
  await expect(pick).toHaveText("Cluster default");
  await pick.click();
  const menu = page.getByRole("menu");
  // The cluster's classes, its default said.
  await expect(menu.getByRole("menuitemradio")).toHaveText([/^Cluster default/, /^local-path/, /^pool/]);
  await expect(menu.getByRole("menuitemradio", { name: "Cluster default" })).toHaveAccessibleDescription("Now local-path.");
  await expect(menu.getByRole("menuitemradio", { name: "local-path" })).toHaveAccessibleDescription("rancher.io/local-path. The cluster default.");
  const saved = page.waitForResponse((r) => r.url().endsWith("/api/v1/panel") && r.request().method() === "PATCH" && r.ok());
  await menu.getByRole("menuitemradio", { name: "pool" }).click();
  await saved;
  await expect(pick).toHaveText("pool");
  await page.reload();
  await expect(pick).toHaveText("pool");

  // A class the cluster does not have is refused.
  const bad = await page.request.patch(`${url}/api/v1/panel`, { headers, data: { storageClass: "nope" } });
  expect(bad.status()).toBe(400);
  expect((await bad.json()).message).toBe("The cluster has no storage class named nope.");

  expect(await make("after")).toBe("pool");
  // Each server's settings say which class it is on.
  await page.goto(`${url}/o/home/s/after/settings`);
  await expect(page.getByText("Storage class: pool")).toBeVisible();
  await page.goto(`${url}/o/home/s/before/settings`);
  await expect(page.getByText("Storage class: cluster default")).toBeVisible();

  // Back to the cluster's default.
  await page.goto(`${url}/settings`);
  await pick.click();
  await page.getByRole("menu").getByRole("menuitemradio", { name: "Cluster default" }).click();
  await expect(pick).toHaveText("Cluster default");
  await expect.poll(async () => (await (await page.request.get(`${url}/api/v1/panel`)).json()).panel.storageClass).toBe("");
  expect(await make("later")).toBeUndefined();
});
