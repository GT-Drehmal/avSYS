import type { Locator } from "@playwright/test";
import { expect, test } from "./panel";

const software = [
  ["vanilla", "Vanilla", "The unmodified game"],
  ["paper", "Paper", "Fast, runs plugins"],
  ["fabric", "Fabric", "Lightweight mods"],
  ["neoforge", "NeoForge", "Modern Forge mods"],
  ["forge", "Forge", "Classic mods"],
  ["purpur", "Purpur", "Paper with more options"],
  ["quilt", "Quilt", "Fabric-compatible mods"],
  ["folia", "Folia", "Paper for huge servers"],
] as const;

/** A kind of server's logo in a place: shown, drawn, square at the size asked, and left out of what is read aloud. */
async function expectLogo(where: Locator, id: string, size: number) {
  const logo = where.locator(`img[data-software="${id}"]`);
  await expect(logo).toHaveCount(1);
  await expect(logo).toBeVisible();
  await expect(logo).toHaveAttribute("alt", "");
  await expect.poll(() => logo.evaluate((i) => (i as HTMLImageElement).complete && (i as HTMLImageElement).naturalWidth > 0)).toBe(true);
  const tile = (await logo.locator("..").boundingBox())!;
  expect(tile.width).toBe(size);
  expect(tile.height).toBe(size);
}

for (const scheme of ["dark", "light"] as const) {
  test(`each software choice shows its logo, ${scheme}`, async ({ page, as, org }) => {
    await page.emulateMedia({ colorScheme: scheme });
    const slug = await org([]);
    await as("owner");
    await page.goto(`/o/${slug}/new`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", scheme);
    const group = page.getByRole("group", { name: "Server type" });
    await expect(group.getByRole("button")).toHaveCount(software.length);
    for (const [id, name, blurb] of software) {
      // The name read out is the card's words alone, as before.
      const card = group.getByRole("button", { name: `${name} ${blurb}`, exact: true });
      await expect(card).toBeVisible();
      await expectLogo(card, id, 20);
      // Left of the name, in line with it.
      const logo = (await card.locator("img").boundingBox())!;
      const label = (await card.getByText(name, { exact: true }).boundingBox())!;
      expect(logo.x).toBeLessThan(label.x + 24);
    }
    // The two that would vanish on one theme sit on a tile of their own.
    for (const id of ["forge", "folia"]) {
      const bg = await group.locator(`img[data-software="${id}"]`).locator("..").evaluate((t) => getComputedStyle(t).backgroundColor);
      expect(bg).not.toBe("rgba(0, 0, 0, 0)");
    }
    // Choosing one still marks it chosen, by keyboard too.
    const fabric = group.getByRole("button", { name: /^Fabric/ });
    await fabric.focus();
    await page.keyboard.press("Enter");
    await expect(fabric).toHaveAttribute("aria-pressed", "true");
    await expect(fabric).toBeFocused();
  });

  test(`the server list and a server's page show its software's logo, ${scheme}`, async ({ page, as, org, api }) => {
    await page.emulateMedia({ colorScheme: scheme });
    const slug = await org([]);
    for (const [id] of software) {
      await api("owner").post(`/orgs/${slug}/servers`, {
        name: `on-${id}`,
        spec: { eula: true, loader: id, version: "1.21.4", state: "Stopped", resources: { memory: "2Gi" }, storage: { size: "2Gi" } },
      });
    }
    await as("owner");
    await page.goto(`/o/${slug}`);
    for (const [id, name] of software) {
      const column = page.getByRole("listitem").filter({ hasText: `on-${id}` }).locator('[data-col="software"]');
      await expect(column).toContainText(`${name} 1.21.4`);
      await expectLogo(column, id, 16);
    }
    await page.goto(`/o/${slug}/s/on-neoforge`);
    await expectLogo(page.locator("dd").filter({ hasText: /^NeoForge 1\.21\.4/ }), "neoforge", 16);
  });

  test(`a template shows the logo of what its servers run, ${scheme}`, async ({ page, as, org, api }) => {
    await page.emulateMedia({ colorScheme: scheme });
    const slug = await org([]);
    await api("owner").post(`/orgs/${slug}/templates`, {
      name: "Quilted",
      description: "",
      spec: { loader: "quilt", version: "1.21.4", resources: { memory: "2Gi" }, storage: { size: "2Gi" } },
    });
    await as("owner");
    await page.goto(`/o/${slug}/templates`);
    const row = page.getByRole("listitem", { name: "Quilted" });
    await expect(row).toContainText("Quilt 1.21.4");
    await expectLogo(row, "quilt", 14);
  });
}
