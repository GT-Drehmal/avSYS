import { useQueryClient } from "@tanstack/react-query";
import { Camera, Copy, Play, Plus, RotateCw, Square, Trash2 } from "lucide-react";
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { BackupMark, scheduleOf } from "../components/BackupSchedule";
import { Faces } from "../components/Faces";
import { Picture } from "../components/Picture";
import { ListBar } from "../components/ListBar";
import { ServerActions } from "../components/ServerActions";
import { SetupSteps } from "../components/SetupSteps";
import { SoftwareLogo } from "../components/SoftwareLogo";
import { useOrg } from "../components/Shell";
import { Button, Confirm, CopyText, Empty, PageHeader, RowCheckbox, LinkStatusDot, SelectionBar, Loading, Toggle } from "../components/ui";
import { byCount, byPlace, byText, byTime, type ListOptions, useList } from "../lib/list";
import { api, ApiError, atLeast, serverIcon, serverPath, type Server } from "../lib/api";
import { describeSoftware, displayName, loaderNames } from "../lib/format";
import { keys, useBackupPolicy, useMe, useMeta, useServers } from "../lib/queries";
import { others, usePresence } from "../lib/presence";
import { newFrom } from "../lib/origin";
import { useSelection } from "../lib/selection";
import { toast } from "../lib/toast";

function Players({ server }: { server: Server }) {
  const p = server.status.players;
  if (server.status.phase !== "Running" || !p) return <span className="text-faint">–</span>;
  return (
    <span className="font-mono tabular-nums">
      <span className={p.online > 0 ? "text-fg" : "text-muted"}>{p.online}</span>
      <span className="text-faint"> / {p.max}</span>
    </span>
  );
}

const phaseWords: Record<string, string> = {
  Running: "Online",
  Starting: "Starting",
  Stopping: "Stopping",
  Sleeping: "Asleep",
  Stopped: "Offline",
  Error: "Error",
};

/** From most to least alive, as a server's status puts them. */
const phaseOrder = ["Running", "Starting", "Sleeping", "Stopping", "Error", "Stopped"];
const phaseOf = (s: Server) => s.status.phase ?? "Stopped";

/** When it was last up or made, whichever is newer: one just made, or never run, is not left at the bottom. */
const activeAt = (s: Server) => {
  const times = [s.status.lastActive, s.createdAt].filter((t): t is string => !!t && Date.parse(t) > 0);
  return times.sort((a, b) => Date.parse(b) - Date.parse(a))[0];
};

const serverList: ListOptions<Server> = {
  said: (s) => [s.name, displayName(s), describeSoftware(s), phaseWords[phaseOf(s)], s.status.address, s.notes],
  then: byText(displayName),
  // Newest activity first: with many servers, those in use are the ones looked for.
  sorts: [
    { key: "active", label: "Last activity", compare: byTime(activeAt) },
    { key: "name", label: "Name", compare: byText(displayName) },
    { key: "status", label: "Status", compare: byPlace(phaseOf, phaseOrder) },
    { key: "players", label: "Players", compare: byCount((s) => s.status.players?.online) },
  ],
  filters: [
    { key: "status", label: "Status", values: (s) => [phaseOf(s)], name: (phase) => phaseWords[phase] ?? phase, order: phaseOrder },
    { key: "software", label: "Software", values: (s) => [s.spec.modpack ? "Modpack" : (loaderNames[s.spec.loader] ?? s.spec.loader)] },
    { key: "node", label: "Node", values: (s) => [s.status.node] },
  ],
};

// One grid for the whole list, which the heading and each row share: the
// server's name takes what room is left, and the rest are as wide as what
// they say, up to a point. On a phone a row is its name and its buttons.
const table = "md:grid md:grid-cols-[minmax(min(18rem,45%),1fr)_fit-content(11rem)_auto_fit-content(18rem)_auto] md:gap-x-4";
const shared = "md:col-span-full md:grid md:grid-cols-subgrid";
const columns = `${shared} items-center gap-4 px-4`;

type Act = "start" | "stop" | "restart" | "snapshot" | "delete";

const done: Record<Act, string> = { start: "Started", stop: "Stopped", restart: "Restarted", snapshot: "Taking a snapshot of", delete: "Deleted" };

/** Which of the selected servers an action makes sense for: one that is stopped is not stopped again. */
const fits: Record<Act, (s: Server) => boolean> = {
  start: (s) => s.spec.state === "Stopped" || s.status.phase === "Sleeping",
  stop: (s) => s.spec.state !== "Stopped",
  restart: (s) => s.spec.state !== "Stopped" && s.status.phase !== "Sleeping",
  // Running or not: a snapshot of a stopped server is of its files as they are.
  snapshot: () => true,
  delete: () => true,
};

const plural = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;

/**
 * What can be done to several servers at once. Each is asked on its own, so
 * one that fails does not hold back the rest, and is named afterwards.
 */
function BulkActions({ org, chosen, canAdmin, onDone }: { org: string; chosen: Server[]; canAdmin: boolean; onDone: (failed: string[]) => void }) {
  const qc = useQueryClient();
  const meta = useMeta();
  const navigate = useNavigate();
  const [running, setRunning] = useState<Act | null>(null);
  const [deleting, setDeleting] = useState(false);
  // A last snapshot of each is taken unless this is switched off.
  const [finalSnapshot, setFinalSnapshot] = useState(true);
  const keeps = !!meta.data?.snapshots && finalSnapshot;

  const run = async (act: Act) => {
    const targets = chosen.filter(fits[act]);
    setRunning(act);
    const results = await Promise.allSettled(
      targets.map((s) =>
        act === "delete"
          ? api.del(serverPath(org, s.name) + (keeps ? "" : "?snapshot=false"))
          : act === "snapshot"
            ? // Each goes on in the panel once it is started, and is said to
              // be under way the moment it is: a small one can be taken, and
              // said to be, before the others have answered.
              api.post(`${serverPath(org, s.name)}/snapshots`).then(() => toast.info(`Taking a snapshot of ${s.name}`))
            : api.post(`${serverPath(org, s.name)}/${act}`),
      ),
    );
    const failed = targets.filter((_, i) => results[i].status === "rejected");
    const reasons = results.flatMap((r, i) => (r.status === "rejected" ? [`${targets[i].name}: ${r.reason instanceof ApiError ? r.reason.message : "no answer"}`] : []));
    const succeeded = targets.length - failed.length;
    if (succeeded > 0 && act !== "snapshot") toast.info(`${done[act]} ${plural(succeeded, "server")}`);
    if (failed.length > 0) toast.error(`${failed.length} of ${targets.length} failed. ${reasons.join(" ")}`);
    await Promise.all([qc.invalidateQueries({ queryKey: keys.servers(org) }), act === "delete" || act === "snapshot" ? qc.invalidateQueries({ queryKey: ["snapshots", org] }) : null]);
    setRunning(null);
    setDeleting(false);
    // What failed stays selected, to be tried again or looked at.
    onDone(failed.map((s) => s.name));
  };

  const button = (act: Exclude<Act, "delete">, label: string, icon: React.ReactNode) => {
    const n = chosen.filter(fits[act]).length;
    return (
      <Button size="sm" icon={icon} disabled={n === 0 || (running !== null && running !== act)} loading={running === act} onClick={() => run(act)}>
        {label}
        {n > 0 && n < chosen.length && ` ${n} of ${chosen.length}`}
      </Button>
    );
  };
  return (
    <>
      {button("start", "Start", <Play className="size-3.5" />)}
      {button("restart", "Restart", <RotateCw className="size-3.5" />)}
      {button("stop", "Stop", <Square className="size-3" />)}
      {meta.data?.snapshots && button("snapshot", "Snapshot", <Camera className="size-3.5" />)}
      {/* One at a time: the form it opens is filled in from that one server. */}
      {/* A copy is made through a snapshot, so only where the panel can take them, as on the server's own page. */}
      {canAdmin && chosen.length === 1 && meta.data?.snapshots && (
        <Button size="sm" icon={<Copy className="size-3.5" />} disabled={running !== null} onClick={() => navigate(newFrom(org, { kind: "server", name: chosen[0].name }))}>
          Duplicate
        </Button>
      )}
      {canAdmin && (
        <Button size="sm" variant="danger" icon={<Trash2 className="size-3.5" />} disabled={running !== null} onClick={() => setDeleting(true)}>
          Delete
        </Button>
      )}
      <Confirm
        open={deleting}
        onOpenChange={(open) => running === null && setDeleting(open)}
        title={`Delete ${plural(chosen.length, "server")}?`}
        description={
          <>
            <span className="font-medium text-fg">{chosen.map((s) => s.name).join(", ")}</span>.{" "}
            {keeps
              ? "A final snapshot of each is taken, so you can bring them back from Backups."
              : "Their worlds and files are deleted. This cannot be undone."}
          </>
        }
        action={running === "delete" ? (keeps ? "Taking snapshots" : "Deleting") : `Delete ${plural(chosen.length, "server")}`}
        typeToConfirm={`delete ${plural(chosen.length, "server")}`}
        loading={running === "delete"}
        onConfirm={() => run("delete")}
      >
        {meta.data?.snapshots && <Toggle checked={finalSnapshot} onChange={setFinalSnapshot} disabled={running !== null} label="Take a final snapshot of each" />}
      </Confirm>
    </>
  );
}

export function Servers() {
  const { org = "" } = useParams();
  const membership = useOrg();
  const servers = useServers(org);
  const policy = useBackupPolicy(org);
  const canCreate = atLeast(membership?.role, "admin");
  const canOperate = atLeast(membership?.role, "operator");
  const people = usePresence(org);
  const me = useMe().data?.user.id;
  const list = useList(servers.data ?? [], serverList);
  const { shown } = list;
  // Only what is shown can be ticked: a search hides none of what is acted on.
  const selection = useSelection(shown.map((s) => s.name), org);
  const chosen = servers.data?.filter((s) => selection.has(s.name)) ?? [];

  const newButton = canCreate && (
    <Link to="new" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-accent px-3 text-[13px] font-medium text-accent-ink hover:bg-accent-strong">
      <Plus className="size-4" />
      New server
    </Link>
  );

  return (
    <>
      <PageHeader title="Servers" description={membership?.name} actions={newButton} />
      <SetupSteps />
      {servers.isPending ? (
        <Loading />
      ) : servers.isError ? (
        <Empty title="Could not load servers">{servers.error.message}</Empty>
      ) : servers.data.length === 0 ? (
        <Empty title="No servers yet" action={newButton}>
          {canCreate ? "Create one from a game version or a modpack." : "An admin of this organization can create one."}
        </Empty>
      ) : (
        // Room for the bar that the selection brings up, so it covers nothing.
        // On a narrow screen its buttons wrap onto a second row.
        <div className="flex flex-col gap-3">
        <ListBar list={list} label="Search servers" />
        {shown.length === 0 ? (
          <p className="rounded-lg border border-line bg-surface px-4 py-8 text-center text-[13px] text-muted">No servers match.</p>
        ) : (
        <div className={`overflow-hidden rounded-lg border border-line bg-surface ${table}`}>
          <div className={`${columns} label-mono relative hidden h-9 border-b border-line ${canOperate ? "pl-10" : ""}`}>
            {canOperate && (
              <label className="absolute inset-y-0 left-0 flex w-10 cursor-pointer items-center justify-center">
                <RowCheckbox checked={selection.all} partial={selection.some} quiet={selection.count === 0} label="Select every server" onChange={selection.toggleAll} />
              </label>
            )}
            <span data-col="server" className="truncate">Server</span>
            <span data-col="software" className="truncate">Software</span>
            <span data-col="players" className="truncate">Players</span>
            <span data-col="address" className="truncate">Address</span>
            <span data-col="actions" />
          </div>
          <ul className={shared}>
            {shown.map((s) => (
              <li key={s.name} className={`${shared} group relative border-b border-line last:border-b-0 ${selection.has(s.name) ? "bg-accent-wash" : ""}`}>
                {canOperate && (
                  <label className="absolute inset-y-0 left-0 z-10 flex w-10 cursor-pointer items-center justify-center">
                    <RowCheckbox checked={selection.has(s.name)} quiet={selection.count === 0} label={`Select ${s.name}`} onChange={(range) => selection.toggle(s.name, range)} />
                  </label>
                )}
                <Link
                  to={`s/${s.name}`}
                  className={`${columns} grid min-h-14 py-2.5 text-[13px] transition-colors hover:bg-raised max-md:grid-cols-[minmax(0,1fr)_auto] ${canOperate ? "pl-10" : ""}`}
                >
                  <span data-col="server" className="flex min-w-0 items-center gap-3">
                    <LinkStatusDot phase={s.status.phase} />
                    <Picture name={displayName(s)} url={serverIcon(s)} size={32} retryKey={`${s.status.phase}|${s.status.message ?? ""}`} />
                    <span className="min-w-0">
                      <span className="flex min-w-0 items-center gap-2">
                        {/* A long one goes onto a second line before it is cut short. */}
                        <span className="line-clamp-2 min-w-0 font-medium break-words" title={displayName(s)}>
                          {displayName(s)}
                        </span>
                        <Faces people={others(people, me, s.name)} label="On this server now" size={18} ring="ring-surface" />
                      </span>
                      <span className="block truncate text-xs text-muted">
                        {phaseWords[s.status.phase ?? "Stopped"]}
                        {s.status.pendingRestart && <span className="text-warn"> · restart to apply changes</span>}
                        <BackupMark server={s} scheduled={!!policy.data && scheduleOf(policy.data, s.spec.backups).enabled} />
                      </span>
                      {s.notes && (
                        <span className="block truncate text-xs text-faint" title={s.notes}>
                          {s.notes}
                        </span>
                      )}
                    </span>
                  </span>
                  <span data-col="software" className="flex min-w-0 items-center gap-2 text-muted max-md:hidden" title={describeSoftware(s)}>
                    <SoftwareLogo loader={s.spec.modpack ? s.spec.modpack.loader : s.spec.loader} size={16} />
                    <span className="truncate">{describeSoftware(s)}</span>
                  </span>
                  <span data-col="players" className="whitespace-nowrap max-md:hidden">
                    <Players server={s} />
                  </span>
                  <span data-col="address" className="min-w-0 max-md:hidden">
                    {s.status.address ? <CopyText value={s.status.address} className="text-muted" whole /> : <span className="whitespace-nowrap text-faint">No address</span>}
                  </span>
                  <span data-col="actions" className="flex justify-end">
                    {canOperate && <ServerActions server={s} compact />}
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
        )}
        </div>
      )}
      <SelectionBar count={selection.count} noun="server" onClear={selection.clear}>
        <BulkActions org={org} chosen={chosen} canAdmin={canCreate} onDone={selection.keep} />
      </SelectionBar>
    </>
  );
}
