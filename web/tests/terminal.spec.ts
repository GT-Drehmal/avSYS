import type { Page, WebSocketRoute } from "@playwright/test";
import { expect, test } from "./panel";

// The Terminal tab in full screen: the same terminal, its session kept,
// filling the window. The test panel has no shell behind it, so the
// terminal's connection is answered here: each one is counted, and what
// the page sends on it (keys, and its size) is kept.

interface Session {
  connections: number;
  typed: string;
  sizes: { cols: number; rows: number }[];
}

const shell = async (page: Page): Promise<Session> => {
  const session: Session = { connections: 0, typed: "", sizes: [] };
  await page.routeWebSocket(/\/terminal$/, (ws: WebSocketRoute) => {
    session.connections++;
    ws.onMessage((message) => {
      if (typeof message === "string") {
        const m = JSON.parse(message);
        if (m.type === "resize") session.sizes.push({ cols: m.cols, rows: m.rows });
        return;
      }
      session.typed += message.toString();
      ws.send(message);
    });
    ws.send("$ ");
  });
  return session;
};

const terminal = (page: Page) => page.locator("[data-terminal]");

/** The window, as the page has it. */
const whole = (page: Page) => page.evaluate(() => ({ x: 0, y: 0, width: innerWidth, height: innerHeight }));

/** Opens the terminal and waits for its session and its first size. */
const open = async (page: Page, session: Session) => {
  await page.goto("/o/friends/s/survival/terminal");
  await expect.poll(() => session.sizes.length).toBeGreaterThan(0);
};

test("full screen fills the window with the same session, and the button brings it back", async ({ page, as }) => {
  await as("owner");
  const session = await shell(page);
  await open(page, session);
  const before = session.sizes.at(-1)!;

  await page.getByRole("button", { name: "Full screen" }).click();
  await expect(terminal(page)).toHaveAttribute("data-full");
  // The whole window, over the sidebar too.
  await expect.poll(async () => terminal(page).boundingBox()).toEqual(await whole(page));
  expect(await page.evaluate(() => !!document.elementFromPoint(20, 450)?.closest("[data-terminal]"))).toBe(true);
  await expect(terminal(page)).toContainText("Survival");
  // Sized again for the window, on the same connection.
  await expect.poll(() => session.sizes.at(-1)!.cols).toBeGreaterThan(before.cols);
  expect(session.sizes.at(-1)!.rows).toBeGreaterThan(before.rows);
  expect(session.connections).toBe(1);

  // Keys go to the shell, Esc too, and Esc leaves full screen alone.
  await page.keyboard.type("ls");
  await expect.poll(() => session.typed).toBe("ls");
  await page.keyboard.press("Escape");
  await expect.poll(() => session.typed).toBe("ls\x1b");
  await page.waitForTimeout(300);
  await expect(terminal(page)).toHaveAttribute("data-full");

  await page.getByRole("button", { name: "Exit full screen" }).click();
  await expect(terminal(page)).not.toHaveAttribute("data-full");
  await expect(page.getByRole("button", { name: "Full screen" })).toBeVisible();
  await expect.poll(() => session.sizes.at(-1)).toEqual(before);
  await page.keyboard.type("x");
  await expect.poll(() => session.typed).toBe("ls\x1bx");
  expect(session.connections).toBe(1);
});

test("going back leaves full screen", async ({ page, as }) => {
  await as("owner");
  const session = await shell(page);
  await page.goto("/o/friends/s/survival");
  await page.getByRole("link", { name: "Terminal" }).click();
  await expect.poll(() => session.sizes.length).toBeGreaterThan(0);
  await page.getByRole("button", { name: "Full screen" }).click();
  await expect(terminal(page)).toHaveAttribute("data-full");
  await page.goBack();
  await expect(page).toHaveURL(/\/o\/friends\/s\/survival$/);
  await expect(terminal(page)).toHaveCount(0);
  // Nothing of it is left behind: the page scrolls again.
  expect(await page.evaluate(() => document.documentElement.style.overflow)).toBe("");
});

test("full screen on a phone, held either way", async ({ page, as }) => {
  await as("owner");
  const session = await shell(page);
  for (const viewport of [
    { width: 390, height: 844 },
    { width: 844, height: 390 },
  ]) {
    await page.setViewportSize(viewport);
    session.sizes = [];
    await open(page, session);
    await page.getByRole("button", { name: "Full screen" }).click();
    await expect(terminal(page)).toHaveAttribute("data-full");
    await expect.poll(async () => terminal(page).boundingBox()).toEqual(await whole(page));
    await expect(page.getByRole("button", { name: "Exit full screen" })).toBeInViewport();
    await expect.poll(() => session.sizes.length).toBeGreaterThan(1);
    await page.getByRole("button", { name: "Exit full screen" }).click();
    await expect(terminal(page)).not.toHaveAttribute("data-full");
  }
});
