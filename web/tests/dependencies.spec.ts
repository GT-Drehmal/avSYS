import type { Page } from "@playwright/test";
import { expect, test } from "./panel";

// What Modrinth content needs is put on the list with it, without asking,
// and goes with it.

/** Has Modrinth's search find Kinswathe first, whatever is searched for. */
async function findsKinswathe(page: Page) {
  await page.route("**/api/v1/catalog/modrinth/search?*", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.hits[0] = { ...body.hits[0], project_id: "PKINS001", slug: "kinswathe", title: "Kinswathe", project_type: "mod", categories: ["fabric"] };
    await route.fulfill({ response, json: body });
  });
}

const harpy = (mods: object[] = []) => ({
  name: "harpy",
  spec: { eula: true, loader: "fabric", version: "1.21.4", state: "Stopped", resources: { memory: "2Gi" }, storage: { size: "2Gi" }, mods },
});

type Entry = { project: string; version: string; dependency?: boolean; neededBy?: string[] };
const listed = (mods: Entry[] = []) => mods.map((m) => [m.project, m.version, !!m.dependency, m.neededBy ?? []]);

/** Each dry run the page asks for: none, as a change to content is made at once. */
function dryRuns(page: Page) {
  const asked: string[] = [];
  page.on("request", (r) => {
    if (r.url().includes("dryRun=true")) asked.push(`${r.method()} ${r.url()}`);
  });
  return asked;
}

test("a mod added brings what it needs at once, which stays while needed and goes with it", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  await api("owner").post(`/orgs/${slug}/servers`, harpy());
  await as("owner");
  await findsKinswathe(page);
  const asked = dryRuns(page);
  await page.goto(`/o/${slug}/s/harpy/content`);
  await page.getByRole("button", { name: "Add mods" }).click();
  await page.getByRole("dialog").getByRole("button", { name: /^Kinswathe by/ }).click();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);

  const mods = page.getByRole("region", { name: "Mods" });
  const wathe = mods.getByRole("listitem").filter({ has: page.getByText("Wathe", { exact: true }) });
  await expect(wathe.getByText("Needed by Kinswathe")).toBeVisible();
  await expect(mods.getByRole("button", { name: "Remove Wathe", exact: true })).toHaveCount(0);
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([
    ["kinswathe", "vKINS001", false, []],
    ["PWATHE01", "vWATHE01", true, ["kinswathe"]],
  ]);

  await mods.getByRole("button", { name: "Remove Kinswathe", exact: true }).click();
  await expect(mods.getByText("No mods.")).toBeVisible();
  await expect.poll(async () => (await api("owner").get(server)).spec.mods ?? []).toEqual([]);
  expect(asked).toEqual([]);
});

test("another version that needs more brings it at once, and going back takes it off", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  await api("owner").post(`/orgs/${slug}/servers`, harpy([{ source: "modrinth", kind: "mod", project: "kinswathe", version: "vKINS000" }]));
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([["kinswathe", "vKINS000", false, []]]);
  await as("owner");
  const asked = dryRuns(page);
  await page.goto(`/o/${slug}/s/harpy/content`);
  const mods = page.getByRole("region", { name: "Mods" });
  await mods.getByRole("button", { name: "1.6.4" }).click();
  await page.getByRole("dialog", { name: "Kinswathe" }).getByRole("button", { name: /^1\.6\.5/ }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(mods.getByRole("button", { name: "1.6.5" })).toBeVisible();
  await expect(mods.getByText("Needed by Kinswathe")).toBeVisible();
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([
    ["kinswathe", "vKINS001", false, []],
    ["PWATHE01", "vWATHE01", true, ["kinswathe"]],
  ]);

  // Back to the one that needs nothing: what came for it goes.
  await mods.getByRole("button", { name: "1.6.5" }).click();
  await page.getByRole("dialog", { name: "Kinswathe" }).getByRole("button", { name: /^1\.6\.4/ }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(mods.getByRole("button", { name: "1.6.4" })).toBeVisible();
  await expect(mods.getByText("Wathe", { exact: true })).toHaveCount(0);
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([["kinswathe", "vKINS000", false, []]]);
  expect(asked).toEqual([]);
});

test("a server made in the form with a mod gets what that needs, without asking", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await findsKinswathe(page);
  const asked = dryRuns(page);
  await page.goto(`/o/${slug}/new`);
  await page.getByLabel("Display name").fill("Harpy");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Fabric/ }).click();
  await page.getByLabel("Game version").selectOption("1.21.4");
  await page.getByRole("button", { name: "Add mods" }).click();
  await page.getByRole("dialog").getByRole("button", { name: /^Kinswathe by/ }).click();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/harpy$`));
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(listed((await api("owner").get(`/orgs/${slug}/servers/harpy`)).spec.mods)).toEqual([
    ["kinswathe", "vKINS001", false, []],
    ["PWATHE01", "vWATHE01", true, ["kinswathe"]],
  ]);
  expect(asked).toEqual([]);
});

test("an older server asks nothing, and shows what its mods need once the panel has moved it", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  // As one made before: the server downloads what mods need, and has its own env for it.
  const made = harpy([{ source: "modrinth", kind: "mod", project: "kinswathe", version: "vKINS001" }]);
  await api("owner").post(`/orgs/${slug}/servers`, { ...made, spec: { ...made.spec, env: [{ name: "MODRINTH_DOWNLOAD_DEPENDENCIES", value: "none" }] } });
  await api("owner").patch(server, { spec: { dependenciesListed: false } });
  await as("owner");
  await page.goto(`/o/${slug}/s/harpy/content`);
  const mods = page.getByRole("region", { name: "Mods" });
  await expect(mods.getByText("Kinswathe", { exact: true })).toBeVisible();
  await expect(mods.getByText("Wathe", { exact: true })).toHaveCount(0);
  // Nothing to click: no switch, notice or window.
  await expect(page.getByRole("switch", { name: /needed mods/ })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "List them here" })).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // The panel's move, by the same change its pass makes.
  await api("owner").patch(server, { spec: { dependenciesListed: true } });
  await page.reload();
  await expect(mods.getByRole("listitem").filter({ has: page.getByText("Wathe", { exact: true }) }).getByText("Needed by Kinswathe")).toBeVisible();
  await expect(mods.getByRole("button", { name: "Remove Wathe", exact: true })).toHaveCount(0);
  const { spec } = await api("owner").get(server);
  expect(spec.env ?? []).toEqual([]);
  expect(listed(spec.mods)).toEqual([
    ["kinswathe", "vKINS001", false, []],
    ["PWATHE01", "vWATHE01", true, ["kinswathe"]],
  ]);
});
