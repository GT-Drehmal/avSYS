import type { Page } from "@playwright/test";
import type { Server } from "../src/lib/api";
import { levelDat, zip } from "./archives";
import { expect, test } from "./panel";

// A server may keep several worlds side by side: maps Multiverse loads on
// Paper, or folders a Fabric server switches its main world between. The
// test panel gives servers named maps such files (see
// cmd/avsys-uitest/loose.go): Settings → World lists them, main first, and
// each can be downloaded, saved, replaced, deleted or made the main one.

/** The server as stopped, as the cluster would say once it had stopped it. */
async function stopped(page: Page, org: string, name: string) {
  const as = (s: Server) => (s.name === name ? { ...s, status: { ...s.status, phase: "Stopped" } } : s);
  await page.route(`**/api/v1/orgs/${org}/servers`, async (route) =>
    route.request().method() === "GET" ? route.fulfill({ json: (await (await route.fetch()).json()).map(as) }) : route.fallback(),
  );
  await page.route(`**/api/v1/orgs/${org}/servers/${name}`, async (route) =>
    route.request().method() === "GET" ? route.fulfill({ json: as(await (await route.fetch()).json()) }) : route.fallback(),
  );
}

/** Imports asked for, by their query; answered as taken, which the test panel, with no files to put them in, could not. */
async function imports(page: Page, org: string, name: string) {
  const asked: URLSearchParams[] = [];
  await page.route(new RegExp(`/api/v1/orgs/${org}/servers/${name}/import\\?`), async (route) => {
    asked.push(new URL(route.request().url()).searchParams);
    const server = await (await page.request.get(`/api/v1/orgs/${org}/servers/${name}`)).json();
    return route.fulfill({ status: 202, json: server });
  });
  await page.route(new RegExp(`/api/v1/orgs/${org}/servers/${name}/import/upload`), (route) => {
    const q = new URL(route.request().url()).searchParams;
    return route.fulfill({ json: { received: Number(q.get("offset") ?? 0) + Number(q.get("length") ?? q.get("size") ?? 0) } });
  });
  return asked;
}

const worlds = (page: Page) => page.getByRole("list", { name: "Worlds in this server" });
const row = (page: Page, name: string) => worlds(page).getByRole("listitem", { name, exact: true });

test.beforeEach(async ({ as }) => {
  await as("owner");
});

test("a Paper server lists its Multiverse worlds, the main one first with its Nether and End, and finds one by name", async ({ page, org }) => {
  const slug = await org(["maps"]);
  await stopped(page, slug, "maps");
  await page.goto(`/o/${slug}/s/maps/settings`);
  await expect(page.getByTestId("server-worlds")).toContainText("7 worlds");
  // Main first, then by folder; Multiverse's names where it has them.
  await expect(worlds(page).getByRole("listitem")).toHaveCount(7);
  await expect(worlds(page).getByRole("listitem").first()).toHaveAccessibleName("world");
  await expect(row(page, "world")).toContainText("Main");
  await expect(row(page, "world")).toContainText("With its Nether, End");
  await expect(row(page, "world")).toContainText("Last opened in 1.21.4");
  await expect(row(page, "Hub")).toContainText("hub");
  await expect(row(page, "Hub")).not.toContainText("Main");
  await expect(row(page, "Sky Wars")).toContainText("arena_sky · Last opened in 1.21.1");
  await expect(row(page, "Sky Wars")).toContainText("Not loaded at start");
  // The Nether and End beside the main world are part of it, not worlds of their own.
  await expect(row(page, "world_nether")).toHaveCount(0);
  // Each is downloaded on its own.
  await expect(row(page, "Lava Rising").getByRole("link", { name: "Download Lava Rising" })).toHaveAttribute("href", new RegExp(`/servers/maps/world/archive\\?level=arena_lava$`));
  await expect(row(page, "world").getByRole("link", { name: "Download world" })).toHaveAttribute("href", /\/servers\/maps\/world\/archive\?level=world$/);
  // Searched for.
  await page.getByRole("searchbox", { name: "Search this server's worlds" }).fill("lava");
  await expect(worlds(page).getByRole("listitem")).toHaveCount(1);
  await expect(row(page, "Lava Rising")).toBeVisible();
});

test("a world is deleted, replaced from an upload, or added beside the others, each by its folder", async ({ page, org }) => {
  const slug = await org(["maps"]);
  await stopped(page, slug, "maps");
  const asked = await imports(page, slug, "maps");
  await page.goto(`/o/${slug}/s/maps/settings`);

  // Deleted, after asking.
  await row(page, "Sky Wars").getByRole("button", { name: "Actions for Sky Wars" }).click();
  await page.getByRole("menuitem", { name: "Delete" }).click();
  const confirm = page.getByRole("dialog", { name: "Delete Sky Wars?" });
  await expect(confirm).toContainText("A snapshot is taken first");
  await confirm.getByRole("button", { name: "Delete the world" }).click();
  await expect(confirm).toBeHidden();
  expect(Object.fromEntries(asked[0])).toEqual({ world: "new", replace: "true", level: "arena_sky" });

  // Replaced from an upload: no new world for one the game does not make.
  await row(page, "Hub").getByRole("button", { name: "Actions for Hub" }).click();
  await page.getByRole("menuitem", { name: "Replace" }).click();
  let dialog = page.getByRole("dialog", { name: "Replace Hub?" });
  await expect(dialog.getByRole("button", { name: "New world" })).toHaveCount(0);
  await expect(dialog.getByLabel("In place of")).toHaveValue("hub");
  await dialog.getByLabel("World archive").setInputFiles({ name: "hub2.zip", mimeType: "application/zip", buffer: zip({ "Hub2/level.dat": levelDat("1.21.4", "Hub 2"), "Hub2/region/r.0.0.mca": "x" }) });
  await expect(dialog.getByTestId("world-summary")).toContainText("Hub 2");
  await dialog.getByRole("button", { name: "Replace", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(asked[1].get("level")).toBe("hub");
  expect(asked[1].get("world")).toBe("true");
  expect(asked[1].get("replace")).toBe("true");

  // Added beside them, in a folder named after it, which can be changed.
  await page.getByRole("button", { name: "Add a world" }).click();
  dialog = page.getByRole("dialog", { name: "Add a world" });
  await expect(dialog.getByLabel("In place of")).toHaveValue("");
  await dialog.getByLabel("World archive").setInputFiles({ name: "parkour.zip", mimeType: "application/zip", buffer: zip({ "Parkour/level.dat": levelDat("1.21.4", "Parkour Run"), "Parkour/region/r.0.0.mca": "x" }) });
  await expect(dialog.getByLabel("Folder")).toHaveValue("Parkour_Run");
  // Not where a world is already.
  await dialog.getByLabel("Folder").fill("world_nether");
  await expect(dialog.getByText("There is a world in that folder.")).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Add the world" })).toBeDisabled();
  await dialog.getByLabel("Folder").fill("arena_parkour");
  await dialog.getByRole("button", { name: "Add the world" }).click();
  await expect(dialog).toBeHidden();
  expect(asked[2].get("level")).toBe("arena_parkour");

  // The main one, from its own buttons, names none.
  await page.getByRole("button", { name: "Delete the world" }).click();
  await page.getByRole("dialog", { name: /^Delete the world of / }).getByRole("button", { name: "Delete the world" }).click();
  await expect.poll(() => asked.length).toBe(4);
  expect(asked[3].get("level")).toBeNull();
});

test("a Fabric server's map is made the main world, and back", async ({ page, org, api }) => {
  const slug = await org([]);
  await api("owner").post(`/orgs/${slug}/servers`, {
    name: "mapsfabric",
    spec: { eula: true, loader: "fabric", version: "1.21.4", state: "Stopped", resources: { memory: "2Gi" }, storage: { size: "2Gi" } },
  });
  await page.goto(`/o/${slug}/s/mapsfabric/settings`);
  await expect(worlds(page).getByRole("listitem")).toHaveCount(4);
  await expect(row(page, "Lobby")).toContainText("Main");
  // Named in the game's colours.
  await expect(row(page, "The Ship")).toContainText("map_ship");

  await row(page, "Castle").getByRole("button", { name: "Actions for Castle" }).click();
  await page.getByRole("menuitem", { name: "Make main world" }).click();
  await expect(worlds(page).getByRole("listitem").first()).toHaveAccessibleName("Castle");
  await expect(row(page, "Castle")).toContainText("Main");
  await expect(row(page, "Lobby")).not.toContainText("Main");
  const env = async () => ((await api("owner").get<Server>(`/orgs/${slug}/servers/mapsfabric`)).spec.env ?? []).filter((e) => e.name === "LEVEL");
  expect(await env()).toEqual([{ name: "LEVEL", value: "map_castle" }]);

  // Back to the one the game opens by itself.
  await row(page, "Lobby").getByRole("button", { name: "Actions for Lobby" }).click();
  await page.getByRole("menuitem", { name: "Make main world" }).click();
  await expect(row(page, "Lobby")).toContainText("Main");
  expect(await env()).toEqual([]);
});

test("a world is saved to the library by its folder", async ({ page, org }) => {
  const slug = await org(["maps"]);
  let sent: unknown = null;
  await page.route(`**/api/v1/orgs/${slug}/worlds`, (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    sent = route.request().postDataJSON();
    return route.fulfill({ status: 202, json: { id: "w1", name: "Lava Rising", saving: true, ready: false } });
  });
  await page.goto(`/o/${slug}/s/maps/settings`);
  await row(page, "Lava Rising").getByRole("button", { name: "Actions for Lava Rising" }).click();
  await page.getByRole("menuitem", { name: "Save to library" }).click();
  const dialog = page.getByRole("dialog", { name: "Save world to library" });
  await expect(dialog.getByLabel("Name")).toHaveAttribute("placeholder", "Lava Rising");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toBeHidden();
  expect(sent).toEqual({ name: "Lava Rising", description: "", server: "maps", level: "arena_lava", group: "" });
});

const worldsOf = (worlds: { level: string; alias?: string; main?: boolean; size: number; with?: string[] }[]) =>
  worlds.map((w) => ({ exists: true, main: false, ...w }));

test("the library saves the world picked from a server's, or a snapshot's", async ({ page, org }) => {
  const slug = await org(["maps"]);
  const sent: unknown[] = [];
  await page.route(`**/api/v1/orgs/${slug}/worlds`, (route) => {
    if (route.request().method() !== "POST") return route.fallback();
    sent.push(route.request().postDataJSON());
    return route.fulfill({ status: 202, json: { id: "w1", name: "x", saving: true, ready: false } });
  });
  await page.goto(`/o/${slug}/worlds`);
  await page.getByRole("button", { name: "Add world" }).first().click();
  let dialog = page.getByRole("dialog", { name: "Add a world" });
  await dialog.getByRole("group", { name: "From" }).getByRole("button", { name: "Server" }).click();
  await dialog.getByRole("button", { name: /maps/ }).click();
  // Its worlds, the main one picked to begin with.
  const its = dialog.getByRole("list", { name: "Its worlds" });
  await expect(its.getByRole("button")).toHaveCount(7);
  await expect(its.getByRole("button", { name: /^world/ })).toHaveAttribute("aria-pressed", "true");
  await its.getByRole("button", { name: /^Lava Rising/ }).click();
  await expect(dialog.getByLabel("Name")).toHaveValue("Lava Rising");
  await dialog.getByRole("button", { name: "Add world" }).click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0]).toMatchObject({ name: "Lava Rising", server: "maps", level: "arena_lava" });

  // From a snapshot, its worlds as the snapshot has them, with their sizes.
  await page.route(/\/api\/v1\/orgs\/[^/]+\/snapshots\/[^/]+\/worlds$/, (route) =>
    route.fulfill({ json: worldsOf([{ level: "world", main: true, size: 5 << 20, with: ["world_nether"] }, { level: "hub", alias: "Hub", size: 300 << 10 }]) }),
  );
  await page.goto("/o/friends/worlds");
  await page.getByRole("button", { name: "Add world" }).first().click();
  dialog = page.getByRole("dialog", { name: "Add a world" });
  await dialog.getByRole("group", { name: "From" }).getByRole("button", { name: "Snapshot" }).click();
  await dialog.getByRole("list", { name: "Servers with snapshots" }).getByRole("button", { name: /survival/i }).click();
  await dialog.getByRole("list", { name: "Snapshots" }).getByRole("button").first().click();
  await expect(dialog.getByRole("list", { name: "Its worlds" }).getByRole("button", { name: /^Hub/ })).toContainText("hub · 300 KB");
});

test("a snapshot's details list its worlds and their sizes", async ({ page }) => {
  await page.route(/\/api\/v1\/orgs\/friends\/snapshots\/[^/]+\/worlds$/, (route) =>
    route.fulfill({ json: worldsOf([{ level: "world", main: true, size: 5 << 20, with: ["world_nether", "world_the_end"] }, { level: "arena_lava", alias: "Lava Rising", size: 600 << 10 }]) }),
  );
  await page.goto("/o/friends/s/survival/backups");
  await page.getByRole("button", { name: /^About the snapshot of survival/ }).first().click();
  const list = page.getByRole("dialog", { name: "Snapshot of survival" }).getByRole("list", { name: "Worlds in the snapshot" });
  await expect(list.getByRole("listitem")).toHaveCount(2);
  await expect(list.getByRole("listitem").first()).toContainText("worldMain5.0 MB · With its Nether, End");
  await expect(list.getByRole("listitem").nth(1)).toContainText("Lava Risingarena_lava · 600 KB");
});

test("a template's own world is put in place of one of a server's", async ({ page, org }) => {
  const slug = await org(["maps"]);
  await stopped(page, slug, "maps");
  const asked = await imports(page, slug, "maps");
  const island = {
    id: "t9", name: "Island", description: "", createdBy: "owner", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), current: null, versions: [],
    settingsOnly: true, spec: { loader: "paper", version: "1.21.4", resources: { memory: "2Gi" }, storage: { size: "5Gi" } },
    world: "own", ownWorld: { root: "world", name: "Island", version: "1.21.4", size: 4096 },
  };
  const plain = { ...island, id: "t8", name: "Plain", world: "new", ownWorld: undefined };
  await page.route(new RegExp(`/api/v1/orgs/${slug}/templates$`), (route) => route.fulfill({ json: [island, plain] }));
  await page.goto(`/o/${slug}/s/maps/settings`);
  await row(page, "Hub").getByRole("button", { name: "Actions for Hub" }).click();
  await page.getByRole("menuitem", { name: "Replace" }).click();
  const dialog = page.getByRole("dialog", { name: "Replace Hub?" });
  await dialog.getByRole("button", { name: "Template world" }).click();
  // Only templates with a world of their own.
  await expect(dialog.getByRole("list", { name: "Templates" }).getByRole("button")).toHaveCount(1);
  await dialog.getByRole("button", { name: /^Island/ }).click();
  await expect(dialog.getByTestId("world-summary")).toContainText("From Island");
  await dialog.getByRole("button", { name: "Replace", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(Object.fromEntries(asked[0])).toEqual({ world: "true", replace: "true", level: "hub", template: "t9" });
});
