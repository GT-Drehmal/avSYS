import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { api, ApiError, type KnownPlayer } from "../lib/api";
import { bare, entryOf, javaName, type NamesKind, nameAt, separator, suggestionsFor } from "../lib/playernames";
import { useKnownPlayers } from "../lib/queries";
import { BedrockMark, type Edition, PlayerHead } from "./PlayerLists";
import { cx, Field, Textarea } from "./ui";

/** How long typing pauses before a name nobody known has is checked. */
const pause = 500;

/** What Mojang says of a name: the account, or null for nobody's. */
async function checkName(org: string, name: string): Promise<KnownPlayer | null> {
  try {
    return await api.get<KnownPlayer>(`/orgs/${org}/known-players/${encodeURIComponent(name)}`);
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  }
}

/**
 * Who has a Java name nobody known has, asked once typing pauses on it
 * (wanted): the account, if any, and what to say of it meanwhile, or of
 * none, or of Mojang not answering. Never holds typing up.
 */
export function useNameCheck(org: string, word: string, wanted: boolean) {
  const [settled, setSettled] = useState("");
  useEffect(() => {
    const t = setTimeout(() => setSettled(word), pause);
    return () => clearTimeout(t);
  }, [word]);
  const ready = wanted && settled === word;
  const check = useQuery({
    queryKey: ["player-name", org, word.toLowerCase()],
    queryFn: () => checkName(org, word),
    enabled: ready,
    retry: false,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  });
  const note = !ready ? null : check.isFetching ? "Checking…" : check.data === null ? "No such player" : check.isError ? "Mojang didn't answer" : null;
  // Only the name asked: Mojang answers for that one or none.
  const found = ready && check.data && check.data.name.toLowerCase() === word.toLowerCase() ? check.data : null;
  return { found, note };
}

interface Props {
  org: string;
  id: string;
  value: string;
  onChange: (text: string) => void;
  kind: NamesKind;
  rows?: number;
  placeholder?: string;
  /** Players there already, by UUID or name: not offered. */
  already?: string[];
}

/**
 * A box of player names, one a line or between commas. As a name is typed,
 * the organization's known players it can be are offered below, with their
 * heads; a name nobody known has is checked with Mojang once typing pauses.
 * Arrows choose, Enter or Tab puts one in, Escape hides them.
 */
export function PlayerNamesBox({ org, id, value, onChange, kind, rows = 4, placeholder, already }: Props) {
  const box = useRef<HTMLTextAreaElement>(null);
  const listId = useId();
  const [cursor, setCursor] = useState<number | null>(null);
  // The suggestion chosen with the arrows, for the name it was chosen for.
  const [active, setActive] = useState({ word: "", at: 0 });
  const [hidden, setHidden] = useState(false);
  const known = useKnownPlayers(org, cursor !== null);
  const at = cursor === null ? null : nameAt(value, cursor, kind);
  const word = at?.word ?? "";

  // The names typed elsewhere in the box.
  const rest = at ? `${value.slice(0, at.start)}\n${value.slice(at.end)}` : "";
  const typed = new Set([...rest.split(separator(kind)), ...(already ?? [])].map((s) => bare(s.trim())).filter(Boolean));
  const matches = suggestionsFor(known.data ?? [], word, kind, typed);
  // One already typed as it is: nothing to offer.
  const offered = matches.length === 1 && entryOf(matches[0], kind) === word ? [] : matches;

  // A Java name no known player's starts with, once typing pauses on it.
  const unknown = kind !== "bedrock" && javaName.test(word) && matches.length === 0 && !(known.data ?? []).some((p) => p.name.toLowerCase().startsWith(word.toLowerCase())) && !known.isPending;
  const check = useNameCheck(org, word, unknown);
  const found = check.found && !typed.has(bare(check.found.name)) ? check.found : null;
  const options = found ? [...offered, found] : offered;
  const note = check.note;

  const open = !!at && !hidden && word !== "" && (options.length > 0 || note !== null);
  const chosen = active.word === word ? Math.min(active.at, options.length - 1) : 0;

  const pick = (p: KnownPlayer) => {
    if (!at) return;
    const entry = entryOf(p, kind);
    const after = value.slice(at.end);
    const next = after === "" || !separator(kind).test(after[0]) ? `\n${after}` : after;
    const text = value.slice(0, at.start) + entry + next;
    const place = at.start + entry.length + 1;
    onChange(text);
    setCursor(place);
    requestAnimationFrame(() => box.current?.setSelectionRange(place, place));
  };

  const follow = (e: { currentTarget: HTMLTextAreaElement }) => {
    const el = e.currentTarget;
    setCursor(el.selectionStart === el.selectionEnd ? el.selectionStart : null);
  };

  return (
    <div className="flex flex-col gap-1">
      <Textarea
        ref={box}
        id={id}
        rows={rows}
        value={value}
        placeholder={placeholder}
        className="font-mono"
        spellCheck={false}
        autoComplete="off"
        role="combobox"
        aria-autocomplete="list"
        data-suggesting={open || undefined}
        aria-expanded={open && options.length > 0}
        aria-controls={open && options.length > 0 ? listId : undefined}
        aria-activedescendant={open && options.length > 0 ? `${listId}-${chosen}` : undefined}
        onChange={(e) => {
          onChange(e.target.value);
          setHidden(false);
          follow(e);
        }}
        onSelect={follow}
        onFocus={follow}
        onBlur={() => setCursor(null)}
        onKeyDown={(e) => {
          if (!open || options.length === 0) {
            if (e.key === "Escape" && open) setHidden(true);
            return;
          }
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            const n = options.length;
            setActive({ word, at: (chosen + (e.key === "ArrowDown" ? 1 : n - 1)) % n });
          } else if ((e.key === "Enter" || e.key === "Tab") && !e.shiftKey && !e.altKey && !e.metaKey && !e.ctrlKey) {
            e.preventDefault();
            pick(options[chosen]);
          } else if (e.key === "Escape") {
            setHidden(true);
          }
        }}
      />
      {open && (
        <div className="overflow-hidden rounded-md border border-line bg-surface text-[13px] shadow-sm">
          {options.length > 0 && (
            <ul id={listId} role="listbox" aria-label="Suggestions" className="max-h-56 overflow-y-auto py-1">
              {options.map((p, i) => (
                <li
                  key={p.uuid ?? p.name}
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={i === chosen}
                  aria-label={p.name}
                  // Clicked, the box keeps the focus.
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => pick(p)}
                  onMouseMove={() => i !== chosen && setActive({ word, at: i })}
                  className={cx("flex cursor-pointer items-center gap-2 px-2.5 py-1", i === chosen ? "bg-accent-wash text-accent-strong" : "text-fg")}
                >
                  <PlayerHead player={p} size={18} />
                  <span className="min-w-0 truncate font-mono">{p.name}</span>
                  {p.bedrock && <BedrockMark />}
                </li>
              ))}
            </ul>
          )}
          {note && (
            <p role="status" className={cx("px-2.5 py-1.5 text-xs", note === "No such player" ? "text-danger" : "text-muted", options.length > 0 && "border-t border-line")}>
              {note}
            </p>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * Names to add to a list, typed or pasted, with which edition they are of:
 * Java names, or Bedrock gamertags, which can have spaces.
 */
export function PlayerNamesField({ org, label, edition, onEdition, value, onChange, optional, rows = 3, already }: { org: string; label: string; edition: Edition; onEdition: (edition: Edition) => void; value: string; onChange: (text: string) => void; optional?: boolean; rows?: number; already?: string[] }) {
  const segment = (on: boolean) => cx("h-6 rounded px-2.5 text-xs font-medium", on ? "bg-raised text-fg" : "text-muted hover:text-fg");
  const hint = edition === "bedrock" ? "Xbox gamertags, one per line or separated by commas." : "Minecraft names, one per line or separated by commas.";
  return (
    <Field label={label} hint={optional ? `Optional. ${hint}` : hint}>
      {(id) => (
        <div className="flex flex-col gap-1.5">
          <div className="flex w-fit gap-1 rounded-md border border-line bg-bg p-0.5" role="group" aria-label="Edition">
            <button type="button" className={segment(edition === "java")} aria-pressed={edition === "java"} onClick={() => onEdition("java")}>
              Java
            </button>
            <button type="button" className={segment(edition === "bedrock")} aria-pressed={edition === "bedrock"} onClick={() => onEdition("bedrock")}>
              Bedrock
            </button>
          </div>
          <PlayerNamesBox org={org} id={id} kind={edition} rows={rows} already={already} value={value} onChange={onChange} placeholder={edition === "bedrock" ? "Steve\nAlex Smith" : "Steve\nAlex"} />
        </div>
      )}
    </Field>
  );
}
