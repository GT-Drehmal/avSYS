// Player names typed into a box: which one the cursor is on, and which of
// the players an organization knows it can be.
import type { KnownPlayer } from "./api";

/**
 * What names a box takes: Java names, Bedrock gamertags, or, as a server's
 * settings take them, either, a Bedrock player by their UUID.
 */
export type NamesKind = "java" | "bedrock" | "settings";

/** A name Mojang could have: checked with it when nobody known has it. */
export const javaName = /^[A-Za-z0-9_]{3,16}$/;

/** What ends one name and starts the next. A gamertag can have spaces. */
export const separator = (kind: NamesKind) => (kind === "bedrock" ? /[\n,;]/ : /[\s,;]/);

/** The name at the cursor: where it starts and ends, and what it is. */
export function nameAt(text: string, cursor: number, kind: NamesKind) {
  const sep = separator(kind);
  let start = cursor;
  while (start > 0 && !sep.test(text[start - 1])) start--;
  while (start < cursor && text[start] === " ") start++;
  let end = cursor;
  while (end < text.length && !sep.test(text[end])) end++;
  return { start, end, word: text.slice(start, end).trimEnd() };
}

/** A UUID or name as it is compared: in lower case, a UUID without dashes. */
export const bare = (s: string) => (/^[0-9a-f-]{32,36}$/i.test(s) ? s.replace(/-/g, "") : s).toLowerCase();

/** What goes into the box for a player: their name, or a Bedrock player's UUID in a server's settings. */
export const entryOf = (p: KnownPlayer, kind: NamesKind) => (kind === "settings" && p.bedrock && p.uuid ? p.uuid : p.name);

/**
 * The known players a name typed so far can be, by the start of their
 * name, the one named exactly first, then by name. Those typed already
 * elsewhere in the box are left out.
 */
export function suggestionsFor(known: KnownPlayer[], word: string, kind: NamesKind, typed: Set<string>, max = 6): KnownPlayer[] {
  const q = word.toLowerCase();
  if (!q) return [];
  return known
    .filter((p) => (kind === "java" ? !p.bedrock : kind === "bedrock" ? !!p.bedrock : true))
    .filter((p) => p.name.toLowerCase().startsWith(q) && !typed.has(bare(entryOf(p, kind))) && !(p.uuid && typed.has(bare(p.uuid))))
    .sort((a, b) => Number(b.name.toLowerCase() === q) - Number(a.name.toLowerCase() === q) || a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
    .slice(0, max);
}
