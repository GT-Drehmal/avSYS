import { randomUUID } from "node:crypto";
import type { Locator, Page } from "@playwright/test";
import { expect, test } from "./panel";

// As a player's name is typed, wherever names are typed, the players the
// organization knows are offered with their heads, and a name nobody known
// has is checked with Mojang (answered from tests/upstream: Herobrine has no
// account, player_ names are anyone's, and late_ ones get no answer).

/** The players offered under a box. */
const offered = (page: Page) => page.getByRole("listbox", { name: "Suggestions" }).getByRole("option");
/** The names of the players offered under a box. */
const offeredNames = (page: Page) => expect.poll(() => offered(page).evaluateAll((os) => os.map((o) => o.getAttribute("aria-label"))));

/** Types at the end of a box, as a person does. */
const typeInto = async (box: Locator, text: string) => {
  await box.focus();
  await box.press("End");
  await box.pressSequentially(text);
};

test("a saved list's names are typed with known players offered and unknown ones checked", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await api("owner").post(`/orgs/${slug}/player-lists`, { name: "Club", names: ["Notch", "Alex", "jeb_"] });
  expect(await api("viewer").get(`/orgs/${slug}/known-players`).catch((e: Error) => e.message)).toMatch(/403|404/);
  const known = await api("owner").get<{ name: string }[]>(`/orgs/${slug}/known-players`);
  expect(known.map((p) => p.name)).toEqual(["Alex", "jeb_", "Notch"]);

  await as("owner");
  await page.goto(`/o/${slug}/players`);
  await page.getByRole("button", { name: "New list" }).click();
  const dialog = page.getByRole("dialog", { name: "New list" });
  const box = dialog.getByLabel("Players");

  // Matched by the start of the name, in any case, with their heads.
  await typeInto(box, "NO");
  await offeredNames(page).toEqual(["Notch"]);
  await expect(offered(page).first().locator("img, span").first()).toBeVisible();
  await box.press("Enter");
  await expect(box).toHaveValue("Notch\n");
  await expect(offered(page)).toHaveCount(0);

  // Tab puts one in too; one put in already is not offered again.
  await typeInto(box, "a");
  await offeredNames(page).toEqual(["Alex"]);
  await box.press("Tab");
  await typeInto(box, "n");
  await expect(offered(page)).toHaveCount(0);
  await expect(box).toHaveValue("Notch\nAlex\nn");
  await box.press("Backspace");
  await typeInto(box, "J");
  await offered(page).getByText("jeb_").click();
  await expect(box).toHaveValue("Notch\nAlex\njeb_\n");
  await expect(box).toBeFocused();

  // Nobody known: checked with Mojang once typing pauses.
  await typeInto(box, "Herobrine");
  await expect(dialog.getByRole("status")).toHaveText("No such player");
  await box.press("Enter");
  await expect(box).toHaveValue("Notch\nAlex\njeb_\nHerobrine\n");
  await typeInto(box, "player_one");
  await offeredNames(page).toEqual(["player_one"]);
  await box.press("Enter");
  // Mojang not answering holds nothing up: typing goes on.
  // A name of its own: the stand-in answers each name once it has gone unanswered a few times.
  const late = `late_${randomUUID().slice(0, 8)}`;
  await typeInto(box, late);
  await expect(dialog.getByRole("status")).toHaveText("Mojang didn't answer", { timeout: 15_000 });
  await box.press("Escape");
  await expect(dialog.getByRole("status")).toHaveCount(0);
  await expect(dialog).toBeVisible();
  await box.pressSequentially("\nAl");
  await expect(offered(page)).toHaveCount(0);

  // Bedrock gamertags are offered only Bedrock players, and never checked with Mojang.
  await dialog.getByRole("button", { name: "Bedrock" }).click();
  await box.fill("");
  await typeInto(box, "Notc");
  await expect(offered(page)).toHaveCount(0);
  await page.waitForTimeout(700);
  await expect(dialog.getByRole("status")).toHaveCount(0);
});

test("a server's whitelist and operators offer known players, in the settings and the new server form", async ({ page, as, org, api }) => {
  const slug = await org(["world"]);
  await api("owner").post(`/orgs/${slug}/player-lists`, { name: "Club", names: ["Notch", "Dinnerbone", "player_a", "player_b"] });
  await as("owner");

  await page.goto(`/o/${slug}/s/world/settings`);
  await page.getByLabel("Whitelist", { exact: true }).selectOption("true");
  const whitelist = page.getByLabel("Whitelisted players");
  await typeInto(whitelist, "din");
  await offeredNames(page).toEqual(["Dinnerbone"]);
  await whitelist.press("Enter");
  await expect(whitelist).toHaveValue("Dinnerbone\n");
  // Arrows choose between several.
  await typeInto(whitelist, "PLAYER_");
  await offeredNames(page).toEqual(["player_a", "player_b"]);
  await whitelist.press("ArrowDown");
  await expect(offered(page).nth(1)).toHaveAttribute("aria-selected", "true");
  await whitelist.press("Enter");
  await expect(whitelist).toHaveValue("Dinnerbone\nplayer_b\n");
  const ops = page.getByLabel("Operators", { exact: true });
  await typeInto(ops, "not");
  await offeredNames(page).toEqual(["Notch"]);
  await offered(page).click();
  await expect(ops).toHaveValue("Notch\n");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect.poll(async () => (await api("owner").get(`/orgs/${slug}/servers/world`)).spec).toMatchObject({ whitelist: ["Dinnerbone", "player_b"], ops: ["Notch"] });

  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  const newOps = page.getByLabel("Operators", { exact: true });
  await typeInto(newOps, "Herobrine");
  await expect(page.getByRole("status").filter({ hasText: "No such player" })).toBeVisible();
  await newOps.fill("");
  await typeInto(newOps, "N");
  await offeredNames(page).toEqual(["Notch"]);
});
