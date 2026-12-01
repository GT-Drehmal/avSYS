import type { Locator, Page } from "@playwright/test";
import type { Server } from "../src/lib/api";
import { expect, test } from "./panel";

// The address and memory under a server's name, which Admins and up can
// change there, with a pencil beside each. They are saved as Settings saves
// them and refused for the same reasons.

/** The server's facts under its name. */
const facts = (page: Page) => page.locator("dl").first();

/** Whether a box ends inside the page's width. */
async function fits(page: Page, el: Locator) {
  const box = await el.boundingBox();
  const width = page.viewportSize()?.width ?? 0;
  return !!box && box.x >= 0 && box.x + box.width <= width;
}

test("an admin changes the address in place, under the organization's domain", async ({ page, as, api, org }) => {
  const slug = await org(["hub"]);
  const domain = `${slug}.test`;
  await api("owner").put(`/orgs/${slug}/domains`, { domains: [domain] });
  const invite = await api("owner").post(`/orgs/${slug}/invites`, { role: "admin" });
  await api("admin").post(`/invites/${invite.token}/accept`);
  await as("admin");
  await page.goto(`/o/${slug}/s/hub`);

  const before = `hub.${slug}.play.test`;
  await expect(facts(page).getByRole("button", { name: before })).toBeVisible();
  const pencil = facts(page).getByRole("button", { name: "Edit address" });
  await facts(page).getByRole("button", { name: before }).hover();
  await pencil.click();

  // Not under the organization's domain: the whole name, to change.
  const field = page.getByRole("textbox", { name: "Address" });
  await expect(field).toBeFocused();
  await expect(field).toHaveValue(before);
  const domains = page.getByRole("combobox", { name: "Domain" });
  await expect(domains).toHaveValue("");
  await domains.selectOption(domain);
  await field.fill("lobby");
  await field.press("Enter");

  await expect(field).toBeHidden();
  await expect(page.getByRole("status").filter({ hasText: "Address saved" })).toBeVisible();
  await expect(facts(page).getByRole("button", { name: `lobby.${domain}` })).toBeVisible();
  await expect(pencil).toBeFocused();
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.expose.hostname).toBe(`lobby.${domain}`);

  // Opened again it is the name under the domain; Esc leaves it as it was.
  await pencil.press("Enter");
  await expect(field).toHaveValue("lobby");
  await expect(domains).toHaveValue(domain);
  await field.fill("other");
  await field.press("Escape");
  await expect(field).toBeHidden();
  await expect(pencil).toBeFocused();
  await expect(facts(page).getByRole("button", { name: `lobby.${domain}` })).toBeVisible();

  // Settings has it too.
  await page.getByRole("link", { name: "Settings", exact: true }).click();
  await expect(page.getByLabel("Hostname")).toHaveValue(`lobby.${domain}`);

  // Memory of a stopped server: saved, and nothing to restart. Opened with
  // the address's form open, it closes that one and keeps the focus.
  await pencil.click();
  await expect(field).toBeFocused();
  await facts(page).getByRole("button", { name: "Edit memory" }).click();
  const memory = page.getByRole("spinbutton", { name: "Memory in GB" });
  await expect(field).toBeHidden();
  await expect(memory).toBeFocused();
  await expect(memory).toHaveValue("2");
  await memory.fill("3");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(memory).toBeHidden();
  await expect(facts(page)).toContainText("3 GB");
  await expect(page.getByText("Restart to apply")).toHaveCount(0);
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.resources.memory).toBe("3Gi");
  // Settings, open below, picked the change up.
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("3");
});

test("an address that is not valid, taken or another organization's is refused, with why", async ({ page, as, api, org }) => {
  const other = await org([]);
  await api("owner").put(`/orgs/${other}/domains`, { domains: [`${other}.test`] });
  const slug = await org(["hub", "next"]);
  await as("owner");
  await page.goto(`/o/${slug}/s/hub`);
  await facts(page).getByRole("button", { name: "Edit address" }).click();
  const field = page.getByRole("textbox", { name: "Address" });
  const alert = facts(page).getByRole("alert");

  for (const [typed, why] of [
    ["bad_name!", '"bad_name!" is not a valid hostname.'],
    [`next.${slug}.play.test`, `Another server already uses next.${slug}.play.test.`],
    [`hub.${other}.test`, `hub.${other}.test belongs to another organization.`],
  ]) {
    await field.fill(typed);
    await field.press("Enter");
    await expect(alert).toContainText(why);
    // Still open, to put right.
    await expect(field).toHaveValue(typed);
  }
  // Said in place, not as well in a toast.
  await expect(page.getByRole("status").filter({ hasText: "not a valid hostname" })).toHaveCount(0);
  // Typing again clears it.
  await field.fill("hub2");
  await expect(alert).toHaveCount(0);

  // Behind the shared address it has to have one.
  await field.fill("");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(facts(page).getByText("Enter an address.")).toBeVisible();
  await expect(field).toBeFocused();

  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(field).toBeHidden();
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.expose.hostname).toBe(`hub.${slug}.play.test`);
});

test("memory changes in place within Settings' limits, and a running server says to restart", async ({ page, as, api, org }) => {
  const slug = await org(["hub"]);
  // Running, as the cluster would say: the test panel runs nothing, and does
  // not count the generations of its settings, which a change adds one to.
  // Once caughtUp, its status is of its settings as they are, with no
  // restart due.
  let caughtUp = false;
  let generation = 1;
  await page.route(new RegExp(`/api/v1/orgs/${slug}/servers(/hub)?$`), async (route) => {
    if (route.request().method() === "PATCH") generation++;
    const answer = await route.fetch();
    const body = await answer.json();
    for (const s of Array.isArray(body) ? body : [body]) {
      if (!s?.status) continue;
      s.generation = generation;
      s.status.phase = "Running";
      if (caughtUp) Object.assign(s.status, { observedGeneration: s.generation, pendingRestart: false });
    }
    await route.fulfill({ response: answer, json: body });
  });
  await page.route("**/api/v1/events", (route) => route.fulfill({ status: 204 }));
  await as("owner");
  await page.goto(`/o/${slug}/s/hub`);
  await expect(facts(page)).toContainText("2 GB");

  await facts(page).getByRole("button", { name: "Edit memory" }).click();
  const memory = page.getByRole("spinbutton", { name: "Memory in GB" });
  await expect(memory).toBeFocused();
  // As Settings → Resources: half a GB or more, in steps of a half.
  await memory.fill("0.25");
  await memory.press("Enter");
  await expect(facts(page).getByText("Use 0.5 or more.")).toBeVisible();
  await memory.fill("1.25");
  await memory.press("Enter");
  await expect(facts(page).getByText("Use steps of 0.5.")).toBeVisible();
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.resources.memory).toBe("2Gi");

  await memory.fill("3.5");
  await memory.press("Enter");
  await expect(memory).toBeHidden();
  await expect(facts(page)).toContainText("3.5 GB");
  await expect(page.getByText("Restart to apply pending changes.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Restart now" })).toBeVisible();
  expect((await api("owner").get<Server>(`/orgs/${slug}/servers/hub`)).spec.resources.memory).toBe("3584Mi");

  // Put back as it was, which the status then says needs no restart: it
  // goes, as the status says.
  caughtUp = true;
  await facts(page).getByRole("button", { name: "Edit memory" }).click();
  await memory.fill("2");
  await memory.press("Enter");
  await expect(memory).toBeHidden();
  await expect(facts(page)).toContainText("2 GB");
  await expect(page.getByText("Restart to apply pending changes.")).toBeHidden();
});

test("operators and members see the address and memory, and no way to change them", async ({ page, as }) => {
  for (const who of ["operator", "viewer"] as const) {
    await as(who);
    await page.goto("/o/friends/s/survival");
    await expect(facts(page).getByRole("button", { name: "survival.friends.play.test" })).toBeVisible();
    await expect(facts(page)).toContainText("4 GB");
    await expect(facts(page).getByRole("button", { name: "Edit address" })).toHaveCount(0);
    await expect(facts(page).getByRole("button", { name: "Edit memory" })).toHaveCount(0);
    await expect(facts(page).getByRole("button", { name: "Set address" })).toHaveCount(0);
  }
  // One with no network has no address, for anyone to set here.
  await as("owner");
  await page.goto("/o/club/s/murder-mystery-copy");
  await expect(facts(page).getByText("Not set")).toBeVisible();
  await expect(facts(page).getByRole("button", { name: /address/i })).toHaveCount(0);
  await expect(facts(page).getByRole("button", { name: "Edit memory" })).toBeVisible();
});

test("the address's copy icon and pencil show together, and go together", async ({ page, as, org }) => {
  const slug = await org(["hub"]);
  await as("owner");
  await page.goto(`/o/${slug}/s/hub`);
  const copy = facts(page).getByRole("button", { name: `hub.${slug}.play.test` });
  const icon = copy.locator("svg");
  const pencil = facts(page).getByRole("button", { name: "Edit address" });
  await expect(copy).toBeVisible();
  await expect(icon).toHaveCSS("opacity", "0");
  await expect(pencil).toHaveCSS("opacity", "0");
  await pencil.hover();
  await expect(icon).toHaveCSS("opacity", "1");
  await expect(pencil).toHaveCSS("opacity", "1");
  await copy.hover();
  await expect(icon).toHaveCSS("opacity", "1");
  await expect(pencil).toHaveCSS("opacity", "1");
  await page.mouse.move(0, 0);
  await expect(icon).toHaveCSS("opacity", "0");
  await expect(pencil).toHaveCSS("opacity", "0");
  // Keyboard focus on either shows both.
  await copy.focus();
  await page.keyboard.press("Tab");
  await expect(pencil).toBeFocused();
  await expect(icon).toHaveCSS("opacity", "1");
  await expect(pencil).toHaveCSS("opacity", "1");
});

test("finished with the mouse, the pencil goes with the mouse; finished with the keyboard, it has the focus", async ({ page, as, org }) => {
  const slug = await org(["hub"]);
  await as("owner");
  await page.goto(`/o/${slug}/s/hub`);
  const pencil = facts(page).getByRole("button", { name: "Edit address" });
  const field = page.getByRole("textbox", { name: "Address" });
  const away = () => page.mouse.move(0, 0);

  // Saved with the mouse.
  await pencil.click();
  await field.fill(`mouse.${slug}.test`);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(facts(page).getByRole("button", { name: `mouse.${slug}.test` })).toBeVisible();
  await away();
  await expect(pencil).not.toBeFocused();
  await expect(pencil).toHaveCSS("opacity", "0");
  // Left with the mouse.
  await pencil.click();
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(field).toBeHidden();
  await away();
  await expect(pencil).not.toBeFocused();
  await expect(pencil).toHaveCSS("opacity", "0");

  // Saved with Enter.
  await facts(page).getByRole("button", { name: `mouse.${slug}.test` }).focus();
  await page.keyboard.press("Tab");
  await expect(pencil).toBeFocused();
  await page.keyboard.press("Enter");
  await field.fill(`keys.${slug}.test`);
  await page.keyboard.press("Enter");
  await expect(facts(page).getByRole("button", { name: `keys.${slug}.test` })).toBeVisible();
  await expect(pencil).toBeFocused();
  await expect(pencil).toHaveCSS("opacity", "1");

  // Saved with the Save button, pressed from the keyboard.
  const memoryPencil = facts(page).getByRole("button", { name: "Edit memory" });
  await memoryPencil.focus();
  await page.keyboard.press("Enter");
  const memory = page.getByRole("spinbutton", { name: "Memory in GB" });
  await expect(memory).toBeFocused();
  await memory.fill("3");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Save", exact: true })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(memory).toBeHidden();
  await expect(facts(page)).toContainText("3 GB");
  await expect(memoryPencil).toBeFocused();
  await expect(memoryPencil).toHaveCSS("opacity", "1");
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test("the pencils are shown, and the forms fit beside a long name", async ({ page, as, api, org }) => {
    const slug = await org(["hub"]);
    const name = "Harpy Express Murder Mystery (Oct. 2026) (Copy)";
    await api("owner").patch(`/orgs/${slug}/servers/hub`, { spec: { displayName: name } });
    await api("owner").put(`/orgs/${slug}/domains`, { domains: [`${slug}.test`] });
    await as("owner");
    await page.goto(`/o/${slug}/s/hub`);
    const heading = page.getByRole("heading", { name });
    await expect(heading).toBeVisible();
    expect(await fits(page, heading)).toBe(true);

    // Nothing to hover on a touch screen: they are there to tap.
    for (const label of ["Edit address", "Edit memory"]) {
      const pencil = facts(page).getByRole("button", { name: label });
      await expect(pencil).toHaveCSS("opacity", "1");
      expect(await fits(page, pencil)).toBe(true);
    }

    await facts(page).getByRole("button", { name: "Edit address" }).tap();
    for (const el of [
      page.getByRole("textbox", { name: "Address" }),
      page.getByRole("combobox", { name: "Domain" }),
      page.getByRole("button", { name: "Save", exact: true }),
      page.getByRole("button", { name: "Cancel" }),
    ]) {
      await expect(el).toBeVisible();
      expect(await fits(page, el)).toBe(true);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await page.getByRole("button", { name: "Cancel" }).tap();

    await facts(page).getByRole("button", { name: "Edit memory" }).tap();
    for (const el of [page.getByRole("spinbutton", { name: "Memory in GB" }), page.getByRole("button", { name: "Save", exact: true }), page.getByRole("button", { name: "Cancel" })]) {
      await expect(el).toBeVisible();
      expect(await fits(page, el)).toBe(true);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await expect(heading).toBeVisible();
  });
});
