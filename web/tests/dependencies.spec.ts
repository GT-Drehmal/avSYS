import type { Page } from "@playwright/test";
import { expect, test } from "./panel";

// What Modrinth content needs is put on the list with it, once that is
// confirmed, and goes with it.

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

test("a mod added says what it brings first, which stays while needed and goes with it", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  await api("owner").post(`/orgs/${slug}/servers`, harpy());
  await as("owner");
  await findsKinswathe(page);
  await page.goto(`/o/${slug}/s/harpy/content`);
  const add = async () => {
    await page.getByRole("button", { name: "Add mods" }).click();
    await page.getByRole("dialog").getByRole("button", { name: /^Kinswathe by/ }).click();
  };
  const confirm = page.getByRole("dialog", { name: "Add Kinswathe?" });

  // Called off, nothing changes.
  await add();
  await expect(confirm.getByRole("region", { name: "Also adds" })).toHaveText("Also addsWathe (needed by Kinswathe)");
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await expect(confirm).toHaveCount(0);
  expect((await api("owner").get(server)).spec.mods ?? []).toEqual([]);
  await page.keyboard.press("Escape");

  await add();
  await confirm.getByRole("button", { name: "Confirm" }).click();
  await expect(confirm).toHaveCount(0);
  await page.keyboard.press("Escape");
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
});

test("another version that needs more says what it brings first", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  await api("owner").post(`/orgs/${slug}/servers`, harpy([{ source: "modrinth", kind: "mod", project: "kinswathe", version: "vKINS000" }]));
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([["kinswathe", "vKINS000", false, []]]);
  await as("owner");
  await page.goto(`/o/${slug}/s/harpy/content`);
  const mods = page.getByRole("region", { name: "Mods" });
  await mods.getByRole("button", { name: "1.6.4" }).click();
  await page.getByRole("dialog", { name: "Kinswathe" }).getByRole("button", { name: /^1\.6\.5/ }).click();
  const confirm = page.getByRole("dialog", { name: "Change Kinswathe to 1.6.5?" });
  await expect(confirm.getByRole("region", { name: "Also adds" })).toHaveText("Also addsWathe (needed by Kinswathe)");
  await confirm.getByRole("button", { name: "Confirm" }).click();
  await expect(mods.getByRole("button", { name: "1.6.5" })).toBeVisible();
  await expect(mods.getByText("Needed by Kinswathe")).toBeVisible();
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([
    ["kinswathe", "vKINS001", false, []],
    ["PWATHE01", "vWATHE01", true, ["kinswathe"]],
  ]);

  // Back to the one that needs nothing: what came for it goes, said first.
  await mods.getByRole("button", { name: "1.6.5" }).click();
  await page.getByRole("dialog", { name: "Kinswathe" }).getByRole("button", { name: /^1\.6\.4/ }).click();
  const back = page.getByRole("dialog", { name: "Change Kinswathe to 1.6.4?" });
  await expect(back.getByRole("region", { name: "Also removes" })).toHaveText("Also removesWathe");
  await back.getByRole("button", { name: "Confirm" }).click();
  await expect(mods.getByRole("button", { name: "1.6.4" })).toBeVisible();
  await expect(mods.getByText("Wathe", { exact: true })).toHaveCount(0);
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([["kinswathe", "vKINS000", false, []]]);
});

test("a mod that needs nothing new is added without asking", async ({ page, as, org, api }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  await api("owner").post(`/orgs/${slug}/servers`, harpy());
  await as("owner");
  await page.goto(`/o/${slug}/s/harpy/content`);
  const asked = page.waitForRequest((r) => r.method() === "PATCH" && r.url().includes("dryRun=true"));
  await page.getByRole("button", { name: "Add mods" }).click();
  await page.getByRole("dialog").getByRole("button", { name: /^Lithium by/ }).click();
  await asked;
  await page.keyboard.press("Escape");
  await expect(page.getByRole("region", { name: "Mods" }).getByText("Lithium", { exact: true })).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect((await api("owner").get(server)).spec.mods.map((m: Entry) => m.project)).toEqual(["lithium"]);
});

test("an older server has what its mods need listed once that is seen, and then never asks again", async ({ page, as, org, api, pageAs }) => {
  const slug = await org([]);
  const server = `/orgs/${slug}/servers/harpy`;
  // As one made before: the server downloads what mods need, and has its own env for it.
  const made = harpy([{ source: "modrinth", kind: "mod", project: "kinswathe", version: "vKINS001" }]);
  await api("owner").post(`/orgs/${slug}/servers`, { ...made, spec: { ...made.spec, env: [{ name: "MODRINTH_DOWNLOAD_DEPENDENCIES", value: "none" }] } });
  await api("owner").patch(server, { spec: { dependenciesListed: false } });
  expect(listed((await api("owner").get(server)).spec.mods)).toEqual([["kinswathe", "vKINS001", false, []]]);

  // An operator is not told: only an admin can do it.
  const invite = await api("owner").post(`/orgs/${slug}/invites`, { role: "operator" });
  await api("operator").post(`/invites/${invite.token}/accept`);
  const operator = await pageAs("operator");
  await operator.goto(`/o/${slug}/s/harpy/content`);
  await expect(operator.getByRole("region", { name: "Mods" }).getByText("Kinswathe", { exact: true })).toBeVisible();
  await expect(operator.getByText("What this content needs isn't on this list.")).toHaveCount(0);
  await expect(operator.getByRole("button", { name: "List them here" })).toHaveCount(0);

  await as("owner");
  await page.goto(`/o/${slug}/s/harpy/content`);
  await expect(page.getByRole("switch", { name: /needed mods/ })).toHaveCount(0);
  await expect(page.getByText("What this content needs isn't on this list.")).toBeVisible();
  await page.getByRole("button", { name: "List them here" }).click();
  const preview = page.getByRole("dialog", { name: "List what this content needs?" });
  await expect(preview.getByRole("region", { name: "Adds" })).toHaveText("AddsWathe (needed by Kinswathe)");
  // Nothing changes until it is confirmed.
  expect((await api("owner").get(server)).spec.dependenciesListed ?? false).toBe(false);
  await preview.getByRole("button", { name: "Confirm" }).click();
  await expect(preview).toHaveCount(0);
  await expect(page.getByText("What this content needs isn't on this list.")).toHaveCount(0);
  await expect(page.getByRole("region", { name: "Mods" }).getByText("Needed by Kinswathe")).toBeVisible();
  const { spec } = await api("owner").get(server);
  expect(spec.dependenciesListed).toBe(true);
  expect(spec.env ?? []).toEqual([]);
  expect(listed(spec.mods)).toEqual([
    ["kinswathe", "vKINS001", false, []],
    ["PWATHE01", "vWATHE01", true, ["kinswathe"]],
  ]);
  // Gone for good.
  await page.reload();
  await expect(page.getByRole("region", { name: "Mods" }).getByText("Needed by Kinswathe")).toBeVisible();
  await expect(page.getByRole("button", { name: "List them here" })).toHaveCount(0);
});

test("a new server never asks to list what its mods need", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await api("owner").post(`/orgs/${slug}/servers`, harpy([{ source: "modrinth", kind: "mod", project: "kinswathe", version: "vKINS001" }]));
  await as("owner");
  await page.goto(`/o/${slug}/s/harpy/content`);
  await expect(page.getByRole("region", { name: "Mods" }).getByText("Needed by Kinswathe")).toBeVisible();
  await expect(page.getByText("What this content needs isn't on this list.")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "List them here" })).toHaveCount(0);
});
