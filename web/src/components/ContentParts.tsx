import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, GripVertical, Plus, X } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, ApiError, serverPath, type CatalogSource, type ContentPlan, type ModrinthVersion, type PlannedEntry, type Server, type StackedPack } from "../lib/api";
import { fetchVersions, sourceNames, versionsKey } from "../lib/catalog";
import { ago, bytes } from "../lib/format";
import type { PackFile } from "../lib/mrpack";
import { applyServer, type useUpdateServer } from "../lib/queries";
import { toast } from "../lib/toast";
import { packOfVersion, ProjectLink, stackedTitle } from "./Content";
import { usePackFiles } from "./Modpack";
import { ProjectIcon } from "./ModrinthSearch";
import { Button, Chip, Confirm, cx, Modal, Spinner } from "./ui";

// What a server's Content page and the form for making a server both show
// content with.

interface VersionDialogProps {
  /** Where the project is: Modrinth unless said. */
  source?: CatalogSource;
  title: string;
  project: string;
  current?: string;
  filters: { loader?: string; gameVersion?: string };
  onPick: (version: ModrinthVersion | null) => void;
  onClose: () => void;
}

export function VersionDialog({ source = "modrinth", title, project, current, filters, onPick, onClose }: VersionDialogProps) {
  const versions = useQuery({
    queryKey: versionsKey(source, project, filters),
    queryFn: () => fetchVersions(source, project, filters),
    staleTime: 5 * 60_000,
  });
  const row = "flex w-full items-center gap-3 rounded-md px-2 py-2 text-left text-[13px] hover:bg-raised";
  return (
    <Modal open onOpenChange={onClose} title={title} description="Stays on this version until you change it.">
      <ul className="-mx-2 flex flex-col">
        <li>
          <button className={row} onClick={() => onPick(null)}>
            <span className="min-w-0 flex-1">
              <span className="block font-medium">Update to the best fit</span>
              <span className="block text-xs text-muted">The newest release that fits this server.</span>
            </span>
          </button>
        </li>
        {versions.isPending && (
          <li className="flex justify-center py-6">
            <Spinner />
          </li>
        )}
        {versions.isError && <li className="px-2 py-4 text-[13px] text-danger">{versions.error.message}</li>}
        {versions.data?.length === 0 && <li className="px-2 py-4 text-[13px] text-muted">No published version fits this server's loader and game version.</li>}
        {versions.data?.map((v) => (
          <li key={v.id}>
            <button className={row} onClick={() => onPick(v)}>
              <span className="min-w-0 flex-1">
                <span className="block truncate font-mono">{v.version_number}</span>
                <span className="block truncate text-xs text-muted">
                  {v.game_versions.slice(-3).join(", ")} · {ago(v.date_published)}
                </span>
              </span>
              {v.version_type !== "release" && <Chip>{v.version_type}</Chip>}
              {v.downloadable === false && <Chip className="border-warn/40 text-warn">upload by hand</Chip>}
              {current === v.id && <Chip className="border-accent/40 text-accent">current</Chip>}
            </button>
          </li>
        ))}
      </ul>
    </Modal>
  );
}

/**
 * The packs a server's pack is joined from, or will be, the top one first, as in the
 * game: where two change the same thing, the one higher up wins. Dragged, or
 * moved with their buttons, into another order. A move shows at once and is
 * saved behind it; those made while one is saved are saved together next.
 */
export function PackStack({
  stack,
  canEdit,
  busy,
  onOrder,
  note,
}: {
  stack: StackedPack[];
  canEdit: boolean;
  busy: boolean;
  onOrder: (order: string[]) => Promise<string[] | void>;
  /** Said of a pack after what it is, where there is more to say. */
  note?: (p: StackedPack) => string | undefined;
}) {
  const key = stack.map((p) => p.sha1).join(",");
  const [order, setOrder] = useState(() => (key ? key.split(",") : []));
  const saving = useRef(false);
  const wanted = useRef<string[] | null>(null);
  // The panel's order, gone back to if one is not saved.
  const panel = useRef(order);
  panel.current = key ? key.split(",") : [];
  useEffect(() => {
    if (!saving.current) setOrder(key ? key.split(",") : []);
  }, [key]);
  const save = async (next: string[]) => {
    wanted.current = next;
    if (saving.current) return;
    saving.current = true;
    try {
      let now: string[] | void = undefined;
      for (let o: string[] | null = next; o; o = wanted.current) {
        wanted.current = null;
        now = await onOrder(o);
      }
      if (now) setOrder(now);
    } catch {
      wanted.current = null;
      setOrder(panel.current);
    } finally {
      saving.current = false;
    }
  };

  // Rows slide from where they were to where they are now.
  const rows = useRef(new Map<string, HTMLLIElement>());
  const was = useRef<Map<string, number> | null>(null);
  const remember = () => {
    was.current = new Map([...rows.current].map(([sha, el]) => [sha, el.getBoundingClientRect().top]));
  };
  useLayoutEffect(() => {
    const tops = was.current;
    if (!tops) return;
    was.current = null;
    for (const [sha, el] of rows.current) {
      const by = (tops.get(sha) ?? 0) - el.getBoundingClientRect().top;
      if (!tops.has(sha) || Math.abs(by) < 0.5) continue;
      el.style.transition = "none";
      el.style.transform = `translateY(${by}px)`;
      el.getBoundingClientRect();
      el.style.transition = "transform 180ms ease";
      el.style.transform = "";
    }
  });
  const move = (next: string[]) => {
    remember();
    setOrder(next);
    void save(next);
  };
  const moveFrom = (from: number, to: number) => {
    const next = order.slice();
    const [moved] = next.splice(from, 1);
    next.splice(to, 0, moved);
    move(next);
  };

  // Dragged by the pointer: the row follows it, and the others make room.
  type Held = { from: number; y: number; tops: number[]; heights: number[]; dy: number; to: number; moved: boolean };
  const held = useRef<Held | null>(null);
  const [drag, setDrag] = useState<Held | null>(null);
  const canMove = canEdit && !busy;
  const grab = (e: React.PointerEvent<HTMLLIElement>, from: number) => {
    const target = e.target as HTMLElement;
    if (!canMove || e.button !== 0 || target.closest("button, a")) return;
    // A finger scrolls the page, but from the grip.
    if (e.pointerType !== "mouse" && !target.closest("[data-grip]")) return;
    const els = order.map((sha) => rows.current.get(sha));
    if (els.some((el) => !el)) return;
    // Not the start of a text selection, nor of the browser's own drag,
    // either of which takes the pointer away from the row.
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    held.current = { from, y: e.clientY, tops: els.map((el) => el?.offsetTop ?? 0), heights: els.map((el) => el?.offsetHeight ?? 0), dy: 0, to: from, moved: false };
  };
  const pull = (e: React.PointerEvent) => {
    const h = held.current;
    if (!h) return;
    const last = h.tops.length - 1;
    const dy = Math.min(Math.max(e.clientY - h.y, -h.tops[h.from]), h.tops[last] + h.heights[last] - h.tops[h.from] - h.heights[h.from]);
    if (!h.moved && Math.abs(dy) < 4) return;
    // It passes another once its edge is over that one's middle, so it can
    // reach either end of the list.
    const top = h.tops[h.from] + dy;
    const bottom = top + h.heights[h.from];
    const mids = h.tops.map((t, i) => t + h.heights[i] / 2);
    const to = h.from - mids.filter((m, i) => i < h.from && top < m).length + mids.filter((m, i) => i > h.from && bottom > m).length;
    held.current = { ...h, dy, to, moved: true };
    setDrag(held.current);
  };
  const drop = (keep: boolean) => {
    const h = held.current;
    held.current = null;
    if (!h?.moved) return;
    remember();
    setDrag(null);
    if (keep && h.to !== h.from) moveFrom(h.from, h.to);
  };
  const shift = (i: number) => {
    if (!drag) return undefined;
    if (i === drag.from) return drag.dy;
    if (drag.from < i && i <= drag.to) return -drag.heights[drag.from];
    if (drag.to <= i && i < drag.from) return drag.heights[drag.from];
    return 0;
  };

  const by = new Map(stack.map((p) => [p.sha1, p]));
  const titleOf = (sha?: string) => {
    const p = sha ? by.get(sha) : undefined;
    return p ? stackedTitle(p) : "another pack";
  };
  const shown = order.flatMap((sha) => by.get(sha) ?? []);
  return (
    <>
      <ol aria-label="Packs, the top one first" className="relative overflow-hidden rounded-lg border border-line bg-surface">
        {shown.map((p, i) => {
          const title = stackedTitle(p);
          const line = [p.project ? p.project.versionName : p.size ? bytes(p.size) : "", note?.(p), p.hidden ? `${p.hidden} ${p.hidden === 1 ? "file" : "files"} covered by ${titleOf(p.hiddenBy)}` : ""].filter(Boolean).join(" · ");
          const dy = shift(i);
          const lifted = drag?.from === i;
          return (
            <li
              key={p.sha1}
              ref={(el) => {
                if (el) rows.current.set(p.sha1, el);
                else rows.current.delete(p.sha1);
              }}
              onPointerDown={(e) => grab(e, i)}
              onPointerMove={pull}
              onPointerUp={() => drop(true)}
              onPointerCancel={() => drop(false)}
              // Should the row lose the pointer some other way, it is let go
              // where it is, not left held.
              onLostPointerCapture={() => drop(true)}
              style={dy === undefined ? undefined : { transform: `translateY(${dy}px)`, transition: lifted ? "none" : "transform 150ms ease" }}
              className={cx(
                "relative flex items-center gap-3 border-b border-line bg-surface px-3 py-2.5 last:border-b-0",
                canMove && "select-none",
                lifted && "z-10 cursor-grabbing rounded-md shadow-lg ring-1 ring-line",
              )}
            >
              {canEdit && (
                <span data-grip className={cx("-m-1 touch-none p-1", canMove && !lifted && "cursor-grab")}>
                  <GripVertical aria-hidden className="size-4 shrink-0 text-faint" />
                </span>
              )}
              <ProjectIcon url={p.project?.iconUrl} size={32} kind="resourcepack" name={title} />
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 truncate text-[13px] font-medium">
                  {title}
                  {p.project && <ProjectLink source={p.project.source} project={p.project.id} kind="resourcepack" />}
                </p>
                {line && <p className="truncate text-xs text-faint">{line}</p>}
              </div>
              {canEdit && (
                <div className="flex shrink-0 items-center">
                  <Button size="sm" variant="ghost" icon={<ArrowUp className="size-4" />} aria-label={`Move ${title} up`} disabled={!canMove || i === 0} onClick={() => moveFrom(i, i - 1)} />
                  <Button size="sm" variant="ghost" icon={<ArrowDown className="size-4" />} aria-label={`Move ${title} down`} disabled={!canMove || i === shown.length - 1} onClick={() => moveFrom(i, i + 1)} />
                  <Button size="sm" variant="ghost" icon={<X className="size-4" />} aria-label={`Remove ${title}`} disabled={!canMove} onClick={() => move(order.filter((sha) => sha !== p.sha1))} />
                </div>
              )}
            </li>
          );
        })}
      </ol>
      {shown.length > 1 && <p className="px-1 text-xs text-muted">Joined into one pack. Where two change the same thing, the higher one wins.</p>}
    </>
  );
}

/** A kind of content's heading, with how many there are and a way to add one. Within a section of its own, it is a level down. */
export function SectionHead({ title, count, addLabel, onAdd, addDisabled, sub }: { title: string; count?: number; addLabel?: string; onAdd?: () => void; addDisabled?: boolean; sub?: boolean }) {
  const Heading = sub ? "h3" : "h2";
  return (
    <div className="flex min-h-8 items-center justify-between gap-3">
      <Heading className="text-[13px] font-medium">
        {title}
        {!!count && <span className="ml-1.5 font-normal text-muted">{count}</span>}
      </Heading>
      {onAdd && (
        <Button size="sm" icon={<Plus className="size-4" />} onClick={onAdd} disabled={addDisabled} aria-label={addLabel ?? `Add ${title.toLowerCase()}`}>
          Add
        </Button>
      )}
    </div>
  );
}

/** A section with nothing in it, in one line beside its Add. */
export function EmptySection({ text, addLabel, onAdd, addDisabled }: { text: string; addLabel: string; onAdd?: () => void; addDisabled?: boolean }) {
  return (
    <div className="flex min-h-8 items-center justify-between gap-3">
      <p className="text-[13px] text-muted">{text}</p>
      {onAdd && (
        <Button size="sm" icon={<Plus className="size-4" />} onClick={onAdd} disabled={addDisabled} aria-label={addLabel}>
          Add
        </Button>
      )}
    </div>
  );
}

/** What a file in a modpack is called: its project's name, or its file's. */
const packFileName = (f: PackFile) => f.title || f.name.replace(/\.(jar|zip)$/i, "");

/**
 * The resource packs a server's modpack lists from Modrinth, each to be made
 * the server's in one press, at the version the modpack lists; not one the
 * server has already. With one there, it goes on top, as one picked does.
 */
export function PackFromModpack({ server, update, disabled, onLooking }: { server: Server; update: ReturnType<typeof useUpdateServer>; disabled: boolean; onLooking: (looking: boolean) => void }) {
  const qc = useQueryClient();
  const files = usePackFiles(server);
  const rp = server.spec.resourcePack?.url ? server.spec.resourcePack : null;
  const has = new Set([rp?.project?.id, ...(rp?.stack ?? []).map((p) => p.project?.id)].filter(Boolean));
  const offered = files.filter((f) => f.path.startsWith("resourcepacks/") && f.project && f.version && !f.manual && !has.has(f.project) && !(f.slug && has.has(f.slug)));
  const take = async (f: PackFile) => {
    // One from CurseForge is named by its ID there, one from Modrinth by its slug.
    const source: CatalogSource = f.source ?? "modrinth";
    const project = { source, id: (source === "modrinth" && f.slug) || f.project || "", title: f.title, iconUrl: f.iconUrl };
    onLooking(true);
    try {
      const versions = await fetchVersions(source, project.id, { loader: "resourcepack" });
      const v = versions.find((v) => v.id === f.version);
      if (!v) throw new Error(`The pack's version of ${packFileName(f)} is no longer on ${sourceNames[source]}.`);
      const next = await packOfVersion(v, project);
      if (rp) applyServer(qc, await api.post<Server>(`${serverPath(server.org, server.name)}/resource-packs/url`, { url: next.url, sha1: next.sha1, project: next.project, formats: next.formats }));
      else await update.mutateAsync({ resourcePack: { ...next, enforce: false, prompt: "" } });
    } catch (err) {
      if (!(err instanceof ApiError)) toast.error(err instanceof Error ? err.message : "Something went wrong.");
    } finally {
      onLooking(false);
    }
  };
  return offered.map((f) => (
    <Button key={f.path} size="sm" disabled={disabled} onClick={() => take(f)} className="self-start">
      Use {packFileName(f)} from the pack
    </Button>
  ));
}

/** Whether a change does anything beyond what it asks, to be confirmed first. */
export const asksFirst = (plan: ContentPlan) => plan.adds.length + plan.changes.length + plan.removes.length > 0;

/**
 * A change that adds content, made once what else it does is confirmed:
 * what a dry run of the same request said. A change that does nothing
 * else is made at once. check throws what the dry run was refused with.
 */
export function useNeedsFirst() {
  const [asking, setAsking] = useState<{ title: string; plan: ContentPlan; go: () => void } | null>(null);
  const [checking, setChecking] = useState(false);
  const check = async (title: string, dry: () => Promise<ContentPlan>, go: () => void) => {
    setChecking(true);
    try {
      const plan = await dry();
      if (asksFirst(plan)) setAsking({ title, plan, go });
      else go();
    } finally {
      setChecking(false);
    }
  };
  const dialog = (
    <NeedsConfirm
      title={asking?.title ?? ""}
      plan={asking?.plan ?? null}
      onClose={() => setAsking(null)}
      onConfirm={() => {
        asking?.go();
        setAsking(null);
      }}
    />
  );
  return { check, checking, dialog };
}

/** What a change to content also does: "Also adds: X (needed by Y)". */
export function NeedsConfirm({
  title,
  plan,
  onConfirm,
  onClose,
  description = "Other content changes with it.",
  action = "Confirm",
  adds = "Also adds",
  loading,
}: {
  title: string;
  plan: ContentPlan | null;
  onConfirm: () => void;
  onClose: () => void;
  description?: string;
  action?: string;
  adds?: string;
  loading?: boolean;
}) {
  const named = (e: PlannedEntry) => `${e.title}${e.from ? ` ${e.from} → ${e.versionName || "newest"}` : ""}${e.neededBy?.length ? ` (needed by ${e.neededBy.join(", ")})` : ""}`;
  const parts: [string, PlannedEntry[]][] = plan
    ? [
        [adds, plan.adds],
        ["Also removes", plan.removes],
        ["Changes version", plan.changes],
        ["Already here", plan.has],
      ]
    : [];
  return (
    <Confirm open={!!plan} onOpenChange={(o) => !o && onClose()} title={title} description={description} action={action} safe loading={loading} onConfirm={onConfirm}>
      <div className="flex flex-col gap-3 text-[13px]">
        {parts.every(([, list]) => list.length === 0) && <p className="text-muted">Nothing to add.</p>}
        {parts
          .filter(([, list]) => list.length > 0)
          .map(([label, list]) => (
            <section key={label} aria-label={label}>
              <p className="font-medium">{label}</p>
              <ul className="text-muted">
                {list.map((e) => (
                  <li key={(e.project ?? "") + e.title}>{named(e)}</li>
                ))}
              </ul>
            </section>
          ))}
      </div>
    </Confirm>
  );
}
