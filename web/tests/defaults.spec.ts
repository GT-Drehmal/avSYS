import { levelDat, zip } from "./archives";
import { expect, test } from "./panel";

test("an organization's defaults for new servers fill in the New server form, and the server is made with them", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/settings`);
  const defaults = page.getByRole("region", { name: "New servers" });
  // Each empty, saying what the panel's own is.
  await expect(defaults.getByLabel("Game mode")).toHaveValue("");
  await expect(defaults.getByLabel("Game mode").locator("option:checked")).toHaveText("Survival (default)");
  await expect(defaults.getByLabel("Memory (GB)")).toHaveAttribute("placeholder", "4");
  await expect(defaults.getByRole("button", { name: "Save defaults" })).toBeDisabled();

  await defaults.getByLabel("Server type").selectOption("fabric");
  await defaults.getByLabel("Game version").selectOption("1.21.4");
  await defaults.getByLabel("Memory (GB)").fill("6");
  await defaults.getByLabel("Aikar's flags").selectOption("false");
  await defaults.getByLabel("Extra JVM flags").fill("-Dclub=yes");
  await defaults.getByLabel("Message of the day").fill("Club server");
  await defaults.getByLabel("Game mode").selectOption("creative");
  await defaults.getByLabel("View distance").fill("12");
  await defaults.getByLabel("Who can join").selectOption("admin");
  await defaults.getByLabel("Kick players taken off the whitelist").selectOption("false");
  await defaults.getByLabel("Sleep when empty").selectOption("true");
  await defaults.getByLabel("After minutes with no players").fill("30");
  await defaults.getByRole("button", { name: "Save defaults" }).click();
  await expect(page.getByText("Defaults saved")).toBeVisible();

  // Kept: as they were, after the page is opened again.
  await page.reload();
  await expect(defaults.getByLabel("Memory (GB)")).toHaveValue("6");
  await expect(defaults.getByLabel("Server type")).toHaveValue("fabric");
  await expect(defaults.getByLabel("View distance")).toHaveValue("12");

  // The New server form starts with them, every one there to see and change.
  await page.goto(`/o/${slug}/new`);
  await expect(page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Fabric/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("6");
  await expect(page.getByLabel("Message of the day")).toHaveValue("Club server");
  await expect(page.getByLabel("Game mode")).toHaveValue("creative");
  await expect(page.getByLabel("Who can join")).toHaveValue("admin");
  await expect(page.getByRole("checkbox", { name: "Kick players taken off the whitelist" })).not.toBeChecked();
  await page.getByRole("button", { name: /World options and more/ }).click();
  await expect(page.getByLabel("Other properties")).toHaveValue("view-distance=12");
  await page.getByRole("button", { name: /Launch flags/ }).click();
  await expect(page.getByRole("switch", { name: /Aikar's flags/ })).not.toBeChecked();
  await expect(page.getByLabel("Extra JVM flags")).toHaveValue("-Dclub=yes");
  await page.getByRole("button", { name: /Connection, ports and sleep/ }).click();
  await expect(page.getByRole("switch", { name: /Sleep when empty/ })).toBeChecked();
  await expect(page.getByLabel("After minutes with no players")).toHaveValue("30");

  // Changed here, the change is what the server gets.
  await page.getByLabel("Difficulty", { exact: true }).selectOption("hard");
  await page.getByLabel("Display name").fill("Club World");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/club-world$`));
  const { spec } = await api("owner").get(`/orgs/${slug}/servers/club-world`);
  expect(spec).toMatchObject({ loader: "fabric", version: "1.21.4", autoWhitelist: "admin", sleep: { enabled: true, idleMinutes: 30 }, jvm: { aikarFlags: false, extraFlags: "-Dclub=yes" } });
  expect(["6Gi", "6144Mi"]).toContain(spec.resources.memory);
  expect(spec.properties).toMatchObject({ motd: "Club server", gamemode: "creative", difficulty: "hard", "view-distance": "12", "white-list": "true", "enforce-whitelist": "false" });
});

test("a copy, or an import, keeps what it is made from, not the organization's defaults", async ({ page, as, org, api }) => {
  const slug = await org(["original"]);
  await api("owner").put(`/orgs/${slug}/server-defaults`, { loader: "fabric", memory: "8Gi", properties: { motd: "Defaults", gamemode: "creative" }, sleep: true, join: "owner" });
  await as("owner");

  // A copy: the original's, every one.
  await page.goto(`/o/${slug}/new?from=server:original`);
  await expect(page.getByLabel("Short name")).toHaveValue("original-copy");
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("2");
  await expect(page.getByLabel("Message of the day")).toHaveValue("");
  await expect(page.getByLabel("Game mode")).toHaveValue("");
  // Made with no whitelist, as the test organization's servers are.
  await expect(page.getByLabel("Who can join")).toHaveValue("anyone");
  const sent = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/orgs/${slug}/servers`));
  await page.route(`**/api/v1/orgs/${slug}/servers`, (route) =>
    route.request().method() === "POST" ? route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ code: "test", message: "Not sent by the test." }) }) : route.continue(),
  );
  await page.getByRole("button", { name: "Duplicate", exact: true }).click();
  const body = (await sent).postDataJSON();
  expect(body).toMatchObject({ name: "original-copy", fromServer: "original" });
  for (const untouched of ["loader", "sleep", "autoWhitelist"]) expect(body.spec ?? {}).not.toHaveProperty(untouched);
  // Its memory, if said, is the original's.
  expect([undefined, "2Gi", "2048Mi"]).toContain(body.spec?.resources?.memory);
  expect(body.spec?.properties ?? {}).not.toHaveProperty("motd");

  // An import: what its archive has, and the panel's own for the rest.
  await page.goto(`/o/${slug}/new`);
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("8");
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await page.getByLabel("Server archive").setInputFiles({
    name: "imported.zip",
    mimeType: "application/zip",
    buffer: zip({ "server.properties": "motd=From the archive\n", "world/level.dat": levelDat("1.21.4"), "server.jar": "jar" }),
  });
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await expect(page.getByLabel("Message of the day")).toHaveValue("From the archive");
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("4");
  await expect(page.getByLabel("Game mode")).toHaveValue("");
  await expect(page.getByLabel("Who can join")).toHaveValue("anyone");
});

test("only admins and owners see and set the defaults for new servers", async ({ page, as, api }) => {
  await as("operator");
  await page.goto("/o/friends/settings");
  await expect(page.getByRole("heading", { name: "Organization settings" })).toBeVisible();
  await expect(page.getByRole("region", { name: "New servers" })).toHaveCount(0);
  await expect(api("operator").put("/orgs/friends/server-defaults", { memory: "6Gi" })).rejects.toThrow(/403/);
  await as("admin");
  await page.goto("/o/friends/settings");
  await expect(page.getByRole("region", { name: "New servers" })).toBeVisible();
});
