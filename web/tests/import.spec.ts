import { gzipSync } from "node:zlib";
import type { Page } from "@playwright/test";
import { levelDat, tar, zip } from "./archives";
import { expect, test } from "./panel";

/**
 * The parts of archives sent to servers, as the panel keeps them: each put
 * after the one before, by server. An archive is imported from them after.
 */
async function parts(page: Page) {
  const got = new Map<string, Buffer>();
  const offsets: number[] = [];
  // Which upload each part and question was of.
  const names: string[] = [];
  await page.route(/\/api\/v1\/orgs\/[^/]+\/servers\/[^/]+\/import\/upload/, async (route) => {
    const url = new URL(route.request().url());
    const server = url.pathname.replace(/\/import\/upload$/, "");
    const had = got.get(server) ?? Buffer.alloc(0);
    names.push(url.searchParams.get("upload") ?? "");
    if (route.request().method() === "GET") return route.fulfill({ json: { received: had.length } });
    const offset = Number(url.searchParams.get("offset"));
    offsets.push(offset);
    if (offset !== 0 && offset !== had.length) return route.fulfill({ status: 409, json: { code: "offset", message: "This part is not the next one.", received: had.length } });
    // WebKit does not show a test what it sends: as long as it says.
    const body = route.request().postDataBuffer() ?? Buffer.alloc(Number(url.searchParams.get("length")));
    const next = Buffer.concat([offset === 0 ? Buffer.alloc(0) : had, body]);
    got.set(server, next);
    return route.fulfill({ json: { received: next.length } });
  });
  return { got: (server: string) => [...got].find(([k]) => k.endsWith(`/servers/${server}`))?.[1], offsets, names };
}

test.beforeEach(async ({ page }) => {
  await parts(page);
});

test("an existing server is imported from a .tar.gz, its settings read from it", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();

  const archive = gzipSync(
    tar({
      "MyServer/server.properties": "#Minecraft server properties\nmotd=The old one\ngamemode=1\ndifficulty=hard\nmax-players=40\nlevel-name=Drehmal\nserver-port=25599\nresource-pack=https\\://example.com/pack.zip\nrequire-resource-pack=true\nresource-pack-prompt={\"text\"\\:\"Our pack\"}\n",
      "MyServer/Drehmal/level.dat": levelDat("1.21.4"),
      "MyServer/paper-1.21.4-151.jar": "jar",
      // One Modrinth has, and one it does not.
      "MyServer/plugins/WorldEdit.jar": "worldedit jar",
      "MyServer/plugins/Essentials.jar": "essentials jar",
      "MyServer/start.sh": "#!/bin/sh\n# java -Xmx16G -jar paper.jar\njava -Xms1G -Xmx4G -jar paper.jar nogui\n",
      "MyServer/ops.json": JSON.stringify([{ uuid: "853c80ef-3c37-49fd-aa49-938b674adae6", name: "jeb_", level: 4, bypassesPlayerLimit: false }]),
      "MyServer/whitelist.json": JSON.stringify([{ uuid: "853c80ef-3c37-49fd-aa49-938b674adae6", name: "jeb_" }, { uuid: "069a79f4-44e9-4726-a5be-fca90e38aaf5", name: "Notch" }]),
    }),
  );
  await page.getByLabel("Server archive").setInputFiles({ name: "myserver.tar.gz", mimeType: "application/gzip", buffer: archive });
  await expect(page.getByTestId("archive-summary")).toContainText('world "Drehmal" · 2 plugins · 1 operator · 2 whitelisted');

  // What it ran, and how it was set up.
  await expect(page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await expect(page.getByLabel("Display name")).toHaveValue("MyServer");
  await expect(page.getByLabel("Message of the day")).toHaveValue("The old one");
  await expect(page.getByLabel("Game mode")).toHaveValue("creative");
  await expect(page.getByLabel("Difficulty")).toHaveValue("hard");
  // Its plugins are its content: one from Modrinth, to keep up to date
  // here, and one uploaded as it is.
  await expect(page.getByText("WorldEdit", { exact: true })).toBeVisible();
  await expect(page.getByText("Essentials", { exact: true })).toBeVisible();
  await expect(page.getByText(/14 B · uploaded when created/)).toBeVisible();
  // Its own lists, to see and change before it is made.
  await expect(page.getByLabel("Whitelisted players")).toHaveValue("jeb_\nNotch");
  await expect(page.getByLabel("Operators", { exact: true })).toHaveValue("jeb_");
  // It had no whitelist, so it stays open.
  await expect(page.getByLabel("Who can join")).toHaveValue("anyone");
  // As much memory as its start script gave Java, and room beside it.
  await expect(page.getByLabel("Memory (GB)")).toHaveValue("5.5");
  // Its world is there already: how one is made does not apply.
  await page.getByRole("button", { name: /World options and more/ }).click();
  await expect(page.getByLabel("Seed")).toBeDisabled();

  let sent = "";
  await page.route(`**/api/v1/orgs/${slug}/servers/myserver/import?*`, async (route) => {
    sent = route.request().url();
    const server = await api("owner").get(`/orgs/${slug}/servers/myserver`);
    await route.fulfill({ json: server });
  });
  const uploaded: string[] = [];
  await page.route(`**/api/v1/orgs/${slug}/servers/myserver/content?*`, async (route) => {
    const url = new URL(route.request().url());
    uploaded.push(`${url.searchParams.get("kind")} ${url.searchParams.get("name")}`);
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/myserver`) });
  });
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Create without a whitelist" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/myserver$`));
  await expect(page.getByText("MyServer is set up")).toBeVisible();

  // Unpacked from the folder it is in, into a server made stopped and
  // started once its files were in.
  expect(new URL(sent).searchParams.get("root")).toBe("MyServer");
  // Its jars are installed from the list, not kept besides.
  expect(new URL(sent).searchParams.get("content")).toBe("listed");
  // And its lists of players from its settings, not its old files.
  expect(new URL(sent).searchParams.get("players")).toBe("listed");
  expect(uploaded).toEqual(["plugin Essentials.jar"]);
  const { spec } = await api("owner").get(`/orgs/${slug}/servers/myserver`);
  expect(spec).toMatchObject({ loader: "paper", version: "1.21.4", state: "Running" });
  expect(spec.properties).toMatchObject({ motd: "The old one", gamemode: "creative", difficulty: "hard", "max-players": "40" });
  expect(spec).not.toHaveProperty("autoWhitelist");
  // Its operators and whitelist are listed with it, to change from the panel.
  expect(spec).toMatchObject({ ops: ["jeb_"], whitelist: ["jeb_", "Notch"] });
  // With the accounts its files give them, which they stay through a change of name.
  expect(spec.playerUUIDs).toEqual({ jeb_: "853c80ef-3c37-49fd-aa49-938b674adae6", notch: "069a79f4-44e9-4726-a5be-fca90e38aaf5" });
  expect(spec.resources.memory).toBe("5632Mi");
  expect(spec.mods).toMatchObject([{ source: "modrinth", kind: "plugin", project: "P0000042", version: "V0000042", title: "WorldEdit" }]);
  expect(spec.resourcePack).toMatchObject({ url: "https://example.com/pack.zip", enforce: true, prompt: '{"text":"Our pack"}' });
});

test("a Fabric server in a .zip keeps its loader's version", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  const archive = zip({
    "server.properties": "white-list=true\n",
    "fabric-server-mc.1.21.4-loader.0.16.5-launcher.1.0.1.jar": "jar",
    "mods/sodium.jar": "jar",
    "world/level.dat": levelDat("1.21.4"),
    // Its datapacks are content too: the world's, and one beside it that
    // the world did not load, and is said to be off. One that is in both
    // places is one.
    "world/datapacks/terrain.zip": "datapack",
    "datapacks/terrain.zip": "datapack",
    "datapacks/unused.zip": "unused datapack",
    // A pack file is its resource pack.
    "world/resources.zip": "pack",
  });
  await page.getByLabel("Server archive").setInputFiles({ name: "fabric.zip", mimeType: "application/zip", buffer: archive });
  await expect(page.getByTestId("archive-summary")).toContainText("1 mod");
  await expect(page.getByText("terrain", { exact: true })).toHaveCount(1);
  await expect(page.getByText("unused", { exact: true })).toBeVisible();
  await expect(page.getByText(/15 B · uploaded when created · not on in the world before/)).toBeVisible();
  await expect(page.getByText("resources", { exact: true })).toBeVisible();
  await expect(page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Fabric/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  // Named after the file, as it is not in a folder.
  await expect(page.getByLabel("Display name")).toHaveValue("fabric");
  // It had a whitelist: only that one lets players in, as before.
  await expect(page.getByLabel("Who can join")).toHaveValue("list");

  let root: string | null = "unset";
  await page.route(`**/api/v1/orgs/${slug}/servers/fabric/import?*`, async (route) => {
    root = new URL(route.request().url()).searchParams.get("root");
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/fabric`) });
  });
  const uploaded: string[] = [];
  await page.route(new RegExp(`/api/v1/orgs/${slug}/servers/fabric/(content|resource-pack)\\?`), async (route) => {
    const url = new URL(route.request().url());
    uploaded.push(`${url.searchParams.get("kind") ?? "resource-pack"} ${url.searchParams.get("name")}`);
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/fabric`) });
  });
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/fabric$`));
  await expect(page.getByText("fabric is set up")).toBeVisible();
  // The top of the archive: nothing to name.
  expect(root ?? "").toBe("");
  // Modrinth does not have them: they are uploaded as they are.
  expect(uploaded).toEqual(["mod sodium.jar", "datapack terrain.zip", "datapack unused.zip", "resource-pack resources.zip"]);
  const { spec } = await api("owner").get(`/orgs/${slug}/servers/fabric`);
  expect(spec).toMatchObject({ loader: "fabric", version: "1.21.4", loaderVersion: "0.16.5" });
  expect(spec).not.toHaveProperty("autoWhitelist");
  expect(spec.properties).toMatchObject({ "white-list": "true" });
});

test("an imported server's mods, plugins and datapacks are on its Content page, each once", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  // As the test panel has a server named bingo's files (cmd/avsys-uitest/loose.go):
  // three mods Modrinth knows, and others it does not.
  const archive = gzipSync(
    tar({
      "Bingo/server.properties": "motd=Drehmal Bingo\n",
      "Bingo/fabric-server-mc.1.21.4-loader.0.16.5-launcher.1.0.1.jar": "jar",
      "Bingo/world/level.dat": levelDat("1.21.4"),
      "Bingo/mods/bingo-2.9.6+mc1.20.1.jar": "bingo 2.9.6 jar",
      "Bingo/mods/fabric-api-0.92.2+1.20.1.jar": "fabric api 0.92.2 jar",
      "Bingo/mods/lithium-fabric-mc1.20.1-0.11.2.jar": "lithium 0.11.2 jar",
      "Bingo/mods/c2me-fabric-mc1.20.1-0.2.0.jar": "not a jar that can be read",
      "Bingo/world/datapacks/hi_drehmal.zip": "a datapack",
    }),
  );
  await page.getByLabel("Server archive").setInputFiles({ name: "bingo.tar.gz", mimeType: "application/gzip", buffer: archive });
  await expect(page.getByTestId("archive-summary")).toContainText("4 mods");
  // The import itself, and the uploads of what Modrinth does not have, are
  // the panel's to do behind it; here they are taken as done.
  await page.route(`**/api/v1/orgs/${slug}/servers/bingo/import?*`, async (route) => route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/bingo`) }));
  await page.route(new RegExp(`/api/v1/orgs/${slug}/servers/bingo/content\\?`), async (route) => route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/bingo`) }));
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Create without a whitelist" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/bingo$`));
  await expect(page.getByText("Bingo is set up")).toBeVisible();

  await page.getByRole("link", { name: "Content", exact: true }).click();
  const mods = page.getByRole("region", { name: "Mods", exact: true });
  // What the form listed to keep up to date, and what was found in its
  // folders besides, each once: Modrinth's names, at the versions it had.
  for (const title of ["Yet Another Bingo", "Fabric API", "Lithium", "WI Zoom", "Animatica", "c2me-fabric-mc1.20.1-0.2.0"]) {
    await expect(mods.getByText(title, { exact: true })).toHaveCount(1);
  }
  await expect(mods.getByRole("listitem")).toHaveCount(6);
  await expect(page.getByRole("region", { name: "Datapacks", exact: true }).getByText("hi_drehmal", { exact: true })).toHaveCount(1);
  const { spec } = await api("owner").get(`/orgs/${slug}/servers/bingo`);
  // Those Modrinth has, as the form listed them; the rest taken from the
  // server's files as uploads.
  expect(spec.mods.map((m: { source: string; project: string; version?: string }) => `${m.source} ${m.project}${m.version ? `@${m.version}` : ""}`).sort()).toEqual([
    "modrinth P0000101@V0000101",
    "modrinth P0000102@V0000102",
    "modrinth P0000103@V0000103",
    "upload WI-Zoom-1.5-MC1.20.1.jar",
    "upload animatica-0.6+1.20.jar",
    "upload bern.zip",
    "upload c2me-fabric-mc1.20.1-0.2.0.jar",
    "upload hi_drehmal.zip",
  ]);
});

test("a server run by Fabric's launcher is known by the game jar it keeps", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  const archive = zip({
    "srv/server.properties": "motd=Launched\n",
    "srv/fabric-server-launch.jar": "jar",
    "srv/libraries/net/fabricmc/fabric-loader/0.16.5/fabric-loader-0.16.5.jar": "jar",
    "srv/versions/1.21.4/server-1.21.4.jar": "jar",
  });
  await page.getByLabel("Server archive").setInputFiles({ name: "launched.zip", mimeType: "application/zip", buffer: archive });
  await expect(page.getByTestId("archive-summary")).toContainText("no world");
  await expect(page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Fabric/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
});

test("a server's jar with a plain name says inside which game and software it is", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  const type = page.getByRole("group", { name: "Server type" });
  // Mojang's, as its versions.list says.
  const vanilla = zip({ "META-INF/versions.list": "abc\t1.21.4\t1.21.4/server-1.21.4.jar\n", "version.json": '{"id":"1.21.4"}' });
  await page.getByLabel("Server archive").setInputFiles({ name: "plain.zip", mimeType: "application/zip", buffer: zip({ "srv/server.properties": "motd=Plain\n", "srv/server.jar": vanilla }) });
  await expect(page.getByTestId("archive-summary")).toBeVisible();
  await expect(type.getByRole("button", { name: /^Vanilla/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  // Paper's, renamed: Paper, of the game it holds.
  await page.getByRole("button", { name: "Remove the archive" }).click();
  const paper = zip({ "META-INF/versions.list": "abc\t1.21.3\t1.21.3/paper-1.21.3.jar\n" });
  await page.getByLabel("Server archive").setInputFiles({ name: "renamed.zip", mimeType: "application/zip", buffer: zip({ "srv/server.properties": "motd=Renamed\n", "srv/server.jar": paper }) });
  await expect(type.getByRole("button", { name: /^Paper/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.3");
  // An older one of Mojang's, with only its version.json.
  await page.getByRole("button", { name: "Remove the archive" }).click();
  const old = zip({ "version.json": '{"id":"1.16.5","name":"1.16.5"}' });
  await page.getByLabel("Server archive").setInputFiles({ name: "old.tar.gz", mimeType: "application/gzip", buffer: gzipSync(tar({ "server.properties": "motd=Old\n", "minecraft.jar": old })) });
  await expect(type.getByRole("button", { name: /^Vanilla/ })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByLabel("Game version")).toHaveValue("1.16.5");
});

test("an import the panel turns down takes its server away again, and says why", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await page.getByLabel("Server archive").setInputFiles({ name: "broken.zip", mimeType: "application/zip", buffer: zip({ "server.properties": "", "world/level.dat": levelDat("1.21.4"), "server.jar": "jar" }) });
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await page.route(`**/api/v1/orgs/${slug}/servers/broken/import?*`, (route) =>
    route.fulfill({ status: 400, json: { code: "invalid", message: "Could not unpack the archive: Truncated input file." } }),
  );
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Create without a whitelist" }).click();
  await expect(page.getByRole("region", { name: "Setting up broken" })).toContainText("Could not import broken: Could not unpack the archive: Truncated input file. Nothing was kept.");
  expect(await api("owner").get(`/orgs/${slug}/servers`)).toEqual([]);
  // Its page, where the form went on to, says it is gone.
  await expect(page.getByText(/The server may have been deleted/)).toBeVisible();
});

test("an archive is sent in parts, and a part lost on the way is sent again from where it got to", async ({ page, as, org, browserName }) => {
  test.setTimeout(60_000);
  const slug = await org([]);
  await as("owner");
  const sent = await parts(page);
  // Larger than a part.
  const archive = zip({ "server.properties": "motd=Big\n", "world/level.dat": levelDat("1.21.4"), "world/region/r.0.0.mca": Buffer.alloc(40 << 20, 7), "server.jar": "jar" });
  // The second part is lost once, its answer never heard.
  let lost = false;
  await page.route(/\/servers\/big\/import\/upload\?.*offset=[1-9]/, (route) => {
    if (lost) return route.fallback();
    lost = true;
    return route.abort("connectionreset");
  });
  let imported: URLSearchParams | null = null;
  await page.route(`**/api/v1/orgs/${slug}/servers/big/import?*`, async (route) => {
    imported = new URL(route.request().url()).searchParams;
    await route.fulfill({ json: await (await page.request.get(`/api/v1/orgs/${slug}/servers/big`)).json() });
  });
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await page.getByLabel("Server archive").setInputFiles({ name: "big.zip", mimeType: "application/zip", buffer: archive });
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Create without a whitelist" }).click();
  await expect.poll(() => imported?.get("from") ?? null, { timeout: 20_000 }).toBe("upload");
  expect(imported!.get("size")).toBe(String(archive.length));
  expect(lost).toBe(true);
  expect(sent.got("big")?.length).toBe(archive.length);
  if (browserName === "chromium") expect(sent.got("big")?.equals(archive)).toBe(true);
  expect(sent.offsets).toEqual([0, 32 << 20]);
  // All of one upload, which is the one imported.
  expect(new Set(sent.names).size).toBe(1);
  expect(sent.names[0]).toMatch(/^[0-9a-f]{32}$/);
  expect(imported!.get("upload")).toBe(sent.names[0]);
});

test("a part the panel gave up on for stopping partway is sent again, and the import goes through", async ({ page, as, org }) => {
  test.setTimeout(60_000);
  const slug = await org([]);
  await as("owner");
  const sent = await parts(page);
  const archive = zip({ "server.properties": "motd=Stalled\n", "world/level.dat": levelDat("1.21.4"), "world/region/r.0.0.mca": Buffer.alloc(40 << 20, 3), "server.jar": "jar" });
  // The second part stops arriving twice, and the panel says so each time.
  let stalled = 0;
  await page.route(/\/servers\/stalled\/import\/upload\?.*offset=[1-9]/, (route) => {
    if (route.request().method() !== "PUT" || stalled >= 2) return route.fallback();
    stalled++;
    return route.fulfill({ status: 408, json: { code: "stalled", message: "The upload stopped. Try again." } });
  });
  let imported: URLSearchParams | null = null;
  await page.route(`**/api/v1/orgs/${slug}/servers/stalled/import?*`, async (route) => {
    imported = new URL(route.request().url()).searchParams;
    await route.fulfill({ json: await (await page.request.get(`/api/v1/orgs/${slug}/servers/stalled`)).json() });
  });
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await page.getByLabel("Server archive").setInputFiles({ name: "stalled.zip", mimeType: "application/zip", buffer: archive });
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Create without a whitelist" }).click();
  await expect.poll(() => imported?.get("from") ?? null, { timeout: 30_000 }).toBe("upload");
  expect(stalled).toBe(2);
  expect(sent.got("stalled")?.length).toBe(archive.length);
  // Sent again from where the first part ended, each time.
  expect(sent.offsets).toEqual([0, 32 << 20]);
  await expect(page.getByText("The upload stopped. Try again.")).toHaveCount(0);
});

test("cancelled while the panel is asked how far it got, nothing is imported", async ({ page, as }) => {
  await as("owner");
  // The part arrives, but its answer is lost; the question after it is
  // answered only once Cancel has been pressed.
  let asking: () => void = () => {};
  const asked = new Promise<void>((r) => (asking = r));
  let answer: () => void = () => {};
  const answered = new Promise<void>((r) => (answer = r));
  let size = 0;
  await page.route(/\/servers\/creative\/import\/upload/, async (route) => {
    if (route.request().method() === "PUT") {
      size = Number(new URL(route.request().url()).searchParams.get("length"));
      return route.abort("connectionreset");
    }
    asking();
    await answered;
    return route.fulfill({ json: { received: size } });
  });
  let imported = false;
  await page.route("**/api/v1/orgs/friends/servers/creative/import?*", (route) => {
    imported = true;
    return route.fulfill({ status: 202, json: {} });
  });
  await page.goto("/o/friends/s/creative/settings");
  await page.getByRole("button", { name: "Replace the world" }).click();
  const dialog = page.getByRole("dialog", { name: "Replace the world?" });
  await dialog.getByLabel("World archive").setInputFiles({ name: "map.zip", mimeType: "application/zip", buffer: zip({ "Map/level.dat": levelDat("1.21.4", "Map"), "Map/region/r.0.0.mca": "x" }) });
  await dialog.getByRole("button", { name: "Replace the world" }).click();
  await asked;
  await dialog.getByRole("status").getByRole("button", { name: "Cancel" }).click();
  answer();
  await expect(dialog.getByText("The upload was stopped. Nothing was changed.")).toBeVisible();
  await page.waitForTimeout(500);
  expect(imported).toBe(false);
});

test("what is not an archive is turned down before anything is sent", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await page.getByLabel("Server archive").setInputFiles({ name: "notes.zip", mimeType: "application/zip", buffer: Buffer.from("just some text, long enough to have a header's worth of bytes in it") });
  await expect(page.getByText("Use a .zip or .tar.gz file.")).toBeVisible();
  // Without one, it cannot be made.
  await page.getByLabel("Display name").fill("Nothing");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page.getByText("Choose an archive.")).toBeVisible();
});

test("a new server starts from a world of one's own", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  await page.getByLabel("Display name").fill("Island");
  await page.getByRole("button", { name: "Upload world" }).click();
  // A single-player save, with the Nether and the End inside it.
  const save = zip({
    "saves/Island Save/level.dat": levelDat("1.21.4", "Island"),
    "saves/Island Save/region/r.0.0.mca": "region",
    "saves/Island Save/DIM-1/region/r.0.0.mca": "nether",
  });
  await page.getByLabel("World archive").setInputFiles({ name: "island.zip", mimeType: "application/zip", buffer: save });
  await expect(page.getByTestId("world-summary")).toContainText("Last opened in 1.21.4");
  await expect(page.getByText("Island", { exact: true })).toBeVisible();
  // Opened in the version it was last opened in, and made already.
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await page.getByRole("button", { name: /World options and more/ }).click();
  await expect(page.getByLabel("Seed")).toBeDisabled();

  let sent: URLSearchParams | null = null;
  await page.route(`**/api/v1/orgs/${slug}/servers/island/import?*`, async (route) => {
    sent = new URL(route.request().url()).searchParams;
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/island`) });
  });
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/island$`));
  await expect(page.getByText("Island is set up")).toBeVisible();
  expect(sent?.get("root")).toBe("saves/Island Save");
  expect(sent?.get("world")).toBe("true");
  // A world has no lists of players of its own to leave out.
  expect(sent?.get("players")).toBeNull();
  const { spec } = await api("owner").get(`/orgs/${slug}/servers/island`);
  expect(spec).toMatchObject({ loader: "paper", version: "1.21.4", state: "Running" });
  expect(spec.properties).not.toHaveProperty("level-seed");
});

test("a world from a newer game than the one picked is warned of", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  await page.getByRole("button", { name: "Upload world" }).click();
  await page.getByLabel("World archive").setInputFiles({ name: "new.zip", mimeType: "application/zip", buffer: zip({ "level.dat": levelDat("26.3") }) });
  await expect(page.getByLabel("Game version")).toHaveValue("26.3");
  await expect(page.getByText(/cannot open the world/)).toHaveCount(0);
  await page.getByLabel("Game version").selectOption("1.21.4");
  await expect(page.getByText("The world was last opened in 26.3. 1.21.4 cannot open the world, so the server will not start.")).toBeVisible();
  // Removed, it is no longer used, and without one it says so.
  await page.getByRole("button", { name: "Remove the world" }).click();
  await expect(page.getByTestId("world-summary")).toHaveCount(0);
  await expect(page.getByText(/cannot open the world/)).toHaveCount(0);
  await page.getByLabel("Display name").fill("Later");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page.getByText("Choose a world, or make a new one.")).toBeVisible();
});

test("a world uploaded from a newer game than the one picked is asked about first, and sent saying so", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByLabel("Display name").fill("Island");
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  await page.getByRole("button", { name: "Upload world" }).click();
  await page.getByLabel("World archive").setInputFiles({ name: "new.zip", mimeType: "application/zip", buffer: zip({ "level.dat": levelDat("26.3") }) });
  await expect(page.getByLabel("Game version")).toHaveValue("26.3");
  await page.getByLabel("Game version").selectOption("1.21.4");
  let sent: URLSearchParams | null = null;
  await page.route(`**/api/v1/orgs/${slug}/servers/island/import?*`, async (route) => {
    sent = new URL(route.request().url()).searchParams;
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/island`) });
  });
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  const dialog = page.getByRole("dialog", { name: "Open a 26.3 world in 1.21.4?" });
  await expect(dialog).toContainText("The world was last opened in 26.3. 1.21.4 cannot open the world, so the server will not start.");
  // Nothing is made unless asked to.
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  expect((await api("owner").get(`/orgs/${slug}/servers`)).map((s: { name: string }) => s.name)).toEqual([]);
  await page.getByRole("button", { name: "Create server" }).click();
  await dialog.getByRole("button", { name: "Create server anyway" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/island$`));
  await expect(page.getByText("Island is set up")).toBeVisible();
  expect(sent!.get("version")).toBe("26.3");
  expect(sent!.get("newerWorld")).toBe("true");
  expect((await api("owner").get(`/orgs/${slug}/servers/island`)).spec.version).toBe("1.21.4");
});

test("a world uploaded from the game picked or an older one is not asked about", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByLabel("Display name").fill("Island");
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  await page.getByRole("button", { name: "Upload world" }).click();
  await page.getByLabel("World archive").setInputFiles({ name: "old.zip", mimeType: "application/zip", buffer: zip({ "level.dat": levelDat("1.21.4") }) });
  await expect(page.getByLabel("Game version")).toHaveValue("1.21.4");
  await page.getByLabel("Game version").selectOption("26.3");
  let sent: URLSearchParams | null = null;
  await page.route(`**/api/v1/orgs/${slug}/servers/island/import?*`, async (route) => {
    sent = new URL(route.request().url()).searchParams;
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/island`) });
  });
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/island$`));
  await expect(page.getByText("Island is set up")).toBeVisible();
  expect(sent!.get("version")).toBe("1.21.4");
  expect(sent!.get("newerWorld")).toBeNull();
});

test("an archive with no world in it says so", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Vanilla/ }).click();
  await page.getByRole("button", { name: "Upload world" }).click();
  await page.getByLabel("World archive").setInputFiles({ name: "pics.zip", mimeType: "application/zip", buffer: zip({ "a.png": "png" }) });
  await expect(page.getByText("No world in this archive: there is no level.dat.")).toBeVisible();
});

test("an archive picked can be taken away again", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await page.getByLabel("Server archive").setInputFiles({ name: "mine.zip", mimeType: "application/zip", buffer: zip({ "server.properties": "", "world/level.dat": levelDat("1.21.4"), "server.jar": "jar" }) });
  await expect(page.getByTestId("archive-summary")).toBeVisible();
  await page.getByRole("button", { name: "Remove the archive" }).click();
  await expect(page.getByTestId("archive-summary")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Choose an archive" })).toBeVisible();
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await expect(page.getByText("Choose an archive.")).toBeVisible();
});

test("a connection lost during an import keeps the server, which may have it", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  // Packed with ./ in front of every name, as some tools do.
  await page.getByLabel("Server archive").setInputFiles({ name: "dotted.zip", mimeType: "application/zip", buffer: zip({ "./server.properties": "", "./world/level.dat": levelDat("1.21.4"), "./server.jar": "jar" }) });
  await expect(page.getByTestId("archive-summary")).toContainText('world "world"');
  let root: string | null = "unset";
  await page.route(`**/api/v1/orgs/${slug}/servers/dotted/import?*`, (route) => {
    root = new URL(route.request().url()).searchParams.get("root");
    return route.abort("connectionreset");
  });
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Create without a whitelist" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/dotted$`));
  await expect(page.getByRole("region", { name: "Setting up dotted" })).toContainText(/Lost touch with the panel while importing dotted/);
  expect(root ?? "").toBe("");
  const { spec } = await api("owner").get(`/orgs/${slug}/servers/dotted`);
  // Not started: whether its files are in is not known here.
  expect(spec.state).toBe("Stopped");
});

test("a .tar cut short is turned down", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  await page.goto(`/o/${slug}/new`);
  await page.getByRole("button", { name: "Import", exact: true }).click();
  const whole = tar({ "server.properties": "motd=x\n", "world/level.dat": levelDat("1.21.4") });
  await page.getByLabel("Server archive").setInputFiles({ name: "cut.tar", mimeType: "application/x-tar", buffer: whole.subarray(0, 700) });
  await expect(page.getByText("This archive is cut short.")).toBeVisible();
});

test("a stopped server's world can be replaced with one of one's own, saying what it is first", async ({ page, as }) => {
  await as("owner");
  // Answered once the archive is in; the panel says later how it went.
  let ended = "";
  await page.route("**/api/v1/events?*", (route) =>
    route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: ended ? `event: operation.done\ndata: ${ended}\n\n` : "event: waiting\ndata: null\n\n" }),
  );
  // Not while it runs.
  await page.goto("/o/friends/s/survival/settings");
  await expect(page.getByRole("button", { name: "Replace the world" })).toBeDisabled();
  await expect(page.getByText("Stop the server to replace or delete the world.")).toBeVisible();

  await page.goto("/o/friends/s/creative/settings");
  await page.getByRole("button", { name: "Replace the world" }).click();
  const dialog = page.getByRole("dialog", { name: "Replace the world?" });
  await expect(dialog).toContainText("A snapshot is taken first.");
  const replace = dialog.getByRole("button", { name: "Replace the world" });
  await expect(replace).toBeDisabled();
  // One with no world in it is turned down before anything is sent.
  await dialog.getByLabel("World archive").setInputFiles({ name: "notes.zip", mimeType: "application/zip", buffer: zip({ "notes.txt": "hello" }) });
  await expect(dialog.getByText("No world in this archive: there is no level.dat.")).toBeVisible();
  await expect(replace).toBeDisabled();

  await dialog.getByLabel("World archive").setInputFiles({ name: "map.zip", mimeType: "application/zip", buffer: zip({ "Map/level.dat": levelDat("1.21.5", "Adventure Map"), "Map/region/r.0.0.mca": "x" }) });
  await expect(dialog.getByTestId("world-summary")).toContainText('World "Adventure Map" · last opened in 1.21.5');
  await expect(dialog.getByText("The world was last opened in 1.21.5. 1.21.4 cannot open the world, so the server will not start.")).toBeVisible();
  let sent: URL | null = null;
  await page.route("**/api/v1/orgs/friends/servers/creative/import?*", async (route) => {
    sent = new URL(route.request().url());
    await route.fulfill({ status: 202, json: await (await page.request.get("/api/v1/orgs/friends/servers/creative")).json() });
  });
  // Asked first, as the server's version cannot open it: nothing is sent unless asked to.
  await replace.click();
  const ask = page.getByRole("dialog", { name: "Open a 1.21.5 world in 1.21.4?" });
  await expect(ask).toContainText("The world was last opened in 1.21.5. 1.21.4 cannot open the world, so the server will not start.");
  await ask.getByRole("button", { name: "Cancel" }).click();
  await expect(ask).toHaveCount(0);
  await expect(dialog).toBeVisible();
  expect(sent).toBeNull();
  await replace.click();
  await ask.getByRole("button", { name: "Replace the world anyway" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText(/Replaced the world/)).toHaveCount(0);
  expect(sent).not.toBeNull();
  const params = (sent as unknown as URL).searchParams;
  expect([params.get("root"), params.get("world"), params.get("replace"), params.get("wait")]).toEqual(["Map", "true", "true", null]);
  expect([params.get("version"), params.get("newerWorld")]).toEqual(["1.21.5", "true"]);
  ended = JSON.stringify({ kind: "import", org: "friends", server: "creative" });
  await expect(page.getByText("Replaced the world of Creative")).toBeVisible({ timeout: 15_000 });
});

test("a world that could not be put in place after it was sent says so when the panel is done", async ({ page, as }) => {
  await as("owner");
  let ended = "";
  await page.route("**/api/v1/events?*", (route) =>
    route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: ended ? `event: operation.done\ndata: ${ended}\n\n` : "event: waiting\ndata: null\n\n" }),
  );
  await page.goto("/o/friends/s/creative/settings");
  await page.getByRole("button", { name: "Replace the world" }).click();
  const dialog = page.getByRole("dialog", { name: "Replace the world?" });
  await dialog.getByLabel("World archive").setInputFiles({ name: "map.zip", mimeType: "application/zip", buffer: zip({ "level.dat": levelDat("1.21"), "region/r.0.0.mca": "x" }) });
  await expect(dialog.getByTestId("world-summary")).toBeVisible();
  await page.route("**/api/v1/orgs/friends/servers/creative/import?*", async (route) =>
    route.fulfill({ status: 202, json: await (await page.request.get("/api/v1/orgs/friends/servers/creative")).json() }),
  );
  await dialog.getByRole("button", { name: "Replace the world" }).click();
  await expect(dialog).toHaveCount(0);
  // Another tab, or a page that did not send it, says nothing of it.
  const other = await page.context().newPage();
  await other.route("**/api/v1/events?*", (route) =>
    route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: ended ? `event: operation.done\ndata: ${ended}\n\n` : "event: waiting\ndata: null\n\n" }),
  );
  await other.goto("/o/friends/s/creative");
  ended = JSON.stringify({ kind: "import", org: "friends", server: "creative", error: "the current world could not be saved first, so nothing was changed: the server's files are not reachable" });
  await expect(page.getByText("Replacing the world of Creative failed: the current world could not be saved first, so nothing was changed: the server's files are not reachable")).toBeVisible({ timeout: 15_000 });
  await other.waitForTimeout(4_000);
  await expect(other.getByText(/Replacing the world/)).toHaveCount(0);
});

test("a world the panel would not take in place of a server's says why, and nothing is changed", async ({ page, as }) => {
  await as("owner");
  await page.goto("/o/friends/s/creative/settings");
  await page.getByRole("button", { name: "Replace the world" }).click();
  const dialog = page.getByRole("dialog", { name: "Replace the world?" });
  // An older world is upgraded by the game: nothing to warn of.
  await dialog.getByLabel("World archive").setInputFiles({ name: "map.zip", mimeType: "application/zip", buffer: zip({ "level.dat": levelDat("1.21"), "region/r.0.0.mca": "x" }) });
  await expect(dialog.getByTestId("world-summary")).toContainText("last opened in 1.21 ·");
  await expect(dialog.getByText(/This server runs/)).toHaveCount(0);
  await page.route("**/api/v1/orgs/friends/servers/creative/import?*", (route) =>
    route.fulfill({ status: 502, json: { code: "snapshot_failed", message: "The current world could not be saved first, so nothing was changed." } }),
  );
  await dialog.getByRole("button", { name: "Replace the world" }).click();
  await expect(dialog.getByText("The current world could not be saved first, so nothing was changed.")).toBeVisible();
  await expect(dialog).toBeVisible();
});

test("a replaced world whose end is heard before the panel's answer is still told of, and only then", async ({ page, as }) => {
  await as("owner");
  const done = JSON.stringify({ kind: "import", org: "friends", server: "creative" });
  // The end is said on every stream from the start, as for an import by
  // someone else a moment ago: not told of, as nothing here waits on it.
  await page.route("**/api/v1/events?*", (route) =>
    route.fulfill({ status: 200, headers: { "Content-Type": "text/event-stream" }, body: `event: operation.done\ndata: ${done}\n\n` }),
  );
  await page.goto("/o/friends/s/creative/settings");
  await page.waitForTimeout(4_000);
  await expect(page.getByText(/Replaced the world/)).toHaveCount(0);

  await page.getByRole("button", { name: "Replace the world" }).click();
  const dialog = page.getByRole("dialog", { name: "Replace the world?" });
  await dialog.getByLabel("World archive").setInputFiles({ name: "map.zip", mimeType: "application/zip", buffer: zip({ "level.dat": levelDat("1.21"), "region/r.0.0.mca": "x" }) });
  await expect(dialog.getByTestId("world-summary")).toBeVisible();
  // Answered only after the stream has said it ended.
  let answer = () => {};
  const answered = new Promise<void>((resolve) => {
    answer = resolve;
  });
  await page.route("**/api/v1/orgs/friends/servers/creative/import?*", async (route) => {
    await answered;
    await route.fulfill({ status: 202, json: await (await page.request.get("/api/v1/orgs/friends/servers/creative")).json() });
  });
  await dialog.getByRole("button", { name: "Replace the world" }).click();
  await page.waitForTimeout(4_000);
  await expect(page.getByText(/Replaced the world/)).toHaveCount(0);
  answer();
  await expect(page.getByText("Replaced the world of Creative")).toBeVisible();
  await expect(page.getByText("Replaced the world of Creative")).toHaveCount(1);
});

test("a stopped server held while the panel puts its files in place cannot be started, or its world replaced", async ({ page, as }) => {
  await as("owner");
  const held = (s: { name: string; status: object }) => (s.name === "creative" ? { ...s, status: { ...s.status, phase: "Stopped", message: "Importing files." } } : s);
  await page.route("**/api/v1/orgs/friends/servers", async (route) => route.fulfill({ json: (await (await route.fetch()).json()).map(held) }));
  await page.route("**/api/v1/orgs/friends/servers/creative", async (route) => route.fulfill({ json: held(await (await route.fetch()).json()) }));
  await page.goto("/o/friends/s/creative/settings");
  await expect(page.getByRole("main").getByRole("button", { name: "Start", exact: true })).toBeDisabled();
  await expect(page.getByRole("button", { name: "Replace the world" })).toBeDisabled();
});

test("a template is given a world of one's own, kept with it, as a server is", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  let made: unknown = null;
  let kept: URLSearchParams | null = null;
  // Sent in parts beside the organization's snapshots, then taken from there.
  let sent = 0;
  await page.route(new RegExp(`/api/v1/orgs/${slug}/uploads\\?`), (route) => {
    const length = Number(new URL(route.request().url()).searchParams.get("length") ?? 0);
    sent += length;
    return route.fulfill({ json: { received: sent } });
  });
  await page.route(`**/api/v1/orgs/${slug}/templates`, (route) => {
    if (route.request().method() !== "POST") return route.fulfill({ json: [] });
    made = route.request().postDataJSON();
    return route.fulfill({ status: 201, json: { id: "t9" } });
  });
  await page.route(`**/api/v1/orgs/${slug}/templates/t9/world?*`, (route) => {
    kept = new URL(route.request().url()).searchParams;
    return route.fulfill({ json: {} });
  });
  await page.goto(`/o/${slug}/templates/new`);
  await page.getByRole("group", { name: "Server type" }).getByRole("button", { name: /^Paper/ }).click();
  await page.getByLabel("Name", { exact: true }).fill("Island");
  await page.getByRole("group", { name: "World", exact: true }).getByRole("button", { name: "Upload world" }).click();
  const save = zip({ "saves/Island Save/level.dat": levelDat("1.21.4", "Island"), "saves/Island Save/region/r.0.0.mca": "region" });
  await page.getByLabel("World archive").setInputFiles({ name: "island.zip", mimeType: "application/zip", buffer: save });
  await expect(page.getByTestId("world-summary")).toContainText("Last opened in 1.21.4");
  await page.getByRole("button", { name: "Create template" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/templates$`));
  expect(made).toMatchObject({ name: "Island", spec: { loader: "paper" } });
  expect(kept).not.toBeNull();
  expect(Object.fromEntries(kept!)).toEqual({ root: "saves/Island Save", name: "Island", version: "1.21.4", file: "island.zip", upload: expect.stringMatching(/^[0-9a-f]{32}$/), size: String(save.length) });
  expect(sent).toBe(save.length);
});

test("a server made from a template with a world of its own is given it once it is made", async ({ page, as, org, api }) => {
  const slug = await org([]);
  await as("owner");
  const island = {
    id: "t9", name: "Island", description: "", createdBy: "owner", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), current: null, versions: [],
    settingsOnly: true, spec: { loader: "paper", version: "1.21.4", resources: { memory: "2Gi" }, storage: { size: "5Gi" } },
    world: "own", ownWorld: { root: "saves/Island Save", name: "Island", version: "1.21.4", file: "island.zip", size: 4096 },
  };
  await page.route(new RegExp(`/api/v1/orgs/${slug}/templates(/t9)?$`), (route) => route.fulfill({ json: route.request().url().endsWith("/t9") ? island : [island] }));
  let sent: URLSearchParams | null = null;
  await page.route(`**/api/v1/orgs/${slug}/servers/island/import?*`, async (route) => {
    sent = new URL(route.request().url()).searchParams;
    await route.fulfill({ json: await api("owner").get(`/orgs/${slug}/servers/island`) });
  });
  await page.goto(`/o/${slug}/new?from=template:t9`);
  // Its world, kept with the template, is the one it is given.
  const worldChoice = page.getByRole("group", { name: "World", exact: true });
  await expect(worldChoice.getByRole("button", { name: "Upload world" })).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByTestId("world-summary")).toContainText("kept with the template");
  await page.getByRole("checkbox", { name: /End User License Agreement/ }).check();
  await page.getByRole("button", { name: "Create server" }).click();
  await page.getByRole("button", { name: "Create without a whitelist" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/s/island$`));
  await expect(page.getByText("Island is set up")).toBeVisible();
  expect(sent).not.toBeNull();
  expect(Object.fromEntries(sent!)).toMatchObject({ world: "true", template: "t9" });
});

test("a template's own world is taken away in its form, for its servers to start new ones", async ({ page, as, org }) => {
  const slug = await org([]);
  await as("owner");
  const island = {
    id: "t9", name: "Island", description: "", createdBy: "owner", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString(), current: null, versions: [],
    settingsOnly: true, spec: { loader: "paper", version: "1.21.4", resources: { memory: "2Gi" }, storage: { size: "5Gi" } },
    world: "own", ownWorld: { root: "", name: "Island", size: 4096 },
  };
  const calls: string[] = [];
  await page.route(new RegExp(`/api/v1/orgs/${slug}/templates(/t9(/world)?)?$`), (route) => {
    const req = route.request();
    if (req.method() !== "GET") calls.push(`${req.method()} ${new URL(req.url()).pathname.replace(`/api/v1/orgs/${slug}`, "")}`);
    return route.fulfill({ json: req.url().endsWith("/templates") ? [island] : island });
  });
  await page.goto(`/o/${slug}/templates/t9/edit`);
  await expect(page.getByTestId("world-summary")).toContainText("kept with the template");
  await page.getByRole("button", { name: "Remove the world" }).click();
  // None chosen in its place: one is asked for, or a new one.
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Choose a world, or make a new one.")).toBeVisible();
  await page.getByRole("group", { name: "World", exact: true }).getByRole("button", { name: "New world" }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${slug}/templates$`));
  expect(calls).toEqual(["PATCH /templates/t9", "DELETE /templates/t9/world"]);
});
