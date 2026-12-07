import { useQueryClient } from "@tanstack/react-query";
import { Archive, ArchiveRestore, Copy, History, MoreHorizontal, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { ArchivedSwitch, archiveItems, useArchivedView } from "../components/Archive";
import { useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { ListBar } from "../components/ListBar";
import { GroupButton, groupFilter, GroupedRows, GroupSubmenu, GroupTag, moveToGroup, useGroupDialog, useGroupList, useSections } from "../components/Groups";
import { PictureZoom } from "../components/Picture";
import { SoftwareLogo } from "../components/SoftwareLogo";
import { SaveTemplate } from "../components/SaveTemplate";
import { useOrg } from "../components/Shell";
import { software } from "../components/Snapshots";
import { Button, Chip, Confirm, cx, Empty, Loading, Menu, MenuContent, MenuItem, MenuTrigger, Modal, Notice, PageHeader, RowCheckbox, SelectAllRow, SelectionBar, Spinner } from "../components/ui";
import { byCount, byText, byTime, type ListOptions, useList } from "../lib/list";
import { type Selection, useSelection } from "../lib/selection";
import { toast } from "../lib/toast";
import { api, ApiError, atLeast, qs, snapshotIcon, type Group, type Template } from "../lib/api";
import { ago, bytes, loaderNames } from "../lib/format";
import { newFrom } from "../lib/origin";
import { keys, useMeta, useServers, useTemplates } from "../lib/queries";
import { ready, templateSummary } from "../lib/templates";

const softwareOf = (t: Template) => {
  if (t.spec?.modpack) return "Modpack";
  const loader = t.spec?.loader ?? t.current?.loader;
  return loader ? (loaderNames[loader as keyof typeof loaderNames] ?? loader) : null;
};

/** The kind of server a template's servers run, for its logo. */
const templateLoader = (t: Template) => (t.settingsOnly ? (t.spec?.modpack ? t.spec.modpack.loader : t.spec?.loader) : t.current?.loader);

const kinds: Record<string, string> = { settings: "Settings only", files: "With files", world: "With its own world" };

const templateList: ListOptions<Template> = {
  said: (t) => [t.name, t.description, templateSummary(t)],
  then: byText((t) => t.name),
  // Newest first: the one just saved is the one looked for.
  sorts: [
    { key: "saved", label: "Last saved", compare: byTime((t) => t.current?.time ?? t.updatedAt) },
    { key: "name", label: "Name", compare: byText((t) => t.name) },
    { key: "size", label: "Size", compare: byCount((t) => t.current?.size) },
  ],
  filters: [
    { key: "kind", label: "Kind", values: (t) => [t.settingsOnly ? "settings" : "files", t.world === "own" && "world"], name: (kind) => kinds[kind] ?? kind, order: Object.keys(kinds) },
    { key: "software", label: "Software", values: (t) => [softwareOf(t)] },
  ],
};

/** An organization's templates: servers kept to make others from. */
export function Templates() {
  const { org = "" } = useParams();
  const membership = useOrg();
  const meta = useMeta().data;
  const templates = useTemplates(org);
  const servers = useServers(org);
  const navigate = useNavigate();
  const canAdmin = !!membership && atLeast(membership.role, "admin");
  const [updating, setUpdating] = useState<Template | null>(null);
  const [versions, setVersions] = useState<Template | null>(null);
  const [deleting, setDeleting] = useState<Template | null>(null);
  const groups = useGroupList(org);
  const groupDialog = useGroupDialog(org);
  const qc = useQueryClient();
  const options = useMemo(() => ({ ...templateList, filters: [...(templateList.filters ?? []), groupFilter<Template>(groups.list, (t) => t.group)] }), [groups.list]);
  // Archived ones are listed apart.
  const [archivedView, setArchivedView] = useArchivedView();
  const archivedCount = templates.data?.filter((t) => t.archivedAt).length ?? 0;
  const inView = useMemo(() => (templates.data ?? []).filter((t) => !!t.archivedAt === archivedView), [templates.data, archivedView]);
  const listed = useList(inView, options);
  const sections = useSections(org, "templates", listed.shown, groups.list, (t) => t.group);
  // In the order they are shown: each group's in turn where they are in groups.
  // Those in a folded group are still there to tick; only a search hides any.
  const shown = sections.shown ? sections.sections.flatMap((p) => p.items) : listed.shown;
  const shownIds = shown.map((t) => t.id);
  const [grouping, setGrouping] = useState(false);
  const move = async (chosen: Template[], to: Group | null) => {
    setGrouping(true);
    await moveToGroup(org, "template", chosen.map((t) => ({ id: t.id, name: t.name })), to);
    await qc.invalidateQueries({ queryKey: keys.templates(org) });
    setGrouping(false);
  };
  const archive = async (chosen: Template[], on: boolean) => {
    setGrouping(true);
    await archiveItems(org, "template", chosen.map((t) => ({ id: t.id, name: t.name })), on);
    await qc.invalidateQueries({ queryKey: keys.templates(org) });
    setGrouping(false);
  };
  // Several at once, as servers are: admins delete them.
  const selection = useSelection(canAdmin ? shownIds : [], org);

  const header = (
    <PageHeader
      title="Templates"
      description="Servers kept to make others like them."
      actions={
        canAdmin && (
          <Link to="new" className="inline-flex h-8 items-center gap-1.5 rounded-md bg-accent px-3 text-[13px] font-medium text-accent-ink hover:bg-accent-strong">
            <Plus className="size-4" />
            New template
          </Link>
        )
      }
    />
  );
  if (templates.isPending) return <Loading />;
  if (!templates.data) {
    return (
      <>
        {header}
        <Notice tone="danger">{templates.error instanceof ApiError ? templates.error.message : "Could not load templates."}</Notice>
      </>
    );
  }
  const list = templates.data;
  // Kept fresh on the dialogs, which are opened with the one clicked.
  const latest = (t: Template | null) => (t ? (list.find((x) => x.id === t.id) ?? null) : null);

  return (
    <div>
      {header}
      {/* As the servers' page has them: the search close under the title, and the list close under it. */}
      <div className="flex flex-col gap-3">
      {meta && !meta.snapshots && <Notice>Saving a server as a template needs snapshots, which are not set up on this panel.</Notice>}
      {list.length === 0 ? (
        <Empty title="No templates yet">Make one from settings, a server or a snapshot.</Empty>
      ) : (
        <>
        <ListBar list={listed} label="Search templates" grouping={sections.available || canAdmin ? { on: sections.on, toggle: sections.available ? sections.toggle : undefined, onNew: canAdmin ? () => groupDialog.open(null) : undefined } : undefined}>
          <ArchivedSwitch on={archivedView} count={archivedCount} onChange={setArchivedView} />
        </ListBar>
        {listed.shown.length === 0 ? (
          <p className="rounded-lg border border-line bg-surface px-4 py-8 text-center text-[13px] text-muted">
            {listed.total > 0 ? "No templates match." : archivedView ? "No archived templates." : "Every template is archived."}
          </p>
        ) : (
        <div className="overflow-hidden rounded-lg border border-line bg-surface">
          {canAdmin && shown.length > 1 && <SelectAllRow selection={selection} ids={shownIds} noun="template" />}
          <GroupedRows label="Templates" sections={sections} items={shown} idOf={(t) => t.id} onEdit={canAdmin ? (g) => groupDialog.open(g) : undefined} selection={canAdmin ? selection : undefined} row={(t) => (
            <li key={t.id} className={cx("group flex items-center gap-3 px-4 py-3", selection.has(t.id) && "bg-accent-wash")} aria-label={t.name}>
              {canAdmin && <RowCheckbox checked={selection.has(t.id)} quiet={selection.count === 0} label={`Select ${t.name}`} onChange={(range) => selection.toggle(t.id, range)} className="mr-1" />}
              <PictureZoom name={t.name} url={t.current ? snapshotIcon(org, t.current.id) : undefined} size={36} />
              <div className="min-w-0 flex-1">
                <p className="flex min-w-0 items-center gap-2 text-[13px] font-medium">
                  <span className="line-clamp-2 min-w-0 break-words" title={t.name}>
                    {t.name}
                  </span>
                  {!sections.shown && <GroupTag group={groups.byId.get(t.group)} className="font-normal max-sm:hidden" />}
                </p>
                {t.description && <p className="line-clamp-2 text-xs text-muted">{t.description}</p>}
                <p className="mt-0.5 flex items-center gap-1.5 text-xs text-faint">
                  {ready(t) ? (
                    <>
                      <SoftwareLogo loader={templateLoader(t)} size={14} />
                      <span className="min-w-0">{templateSummary(t)}</span>
                    </>
                  ) : (
                    <>
                      <Spinner className="size-3" />
                      Saving
                    </>
                  )}
                </p>
              </div>
              {canAdmin && (
                <>
                  <Button size="sm" disabled={!ready(t)} onClick={() => navigate(newFrom(org, { kind: "template", id: t.id }))}>
                    New server
                  </Button>
                  <Menu>
                    <MenuTrigger asChild>
                      <Button size="sm" variant="ghost" icon={<MoreHorizontal className="size-4" />} aria-label={`Actions for ${t.name}`} />
                    </MenuTrigger>
                    <MenuContent>
                      <MenuItem icon={<Pencil />} disabled={!ready(t)} onSelect={() => navigate(`/o/${org}/templates/${t.id}/edit`)}>
                        Edit
                      </MenuItem>
                      {meta?.snapshots && (
                        <MenuItem icon={<RefreshCw />} onSelect={() => setUpdating(t)}>
                          New version
                        </MenuItem>
                      )}
                      {(t.settingsOnly || meta?.snapshots) && (
                        <MenuItem icon={<Copy />} disabled={!ready(t)} onSelect={() => navigate(`/o/${org}/templates/new?${qs({ from: `template:${t.id}` })}`)}>
                          Duplicate
                        </MenuItem>
                      )}
                      {!t.settingsOnly && (
                        <MenuItem icon={<History />} disabled={!t.versions.length} onSelect={() => setVersions(t)}>
                          Versions
                        </MenuItem>
                      )}
                      <GroupSubmenu groups={groups.list} current={t.group} onPick={(g) => void move([t], g)} onNew={() => groupDialog.open(null, (made) => void move([t], made))} />
                      <MenuItem icon={t.archivedAt ? <ArchiveRestore /> : <Archive />} onSelect={() => void archive([t], !t.archivedAt)}>
                        {t.archivedAt ? "Unarchive" : "Archive"}
                      </MenuItem>
                      <MenuItem icon={<Trash2 />} danger onSelect={() => setDeleting(t)}>
                        Delete
                      </MenuItem>
                    </MenuContent>
                  </Menu>
                </>
              )}
            </li>
          )} />
        </div>
        )}
        </>
      )}
      </div>

      {updating && <SaveTemplate key={updating.id} org={org} open onOpenChange={(o) => !o && setUpdating(null)} servers={servers.data} templates={list} into={updating} />}
      {latest(versions) && <Versions org={org} template={latest(versions)!} onClose={() => setVersions(null)} />}
      <DeleteTemplate org={org} template={deleting} onClose={() => setDeleting(null)} />
      {canAdmin && (
        <DeleteTemplates org={org} chosen={list.filter((t) => selection.has(t.id))} selection={selection}>
          <GroupButton
            groups={groups.list}
            chosen={list.filter((t) => selection.has(t.id)).map((t) => t.group)}
            busy={grouping}
            onPick={(g) => void move(list.filter((t) => selection.has(t.id)), g).then(selection.clear)}
            onNew={() => groupDialog.open(null, (made) => void move(list.filter((t) => selection.has(t.id)), made).then(selection.clear))}
          />
          <Button size="sm" icon={archivedView ? <ArchiveRestore className="size-3.5" /> : <Archive className="size-3.5" />} disabled={grouping} onClick={() => void archive(list.filter((t) => selection.has(t.id)), !archivedView).then(selection.clear)}>
            {archivedView ? "Unarchive" : "Archive"}
          </Button>
        </DeleteTemplates>
      )}
      {groupDialog.dialog}
    </div>
  );
}

function Versions({ org, template, onClose }: { org: string; template: Template; onClose: () => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const act = async (id: string, work: () => Promise<unknown>) => {
    setBusy(id);
    setError(null);
    try {
      await work();
      await qc.invalidateQueries({ queryKey: keys.templates(org) });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "That did not work.");
    } finally {
      setBusy(null);
    }
  };
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} title={`Versions of ${template.name}`} description="New servers are made from the one used.">
      <ul className="flex flex-col divide-y divide-line rounded-md border border-line" aria-label="Versions">
        {template.versions.map((s) => {
          const used = template.current?.id === s.id;
          return (
            <li key={s.id} className="flex items-center gap-3 px-3 py-2" aria-label={new Date(s.time).toLocaleString()}>
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 text-[13px]">
                  {new Date(s.time).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}
                  {used && <Chip>used</Chip>}
                </p>
                <p className="truncate text-xs text-muted">{[software(s), bytes(s.size), s.by && `by ${s.by}`].filter(Boolean).join(" · ")}</p>
              </div>
              {!used && (
                <Button size="sm" loading={busy === `use:${s.id}`} disabled={!!busy} onClick={() => act(`use:${s.id}`, () => api.patch(`/orgs/${org}/templates/${template.id}`, { current: s.id }))}>
                  Use
                </Button>
              )}
              {template.versions.length > 1 && (
                <Button
                  size="sm"
                  variant="ghost"
                  icon={<Trash2 className="size-4" />}
                  aria-label={`Delete the version from ${ago(s.time)}`}
                  loading={busy === `delete:${s.id}`}
                  disabled={!!busy}
                  onClick={() => act(`delete:${s.id}`, () => api.del(`/orgs/${org}/templates/${template.id}/versions/${s.id}`))}
                />
              )}
            </li>
          );
        })}
      </ul>
      {error && (
        <div className="mt-3">
          <Notice tone="danger">{error}</Notice>
        </div>
      )}
    </Modal>
  );
}

function DeleteTemplate({ org, template, onClose }: { org: string; template: Template | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const n = template?.versions.length ?? 0;
  return (
    <Confirm
      open={!!template}
      onOpenChange={(o) => {
        if (!o && !busy) {
          setError(null);
          onClose();
        }
      }}
      title={template ? `Delete ${template.name}?` : ""}
      description={error ?? `${n === 0 ? "" : n === 1 ? "The template's version is deleted too. " : `All ${n} of its versions are deleted too. `}Servers made from the template stay as they are. This cannot be undone.`}
      action="Delete"
      loading={busy}
      onConfirm={async () => {
        if (!template) return;
        setBusy(true);
        try {
          await api.del(`/orgs/${org}/templates/${template.id}`);
          await qc.invalidateQueries({ queryKey: keys.templates(org) });
          setBusy(false);
          onClose();
        } catch (err) {
          setBusy(false);
          setError(err instanceof ApiError ? err.message : "Could not delete it.");
        }
      }}
    />
  );
}

/** Deletes the templates ticked, one after another, with their versions. */
function DeleteTemplates({ org, chosen, selection, children }: { org: string; chosen: Template[]; selection: Selection; children?: React.ReactNode }) {
  const qc = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const versions = chosen.reduce((n, t) => n + t.versions.length, 0);
  const many = `${chosen.length} template${chosen.length === 1 ? "" : "s"}`;
  const remove = async () => {
    setBusy(true);
    const failed: string[] = [];
    for (const t of chosen) {
      try {
        await api.del(`/orgs/${org}/templates/${t.id}`);
      } catch (err) {
        failed.push(`${t.name}: ${err instanceof ApiError ? err.message : "not deleted"}`);
      }
    }
    await qc.invalidateQueries({ queryKey: keys.templates(org) });
    setBusy(false);
    setConfirming(false);
    selection.clear();
    if (failed.length > 0) toast.error(failed.join(" "));
    else toast.info(`Deleted ${many}`);
  };
  return (
    <>
      <SelectionBar count={selection.count} noun="template" onClear={selection.clear}>
        {children}
        <Button size="sm" variant="danger" icon={<Trash2 className="size-3.5" />} onClick={() => setConfirming(true)}>
          Delete
        </Button>
      </SelectionBar>
      <Confirm
        open={confirming}
        onOpenChange={(o) => !busy && setConfirming(o)}
        title={`Delete ${many}?`}
        description={`${versions === 0 ? "" : versions === 1 ? "The template's version is deleted too. " : `Their ${versions} versions are deleted too. `}Servers made from them stay as they are. This cannot be undone.`}
        action={`Delete ${many}`}
        loading={busy}
        onConfirm={() => void remove()}
      />
    </>
  );
}
