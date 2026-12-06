import { expect, test } from "./panel";

// Groups: one set for an organization's servers, worlds and templates, made
// by its admins. Lists are shown in them, folded, filtered by them, and
// things are moved between them one at a time or several at once.

test("groups are made in organization settings, and the servers list shows its servers in them", async ({ page, as, org, api }) => {
  const slug = await org(["lobby", "arena", "halloween", "easter"]);
  await as("owner");
  await page.goto(`/o/${slug}/settings`);
  const groups = page.getByRole("region", { name: "Groups" });
  await groups.getByRole("button", { name: "New group" }).click();
  let dialog = page.getByRole("dialog", { name: "New group" });
  await dialog.getByLabel("Name").fill("Events");
  await dialog.getByRole("radio", { name: "Gold" }).click();
  await dialog.getByRole("button", { name: "Make group" }).click();
  await expect(groups.getByRole("listitem", { name: "Events" })).toBeVisible();
  await groups.getByRole("button", { name: "New group" }).click();
  dialog = page.getByRole("dialog", { name: "New group" });
  await dialog.getByLabel("Name").fill("events");
  await dialog.getByRole("button", { name: "Make group" }).click();
  // Names are the organization's own, whatever their case.
  await expect(dialog.getByText("There is already a group named events.")).toBeVisible();
  await dialog.getByLabel("Name").fill("Tests");
  await dialog.getByRole("button", { name: "Make group" }).click();
  await expect(groups.getByRole("listitem")).toHaveCount(2);
  const made = await api("owner").get<{ id: string; name: string; color?: string }[]>(`/orgs/${slug}/groups`);
  expect(made.map((g) => [g.name, g.color ?? ""])).toEqual([
    ["Events", "gold"],
    ["Tests", ""],
  ]);
  const events = made[0].id;

  // Before any server is in one, the list is as it was.
  await page.goto(`/o/${slug}`);
  const rows = page.getByRole("listitem").filter({ has: page.getByRole("link") });
  await expect(rows).toHaveCount(4);
  await expect(page.getByRole("region", { name: "Events" })).toHaveCount(0);

  // One moved from its row's menu.
  await page.getByRole("button", { name: "More for halloween" }).click();
  await page.getByRole("menuitem", { name: /^Group/ }).click();
  await page.getByRole("menuitemradio", { name: "Events" }).click();
  const eventsPart = page.getByRole("region", { name: "Events" });
  await expect(eventsPart).toBeVisible();
  await expect(eventsPart.getByRole("button", { name: /Events\s*1/ })).toBeVisible();
  await expect(page.getByRole("region", { name: "No group" }).getByRole("link")).toHaveCount(3);
  await expect.poll(async () => (await api("owner").get(`/orgs/${slug}/servers/halloween`)).group).toBe(events);

  // Several moved at once, from the selection's bar.
  await page.getByRole("checkbox", { name: "Select easter" }).check();
  await page.getByRole("checkbox", { name: "Select arena" }).check();
  await page.getByRole("region", { name: "Selection" }).getByRole("button", { name: "Group" }).click();
  await page.getByRole("menuitemradio", { name: "Tests" }).click();
  await expect(page.getByText("Moved 2 servers to Tests")).toBeVisible();
  await expect(page.getByRole("region", { name: "Tests" }).getByRole("link")).toHaveCount(2);
  // And one more into Events, made new from that bar.
  await page.getByRole("checkbox", { name: "Select easter" }).check();
  await page.getByRole("region", { name: "Selection" }).getByRole("button", { name: "Group" }).click();
  await page.getByRole("menuitem", { name: "New group" }).click();
  dialog = page.getByRole("dialog", { name: "New group" });
  await dialog.getByLabel("Name").fill("Spring");
  await dialog.getByRole("button", { name: "Make group" }).click();
  await expect(page.getByRole("region", { name: "Spring" }).getByRole("link")).toHaveCount(1);
  await expect.poll(async () => (await api("owner").get(`/orgs/${slug}/servers/easter`)).group).not.toBe("");

  // In order of their names, those in none last, each with how many.
  const parts = await page.locator("main section[aria-label]").evaluateAll((all) => all.map((s) => s.getAttribute("aria-label")));
  expect(parts).toEqual(["Events", "Spring", "Tests", "No group"]);

  // Folded away, and still folded on coming back.
  await page.getByRole("region", { name: "Tests" }).getByRole("button", { name: /Tests/ }).click();
  await expect(page.getByRole("region", { name: "Tests" }).getByRole("link")).toHaveCount(0);
  await page.reload();
  await expect(page.getByRole("region", { name: "Tests" }).getByRole("link")).toHaveCount(0);
  await expect(page.getByRole("region", { name: "Tests" }).getByRole("button", { name: /Tests\s*1/ })).toBeVisible();
  await page.getByRole("region", { name: "Tests" }).getByRole("button", { name: /Tests/ }).click();
  await expect(page.getByRole("region", { name: "Tests" }).getByRole("link")).toHaveCount(1);

  // The search finds within them.
  await page.getByRole("searchbox", { name: "Search servers" }).fill("arena");
  await expect(rows).toHaveCount(1);
  await expect(page.getByRole("region", { name: "Tests" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Events" })).toHaveCount(0);
  await page.getByRole("searchbox", { name: "Search servers" }).fill("");

  // Filtered by group.
  await page.getByRole("button", { name: "Filter" }).click();
  await page.getByRole("menuitemcheckbox", { name: "Events" }).click();
  await page.keyboard.press("Escape");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText("halloween");
  await page.getByRole("button", { name: "Stop filtering by Events" }).click();
  await expect(rows).toHaveCount(4);

  // Shown all in one, each saying its group.
  await page.getByRole("button", { name: /^Sort:/ }).click();
  await page.getByRole("menuitemcheckbox", { name: "Show groups" }).click();
  await page.keyboard.press("Escape");
  await expect(page.locator("main section[aria-label]")).toHaveCount(0);
  await expect(rows).toHaveCount(4);
  await expect(rows.filter({ hasText: "halloween" })).toContainText("Events");
  await expect(page).toHaveURL(/groups=off/);
});

test("a server's group is set in its settings, and a group deleted leaves its servers in none", async ({ page, as, org, api }) => {
  const slug = await org(["lobby"]);
  const owner = api("owner");
  const events = await owner.post<{ id: string }>(`/orgs/${slug}/groups`, { name: "Events" });
  await as("owner");
  await page.goto(`/o/${slug}/s/lobby/settings`);
  const sent = page.waitForRequest((r) => r.method() === "PATCH" && r.url().endsWith(`/orgs/${slug}/servers/lobby`));
  await page.getByLabel("Group", { exact: true }).selectOption("Events");
  await page.getByRole("button", { name: "Save changes" }).click();
  // On its own, as notes are: whatever the server is doing.
  expect((await sent).postDataJSON()).toEqual({ group: events.id });
  await expect.poll(async () => (await owner.get(`/orgs/${slug}/servers/lobby`)).group).toBe(events.id);

  // Deleted in the organization's settings.
  await page.goto(`/o/${slug}/settings`);
  await page.getByRole("button", { name: "Delete Events" }).click();
  await expect(page.getByRole("dialog", { name: "Delete Events?" })).toContainText("What is in it stays, in no group.");
  await page.getByRole("button", { name: "Delete group" }).click();
  await expect(page.getByRole("region", { name: "Groups" }).getByRole("listitem")).toHaveCount(0);
  expect((await owner.get(`/orgs/${slug}/servers/lobby`)).group).toBe("");
  await page.goto(`/o/${slug}/s/lobby/settings`);
  await expect(page.getByLabel("Group", { exact: true })).toHaveValue("");
});

test("a new server is made in a group, and a copy starts in its original's", async ({ page, as, org, api }) => {
  const slug = await org(["lobby"]);
  const owner = api("owner");
  const events = await owner.post<{ id: string }>(`/orgs/${slug}/groups`, { name: "Events" });
  await owner.patch(`/orgs/${slug}/servers/lobby`, { group: events.id });
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  await page.getByLabel("Game version").selectOption("1.21.4");
  await page.getByLabel("Display name").fill("Halloween");
  await page.getByLabel("Group", { exact: true }).selectOption("Events");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/halloween$`));
  expect((await owner.get(`/orgs/${slug}/servers/halloween`)).group).toBe(events.id);

  // A copy's form starts in its original's group. It is not made here.
  await page.goto(`/o/${slug}/new?from=server:lobby`);
  await expect(page.getByLabel("Group", { exact: true })).toHaveValue(events.id);
});

test("templates are shown in their groups, moved from their menu and several at once", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const owner = api("owner");
  const spec = { loader: "paper", version: "1.21.4", resources: { memory: "2Gi" }, storage: { size: "2Gi" } };
  for (const name of ["Hunger Games", "BedWars", "Survival"]) await owner.post(`/orgs/${slug}/templates`, { name, spec });
  const events = await owner.post<{ id: string }>(`/orgs/${slug}/groups`, { name: "Events", color: "rose" });
  await as("owner");
  await page.goto(`/o/${slug}/templates`);
  const list = page.getByRole("list", { name: "Templates" });
  await expect(list.getByRole("listitem")).toHaveCount(3);

  await page.getByRole("button", { name: "Actions for Hunger Games" }).click();
  await page.getByRole("menuitem", { name: /^Group/ }).click();
  await page.getByRole("menuitemradio", { name: "Events" }).click();
  await expect(page.getByRole("region", { name: "Events" }).getByRole("listitem")).toHaveCount(1);
  await page.getByRole("checkbox", { name: "Select BedWars" }).check();
  await page.getByRole("region", { name: "Selection" }).getByRole("button", { name: "Group" }).click();
  await page.getByRole("menuitemradio", { name: "Events" }).click();
  await expect(page.getByRole("region", { name: "Events" }).getByRole("listitem")).toHaveCount(2);
  await expect(page.getByRole("region", { name: "No group" }).getByRole("listitem", { name: "Survival" })).toBeVisible();
  const templates = await owner.get<{ name: string; group: string }[]>(`/orgs/${slug}/templates`);
  expect(templates.filter((t) => t.group === events.id).map((t) => t.name)).toEqual(["BedWars", "Hunger Games"]);

  // A new server from one starts in its group.
  await page.getByRole("listitem", { name: "Hunger Games" }).getByRole("button", { name: "New server" }).click();
  await expect(page.getByLabel("Group", { exact: true })).toHaveValue(events.id);
});

test("library worlds are moved between groups from their menu and their edit dialog", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const events = await api("owner").post<{ id: string; name: string }>(`/orgs/${slug}/groups`, { name: "Events" });
  const world = (id: string, name: string, group = "") => ({ id, name, group, description: "", createdBy: "owner", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), root: "world", version: "1.21.4", size: 1 << 20, source: "upload", ready: true });
  const worlds = [world("w1", "Atlantis", events.id), world("w2", "Castle")];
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
    if (body.group !== undefined) w.group = body.group;
    return route.fulfill({ json: w });
  });
  await as("owner");
  await page.goto(`/o/${slug}/worlds`);
  await expect(page.getByRole("region", { name: "Events" }).getByRole("listitem", { name: "Atlantis" })).toBeVisible();
  await page.getByRole("button", { name: "Actions for Castle" }).click();
  await page.getByRole("menuitem", { name: /^Group/ }).click();
  await page.getByRole("menuitemradio", { name: "Events" }).click();
  await expect(page.getByRole("region", { name: "Events" }).getByRole("listitem")).toHaveCount(2);
  expect(patches.at(-1)).toEqual({ path: "/worlds/w2", body: { group: events.id } });

  await page.getByRole("button", { name: "Actions for Atlantis" }).click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  const dialog = page.getByRole("dialog", { name: "Edit Atlantis" });
  await expect(dialog.getByLabel("Group", { exact: true })).toHaveValue(events.id);
  await dialog.getByLabel("Group", { exact: true }).selectOption("");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  expect(patches.at(-1)).toMatchObject({ path: "/worlds/w1", body: { group: "" } });
  await expect(page.getByRole("region", { name: "No group" }).getByRole("listitem", { name: "Atlantis" })).toBeVisible();
});
