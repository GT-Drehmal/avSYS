import type { APIRequestContext, Browser } from "@playwright/test";
import { randomUUID } from "node:crypto";
import { type Api, expect, test, watchErrors } from "./panel";

// Deleting accounts, of people made for each test, so that no other test
// loses anyone it uses.

const password = "a fine password";

/** A new person, in an organization of the owner's with this role, signed in in a browser of their own. */
async function newPerson(browser: Browser, baseURL: string, owner: Api, slug: string, role: "viewer" | "owner" = "viewer") {
  const invite = await owner.post<{ token: string }>(`/orgs/${slug}/invites`, { role, expiresInHours: 1, maxUses: 1 });
  const username = `u${randomUUID().slice(0, 10)}`;
  const context = await browser.newContext({ baseURL });
  const page = await context.newPage();
  const res = await page.request.post("/api/v1/auth/register", { headers: { "X-Avsys": "1" }, data: { username, password, invite: invite.token } });
  expect(res.ok(), await res.text()).toBe(true);
  return { username, page, context };
}

const signedIn = async (request: APIRequestContext) => (await request.get("/api/v1/me")).ok();

test("the panel's administrator deletes someone's account", async ({ page, browser, baseURL, as, api, org }) => {
  const owner = api("owner");
  const slug = await org([]);
  const them = await newPerson(browser, baseURL!, owner, slug);
  // Someone who owns an organization alone is not deleted: they hand it over first.
  const sole = await newPerson(browser, baseURL!, owner, await org([]), "owner");
  const ownerID = (await owner.get<{ user: { id: string } }>("/me")).user.id;
  const soleOrg = (await sole.page.request.get("/api/v1/me").then((r) => r.json())).orgs[0].slug as string;
  const left = await sole.page.request.delete(`/api/v1/orgs/${soleOrg}/members/${ownerID}`, { headers: { "X-Avsys": "1" } });
  expect(left.ok(), await left.text()).toBe(true);

  await as("owner");
  await page.goto("/settings");
  const users = page.getByRole("region", { name: "Users" });
  // Not their own: that is from Account.
  await users.getByLabel("Search users").fill("owner");
  await expect(users.getByRole("listitem").filter({ hasText: "you" })).toBeVisible();
  await expect(users.getByRole("button", { name: "Delete owner" })).toHaveCount(0);

  await users.getByLabel("Search users").fill(sole.username);
  await users.getByRole("button", { name: `Delete ${sole.username}` }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete account" }).click();
  await expect(page.getByText(/They are the only owner of Test .*\. Make someone else an owner first\./)).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  expect(await signedIn(sole.page.request)).toBe(true);

  await users.getByLabel("Search users").fill(them.username);
  const row = users.getByRole("listitem").filter({ hasText: them.username });
  await expect(row).toContainText(`Test ${slug} (viewer)`);
  await row.getByRole("button", { name: `Delete ${them.username}` }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: `Delete ${them.username}?` })).toBeVisible();
  await expect(dialog).toContainText("The activity log keeps their name");
  await dialog.getByRole("button", { name: "Delete account" }).click();
  await expect(dialog).toBeHidden();
  await expect(users.getByText("No users match.")).toBeVisible();

  // Signed out at once, and out of the organization.
  expect(await signedIn(them.page.request)).toBe(false);
  const members = await owner.get<{ username: string }[]>(`/orgs/${slug}/members`);
  expect(members.map((m) => m.username)).not.toContain(them.username);
  await them.context.close();
  await sole.context.close();
});

test("someone deletes their own account with their password", async ({ page, browser, baseURL, as, api, org }) => {
  const owner = api("owner");
  const slug = await org([]);
  const them = await newPerson(browser, baseURL!, owner, slug);
  const errors: string[] = [];
  watchErrors(them.page, errors);
  await them.page.goto("/account");
  const section = them.page.locator("section").filter({ has: them.page.getByRole("heading", { name: "Delete account" }) });
  await section.getByRole("button", { name: "Delete account" }).click();
  const dialog = them.page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Delete your account?" })).toBeVisible();
  await dialog.getByLabel("Password").fill("not it");
  await dialog.getByRole("button", { name: "Delete account" }).click();
  await expect(them.page.getByText("The current password is wrong.")).toBeVisible();
  expect(await signedIn(them.page.request)).toBe(true);

  await dialog.getByLabel("Password").fill(password);
  await dialog.getByRole("button", { name: "Delete account" }).click();
  await expect(them.page).toHaveURL(/\/login$/);
  expect(await signedIn(them.page.request)).toBe(false);
  const members = await owner.get<{ username: string }[]>(`/orgs/${slug}/members`);
  expect(members.map((m) => m.username)).not.toContain(them.username);
  expect(errors).toEqual([]);
  await them.context.close();

  // The panel's administrator cannot: the panel needs them.
  await as("owner");
  await page.goto("/account");
  await expect(page.locator("section").filter({ has: page.getByRole("heading", { name: "Delete account" }) }).getByRole("button", { name: "Delete account" })).toBeDisabled();
});
