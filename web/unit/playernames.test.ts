// Which known players are offered for a name being typed. Run with
// `bun test unit`.
import { expect, test } from "bun:test";
import type { KnownPlayer } from "../src/lib/api";
import { nameAt, suggestionsFor } from "../src/lib/playernames";

const known: KnownPlayer[] = [
  { name: "Notch", uuid: "a".repeat(32) },
  { name: "notchy_two", uuid: "b".repeat(32) },
  { name: "Alex", uuid: "c".repeat(32) },
  { name: "No", uuid: "d".repeat(32) },
  { name: "Nora Smith", uuid: "00000000-0000-0000-0009-01f2b3c4d5e6", bedrock: true },
];
const names = (ps: KnownPlayer[]) => ps.map((p) => p.name);

test("the name at the cursor", () => {
  expect(nameAt("Steve\nAle", 9, "java")).toEqual({ start: 6, end: 9, word: "Ale" });
  // Between commas and spaces; the cursor in the middle of a name takes all of it.
  expect(nameAt("Steve, Alex ,Notch", 9, "java")).toEqual({ start: 7, end: 11, word: "Alex" });
  // A gamertag has spaces: only lines and commas end one.
  expect(nameAt("Steve\nAlex Sm", 13, "bedrock")).toEqual({ start: 6, end: 13, word: "Alex Sm" });
  expect(nameAt("Steve,  Alex", 12, "bedrock").word).toBe("Alex");
  expect(nameAt("Steve\n", 6, "java").word).toBe("");
});

test("known players by the start of their name, in any case, the exact one first", () => {
  expect(names(suggestionsFor(known, "no", "java", new Set()))).toEqual(["No", "Notch", "notchy_two"]);
  expect(names(suggestionsFor(known, "NOTCH", "java", new Set()))).toEqual(["Notch", "notchy_two"]);
  expect(names(suggestionsFor(known, "x", "java", new Set()))).toEqual([]);
  expect(names(suggestionsFor(known, "", "java", new Set()))).toEqual([]);
});

test("Java names, gamertags, or both, as the box takes them", () => {
  expect(names(suggestionsFor(known, "no", "bedrock", new Set()))).toEqual(["Nora Smith"]);
  expect(names(suggestionsFor(known, "nor", "settings", new Set()))).toEqual(["Nora Smith"]);
  expect(names(suggestionsFor(known, "nor", "java", new Set()))).toEqual([]);
});

test("players typed already are not offered again", () => {
  expect(names(suggestionsFor(known, "no", "java", new Set(["notch"])))).toEqual(["No", "notchy_two"]);
  // A Bedrock player in a server's settings is kept by UUID.
  expect(names(suggestionsFor(known, "nor", "settings", new Set(["0000000000000000000901f2b3c4d5e6"])))).toEqual([]);
});
