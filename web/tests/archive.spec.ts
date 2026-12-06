import type { APIRequestContext } from "@playwright/test";
import { expect, test } from "./panel";

// Archiving: a server put away is stopped, listed apart, and nothing starts
// it until it is unarchived. One whose space was freed comes back from its
// newest snapshot, which the confirmation names. Worlds and templates are
// archived too, and left out of what the New server form offers.
//
// Nothing runs here, so the test panel marks a server archived as the
// controller would leave it (POST /uitest/archived), and the archive and
// unarchive that need a cluster are answered for it.

const archived = async (request: APIRequestContext, org: string, server: string, how: "kept" | "freed") => {
  const res = await request.post(`/uitest/archived?org=${org}&server=${server}&how=${how}`);
  expect(res.ok()).toBe(true);
};

test("a server is archived from its row's menu, freeing its space, and comes back from its newest snapshot", async ({ page, as, org, request, api }) => {
  const slug = await org(["lobby", "arena", "old"]);
  const sent: { path: string; body: unknown }[] = [];
  await page.route(new RegExp(`/api/v1/orgs/${slug}/servers/old/(un)?archive$`), async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    sent.push({ path: path.slice(path.lastIndexOf("/") + 1), body: req.postDataJSON() });
    return route.fulfill({ status: 202, json: { kind: "archive", org: slug, server: "old", stage: "Stopping the server", percent: 0, startedAt: new Date().toISOString() } });
  });
  await as("owner");
  await page.goto(`/o/${slug}`);
  const rows = page.getByRole("listitem").filter({ has: page.getByRole("link") });
  await expect(rows).toHaveCount(3);
  // Nothing is archived: there is nothing to switch to.
  await expect(page.getByRole("button", { name: /^Archived/ })).toHaveCount(0);

  await page.getByRole("button", { name: "More for old" }).click();
  await page.getByRole("menuitem", { name: "Archive" }).click();
  const dialog = page.getByRole("dialog", { name: "Archive old?" });
  await expect(dialog).toContainText("can't be started or woken by joining");
  await expect(dialog).toContainText("Its files are kept. Unarchiving takes a moment.");
  await dialog.getByText("Archive and free space").click();
  await expect(dialog).toContainText("Unarchiving puts back its newest snapshot");
  await dialog.getByRole("button", { name: "Archive", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(sent).toEqual([{ path: "archive", body: { free: true } }]);

  // As the archive leaves it: out of the list, under Archived.
  await archived(request, slug, "old", "freed");
  await page.reload();
  await expect(rows).toHaveCount(2);
  const switchTo = page.getByRole("button", { name: /^Archived/ });
  await expect(switchTo).toContainText("1");
  await switchTo.click();
  await expect(page).toHaveURL(/archived=1/);
  await expect(rows).toHaveCount(1);
  const row = rows.first();
  await expect(row).toContainText("Archived");
  await expect(row.getByRole("button", { name: "Start" })).toHaveCount(0);

  // Back from the newest of its snapshots, which it says it is.
  const ids = (await (await request.post(`/uitest/snapshots?org=${slug}&server=old&count=2`)).json()).ids as string[];
  const { snapshots } = await api("owner").get<{ snapshots: { id: string; time: string }[] }>(`/orgs/${slug}/servers/old/snapshots`);
  const newest = [...snapshots].sort((a, b) => Date.parse(b.time) - Date.parse(a.time))[0];
  expect(ids).toContain(newest.id);
  await row.getByRole("button", { name: "Unarchive" }).click();
  const back = page.getByRole("dialog", { name: "Unarchive old?" });
  await expect(back).toContainText("newest snapshot, from");
  await expect(back).toContainText("This takes a few minutes.");
  await back.getByRole("button", { name: "Unarchive from this snapshot" }).click();
  await expect(back).toHaveCount(0);
  expect(sent.at(-1)).toEqual({ path: "unarchive", body: { snapshot: newest.id } });
});

test("an archived server is not started, and one that kept its files is unarchived at once", async ({ page, as, org, request, api }) => {
  const slug = await org(["camp"]);
  await archived(request, slug, "camp", "kept");
  await expect(api("owner").post(`/orgs/${slug}/servers/camp/start`)).rejects.toThrow(/409.*archived/);
  await as("owner");
  await page.goto(`/o/${slug}`);
  await expect(page.getByText("Every server is archived.")).toBeVisible();

  await page.goto(`/o/${slug}/s/camp`);
  await expect(page.getByText("Archived. Its files are kept.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Snapshot" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Duplicate" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Start" })).toHaveCount(0);
  await page.getByRole("button", { name: "Unarchive" }).click();
  const dialog = page.getByRole("dialog", { name: "Unarchive camp?" });
  await expect(dialog).toContainText("It comes back stopped, with its files as they were.");
  await dialog.getByRole("button", { name: "Unarchive" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Start" })).toBeVisible();
  expect((await api("owner").get(`/orgs/${slug}/servers/camp`)).archived).toBeUndefined();
  await page.goto(`/o/${slug}`);
  await expect(page.getByRole("listitem").filter({ has: page.getByRole("link", { name: /camp/ }) })).toBeVisible();
  await expect(page.getByRole("button", { name: /^Archived/ })).toHaveCount(0);
});

test("the server's Settings archive it, and deleting an archived one takes no final snapshot", async ({ page, as, org, request }) => {
  const slug = await org(["fair"]);
  let asked: unknown;
  await page.route(new RegExp(`/api/v1/orgs/${slug}/servers/fair/archive$`), async (route) => {
    asked = route.request().postDataJSON();
    return route.fulfill({ status: 202, json: { kind: "archive", org: slug, server: "fair", stage: "Stopping the server", percent: 0, startedAt: new Date().toISOString() } });
  });
  await as("owner");
  await page.goto(`/o/${slug}/s/fair/settings`);
  await page.getByRole("button", { name: "Archive fair" }).click();
  const dialog = page.getByRole("dialog", { name: "Archive fair?" });
  await dialog.getByRole("button", { name: "Archive", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(asked).toEqual({ free: false });

  await archived(request, slug, "fair", "kept");
  await page.reload();
  await expect(page.getByRole("button", { name: "Unarchive" }).first()).toBeVisible();
  await page.getByRole("button", { name: "Delete fair" }).click();
  const del = page.getByRole("dialog", { name: "Delete fair?" });
  await expect(del).toContainText("Its snapshots stay");
  await expect(del.getByText("Take a final snapshot")).toHaveCount(0);
});

test("templates are archived and listed apart, and the New server form shows them only when asked", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const owner = api("owner");
  const spec = { loader: "paper", version: "1.21.4", resources: { memory: "2Gi" }, storage: { size: "2Gi" } };
  for (const name of ["Halloween", "Lobby", "Easter"]) await owner.post(`/orgs/${slug}/templates`, { name, spec });
  await as("owner");
  await page.goto(`/o/${slug}/templates`);
  const items = page.getByRole("list", { name: "Templates" }).getByRole("listitem");
  await expect(items).toHaveCount(3);

  await page.getByRole("button", { name: "Actions for Halloween" }).click();
  await page.getByRole("menuitem", { name: "Archive" }).click();
  await expect(page.getByText("Archived Halloween")).toBeVisible();
  await expect(items).toHaveCount(2);
  // Several at once.
  await page.getByRole("checkbox", { name: "Select Easter" }).check();
  await page.getByRole("region", { name: "Selection" }).getByRole("button", { name: "Archive" }).click();
  await expect(items).toHaveCount(1);
  await page.getByRole("button", { name: /^Archived/ }).click();
  await expect(items).toHaveCount(2);
  const listed = await owner.get<{ name: string; archivedAt?: string }[]>(`/orgs/${slug}/templates`);
  expect(listed.filter((t) => t.archivedAt).map((t) => t.name)).toEqual(["Easter", "Halloween"]);

  // Out of the New server form's choices, but there when asked for.
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "Start from" }).getByRole("button", { name: "Template", exact: true }).click();
  const choices = page.getByRole("list", { name: "Templates" }).getByRole("button");
  await expect(choices).toHaveCount(1);
  await page.getByLabel("Show archived (2)").check();
  await expect(choices).toHaveCount(3);
  await expect(choices.filter({ hasText: "Halloween" })).toContainText("archived");

  // Taken out again from the Archived list.
  await page.goto(`/o/${slug}/templates?archived=1`);
  await page.getByRole("button", { name: "Actions for Halloween" }).click();
  await page.getByRole("menuitem", { name: "Unarchive" }).click();
  await expect(items).toHaveCount(1);
  await expect.poll(async () => (await owner.get<{ name: string; archivedAt?: string }[]>(`/orgs/${slug}/templates`)).find((t) => t.name === "Halloween")?.archivedAt).toBeUndefined();
});

test("library worlds are archived from their menu, and the world picker leaves them out", async ({ page, as, org }) => {
  const slug = await org([]);
  const world = (id: string, name: string, archivedAt?: string) => ({ id, name, group: "", archivedAt, description: "", createdBy: "owner", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), root: "world", version: "1.21.4", size: 1 << 20, source: "upload", ready: true });
  const worlds = [world("w1", "Atlantis"), world("w2", "Castle", new Date().toISOString())];
  const patches: { path: string; body: unknown }[] = [];
  // The library needs snapshots: the panel's answers stand in.
  await page.route(new RegExp(`/api/v1/orgs/${slug}/worlds(/.*)?$`), async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname.replace(`/api/v1/orgs/${slug}`, "");
    if (req.method() === "GET" && path === "/worlds") return route.fulfill({ json: worlds });
    if (req.method() === "GET") return route.fulfill({ status: 404, json: { code: "not_found", message: "No picture." } });
    const body = req.postDataJSON();
    patches.push({ path, body });
    const w = worlds.find((x) => path.endsWith(x.id))!;
    if (body.archived !== undefined) w.archivedAt = body.archived ? new Date().toISOString() : undefined;
    return route.fulfill({ json: w });
  });
  await as("owner");
  await page.goto(`/o/${slug}/worlds`);
  const items = page.getByRole("list", { name: "Worlds" }).getByRole("listitem");
  await expect(items).toHaveCount(1);
  await page.getByRole("button", { name: "Actions for Atlantis" }).click();
  await page.getByRole("menuitem", { name: "Archive" }).click();
  await expect(page.getByText("Every world is archived.")).toBeVisible();
  expect(patches).toEqual([{ path: "/worlds/w1", body: { archived: true } }]);
  await page.getByRole("button", { name: /^Archived/ }).click();
  await expect(items).toHaveCount(2);

  // The New server form's world choice offers neither until asked.
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "World", exact: true }).getByRole("button", { name: "Library world" }).click();
  const choices = page.getByRole("list", { name: "Worlds" }).getByRole("button");
  await expect(choices).toHaveCount(0);
  await page.getByLabel("Show archived (2)").check();
  await expect(choices).toHaveCount(2);
});
