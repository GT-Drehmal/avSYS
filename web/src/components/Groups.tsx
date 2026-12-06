import { useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Folder, Pencil, Plus, Trash2 } from "lucide-react";
import { useCallback, useId, useMemo, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router";
import { api, ApiError, serverPath, type Group, type SnapshotColor } from "../lib/api";
import type { ListFilter } from "../lib/list";
import { accents } from "../lib/look";
import { keys, useGroups } from "../lib/queries";
import { toast } from "../lib/toast";
import { Choice, Swatch } from "./Look";
import { Button, Confirm, cx, Field, Input, Menu, MenuContent, MenuItem, MenuRadio, MenuRadioGroup, MenuSeparator, MenuSub, MenuSubContent, MenuSubTrigger, MenuTrigger, Modal, Notice, RowCheckbox, Select } from "./ui";

/** What a thing in no group is filtered by, in the page's address. */
export const noGroup = "none";

/** The most a group's name may be, as the panel takes it. */
const maxName = 40;

/** What can be put in a group. */
export type GroupKind = "server" | "world" | "template";

const nouns: Record<GroupKind, string> = { server: "server", world: "world", template: "template" };

/** A group's dot: its colour, or a ring for one without. */
export function GroupSwatch({ group, className }: { group?: Group | null; className?: string }) {
  if (group?.color) return <Swatch accent={group.color} className={cx("size-2.5", className)} />;
  return <span aria-hidden className={cx("inline-block size-2.5 shrink-0 rounded-full border border-line-strong", className)} />;
}

/** A group's name with its dot, as a row shows what it is in. */
export function GroupTag({ group, className }: { group?: Group; className?: string }) {
  if (!group) return null;
  return (
    <span className={cx("inline-flex max-w-40 min-w-0 items-center gap-1 text-xs text-muted", className)} title={`In ${group.name}`}>
      <GroupSwatch group={group} />
      <span className="truncate">{group.name}</span>
    </span>
  );
}

/** An organization's groups, and each by its ID. */
export function useGroupList(org: string) {
  const groups = useGroups(org);
  const list = groups.data ?? [];
  const byId = useMemo(() => new Map(list.map((g) => [g.id, g])), [list]);
  return { list, byId, loaded: !!groups.data };
}

/** The filter of a list by group. A thing in a group that has gone since is in none. */
export function groupFilter<T>(groups: Group[], of: (item: T) => string): ListFilter<T> {
  const known = new Set(groups.map((g) => g.id));
  const names = new Map(groups.map((g) => [g.id, g.name]));
  return {
    key: "group",
    label: "Group",
    values: (item) => [known.has(of(item)) ? of(item) : noGroup],
    name: (value) => (value === noGroup ? "No group" : (names.get(value) ?? "A deleted group")),
    order: [...groups.map((g) => g.id), noGroup],
  };
}

/** Part of a list: the things in one group, or in none. */
export interface GroupSection<T> {
  group: Group | null;
  key: string;
  items: T[];
}

/**
 * Whether a list is shown in its groups, kept in the page's address as the
 * list's search and filters are, and which of its groups are folded away,
 * kept in this browser.
 */
export function useSections<T>(org: string, list: string, items: T[], groups: Group[], of: (item: T) => string) {
  const [params, setParams] = useSearchParams();
  const on = params.get("groups") !== "off";
  const toggle = useCallback(
    () =>
      setParams(
        (now) => {
          const p = new URLSearchParams(now);
          if (p.get("groups") === "off") p.delete("groups");
          else p.set("groups", "off");
          return p;
        },
        { replace: true },
      ),
    [setParams],
  );
  const store = `avsys.folded.${org}.${list}`;
  const [folded, setFolded] = useState<ReadonlySet<string>>(() => {
    try {
      return new Set(JSON.parse(localStorage.getItem(store) ?? "[]") as string[]);
    } catch {
      return new Set();
    }
  });
  const fold = useCallback(
    (key: string) =>
      setFolded((now) => {
        const next = new Set(now);
        if (!next.delete(key)) next.add(key);
        try {
          localStorage.setItem(store, JSON.stringify([...next]));
        } catch {
          // Kept for this visit only.
        }
        return next;
      }),
    [store],
  );
  // In order of their groups' names, those in none last, and each in the order the list has.
  const sections: GroupSection<T>[] = [];
  const known = new Map(groups.map((g) => [g.id, g]));
  for (const g of groups) {
    const inIt = items.filter((item) => of(item) === g.id);
    if (inIt.length > 0) sections.push({ group: g, key: g.id, items: inIt });
  }
  const loose = items.filter((item) => !known.has(of(item)));
  if (loose.length > 0) sections.push({ group: null, key: noGroup, items: loose });
  // Sections only where some of what is shown is in a group.
  const shown = on && groups.length > 0 && sections.some((s) => s.group);
  return { on, toggle, available: groups.length > 0, shown, sections, folded: (key: string) => folded.has(key), fold };
}

/**
 * The heading of a group's part of a list: it folds the part away, and with
 * a selection, ticks all of it.
 */
export function SectionHeading({
  group,
  count,
  folded,
  onFold,
  select,
  onEdit,
  className,
}: {
  group: Group | null;
  count: number;
  folded: boolean;
  onFold: () => void;
  /** For an admin: the group's dialog, to rename, recolour or delete it. */
  onEdit?: () => void;
  /** Its things' ticks, where they can be ticked. */
  select?: { all: boolean; some: boolean; quiet: boolean; toggle: () => void };
  className?: string;
}) {
  const name = group?.name ?? "No group";
  return (
    <div className={cx("group flex h-9 items-center gap-3 border-b border-line bg-raised/60 px-4 text-xs", className)}>
      {select && <RowCheckbox checked={select.all} partial={select.some} quiet={select.quiet} label={`Select every one in ${name}`} onChange={select.toggle} />}
      <button type="button" onClick={onFold} aria-expanded={!folded} className="flex min-w-0 items-center gap-2 text-left font-medium text-fg hover:text-accent">
        {folded ? <ChevronRight className="size-3.5 shrink-0 text-muted" /> : <ChevronDown className="size-3.5 shrink-0 text-muted" />}
        <GroupSwatch group={group} />
        <span className="truncate">{name}</span>
        <span className="font-mono text-muted tabular-nums">{count}</span>
      </button>
      {group && onEdit && (
        // Faint on a touch screen; where there is a pointer, there on hover or focus.
        <button
          type="button"
          onClick={onEdit}
          aria-label={`Edit ${name}`}
          title={`Edit ${name}`}
          className="-ml-1.5 grid size-6 shrink-0 place-items-center rounded-sm text-muted opacity-60 hover:bg-raised hover:text-fg focus-visible:opacity-100 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:focus-visible:opacity-100"
        >
          <Pencil className="size-3" />
        </button>
      )}
      {/* The rest of the heading folds it too. */}
      <div aria-hidden onClick={onFold} className="h-full min-w-0 flex-1 cursor-pointer" />
    </div>
  );
}

/** Puts things in a group, or in none, one request each. Says what failed. */
export async function moveToGroup(org: string, kind: GroupKind, ids: { id: string; name: string }[], group: Group | null) {
  const path = (id: string) => (kind === "server" ? serverPath(org, id) : `/orgs/${org}/${kind}s/${id}`);
  const results = await Promise.allSettled(ids.map((t) => api.patch(path(t.id), { group: group?.id ?? "" })));
  const failed = results.flatMap((r, i) => (r.status === "rejected" ? [`${ids[i].name}: ${r.reason instanceof ApiError ? r.reason.message : "no answer"}`] : []));
  const moved = ids.length - failed.length;
  const noun = `${nouns[kind]}${moved === 1 ? "" : "s"}`;
  if (moved > 0 && ids.length > 1) toast.info(group ? `Moved ${moved} ${noun} to ${group.name}` : `Took ${moved} ${noun} out of their groups`);
  if (failed.length > 0) toast.error(failed.join(" "));
  return failed.length === 0;
}

/** What a group dialog is opened for: a new group, or one to change. */
type Editing = { group: Group | null; then?: (made: Group) => void };

/**
 * Makes a group, or changes one: its name and colour. Rendered by the page,
 * outside any menu that opens it.
 */
export function useGroupDialog(org: string) {
  const [editing, setEditing] = useState<Editing | null>(null);
  const open = useCallback((group: Group | null, then?: (made: Group) => void) => setEditing({ group, then }), []);
  const dialog = editing && <GroupDialog key={editing.group?.id ?? "new"} org={org} group={editing.group} onDone={(made) => {
    setEditing(null);
    if (made) editing.then?.(made);
  }} />;
  return { open, dialog };
}

function GroupDialog({ org, group, onDone }: { org: string; group: Group | null; onDone: (made: Group | null) => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState(group?.name ?? "");
  const [color, setColor] = useState<SnapshotColor | "">(group?.color ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const colorLabel = useId();
  const [deleting, setDeleting] = useState(false);
  const remove = async () => {
    if (!group) return;
    setBusy(true);
    try {
      await api.del(`/orgs/${org}/groups/${group.id}`);
      await Promise.all([keys.groups(org), keys.servers(org), keys.worlds(org), keys.templates(org)].map((queryKey) => qc.invalidateQueries({ queryKey })));
      setDeleting(false);
      onDone(null);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "Could not delete the group.");
    } finally {
      setBusy(false);
    }
  };
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      const body = { name: name.trim(), color };
      const made = group ? await api.patch<Group>(`/orgs/${org}/groups/${group.id}`, body) : await api.post<Group>(`/orgs/${org}/groups`, body);
      await qc.invalidateQueries({ queryKey: keys.groups(org) });
      onDone(made);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save the group.");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open onOpenChange={(o) => !o && !busy && onDone(null)} title={group ? `Edit ${group.name}` : "New group"}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          // Opened from within another form, as React sees it: that one is not sent with it.
          e.stopPropagation();
          void save();
        }}
      >
        <Field label="Name" missing="Give it a name.">
          {(id) => <Input id={id} required autoFocus maxLength={maxName} value={name} onChange={(e) => setName(e.target.value)} placeholder="Events" />}
        </Field>
        <div className="flex flex-col gap-1.5">
          <span id={colorLabel} className="text-[13px] font-medium">
            Colour
          </span>
          <div role="radiogroup" aria-labelledby={colorLabel} className="flex flex-wrap gap-2">
            <Choice checked={color === ""} onPick={() => setColor("")}>
              None
            </Choice>
            {accents.map((a) => (
              <Choice key={a.id} checked={color === a.id} onPick={() => setColor(a.id)}>
                <Swatch accent={a.id} />
                {a.name}
              </Choice>
            ))}
          </div>
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex gap-2">
          {group && (
            <Button variant="danger" icon={<Trash2 className="size-4" />} onClick={() => setDeleting(true)} disabled={busy}>
              Delete
            </Button>
          )}
          <span className="flex-1" />
          <Button onClick={() => onDone(null)} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" loading={busy}>
            {group ? "Save" : "Make group"}
          </Button>
        </div>
      </form>
      {group && (
        <Confirm
          open={deleting}
          onOpenChange={(o) => !o && !busy && setDeleting(false)}
          title={`Delete ${group.name}?`}
          description="What is in it stays, in no group."
          action="Delete group"
          loading={busy}
          onConfirm={() => void remove()}
        />
      )}
    </Modal>
  );
}

/** The groups to pick from, in a menu: none, each group, and for admins a new one. */
function GroupChoices({ groups, current, onPick, onNew }: { groups: Group[]; current: string | null; onPick: (group: Group | null) => void; onNew?: () => void }) {
  return (
    <>
      <MenuRadioGroup value={current ?? "\u0000"} onValueChange={(id) => onPick(groups.find((g) => g.id === id) ?? null)}>
        <MenuRadio value="">No group</MenuRadio>
        {groups.map((g) => (
          <MenuRadio key={g.id} value={g.id}>
            <GroupSwatch group={g} />
            <span className="truncate">{g.name}</span>
          </MenuRadio>
        ))}
      </MenuRadioGroup>
      {onNew && (
        <>
          <MenuSeparator />
          <MenuItem icon={<Plus />} onSelect={onNew}>
            New group
          </MenuItem>
        </>
      )}
    </>
  );
}

/** "Group", in a row's menu: which group the thing is in, to move it to another. */
export function GroupSubmenu({ groups, current, onPick, onNew }: { groups: Group[]; current: string; onPick: (group: Group | null) => void; onNew?: () => void }) {
  const now = groups.find((g) => g.id === current);
  return (
    <MenuSub>
      <MenuSubTrigger icon={<Folder />} value={now?.name}>
        Group
      </MenuSubTrigger>
      <MenuSubContent>
        <GroupChoices groups={groups} current={now ? now.id : ""} onPick={onPick} onNew={onNew} />
      </MenuSubContent>
    </MenuSub>
  );
}

/** "Group", in a selection's bar: moves everything selected to one group. */
export function GroupButton({ groups, chosen, onPick, onNew, busy }: { groups: Group[]; chosen: string[]; onPick: (group: Group | null) => void; onNew?: () => void; busy?: boolean }) {
  const known = new Set(groups.map((g) => g.id));
  const all = new Set(chosen.map((id) => (known.has(id) ? id : "")));
  return (
    <Menu>
      <MenuTrigger asChild>
        <Button size="sm" icon={<Folder className="size-3.5" />} loading={busy}>
          Group
        </Button>
      </MenuTrigger>
      <MenuContent align="start">
        <GroupChoices groups={groups} current={all.size === 1 ? [...all][0] : null} onPick={onPick} onNew={onNew} />
      </MenuContent>
    </Menu>
  );
}

/** Which group something is in, as a form asks it. Admins can make a new one from here. */
export function GroupField({ org, value, onChange, canManage, hint }: { org: string; value: string; onChange: (group: string) => void; canManage: boolean; hint?: ReactNode }) {
  const { list, byId } = useGroupList(org);
  const dialog = useGroupDialog(org);
  // One that has gone since is none.
  const current = byId.has(value) ? value : "";
  if (list.length === 0 && !canManage) return null;
  return (
    <Field label="Group" hint={hint}>
      {(id) => (
        <div className="flex items-center gap-2">
          <Select id={id} value={current} onChange={(e) => onChange(e.target.value)} className="min-w-0 flex-1 sm:max-w-64">
            <option value="">No group</option>
            {list.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </Select>
          {canManage && (
            <Button icon={<Plus className="size-4" />} onClick={() => dialog.open(null, (made) => onChange(made.id))}>
              New group
            </Button>
          )}
          {dialog.dialog}
        </div>
      )}
    </Field>
  );
}

/** An organization's groups, for its admins to make, rename, colour and delete. */
export function ManageGroups({ org }: { org: string }) {
  const qc = useQueryClient();
  const { list, loaded } = useGroupList(org);
  const dialog = useGroupDialog(org);
  const [deleting, setDeleting] = useState<Group | null>(null);
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    if (!deleting) return;
    setBusy(true);
    try {
      await api.del(`/orgs/${org}/groups/${deleting.id}`);
      await Promise.all([keys.groups(org), keys.servers(org), keys.worlds(org), keys.templates(org)].map((queryKey) => qc.invalidateQueries({ queryKey })));
      setDeleting(null);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "Could not delete the group.");
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="flex flex-col gap-3">
      {loaded && list.length > 0 && (
        <ul className="overflow-hidden rounded-lg border border-line bg-surface" aria-label="Groups">
          {list.map((g) => (
            <li key={g.id} className="flex items-center gap-3 border-b border-line px-4 py-2 last:border-b-0" aria-label={g.name}>
              <GroupSwatch group={g} />
              <span className="min-w-0 flex-1 truncate text-[13px]">{g.name}</span>
              <Button size="sm" variant="ghost" icon={<Pencil className="size-3.5" />} aria-label={`Edit ${g.name}`} onClick={() => dialog.open(g)} />
              <Button size="sm" variant="ghost" icon={<Trash2 className="size-3.5" />} aria-label={`Delete ${g.name}`} onClick={() => setDeleting(g)} />
            </li>
          ))}
        </ul>
      )}
      <div>
        <Button icon={<Plus className="size-4" />} onClick={() => dialog.open(null)}>
          New group
        </Button>
      </div>
      {dialog.dialog}
      <Confirm
        open={!!deleting}
        onOpenChange={(o) => !o && !busy && setDeleting(null)}
        title={deleting ? `Delete ${deleting.name}?` : ""}
        description="What is in it stays, in no group."
        action="Delete group"
        loading={busy}
        onConfirm={() => void remove()}
      />
    </div>
  );
}

/**
 * The rows of a list of worlds or templates: in their groups' parts, each
 * with its heading, where the list is shown so, or all in one.
 */
export function GroupedRows<T>({
  label,
  sections,
  items,
  row,
  idOf,
  selection,
  onEdit,
}: {
  label: string;
  sections: ReturnType<typeof useSections<T>>;
  /** What is shown, where the list is not in its groups. */
  items: T[];
  row: (item: T) => ReactNode;
  idOf: (item: T) => string;
  /** The list's ticks, where its rows can be ticked. */
  selection?: { has: (id: string) => boolean; count: number; toggleSome: (ids: string[]) => void };
  /** For an admin: a group's dialog, from its heading. */
  onEdit?: (group: Group) => void;
}) {
  const rows = "flex flex-col divide-y divide-line";
  if (!sections.shown) {
    return (
      <ul className={rows} aria-label={label}>
        {items.map(row)}
      </ul>
    );
  }
  return (
    <div aria-label={label} role="group">
      {sections.sections.map((part) => {
        const folded = sections.folded(part.key);
        const ids = part.items.map(idOf);
        const ticked = selection ? ids.filter((id) => selection.has(id)).length : 0;
        return (
          <section key={part.key} aria-label={part.group?.name ?? "No group"} className="border-b border-line last:border-b-0">
            <SectionHeading
              group={part.group}
              count={part.items.length}
              folded={folded}
              onFold={() => sections.fold(part.key)}
              onEdit={onEdit && part.group ? () => part.group && onEdit(part.group) : undefined}
              select={selection ? { all: ticked === ids.length, some: ticked > 0, quiet: selection.count === 0, toggle: () => selection.toggleSome(ids) } : undefined}
              className={folded ? "border-b-0" : ""}
            />
            {!folded && <ul className={rows}>{part.items.map(row)}</ul>}
          </section>
        );
      })}
    </div>
  );
}
