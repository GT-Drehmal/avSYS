// Types and a small fetch wrapper for the panel's REST API. Spec and status
// mirror the MinecraftServer resource, so the same shapes work with kubectl.

import type { Accent, Theme } from "./look";

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

const base = "/api/v1";

/** Sends a request, throwing the panel's error for one refused. */
async function send(method: string, path: string, init: { headers?: Record<string, string>; body?: BodyInit } = {}): Promise<Response> {
  let res: Response;
  try {
    res = await fetch(base + path, { method, headers: { "X-Avsys": "1", ...init.headers }, body: init.body });
  } catch {
    throw new ApiError(0, "network", "Could not reach the panel. Check your connection.");
  }
  if (!res.ok) {
    const err = res.headers.get("Content-Type")?.includes("application/json") ? await res.json() : null;
    // Someone who has come to need two-factor, as by being made an admin,
    // sets it up before anything else: the page for that says how.
    if (err?.code === "two_factor_required" && location.pathname !== "/two-factor") location.assign("/two-factor");
    throw new ApiError(res.status, err?.code ?? "error", err?.message ?? `Request failed (${res.status}).`);
  }
  return res;
}

async function request<T>(method: string, path: string, body?: unknown, raw?: BodyInit): Promise<T> {
  const res = await send(method, path, body !== undefined ? { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : { body: raw });
  if (res.status === 204) return undefined as T;
  return (res.headers.get("Content-Type")?.includes("application/json") ? res.json() : res.text()) as Promise<T>;
}

/** Something done to a server, and who did it, if they are still known. */
export interface Activity {
  at: string;
  action: string;
  detail?: string;
  user?: { id: string; name: string; avatarUrl?: string };
}

/** A file to edit: its text, and the tag a save sends back. */
export interface EditedFile {
  text: string;
  tag: string | null;
}

export async function readFile(path: string): Promise<EditedFile> {
  const res = await send("GET", path);
  return { text: await res.text(), tag: res.headers.get("ETag") };
}

/**
 * Saves a file, only over the one of this tag, if one is given: the panel
 * refuses, with "changed" or "removed", one changed since. Says the tag of
 * what was saved.
 */
export async function saveFile(path: string, text: string, tag: string | null): Promise<string | null> {
  const res = await send("PUT", path, { headers: tag ? { "If-Match": tag } : {}, body: text });
  return res.headers.get("ETag");
}

/** Makes an empty file, never over one already there: that the panel refuses. */
export async function makeFile(path: string): Promise<void> {
  await send("PUT", path, { headers: { "If-None-Match": "*" }, body: "" });
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body ?? {}),
  patch: <T>(path: string, body: unknown) => request<T>("PATCH", path, body),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, body),
  del: <T = void>(path: string, body?: unknown) => request<T>("DELETE", path, body),
  putRaw: <T = void>(path: string, data: BodyInit) => request<T>("PUT", path, undefined, data),
};

/** How much of an upload has been sent. */
export interface Progress {
  sent: number;
  total: number;
}

/** How long an upload may send nothing before it is given up on. */
const sendIdle = 90_000;

/**
 * PUT a file, as putRaw does, saying as it goes how much has been sent and
 * stopping when the signal aborts. fetch cannot say how far an upload is.
 * One that sends nothing for idle ms is given up on, as "stalled".
 */
export function upload<T = void>(path: string, file: Blob, onProgress: (p: Progress) => void, signal?: AbortSignal, method: "PUT" | "POST" = "PUT", idle = sendIdle): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(method, base + path);
    xhr.setRequestHeader("X-Avsys", "1");
    let stalled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const quiet = () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        stalled = true;
        xhr.abort();
      }, idle);
    };
    const done = () => clearTimeout(timer);
    xhr.upload.onprogress = (e) => {
      quiet();
      onProgress({ sent: e.loaded, total: e.lengthComputable ? e.total : file.size });
    };
    // All of it is sent: the rest is the panel's.
    xhr.upload.onload = () => {
      done();
      onProgress({ sent: file.size, total: file.size });
    };
    xhr.onerror = () => {
      done();
      reject(new ApiError(0, "network", "Could not reach the panel. Check your connection."));
    };
    xhr.onabort = () => {
      done();
      reject(stalled ? new ApiError(0, "stalled", "The upload stopped. Try again.") : new ApiError(0, "aborted", "Upload cancelled."));
    };
    xhr.onload = () => {
      done();
      const isJSON = xhr.getResponseHeader("Content-Type")?.includes("application/json");
      let data: unknown = xhr.responseText;
      if (isJSON) {
        try {
          data = JSON.parse(xhr.responseText);
        } catch {
          data = null;
        }
      }
      if (xhr.status >= 200 && xhr.status < 300) return resolve((xhr.status === 204 ? undefined : data) as T);
      const err = isJSON ? (data as { code?: string; message?: string } | null) : null;
      reject(new ApiError(xhr.status, err?.code ?? "error", err?.message ?? `Request failed (${xhr.status}).`));
    };
    if (signal?.aborted) return reject(new ApiError(0, "aborted", "Upload cancelled."));
    signal?.addEventListener("abort", () => xhr.abort(), { once: true });
    xhr.send(file);
    quiet();
  });
}

/** How large each part of a file sent in parts is. */
const partSize = 32 << 20;

/** Waits ms, or until the signal aborts. */
const pause = (ms: number, signal?: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    if (signal?.aborted) return reject(new ApiError(0, "aborted", "Upload cancelled."));
    const t = setTimeout(resolve, ms);
    signal?.addEventListener("abort", () => (clearTimeout(t), reject(new ApiError(0, "aborted", "Upload cancelled."))), { once: true });
  });

/**
 * Sends an archive to a server in parts, to `${server}/import/upload`. The
 * first, with wait, waits for a server made a moment ago. Resolves to the
 * upload's name, which the import is asked for by.
 */
export const uploadParts = (server: string, file: Blob, onProgress: (p: Progress) => void, signal?: AbortSignal, wait = false) =>
  sendInParts(
    (q) => `${server}/import/upload?${qs(q)}`,
    (q) => `${server}/import/upload?${qs(q)}`,
    file,
    onProgress,
    signal,
    wait,
  );

type PartQuery = Record<string, string | number | undefined>;

/**
 * Sends a file in parts, each written after the one before: one lost on the
 * way is sent again from where the panel says it got to, and a file larger
 * than a request can carry still goes, as large as there is room for. part
 * is where each part goes and received where how much arrived is asked;
 * both are given the upload's name and how large the whole is, and part
 * where it goes. Gives up once the panel has not been reached for a few
 * minutes. Resolves to the upload's name.
 */
export async function sendInParts(part: (q: PartQuery) => string, received: (q: PartQuery) => string, file: Blob, onProgress: (p: Progress) => void, signal?: AbortSignal, wait = false): Promise<string> {
  // Named, so that its parts are never mixed with another's.
  const name = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
  const stopped = () => {
    if (signal?.aborted) throw new ApiError(0, "aborted", "Upload cancelled.");
  };
  let at = 0;
  let failing = 0;
  try {
  // Even an empty file is sent once, for it to be there.
  do {
    const from = at;
    const piece = file.slice(from, Math.min(from + partSize, file.size));
    const waiting = wait && from === 0;
    try {
      const got = await upload<{ received: number }>(
        part({ upload: name, offset: from, length: piece.size, size: file.size, wait: waiting ? "true" : undefined }),
        piece,
        (p) => onProgress({ sent: from + p.sent, total: file.size }),
        signal,
        "PUT",
        // The first, to a server made a moment ago, waits for its files
        // before any of it is taken.
        waiting ? 4 * sendIdle : sendIdle,
      );
      // Taken, and no further: as one lost.
      if (got.received <= from && file.size > 0) throw new ApiError(0, "lost", "The part did not arrive.");
      at = got.received;
      failing = 0;
    } catch (err) {
      // Lost on the way, stopped partway, or the panel or the server's
      // files out of reach for a moment: again, from where it got to.
      // Turned down: not.
      const lost = err instanceof ApiError && (err.status === 0 || err.status === 408 || err.status >= 502 || err.code === "offset") && err.code !== "aborted" && err.status !== 507;
      if (!lost || ++failing > 10) throw err;
      onProgress({ sent: from, total: file.size });
      await pause(Math.min(30_000, 500 * 2 ** failing), signal);
      try {
        // With how large it is: one all there is then moved into place.
        at = (await request<{ received: number }>("GET", received({ upload: name, size: file.size }))).received;
      } catch (asked) {
        // Turned down, as when the file cannot be put where it goes: said
        // as the panel says it. Not reached: asked again on the next try.
        if (asked instanceof ApiError && asked.status >= 400 && asked.status < 500 && asked.status !== 408 && asked.status !== 429) throw asked;
      }
      stopped();
    }
  } while (at < file.size);
  stopped();
  } catch (err) {
    // Given up on: what was sent is not left to take up room.
    void request("DELETE", received({ upload: name })).catch(() => undefined);
    throw err;
  }
  return name;
}

export const qs = (params: Record<string, string | number | undefined>) => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") p.set(k, String(v));
  return p.toString();
};

/** Whether the panel can reach the cluster; since when not, if not. */
export interface Cluster {
  reachable: boolean;
  since?: string;
}

export interface Meta {
  version: string;
  setupRequired: boolean;
  allowSignups: boolean;
  providers: { id: string; name: string }[];
  /** Whether people may sign in with a password; off, only through providers. */
  passwords: boolean;
  ssh: { host: string; port: number };
  /** Whether this panel can take snapshots at all. */
  snapshots: boolean;
  /** How many days a deleted snapshot is kept in Recently deleted; 0 for not at all. */
  binDays?: number;
  /** Whether it has a CurseForge API key, which anything from CurseForge needs. */
  curseforge?: boolean;
  /** The accent of anyone who has not picked their own. */
  accent?: Accent;
}

export interface User {
  id: string;
  username: string;
  displayName: string;
  email: string;
  avatarUrl: string;
  isAdmin: boolean;
  createdAt: string;
}

export type Role = "viewer" | "operator" | "admin" | "owner";
export const roles: Role[] = ["viewer", "operator", "admin", "owner"];
const rank: Record<Role, number> = { viewer: 1, operator: 2, admin: 3, owner: 4 };
export const atLeast = (role: Role | undefined, min: Role) => !!role && rank[role] >= rank[min];

export const roleSummary: Record<Role, string> = {
  viewer: "See servers, status and console output",
  operator: "Start and stop servers, run commands, open shells and files",
  admin: "Create, configure and delete servers; manage members",
  owner: "Everything, including other owners and deleting the organization",
};

export interface Org {
  id: string;
  slug: string;
  name: string;
  role: Role;
  /** Whether it has a picture of its own, at /orgs/{slug}/icon. */
  hasIcon: boolean;
}

/** Where an organization's picture is, if it has one. */
export const orgIcon = (o: Pick<Org, "slug" | "hasIcon">) => (o.hasIcon ? `/api/v1/orgs/${o.slug}/icon` : undefined);
/** Where a server's icon is. Whether it has one is only known by asking. */
export const serverIcon = (s: Pick<Server, "org" | "name">) => `/api/v1/orgs/${s.org}/servers/${s.name}/icon`;
/** The picture among a snapshot's files: what a server made from it will have. */
export const snapshotIcon = (org: string, id: string) => `/api/v1/orgs/${org}/snapshots/${id}/icon`;

/** Who has to use two-factor, by their highest role in any organization. */
export type TwoFactorLevel = "nobody" | "admins" | "operators" | "everyone";

export interface Me {
  user: User;
  orgs: Org[];
  identities: { provider: string; login: string }[];
  hasPassword: boolean;
  /** Their main Minecraft account, if they have linked any. */
  minecraft?: MinecraftAccount;
  /** Every Minecraft account they have linked, the main one first. */
  minecraftAccounts?: MinecraftAccount[];
  /** Whether signing in with their password also takes a code. */
  twoFactor: boolean;
  /** Recovery codes they have left. */
  recoveryCodes: number;
  /** Whether they have to use two-factor here. */
  twoFactorRequired: boolean;
  /** Someone who has to set up two-factor before anything else. */
  mustSetUpTwoFactor: boolean;
  /** Who has to use two-factor here. */
  twoFactorLevel: TwoFactorLevel;
  /** Whether this browser signed in a moment ago: what someone with no password gives in its place. */
  recentSignIn: boolean;
  /** How the panel looks to them: the accent "" where they go by the panel's. */
  look: { theme: Theme; accent: Accent | "" };
}

/** A browser signed in as someone. */
export interface Session {
  id: string;
  userAgent: string;
  address: string;
  method: "password" | "provider" | "";
  createdAt: string;
  lastUsedAt: string;
  /** The one this page is open in. */
  current: boolean;
}

/** A Minecraft account a person has linked. */
export interface MinecraftAccount {
  uuid: string;
  name: string;
  linkedAt: string;
  /** The one shown as their name. */
  main: boolean;
  /** Proven to be theirs, by logging in as it. */
  verified: boolean;
}

export type Phase = "Stopped" | "Stopping" | "Starting" | "Running" | "Sleeping" | "Error";
export type Loader = "vanilla" | "paper" | "purpur" | "folia" | "fabric" | "quilt" | "forge" | "neoforge";
export type ContentKind = "mod" | "plugin" | "datapack";

/** Where content is searched for. */
export type CatalogSource = "modrinth" | "curseforge";

export interface ContentRef {
  source: CatalogSource | "url" | "upload";
  kind?: ContentKind;
  /** A Modrinth slug, a CurseForge project ID, a download URL, or an uploaded file's name. */
  project: string;
  version?: string;
  /** The Java release the pinned file was compiled for, once the panel has read it. */
  java?: number;
  title?: string;
  versionName?: string;
  iconUrl?: string;
  /** What an uploaded datapack says of itself. */
  description?: string;
  /** For a datapack from a URL, the name it is saved under; for an upload found in the server's files, where it is kept. */
  file?: string;
  /** The mod IDs its file gives the server, as the panel read them. */
  provides?: string[];
  /** Added by the panel for what needs it; neededBy is what on the list needs it (by project), whoever added it. */
  dependency?: boolean;
  neededBy?: string[];
}

export interface Modpack {
  /** "upload" is a .mrpack uploaded to the panel. */
  source: CatalogSource | "upload";
  /** The Modrinth project or CurseForge slug, or the name an uploaded file had. */
  project: string;
  /** The pinned version; for an upload, its file's SHA-1, empty until it is uploaded. */
  version?: string;
  /** What the pinned pack version is built for, filled in by the panel. */
  gameVersion?: string;
  loader?: string;
  title?: string;
  versionName?: string;
  iconUrl?: string;
}

export interface ResourcePack {
  url: string;
  sha1?: string;
  enforce?: boolean;
  prompt?: string;
  /** Set for a pack uploaded to the panel, which keeps it and serves it at url. */
  uploaded?: { name?: string; size: number; time: string } | null;
  /** Set for a pack picked from Modrinth: url and sha1 are of the version's file. */
  project?: PackProject | null;
  /** The pack formats it is made for, where known. */
  formats?: PackFormats | null;
  /** Set for a pack the panel joined from several, the top one first. */
  stack?: StackedPack[] | null;
}

/** One of the packs a server's resource pack is joined from. */
export interface StackedPack {
  sha1: string;
  size: number;
  name?: string;
  project?: PackProject | null;
  formats?: PackFormats | null;
  /** How many of its files a pack higher up has too, and the one that hides most of them. */
  hidden?: number;
  hiddenBy?: string;
}

/** A range of resource pack formats, by their major number. */
export interface PackFormats {
  min: number;
  max: number;
}

export interface PackProject {
  source: CatalogSource;
  /** Its Modrinth slug, or CurseForge ID. */
  id: string;
  version?: string;
  versionName?: string;
  title?: string;
  iconUrl?: string;
}

export type ExposeType = "Router" | "LoadBalancer" | "NodePort" | "None";

export interface ServerSpec {
  displayName?: string;
  state: "Running" | "Stopped";
  eula: boolean;
  version: string;
  loader: Loader;
  loaderVersion?: string;
  modpack?: Modpack | null;
  mods?: ContentRef[];
  /** What its Modrinth content needs is on its list, added by the panel. */
  dependenciesListed?: boolean;
  resourcePack?: ResourcePack | null;
  properties?: Record<string, string>;
  ops?: string[];
  whitelist?: string[];
  /** The account of each player ops and whitelist name, by name lowercased: filled in by the panel. */
  playerUUIDs?: Record<string, string>;
  resources: { memory: string; cpu?: string | null };
  /** How its Java is started. A server made before these were offered has neither. */
  jvm?: { aikarFlags?: boolean | null; extraFlags?: string };
  storage: { size: string; storageClassName?: string };
  expose: { type: ExposeType; hostname?: string; loadBalancerIP?: string; nodePort?: number };
  /** What mods and plugins listen on beside the game, opened to players. */
  ports?: ExtraPort[] | null;
  sleep: { enabled?: boolean; idleMinutes: number };
  /** From which role members are operators in game: "" is operator, "off" is nobody. */
  autoOp?: "" | "operator" | "admin" | "owner" | "off";
  /** From which role members are on the whitelist: "viewer" is every member; "" and "off" are nobody. */
  autoWhitelist?: "" | "viewer" | "operator" | "admin" | "owner" | "off";
  /** Labels of the nodes it is kept to, set outside the panel. */
  nodeSelector?: Record<string, string>;
  /** Members put on, or left off, the operators and the whitelist whatever their role, by user ID. */
  opMembers?: { also?: string[]; except?: string[] } | null;
  whitelistMembers?: { also?: string[]; except?: string[] } | null;
  /** Saved lists of the organization, by ID, whose players are on the whitelist, and operators. */
  whitelistLists?: string[] | null;
  opLists?: string[] | null;
  /** Where the server's scheduled snapshots depart from its organization's. Absent, it follows them. */
  backups?: BackupOverride | null;
  /** Where its world came from, as the panel put it in. None for a server made before that was kept. */
  worldOrigin?: WorldOrigin | null;
  image?: string;
  env?: { name: string; value?: string }[];
}

/** A world of the library, or a template, by ID and its name when the world was put in. */
export interface WorldRef {
  id: string;
  name?: string;
}

/** Where a server's world came from. */
export interface WorldOrigin {
  kind: "new" | "library" | "upload" | "archive" | "copy" | "snapshot" | "template";
  library?: WorldRef;
  /** What a new world was made with; none for a random one. */
  seed?: string;
  /** The archive's name, for one uploaded. */
  file?: string;
  /** What it came by way of: the server copied, or whose snapshot it was, that snapshot, or the template. */
  server?: string;
  snapshot?: string;
  template?: WorldRef;
  /** When it was put in. */
  time?: string | null;
  /** The world's folder, once another became the main one; none for the main one. */
  level?: string;
}

/** What a server's world says of itself, read from its files. */
export interface WorldFacts {
  level: string;
  /** False until the game makes it. */
  exists: boolean;
  name?: string;
  seed?: string;
  /** The game version it was last opened in. */
  version?: string;
  lastPlayed?: string;
  /** Bytes, where they could be counted. */
  size?: number;
}

/** One of the worlds in a server's folder. */
export interface ServerWorld extends WorldFacts {
  /** The one the server opens as it starts. */
  main: boolean;
  /** Its Nether and End, kept beside it. */
  with?: string[];
  /** As Multiverse names it, with its colours. */
  alias?: string;
  /** As Multiverse has it: normal, nether or the_end. */
  environment?: string;
  /** Whether Multiverse loads it as the server starts. */
  loads?: boolean;
}

/** A port a mod or plugin listens on in the server. */
export interface ExtraPort {
  name: string;
  port: number;
  protocol?: "TCP" | "UDP";
  /** The mod the panel opened it for, by its Modrinth slug: closed again with the mod. */
  for?: string;
}

/** Where an extra port is reached from outside. */
export interface PortStatus {
  name: string;
  port: number;
  protocol: "TCP" | "UDP";
  publicPort?: number;
  address?: string;
  /** Why it is not open, when it cannot be. */
  message?: string;
}

export interface ServerStatus {
  phase?: Phase;
  message?: string;
  address?: string;
  ports?: PortStatus[];
  version?: string;
  /** Who is on: names, and with sample the same players with their UUIDs, at most a dozen. */
  players?: { online: number; max: number; names?: string[]; sample?: { name: string; id?: string }[] } | null;
  lastActive?: string;
  restarts?: number;
  pendingRestart?: boolean;
  /** Its picture changed while the game was up; pendingRestart is then true too. */
  pendingPicture?: boolean;
  /** Its pod is not as the panel would make it now, as after an upgrade: the next restart makes it again. */
  outdated?: boolean;
  /** Settings that wait for a restart and can be put back as the game started with them, by their names in the spec. */
  discardable?: string[];
  /** The generation of its settings the status is of. */
  observedGeneration?: number;
  /** The cluster node the server runs on. */
  node?: string;
  /** Written by the panel after each snapshot or restore. */
  snapshots?: { lastTime?: string; lastID?: string; error?: string; /** When the daily snapshot last completed, whether or not anything had changed. */ lastRun?: string } | null;
}

export type SnapshotTrigger = "manual" | "scheduled" | "pre-restore" | "pre-replace" | "final" | "copy" | "move" | "template" | "archive";

/** One saved state of a server. */
export interface Snapshot {
  id: string;
  time: string;
  server: string;
  trigger: SnapshotTrigger;
  by?: string;
  version?: string;
  loader?: string;
  /** How large the server's files were. */
  size: number;
  /** What this snapshot added to the repository. */
  added: number;
  files: number;
  /** In the offsite copy, as of its last sync. Absent when there is none, or this one is not in it yet. */
  offsite?: boolean;
  /** What it was named in the panel. */
  name?: string;
  /** The colour it was marked with: one of the panel's accents. */
  color?: SnapshotColor;
}

/** One of an organization's groups, which its servers, worlds and templates are sorted into. */
export interface Group {
  id: string;
  name: string;
  /** One of the panel's accents, or none. */
  color?: SnapshotColor;
}

/** The colours a snapshot can be marked with, which are the panel's accents. */
export type SnapshotColor = "amethyst" | "gold" | "teal" | "blue" | "rose";

/** A snapshot with the settings its server had when it was taken. */
export interface SnapshotDetail extends Snapshot {
  /** Without the image and extra environment for those who could not make a server of it. */
  spec: ServerSpec;
  retention: {
    /** Whether its server's schedule looks after it. Anything else stays until it is deleted by hand. */
    scheduled: boolean;
    /** Which rules of the schedule keep it. Absent for one the schedule removes at its next run. */
    kept?: ("daily" | "weekly" | "monthly" | "yearly")[];
    /** The organization's daily snapshots are off: the rules only apply when they are run by hand or switched back on. */
    paused?: boolean;
    /** A scheduled one the schedule passes over, as it is named. */
    named?: boolean;
  };
  /** The notes of the server it is of, as they are now. */
  notes: string;
  /** The group that server is in, as it is now: "" for none. */
  group: string;
}

/** A snapshot or restore under way on a server, or a new server receiving its files. */
/** A server kept to make others from. Each version is a snapshot of a server. */
/** A world kept with a template, as it was uploaded, for each server made from it. */
export interface OwnWorld {
  /** Its folder in the archive, "" for the top. */
  root: string;
  name?: string;
  version?: string;
  file?: string;
  size: number;
  /** The resource pack uploaded to the library world it was given, kept with it. */
  resourcePack?: ResourcePack | null;
  /** The library world it was given, as it was named then. */
  library?: WorldRef;
}

export interface Template {
  id: string;
  name: string;
  description: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  /** The version servers are made from; null while its first is being saved, and for one of settings alone. */
  current: Snapshot | null;
  /** Newest first. */
  versions: Snapshot[];
  /** Made of settings alone, with no files: a server made from it is a new one with them. */
  settingsOnly: boolean;
  /** "new" for one whose servers start a world of their own rather than take its version's; "own" for one whose servers are given the world it has of its own. */
  world?: "new" | "own";
  /** The world it has of its own. */
  ownWorld?: OwnWorld;
  /** The launch flags it was given itself, for one template asked for, to admins. */
  extraFlags?: string;
  /** What a server made from it is: for one template asked for, and every one of settings alone. */
  spec?: ServerSpec;
  /** The ID of the group it is in: "" for none. */
  group: string;
  /** When it was archived, for one that is. */
  archivedAt?: string;
}

/** A world in an organization's library, kept to start servers from. */
export interface LibraryWorld {
  id: string;
  /** The ID of the group it is in: "" for none. */
  group: string;
  /** When it was archived, for one that is. */
  archivedAt?: string;
  name: string;
  description: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  /** Its folder where it is kept: "world", or for one kept as an archive its folder in it, "" for the top. */
  root: string;
  /** The game version it was last opened in, where known. */
  version?: string;
  /** The archive's name, for one uploaded. */
  file?: string;
  /** How large what is kept of it is, and the world out of it, where known: the same for one kept as its own files. */
  size: number;
  unpacked?: number;
  /** How it is kept, once it is: as its own files, or as the archive it came in, as worlds were before. */
  kept?: "folders" | "archive";
  /** For one kept as an archive: being unpacked now, while it is used as it is, or why it could not be. */
  unpacking?: boolean;
  unpackError?: string;
  /** Where it came from: "upload", "server:<name>" or "snapshot:<server>". */
  source: string;
  /** While its archive is still being made. */
  saving?: boolean;
  /** Whether it can be used. */
  ready: boolean;
  /** Why it could not be saved, for one that was not. */
  error?: string;
  /** The resource pack it is played with: one from an address, or one uploaded, with no address. */
  resourcePack?: ResourcePack | null;
  /** How many datapacks its datapacks folder has, once they have been read; and whether they are being read now. */
  datapacks?: number;
  readingDatapacks?: boolean;
}

/** One of a library world's datapacks, as its pack.mcmeta and pack.png say. */
export interface WorldDatapack {
  /** Its name in the world's datapacks folder: x.zip, or a folder's. */
  name: string;
  title: string;
  about?: string;
  folder?: boolean;
  /** Whether it has a picture, at worldDatapackIcon. */
  picture?: boolean;
}

/** Where a library world's picture is. */
export const worldIcon = (org: string, id: string) => `/api/v1/orgs/${org}/worlds/${id}/icon`;

/** Where the picture of one of a library world's datapacks is. */
export const worldDatapackIcon = (org: string, id: string, name: string) => `/api/v1/orgs/${org}/worlds/${id}/datapacks/icon?${new URLSearchParams({ name })}`;

export interface Operation {
  kind: "snapshot" | "restore" | "create" | "delete-server" | "move" | "import" | "template" | "archive" | "unarchive";
  org: string;
  server: string;
  stage: string;
  percent: number;
  startedAt: string;
}

export interface OperationDone {
  kind: "snapshot" | "restore" | "create" | "delete" | "delete-server" | "move" | "import" | "template" | "archive" | "unarchive";
  org: string;
  server: string;
  error?: string;
  /** One of the daily snapshots, which nobody is waiting to hear about. */
  scheduled?: boolean;
  /** The operation was stopped on purpose; its error is not news. */
  calledOff?: boolean;
  snapshot?: Snapshot;
}

/** What a server sets for itself in place of its organization's schedule. A part left out, or null, follows the organization. */
export interface BackupOverride {
  enabled?: boolean | null;
  minute?: number | null;
  keep?: BackupPolicy["keep"] | null;
}

/** What an organization's New server form starts with. Each left out is the panel's own. */
export interface ServerDefaults {
  loader?: Loader;
  version?: string;
  /** Quantities, as a server's spec has them: "6Gi". */
  memory?: string;
  storage?: string;
  node?: string;
  aikarFlags?: boolean;
  extraFlags?: string;
  /** server.properties entries: motd, gamemode, difficulty, view-distance and any other. */
  properties?: Record<string, string>;
  join?: "anyone" | "list" | Role;
  enforceWhitelist?: boolean;
  autoOp?: string;
  whitelistLists?: string[];
  opLists?: string[];
  expose?: ExposeType;
  sleep?: boolean;
  idleMinutes?: number;
}

/** An organization's daily snapshots and how long they are kept. */
export interface BackupPolicy {
  enabled: boolean;
  /** Minute of the day, UTC, at which they begin. */
  minute: number;
  keep: { daily: number; weekly: number; monthly: number; yearly: number };
  /** When they next begin; absent when they are off. */
  next?: string;
}

/** How an organization's offsite copy of its snapshots stands. */
export interface Offsite {
  /** False when the install copies snapshots nowhere else; the rest is then absent. */
  configured: boolean;
  lastAttempt?: string;
  /** When the last copy that went through began: what was here by then is there. */
  lastSuccess?: string;
  /** Why the last attempt failed. */
  error?: string;
  /** How many snapshots are offsite. */
  snapshots?: number;
  /** Something here has yet to be copied. */
  pending: boolean;
  running: boolean;
}

export interface SnapshotList {
  /** False when the panel has no restic and cannot take snapshots at all. */
  available: boolean;
  snapshots: Snapshot[];
  operations: Operation[];
  usage?: { bytes: number; snapshots: number };
}

/** A deleted snapshot, kept a while before it is removed for good. */
export interface BinnedSnapshot extends Snapshot {
  deletedAt: string;
  deletedBy?: string;
  /** When it is removed for good. */
  until: string;
}

/** An organization's recently deleted snapshots. */
export interface BinList {
  available: boolean;
  /** How many days a deleted snapshot is kept; 0 for not at all. */
  days: number;
  /** Whether the one asking may remove them early: the panel's administrator. */
  canEmpty: boolean;
  snapshots: BinnedSnapshot[];
}

/**
 * A player on a saved list: of Java, by their account, or of Bedrock, by
 * their Xbox account, with their gamertag as the name.
 */
export interface ListPlayer {
  uuid: string;
  name: string;
  kind: "java" | "bedrock";
  xuid?: string;
}

/** A server that uses a saved list, and for which of its lists. */
export interface ListUse {
  name: string;
  displayName?: string;
  whitelist?: boolean;
  ops?: boolean;
}

/** A saved list of players of an organization. */
export interface PlayerList {
  id: string;
  name: string;
  createdBy?: string;
  updatedAt: string;
  players: ListPlayer[];
  servers: ListUse[];
}

/** The names asked for that were not added: those no account has, and those Mojang (or, for gamertags, GeyserMC) didn't answer for. */
export interface NotAdded {
  missing: string[];
  missingBedrock: string[];
  unchecked: string[];
  uncheckedBedrock: string[];
}

/** A list as a change to it answers: with the names asked for that were not added. */
export interface PlayerListChange extends PlayerList, NotAdded {}

/** Where a player's head is drawn from. */
export const playerHead = (uuid: string) => `/api/v1/players/${uuid}/head`;

/** A player the organization knows: a member's account, on a saved list, or seen on one of its servers. A Bedrock player by their gamertag. */
export interface KnownPlayer {
  name: string;
  uuid?: string;
  bedrock?: boolean;
  /** Which of one server's lists they are on, where a server was asked about. */
  lists?: ("whitelist" | "ops" | "banned")[];
}

/** A player on one of a server's lists in game. */
export interface ListedPlayer {
  name: string;
  uuid?: string;
  /** Of Bedrock, through Floodgate: the name has Floodgate's prefix. */
  bedrock?: boolean;
}

/** One of a server's lists as the game has it: who is on it other than by the panel. */
export interface GameList {
  /** Whether it could be read. */
  known: boolean;
  inGame: ListedPlayer[];
}

export interface GameLists {
  whitelist: GameList;
  ops: GameList;
}

export interface Server {
  org: string;
  name: string;
  createdAt: string;
  /** Increases with every change; used to drop updates that arrive out of order. */
  revision: string;
  /** Increases with every change to its settings; the status is of them once its observedGeneration is as high. */
  generation?: number;
  /** Java the game version ships with, and what the server runs on. 0 when unknown. */
  java: { game: number; effective: number };
  spec: ServerSpec;
  status: ServerStatus;
  /** Why the game may not be run on its files, when a copy, restore or import of them did not finish. */
  unfinished?: string;
  /** What admins noted of it, in the panel only. */
  notes: string;
  /** The ID of the group it is in: "" for none. */
  group: string;
  /** How it was archived: "kept" with its files, "freed" with only its snapshots. Absent when it is not. */
  archived?: "kept" | "freed";
  /** Mods, plugins and datapacks in its folders that the panel did not add. */
  found?: FoundFile[] | null;
}

/** A file of content found in a server's folders, which the panel did not add. */
export interface FoundFile {
  /** Where it is, under the server's folder: mods/x.jar. */
  path: string;
  kind: ContentKind;
  size: number;
  title?: string;
  version?: string;
  /** What a datapack says of itself. */
  about?: string;
  /** Modrinth's project, version and picture, when Modrinth has the file. */
  project?: string;
  slug?: string;
  versionId?: string;
  iconUrl?: string;
  /** It has a picture of its own, which the panel serves. */
  picture?: boolean;
  folder?: boolean;
  sha1?: string;
  modified?: number;
}

/** A partial spec for PATCH: omitted fields are kept, null clears a field. */
export type SpecPatch = { [K in keyof ServerSpec]?: ServerSpec[K] | null };

export interface Member {
  userId: string;
  username: string;
  displayName: string;
  avatarUrl: string;
  role: Role;
  joinedAt: string;
  /** The player they say they are in game: their main account. */
  minecraftName?: string;
  /** Every account they have linked, the main one first. */
  minecraftAccounts?: MinecraftAccount[];
}

/** An account, as the panel's administrator sees it in the list of everyone. */
export interface UserSummary {
  id: string;
  username: string;
  displayName: string;
  avatarUrl: string;
  isAdmin: boolean;
  createdAt: string;
  /** The organizations they are a member of, with their role. */
  orgs: { slug: string; name: string; role: Role }[];
  /** The names of the players they have linked, the main one first. */
  minecraft: string[];
}

export interface Invite {
  token: string;
  role: Role;
  createdBy: string;
  createdAt: string;
  expiresAt: string | null;
  maxUses: number;
  uses: number;
}

export interface SSHKey {
  id: string;
  name: string;
  publicKey: string;
  fingerprint: string;
  createdAt: string;
  lastUsedAt: string | null;
}

export interface APIToken {
  id: string;
  name: string;
  createdAt: string;
  lastUsedAt: string | null;
}

export interface FileEntry {
  name: string;
  size: number;
  dir: boolean;
  link?: boolean;
  modTime: string;
}

export interface ModrinthHit {
  project_id: string;
  slug: string;
  title: string;
  description: string;
  icon_url: string | null;
  downloads: number;
  author: string;
  project_type: string;
  categories: string[];
  /** The categories without the loaders, which Modrinth counts among them. */
  display_categories?: string[];
  follows?: number;
  date_modified?: string;
  /** An SPDX identifier, or a name where there is none. */
  license?: string;
  client_side?: string;
  server_side?: string;
  /** Its page, where it is not on Modrinth. */
  page_url?: string;
  /** False where its author allows downloads only on CurseForge itself. */
  downloadable?: boolean;
}

/** A page of search results. */
export interface ModrinthResults {
  hits: ModrinthHit[];
  offset: number;
  limit: number;
  total_hits: number;
}

/** A project as far as naming it goes. */
export interface ModrinthProject {
  id: string;
  slug: string;
  title: string;
  icon_url: string | null;
  project_type: string;
}

export interface ModrinthVersion {
  id: string;
  name: string;
  version_number: string;
  version_type: "release" | "beta" | "alpha";
  game_versions: string[];
  loaders: string[];
  date_published: string;
  files?: { url: string; filename: string; primary: boolean; size: number; hashes: { sha1?: string } }[];
  /** What it needs or clashes with. One names a project, or only a version of one. */
  dependencies?: { project_id: string | null; version_id?: string | null; dependency_type: "required" | "optional" | "incompatible" | "embedded" }[];
  /** False where its author allows downloads only on CurseForge itself. */
  downloadable?: boolean;
}

export interface MinecraftVersions {
  latest: { release: string; snapshot: string };
  /** java is the Java a version ships with. */
  versions: { id: string; type: string; releaseTime: string; java?: number }[];
  /** The kind of server the list is of, when it is only of those it has a build for. */
  loader?: Loader;
}

export const serverPath = (org: string, name: string) => `/orgs/${org}/servers/${name}`;

/** A node of the cluster, as one is chosen for a server. */
/** Where a server runs, and what moving it involves. */
export interface Placement {
  node?: string;
  /** Its files are on that node's own disk, and go with it in a snapshot. */
  local: boolean;
  /** Node labels it is kept to, set outside the panel. */
  labels?: Record<string, string>;
  /** The node its files are on is down: it can only be made again on another node from its newest snapshot. */
  down?: boolean;
  /** That snapshot, when there is one that can be read. */
  newest?: Snapshot;
  /** Why it cannot be made again from a snapshot, when it cannot. */
  unable?: string;
}

export interface NodeInfo {
  name: string;
  /** Up and taking pods. */
  ready: boolean;
  /** Kept from taking new pods, as before maintenance. Servers on it can still be moved off. */
  cordoned?: boolean;
  /** New servers may be placed on it without asking. */
  automatic: boolean;
  /** It is set to take new servers, whether or not it is up. */
  hosts: boolean;
  /** Measured single-core speed; 0 when not measured. */
  score: number;
  memory: number;
  free: number;
  /** CPU it has for pods, in thousandths of a core. */
  cores: number;
  /** What it is using in all, where the cluster says. */
  inUse?: { cpu: number; memory: number };
  /** Players on the servers it runs, for the panel's administrator. */
  players?: number;
  /** What runs on it, for the panel's administrator. */
  servers?: { org: string; name: string; memory: string; phase?: string; players?: number }[];
}

/** The cluster's nodes, and for the panel's administrator how measuring their speed went. */
export interface NodeList {
  nodes: NodeInfo[];
  /** The node automatic placement would choose for the memory asked about. */
  automatic?: string;
  measuring?: boolean;
  measured?: { at: string; failed?: string[]; error?: string };
}

/**
 * How much of the whole cluster is taken, the same for everyone: nothing but
 * available where the cluster does not say what its nodes use.
 */
export interface UsageSummary {
  available: boolean;
  /**
   * In bytes: given to servers that run, in use on the nodes, what the nodes have, and what
   * servers' pods use of it, where every server that runs was measured.
   */
  memory?: { given: number; used: number; total: number; servers?: number };
  /** In thousandths of a core: in use, what the nodes have, and servers' pods' use as for memory. */
  cpu?: { used: number; total: number; servers?: number };
  /**
   * In bytes: servers' storage and snapshots (used is the two together), and
   * what the nodes' disks hold of everything and how large they are, where every node says.
   */
  storage?: { used: number; servers: number; snapshots: number; disk?: number; total?: number };
}

/** The panel itself, and a newer release than the one running: for its administrator. */
export interface PanelState {
  panel: PanelInfo;
  update?: ReleaseUpdate;
}

export interface PanelInfo {
  /** The version running. */
  version: string;
  /** Whether it can move itself to a newer release. */
  canUpdate: boolean;
  /** Whether it takes fix releases by itself. */
  autoUpdate: boolean;
  /** The release it is moving to, while it does. */
  updating?: string;
  /** Where its CurseForge API key comes from: entered here, given when it was installed, or none. */
  curseforge?: "panel" | "install" | "";
  /** The accent of anyone who has not picked their own. */
  accent: Accent;
  /** How many days a deleted snapshot is kept; 0 removes it at once. */
  binDays: number;
  /** The storage class new servers are made on, or "" for the cluster's default. */
  storageClass: string;
}

/** One of the cluster's storage classes. */
export interface StorageClass {
  name: string;
  provisioner: string;
  /** Whether it is the cluster's default. */
  default?: boolean;
}

export interface StorageClasses {
  classes: StorageClass[];
  /** The one new servers are made on, or "" for the cluster's default. */
  storageClass: string;
}

export interface ReleaseUpdate {
  /** Its tag, as v1.2.3. */
  version: string;
  /** The page that says what changed. */
  notes: string;
  /** What upgrades the panel, as it was installed, where that is known. */
  command?: string;
  /** The release's install.yaml, for a panel installed from one. */
  manifest?: string;
}
