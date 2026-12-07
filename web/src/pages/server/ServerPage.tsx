import { Camera, ChevronLeft, Code2, Copy, Map as MapIcon, Plug } from "lucide-react";
import { modReached } from "../../components/ExtraPorts";
import { Suspense, useState } from "react";
import { Link, NavLink, Outlet, useLocation, useNavigate, useOutletContext, useParams, useSearchParams } from "react-router";
import { newFrom } from "../../lib/origin";
import { ActivityLine } from "../../components/ActivityLine";
import { Faces } from "../../components/Faces";
import { SoftwareLogo } from "../../components/SoftwareLogo";
import { PictureZoom } from "../../components/Picture";
import { Heads } from "../../components/PlayerLists";
import { ServerActions } from "../../components/ServerActions";
import { holdsTheServer, OperationRow } from "../../components/Snapshots";
import { useOrg } from "../../components/Shell";
import { Button, Confirm, CopyText, cx, Empty, Modal, Notice, Status, Loading } from "../../components/ui";
import { api, atLeast, serverIcon, serverPath, type Operation, type Role, type Server } from "../../lib/api";
import { describeSoftware, displayName } from "../../lib/format";
import { keys, useAction, useDiscardPending, useMe, useMeta, useRunning, useServer, useServerAction, useServerSnapshots } from "../../lib/queries";
import { others, useHere, usePresence } from "../../lib/presence";
import { sshCommand, vscodeURL } from "../../lib/ssh";
import { toast } from "../../lib/toast";
import { ErrorBoundary } from "../../components/ErrorBoundary";
import { NotesText } from "../../components/Notes";
import { addressOf } from "../../lib/address";
import { AddressValue, MemoryValue } from "./QuickEdit";

export interface ServerContext {
  server: Server;
  role: Role;
}

/** The server and the viewer's role, for the tabs rendered inside ServerPage. */
export const useServerContext = () => useOutletContext<ServerContext>();

function ConnectDialog({ server, open, onOpenChange }: { server: Server; open: boolean; onOpenChange: (o: boolean) => void }) {
  const meta = useMeta().data;
  const me = useMe().data;
  if (!meta) return null;
  const row = "flex flex-col gap-1.5";
  const box = "flex min-h-9 items-center rounded-md border border-line bg-bg px-3 py-1.5";
  // Where Bedrock players join through Geyser.
  const address = addressOf(server);
  const bedrock = modReached(server.spec.ports, server.status.ports, (k, p) => k.slug === "geyser" && p.protocol === "UDP");
  return (
    <Modal open={open} onOpenChange={onOpenChange} title="Connect">
      <div className="flex flex-col gap-5">
        <div className={row}>
          {/* Named as the game names it, where it is pasted. */}
          <span className="label-mono">Server address</span>
          <div className={box}>{address ? <CopyText value={address} /> : <span className="text-[13px] text-muted">No address yet. Set one under Settings.</span>}</div>
          {address && <p className="text-xs text-muted">In Minecraft: Multiplayer, then Add Server.</p>}
        </div>
        {bedrock && (
          <div className={row}>
            <span className="label-mono">Bedrock address</span>
            <div className={box}>
              <CopyText value={bedrock.address} />
            </div>
            <p className="text-xs text-muted">For players on Bedrock Edition: Servers, then Add Server.</p>
          </div>
        )}
        <div className={row}>
          <span className="label-mono">SSH</span>
          <div className={box}>
            <CopyText value={sshCommand(server, meta)} wrap />
          </div>
          <p className="text-xs leading-relaxed text-muted">
            Uses an SSH key from{" "}
            <Link to="/account" className="text-accent hover:underline">
              your account
            </Link>
            .
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <a href={vscodeURL(server, meta)} className="inline-flex h-8 items-center gap-1.5 rounded-md bg-accent px-3 text-[13px] font-medium text-accent-ink hover:bg-accent-strong">
            <Code2 className="size-4" />
            Open in VS Code
          </a>
        </div>
        {me && <p className="text-xs text-faint">Connecting as {me.user.username}</p>}
      </div>
    </Modal>
  );
}

function Tab({ to, end, children }: { to: string; end?: boolean; children: React.ReactNode }) {
  return (
    <NavLink
      to={to}
      end={end}
      className={({ isActive }) =>
        cx("flex h-9 shrink-0 items-center px-0.5 text-[13px] font-medium transition-colors", isActive ? "text-fg shadow-[inset_0_-2px_0_var(--color-accent)]" : "text-muted hover:text-fg")
      }
    >
      {children}
    </NavLink>
  );
}

/**
 * One of the server's facts under its name. One being edited in place is
 * wide, for its form; one that can be is not cut short as a whole, which
 * would cut off the focus ring of its buttons.
 */
function Fact({ label, children, wide, editable }: { label: string; children: React.ReactNode; wide?: boolean; editable?: boolean }) {
  return (
    <div className={cx("flex min-w-0 flex-col gap-0.5", wide && "col-span-2")}>
      <dt className="label-mono">{label}</dt>
      <dd className={cx("min-w-0 text-[13px]", !editable && "truncate")}>{children}</dd>
    </div>
  );
}

/** Settings as the Settings tab names them, by their names in the spec. */
const settingWords: Record<string, string> = {
  resources: "memory",
  properties: "properties",
  jvm: "JVM flags",
  version: "version",
  loader: "software",
  loaderVersion: "loader build",
  gameJava: "Java",
  resourcePack: "resource pack",
  ops: "operators",
  whitelist: "whitelist",
  ports: "extra ports",
  image: "image",
  env: "environment",
  eula: "EULA",
};

/** "memory, properties and JVM flags". */
function listed(words: string[]) {
  return words.length > 1 ? `${words.slice(0, -1).join(", ")} and ${words[words.length - 1]}` : (words[0] ?? "");
}

export function ServerPage() {
  const { pathname } = useLocation();
  const { org = "", server: name = "" } = useParams();
  const [search] = useSearchParams();
  // Here, with the file open in its editor, if one is: on its Files tab,
  // in whichever folder.
  useHere(org, name, pathname.split("/")[5] === "files" ? (search.get("file") ?? "") : "");
  const here = others(usePresence(org), useMe().data?.user.id, name);
  const membership = useOrg();
  const { data: server, isPending } = useServer(org, name);
  const action = useServerAction(org, name);
  const [connecting, setConnecting] = useState(false);
  // Which of the address and memory is being changed in place.
  const [editing, setEditing] = useState<"address" | "memory" | null>(null);
  // Memory changed here while it ran, which applies at its next start: the
  // generation of its settings that change made. Said at once, until the
  // status is of that change, when the status says whether a restart is due.
  const [restartDue, setRestartDue] = useState<number | null>(null);
  const discard = useDiscardPending(org, name);
  const [discarding, setDiscarding] = useState(false);
  // The generation of its settings a discard made: until the status is of
  // it, what it says waits is from before.
  const [discarded, setDiscarded] = useState<number | null>(null);
  const navigate = useNavigate();
  const meta = useMeta().data;
  // A server being made from a snapshot, or restored, is held stopped until
  // its files are in, and says so. How far along that is shows on every tab.
  const held = server?.status.phase === "Stopped" && !!server.status.message;
  // Asked for while it is held; what is already known of it, as after a
  // restore was started from its Backups tab, is shown from the start.
  const snapshots = useServerSnapshots(org, name, held);
  const running = useRunning(org, name);
  // Archiving holds it as it stops, before it says so.
  const holding = snapshots.data?.operations.find(holdsTheServer) ?? (running && (running.kind === "archive" || running.kind === "unarchive") ? running : undefined);
  // Whether something is being done to its snapshots: as the event stream
  // has said, on any tab, or as its list says where that was loaded.
  const busy = !!running || (snapshots.data?.operations.length ?? 0) > 0;
  // Once started, the lists are asked for again and show it as running. The
  // answer is not put into them directly: an operation that failed at once
  // may already have been reported as over, and would be shown as running
  // for ever.
  const snapshot = useAction(() => api.post<Operation>(`${serverPath(org, name)}/snapshots`), [keys.serverSnapshots(org, name), keys.snapshots(org)]);

  if (isPending) return <Loading />;
  if (!server || !membership) {
    return (
      <Empty title="Server not found" action={<Link to={`/o/${org}`} className="text-[13px] text-accent hover:underline">Back to servers</Link>}>
        The server may have been deleted, or you may not have access to it.
      </Empty>
    );
  }
  const role = membership.role;
  const canOperate = atLeast(role, "operator");
  const canEdit = atLeast(role, "admin");
  const edit = (what: "address" | "memory") => (on: boolean) => setEditing(on ? what : null);
  const { status, spec } = server;
  const players = status.players;
  // Who is on, with their UUIDs for their heads where the game gave them.
  const on = players?.sample?.map((p) => ({ name: p.name, uuid: p.id })) ?? players?.names?.map((name) => ({ name })) ?? [];
  // A web map's page, served on the port opened for it.
  const map = modReached(spec.ports, status.ports, (k) => !!k.map);
  // What a discard puts back, in the words the settings use.
  const goesBack = [...new Set((status.discardable ?? []).map((n) => settingWords[n] ?? n))];

  return (
    <div className="flex flex-col">
      <Link to={`/o/${org}`} className="mb-3 inline-flex w-fit items-center gap-1 text-xs text-muted hover:text-fg">
        <ChevronLeft className="size-3.5" />
        Servers
      </Link>
      <header className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <div className="flex min-w-0 items-center gap-4">
          <PictureZoom
            name={displayName(server)}
            url={serverIcon(server)}
            size={36}
            retryKey={`${status.phase}|${status.message ?? ""}`}
            path={atLeast(role, "admin") ? `${serverPath(org, name)}/icon` : undefined}
            hint="Shown in the server list."
            // The game reads it as it starts.
            changed={status.phase === "Running" ? "Players see it after a restart." : undefined}
          />
          {/* What was last done to it, under its name. */}
          <div className="flex min-w-0 flex-col">
            <div className="flex min-w-0 items-center gap-4">
              <h1 className="truncate text-xl font-semibold tracking-tight">{displayName(server)}</h1>
              <Status phase={status.phase} />
              <Faces people={here} />
            </div>
            <ActivityLine org={org} server={name} />
          </div>
        </div>
        {canOperate && (
          <div className="flex flex-wrap items-center gap-2">
            <Button icon={<Plug className="size-3.5" />} onClick={() => setConnecting(true)}>
              Connect
            </Button>
            {/* A copy is made from a snapshot, and making a server is for admins. */}
            {atLeast(role, "admin") && meta?.snapshots && !server.archived && (
              <Button icon={<Copy className="size-3.5" />} onClick={() => navigate(newFrom(server.org, { kind: "server", name: server.name }))}>
                Duplicate
              </Button>
            )}
            {meta?.snapshots && !server.archived && (
              <Button
                icon={<Camera className="size-3.5" />}
                aria-label="Snapshot"
                disabled={busy}
                loading={snapshot.isPending}
                onClick={() => snapshot.mutate(undefined, { onSuccess: () => toast.info(`Taking a snapshot of ${server.name}`) })}
              >
                {/* Its picture alone on a phone, where the row is narrow. */}
                <span className="max-sm:hidden">Snapshot</span>
              </Button>
            )}
            <ServerActions server={server} />
          </div>
        )}
      </header>
      {/* What admins noted of it: theirs alone, never the game's. */}
      <NotesText notes={server.notes} className="mt-3 max-w-3xl text-[13px]" />

      <dl className="mt-5 grid grid-cols-2 gap-x-8 gap-y-4 rounded-lg border border-line bg-surface px-4 py-3.5 sm:grid-cols-4">
        <Fact label="Address" wide={editing === "address"} editable>
          <AddressValue server={server} canEdit={canEdit} editing={editing === "address"} onEditing={edit("address")} />
          {map && (
            <a href={`http://${map.address}/`} target="_blank" rel="noreferrer" className="mt-1 flex w-fit items-center gap-1 text-xs text-accent hover:underline">
              <MapIcon className="size-3.5" />
              Open {map.mod.label}
            </a>
          )}
        </Fact>
        <Fact label="Software">
          <SoftwareLogo loader={server.spec.modpack ? server.spec.modpack.loader : server.spec.loader} size={16} className="mr-1.5 align-[-3px]" />
          {describeSoftware(server)}
          {server.java.effective > 0 && <span className="ml-2 text-muted">Java {server.java.effective}</span>}
        </Fact>
        <Fact label="Players">
          {status.phase === "Running" && players ? (
            <span className="flex min-w-0 items-center gap-2" title={on.map((p) => p.name).join(", ") || undefined}>
              <span className="shrink-0 font-mono tabular-nums">
                {players.online}
                <span className="text-faint"> / {players.max}</span>
              </span>
              {on.length > 0 && (
                <>
                  <Heads players={on} max={5} size={16} />
                  <span className="truncate text-muted">{on.map((p) => p.name).join(", ")}</span>
                </>
              )}
            </span>
          ) : (
            <span className="text-faint">–</span>
          )}
        </Fact>
        <Fact label="Memory" editable>
          <MemoryValue server={server} canEdit={canEdit} editing={editing === "memory"} onEditing={edit("memory")} onRestartDue={setRestartDue} />
        </Fact>
      </dl>

      <div className="mt-3 flex flex-col gap-2 empty:hidden">
        {server.archived ? (
          <Notice>{server.archived === "freed" ? "Archived. Only its snapshots are kept; unarchiving puts back the newest." : "Archived. Its files are kept."}</Notice>
        ) : (
          status.message && <Notice tone={status.phase === "Error" ? "danger" : "info"}>{status.message}</Notice>
        )}
        {holding && <OperationRow op={holding} />}
        {status.snapshots?.error && (
          <Notice
            tone="danger"
            action={
              <Link to="backups" className="text-xs font-medium underline-offset-2 hover:underline">
                Backups
              </Link>
            }
          >
            The last snapshot or restore failed: {status.snapshots.error}
          </Notice>
        )}
        {(status.pendingRestart || (restartDue !== null && (status.observedGeneration ?? 0) < restartDue && status.phase === "Running")) && (
          <Notice
            action={
              canOperate && (
                <div className="flex flex-wrap gap-2">
                  {canEdit && goesBack.length > 0 && (discarded === null || (status.observedGeneration ?? 0) >= discarded) && (
                    <Button size="sm" variant="ghost" onClick={() => setDiscarding(true)}>
                      Discard
                    </Button>
                  )}
                  <Button size="sm" loading={action.isPending && action.variables === "restart"} onClick={() => action.mutate("restart", { onSuccess: () => setRestartDue(null) })}>
                    Restart now
                  </Button>
                </div>
              )
            }
          >
            Restart to apply pending changes.
          </Notice>
        )}
      </div>

      {/* Scrolled sideways where the tabs do not fit, as on a phone. The line
          under them is drawn inside, so that scrolling does not cut the
          line under the tab that is open. */}
      <nav className="mt-6 flex gap-6 overflow-x-auto shadow-[inset_0_-1px_0_var(--color-line)] [scrollbar-width:none] max-sm:gap-4">
        <Tab to="." end>
          Console
        </Tab>
        {canOperate && <Tab to="files">Files</Tab>}
        {canOperate && <Tab to="terminal">Terminal</Tab>}
        <Tab to="content">Content</Tab>
        <Tab to="usage">Usage</Tab>
        <Tab to="backups">Backups</Tab>
        {atLeast(role, "admin") && <Tab to="settings">Settings</Tab>}
      </nav>
      <div className="pt-5">
        {/* An error in one tab leaves the server's name and its other tabs standing. */}
        <ErrorBoundary key={pathname}>
          <Suspense fallback={<Loading />}>
            <Outlet context={{ server, role } satisfies ServerContext} />
          </Suspense>
        </ErrorBoundary>
      </div>
      <ConnectDialog server={server} open={connecting} onOpenChange={setConnecting} />
      <Confirm
        open={discarding}
        onOpenChange={setDiscarding}
        title="Discard all pending changes?"
        description={
          <>
            Back to how the server started: {listed(goesBack)}.
            {status.pendingPicture && " The picture still waits for a restart."}
          </>
        }
        action="Discard"
        loading={discard.isPending}
        onConfirm={() =>
          discard.mutate(undefined, {
            onSuccess: (s) => {
              setDiscarding(false);
              setRestartDue(null);
              setDiscarded(s.generation ?? null);
            },
          })
        }
      />
    </div>
  );
}
