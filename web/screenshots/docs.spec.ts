import type { Page } from "@playwright/test";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "../tests/panel";

// Pictures of the panel for the documentation, written to docs/images.
// The test panel's seeded organization "friends" is what they show.

const shot = async (page: Page, name: string) => {
  // Nothing still moving: no caret, no spinner half-way round.
  await page.waitForLoadState("networkidle").catch(() => {});
  // Every player's head on the page drawn, not still on its way.
  await expect
    .poll(() => page.locator('img[src*="/players/"]').evaluateAll((imgs) => imgs.every((i) => (i as HTMLImageElement).complete && (i as HTMLImageElement).naturalWidth > 0)))
    .toBe(true);
  await page.screenshot({ path: `../docs/images/${name}.png`, animations: "disabled", caret: "hide" });
};

// What the test panel's stand-in for Modrinth answers is written for tests;
// these are written for people.
const packs: Record<string, [author: string, description: string]> = {
  "Adventure Pack": ["Wanderers", "Dungeons, new places and quests to take on with friends."],
  "Tech Pack": ["Gearworks", "Machines, power and factories, from the first gear up."],
  "Cozy Pack": ["Hearth", "Farming, cooking and building, at an easy pace."],
};
const plugins: [title: string, author: string, description: string, downloads: number][] = [
  ["LuckPerms", "Luck", "A permissions plugin for Minecraft servers.", 3_800_000],
  ["EssentialsX", "EssentialsX", "Homes, warps, kits and the commands every server needs.", 3_100_000],
  ["WorldEdit", "EngineHub", "An in-game map editor for building and fixing large areas.", 2_900_000],
  ["CoreProtect", "Intelli", "Logs every block change, and rolls back griefing.", 2_400_000],
  ["Chunky", "pop4959", "Pre-generates chunks, quickly and efficiently.", 2_100_000],
  ["spark", "lucko", "A performance profiler for servers and clients.", 1_900_000],
  ["Vault", "MilkBowl", "The bridge between economy and permissions plugins.", 1_700_000],
  ["BlueMap", "Blue", "A 3D map of your world, in the browser.", 1_200_000],
];

// The test panel cannot reach Mojang for players' skins, so their heads are
// faces of our own (screenshots/heads, 8 pixels square as the panel makes
// them): each player one of their own, in the order first asked for.
const heads = join("screenshots", "heads");
const faceFiles = readdirSync(heads).sort();
const faces = new Map<string, Buffer>();
const faceOf = (uuid: string) => {
  if (!faces.has(uuid)) faces.set(uuid, readFileSync(join(heads, faceFiles[faces.size % faceFiles.length])));
  return faces.get(uuid) as Buffer;
};

/** Waits for this many players' heads to be drawn. */
const expectFaces = (page: Page, count: number) =>
  expect
    .poll(() => page.locator('main img[src*="/players/"]').evaluateAll((imgs) => imgs.filter((i) => (i as HTMLImageElement).naturalWidth > 0).length))
    .toBe(count);

test.beforeEach(async ({ as, api, page }) => {
  await as("owner");
  // The setup steps have a picture of their own: the seeded organization's
  // are hidden, as their owner would have them, so no other picture has them.
  const me = await api("owner").get<{ user: { id: string } }>("/me");
  await page.addInitScript((user) => localStorage.setItem(`avsys.setup.hidden.${user}.friends`, "1"), me.user.id);
  await page.route("**/api/v1/players/*/head?*", (route) =>
    route.fulfill({ body: faceOf(new URL(route.request().url()).pathname.split("/").at(-2) ?? ""), contentType: "image/png" }),
  );
  await page.route("**/api/v1/catalog/modrinth/search?*", async (route) => {
    const res = await (await route.fetch()).json();
    if (/plugin/.test(decodeURIComponent(new URL(route.request().url()).search))) {
      const like = res.hits[0];
      res.hits = plugins.map(([title, author, description, downloads], i) => ({
        ...like,
        project_id: `docs${i}`,
        slug: title.toLowerCase(),
        title,
        author,
        description,
        downloads,
        project_type: "plugin",
      }));
      res.total_hits = plugins.length;
    }
    for (const hit of res.hits) {
      const pack = packs[hit.title];
      if (pack) [hit.author, hit.description] = pack;
      hit.downloads = Math.abs(hit.downloads);
      hit.follows = Math.abs(hit.follows ?? 0);
    }
    await route.fulfill({ json: res });
  });
});

test("servers", async ({ page }) => {
  await page.goto("/o/friends");
  await expect(page.getByRole("listitem").filter({ hasText: "Lobby" })).toContainText("Asleep");
  await shot(page, "servers");
});

test("servers in groups", async ({ page }) => {
  // Groups of the panel's answers only: the test panel stays as the tests have it.
  const groups = [
    { id: "g-events", name: "Events", color: "gold" },
    { id: "g-tests", name: "Tests", color: "teal" },
  ];
  const into: Record<string, string> = { lobby: "g-events", survival: "g-events", creative: "g-tests" };
  await page.route("**/api/v1/orgs/friends/groups", (route) => route.fulfill({ json: groups }));
  await page.route("**/api/v1/orgs/friends/servers", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const list = await (await route.fetch()).json();
    await route.fulfill({ json: list.map((s: { name: string }) => ({ ...s, group: into[s.name] ?? "" })) });
  });
  await page.goto("/o/friends");
  await expect(page.getByRole("region", { name: "Events" })).toBeVisible();
  await shot(page, "servers-groups");
});

test("archiving a server", async ({ page }) => {
  await page.goto("/o/friends");
  await page.getByRole("button", { name: "More for creative" }).click();
  await page.getByRole("menuitem", { name: "Archive" }).click();
  const dialog = page.getByRole("dialog", { name: "Archive creative?" });
  await dialog.getByText("Archive and free space").click();
  await expect(dialog).toContainText("Unarchiving puts back its newest snapshot");
  await shot(page, "archive-server");
});

test("setup steps", async ({ page, org }) => {
  // An organization just made, as its owner finds it.
  await page.goto(`/o/${await org([])}`);
  const card = page.getByRole("region", { name: "Finish setting up" });
  await expect(card.locator("[data-step]")).toHaveCount(4);
  await page.waitForLoadState("networkidle").catch(() => {});
  await card.screenshot({ path: "../docs/images/setup-steps.png", animations: "disabled" });
});

test("new server", async ({ page }) => {
  await page.goto("/o/friends/new");
  await expect(page.getByRole("heading", { name: "New server" })).toBeVisible();
  await shot(page, "new-server");
});

test("modpack", async ({ page }) => {
  await page.goto("/o/friends/new");
  await page.getByRole("button", { name: "Modpack" }).first().click();
  await expect(page.getByText("Adventure Pack").first()).toBeVisible();
  await shot(page, "modpack");
});

// Nothing runs on the test panel, so the console and the files are what a
// running Paper server would show.
const log = [
  "[18:02:11 INFO]: Starting minecraft server version 1.21.4",
  "[18:02:11 INFO]: Loading properties",
  "[18:02:11 INFO]: This server is running Paper version 1.21.4-232 (MC: 1.21.4)",
  "[18:02:12 INFO]: Using 4 threads for Netty based IO",
  "[18:02:14 INFO]: [LuckPerms] Loading server plugin LuckPerms v5.5.0",
  "[18:02:15 INFO]: Preparing level \"world\"",
  "[18:02:17 INFO]: Preparing spawn area: 100%",
  "[18:02:18 INFO]: Done (6.912s)! For help, type \"help\"",
  "[18:03:41 INFO]: Steve joined the game",
  "[18:05:12 INFO]: Alex joined the game",
  "[18:05:30 INFO]: <Alex> anyone up for the nether?",
  "[18:05:44 INFO]: <Steve> sure, meet at spawn",
];

const properties = `# Minecraft server properties
allow-flight=false
difficulty=normal
enable-command-block=false
gamemode=survival
hardcore=false
max-players=20
motd=Friends' survival world
online-mode=true
pvp=true
simulation-distance=10
spawn-protection=0
view-distance=12
white-list=true
`;

test("a server's page", async ({ page }) => {
  await page.route("**/api/v1/orgs/friends/servers/survival/console", (route) =>
    route.fulfill({
      headers: { "Content-Type": "text/event-stream" },
      body: `event: reset\ndata: null\n\nevent: lines\ndata: ${JSON.stringify(log)}\n\n`,
    }),
  );
  await page.goto("/o/friends/s/survival");
  await expect(page.getByText("meet at spawn")).toBeVisible();
  await shot(page, "server");
});

test("completing a command", async ({ page }) => {
  await page.route("**/api/v1/orgs/friends/servers/survival/console", (route) =>
    route.fulfill({
      headers: { "Content-Type": "text/event-stream" },
      body: `event: reset\ndata: null\n\nevent: lines\ndata: ${JSON.stringify(log)}\n\n`,
    }),
  );
  await page.goto("/o/friends/s/survival");
  await expect(page.getByText("meet at spawn")).toBeVisible();
  const line = page.getByRole("combobox", { name: "Server command" });
  // The panel makes the game's commands the first time they are asked for.
  await expect(async () => {
    await line.fill("");
    await line.pressSequentially("execute as @a at @s run ti");
    await expect(page.getByRole("option", { name: "time" })).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 15_000 });
  await line.press("ArrowDown");
  await expect(page.getByRole("option", { name: "time", selected: true })).toBeVisible();
  await shot(page, "console-completion");
});

// The console in a server's terminal (mc console): the screen the program
// draws (screenshots/terminal-console.ans, written by cmd/mc's
// TestDocsScreen for the size the terminal has here), played into the
// panel's terminal, a little taller than the other pictures.
test("the console in a terminal", async ({ page }) => {
  await page.setViewportSize({ width: 1200, height: 820 });
  // Drawn the plain way, without the graphics card, so that the picture is
  // the same on every machine it is taken on, and the screen
  // (terminal-console.ans) is made for the size that gives: 101 by 27.
  await page.addInitScript(() => {
    const getContext = HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.getContext = function (this: HTMLCanvasElement, type: string, ...rest: unknown[]) {
      return type === "webgl2" ? null : getContext.call(this, type, ...(rest as []));
    } as typeof getContext;
  });
  const screen = readFileSync(join("screenshots", "terminal-console.ans"));
  let drawn = false;
  await page.routeWebSocket(/\/terminal$/, (ws) => {
    ws.onMessage((message) => {
      if (drawn || typeof message !== "string" || !message.includes("resize")) return;
      drawn = true;
      if (process.env.TERMINAL_SIZE) console.log(message);
      ws.send(screen);
    });
  });
  await page.goto("/o/friends/s/survival/terminal");
  // Drawn in the page, but not read back as text.
  await expect.poll(() => drawn).toBe(true);
  await page.waitForTimeout(500);
  await shot(page, "terminal-console");
});

test("files", async ({ page }) => {
  const tree: Record<string, string[]> = {
    "/": ["config/", "logs/", "plugins/", "world/", "banned-players.json", "eula.txt", "ops.json", "server.properties", "whitelist.json"],
    "/plugins": ["LuckPerms/", "LuckPerms-Bukkit-5.5.0.jar"],
  };
  await page.route("**/api/v1/orgs/friends/servers/survival/files?*", (route) => {
    const dir = new URL(route.request().url()).searchParams.get("path") ?? "/";
    const entries = (tree[dir] ?? []).map((n) => ({
      name: n.replace(/\/$/, ""),
      dir: n.endsWith("/"),
      size: n.endsWith(".jar") ? 1_400_000 : 640,
      modTime: new Date().toISOString(),
    }));
    return route.fulfill({ json: { path: dir, entries } });
  });
  await page.route("**/api/v1/orgs/friends/servers/survival/files/content?*", (route) =>
    route.fulfill({ body: properties, headers: { "Content-Type": "application/octet-stream", ETag: '"1"' } }),
  );
  await page.goto("/o/friends/s/survival/files?file=/server.properties");
  await expect(page.getByText("white-list=true")).toBeVisible();
  await shot(page, "files");
});

test("content", async ({ page }) => {
  await page.goto("/o/friends/s/survival/content");
  await page.getByRole("button", { name: "Add plugins" }).click();
  await expect(page.getByRole("dialog").getByText("EssentialsX", { exact: true })).toBeVisible();
  await shot(page, "content-add");
});

test("content found in a server's folders", async ({ page }) => {
  // Drehmal Bingo, moved in with its mods as files (cmd/avsys-uitest/loose.go).
  await page.goto("/o/club/s/bingo/content");
  await expect(page.getByRole("region", { name: "Mods", exact: true }).getByText("Yet Another Bingo", { exact: true })).toBeVisible();
  await expect
    .poll(() => page.locator('main img[src*="/content/icon"]').evaluateAll((imgs) => imgs.every((i) => (i as HTMLImageElement).naturalWidth > 0) && imgs.length > 0))
    .toBe(true);
  await shot(page, "content-found");
});

test("players", async ({ page, api }) => {
  const list = await api("owner").post<{ id: string; players: { uuid: string; name: string }[] }>("/orgs/friends/player-lists", {
    name: "Regulars",
    names: ["Notch", "jeb_", "Alex", "Dinnerbone", "Grumm"],
    bedrock: ["Tim203", "Redned235"],
  });
  // Faces in the order the list shows them.
  for (const p of [...list.players].sort((a, b) => a.name.localeCompare(b.name))) faceOf(p.uuid);
  await page.goto(`/o/friends/players/${list.id}`);
  await expect(page.getByRole("listitem", { name: "Tim203" })).toBeVisible();
  await expectFaces(page, list.players.length);
  await shot(page, "players");
});

test("players offered while typing a name", async ({ page, api }) => {
  await api("owner").post("/orgs/friends/player-lists", { name: "Event crew", names: ["Dinnerbone", "Grumm", "jeb_", "Notch"] });
  await page.goto("/o/friends/players");
  await page.getByRole("button", { name: "New list" }).click();
  const dialog = page.getByRole("dialog", { name: "New list" });
  await dialog.getByLabel("Name").fill("Builders");
  const box = dialog.getByLabel("Players");
  await box.fill("Notch\nGrumm\n");
  await box.press("End");
  await box.pressSequentially("d");
  await expect(dialog.getByRole("option", { name: "Dinnerbone" })).toBeVisible();
  await shot(page, "player-names");
});

test("an organization's defaults for new servers", async ({ page }) => {
  await page.goto("/o/friends/settings");
  const defaults = page.getByRole("region", { name: "New servers" });
  // Filled in and not saved: the test panel stays as the tests have it.
  await defaults.getByLabel("Server type").selectOption("paper");
  await defaults.getByLabel("Memory (GB)").fill("6");
  await defaults.getByLabel("Message of the day").fill("Friends' server");
  await defaults.getByLabel("View distance").fill("12");
  await defaults.getByLabel("Who can join").selectOption("operator");
  await defaults.getByLabel("Sleep when empty").selectOption("true");
  // No field left looking chosen.
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await page.waitForLoadState("networkidle").catch(() => {});
  await defaults.screenshot({ path: "../docs/images/org-defaults.png", animations: "disabled", caret: "hide" });
});

test("backups", async ({ page }) => {
  await page.goto("/o/friends/backups");
  await expect(page.getByRole("heading", { name: "Backups" })).toBeVisible();
  await shot(page, "backups");
});

test("recently deleted", async ({ page }) => {
  // A snapshot deleted this morning, kept in Recently deleted: answered
  // here, as deleting one in the test panel would change it for the tests.
  const hour = 60 * 60 * 1000;
  const deletedAt = new Date(Date.now() - 5 * hour);
  await page.route("**/api/v1/orgs/friends/bin", (route) =>
    route.fulfill({
      json: {
        available: true,
        days: 7,
        canEmpty: true,
        snapshots: [
          {
            id: "7f3e9a1c".repeat(8),
            time: new Date(Date.now() - 30 * hour).toISOString(),
            server: "creative",
            trigger: "manual",
            by: "admin",
            version: "1.21.4",
            loader: "fabric",
            size: 350 << 20,
            added: 6 << 20,
            files: 625,
            deletedAt: deletedAt.toISOString(),
            deletedBy: "admin",
            until: new Date(deletedAt.getTime() + 7 * 24 * hour).toISOString(),
          },
        ],
      },
    }),
  );
  await page.goto("/o/friends/backups");
  await expect(page.getByRole("heading", { name: "Backups" })).toBeVisible();
  const bin = page.getByRole("region", { name: "Recently deleted" });
  await bin.getByRole("button", { name: /Recently deleted/ }).click();
  await expect(bin.getByRole("listitem")).toHaveCount(1);
  await page.waitForLoadState("networkidle").catch(() => {});
  // The part of the page it is, not the page around it.
  await bin.screenshot({ path: "../docs/images/recently-deleted.png", animations: "disabled", caret: "hide" });
});

test("sign-in", async ({ page, context }) => {
  // Signed out, on a panel that offers every kind of sign-in.
  await context.setExtraHTTPHeaders({});
  await page.route("**/api/v1/meta", async (route) => {
    const meta = await (await route.fetch()).json();
    meta.providers = [
      { id: "github", name: "GitHub" },
      { id: "discord", name: "Discord" },
      { id: "google", name: "Google" },
    ];
    await route.fulfill({ json: meta });
  });
  await page.goto("/login");
  await expect(page.getByText("Continue with GitHub")).toBeVisible();
  await shot(page, "sign-in");
});

test("a server's worlds", async ({ page, api }) => {
  // An event server with Multiverse maps (cmd/avsys-uitest/loose.go), stopped.
  await api("owner").post("/orgs", { name: "Events", slug: "events" });
  await api("owner").post("/orgs/events/servers", {
    name: "maps",
    spec: { eula: true, displayName: "Event maps", loader: "paper", version: "1.21.4", state: "Stopped", resources: { memory: "4Gi" }, storage: { size: "10Gi" } },
  });
  const stopped = (s: { status: object }) => ({ ...s, status: { ...s.status, phase: "Stopped" } });
  await page.route("**/api/v1/orgs/events/servers", async (route) => route.fulfill({ json: (await (await route.fetch()).json()).map(stopped) }));
  await page.route("**/api/v1/orgs/events/servers/maps", async (route) =>
    route.request().method() === "GET" ? route.fulfill({ json: stopped(await (await route.fetch()).json()) }) : route.fallback(),
  );
  await page.goto("/o/events/s/maps/settings");
  const world = page.getByRole("region", { name: "World" });
  await expect(world.getByRole("listitem", { name: "Lava Rising" })).toBeVisible();
  await world.scrollIntoViewIfNeeded();
  await page.waitForLoadState("networkidle").catch(() => {});
  await world.screenshot({ path: "../docs/images/server-worlds.png", animations: "disabled", caret: "hide" });
});
