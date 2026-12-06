import { useQueryClient } from "@tanstack/react-query";
import { Archive, ArchiveRestore } from "lucide-react";
import { useCallback, useState } from "react";
import { useSearchParams } from "react-router";
import { api, ApiError, atLeast, serverPath, type Operation, type Server, type Snapshot } from "../lib/api";
import { bytes } from "../lib/format";
import { applyServer, keys, useMeta, useServerSnapshots } from "../lib/queries";
import { toast } from "../lib/toast";
import { useOrg } from "./Shell";
import { Button, Confirm, Toggle } from "./ui";

const when = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });

/** Asks, then archives a server: kept as it is, or with only its snapshots. */
export function ArchiveDialog({ server, open, onOpenChange }: { server: Server; open: boolean; onOpenChange: (open: boolean) => void }) {
  const qc = useQueryClient();
  const snapshots = !!useMeta().data?.snapshots;
  const [free, setFree] = useState(false);
  const [sending, setSending] = useState(false);
  const archive = async () => {
    setSending(true);
    try {
      await api.post<Operation>(`${serverPath(server.org, server.name)}/archive`, { free: snapshots && free });
      await qc.invalidateQueries({ queryKey: keys.running(server.org, server.name) });
      onOpenChange(false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Something went wrong.");
    } finally {
      setSending(false);
    }
  };
  return (
    <Confirm
      open={open}
      onOpenChange={(o) => !sending && onOpenChange(o)}
      title={`Archive ${server.name}?`}
      description={`It stops, and can't be started or woken by joining until it is unarchived. Its address, settings and snapshots stay.${snapshots ? " A snapshot is taken first." : ""}`}
      action="Archive"
      loading={sending}
      onConfirm={() => void archive()}
    >
      {snapshots && (
        <Toggle
          checked={free}
          onChange={setFree}
          disabled={sending}
          label="Archive and free space"
          hint={free ? "Its files are removed; only its snapshots are kept. Unarchiving puts back its newest snapshot, which takes a few minutes." : "Its files are kept. Unarchiving takes a moment."}
        />
      )}
    </Confirm>
  );
}

/** The snapshot a server whose space was freed comes back from: its newest. */
const newestOf = (list: Snapshot[] | undefined, server: string) => list?.filter((s) => s.server === server).sort((a, b) => Date.parse(b.time) - Date.parse(a.time))[0];

/** Asks, then brings an archived server back, saying from what. */
export function UnarchiveDialog({ server, open, onOpenChange }: { server: Server; open: boolean; onOpenChange: (open: boolean) => void }) {
  const qc = useQueryClient();
  const freed = server.archived === "freed";
  const snapshots = useServerSnapshots(server.org, server.name, open && freed);
  const newest = newestOf(snapshots.data?.snapshots, server.name);
  const [sending, setSending] = useState(false);
  const unarchive = async () => {
    setSending(true);
    try {
      if (freed) {
        await api.post<Operation>(`${serverPath(server.org, server.name)}/unarchive`, { snapshot: newest?.id });
        await qc.invalidateQueries({ queryKey: keys.running(server.org, server.name) });
      } else {
        applyServer(qc, await api.post<Server>(`${serverPath(server.org, server.name)}/unarchive`));
      }
      onOpenChange(false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Something went wrong.");
    } finally {
      setSending(false);
    }
  };
  const description = !freed ? (
    "It comes back stopped, with its files as they were. This takes a moment."
  ) : snapshots.isPending ? (
    "Looking for its newest snapshot…"
  ) : newest ? (
    <>
      Its files come back from its newest snapshot, from <span className="font-medium text-fg">{when(newest.time)}</span> ({bytes(newest.size)}). It comes back stopped. This takes a few minutes.
    </>
  ) : (
    "It has no snapshot to come back from."
  );
  return (
    <Confirm
      open={open}
      onOpenChange={(o) => !sending && onOpenChange(o)}
      title={`Unarchive ${server.name}?`}
      description={description}
      action={freed && newest ? "Unarchive from this snapshot" : "Unarchive"}
      loading={sending || (freed && snapshots.isPending)}
      onConfirm={() => (!freed || newest) && void unarchive()}
    />
  );
}

/** What an archived server offers in place of Start: to unarchive it, for admins. */
export function UnarchiveButton({ server, compact }: { server: Server; compact?: boolean }) {
  const role = useOrg()?.role;
  const [open, setOpen] = useState(false);
  if (!atLeast(role, "admin")) return null;
  return (
    <>
      <Button
        size={compact ? "sm" : "md"}
        icon={<ArchiveRestore className="size-3.5" />}
        onClick={(e) => {
          // Rows that hold it are links.
          e.preventDefault();
          e.stopPropagation();
          setOpen(true);
        }}
      >
        Unarchive
      </Button>
      {/* What is clicked in it reaches the row's link through its portal, and goes no further. */}
      <span className="contents" onClick={(e) => e.stopPropagation()}>
        <UnarchiveDialog server={server} open={open} onOpenChange={setOpen} />
      </span>
    </>
  );
}

/** Whether a list shows what is archived instead of the rest, kept in the address. */
export function useArchivedView(): [boolean, (on: boolean) => void] {
  const [params, setParams] = useSearchParams();
  const set = useCallback(
    (on: boolean) =>
      setParams(
        (now) => {
          const p = new URLSearchParams(now);
          if (on) p.set("archived", "1");
          else p.delete("archived");
          return p;
        },
        { replace: true },
      ),
    [setParams],
  );
  return [params.get("archived") === "1", set];
}

/** Switches a list between what is in use and what is archived. Shown once something is archived. */
export function ArchivedSwitch({ on, count, onChange }: { on: boolean; count: number; onChange: (on: boolean) => void }) {
  if (!on && count === 0) return null;
  return (
    <Button icon={<Archive className="size-4" />} aria-pressed={on} className={on ? "border-accent text-fg" : undefined} onClick={() => onChange(!on)}>
      Archived{count > 0 && <span className="text-muted">{count}</span>}
    </Button>
  );
}

/** Archives library worlds or templates, or takes them out of the archive, each on its own; says which failed. */
export async function archiveItems(org: string, kind: "world" | "template", items: { id: string; name: string }[], on: boolean) {
  const results = await Promise.allSettled(items.map((t) => api.patch(`/orgs/${org}/${kind}s/${t.id}`, { archived: on })));
  const failed = results.flatMap((r, i) => (r.status === "rejected" ? [`${items[i].name}: ${r.reason instanceof ApiError ? r.reason.message : "no answer"}`] : []));
  const done = items.length - failed.length;
  if (done > 0) toast.info(`${on ? "Archived" : "Unarchived"} ${done === 1 && items.length === 1 ? items[0].name : `${done} ${kind}${done === 1 ? "" : "s"}`}`);
  if (failed.length > 0) toast.error(failed.join(" "));
  return failed.length === 0;
}
