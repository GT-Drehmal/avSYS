import { QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { api, ApiError, serverPath, type Activity, type BackupPolicy, type BinList, type Cluster, type Group, type KnownPlayer, type LibraryWorld, type Me, type Meta, type Offsite, type Operation, type OperationDone, type PanelState, type PlayerList, type Server, type ServerDefaults, type SnapshotList, type SpecPatch, type Template } from "./api";
import { presenceKey, tab, tellAgain, type Present } from "./presence";
import { toast } from "./toast";

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // Server state arrives over the event stream, so cached data is
      // trusted until an event or a mutation says otherwise.
      staleTime: 30_000,
      retry: (count, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && count < 2,
      refetchOnWindowFocus: false,
    },
  },
});

export const keys = {
  meta: ["meta"] as const,
  me: ["me"] as const,
  /** The panel itself and a newer release, for its administrator. */
  panel: ["panel"] as const,
  storageClasses: ["storage-classes"] as const,
  cluster: ["cluster"] as const,
  /** Every account, for the panel's administrator. */
  users: ["users"] as const,
  servers: (org: string) => ["servers", org] as const,
  members: (org: string) => ["members", org] as const,
  invites: (org: string) => ["invites", org] as const,
  snapshots: (org: string) => ["snapshots", org] as const,
  serverSnapshots: (org: string, server: string) => ["snapshots", org, server] as const,
  /** Recently deleted: under the organization's snapshots, and refetched with them. Not a name, which a server could have. */
  bin: (org: string) => ["snapshots", org, { bin: true }] as const,
  /** What is being done to a server's snapshots now, as the event stream says, or null. */
  running: (org: string, server: string) => ["running", org, server] as const,
  backupPolicy: (org: string) => ["backup-policy", org] as const,
  /** What its New server form starts with. */
  serverDefaults: (org: string) => ["server-defaults", org] as const,
  offsite: (org: string) => ["offsite", org] as const,
  activity: (org: string, server: string) => ["activity", org, server] as const,
  /** Who is on a server's whitelist and operators in game other than by the panel. */
  gameLists: (org: string, server: string) => ["game-lists", org, server] as const,
  /** An organization's templates, and under it each one asked for alone. */
  templates: (org: string) => ["templates", org] as const,
  template: (org: string, id: string) => ["templates", org, id] as const,
  /** An organization's library of worlds. */
  worlds: (org: string) => ["worlds", org] as const,
  /** The groups an organization's servers, worlds and templates are sorted into. */
  groups: (org: string) => ["groups", org] as const,
  /** An organization's saved lists of players. */
  playerLists: (org: string) => ["player-lists", org] as const,
  knownPlayers: (org: string) => ["known-players", org] as const,
};

/** What the panel says of itself and of a newer release, for its administrator. */
export const usePanel = (enabled: boolean) =>
  useQuery({
    queryKey: keys.panel,
    queryFn: () => api.get<PanelState>("/panel"),
    enabled,
    refetchInterval: 15_000,
  });

export const useMeta = () => useQuery({ queryKey: keys.meta, queryFn: () => api.get<Meta>("/meta"), staleTime: Infinity });

export const useMe = () =>
  useQuery({
    queryKey: keys.me,
    queryFn: async () => {
      try {
        return await api.get<Me>("/me");
      } catch (err) {
        // Signed out is an answer, not a failure.
        if (err instanceof ApiError && err.status === 401) return null;
        throw err;
      }
    },
    staleTime: 60_000,
  });

// Looked at again on coming back to the tab: another admin may have changed them.
export const useGroups = (org: string) => useQuery({ queryKey: keys.groups(org), queryFn: () => api.get<Group[]>(`/orgs/${org}/groups`), enabled: !!org, refetchOnWindowFocus: true });

export const useServers = (org: string, enabled = true) =>
  useQuery({ queryKey: keys.servers(org), queryFn: () => api.get<Server[]>(`/orgs/${org}/servers`), enabled });

/** One server, read from the organization's list so both views share a cache entry. */
export function useServer(org: string, name: string) {
  const q = useServers(org);
  return { ...q, data: q.data?.find((s) => s.name === name) };
}

// A response to a change and the event stream both report server state, and
// either can arrive first. Revisions are Kubernetes resource versions, which
// are integers that only grow.
function isOlder(incoming: Server, held: Server) {
  try {
    return BigInt(incoming.revision) < BigInt(held.revision);
  } catch {
    return false;
  }
}

function upsert(list: Server[] | undefined, server: Server) {
  if (!list) return list;
  const i = list.findIndex((s) => s.name === server.name);
  if (i === -1) return [...list, server].sort((a, b) => a.name.localeCompare(b.name));
  if (isOlder(server, list[i])) return list;
  const next = list.slice();
  next[i] = server;
  return next;
}

export const applyServer = (qc: QueryClient, server: Server) =>
  qc.setQueryData<Server[]>(keys.servers(server.org), (list) => upsert(list, server));

/** Whether the panel can reach the cluster, as the event stream says. */
export const useCluster = () => useQuery<Cluster>({ queryKey: keys.cluster, queryFn: () => ({ reachable: true }), enabled: false }).data;

/**
 * Keeps server lists current from the panel's event stream. Mounted once for
 * the whole signed-in app; nothing polls.
 */
export function useLiveServers() {
  const qc = useQueryClient();
  useEffect(() => {
    // Asks again for what is shown of these. One still being asked for the
    // first time is asked again too: its answer may be from before what
    // changed, and asking again while it is on its way would only wait for it.
    const askAgain = (queryKey: readonly unknown[]) =>
      void qc
        .cancelQueries({ queryKey, predicate: (q) => q.state.data === undefined && q.state.fetchStatus === "fetching" })
        .then(() => qc.invalidateQueries({ queryKey }));
    // What the cluster says, and nothing else: servers, and where they run.
    const refetchCluster = () => {
      askAgain(["servers"]);
      // A move may have finished unheard, and with it what each node has left.
      askAgain(["placement"]);
      askAgain(["nodes"]);
    };
    // Everything events keep current, for when any of them may have been
    // missed. Each is only asked for again if a page shows it now; the rest
    // are asked for when one does. Which organization a missed event was of
    // is not known, so all of them are.
    const refetchHeard = () => {
      refetchCluster();
      // What was running may have finished unheard: it is asked for again.
      askAgain(["running"]);
      // Lists kept from a page left earlier are not asked for again until
      // it is opened; what they say is running may have finished too.
      qc.setQueriesData<SnapshotList>({ queryKey: ["snapshots"] }, (list) => (list?.operations ? { ...list, operations: [] } : list));
      // A snapshot taken or deleted, and so one to copy offsite, or not.
      askAgain(["snapshots"]);
      askAgain(["offsite"]);
      // A sync may have finished unheard, copying the snapshot whose details are open.
      askAgain(["snapshot"]);
      askAgain(["activity"]);
      // A template's version may have been saved unheard.
      askAgain(["templates"]);
    };
    const source = new EventSource(`/api/v1/events?tab=${tab}`);
    let opened = false;
    source.onopen = () => {
      // Anything that changed while disconnected was missed, so refetch. Who
      // is where, and whether the cluster can be reached, come first thing
      // on a new stream, and need not be asked for.
      if (opened) refetchHeard();
      opened = true;
      // A panel that restarted, or forgot this tab, is told where it is.
      tellAgain();
    };
    source.addEventListener("activity", (e) => {
      const v: { org: string; server: string } = JSON.parse(e.data);
      qc.invalidateQueries({ queryKey: keys.activity(v.org, v.server) });
    });
    source.addEventListener("presence", (e) => {
      const v: { org: string; people: Present[] } = JSON.parse(e.data);
      qc.setQueryData(presenceKey(v.org), v.people);
    });
    source.addEventListener("cluster", (e) => qc.setQueryData<Cluster>(keys.cluster, JSON.parse(e.data)));
    source.addEventListener("server.updated", (e) => {
      const server: Server = JSON.parse(e.data);
      applyServer(qc, server);
      // Put in a group made elsewhere since this tab read them.
      const groups = qc.getQueryData<Group[]>(keys.groups(server.org));
      if (server.group && groups && !groups.some((g) => g.id === server.group)) void qc.invalidateQueries({ queryKey: keys.groups(server.org) });
    });
    source.addEventListener("server.deleted", (e) => {
      const gone: Server = JSON.parse(e.data);
      qc.setQueryData<Server[]>(keys.servers(gone.org), (list) => list?.filter((s) => s.name !== gone.name));
    });
    source.addEventListener("resync", (e) => {
      // The cluster can be reached again: only what it says was missed.
      const v: { cluster?: boolean } | null = JSON.parse(e.data);
      if (v?.cluster) return refetchCluster();
      // Events were dropped, this tab having fallen behind: any of them.
      refetchHeard();
      qc.invalidateQueries({ queryKey: ["presence"] });
    });
    source.addEventListener("operation.progress", (e) => applyOperation(qc, JSON.parse(e.data)));
    source.addEventListener("operation.done", (e) => {
      const done: OperationDone = JSON.parse(e.data);
      // Over: taken out of every list that shows it, also those not asked
      // for again below because no page has them open.
      const without = (list: SnapshotList | undefined) => list && { ...list, operations: list.operations.filter((o) => o.server !== done.server) };
      qc.setQueryData<SnapshotList>(keys.snapshots(done.org), without);
      qc.setQueryData<SnapshotList>(keys.serverSnapshots(done.org, done.server), without);
      // Only the end of what was running: a snapshot deleted meanwhile is
      // done too, with the server's snapshot still going.
      qc.cancelQueries({ queryKey: keys.running(done.org, done.server) });
      qc.setQueryData<Operation | null>(keys.running(done.org, done.server), (running) => (running && running.kind !== done.kind ? running : null));
      // Both lists are refetched: the snapshot is new to them, or gone.
      qc.invalidateQueries({ queryKey: keys.snapshots(done.org) });
      // And it is new to the offsite copy, or still to be removed there.
      qc.invalidateQueries({ queryKey: keys.offsite(done.org) });
      // Its worlds, which a world put in, deleted or restored changes.
      qc.invalidateQueries({ queryKey: ["server-worlds", done.org, done.server] });
      // A scheduled run is not something anyone just did. How it went shows
      // on the server, and a failed one is tried again each hour.
      if (done.calledOff || done.scheduled) return;
      if (done.kind === "create") {
        if (done.error) toast.error(`${done.server}: ${done.error}`);
        else toast.info(`${done.server} is ready`);
      } else if (done.kind === "delete-server") {
        // Only ever sent with an error, which says the whole of it.
        if (done.error) toast.error(done.error);
      } else if (done.kind === "template") {
        qc.invalidateQueries({ queryKey: keys.templates(done.org) });
        if (done.error) toast.error(`Saving ${done.server} as a template failed: ${done.error}`);
        else toast.info(`${done.server} was saved as a template`);
      } else if (done.kind === "import") {
        // The page that sent it says how it went, or, for one answered once
        // its archive was in, this tab does when it ends.
        heardImport(done);
      } else if (done.kind === "archive" || done.kind === "unarchive") {
        qc.invalidateQueries({ queryKey: keys.servers(done.org) });
        const what = done.kind === "archive" ? "Archiving" : "Unarchiving";
        if (done.error) toast.error(`${what} ${done.server} failed: ${done.error}`);
        else toast.info(done.kind === "archive" ? `${done.server} was archived` : `${done.server} is back`);
      } else if (done.kind === "move") {
        qc.invalidateQueries({ queryKey: ["placement", done.org, done.server] });
        qc.invalidateQueries({ queryKey: ["nodes"] });
        if (done.error) toast.error(`Moving ${done.server} failed: ${done.error}`);
        else toast.info(`${done.server} was moved`);
      } else if (done.error) toast.error(`${done.kind === "restore" ? "Restore" : "Snapshot"} of ${done.server} failed: ${done.error}`);
      else if (done.kind === "restore") toast.info(`${done.server} was restored`);
      else if (done.kind === "snapshot") toast.info(`Snapshot of ${done.server} taken`);
    });
    source.addEventListener("offsite.done", (e) => {
      const done: { org: string } = JSON.parse(e.data);
      qc.invalidateQueries({ queryKey: keys.offsite(done.org) });
      // After snapshots were brought back there are some where there were none.
      qc.invalidateQueries({ queryKey: keys.snapshots(done.org) });
      // And those copied are now offsite, also in a snapshot's details.
      qc.invalidateQueries({ queryKey: ["snapshot", done.org] });
    });
    return () => source.close();
  }, [qc]);
}

/**
 * Puts a running operation's progress into every snapshot list that shows it,
 * and notes it for the server whether or not any list of it was loaded.
 */
function applyOperation(qc: QueryClient, op: Operation) {
  // Newer than any answer still on its way, which is not to overwrite it.
  qc.cancelQueries({ queryKey: keys.running(op.org, op.server) });
  qc.setQueryData<Operation | null>(keys.running(op.org, op.server), op);
  const merge = (list: SnapshotList | undefined) =>
    list && { ...list, operations: [...list.operations.filter((o) => o.server !== op.server), op] };
  qc.setQueryData<SnapshotList>(keys.snapshots(op.org), merge);
  qc.setQueryData<SnapshotList>(keys.serverSnapshots(op.org, op.server), merge);
}

/**
 * What is being done to a server's snapshots now: asked of the panel each
 * time a page of it opens, which is quick, and kept current by the event
 * stream meanwhile. An event cancels an answer still on its way, which is
 * older than it.
 */
export const useRunning = (org: string, server: string) =>
  useQuery({ queryKey: keys.running(org, server), queryFn: () => api.get<Operation | null>(`${serverPath(org, server)}/operation`), refetchOnMount: "always" }).data ?? null;

/** What was last done to a server, newest first, kept current by the event stream. */
export const useActivity = (org: string, server: string) =>
  useQuery({ queryKey: keys.activity(org, server), queryFn: () => api.get<Activity[]>(`${serverPath(org, server)}/activity`) });

/** The library's worlds, asked for again while one is being saved. */
export const useWorlds = (org: string, enabled = true) =>
  useQuery({
    queryKey: keys.worlds(org),
    queryFn: () => api.get<LibraryWorld[]>(`/orgs/${org}/worlds`),
    enabled,
    refetchInterval: (q) => (q.state.data?.some((w) => w.saving || w.unpacking || w.readingDatapacks) ? 3000 : false),
  });
export const useTemplates = (org: string, enabled = true) => useQuery({ queryKey: keys.templates(org), queryFn: () => api.get<Template[]>(`/orgs/${org}/templates`), enabled });
/** An organization's saved lists of players, each with its players and the servers that use it. */
export const usePlayerLists = (org: string, enabled = true) => useQuery({ queryKey: keys.playerLists(org), queryFn: () => api.get<PlayerList[]>(`/orgs/${org}/player-lists`), enabled });

/** The players an organization knows, offered as a player's name is typed. */
export const useKnownPlayers = (org: string, enabled = true) =>
  useQuery({ queryKey: keys.knownPlayers(org), queryFn: () => api.get<KnownPlayer[]>(`/orgs/${org}/known-players`), enabled, staleTime: 60_000 });

export const useOrgSnapshots = (org: string) =>
  useQuery({ queryKey: keys.snapshots(org), queryFn: () => api.get<SnapshotList>(`/orgs/${org}/snapshots`) });

/** An organization's recently deleted snapshots. */
export const useBin = (org: string, enabled = true) => useQuery({ queryKey: keys.bin(org), queryFn: () => api.get<BinList>(`/orgs/${org}/bin`), enabled });

export const useBackupPolicy = (org: string) =>
  useQuery({ queryKey: keys.backupPolicy(org), queryFn: () => api.get<BackupPolicy>(`/orgs/${org}/backup-policy`) });

/** What an organization's New server form starts with: none for who may not make servers. */
export const useServerDefaults = (org: string, enabled = true) =>
  useQuery({ queryKey: keys.serverDefaults(org), queryFn: () => api.get<ServerDefaults>(`/orgs/${org}/server-defaults`), enabled, retry: false });

export const useOffsite = (org: string) => useQuery({ queryKey: keys.offsite(org), queryFn: () => api.get<Offsite>(`/orgs/${org}/offsite`) });

export const useServerSnapshots = (org: string, server: string, enabled = true) =>
  useQuery({ queryKey: keys.serverSnapshots(org, server), queryFn: () => api.get<SnapshotList>(`${serverPath(org, server)}/snapshots`), enabled });

const onError = (err: unknown) => toast.error(err instanceof Error ? err.message : "Something went wrong.");

export function useServerAction(org: string, name: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (action: "start" | "stop" | "restart") => api.post<Server>(`${serverPath(org, name)}/${action}`),
    onSuccess: (server) => applyServer(qc, server),
    onError,
  });
}

/** Puts the settings that wait for a restart back as the running server started with them. */
export function useDiscardPending(org: string, name: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.post<Server>(`${serverPath(org, name)}/discard`),
    onSuccess: (server) => applyServer(qc, server),
    onError,
  });
}

/** A change that puts a server on an older version than its world, said to be meant once that was asked. */
export interface NewerWorldMeant {
  spec: SpecPatch;
  newerWorld: true;
}

/** A change to a server's settings, its notes, or both. */
export interface ServerChange {
  spec?: SpecPatch;
  notes?: string;
  group?: string;
  newerWorld?: true;
}

/**
 * Saves a change of a server's settings. quiet leaves saying a failure to
 * the caller, as a form in place does under itself.
 */
export function useUpdateServer(org: string, name: string, { quiet = false }: { quiet?: boolean } = {}) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (change: SpecPatch | NewerWorldMeant | ServerChange) => {
      const whole: ServerChange = "spec" in change || "notes" in change || "group" in change || "newerWorld" in change ? (change as ServerChange) : { spec: change as SpecPatch };
      return api.patch<Server>(`${serverPath(org, name)}${whole.newerWorld ? "?newerWorld=true" : ""}`, {
        ...(whole.spec ? { spec: whole.spec } : {}),
        ...(whole.notes !== undefined ? { notes: whole.notes } : {}),
        ...(whole.group !== undefined ? { group: whole.group } : {}),
      });
    },
    onSuccess: (server) => applyServer(qc, server),
    onError: quiet ? undefined : onError,
  });
}

/** A mutation that reports failures as a toast and refreshes the given queries. */
export function useAction<TArgs, TResult>(fn: (args: TArgs) => Promise<TResult>, invalidate: readonly (readonly unknown[])[] = []) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => Promise.all(invalidate.map((queryKey) => qc.invalidateQueries({ queryKey }))),
    onError,
  });
}

// Worlds being replaced from this tab, by "org/server": the name to tell of
// one by, and its end if that was heard before the panel's answer, which
// says the upload is in. Only an import this tab is waiting on is kept.
type Replacing = { title: string; deleted: boolean; answered: boolean; ended?: OperationDone };
const replacing = new Map<string, Replacing>();

function tellImport(done: OperationDone, r: Replacing) {
  if (done.error) toast.error(`${r.deleted ? "Deleting" : "Replacing"} the world of ${r.title} failed: ${done.error}`);
  else toast.info(`${r.deleted ? "Deleted" : "Replaced"} the world of ${r.title}`);
}

function heardImport(done: OperationDone) {
  const key = `${done.org}/${done.server}`;
  const r = replacing.get(key);
  if (!r) return;
  if (!r.answered) {
    r.ended = done;
    return;
  }
  replacing.delete(key);
  tellImport(done, r);
}

/**
 * Says, in this tab, how the replacing of a server's world went when it
 * ends: or its deleting, which is a new world in its place. Called before
 * the world is sent; the upload's end says whether it was taken, after which
 * the panel does the rest.
 */
export function watchReplace(org: string, server: string, title: string, deleted = false) {
  const key = `${org}/${server}`;
  const r: Replacing = { title, deleted, answered: false };
  replacing.set(key, r);
  return {
    taken() {
      if (replacing.get(key) !== r) return;
      r.answered = true;
      if (r.ended) {
        replacing.delete(key);
        tellImport(r.ended, r);
      }
    },
    // Refused or stopped: the dialog says so.
    refused() {
      if (replacing.get(key) === r) replacing.delete(key);
    },
  };
}
