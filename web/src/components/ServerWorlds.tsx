import { useQuery } from "@tanstack/react-query";
import { BookmarkPlus, Download, Globe, MoreHorizontal, RefreshCw, Star, Trash2 } from "lucide-react";
import { useState } from "react";
import { api, qs, serverPath, type Server, type ServerWorld, type Snapshot } from "../lib/api";
import { ago, bytes } from "../lib/format";
import { plainMc } from "../lib/mctext";
import { McText } from "./McText";
import { matches } from "../lib/search";
import { List, Row } from "./StartPicker";
import { Button, ButtonLink, Chip, Menu, MenuContent, MenuItem, MenuTrigger, SearchBox } from "./ui";

/** The worlds in a server's folder, main first: again once a world is put in, or the game stops or starts. */
export const useServerWorlds = (server: Server | undefined) =>
  useQuery({
    // Read again as files are put in and once they are, which another world
    // than the main one, whose origin is not kept, says nothing else of.
    queryKey: server
      ? ["server-worlds", server.org, server.name, server.spec.worldOrigin?.time ?? "", server.status.phase ?? "", levelSetting(server) ?? "", server.unfinished ?? "", server.status.message ?? ""]
      : ["server-worlds"],
    queryFn: () => api.get<ServerWorld[]>(`${serverPath(server?.org ?? "", server?.name ?? "")}/worlds`),
    retry: false,
    staleTime: 30_000,
    enabled: !!server && !server.unfinished,
  });

/**
 * The folder the server's settings name as its main world: "world" unless
 * they say otherwise, or null where that is not told here, as for a modpack
 * whose own world the image picks.
 */
export function levelSetting(server: Server): string | null {
  let level = "world";
  for (const e of (server.spec.env ?? []) as { name: string; value?: string; valueFrom?: unknown }[]) {
    if (e.name === "CF_SET_LEVEL_FROM" && (e.value || e.valueFrom)) return null;
    if (e.name === "LEVEL") {
      if (e.valueFrom || !e.value || e.value === "." || e.value === ".." || /[/\\]/.test(e.value)) return null;
      level = e.value;
    }
  }
  return level;
}

/** The environment with the main world set to this folder. */
export function withLevel(server: Server, level: string) {
  const env = (server.spec.env ?? []).filter((e) => e.name !== "LEVEL");
  return level === "world" ? env : [...env, { name: "LEVEL", value: level }];
}

/** What a world is called: as Multiverse names it, or the world itself, or its folder. */
export function worldLabel(w: ServerWorld): string {
  for (const name of [w.alias, w.name]) if (name && plainMc(name).trim()) return plainMc(name).trim();
  return w.level;
}

/** A world's name as the game colours it. */
function WorldTitle({ w }: { w: ServerWorld }) {
  const named = [w.alias, w.name].find((n) => n && plainMc(n).trim());
  return named ? <McText text={named} /> : <>{w.level}</>;
}

const dimensions = (w: ServerWorld) =>
  (w.with ?? [])
    .map((f) => (f.endsWith("_nether") ? "Nether" : f.endsWith("_the_end") ? "End" : null))
    .filter(Boolean)
    .join(", ");

const environments: Record<string, string> = { nether: "Nether", the_end: "End" };

export interface WorldActions {
  /** Why none can be downloaded now, if so. */
  noDownload: string | null;
  /** Whether worlds can be replaced and deleted now. */
  canChange: boolean;
  /** Whether a world can be made the main one. */
  canMakeMain: boolean;
  /** Whether worlds can be saved to the library. */
  canSave: boolean;
  onReplace: (level: string) => void;
  onDelete: (w: ServerWorld) => void;
  onSave: (w: ServerWorld) => void;
  onMakeMain: (w: ServerWorld) => void;
}

/** The worlds in a server's folder, each with what can be done to it. */
export function ServerWorlds({ server, worlds, actions }: { server: Server; worlds: ServerWorld[]; actions: WorldActions }) {
  const [q, setQ] = useState("");
  // Main first, then by name.
  const sorted = [...worlds].sort((a, b) => Number(b.main) - Number(a.main) || worldLabel(a).localeCompare(worldLabel(b), undefined, { sensitivity: "base", numeric: true }));
  const shown = q.trim() ? sorted.filter((w) => `${worldLabel(w)} ${w.level}`.toLowerCase().includes(q.trim().toLowerCase())) : sorted;
  return (
    <div className="flex flex-col gap-2" data-testid="server-worlds">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-[13px] font-medium">
          {worlds.length === 1 ? "1 world" : `${worlds.length} worlds`}
        </p>
        {worlds.length > 6 && <SearchBox value={q} onChange={setQ} label="Search this server's worlds" className="w-full sm:w-56" />}
      </div>
      <ul className="flex flex-col divide-y divide-line rounded-md border border-line" aria-label="Worlds in this server">
        {shown.map((w) => {
          const label = worldLabel(w);
          const facts = [
            label !== w.level ? w.level : null,
            w.environment && environments[w.environment] ? environments[w.environment] : null,
            w.exists ? null : "Made when the server starts",
            w.version ? `Last opened in ${w.version}` : null,
            w.lastPlayed ? `Played ${ago(w.lastPlayed)}` : null,
            w.size != null ? bytes(w.size) : null,
            dimensions(w) ? `With its ${dimensions(w)}` : null,
            w.loads === false ? "Not loaded at start" : null,
          ].filter(Boolean);
          // By its folder, the main one too: one just made main is not yet the one the game opened.
          const download = `/api/v1${serverPath(server.org, server.name)}/world/archive?${qs({ level: w.level })}`;
          return (
            <li key={w.level} className="flex items-center gap-3 px-3 py-2.5" aria-label={label}>
              <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-hover text-muted">
                <Globe className="size-4" />
              </span>
              <div className="min-w-0 flex-1">
                <p className="flex min-w-0 items-center gap-2 text-[13px] font-medium">
                  <span className="truncate">
                    <WorldTitle w={w} />
                  </span>
                  {w.main && <Chip>Main</Chip>}
                </p>
                {facts.length > 0 && <p className="text-xs break-words text-muted">{facts.join(" · ")}</p>}
              </div>
              {actions.noDownload || !w.exists ? (
                <Button size="sm" variant="ghost" icon={<Download className="size-4" />} aria-label={`Download ${label}`} disabled />
              ) : (
                <ButtonLink size="sm" variant="ghost" href={download} download icon={<Download className="size-4" />} aria-label={`Download ${label}`} />
              )}
              <Menu>
                <MenuTrigger asChild>
                  <Button size="sm" variant="ghost" icon={<MoreHorizontal className="size-4" />} aria-label={`Actions for ${label}`} />
                </MenuTrigger>
                <MenuContent>
                  {!w.main && (
                    <MenuItem icon={<Star />} disabled={!actions.canMakeMain} onSelect={() => actions.onMakeMain(w)}>
                      Make main world
                    </MenuItem>
                  )}
                  {actions.canSave && (
                    <MenuItem icon={<BookmarkPlus />} disabled={!w.exists} onSelect={() => actions.onSave(w)}>
                      Save to library
                    </MenuItem>
                  )}
                  <MenuItem icon={<RefreshCw />} disabled={!actions.canChange} onSelect={() => actions.onReplace(w.level)}>
                    Replace
                  </MenuItem>
                  <MenuItem icon={<Trash2 />} danger disabled={!actions.canChange || !w.exists} onSelect={() => actions.onDelete(w)}>
                    Delete
                  </MenuItem>
                </MenuContent>
              </Menu>
            </li>
          );
        })}
        {shown.length === 0 && <li className="px-3 py-2.5 text-[13px] text-muted">No world matches.</li>}
      </ul>
    </div>
  );
}

/** The worlds in a snapshot's files, main first, with their sizes. */
export const useSnapshotWorlds = (org: string, snapshot: Snapshot | undefined) =>
  useQuery({
    queryKey: ["snapshot-worlds", org, snapshot?.id ?? ""],
    queryFn: () => api.get<ServerWorld[]>(`/orgs/${org}/snapshots/${snapshot?.id}/worlds`),
    enabled: !!snapshot,
    retry: false,
    staleTime: Number.POSITIVE_INFINITY,
  });

/** A line about a world: its folder where its name is another, its size, and what Multiverse says. */
export function worldLine(w: ServerWorld): string {
  return [
    worldLabel(w) !== w.level ? w.level : null,
    w.exists ? null : "Not made yet",
    w.size != null ? bytes(w.size) : null,
    dimensions(w) ? `With its ${dimensions(w)}` : null,
    w.loads === false ? "Not loaded at start" : null,
  ]
    .filter(Boolean)
    .join(" · ");
}

/** One of the worlds of a server, or of a snapshot of one, to pick: the main one to begin with. */
export function WorldInPicker({ worlds, picked, onPick }: { worlds: ServerWorld[]; picked: string; onPick: (w: ServerWorld) => void }) {
  const [q, setQ] = useState("");
  const shown = worlds.filter((w) => matches(q, worldLabel(w), w.level));
  return (
    <div className="flex flex-col gap-2">
      {worlds.length > 6 && <SearchBox value={q} onChange={setQ} label="Search the worlds" />}
      <List label="Its worlds">
        {shown.map((w) => (
          <Row
            key={w.level}
            disabled={!w.exists}
            selected={w.level === picked}
            onClick={() => onPick(w)}
            picture={
              <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-hover text-muted">
                <Globe className="size-4" />
              </span>
            }
            title={worldLabel(w)}
            chip={w.main ? "Main" : undefined}
            sub={worldLine(w) || "\u00a0"}
          />
        ))}
      </List>
    </div>
  );
}
