// The answers completion gives, kept in completion-cases.json, which the
// terminal's console (internal/console, in Go) is tested against too: the
// two complete the same way. After a change to completion.ts, write the
// answers again with UPDATE_CASES=1 bun test unit, and make the same change
// in internal/console/complete.go.
import { expect, test } from "bun:test";
import { readFileSync, writeFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import { type CommandNode, complete, ghostOf, insert, type Players } from "../src/lib/completion";

const game: CommandNode = JSON.parse(gunzipSync(readFileSync(new URL("../tests/upstream/commands/1.21.4.json.gz", import.meta.url))).toString());
const bingo: CommandNode = JSON.parse(readFileSync(new URL("../tests/upstream/commands/help/bingo.tree.json", import.meta.url), "utf8"));
// As completion.test.ts has it: the server's own commands, then the game's.
const trees: Record<string, CommandNode> = { game, modded: { ...game, children: { ...bingo.children, ...game.children } } };

interface Case {
  tree: string;
  text: string;
  cursor?: number;
  players?: Players;
  want?: unknown;
}

const file = new URL("./completion-cases.json", import.meta.url);
const cases: { cases: Case[] } = JSON.parse(readFileSync(file, "utf8"));

/** What a line completes to, with the ghost text and the line once the first suggestion is put in. */
function answer(k: Case) {
  const cursor = k.cursor ?? k.text.length;
  const c = complete(trees[k.tree], k.text, cursor, k.players ?? []);
  const first = c.suggestions[0];
  return {
    ...c,
    profile: c.profile ?? false,
    ghost: ghostOf(c, first),
    insert: first === undefined ? null : insert(k.text, cursor, c, first),
  };
}

if (process.env.UPDATE_CASES) {
  for (const k of cases.cases) k.want = answer(k);
  writeFileSync(file, `${JSON.stringify(cases, null, 1)}\n`);
}

test("completion gives the answers the terminal's console is held to", () => {
  for (const k of cases.cases) expect({ line: k.text, ...answer(k) }).toEqual({ line: k.text, ...(k.want as object) });
});
