import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Archive as ArchiveIcon, ChevronLeft, Undo2, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type ReactNode, type SetStateAction } from "react";
import { Link, useNavigate } from "react-router";
import { AddContentDialog, ContentList, filtersFor, kindNames, kindsFor, PackFit, packTitle, type PickKind, type Software } from "../components/Content";
import { LoaderBuildField } from "../components/LoaderBuild";
import { describe, ScheduleFields, scheduleOf } from "../components/BackupSchedule";
import { ExtraPorts, fitModPorts, modPortsNote, type PortDraft, portDrafts, portsOf, touchesKnownMods } from "../components/ExtraPorts";
import { PackStack, SectionHead, VersionDialog } from "../components/ContentParts";
import { PackDrop, PackFiles, PackIcon } from "../components/Modpack";
import { CurseForgeOff, ModrinthSearch } from "../components/ModrinthSearch";
import { StartPicker, type StartKind, WorldPicker } from "../components/StartPicker";
import { Picture, PictureChange, pictureForRequest, squarePicture } from "../components/Picture";
import { SavedListsField } from "../components/PlayerLists";
import { SoftwareLogo } from "../components/SoftwareLogo";
import { PlayerNamesBox } from "../components/PlayerNames";
import { autoOpOptions, enforcesWhitelist, exposeOptions, joinHint, joinOptions, KickOffWhitelist, LaunchFlags, lines, More, NodeChoice, openWarning, playersExample, propertiesDocs, type Join } from "../components/ServerFields";
import { BottomBar, Button, Checked, Chip, Confirm, cx, Field, Input, Notice, PageHeader, Section, Select, Textarea, Toggle } from "../components/ui";
import { cancelled } from "../components/Uploading";
import { NotesField } from "../components/Notes";
import { GroupField } from "../components/Groups";
import { NewerWorldConfirm } from "../components/NewerWorld";
import { McText } from "../components/McText";
import { onPreview, PreviewsToggle, previewWarning, VersionOptions } from "../components/VersionOptions";
import { api, ApiError, qs, serverIcon, serverPath, type BackupOverride, type CatalogSource, type ContentKind, type ContentRef, type ExposeType, type LibraryWorld, type Loader, type Modpack, type Operation, type OwnWorld, type ResourcePack, type Server, type ServerDefaults, type ServerSpec, type StackedPack, type Template, sendInParts, worldIcon } from "../lib/api";
import { ArchiveError } from "../lib/archive";
import { ago, bytes, softwareWords } from "../lib/format";
import { launchOf } from "../lib/launch";
import { type FoundPack, inspectPack, packName } from "../lib/mrpack";
import type { Origin } from "../lib/origin";
import { difficulties, gameModes, levelTypes, parseProperties } from "../lib/properties";
import { keys, useBackupPolicy, useMe, useMeta } from "../lib/queries";
import { type Found, type FoundWorld, inspectServer, inspectWorld } from "../lib/serverImport";
import { SetupFailed, type SetupWork, startSetup } from "../lib/setups";
import { fromGigabytes, loaders, toGigabytes, useGameVersions } from "../lib/software";
import { toast } from "../lib/toast";
import { newerThan, newerWorldWarning, runsOn, usePackGame, worldSummary } from "../lib/worlds";
import { isCatalog, sourceNames, sources, useSearchable } from "../lib/catalog";

const GiB = 1024 ** 3;

export const slugify = (name: string) =>
  name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[-0-9]+|-+$/g, "")
    .slice(0, 40);

/** The first of name, name-2, name-3… that is not taken. Names are at most 40 characters. */
function freeName(wanted: string, taken: Set<string>) {
  for (let n = 1; ; n++) {
    const suffix = n === 1 ? "" : `-${n}`;
    const name = wanted.slice(0, 40 - suffix.length).replace(/-+$/, "") + suffix;
    if (!taken.has(name)) return name;
  }
}

/** A server, snapshot or template a new server is made out of. */
export interface Source {
  origin: Origin;
  name: string;
  spec: ServerSpec;
  /** How large its files are, where that is known. */
  size: number;
  /** When the snapshot was taken, for one made from a snapshot. */
  taken?: string;
  /** The server itself, if it still exists. */
  live?: Server;
  /** The snapshot its files come from, where it is a template's: its picture is that one's. */
  snapshot?: string;
  /** "new" for a template whose servers start a world of their own, "own" for one with a world of its own. */
  world?: "new" | "own";
  /** That world. */
  ownWorld?: OwnWorld;
  /** The launch flags a template was given in the panel, apart from those its files brought. */
  flags?: string;
  /** The game version its world was last opened in, where that is known apart from its settings. */
  worldVersion?: string;
  /** Its notes, which what is made from it starts with. */
  notes?: string;
  /** The group it is in, which what is made from it starts in. */
  group?: string;
}

/** A template of settings alone, which a new server is made with: there are no files to copy. */
export interface Preset {
  id: string;
  name: string;
  spec: ServerSpec;
  /** The world it has of its own, for each server made from it. */
  ownWorld?: OwnWorld;
  /** Its notes, which what is made from it starts with. */
  notes?: string;
  /** The group it is in, which what is made from it starts in. */
  group?: string;
}

/** An archive of an existing server's folder, and what it says about the server. */
interface Archive {
  file: File;
  found: Found;
}

/** The most an archive sent from here may be. */

/** A setting in server.properties as the form has it: some are numbers in older files. */
const named = (value: string | undefined, names: readonly (readonly [string, string])[]) => {
  if (value === undefined) return "";
  const n = Number(value);
  return Number.isInteger(n) && value.trim() !== "" ? (names[n]?.[0] ?? "") : value;
};

const count = (n: number, thing: string) => `${n} ${thing}${n === 1 ? "" : "s"}`;

/**
 * A picture from where it is hosted, as a PNG the panel takes (Modrinth's are
 * often WebP), or none when it cannot be had.
 */
async function pictureAt(url: string): Promise<File | null> {
  try {
    // Not had in a while, it is none: the server is not made until then.
    const res = await fetch(url, { signal: AbortSignal.timeout(15_000) });
    if (!res.ok) return null;
    return await squarePicture(await res.blob());
  } catch {
    return null;
  }
}

/** A value in server.properties as written there, where ":" and "=" are escaped. */
const unescaped = (value: string | undefined) => (value ?? "").replace(/\\(.)/g, "$1").trim();

/** The resource pack a server.properties names, as the form has one. */
function packOf(p: Record<string, string>): ResourcePack | null {
  const url = unescaped(p["resource-pack"]);
  if (!/^https?:\/\//.test(url)) return null;
  const sha1 = unescaped(p["resource-pack-sha1"]);
  const prompt = unescaped(p["resource-pack-prompt"]);
  return { url, ...(/^[0-9a-f]{40}$/i.test(sha1) ? { sha1 } : {}), enforce: p["require-resource-pack"] === "true", ...(prompt ? { prompt } : {}) };
}

/** Whether an archive's mods, plugins and datapacks are listed as its content, rather than kept only as files. */
const listed = (f: Found) => f.jars.length > 0 && f.unread === 0;

type Upload = { file: File; kind: ContentKind };

/** Where a world's uploaded pack is kept: with a world in the library, or with a template's own world. */
type PackHome = { world: string } | { template: string };

/**
 * One of the resource packs a server is given, the top one first: one of
 * its original's, which comes with a copy (one of those it was joined from,
 * or its only one); one from Modrinth or an address; a file from here; or
 * the one uploaded to the world it is given, from where that is kept.
 */
type FormPack =
  | { id: string; from: "original"; stacked?: StackedPack; pack?: ResourcePack }
  | { id: string; from: "url"; pack: ResourcePack }
  | { id: string; from: "file"; file: File }
  | { id: string; from: "world"; pack: ResourcePack; home: PackHome };

/** The id of the pack that comes with a world: one at a time, whichever world is given. */
const fromWorld = (p: FormPack) => p.id.startsWith("world:");

/** The pack a world names, as the form has it: one from an address as any other, one uploaded from where it is kept. */
function worldPack(rp: ResourcePack | null | undefined, home: PackHome): FormPack | null {
  if (!rp) return null;
  const id = `world:${"world" in home ? home.world : `template-${home.template}`}`;
  if (rp.uploaded) return { id, from: "world", pack: rp, home };
  if (!rp.url) return null;
  return { id, from: "url", pack: { url: rp.url, sha1: rp.sha1, project: rp.project ?? null, formats: rp.formats ?? null, uploaded: null } };
}

/** The world whose pack a server is given, by a key of its own, and that pack. */
interface PackWorld {
  key: string;
  pack: ResourcePack | null;
  entry: FormPack | null;
}

function packWorldOf(library: LibraryWorld | null, template: { id: string; world: OwnWorld } | null): PackWorld | null {
  if (library) return { key: `library:${library.id}`, pack: library.resourcePack ?? null, entry: worldPack(library.resourcePack, { world: library.id }) };
  if (template) return { key: `template:${template.id}`, pack: template.world.resourcePack ?? null, entry: worldPack(template.world.resourcePack, { template: template.id }) };
  return null;
}

/** What a pack in the form is, to tell one there twice: its SHA-1, or its address. */
function packKey(p: FormPack): string | undefined {
  if (p.from === "file") return undefined;
  if (p.from === "original") return p.stacked?.sha1 || p.pack?.sha1 || p.pack?.url;
  return p.pack.sha1 || p.pack.url || undefined;
}

/**
 * The form's packs with a world's on top in place of another world's. Given
 * to a form with no other pack, it says too whether players must take it,
 * and what they are asked. One the form has already is not added again, and
 * a template, which has one pack, keeps the one it has.
 */
function withWorldPack(v: Values, w: PackWorld | null, onePack = false): Values {
  const others = v.packs.filter((p) => !fromWorld(p));
  const key = w?.entry ? packKey(w.entry) : undefined;
  if (!w?.entry || (key && others.some((p) => packKey(p) === key)) || (onePack && others.length > 0)) return { ...v, packs: others };
  return { ...v, packs: [w.entry, ...others], ...(others.length === 0 ? { packRequired: !!w.pack?.enforce, packPrompt: w.pack?.prompt ?? "" } : {}) };
}

let packIds = 0;
const urlPack = (pack: ResourcePack): FormPack => ({ id: `url-${++packIds}`, from: "url", pack });
const filePack = (file: File): FormPack => ({ id: `file-${++packIds}`, from: "file", file });

/** A server's packs as a copy of it starts with them. */
function originalPacks(rp: ResourcePack | null | undefined): FormPack[] {
  if (!rp?.url) return [];
  if (rp.stack?.length) return rp.stack.map((stacked) => ({ id: stacked.sha1, from: "original", stacked }));
  return [{ id: "original", from: "original", pack: rp }];
}

/** A pack as the list shows it, by its id. */
function shownPack(p: FormPack): StackedPack {
  if (p.from === "file") return { sha1: p.id, size: p.file.size, name: p.file.name };
  if (p.from === "original" && p.stacked) return p.stacked;
  const rp = p.pack;
  return { sha1: p.id, size: rp?.uploaded?.size ?? 0, name: rp ? rp.uploaded?.name || packTitle(rp) : undefined, project: rp?.project, formats: rp?.formats };
}

/** What an archive has as content: its mods, plugins and datapacks, and a resource pack file. */
interface ArchiveContent {
  mods: ContentRef[];
  uploads: Upload[];
  /** Those of them the world did not load before, by project or file name. */
  unused: string[];
  pack: ResourcePack | null;
  packFile: File | null;
}

/**
 * An archive's content as the form lists it: what Modrinth has, as its
 * projects, to be kept up to date from here; the rest, to upload. Not
 * reaching Modrinth makes them all uploads.
 */
async function contentOf(f: Found): Promise<ArchiveContent> {
  const jars = listed(f) ? f.jars : [];
  const all = f.pack ? [...jars, f.pack] : jars;
  const out: ArchiveContent = { mods: [], uploads: [], unused: [], pack: null, packFile: null };
  if (all.length === 0) return out;
  const hits = await api
    .post<{ hash: string; project: string; version: string; versionName: string; url: string }[]>("/catalog/modrinth/files", { hashes: all.map((j) => j.sha1) })
    .catch(() => []);
  const ids = [...new Set(hits.map((h) => h.project))];
  const projects = new Map<string, { title: string; icon_url: string | null }>();
  for (let i = 0; i < ids.length; i += 50) {
    const some = await api.get<{ id: string; title: string; icon_url: string | null }[]>(`/catalog/modrinth/projects?${qs({ ids: ids.slice(i, i + 50).join(",") })}`).catch(() => []);
    for (const p of some) projects.set(p.id, p);
  }
  const seen = new Set<string>();
  for (const jar of jars) {
    if (jar.kind === "resourcepack") continue;
    const hit = hits.find((h) => h.hash === jar.sha1);
    if (hit && !seen.has(hit.project)) {
      seen.add(hit.project);
      const p = projects.get(hit.project);
      out.mods.push({ source: "modrinth", kind: jar.kind, project: hit.project, version: hit.version, versionName: hit.versionName, title: p?.title ?? jar.name, ...(p?.icon_url ? { iconUrl: p.icon_url } : {}) });
      if (jar.unused) out.unused.push(hit.project);
    } else if (!hit) {
      out.uploads.push({ file: new File([jar.data.slice()], jar.name, { type: jar.kind === "datapack" ? "application/zip" : "application/java-archive" }), kind: jar.kind });
      if (jar.unused) out.unused.push(jar.name);
    }
  }
  if (f.pack) {
    const hit = hits.find((h) => h.hash === f.pack?.sha1);
    const p = hit && projects.get(hit.project);
    if (hit?.url) {
      out.pack = { url: hit.url, sha1: hit.hash, project: { source: "modrinth", id: hit.project, version: hit.version, versionName: hit.versionName, ...(p ? { title: p.title } : {}), ...(p?.icon_url ? { iconUrl: p.icon_url } : {}) } };
    } else {
      out.packFile = new File([f.pack.data.slice()], f.pack.name, { type: "application/zip" });
      out.pack = { url: "", sha1: "", uploaded: { name: f.pack.name, size: f.pack.data.length, time: new Date().toISOString() }, project: null };
    }
  }
  return out;
}

/**
 * The gigabytes a server needs for a world from the library: for one kept as
 * its own files, which go straight where the world goes, the world and half
 * as much again for it to grow; for one kept as an archive, the archive and
 * the world unpacked beside it, as large as it is out of it where that is
 * known, and else a guess.
 */
const roomFor = (w: LibraryWorld) => Math.ceil((w.kept === "folders" ? w.size * 1.5 : w.size + (w.unpacked || w.size * 4)) / GiB);

/** Which world a server starts with: its original's, a new one, one from the library, or one uploaded. */
type WorldChoice = "kept" | "new" | "library" | "mine";

/** When it is snapshotted: as its organization, as the server it is a copy of, or not. */
type Schedule = "org" | "own" | "off";

/** Everything the form holds. A new server starts from defaults; one made from another, from what that one has. */
interface Values {
  kind: "game" | "modpack" | "import";
  loader: Loader | null;
  version: string;
  /** The loader build, as the server it starts from has it; empty for the newest. */
  loaderVersion: string;
  /** The server to import, for kind "import". */
  archive: Archive | null;
  /** A world of one's own for a new server, instead of a new one. */
  myWorld: { file: File; found: FoundWorld } | null;
  modpack: Modpack | null;
  /** A modpack file from this computer, which the modpack is then, uploaded once the server is made. */
  mrpack: { file: File; found: FoundPack } | null;
  displayName: string;
  /** null while it follows the display name. */
  customName: string | null;
  motd: string;
  picture: PictureChange;
  mods: ContentRef[];
  /** The resource packs offered to players, joined into one, the top one first. */
  packs: FormPack[];
  /** Whether players must take the pack, and what the game asks them. */
  packRequired: boolean;
  packPrompt: string;
  /** Files from this computer for a server not made yet, uploaded once it is, before it first starts. */
  uploads: Upload[];
  /** Content from an imported archive that its world did not load before. */
  unused: string[];
  gamemode: string;
  difficulty: string;
  levelType: string;
  seed: string;
  structures: boolean;
  hardcore: boolean;
  maxPlayers: string;
  pvp: string;
  otherProperties: string;
  join: Join;
  /** Whether players taken off the whitelist are put out: its enforce-whitelist. */
  enforceWhitelist: boolean;
  autoOp: string;
  /** Players named by hand, one a line: on the whitelist, and operators. */
  whitelist: string;
  ops: string;
  /** Saved lists of players, by ID, on the whitelist, and operators. */
  whitelistLists: string[];
  opLists: string[];
  memory: string;
  storage: string;
  /** The node to put it on; empty for the panel to choose. */
  node: string;
  aikar: boolean;
  extraFlags: string;
  hostname: string;
  exposeType: ExposeType;
  /** What its mods and plugins listen on, opened beside the game. */
  ports: PortDraft[];
  sleep: boolean;
  idleMinutes: string;
  schedule: Schedule;
  /** What a schedule of its own sets; the organization's for the rest. */
  ownSchedule: BackupOverride | null;
}

/** Whether two choices of saved lists are the same lists, in any order. */
/**
 * The accounts known of the players a new server's lists name, so that each
 * stays the player it was though their name has changed: none for a name
 * typed in, which the panel looks up.
 */
function playerUUIDsFor(names: string[], known: Record<string, string>): Pick<ServerSpec, "playerUUIDs"> {
  const out: Record<string, string> = {};
  for (const name of names) {
    const uuid = known[name.toLowerCase()];
    if (uuid) out[name.toLowerCase()] = uuid;
  }
  return Object.keys(out).length > 0 ? { playerUUIDs: out } : {};
}

const sameIds = (a: string[], b: string[]) => a.length === b.length && a.every((id) => b.includes(id));

/** The server.properties entries the form has a control of its own for. The rest are "other properties". */
const shown = new Set(["motd", "gamemode", "difficulty", "level-type", "level-seed", "generate-structures", "hardcore", "max-players", "pvp", "white-list", "enforce-whitelist"]);

const fresh: Values = {
  kind: "game",
  // Nothing is picked for you: the type decides what the server can run.
  loader: null,
  version: "LATEST",
  loaderVersion: "",
  archive: null,
  myWorld: null,
  modpack: null,
  mrpack: null,
  displayName: "",
  customName: null,
  motd: "",
  picture: { kind: "none" },
  mods: [],
  packs: [],
  packRequired: false,
  packPrompt: "",
  uploads: [],
  unused: [],
  gamemode: "",
  difficulty: "",
  levelType: "",
  seed: "",
  structures: true,
  hardcore: false,
  maxPlayers: "",
  pvp: "",
  otherProperties: "",
  // Who may join. A new server is its organization's own unless said otherwise.
  join: "viewer",
  enforceWhitelist: true,
  autoOp: "operator",
  whitelist: "",
  ops: "",
  whitelistLists: [],
  opLists: [],
  memory: "4",
  storage: "10",
  node: "",
  // Recommended for every server, and on unless switched off.
  aikar: true,
  extraFlags: "",
  hostname: "",
  exposeType: "Router",
  ports: [],
  sleep: false,
  idleMinutes: "15",
  schedule: "org",
  ownSchedule: null,
};

/** The form filled in with what a server or snapshot has. */
function valuesOf(source: Source, name: string, copying: boolean, leastStorage: number): Values {
  const { spec } = source;
  const p = spec.properties ?? {};
  const byRole = spec.autoWhitelist && spec.autoWhitelist !== "off" ? spec.autoWhitelist : null;
  return {
    kind: spec.modpack ? "modpack" : "game",
    loader: spec.loader,
    version: spec.version,
    loaderVersion: spec.loaderVersion ?? "",
    archive: null,
    myWorld: null,
    modpack: spec.modpack ?? null,
    mrpack: null,
    displayName: (spec.displayName || source.name) + (copying ? " copy" : ""),
    customName: name,
    motd: p["motd"] ?? "",
    picture: { kind: "keep" },
    mods: spec.mods ?? [],
    packs: originalPacks(spec.resourcePack),
    packRequired: !!spec.resourcePack?.enforce,
    packPrompt: spec.resourcePack?.prompt ?? "",
    uploads: [],
    unused: [],
    gamemode: p["gamemode"] ?? "",
    difficulty: p["difficulty"] ?? "",
    levelType: p["level-type"] ?? "",
    seed: p["level-seed"] ?? "",
    structures: p["generate-structures"] !== "false",
    hardcore: p["hardcore"] === "true",
    maxPlayers: p["max-players"] ?? "",
    pvp: p["pvp"] ?? "",
    otherProperties: Object.entries(p)
      .filter(([k]) => !shown.has(k))
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
    join: p["white-list"]?.toLowerCase() !== "true" ? "anyone" : (byRole ?? "list"),
    enforceWhitelist: enforcesWhitelist(p),
    // Not set is the same as "operator".
    autoOp: spec.autoOp || "operator",
    whitelist: (spec.whitelist ?? []).join("\n"),
    ops: (spec.ops ?? []).join("\n"),
    whitelistLists: spec.whitelistLists ?? [],
    opLists: spec.opLists ?? [],
    memory: toGigabytes(spec.resources.memory) || "4",
    storage: String(Math.max(Number(toGigabytes(spec.storage.size)) || 10, leastStorage)),
    // The panel chooses for a copy too, unless asked: the original's node
    // may have no room for both.
    node: "",
    aikar: launchOf(spec).aikar,
    // Not taken from a snapshot, which the server could have written: they
    // run code. A copy of a server that is there takes its own, and one of a
    // template those it was given in the panel.
    extraFlags: source.origin.kind === "server" ? launchOf(spec).extraFlags : (source.flags ?? ""),
    // A server's address is its own, and not taken along.
    hostname: "",
    exposeType: spec.expose?.type ?? "Router",
    // What its mods listen on goes with them; where each is reached is a server's own.
    ports: portDrafts(spec.ports),
    sleep: !!spec.sleep?.enabled,
    idleMinutes: String(spec.sleep?.idleMinutes || 15),
    schedule: !spec.backups ? "org" : spec.backups.enabled === false ? "off" : "own",
    ownSchedule: spec.backups && spec.backups.enabled !== false ? spec.backups : null,
  };
}

/** The form filled in with a template's settings, under the given name. */
function presetValues(p: Preset, name: string | null): Values {
  return {
    ...valuesOf({ origin: { kind: "template", id: p.id }, name: p.name, spec: p.spec, size: 0 }, name ?? "", false, 1),
    displayName: p.name,
    customName: name,
    picture: { kind: "none" },
    // Pinned in its settings, until another version or loader is picked.
    loaderVersion: p.spec.loaderVersion ?? "",
    // There is nothing to copy it from: it is fetched from its address.
    packs: p.spec.resourcePack?.url ? [urlPack(p.spec.resourcePack)] : [],
    // Set in the panel by an admin, not written by a server.
    extraFlags: launchOf(p.spec).extraFlags,
  };
}

/** A new server's form filled in with its organization's defaults, where they say. */
function withDefaults(v: Values, d: ServerDefaults | undefined): Values {
  if (!d) return v;
  const rest = { ...d.properties };
  const take = (key: string) => {
    const value = rest[key];
    delete rest[key];
    return value;
  };
  const [motd, gamemode, difficulty, maxPlayers, pvp, levelType, seed, structures, hardcore] = ["motd", "gamemode", "difficulty", "max-players", "pvp", "level-type", "level-seed", "generate-structures", "hardcore"].map(take);
  const other = Object.entries(rest)
    .map(([k, value]) => `${k}=${value}`)
    .join("\n");
  return {
    ...v,
    loader: d.loader ?? v.loader,
    version: d.version ?? v.version,
    memory: toGigabytes(d.memory) || v.memory,
    storage: toGigabytes(d.storage) || v.storage,
    node: d.node ?? v.node,
    aikar: d.aikarFlags ?? v.aikar,
    extraFlags: d.extraFlags ?? v.extraFlags,
    motd: motd ?? v.motd,
    gamemode: gamemode ?? v.gamemode,
    difficulty: difficulty ?? v.difficulty,
    maxPlayers: maxPlayers ?? v.maxPlayers,
    pvp: pvp ?? v.pvp,
    levelType: levelType ?? v.levelType,
    seed: seed ?? v.seed,
    structures: structures === undefined ? v.structures : structures !== "false",
    hardcore: hardcore === undefined ? v.hardcore : hardcore === "true",
    otherProperties: other || v.otherProperties,
    join: d.join ?? v.join,
    enforceWhitelist: d.enforceWhitelist ?? v.enforceWhitelist,
    autoOp: d.autoOp ?? v.autoOp,
    whitelistLists: d.whitelistLists ?? v.whitelistLists,
    opLists: d.opLists ?? v.opLists,
    exposeType: d.expose ?? v.exposeType,
    sleep: d.sleep ?? v.sleep,
    idleMinutes: d.idleMinutes ? String(d.idleMinutes) : v.idleMinutes,
  };
}

/** The server.properties the form's values come to. An empty value is one the panel does not set. */
function propertiesOf(v: Values): Record<string, string> {
  const properties: Record<string, string> = { ...parseProperties(v.otherProperties) };
  const set = (key: string, value: string) => {
    if (value !== "") properties[key] = value;
  };
  set("motd", v.motd.trim());
  set("gamemode", v.gamemode);
  set("difficulty", v.difficulty);
  set("level-type", v.levelType);
  set("level-seed", v.seed.trim());
  if (!v.structures) properties["generate-structures"] = "false";
  if (v.hardcore) properties["hardcore"] = "true";
  set("max-players", v.maxPlayers);
  set("pvp", v.pvp);
  if (v.join === "anyone") {
    properties["white-list"] = "false";
  } else {
    properties["white-list"] = "true";
    properties["enforce-whitelist"] = String(v.enforceWhitelist);
  }
  return properties;
}

/**
 * The form for making a server, every way one is made: from nothing, or out
 * of a server or a snapshot, which fill it in to start with. Whatever it
 * starts with can be changed before the server is made. A template's
 * settings fill in a new one. For a template of settings alone, it is the
 * form for those, without what is a server's own.
 */
export function ServerForm({
  org,
  source,
  preset,
  templating,
  lead,
  pick,
  world: given,
  defaults,
  taken,
  history,
}: {
  org: string;
  source?: Source;
  preset?: Preset;
  /** The organization's defaults, which a new one starts with where they say: not one made from anything. */
  defaults?: ServerDefaults;
  /** What a new server is to be picked from, to start with. */
  pick?: StartKind;
  /** Making a template of settings alone, or changing the one given. */
  templating?: { template: Template | null };
  /** Put first, before the form's own sections: what a new template starts from. */
  lead?: ReactNode;
  /** A world from the library to start with, picked where it is kept. */
  world?: LibraryWorld;
  taken: Set<string>;
  history: Set<string>;
}) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const me = useMe().data;
  const meta = useMeta().data;
  // A hostname under another organization's domain is refused; its own are said here.
  const domains = useQuery({ queryKey: ["domains", org], queryFn: () => api.get<{ domains: string[] }>(`/orgs/${org}/domains`) });
  // The organization's snapshots: what "the same" is, and where a schedule of its own starts from.
  const policy = useBackupPolicy(org);
  const spec = source?.spec;
  const duplicating = source?.origin.kind === "server";
  // Made from a template, it is a new server, under a name of its own.
  const templated = source?.origin.kind === "template";
  // A server that still exists is being copied; one that is gone gets its name back.
  const copying = !!source && (templated || taken.has(source.name));
  // Whole gigabytes that hold the snapshot's files with some room to spare.
  const leastStorage = source ? Math.max(1, Math.ceil((source.size * 1.2) / GiB)) : 1;
  // One that is gone is brought back under its own name, and its history goes
  // on. A copy is a new server, and takes a name no server or snapshot has.
  const startingName = source ? (templated ? freeName(source.name, new Set([...taken, ...history])) : copying ? freeName(`${source.name}-copy`, new Set([...taken, ...history])) : source.name) : "";
  const forTemplate = !!templating;
  const editing = templating?.template;
  // A world kept with the template it starts from, or with the one being changed.
  const theirs = source?.ownWorld ?? preset?.ownWorld ?? editing?.ownWorld;
  // Which template that is.
  const theirsFrom = source?.origin.kind === "template" ? source.origin.id : (preset?.id ?? editing?.id);
  const [initial] = useState(() => {
    const values = source
      ? // A template made from another is called its copy, until named.
        valuesOf(source, startingName, forTemplate ? templated && !editing : copying && !templated, leastStorage)
      : preset
        ? forTemplate
          ? { ...presetValues(preset, null), displayName: `${preset.name} copy` }
          : presetValues(preset, freeName(slugify(preset.name) || "server", new Set([...taken, ...history])))
        : editing?.spec
          ? presetValues({ id: editing.id, name: editing.name, spec: editing.spec }, null)
          : given
            ? (() => {
                const made = withDefaults(fresh, defaults);
                return { ...made, displayName: given.name, storage: String(Math.max(Number(made.storage), roomFor(given))) };
              })()
            : withDefaults(fresh, defaults);
    // The pack of the world it starts with comes with it.
    const packWorld = packWorldOf(given ?? null, theirs && theirsFrom ? { id: theirsFrom, world: theirs } : null);
    // What the organization's defaults set, which an archive's settings put back to the panel's own.
    const defaulted = (Object.keys(fresh) as (keyof Values)[]).filter((k) => !source && !preset && !editing?.spec && values[k] !== fresh[k] && k !== "displayName" && k !== "storage");
    return { values: packWorld ? withWorldPack(values, packWorld, forTemplate) : values, packWorld: packWorld?.key ?? "", defaulted };
  });
  const start = initial.values;
  // The panel's notes on it: a template's own, or those of what it is made from.
  const [description, setDescription] = useState(editing?.description ?? source?.notes ?? preset?.notes ?? "");
  // The group it is in: a template's own, or that of what it is made from.
  const [group, setGroup] = useState(editing?.group ?? source?.group ?? preset?.group ?? "");
  // A new server can start from a template, a server or a snapshot, picked here.
  const [picking, setPicking] = useState<StartKind | null>(source || preset || forTemplate ? null : (pick ?? null));
  const [v, setRawValues] = useState(start);
  // The ports opened for mods come and go with the mods, as the panel has them.
  const setValues = useCallback(
    (change: SetStateAction<Values>) =>
      setRawValues((was) => {
        const next = typeof change === "function" ? change(was) : change;
        return next.mods === was.mods ? next : { ...next, ports: fitModPorts(was.mods, next.mods, next.ports) };
      }),
    [],
  );
  const importing = v.kind === "import";
  const found = importing ? (v.archive?.found ?? null) : null;
  // Every server starts with a world, which can be chosen whatever it runs
  // and however it is made: a new one, one uploaded, or one from the
  // library. Made from another's files, or from a server's archive with a
  // world in it, it keeps that world unless it is given another.
  const hasKept = !!source || !!found?.world;
  // As the template it comes from says, where it says.
  const [world, setWorld] = useState<WorldChoice>(given ? "library" : theirs ? "mine" : source && source.world !== "new" ? "kept" : "new");
  // One from the organization's library, put in once its files are.
  const [libraryPick, setLibraryPick] = useState<LibraryWorld | null>(given ?? null);
  const [keepTheirs, setKeepTheirs] = useState(!!theirs);
  const usingMine = world === "mine";
  const keepsWorld = world === "kept" && hasKept;
  const mine = usingMine ? v.myWorld : null;
  const fromLibrary = world === "library" ? libraryPick : null;
  // That world, for this one, unless another was chosen.
  const fromTheirs = usingMine && !v.myWorld && keepTheirs && !!theirs && !!theirsFrom && !(forTemplate && editing && theirsFrom === editing.id) ? theirsFrom : null;
  const keepsTheirs = usingMine && !v.myWorld && keepTheirs && !!theirs;
  // The world whose resource pack it is given: whichever it is given, until
  // that is taken off the list.
  const packWorld = packWorldOf(fromLibrary, keepsTheirs && theirs && theirsFrom ? { id: theirsFrom, world: theirs } : null);
  const packWorldKey = packWorld?.key ?? "";
  const lastPackWorld = useRef(initial.packWorld);
  // biome-ignore lint/correctness/useExhaustiveDependencies: only as the world changes
  useEffect(() => {
    if (lastPackWorld.current === packWorldKey) return;
    lastPackWorld.current = packWorldKey;
    setValues((was) => withWorldPack(was, packWorld, forTemplate));
  }, [packWorldKey]);
  // The pack uploaded to that world, while it is on the list.
  const keptWorldPack = v.packs.find((p): p is Extract<FormPack, { from: "world" }> => p.from === "world");
  // What is sent to be unpacked into the server once it is made: the
  // archive of a server, without its world where it is given another, and
  // then a world uploaded.
  const archiveImport =
    found && v.archive
      ? { file: v.archive.file, root: found.root, world: found.world && !keepsWorld ? ("none" as const) : undefined, listed: listed(found), version: found.world && keepsWorld ? found.version : "" }
      : null;
  const worldImport = mine ? { file: mine.file, root: mine.found.root, world: "true" as const, listed: false, version: mine.found.version ?? "" } : null;
  // Of the packs, the original's come with a copy, and the request itself
  // can give the lowest when it is from an address and there are none of
  // those. The rest go in once it is made, bottom first, and are put in
  // order there.
  const kept = v.packs.filter((p) => p.from === "original");
  const lowest = v.packs.at(-1);
  const requested = kept.length === 0 && lowest?.from === "url" ? lowest : null;
  const toAdd = v.packs.filter((p) => p.from !== "original" && p !== requested).reverse();
  const packsChanged = v.packs.map((p) => p.id).join() !== start.packs.map((p) => p.id).join();
  const packSettingsChanged = v.packRequired !== start.packRequired || v.packPrompt !== start.packPrompt;
  // Whether the pack is required, and what is asked, as a request says it: a prompt only where there is or was one.
  const packSettings = { enforce: v.packRequired, ...(v.packPrompt || start.packPrompt ? { prompt: v.packPrompt } : {}) };
  const packWork = toAdd.length > 0 || (kept.length > 0 && kept.map((p) => p.id).join() !== start.packs.map((p) => p.id).join());
  // A template keeps the packs its files have as they are, or none, or is
  // given one from an address: there is nothing to put more in.
  const packsKept = forTemplate && kept.length > 0;
  // A modpack file goes in once the server is made, before it first starts.
  const mrpack = !source && !forTemplate && v.kind === "modpack" && v.modpack?.source === "upload" ? v.mrpack : null;
  const toUpload = v.uploads.length > 0 || packWork || !!archiveImport || !!worldImport || !!mrpack || (!forTemplate && (!!fromTheirs || !!fromLibrary));
  const set = <K extends keyof Values>(key: K, value: Values[K]) => setValues((was) => ({ ...was, [key]: value }));

  const [needsLoader, setNeedsLoader] = useState(false);
  const softwareRef = useRef<HTMLDivElement>(null);
  const versions = useGameVersions(v.kind !== "modpack" ? v.loader : null);
  const [previews, setPreviews] = useState(false);
  // What is saved: for a server, "Latest release" is the newest there is
  // now, which it then keeps. A template keeps "Latest" itself, and each
  // server made from it gets the newest there is then. Not known yet, it is
  // left to the panel to find.
  const latestNow = versions.isPlaceholderData ? undefined : versions.data?.latest;
  const saved = (version: string) => (version === "LATEST" && !forTemplate && latestNow ? latestNow : version);
  // A version picked for one kind of server may have no build for the next.
  useEffect(() => {
    // An imported server keeps the version it ran, listed or not.
    if (source || importing || v.version === "LATEST" || !versions.data || versions.isPlaceholderData || versions.data.all.has(v.version)) return;
    toast.info(`${loaders.find((l) => l.id === v.loader)?.name ?? "This software"} has no build for ${v.version} yet`);
    // A build is for the version it was picked with.
    setValues((was) => ({ ...was, version: "LATEST", loaderVersion: "" }));
  }, [source, importing, v.version, versions.data, versions.isPlaceholderData, v.loader, setValues]);
  const [addingMods, setAddingMods] = useState<PickKind | null>(null);
  // A mod whose version is being picked, by where it is in the list.
  const [versioning, setVersioning] = useState<number | null>(null);
  const versioned = versioning !== null ? v.mods[versioning] : undefined;
  const [moreWorld, setMoreWorld] = useState(false);
  const [moreNetwork, setMoreNetwork] = useState(false);
  const [moreLaunch, setMoreLaunch] = useState(false);
  const [eula, setEula] = useState(false);
  const [startNow, setStartNow] = useState(true);
  const custom = !!spec?.image || (spec?.env?.length ?? 0) > 0;
  const [keepCustom, setKeepCustom] = useState(custom);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // How much of a template's world has been sent, while it is.
  const [sent, setSent] = useState<number | null>(null);
  const [reading, setReading] = useState(false);
  // Where modpacks are searched for: Modrinth, or CurseForge where it is set up.
  const [packSource, setPackSource] = useState<CatalogSource>("modrinth");
  const searchable = useSearchable();
  const packSearchable = searchable(packSource);
  const archiveInput = useRef<HTMLInputElement>(null);
  // The archive read last: one read earlier that ends later is not used.
  const reads = useRef(0);
  // The world archive read last, apart from the server archive: one does not cancel the other.
  const worldReads = useRef(0);

  const name = v.customName ?? slugify(v.displayName);
  const bringingBack = !!source && !copying && name === source.name;
  const nameHint = taken.has(name)
    ? `There is already a server named ${name}.`
    : history.has(name) && !bringingBack
      ? `A deleted server used this name. Choose another${source ? "" : ", or bring it back from Backups"}.`
      : "Cannot be changed later.";
  const routed = v.exposeType === "Router";
  // Reachable with no whitelist: anyone who finds it can join. Said while
  // it is picked, and asked about when this form opens it: not for a copy
  // of a server that is open already, but for one brought back from a
  // snapshot, which is reachable again only now.
  const isOpen = (x: Pick<Values, "join" | "exposeType">) => x.join === "anyone" && x.exposeType !== "None";
  const open = isOpen(v);
  const ask = open && !(source?.origin.kind === "server" && isOpen(start));
  const [askOpen, setAskOpen] = useState(false);
  // What is made, said in the bar along the bottom: its name, what it runs, and its memory.
  const making = [
    v.displayName.trim() || (forTemplate ? "New template" : "New server"),
    v.kind === "modpack"
      ? v.modpack?.title || (v.modpack?.project ? v.modpack.project : "a modpack")
      : v.loader
        ? softwareWords(v.loader, saved(v.version))
        : null,
    `${v.memory} GB`,
  ]
    .filter(Boolean)
    .join(" · ");
  // What content fits. Until a pack is picked, what it will accept is still
  // that of a modpack, whose own loader is the one that counts.
  const software: Software | null =
    v.kind === "modpack" ? { loader: "vanilla", version: v.version, modpack: v.modpack ?? { source: "modrinth", project: "" } } : v.loader ? { loader: v.loader, version: v.version } : null;
  const modsChanged = JSON.stringify(v.mods) !== JSON.stringify(start.mods);
  const portsChanged = JSON.stringify(portsOf(v.ports)) !== JSON.stringify(portsOf(start.ports));
  const takes = software ? kindsFor(software) : [];
  const contentKinds = [...takes, ...(["mod", "plugin", "datapack"] as const).filter((k) => !takes.includes(k) && (v.mods.some((m) => (m.kind ?? "mod") === k) || v.uploads.some((u) => u.kind === k)))];
  // The one pack there is, where it says which game versions it is made for.
  const onlyPack = v.packs.length === 1 ? (v.packs[0].from === "url" || v.packs[0].from === "world" ? v.packs[0].pack : v.packs[0].from === "original" ? (v.packs[0].pack ?? null) : null) : null;
  // "Latest release" is whichever version that is now: picked for a copy of
  // a server already on it, nothing changes.
  const effective = (version: string) => (version === "LATEST" ? (versions.data?.latest ?? version) : version);
  const versionChanged = found ? !!found.version && effective(v.version) !== found.version : effective(v.version) !== effective(start.version);
  // The picture made from it will have: the original's as it is now for a
  // copy of it as it is now, or the one a snapshot holds.
  const brought = source
    ? source.origin.kind === "snapshot"
      ? `/api/v1/orgs/${org}/snapshots/${source.origin.id}/icon`
      : source.snapshot
        ? `/api/v1/orgs/${org}/snapshots/${source.snapshot}/icon`
        : source.live
          ? serverIcon(source.live)
          : undefined
    : undefined;
  // "Server default" for a copy leaves its server.properties as it is; for a
  // new server it is the game's or the modpack's own default.
  const unset = source || importing ? "Server default" : v.kind === "modpack" ? "Modpack default" : undefined;
  // A world that is there already was made with its own seed and type.
  const worldMade = keepsWorld || keepsTheirs || !!mine || !!fromLibrary;
  // An import unpacks next to the archive, so both need room at once, and
  // so does a world uploaded. One from the library comes as an archive too,
  // unpacked beside it: as large as it is out of it where that is known,
  // and else a guess.
  const roomForWorld = worldImport ? (mine?.found.size ?? 0) + worldImport.file.size : fromLibrary && !forTemplate ? roomFor(fromLibrary) * GiB : 0;
  const least = Math.max(leastStorage, Math.ceil(((archiveImport ? (found?.size ?? 0) + archiveImport.file.size : 0) + roomForWorld) / GiB));
  // Every version, in the order they came out, to tell which is newer.
  const allVersions = useGameVersions();
  // Made from another's files, it keeps their world unless given another.
  const keepsOriginal = !!source && keepsWorld;
  // Where that world was last opened: as the original's game said, or in
  // the version it was on.
  const originalWorld = source?.worldVersion && allVersions.data?.ordered.includes(source.worldVersion) ? source.worldVersion : source && runsOn(source.spec, undefined);
  // The version the world it starts with was last opened in, where known.
  const givenVersion =
    (mine ? mine.found.version : fromLibrary ? fromLibrary.version : keepsTheirs ? theirs?.version : keepsWorld && found?.world ? found.version : keepsOriginal ? originalWorld : "") || "";
  // The version it is to run: a modpack's is the one the pack is built for.
  const packGame = usePackGame(v.kind === "modpack" ? v.modpack : null);
  const running = v.kind === "modpack" ? packGame : effective(v.version);
  // A world from a newer version than it is to run, which that version cannot open.
  const worldTooNew = newerThan(allVersions.data?.ordered, givenVersion, running);
  // A server made from another's files, or a server's archive, with a world
  // they did not come with: the files stay, and plugin data in them may be
  // about the world they came with. The template's own world, or its
  // files', is theirs; a new one is too where the template starts its
  // servers with one.
  const swapsWorld =
    !forTemplate &&
    (templated
      ? world === "library" || (world === "mine" && !keepsTheirs) || (world === "new" && (!!theirs || source?.world !== "new"))
      : hasKept && !keepsWorld);
  const swappedFrom = templated ? "the template" : importing ? "the archive" : "the original";
  // Said to be meant once asked: the panel refuses it otherwise.
  const meant = worldTooNew ? { newerWorld: "true" } : {};
  const [askNewer, setAskNewer] = useState(false);
  const [readingWorld, setReadingWorld] = useState(false);
  const worldInput = useRef<HTMLInputElement>(null);

  // Picks were filtered to fit one kind of server, so they do not carry over
  // to another.
  const changeSoftware = (change: Partial<Values>) => {
    // Files to upload were picked for it too: a mod is not a plugin.
    const cleared = v.mods.length + v.uploads.length;
    if (cleared > 0) toast.info(`Removed ${cleared} item${cleared === 1 ? "" : "s"} that no longer fit`);
    // A modpack file is let go of with the modpack, and the picture it brought.
    const dropping = !!v.mrpack && !!change.kind && change.kind !== "modpack";
    if (change.kind && change.kind !== "modpack") pictureFromPack(null);
    // The pinned build goes with the type and version it is for, and comes
    // back with them, as in Settings.
    const from = found ?? start;
    setValues((was) => {
      const next = { ...was, ...change, mods: [], uploads: [], ...(dropping ? { modpack: null, mrpack: null } : {}) };
      return { ...next, loaderVersion: next.kind !== "modpack" && next.loader === from.loader && next.version === from.version ? from.loaderVersion : "" };
    });
  };

  const chooseWorld = (next: WorldChoice) => {
    if (next === world) return;
    if (next !== "mine") {
      // A world still being read is not used.
      worldReads.current++;
      setReadingWorld(false);
      set("myWorld", null);
    }
    // A new world gets a seed of its own, unless one is given; the one it
    // keeps has the seed it was made with.
    if (hasKept) set("seed", next === "kept" ? start.seed : "");
    setWorld(next);
    // Its picture goes with it, and comes back with it.
    if (next === "library" && libraryPick) void libraryPicture(libraryPick);
    else pictureFromWorld(null);
  };

  /** The picture in a world's archive, as a file. */
  const iconOf = (w: { icon?: Uint8Array }) => (w.icon ? new File([w.icon.slice()], "icon.png", { type: "image/png" }) : null);

  /** Reads an archive of a world, to start the server with. */
  const pickWorld = async (file: File) => {
    setError(null);
    setReadingWorld(true);
    const read = ++worldReads.current;
    try {
      const w = await inspectWorld(file);
      if (read !== worldReads.current) return;
      setValues((was) => {
        // Opened in the version it was last opened in, where there is one.
        // A copy keeps its original's, which its content was picked for: a
        // world too new for it is said.
        const version = !source && w.version && versions.data?.all.has(w.version) ? w.version : was.version;
        return {
          ...was,
          myWorld: { file, found: w },
          version,
          // A loader build is for the version it was picked with.
          ...(version !== was.version ? { loaderVersion: "" } : {}),
          storage: String(Math.max(Number(was.storage) || 10, Math.ceil((w.size * 1.5 + file.size) / GiB))),
        };
      });
      pictureFromWorld(iconOf(w));
    } catch (err) {
      if (read === worldReads.current) setError(err instanceof ArchiveError ? err.message : "Could not read this archive.");
    } finally {
      if (read === worldReads.current) setReadingWorld(false);
    }
  };

  // The picture a world brings, else the one an uploaded modpack brings,
  // unless one was chosen here, none included: a server looks as the world it
  // is given does, then as its pack. Without either, a copy keeps its
  // original's, and an import the archive's. Each is kept apart, so choosing
  // another world does not lose the pack's.
  const pictureChosen = useRef(false);
  const broughtBy = useRef<{ world: File | null; pack: File | null }>({ world: null, pack: null });
  const showBrought = () => {
    if (forTemplate || pictureChosen.current) return;
    const file = broughtBy.current.world ?? broughtBy.current.pack;
    setValues((was) => ({ ...was, picture: file ? { kind: "file", file } : source ? { kind: "keep" } : { kind: "none" } }));
  };
  // Counted, so that one fetched too slowly does not land on the world picked since.
  const pictures = useRef(0);
  const pictureFromWorld = (file: File | null) => {
    pictures.current++;
    broughtBy.current.world = file;
    showBrought();
  };
  // Counted too, for a pack's picture still being fetched when another is picked.
  const packPictures = useRef(0);
  // A pack's picture still being fetched, which a server is not made without.
  const [fetchingPackPicture, setFetchingPackPicture] = useState(false);
  const pictureFromPack = (file: File | null) => {
    packPictures.current++;
    setFetchingPackPicture(false);
    broughtBy.current.pack = file;
    showBrought();
  };
  /** The picture of a pack picked from Modrinth, where it has one. */
  const packPictureFrom = async (url: string | null | undefined) => {
    const asked = ++packPictures.current;
    setFetchingPackPicture(!!url);
    const file = url ? await pictureAt(url) : null;
    if (asked === packPictures.current) pictureFromPack(file);
  };
  /** The picture of a world in the library, as a file, or none. */
  const libraryPicture = async (w: LibraryWorld) => {
    const asked = ++pictures.current;
    let file: File | null = null;
    try {
      const res = await fetch(worldIcon(org, w.id));
      if (res.ok) file = new File([await res.blob()], "icon.png", { type: res.headers.get("content-type") ?? "image/png" });
    } catch {
      // None, then.
    }
    if (asked === pictures.current) pictureFromWorld(file);
  };
  // The world in a server's archive is the one it keeps, unless another was
  // chosen; with none in it, it gets a new one.
  // biome-ignore lint/correctness/useExhaustiveDependencies: only as the archive comes and goes
  useEffect(() => {
    if (found?.world && world === "new") setWorld("kept");
    else if (!hasKept && world === "kept") setWorld("new");
  }, [found, hasKept]);
  // One picked where it is kept has its picture to begin with.
  // biome-ignore lint/correctness/useExhaustiveDependencies: once, for the world it was opened with
  useEffect(() => {
    if (given) void libraryPicture(given);
  }, []);

  /**
   * The form as the panel's own defaults have it where the organization's
   * filled it in and nobody changed it since: an imported server keeps what
   * its archive has, not those.
   */
  const asBuiltIn = (now: Values): Values => {
    const out: Record<string, unknown> = { ...now };
    for (const k of initial.defaulted) if (now[k] === start[k]) out[k] = fresh[k];
    return out as unknown as Values;
  };

  /** Reads an archive of a server and fills the form in with what it says. */
  const pickArchive = async (file: File) => {
    setError(null);
    setReading(true);
    const read = ++reads.current;
    try {
      const f = await inspectServer(file);
      const content = await contentOf(f);
      if (read !== reads.current) return;
      const p = f.properties;
      setValues((now) => {
        const was = asBuiltIn(now);
        return {
        ...was,
        kind: "import",
        archive: { file, found: f },
        loader: f.loader,
        version: f.version || "LATEST",
        loaderVersion: f.loaderVersion,
        mods: content.mods,
        uploads: content.uploads,
        unused: content.unused,
        displayName: was.displayName || (f.root.split("/").pop() || file.name.replace(/\.(zip|tar|tgz|tar\.gz)$/i, "")),
        motd: p.motd ?? was.motd,
        gamemode: named(p.gamemode, gameModes),
        difficulty: named(p.difficulty, difficulties),
        hardcore: p.hardcore === "true",
        maxPlayers: p["max-players"] ?? "",
        pvp: p.pvp ?? "",
        join: p["white-list"]?.toLowerCase() === "true" ? "list" : "anyone",
        enforceWhitelist: enforcesWhitelist(p),
        // Its own lists, to see and change here.
        whitelist: f.whitelist.join("\n"),
        ops: f.ops.join("\n"),
        // As much memory as it had, with the room beside Java the panel keeps.
        memory: f.heap > 0 ? String(Math.ceil(((f.heap + 768) / 0.9 / 1024) * 2) / 2) : was.memory,
        // The one server.properties gives players, or else a pack file it has.
        ...(() => {
          const given = packOf(p);
          const packs = given ? [urlPack(given)] : content.packFile ? [filePack(content.packFile)] : content.pack ? [urlPack(content.pack)] : [];
          return { packs, packRequired: p["require-resource-pack"] === "true", packPrompt: given?.prompt ?? "" };
        })(),
        storage: String(Math.max(10, Math.ceil((f.size * 1.5 + file.size) / GiB))),
        };
      });
      setNeedsLoader(false);
    } catch (err) {
      if (read === reads.current) setError(err instanceof ArchiveError ? err.message : "Could not read this archive.");
    } finally {
      if (read === reads.current) setReading(false);
    }
  };

  /** Reads a modpack file and makes it the modpack, filled in as one picked from Modrinth. */
  const pickPack = async (file: File | undefined) => {
    if (!file) return;
    setError(null);
    setReading(true);
    const read = ++reads.current;
    try {
      const found = await inspectPack(file);
      if (read !== reads.current) return;
      const title = packName(found, file);
      setValues((was) => ({
        ...was,
        modpack: { source: "upload", project: file.name, title, versionName: found.versionId || undefined, gameVersion: found.gameVersion, loader: found.loader },
        mrpack: { file, found },
        displayName: was.displayName || title,
      }));
      pictureFromPack(found.icon ? new File([found.icon.slice()], "icon.png", { type: "image/png" }) : null);
    } catch (err) {
      if (read === reads.current) setError(err instanceof ArchiveError ? err.message : "Could not read this file.");
    } finally {
      if (read === reads.current) setReading(false);
    }
  };

  /** Takes the modpack off, and the picture it brought. */
  const dropPack = () => {
    pictureFromPack(null);
    setValues((was) => ({ ...was, modpack: null, mrpack: null }));
  };

  /** Sends the modpack file to a server just made. */
  const sendPack = (w: SetupWork, path: string, file: File, label: string) =>
    meta?.snapshots
      ? w.sendStaged<Server>(label, org, file, (upload) => api.put<Server>(`${path}/modpack?${qs({ name: file.name, upload, size: file.size, wait: "true" })}`, undefined))
      : w.send<Server>(label, `${path}/modpack?${qs({ name: file.name, wait: "true" })}`, file);

  /** A schedule of its own, every part of it named, as the server's settings save one. */
  const ownBackups = (): BackupOverride => {
    const own = policy.data ? scheduleOf(policy.data, v.ownSchedule) : null;
    return { enabled: true, minute: own?.minute ?? v.ownSchedule?.minute ?? null, keep: own?.keep ?? v.ownSchedule?.keep ?? null };
  };

  /** A new server's request: everything chosen, and nothing else. */
  const newRequest = (): Partial<ServerSpec> => {
    const properties = propertiesOf(v);
    // Not on the whitelist is the game's own default.
    if (properties["white-list"] === "false") delete properties["white-list"];
    // What the template's settings have that this form has no place for
    // goes with them as it is.
    const base = source ? undefined : (preset?.spec ?? editing?.spec);
    return {
      displayName: v.displayName,
      eula,
      resources: { memory: fromGigabytes(v.memory), ...(base?.resources?.cpu ? { cpu: base.resources.cpu } : {}) },
      storage: { size: fromGigabytes(v.storage), ...(base?.storage?.storageClassName ? { storageClassName: base.storage.storageClassName } : {}) },
      ...(base?.opMembers ? { opMembers: base.opMembers } : {}),
      ...(base?.whitelistMembers ? { whitelistMembers: base.whitelistMembers } : {}),
      expose: v.exposeType === "None" ? { type: "None" } : { type: v.exposeType, hostname: v.hostname.trim() },
      // Said even as none where mods need ports: left out, the panel would
      // open theirs again.
      ...(portsOf(v.ports).length > 0 || touchesKnownMods([], v.mods) ? { ports: portsOf(v.ports) } : {}),
      mods: v.mods,
      // The rest are the server's once it is made.
      ...(requested?.from === "url" ? { resourcePack: { ...requested.pack, ...packSettings } } : {}),
      properties,
      // Members from this role up who have linked a Minecraft account are let in.
      ...(v.join !== "anyone" && v.join !== "list" ? { autoWhitelist: v.join } : {}),
      ...(v.autoOp !== "operator" ? { autoOp: v.autoOp as ServerSpec["autoOp"] } : {}),
      ...(lines(v.whitelist).length > 0 ? { whitelist: lines(v.whitelist) } : {}),
      ...(lines(v.ops).length > 0 ? { ops: lines(v.ops) } : {}),
      ...playerUUIDsFor([...lines(v.whitelist), ...lines(v.ops)], { ...base?.playerUUIDs, ...(found && found.properties["online-mode"]?.toLowerCase() !== "false" ? found.playerUUIDs : {}) }),
      ...(v.whitelistLists.length > 0 ? { whitelistLists: v.whitelistLists } : {}),
      ...(v.opLists.length > 0 ? { opLists: v.opLists } : {}),
      ...(v.sleep && routed ? { sleep: { enabled: true, idleMinutes: Number(v.idleMinutes) || 15 } } : {}),
      ...(v.schedule === "off" ? { backups: { enabled: false } } : v.schedule === "own" ? { backups: ownBackups() } : {}),
      jvm: { aikarFlags: v.aikar, extraFlags: v.extraFlags },
      // The game looks for its picture and its files when it starts, so a
      // server given any is made stopped and started once they are there.
      ...(v.picture.kind === "file" || toUpload ? { state: "Stopped" as const } : {}),
      ...(v.kind === "modpack" ? { modpack: v.modpack ?? undefined } : { loader: v.loader ?? undefined, version: saved(v.version), ...(v.loaderVersion.trim() ? { loaderVersion: v.loaderVersion.trim() } : {}) }),
    };
  };

  /**
   * The request for a server made from another: what it is given to run on,
   * and of the rest only what was changed. What is left out is taken from
   * the original, which also has what this form does not show.
   */
  const copyRequest = (): Partial<ServerSpec> => {
    const changes: Partial<ServerSpec> = {};
    if (versionChanged) changes.version = saved(v.version);
    if (v.loaderVersion.trim() !== start.loaderVersion) changes.loaderVersion = v.loaderVersion.trim();
    // A setting put back on "Server default", or taken out of the other
    // properties, is sent as null: the panel stops setting it, and the copied
    // server.properties keeps what it has.
    const now = propertiesOf(v);
    const was = propertiesOf(start);
    const properties: Record<string, string | null> = {};
    for (const key of new Set([...Object.keys(now), ...Object.keys(was)])) {
      if (now[key] !== was[key]) properties[key] = now[key] ?? null;
    }
    if (Object.keys(properties).length > 0) changes.properties = properties as Record<string, string>;
    if (v.join !== start.join && v.join !== "anyone") changes.autoWhitelist = v.join === "list" ? "off" : v.join;
    if (v.autoOp !== start.autoOp) changes.autoOp = v.autoOp as ServerSpec["autoOp"];
    if (v.whitelist !== start.whitelist) changes.whitelist = lines(v.whitelist);
    if (v.ops !== start.ops) changes.ops = lines(v.ops);
    if (!sameIds(v.whitelistLists, start.whitelistLists)) changes.whitelistLists = v.whitelistLists;
    if (!sameIds(v.opLists, start.opLists)) changes.opLists = v.opLists;
    const sleeps = v.sleep && routed;
    if (sleeps !== start.sleep || (sleeps && v.idleMinutes !== start.idleMinutes)) changes.sleep = { enabled: sleeps, idleMinutes: Number(v.idleMinutes) || 15 };
    if (v.schedule !== start.schedule || (v.schedule === "own" && JSON.stringify(v.ownSchedule) !== JSON.stringify(start.ownSchedule))) {
      changes.backups = v.schedule === "off" ? ({ enabled: false, minute: null, keep: null } satisfies BackupOverride) : v.schedule === "own" ? ownBackups() : null;
    }
    if (modsChanged) changes.mods = v.mods;
    // With mods that need ports changed, the ports are said as they are here.
    if (portsChanged || (modsChanged && touchesKnownMods(start.mods, v.mods))) changes.ports = portsOf(v.ports);
    // A template says whether its servers start a world of their own: one
    // of its own is one too, put in once its files are.
    if (forTemplate) Object.assign(changes, { world: world === "kept" ? null : "new" });
    // Left out, the original's comes with it, an uploaded one in its files.
    // Given again only made required or with another prompt, it keeps its
    // file and what it was joined from: the panel knows it by its address,
    // and a request does not say a pack was uploaded. With none of the
    // original's kept, it goes, for the lowest from an address or for none.
    if (kept.length > 0 && packSettingsChanged && spec?.resourcePack) {
      changes.resourcePack = { ...spec.resourcePack, ...packSettings, uploaded: null };
    } else if (kept.length === 0 && (packsChanged || packSettingsChanged)) {
      changes.resourcePack = requested?.from === "url" ? { ...requested.pack, ...packSettings, uploaded: null } : null;
    }
    const jvm: NonNullable<ServerSpec["jvm"]> = {};
    if (v.aikar !== start.aikar) jvm.aikarFlags = v.aikar;
    if (v.extraFlags !== start.extraFlags) jvm.extraFlags = v.extraFlags;
    // An original with them only in its environment has neither field: the
    // one not changed is sent too, or it would be lost as the other is set.
    const legacy = spec?.jvm?.aikarFlags == null && !spec?.jvm?.extraFlags;
    if (Object.keys(jvm).length > 0) changes.jvm = legacy ? { aikarFlags: v.aikar, extraFlags: v.extraFlags } : jvm;
    return {
      displayName: v.displayName,
      // Files to upload go in before it first starts: it is started after.
      state: startNow && !toUpload ? "Running" : "Stopped",
      resources: { memory: fromGigabytes(v.memory) },
      storage: { size: fromGigabytes(v.storage) },
      // Reached the way the original is unless that was changed: a server
      // that is not exposed at all is not given an address because it was
      // copied. A fixed address or port is the original's own and is not
      // taken along.
      expose: v.exposeType === "None" ? { type: "None" } : { type: v.exposeType, hostname: v.hostname.trim() },
      ...(keepCustom ? { image: spec?.image, env: spec?.env } : {}),
      ...changes,
    };
  };

  /** Picks a world from the library, with room on the server for it. */
  const pickLibrary = (w: LibraryWorld) => {
    setLibraryPick(w);
    void libraryPicture(w);
    if (!forTemplate) setValues((was) => ({ ...was, storage: String(Math.max(Number(was.storage) || 0, leastStorage, roomFor(w))) }));
  };

  /** Puts the world picked from the library into a server just made. */
  const importLibrary = async (w: SetupWork, server: string, title: string) => {
    if (!fromLibrary) return;
    w.say("Putting the world in");
    try {
      await api.put<Server>(`${serverPath(org, server)}/import?${qs({ world: "true", library: fromLibrary.id, ...meant, wait: "true" })}`, undefined);
    } catch (err) {
      const why = err instanceof ApiError ? err.message : "something went wrong.";
      throw new SetupFailed(`${title} was made without ${fromLibrary.name}: ${why} Replace the world in the server's Settings, then start the server.`, `/o/${org}/s/${server}/settings`);
    }
  };

  /** Puts the world kept with the template it is made from into a server just made, from where the panel keeps it. */
  const importTheirs = async (w: SetupWork, server: string, title: string) => {
    if (!fromTheirs) return;
    w.say("Putting the world in");
    try {
      await api.put<Server>(`${serverPath(org, server)}/import?${qs({ world: "true", template: fromTheirs, ...meant, wait: "true" })}`, undefined);
    } catch (err) {
      const why = err instanceof ApiError ? err.message : "something went wrong.";
      throw new SetupFailed(`${title} was made without the template's world: ${why} Replace the world in the server's Settings, then start the server.`, `/o/${org}/s/${server}/settings`);
    }
  };

  /**
   * Sends the archive to a server just made, to be unpacked into it. One
   * the panel turned down is no use without its files: it is deleted again.
   * A lost connection is not known to have failed, as the panel goes on
   * with what it was sent: that one is kept, to be looked at.
   */
  const importArchive = async (w: SetupWork, server: string, title: string, toImport: typeof archiveImport | typeof worldImport) => {
    if (!toImport) return;
    const path = serverPath(org, server);
    // A world sent to a server that has files of its own, from another or
    // from an archive, leaves those as they are when it is turned down.
    const filesKept = toImport.world === "true" && (!!source || !!archiveImport);
    try {
      // In parts, so that a connection lost for a moment does not lose what
      // was sent, and an archive of any size goes.
      await w.sendParts(`Sending ${toImport.file.name}`, path, toImport.file, (upload) =>
        api.put<Server>(
          `${path}/import?${qs({ root: toImport.root, ...(toImport.world ? { world: toImport.world } : {}), ...(toImport.listed ? { content: "listed" } : {}), ...(toImport.world === "true" ? {} : { players: "listed" }), version: toImport.version, ...meant, from: "upload", file: toImport.file.name, upload, size: toImport.file.size, wait: "true" })}`,
          {},
        ),
      );
    } catch (err) {
      if (filesKept && err instanceof ApiError && (cancelled(err) || (err.status >= 400 && err.code !== "error"))) {
        const why = cancelled(err) ? "the upload was stopped." : err.message;
        throw new SetupFailed(`${title} was made without ${toImport.file.name}: ${why} Replace the world in the server's Settings, then start the server.`, `/o/${org}/s/${server}/settings`);
      }
      if (err instanceof ApiError && (cancelled(err) || (err.status >= 400 && err.code !== "error"))) {
        const why = cancelled(err) ? "the upload was stopped." : err.message;
        const removed = await removeServer(server);
        await qc.invalidateQueries({ queryKey: keys.servers(org) });
        if (!removed) throw new SetupFailed(`Could not import ${title}: ${why} The server could not be removed either: delete it in Settings.`, `/o/${org}/s/${server}/settings`);
        throw new SetupFailed(`Could not import ${title}: ${why} Nothing was kept.`);
      }
      throw new SetupFailed(`Lost touch with the panel while importing ${title}. Check the server's files before starting it.`, `/o/${org}/s/${server}/files`);
    }
  };

  /**
   * Deletes a server made only to be imported into. An import cut short may
   * hold it for a moment more, until the panel has let go of it.
   */
  const removeServer = async (server: string) => {
    for (let tries = 0; tries < 30; tries++) {
      try {
        await api.del(`${serverPath(org, server)}?snapshot=false`);
        return true;
      } catch (err) {
        if (err instanceof ApiError && err.status === 404) return true;
        if (!(err instanceof ApiError) || err.status !== 409) return false;
      }
      await new Promise((r) => setTimeout(r, 1000));
    }
    return false;
  };

  /**
   * Uploads the files chosen for a server just made, one at a time, and
   * gives it its packs. One that did not go leaves the rest unsent and the
   * server stopped, to be given them on its Content page.
   */
  const uploadAll = async (w: SetupWork, server: string) => {
    const path = serverPath(org, server);
    const files = toAdd.filter((p) => p.from === "file");
    const all = v.uploads.length + files.length + (mrpack ? 1 : 0);
    let n = 0;
    const label = (name: string) => (all > 1 ? `${name} (${++n} of ${all})` : name);
    try {
      if (mrpack) await sendPack(w, path, mrpack.file, label(mrpack.file.name));
      for (const { file, kind } of v.uploads) {
        await w.send<Server>(label(file.name), `${path}/content?${qs({ kind, name: file.name, wait: "true" })}`, file);
      }
      if (packWork) await givePacks(w, path, label);
    } catch (err) {
      const why = cancelled(err) ? "the upload was stopped." : err instanceof Error ? err.message : "an upload failed.";
      throw new SetupFailed(`Not started: ${why} Add the rest on the Content page, then start the server.`, `/o/${org}/s/${server}/content`);
    } finally {
      await qc.invalidateQueries({ queryKey: keys.servers(org) });
    }
  };

  /**
   * Puts the packs that were not in the request on a server just made,
   * bottom first, each on top of those before, then all of them in the
   * order picked, and says whether they are required and what is asked.
   */
  const givePacks = async (w: SetupWork, path: string, label: (name: string) => string) => {
    // What each is called on the server, by its own.
    const sha = new Map<string, string>();
    let now = await api.get<Server>(path);
    for (const p of toAdd) {
      if (w.signal.aborted) throw new ApiError(0, "aborted", "The upload was stopped.");
      const has = !!now.spec.resourcePack?.url;
      if (p.from === "url") {
        const { url, sha1, project, formats } = p.pack;
        now = has
          ? await api.post<Server>(`${path}/resource-packs/url?wait=true`, { url, sha1, project, formats })
          : await api.patch<Server>(path, { spec: { resourcePack: { url, sha1, project, formats, ...packSettings } } });
      } else if (p.from === "file") {
        now = await w.send<Server>(label(p.file.name), `${path}/${has ? "resource-packs" : "resource-pack"}?${qs({ name: p.file.name, wait: "true" })}`, p.file, has ? "POST" : "PUT");
      } else if (p.from === "world") {
        // From where the panel keeps it, rather than from here.
        w.say("Adding the world's resource pack");
        const from = qs({ ...p.home, wait: "true" });
        now = has ? await api.post<Server>(`${path}/resource-packs?${from}`) : await api.put<Server>(`${path}/resource-pack?${from}`, undefined);
      }
      const rp = now.spec.resourcePack;
      sha.set(p.id, rp?.stack?.[0]?.sha1 ?? rp?.sha1 ?? "");
    }
    const stack = now.spec.resourcePack?.stack ?? [];
    if (stack.length > 0) {
      // The original's only pack is the one on it that was not added here.
      const added = new Set(sha.values());
      const theirs = stack.find((s) => !added.has(s.sha1) && !v.packs.some((p) => p.from === "original" && p.stacked?.sha1 === s.sha1))?.sha1;
      const order = v.packs.map((p) => (p.from === "original" ? (p.stacked?.sha1 ?? theirs) : sha.get(p.id))).filter((x): x is string => !!x);
      if (order.join() !== stack.map((s) => s.sha1).join()) now = await api.put<Server>(`${path}/resource-packs?wait=true`, { order });
    }
    const rp = now.spec.resourcePack;
    if (!!rp?.enforce !== v.packRequired || (rp?.prompt ?? "") !== v.packPrompt) {
      await api.patch<Server>(path, { spec: { resourcePack: { enforce: v.packRequired, prompt: v.packPrompt } } });
    }
  };

  /** Starts a server just made, once its files are in. */
  const startIt = async (w: SetupWork, server: string) => {
    w.say("Starting");
    try {
      await api.post(`${serverPath(org, server)}/start`);
    } catch (err) {
      throw new SetupFailed(`Created but could not start${err instanceof Error ? `: ${err.message}` : "."}`, `/o/${org}/s/${server}`);
    }
  };

  /**
   * Waits for a copy's own files to be copied in, which what is uploaded
   * joins, and checks that they all were.
   */
  const copied = async (w: SetupWork, server: string) => {
    w.say("Copying files", true);
    const path = serverPath(org, server);
    const since = Date.now();
    let lost = 0;
    const stopped = () => new SetupFailed("Not started: the upload was stopped. Add the files on the Content page, then start the server.", `/o/${org}/s/${server}/content`);
    for (;;) {
      if (w.signal.aborted) throw stopped();
      const op = await api.get<Operation | null>(`${path}/operation`).then(
        (running) => running ?? null,
        (err) => {
          // Gone, as when it was deleted meanwhile: there is nothing to give
          // files to. Just made, the panel may not have caught up with it.
          if (err instanceof ApiError && err.status === 404 && Date.now() - since > 15_000) throw new SetupFailed("The server is gone: nothing was uploaded.");
          return "unknown" as const;
        },
      );
      lost = op === "unknown" ? lost + 1 : 0;
      // Asked again for a minute, then given up on.
      if (lost > 60) throw new SetupFailed("Lost touch with the panel while the files were copied. Nothing was uploaded.", `/o/${org}/s/${server}`);
      if (op === null) break;
      await new Promise((r) => setTimeout(r, 1000));
    }
    // Ended is not done: a copy that failed leaves the server marked. The
    // mark may take a moment to be seen gone.
    for (let tries = 0; ; tries++) {
      const made = await api.get<Server>(path).catch(() => null);
      if (made && !made.unfinished) return;
      if (tries >= 5) throw new SetupFailed(made?.unfinished ?? "Could not tell whether the files were copied. Nothing was uploaded.", `/o/${org}/s/${server}`);
      await new Promise((r) => setTimeout(r, 1000));
    }
  };

  /** Hands what is left of making it to the panel's corner, and goes to it. */
  const handOff = (server: string, work: (w: SetupWork) => Promise<void>) => {
    const title = v.displayName || server;
    startSetup(org, server, title, work, (ok) => {
      void qc.invalidateQueries({ queryKey: keys.servers(org) });
      if (ok) toast.info(`${title} is set up`);
    });
    navigate(`/o/${org}/s/${server}`);
  };

  /** Keeps the settings as a template, or as the one being changed. What is a server's own is left out. */
  const saveTemplate = async () => {
    setBusy(true);
    setError(null);
    const words = { name: v.displayName.trim(), description: description.trim(), group };
    let body: object;
    if (source) {
      // Its files are its source's, and what was changed of them goes with
      // them, as a copy's request would ask for it.
      const from = source.origin.kind === "server" ? { server: source.origin.name } : source.origin.kind === "template" ? { template: source.origin.id } : { snapshot: source.origin.id };
      body = { ...words, changes: copyRequest(), ...(editing ? {} : from) };
    } else {
      const spec = newRequest();
      delete spec.eula;
      delete spec.state;
      delete spec.displayName;
      body = { ...words, spec };
    }
    let id = editing?.id;
    try {
      if (editing) await api.patch(`/orgs/${org}/templates/${editing.id}`, body);
      else id = (await api.post<Template>(`/orgs/${org}/templates`, body)).id;
      // Its own world: the one chosen here, the one of the template it
      // starts from, or none.
      const path = `/orgs/${org}/templates/${id}/world`;
      if (mine) {
        const { found, file } = mine;
        // In parts, as large as there is room for.
        const uploads = (q: Record<string, string | number | undefined>) => `/orgs/${org}/uploads?${qs(q)}`;
        const upload = await sendInParts(uploads, uploads, file, (p) => setSent(p.total ? p.sent / p.total : 0));
        await api.put(`${path}?${qs({ root: found.root, name: found.name, version: found.version ?? "", file: file.name, upload, size: file.size })}`, undefined);
      } else if (fromLibrary) {
        await api.put(`${path}?${qs({ library: fromLibrary.id, ...(keptWorldPack ? { pack: "true" } : {}) })}`, undefined);
      } else if (keepsTheirs && theirsFrom && theirsFrom !== id) {
        await api.put(`${path}?${qs({ from: theirsFrom, ...(keptWorldPack ? { pack: "true" } : {}) })}`, undefined);
      } else if (!keepsTheirs && editing?.ownWorld) {
        await api.del(path);
      }
      // The pack uploaded to its world is kept with the world, and so is
      // whether players must take it and what they are asked.
      if (keptWorldPack && (!!keptWorldPack.pack.enforce !== v.packRequired || (keptWorldPack.pack.prompt ?? "") !== v.packPrompt)) {
        await api.patch(path, { resourcePack: { enforce: v.packRequired, prompt: v.packPrompt } });
      } else if (!keptWorldPack && keepsTheirs && theirsFrom === id && editing?.ownWorld?.resourcePack) {
        await api.patch(path, { resourcePack: null });
      }
      await qc.invalidateQueries({ queryKey: keys.templates(org) });
      navigate(`/o/${org}/templates`);
    } catch (err) {
      const why = err instanceof ApiError ? err.message : "something went wrong.";
      setSent(null);
      setBusy(false);
      // Made, but without its world: it is changed from here on.
      if (!editing && id) {
        await qc.invalidateQueries({ queryKey: keys.templates(org) });
        navigate(`/o/${org}/templates/${id}/edit`);
        toast.error(`The template's world was not kept: ${why} Choose the world again.`);
        return;
      }
      setError(err instanceof ApiError ? err.message : "Could not save the template.");
    }
  };

  const submit = async (e?: React.FormEvent, sure = false, sureNewer = false) => {
    e?.preventDefault();
    if (!source && v.kind === "modpack" && !v.modpack) return setError("Pick a modpack.");
    if (!source && importing && !v.archive) return setError("Choose an archive.");
    if (usingMine && !v.myWorld && !keepsTheirs) return setError("Choose a world, or make a new one.");
    if (world === "library" && !libraryPick) return setError("Pick a world from the library.");
    if (!source && v.kind !== "modpack" && !v.loader) {
      setNeedsLoader(true);
      softwareRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
      return;
    }
    if (forTemplate) return saveTemplate();
    // A world the version picked cannot open: asked first.
    if (worldTooNew && !sureNewer) return setAskNewer(true);
    setAskNewer(false);
    if (ask && !sure) return setAskOpen(true);
    setAskOpen(false);
    setBusy(true);
    setError(null);
    const title = v.displayName || name;
    try {
      if (source) {
        const from =
          source.origin.kind === "server" ? { fromServer: source.origin.name } : source.origin.kind === "template" ? { fromTemplate: source.origin.id } : { fromSnapshot: source.origin.id };
        // Left out, it keeps the one its files bring.
        const pictured = v.picture.kind === "file" ? { picture: await pictureForRequest(v.picture.file) } : v.picture.kind === "none" ? { picture: null } : {};
        // "auto" lets the panel choose for a copy of a server kept to some
        // nodes, which would otherwise be kept to them too.
        const placed = v.node === "auto" ? { spec: { ...copyRequest(), nodeSelector: {} } } : { ...(v.node ? { node: v.node } : {}), spec: copyRequest() };
        // Answered at once: the panel takes the snapshot of a server copied
        // as it is now, and then puts the files in, which its page shows.
        // Without its world, for one to be made or put in.
        const fresh = world !== "kept" ? { world: "new" } : source.world ? { world: "kept" } : {};
        const server = await api.post<Server>(`/orgs/${org}/servers${keepsOriginal && worldTooNew ? "?newerWorld=true" : ""}`, { name, ...from, ...fresh, ...pictured, ...placed, notes: description.trim(), group });
        await Promise.all([qc.invalidateQueries({ queryKey: keys.servers(org) }), qc.invalidateQueries({ queryKey: keys.snapshots(org) })]);
        // How the copying goes shows on the server's page until its files
        // are in. Files to upload join them after.
        if (!toUpload) return navigate(`/o/${org}/s/${server.name}`);
        return handOff(server.name, async (w) => {
          await copied(w, server.name);
          await importArchive(w, server.name, title, worldImport);
          await importTheirs(w, server.name, title);
          await importLibrary(w, server.name, title);
          await uploadAll(w, server.name);
          if (startNow) await startIt(w, server.name);
        });
      }
      const server = await api.post<Server>(`/orgs/${org}/servers`, { name, ...(v.node ? { node: v.node } : {}), spec: newRequest(), notes: description.trim(), group });
      await qc.invalidateQueries({ queryKey: keys.servers(org) });
      const picture = v.picture.kind === "file" ? v.picture.file : null;
      if (!toUpload && !picture) return navigate(`/o/${org}/s/${server.name}`);
      return handOff(server.name, async (w) => {
        // Its files go in first: made stopped, it is started once they are.
        if (toUpload) {
          await importArchive(w, server.name, title, archiveImport);
          await importArchive(w, server.name, title, worldImport);
          await importTheirs(w, server.name, title);
          await importLibrary(w, server.name, title);
          try {
            await uploadAll(w, server.name);
          } catch (err) {
            if (picture) await api.putRaw(`${serverPath(org, server.name)}/icon?wait=true`, picture).catch(() => undefined);
            throw err;
          }
        }
        if (picture) {
          // Its picture goes onto its volume, which may not be there yet:
          // the panel waits for it, puts the picture in place and starts
          // the server.
          try {
            await w.send(`Picture`, `${serverPath(org, server.name)}/icon?wait=true&start=true`, picture);
            qc.setQueryData(["picture-version"], Date.now());
          } catch (err) {
            const why = cancelled(err) ? "the upload was stopped." : err instanceof ApiError ? err.message : "something went wrong.";
            throw new SetupFailed(`Not started: could not set the picture: ${why} Set it in Settings, then start the server.`, `/o/${org}/s/${server.name}/settings`);
          }
          return;
        }
        await startIt(w, server.name);
      });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not create the server.");
      setBusy(false);
    }
  };

  const tile = (active: boolean) =>
    cx("flex flex-col gap-0.5 rounded-md border px-3 py-2.5 text-left transition-colors", active ? "border-accent bg-accent-wash" : "border-line-strong bg-raised hover:bg-hover");
  const segment = (active: boolean) => cx("h-7 rounded-sm px-3 text-xs font-medium", active ? "bg-hover text-fg" : "text-muted hover:text-fg");
  // The starting point says what the original runs, whatever is picked below.
  const startName = source ? spec?.displayName || source.name : (preset?.name ?? "");
  const starts = [
    ["new", "New"],
    ["template", "Template"],
    ["server", "Server"],
    ["snapshot", "Snapshot"],
    ["import", "Import"],
  ] as const;
  const softwareName = start.modpack ? `${start.modpack.title || start.modpack.project} modpack` : softwareWords(start.loader ?? "vanilla", start.version);
  const versionField = (
    <Field
      label="Game version"
      hint={
        // Said here for the world it keeps or brings in its files; one
        // picked or uploaded says so where it is picked.
        worldTooNew && !mine && !fromLibrary && !keepsTheirs
          ? newerWorldWarning(givenVersion, effective(v.version))
          : onPreview(versions.data, v.version)
          ? previewWarning
          : (source || found) && versionChanged
            ? "A world opened in a newer version cannot open in an older one."
            : (found?.version || mine?.found.version) && effective(v.version) === (found?.version || mine?.found.version)
              ? "The version the world was last opened in."
              : undefined
      }
    >
      {(id) => (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
          <Select
            id={id}
            value={v.version}
            onChange={(e) => {
              const version = e.target.value;
              // The build goes with the version it is for, and comes back with it.
              const from = found ?? start;
              setValues((was) => ({ ...was, version, loaderVersion: version === from.version && was.loader === from.loader ? from.loaderVersion : "" }));
            }}
            className="w-64"
          >
            {/* Keeps the version it has selectable when the list could not be loaded, or does not have it. */}
            <VersionOptions
              versions={versions.data}
              previews={previews || onPreview(versions.data, v.version)}
              keep={found?.version ? { value: found.version, label: found.version } : source && start.version !== "LATEST" ? { value: start.version, label: start.version } : undefined}
            />
          </Select>
          <PreviewsToggle versions={versions.data} previews={previews} onChange={setPreviews} selected={v.version} />
        </div>
      )}
    </Field>
  );
  const buildField = <LoaderBuildField loader={v.loader} value={v.loaderVersion} onChange={(value) => set("loaderVersion", value)} className="w-64" />;
  const option = (list: readonly (readonly [string, string])[], hide?: string) =>
    list
      .filter(([value]) => value !== hide)
      .map(([value, label]) => (
        <option key={value} value={value}>
          {label}
        </option>
      ));
  const worldChanged = source ? (["maxPlayers", "pvp", "otherProperties"] as const).filter((k) => v[k] !== start[k]).length : 0;
  const networkChanged =
    (v.exposeType !== start.exposeType ? 1 : 0) + (portsChanged ? 1 : 0) + ((v.sleep && routed) !== start.sleep || (v.sleep && routed && v.idleMinutes !== start.idleMinutes) ? 1 : 0);

  return (
    <>
    <form onSubmit={submit}>
      <Link to={forTemplate ? `/o/${org}/templates` : `/o/${org}`} className="mb-3 inline-flex items-center gap-1 text-xs text-muted hover:text-fg">
        <ChevronLeft className="size-3.5" />
        {forTemplate ? "Templates" : "Servers"}
      </Link>
      <PageHeader
        title={
          forTemplate
            ? editing
              ? `Edit ${editing.name}`
              : "New template"
            : preset
              ? `New server from ${preset.name}`
              : !source
            ? "New server"
            : duplicating
              ? `Duplicate ${source.name}`
              : templated
                ? `New server from ${spec?.displayName || source.name}`
                : copying
                  ? `New server from a snapshot of ${source.name}`
                  : `Bring back ${source.name}`
        }
      />
      {lead}

      {(!forTemplate || source || preset) && (
        <Section title="Starting point">
          {source || preset ? (
            <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
              <Picture name={startName} url={brought} size={36} />
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 truncate text-[13px] font-medium">
                  {startName}
                  {templated || preset ? <Chip>template</Chip> : source && !source.live && <Chip>deleted</Chip>}
                </p>
                <p className="truncate text-xs text-muted">
                  {[source?.taken && `${templated ? "Saved" : "Snapshot from"} ${ago(source.taken)} · ${new Date(source.taken).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}`, softwareName]
                    .filter(Boolean)
                    .join(" · ")}
                </p>
              </div>
              {!editing && (
                <Button size="sm" onClick={() => navigate(`/o/${org}/${forTemplate ? "templates/" : ""}new?${qs({ start: source?.origin.kind ?? "template" })}`)}>
                  Change
                </Button>
              )}
            </div>
          ) : (
            <>
              <div role="group" aria-label="Start from" className="flex w-fit flex-wrap gap-1 rounded-md border border-line bg-bg p-0.5">
                {starts.map(([id, label]) => {
                  const on = picking ? id === picking : id === (importing ? "import" : "new");
                  return (
                    <button
                      key={id}
                      type="button"
                      aria-pressed={on}
                      className={segment(on)}
                      onClick={() => {
                        if (id === "template" || id === "server" || id === "snapshot") return setPicking(id);
                        setPicking(null);
                        if (id === "import") {
                          if (!importing) changeSoftware({ kind: "import" });
                        } else if (importing) {
                          reads.current++;
                          setReading(false);
                          changeSoftware({ kind: "game" });
                        }
                      }}
                    >
                      {label}
                    </button>
                  );
                })}
              </div>
              {picking ? <StartPicker org={org} kind={picking} /> : importing && (
              <>
                <input
                  ref={archiveInput}
                  type="file"
                  accept=".zip,.tar,.tgz,.gz"
                  className="hidden"
                  aria-label="Server archive"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = "";
                    if (file) void pickArchive(file);
                  }}
                />
                {v.archive ? (
                  <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                    <ArchiveIcon className="size-5 shrink-0 text-muted" />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-[13px] font-medium">{v.archive.file.name}</p>
                      <p className="truncate text-xs text-muted" data-testid="archive-summary">
                        {[
                          `${bytes(v.archive.found.size)} unpacked`,
                          v.archive.found.world ? `world "${v.archive.found.world}"` : "no world",
                          v.archive.found.plugins > 0 && count(v.archive.found.plugins, "plugin"),
                          v.archive.found.mods > 0 && count(v.archive.found.mods, "mod"),
                          v.archive.found.ops.length > 0 && count(v.archive.found.ops.length, "operator"),
                          v.archive.found.whitelist.length > 0 && `${v.archive.found.whitelist.length} whitelisted`,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </p>
                    </div>
                    <Button size="sm" disabled={reading} onClick={() => archiveInput.current?.click()}>
                      Change
                    </Button>
                    <Button size="sm" variant="ghost" disabled={reading} icon={<X className="size-4" />} aria-label="Remove the archive" onClick={() => setValues((was) => ({ ...was, archive: null, mods: [], uploads: [], unused: [], packs: [], packRequired: false, packPrompt: "" }))} />
                  </div>
                ) : (
                  <div className="flex flex-col items-start gap-2 rounded-md border border-dashed border-line-strong px-4 py-4">
                    <Button icon={<ArchiveIcon className="size-4" />} loading={reading} onClick={() => archiveInput.current?.click()}>
                      Choose an archive
                    </Button>
                    <p className="text-xs leading-relaxed text-muted">A .zip or .tar.gz of the server's folder.</p>
                  </div>
                )}
                {found && !found.version && <p className="text-xs text-muted">Could not tell the game version. Pick the one the server ran.</p>}
              </>
            )}
            </>
          )}
          {source && v.kind === "game" && (
            <>
              {versionField}
              {buildField}
            </>
          )}
        </Section>
      )}

      {!source && !picking && (!importing || found) && (
        <Section title="Software">
          {!importing && (
            <div className="flex w-fit gap-1 rounded-md border border-line bg-bg p-0.5">
              <button type="button" className={segment(v.kind === "game")} onClick={() => v.kind !== "game" && changeSoftware({ kind: "game" })}>
                Game version
              </button>
              <button type="button" className={segment(v.kind === "modpack")} onClick={() => v.kind !== "modpack" && changeSoftware({ kind: "modpack" })}>
                Modpack
              </button>
            </div>
          )}
          {v.kind === "game" || found ? (
            <>
              <div ref={softwareRef} className="flex flex-col gap-2">
                <div role="group" aria-label="Server type" className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                  {loaders.map((l) => (
                    <button
                      key={l.id}
                      type="button"
                      aria-pressed={v.loader === l.id}
                      className={tile(v.loader === l.id)}
                      onClick={() => {
                        setNeedsLoader(false);
                        if (v.loader !== l.id) changeSoftware({ loader: l.id });
                      }}
                    >
                      <span className="flex items-center gap-2 text-[13px] font-medium">
                        <SoftwareLogo loader={l.id} />
                        {l.name}
                      </span>
                      <span className="text-xs leading-snug text-muted">{l.blurb}</span>
                    </button>
                  ))}
                </div>
                {needsLoader && !v.loader && (
                  <p role="alert" className="text-xs text-danger">
                    Choose a server type.
                  </p>
                )}
              </div>
              {versionField}
              {buildField}
            </>
          ) : importing ? null : v.modpack ? (
            <>
              <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                <PackIcon modpack={v.modpack} icon={v.mrpack?.found.icon ?? null} />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">{v.modpack.title}</p>
                  {v.modpack.source === "upload" ? (
                    <p className="truncate text-xs text-muted">
                      {[v.modpack.versionName, softwareWords(v.modpack.loader, v.modpack.gameVersion), v.mrpack ? `${v.mrpack.file.name}, ${bytes(v.mrpack.file.size)}` : v.modpack.project].filter(Boolean).join(" · ")}
                    </p>
                  ) : (
                    <p className="truncate font-mono text-xs text-muted">
                      {v.modpack.source}:{v.modpack.project}
                    </p>
                  )}
                </div>
                <Button size="sm" variant="ghost" icon={<X className="size-4" />} aria-label="Choose a different modpack" onClick={dropPack} />
              </div>
              {v.mrpack && <PackFiles files={v.mrpack.found.files} />}
            </>
          ) : (
            <>
              {!forTemplate && <PackDrop reading={reading} onFile={(file) => void pickPack(file)} />}
              <div role="group" aria-label="Search on" className="flex w-fit gap-1 rounded-md border border-line bg-bg p-0.5">
                {sources.map((s) => (
                  <button key={s} type="button" aria-pressed={packSource === s} className={segment(packSource === s)} onClick={() => setPackSource(s)}>
                    {sourceNames[s]}
                  </button>
                ))}
              </div>
              {!packSearchable ? (
                packSearchable === false && <CurseForgeOff />
              ) : (
                <div className="h-[30rem] overflow-hidden rounded-md border border-line bg-surface p-3">
                  <ModrinthSearch
                    key={packSource}
                    source={packSource}
                    type="modpack"
                    placeholder={`Search modpacks on ${sourceNames[packSource]}`}
                    onPick={(hit) => {
                      setValues((was) => ({
                        ...was,
                        modpack: { source: packSource, project: hit.slug, title: hit.title, iconUrl: hit.icon_url ?? undefined },
                        mrpack: null,
                        displayName: was.displayName || hit.title,
                      }));
                      void packPictureFrom(hit.icon_url);
                    }}
                  />
                </div>
              )}
            </>
          )}
        </Section>
      )}

      {/* Picking what to start from goes on to a form filled in from it: the rest is not filled in here. */}
      <div className={picking ? "hidden" : "contents"}>
      <Section title={forTemplate ? "Name" : "Name and picture"}>
        {!forTemplate && (
          <PictureChange
            name={v.displayName || source?.name || ""}
            current={brought}
            value={v.picture}
            onChange={(change) => {
              // Chosen here, it is kept whatever world is picked.
              pictureChosen.current = true;
              set("picture", change);
            }}
          />
        )}
        <Field label={forTemplate ? "Name" : "Display name"} hint={forTemplate ? "Servers made from this template are called this." : undefined} missing="Give it a name.">
          {(id) => <Input id={id} required maxLength={forTemplate ? 60 : undefined} value={v.displayName} onChange={(e) => set("displayName", e.target.value)} />}
        </Field>
        {!forTemplate && (
          <Field label="Short name" hint={nameHint} missing="Give it a short name.">
            {(id) => <Input id={id} required value={name} onChange={(e) => set("customName", e.target.value)} pattern="[a-z]([a-z0-9\-]{0,38}[a-z0-9])?" title="Use lowercase letters, digits and -, starting with a letter." className="font-mono" spellCheck={false} />}
          </Field>
        )}
        <Field label="Message of the day" hint="Shown under the name in the server list.">
          {(id) => <Input id={id} value={v.motd} onChange={(e) => set("motd", e.target.value)} placeholder="A Minecraft Server" />}
        </Field>
        <NotesField value={description} onChange={setDescription} />
        <GroupField org={org} value={group} onChange={setGroup} canManage />
      </Section>

      <Section
        title="Content"
        description={found ? "Comes from the archive. Optional." : !source ? "Optional." : v.modpack ? "On top of its modpack. Copied from the original." : "Copied from the original."}
      >
        {!software ? (
          <p className="text-[13px] text-muted">{v.kind === "modpack" ? "Pick a modpack first." : "Choose a server type first."}</p>
        ) : (
          <>
            {/* As on a server's Content page: a section for each kind it takes, and for any it has that it does not. */}
            {contentKinds.map((kind) => {
              // Where each is in the whole lists, which are what is sent.
              const mods = v.mods.flatMap((m, i) => ((m.kind ?? "mod") === kind ? [i] : []));
              const ups = v.uploads.flatMap((u, i) => (u.kind === kind ? [i] : []));
              const refs = [...mods.map((i) => v.mods[i]), ...ups.map((i): ContentRef => ({ source: "upload", kind, project: v.uploads[i].file.name, title: v.uploads[i].file.name }))];
              return (
                <section key={kind} aria-label={kindNames[kind]} className="flex flex-col gap-2.5">
                  <SectionHead sub title={kindNames[kind]} count={refs.length} onAdd={takes.includes(kind) && !(v.kind === "modpack" && !v.modpack) ? () => setAddingMods(kind) : undefined} />
                  {refs.length === 0 ? (
                    <p className="text-[13px] text-muted">{v.modpack && kind === "mod" ? "None on top of the modpack." : `No ${kindNames[kind].toLowerCase()}.`}</p>
                  ) : (
                    <ContentList
                      mods={refs}
                      all={v.mods}
                      showKind={false}
                      note={(_, j) => {
                        const upload = j >= mods.length ? v.uploads[ups[j - mods.length]] : null;
                        const off = v.unused.includes(upload ? upload.file.name : v.mods[mods[j]].project) && "not on in the world before";
                        const open = !upload && modPortsNote(v.mods[mods[j]], portsOf(v.ports));
                        return [upload && `${bytes(upload.file.size)} · uploaded when created`, off, open].filter(Boolean).join(" · ") || undefined;
                      }}
                      onRemove={(j) => (j < mods.length ? set("mods", v.mods.filter((_, i) => i !== mods[j])) : set("uploads", v.uploads.filter((_, i) => i !== ups[j - mods.length])))}
                      extra={(m, j) =>
                        isCatalog(m.source) && searchable(m.source) &&
                        j < mods.length && (
                          <Button size="sm" onClick={() => setVersioning(mods[j])} className="max-w-40">
                            <span className="truncate">{m.versionName || "Newest"}</span>
                          </Button>
                        )
                      }
                    />
                  )}
                </section>
              );
            })}
            <section aria-label="Resource packs" className="flex flex-col gap-2.5">
              <SectionHead
                sub
                title="Resource packs"
                count={v.packs.length > 1 ? v.packs.length : undefined}
                addLabel="Add resource pack"
                onAdd={() => setAddingMods("resourcepack")}
                addDisabled={forTemplate && v.packs.length > 0}
              />
              {v.packs.length === 0 ? (
                <p className="text-[13px] text-muted">None. A pack added here is offered to each player as they join.</p>
              ) : (
                <>
                  <PackStack
                    stack={v.packs.map(shownPack)}
                    canEdit={!packsKept}
                    busy={false}
                    note={(p) => {
                      const from = v.packs.find((x) => x.id === p.sha1)?.from;
                      return from === "file" ? "uploaded when created" : from === "world" ? "the world's" : undefined;
                    }}
                    onOrder={async (order) => {
                      setValues((was) => ({ ...was, packs: order.flatMap((id) => was.packs.filter((p) => p.id === id)) }));
                      return order;
                    }}
                  />
                  {packsKept && (
                    <div>
                      <Button size="sm" variant="ghost" icon={<X className="size-4" />} onClick={() => set("packs", [])}>
                        Remove {v.packs.length === 1 ? "it" : "them"}
                      </Button>
                    </div>
                  )}
                  {onlyPack && <PackFit pack={onlyPack} version={v.kind === "modpack" ? v.modpack?.gameVersion : effective(v.version)} />}
                  <div className="flex flex-col gap-3 px-1">
                    <Toggle checked={v.packRequired} onChange={(on) => set("packRequired", on)} label="Required" hint="Players who decline the pack are disconnected." />
                    <Field label="Prompt" hint="Shown when the game asks to download the pack.">
                      {(id) => <Input id={id} value={v.packPrompt} onChange={(e) => set("packPrompt", e.target.value)} placeholder="A pack made for this world" />}
                    </Field>
                  </div>
                </>
              )}
            </section>
          </>
        )}
        {source && (modsChanged || packsChanged || packSettingsChanged || v.uploads.length > 0) && (
          <Button
            size="sm"
            icon={<Undo2 className="size-3.5" />}
            className="w-fit"
            onClick={() => setValues((was) => ({ ...was, mods: start.mods, uploads: [], packs: start.packs, packRequired: start.packRequired, packPrompt: start.packPrompt }))}
          >
            Undo changes
          </Button>
        )}
        {addingMods && software && (
          <AddContentDialog
            software={software}
            mods={v.mods}
            description="Downloaded when the server first starts."
            onAdd={(ref) => setValues((was) => ({ ...was, mods: [...was.mods, ref] }))}
            // Kept here until the server is made, then uploaded before it first starts.
            // A template of settings alone has nowhere to keep files.
            onUpload={
              forTemplate
                ? undefined
                : async (file, kind) => {
                    setValues((was) => ({ ...was, uploads: [...was.uploads.filter((u) => u.file.name !== file.name), { file, kind }] }));
                    toast.info(`${file.name} will be uploaded when the server is created`);
                  }
            }
            uploadNote="Uploaded after the server is created."
            start={addingMods}
            only
            pack={{
              // Each goes on top of those there are, as on the Content page.
              current: { url: "", project: null, stack: v.packs.map(shownPack) },
              onTop: v.packs.length > 0,
              onPick: async (pack) => {
                if (pack.sha1 && v.packs.some((p) => (p.from === "url" || p.from === "world" ? p.pack.sha1 : p.from === "original" ? (p.stacked?.sha1 ?? p.pack?.sha1) : "") === pack.sha1)) {
                  throw new Error("That pack is in the list already.");
                }
                setValues((was) => ({ ...was, packs: [urlPack(pack), ...was.packs] }));
              },
              keep: forTemplate ? undefined : (file) => setValues((was) => ({ ...was, packs: [filePack(file), ...was.packs] })),
            }}
            onClose={() => setAddingMods(null)}
          />
        )}
        {versioned && software && versioning !== null && (
          <VersionDialog
            source={isCatalog(versioned.source) ? versioned.source : undefined}
            title={versioned.title || versioned.project}
            project={versioned.project}
            current={versioned.version}
            filters={filtersFor(software, versioned.kind ?? "mod", versions.data?.latest)}
            onClose={() => setVersioning(null)}
            onPick={(ver) => {
              setValues((was) => ({ ...was, mods: was.mods.map((m, i) => (i === versioning ? { ...m, version: ver?.id ?? "", versionName: ver?.version_number ?? "" } : m)) }));
              setVersioning(null);
            }}
          />
        )}
      </Section>

      <Section
        title="World"
        description={
          source
            ? "Server default keeps the original's setting."
            : v.kind === "modpack"
              ? "With New world, a modpack that has a world of its own starts with that world."
              : undefined
        }
      >
        <div role="group" aria-label="World" className="flex w-fit flex-wrap gap-1 rounded-md border border-line bg-bg p-0.5">
          {hasKept && (
            <button type="button" aria-pressed={world === "kept"} className={segment(world === "kept")} onClick={() => chooseWorld("kept")}>
              Keep world
            </button>
          )}
          <button type="button" aria-pressed={world === "new"} className={segment(world === "new")} onClick={() => chooseWorld("new")}>
            New world
          </button>
          {meta?.snapshots && (
            <button type="button" aria-pressed={world === "library"} className={segment(world === "library")} onClick={() => chooseWorld("library")}>
              Library world
            </button>
          )}
          <button type="button" aria-pressed={world === "mine"} className={segment(world === "mine")} onClick={() => chooseWorld("mine")}>
            Upload world
          </button>
        </div>
        {world === "library" &&
          (libraryPick ? (
            <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
              <Picture name={libraryPick.name} url={worldIcon(org, libraryPick.id)} size={32} />
              <div className="min-w-0 flex-1">
                <p className="truncate text-[13px] font-medium">{libraryPick.name}</p>
                <p className="truncate text-xs text-muted" data-testid="world-summary">
                  {worldSummary(libraryPick)}
                </p>
              </div>
              <Button
                size="sm"
                onClick={() => {
                  setLibraryPick(null);
                  pictureFromWorld(null);
                }}
              >
                Change
              </Button>
            </div>
          ) : (
            <WorldPicker org={org} onPick={pickLibrary} />
          ))}
        {world === "library" && worldTooNew && <Notice tone="warn">{newerWorldWarning(givenVersion, running ?? "")}</Notice>}
        {usingMine && (
          <>
            <input
              ref={worldInput}
              type="file"
              accept=".zip,.tar,.tgz,.gz"
              className="hidden"
              aria-label="World archive"
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = "";
                if (file) void pickWorld(file);
              }}
            />
            {v.myWorld ? (
              <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                <ArchiveIcon className="size-5 shrink-0 text-muted" />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">
                    <McText text={v.myWorld.found.level ?? v.myWorld.found.name} title />
                  </p>
                  <p className="truncate text-xs text-muted" data-testid="world-summary">
                    {[v.myWorld.found.version && `Last opened in ${v.myWorld.found.version}`, bytes(v.myWorld.found.size), v.myWorld.file.name].filter(Boolean).join(" · ")}
                  </p>
                </div>
                <Button size="sm" disabled={readingWorld} onClick={() => worldInput.current?.click()}>
                  Change
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={readingWorld}
                  icon={<X className="size-4" />}
                  aria-label="Remove the world"
                  onClick={() => {
                    set("myWorld", null);
                    pictureFromWorld(null);
                  }}
                />
              </div>
            ) : keepTheirs && theirs ? (
              <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                {theirs.library ? (
                  <Picture name={theirs.library.name || theirs.name || "World"} url={worldIcon(org, theirs.library.id)} size={32} />
                ) : (
                  <ArchiveIcon className="size-5 shrink-0 text-muted" />
                )}
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">{theirs.library?.name || theirs.name || theirs.file || "The template's world"}</p>
                  <p className="truncate text-xs text-muted" data-testid="world-summary">
                    {[theirs.version && `Last opened in ${theirs.version}`, bytes(theirs.size), theirs.library ? "from the world library" : null, "kept with the template"].filter(Boolean).join(" · ")}
                  </p>
                </div>
                <Button size="sm" disabled={readingWorld} onClick={() => worldInput.current?.click()}>
                  Change
                </Button>
                <Button size="sm" variant="ghost" disabled={readingWorld} icon={<X className="size-4" />} aria-label="Remove the world" onClick={() => setKeepTheirs(false)} />
              </div>
            ) : (
              <div className="flex flex-col items-start gap-2 rounded-md border border-dashed border-line-strong px-4 py-4">
                <Button icon={<ArchiveIcon className="size-4" />} loading={readingWorld} onClick={() => worldInput.current?.click()}>
                  Choose a world
                </Button>
                <p className="text-xs leading-relaxed text-muted">A .zip or .tar.gz with the world's folder, the one with level.dat. A single-player save works.</p>
              </div>
            )}
            {worldTooNew && <Notice tone="warn">{newerWorldWarning(givenVersion, running ?? "")}</Notice>}
          </>
        )}
        {keepsWorld && worldTooNew && v.kind === "modpack" && <Notice tone="warn">{newerWorldWarning(givenVersion, running ?? "")}</Notice>}
        {swapsWorld && <Notice tone="info">Plugin data from {swappedFrom}, such as claims and warps, may point at places this world does not have.</Notice>}
        <div className="grid grid-cols-2 gap-4">
          <Field label="Game mode">
            {(id) => (
              <Select id={id} value={v.gamemode} onChange={(e) => set("gamemode", e.target.value)}>
                <option value="">{unset ?? "Survival"}</option>
                {option(gameModes, unset ? undefined : "survival")}
              </Select>
            )}
          </Field>
          <Field label="Difficulty">
            {(id) => (
              <Select id={id} value={v.hardcore ? "hard" : v.difficulty} disabled={v.hardcore} onChange={(e) => set("difficulty", e.target.value)}>
                <option value="">{unset ?? "Easy"}</option>
                {option(difficulties, unset ? undefined : "easy")}
              </Select>
            )}
          </Field>
        </div>
        <More label={source ? "Player limit, PvP and more" : "World options and more"} changed={worldChanged} open={moreWorld} onToggle={() => setMoreWorld(!moreWorld)} />
        {moreWorld && (
          <>
            <fieldset disabled={worldMade} className="flex flex-col gap-4 rounded-md border border-line p-4 disabled:opacity-60">
              <p className="text-xs text-muted">{worldMade ? "Set when the world was created." : "Cannot be changed after the world is created."}</p>
              <div className="grid grid-cols-2 gap-4">
                <Field label="World type">
                  {(id) => (
                    <Select id={id} value={v.levelType} onChange={(e) => set("levelType", e.target.value)}>
                      <option value="">{unset ?? "Default"}</option>
                      {option(levelTypes)}
                    </Select>
                  )}
                </Field>
                <Field label="Seed">{(id) => <Input id={id} value={v.seed} onChange={(e) => set("seed", e.target.value)} placeholder="Random" className="font-mono" spellCheck={false} />}</Field>
              </div>
              <Toggle checked={v.structures} disabled={worldMade} onChange={(on) => set("structures", on)} label="Generate structures" />
              <Toggle checked={v.hardcore} disabled={worldMade} onChange={(on) => set("hardcore", on)} label="Hardcore" hint="Hard difficulty. Players who die become spectators." />
            </fieldset>
            <div className="grid grid-cols-2 gap-4">
              <Field label="Player limit">{(id) => <Input id={id} type="number" min={1} value={v.maxPlayers} onChange={(e) => set("maxPlayers", e.target.value)} placeholder="20" />}</Field>
              <Field label="PvP">
                {(id) => (
                  <Select id={id} value={v.pvp} onChange={(e) => set("pvp", e.target.value)}>
                    <option value="">{unset ?? "On"}</option>
                    {unset && <option value="true">On</option>}
                    <option value="false">Off</option>
                  </Select>
                )}
              </Field>
            </div>
            <Field label="Other properties" docs={propertiesDocs} hint="One key=value per line.">
              {(id) => (
                <Textarea id={id} rows={3} value={v.otherProperties} onChange={(e) => set("otherProperties", e.target.value)} placeholder={"view-distance=12\nspawn-protection=0"} className="font-mono" spellCheck={false} />
              )}
            </Field>
          </>
        )}
      </Section>

      <Section title="Players">
        <div className="grid grid-cols-2 gap-4">
          <Field label="Who can join" hint={joinHint(v.join)}>
            {(id) => (
              <Select id={id} value={v.join} onChange={(e) => set("join", e.target.value as Join)}>
                {joinOptions}
              </Select>
            )}
          </Field>
          <Field label="Operators by role" hint="Members need a linked Minecraft account.">
            {(id) => (
              <Select id={id} value={v.autoOp} onChange={(e) => set("autoOp", e.target.value)}>
                {autoOpOptions}
              </Select>
            )}
          </Field>
        </div>
        {v.join !== "anyone" && <KickOffWhitelist checked={v.enforceWhitelist} onChange={(on) => set("enforceWhitelist", on)} />}
        <SavedListsField
          org={org}
          title="Whitelist from saved lists"
          hint={v.join === "anyone" ? "Only used with a whitelist." : "Their players can join. A change to a list reaches this server too."}
          label="whitelist"
          value={v.whitelistLists}
          onChange={(ids) => set("whitelistLists", ids)}
        />
        <div className="grid grid-cols-2 gap-4">
          <Field label="Whitelisted players" hint={v.join === "anyone" ? "Only used with a whitelist." : undefined}>
            {(id) => <PlayerNamesBox org={org} id={id} kind="settings" value={v.whitelist} onChange={(text) => set("whitelist", text)} placeholder={playersExample} />}
          </Field>
          <Field label="Operators">
            {(id) => <PlayerNamesBox org={org} id={id} kind="settings" value={v.ops} onChange={(text) => set("ops", text)} placeholder={playersExample} />}
          </Field>
        </div>
        <SavedListsField org={org} title="Operators from saved lists" label="operators" value={v.opLists} onChange={(ids) => set("opLists", ids)} />
        {open && <Notice>{openWarning}</Notice>}
        {v.join !== "anyone" && v.join !== "list" && me && !me.minecraft && (
          <p className="text-xs leading-relaxed text-muted">
            To join it yourself,{" "}
            <Link to="/account" className="text-accent hover:underline">
              link your Minecraft account
            </Link>
            .
          </p>
        )}
      </Section>

      <Section
        title="Resources"
        description={
          found
            ? `The archive's files use ${(found.size / GiB).toFixed(1)} GB.`
            : source
              ? source.size > 0
                ? `The original's files use ${(source.size / GiB).toFixed(1)} GB.`
                : undefined
              : v.kind === "modpack"
                ? "Large modpacks need 6 GB or more."
                : "4 GB suits a small server."
        }
      >
        <div className="grid grid-cols-2 gap-4">
          <Field label="Memory (GB)">{(id) => <Input id={id} type="number" required min={0.5} step={0.5} value={v.memory} onChange={(e) => set("memory", e.target.value)} />}</Field>
          <Field label="Storage (GB)">{(id) => <Input id={id} type="number" required min={least} step={1} value={v.storage} onChange={(e) => set("storage", e.target.value)} />}</Field>
        </div>
        {!forTemplate && <NodeChoice memory={v.memory} value={v.node} kept={source?.origin.kind === "server" ? source.live?.spec.nodeSelector : undefined} onChange={(node) => set("node", node)} />}
        <More label="Launch flags" changed={(v.aikar !== start.aikar ? 1 : 0) + (v.extraFlags !== start.extraFlags ? 1 : 0)} open={moreLaunch} onToggle={() => setMoreLaunch(!moreLaunch)} />
        {moreLaunch && <LaunchFlags aikar={v.aikar} extra={v.extraFlags} onAikar={(on) => set("aikar", on)} onExtra={(text) => set("extraFlags", text)} fromSnapshot={source?.origin.kind === "snapshot"} />}
      </Section>

      <Section title="Network">
        {!forTemplate && (
        <Field
          label="Hostname"
          hint={[
            source ? "Optional. Not copied from the original." : "Optional. Point the hostname's DNS at the avSYS router.",
            (domains.data?.domains.length ?? 0) > 0 ? `Your domains: ${domains.data?.domains.join(", ")}.` : "",
          ]
            .filter(Boolean)
            .join(" ")}
        >
          {(id) => <Input id={id} value={v.hostname} disabled={v.exposeType === "None"} onChange={(e) => set("hostname", e.target.value)} placeholder="play.example.com" className="font-mono" spellCheck={false} />}
        </Field>
        )}
        <More label="Connection, ports and sleep" changed={networkChanged} open={moreNetwork} onToggle={() => setMoreNetwork(!moreNetwork)} />
        {moreNetwork && (
          <>
            <Field label="Connection">
              {(id) => (
                <Select id={id} value={v.exposeType} onChange={(e) => set("exposeType", e.target.value as ExposeType)}>
                  {exposeOptions}
                </Select>
              )}
            </Field>
            <Toggle
              checked={v.sleep && routed}
              disabled={!routed}
              onChange={(on) => set("sleep", on)}
              label="Sleep when empty"
              hint={routed ? "Stops when nobody is playing. The first player to join wakes the server, then joins again." : "Needs the shared address."}
            />
            {v.sleep && routed && (
              <Field label="After minutes with no players">
                {(id) => <Input id={id} type="number" min={1} value={v.idleMinutes} onChange={(e) => set("idleMinutes", e.target.value)} className="max-w-32" />}
              </Field>
            )}
            {/* As in the server's settings; where each is reached is known once it is made. */}
            <Field label="Extra ports" hint="For mods like voice chat, Geyser or a web map.">
              {() => <ExtraPorts ports={v.ports} onChange={(ports) => set("ports", ports)} mods={v.mods} status={[]} expose={v.exposeType} sleeps={v.sleep && routed} />}
            </Field>
          </>
        )}
      </Section>

      <Section title="Backups">
        <Field label="Scheduled snapshots" hint={v.schedule === "org" ? (policy.data ? describe(policy.data) : undefined) : v.schedule === "off" ? "Only taken manually." : undefined}>
          {(id) => (
            <Select id={id} value={v.schedule} onChange={(e) => set("schedule", e.target.value as Schedule)}>
              <option value="org">Same as the organization</option>
              <option value="own">Custom schedule</option>
              <option value="off">Off</option>
            </Select>
          )}
        </Field>
        {/* As in the server's settings. */}
        {v.schedule === "own" && policy.data && (
          <div className="flex flex-wrap items-end gap-x-6 gap-y-3">
            <ScheduleFields
              value={scheduleOf(policy.data, v.ownSchedule)}
              onChange={(patch) => setValues((was) => ({ ...was, ownSchedule: { enabled: true, ...(policy.data ? scheduleOf(policy.data, was.ownSchedule) : {}), ...patch } }))}
            />
          </div>
        )}
      </Section>

      {!forTemplate && (
      <Section title={!source ? "Minecraft EULA" : duplicating ? "Duplicate" : "Create"}>
        {!source ? (
          <Checked missing="Check this box to accept the EULA.">
            <label className="flex items-start gap-2.5 text-[13px] leading-relaxed">
              <input type="checkbox" required checked={eula} onChange={(e) => setEula(e.target.checked)} className="mt-1 size-3.5 accent-(--color-accent)" />
              <span>
                I agree to the{" "}
                <a href="https://aka.ms/MinecraftEULA" target="_blank" rel="noreferrer" className="text-accent hover:underline">
                  Minecraft End User License Agreement
                </a>
                .
              </span>
            </label>
          </Checked>
        ) : (
          <>
            <Toggle checked={startNow} onChange={setStartNow} label="Start when ready" />
            {custom && (
              <Toggle
                checked={keepCustom}
                onChange={setKeepCustom}
                label="Keep the original's custom image and environment"
                hint={
                  <>
                    {spec?.image && (
                      <>
                        Image <span className="font-mono">{spec.image}</span>.{" "}
                      </>
                    )}
                    {(spec?.env?.length ?? 0) > 0 && (
                      <>
                        Variables <span className="font-mono">{spec?.env?.map((e) => e.name).join(", ")}</span>.
                      </>
                    )}
                  </>
                }
              />
            )}
          </>
        )}
      </Section>
      )}
      </div>
      {/* Along the bottom wherever the form is scrolled to, as the server's settings have theirs: what is made, and the button that makes it. */}
      {!picking && (
      <BottomBar>
        <div className="mx-auto flex max-w-5xl items-center justify-between gap-4 px-5 py-3 md:px-10">
          {error ? (
            <p className="min-w-0 text-[13px] text-danger" role="alert">
              {error}
            </p>
          ) : (
            <p className="min-w-0 truncate text-[13px] text-muted">{making}</p>
          )}
          <div className="flex shrink-0 gap-2">
            <Link
              to={forTemplate || templated || preset ? `/o/${org}/templates` : source?.live ? `/o/${org}/s/${source.live.name}` : source ? `/o/${org}/backups` : `/o/${org}`}
              className="inline-flex h-8 items-center rounded-md px-3 text-[13px] font-medium text-muted hover:bg-raised hover:text-fg"
            >
              Cancel
            </Link>
            <Button type="submit" variant="primary" loading={busy || fetchingPackPicture}>
              {sent !== null ? `Sending the world, ${Math.round(sent * 100)}%` : forTemplate ? (editing ? "Save" : "Create template") : !source ? "Create server" : duplicating ? "Duplicate" : "Create server"}
            </Button>
          </div>
        </div>
      </BottomBar>
      )}
    </form>
      <Confirm
        open={askOpen}
        onOpenChange={setAskOpen}
        title="Open the server to anyone?"
        description={openWarning}
        action="Create without a whitelist"
        onConfirm={() => void submit(undefined, true, true)}
      />
      <NewerWorldConfirm
        open={askNewer}
        onOpenChange={setAskNewer}
        world={givenVersion}
        version={running ?? ""}
        action={`${duplicating ? "Duplicate" : "Create server"} anyway`}
        onConfirm={() => void submit(undefined, false, true)}
      />
    </>
  );
}
