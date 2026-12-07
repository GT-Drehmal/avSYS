import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Archive, ArchiveRestore, Download, MoreHorizontal, Pencil, Plus, Trash2, Upload } from "lucide-react";
import { ArchivedSwitch, archiveItems, useArchivedView } from "../components/Archive";
import { useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router";
import { PictureChange, PictureZoom } from "../components/Picture";
import { useOrg } from "../components/Shell";
import { ServerPicker, SnapshotPicker } from "../components/StartPicker";
import { useServerWorlds, useSnapshotWorlds, WorldInPicker, worldLabel } from "../components/ServerWorlds";
import { AddContentDialog, packTitle } from "../components/Content";
import { ProjectIcon } from "../components/ModrinthSearch";
import { Button, Confirm, cx, Empty, Field, Input, Loading, Menu, MenuContent, MenuItem, MenuTrigger, Modal, Notice, PageHeader, RowCheckbox, SelectAllRow, SelectionBar, Spinner, Toggle } from "../components/ui";
import { NotesField } from "../components/Notes";
import { ListBar } from "../components/ListBar";
import { GroupButton, GroupField, groupFilter, GroupedRows, GroupSubmenu, GroupTag, moveToGroup, useGroupDialog, useGroupList, useSections } from "../components/Groups";
import { McText } from "../components/McText";
import { cancelled, UploadProgress, useUpload } from "../components/Uploading";
import { api, ApiError, atLeast, qs, type Group, type LibraryWorld, type ResourcePack, type Server, type Snapshot, type WorldDatapack, worldDatapackIcon, worldIcon } from "../lib/api";
import { ArchiveError } from "../lib/archive";
import { ago, bytes } from "../lib/format";
import { keys, useMeta, useWorlds } from "../lib/queries";
import { byCount, byText, byTime, byVersion, type ListOptions, useList } from "../lib/list";
import { type Selection, useSelection } from "../lib/selection";
import { toast } from "../lib/toast";
import { worldSummary } from "../lib/worlds";
import { archiveName, type FoundWorld, inspectWorld } from "../lib/serverImport";

const sources: Record<string, string> = { upload: "Uploaded", server: "From a server", snapshot: "From a snapshot" };

const worldList: ListOptions<LibraryWorld> = {
  said: (w) => [w.name, w.description, worldSummary(w)],
  then: byText((w) => w.name),
  // Newest first: the one just added is the one looked for.
  sorts: [
    { key: "added", label: "Date added", compare: byTime((w) => w.createdAt) },
    { key: "name", label: "Name", compare: byText((w) => w.name) },
    { key: "size", label: "Size", compare: byCount((w) => w.size) },
    { key: "version", label: "Game version", compare: byVersion((w) => w.version) },
  ],
  filters: [
    { key: "source", label: "Source", values: (w) => [w.source.split(":")[0]], name: (kind) => sources[kind] ?? kind, order: Object.keys(sources) },
    { key: "version", label: "Game version", values: (w) => [w.version] },
  ],
};

/** An organization's library of worlds: maps kept to start servers from. */
export function Worlds() {
  const { org = "" } = useParams();
  const membership = useOrg();
  const meta = useMeta().data;
  const worlds = useWorlds(org);
  const groups = useGroupList(org);
  const groupDialog = useGroupDialog(org);
  const qc = useQueryClient();
  const options = useMemo(() => ({ ...worldList, filters: [...(worldList.filters ?? []), groupFilter<LibraryWorld>(groups.list, (w) => w.group)] }), [groups.list]);
  // Archived ones are listed apart.
  const [archivedView, setArchivedView] = useArchivedView();
  const archivedCount = worlds.data?.filter((w) => w.archivedAt).length ?? 0;
  const inView = useMemo(() => (worlds.data ?? []).filter((w) => !!w.archivedAt === archivedView), [worlds.data, archivedView]);
  const listed = useList(inView, options);
  const sections = useSections(org, "worlds", listed.shown, groups.list, (w) => w.group);
  // In the order they are shown: each group's in turn where they are in groups.
  // Those in a folded group are still there to tick; only a search hides any.
  const shown = sections.shown ? sections.sections.flatMap((p) => p.items) : listed.shown;
  const [grouping, setGrouping] = useState(false);
  const move = async (chosen: LibraryWorld[], to: Group | null) => {
    setGrouping(true);
    await moveToGroup(org, "world", chosen.map((w) => ({ id: w.id, name: w.name })), to);
    await qc.invalidateQueries({ queryKey: keys.worlds(org) });
    setGrouping(false);
  };
  const archive = async (chosen: LibraryWorld[], on: boolean) => {
    setGrouping(true);
    await archiveItems(org, "world", chosen.map((w) => ({ id: w.id, name: w.name })), on);
    await qc.invalidateQueries({ queryKey: keys.worlds(org) });
    setGrouping(false);
  };
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<LibraryWorld | null>(null);
  const [looking, setLooking] = useState<LibraryWorld | null>(null);
  const [deleting, setDeleting] = useState<LibraryWorld | null>(null);
  const canAdd = !!membership && atLeast(membership.role, "operator");
  const canDelete = !!membership && atLeast(membership.role, "admin");
  // Making servers is admins' to do.
  const canMake = canDelete;
  const navigate = useNavigate();
  const shownIds = shown.map((w) => w.id);
  // Several at once, as servers are: admins delete them.
  const selection = useSelection(canDelete ? shownIds : [], org);

  const header = (
    <PageHeader
      title="Worlds"
      description="Maps kept to start servers from."
      actions={
        canAdd && (
          <Button variant="primary" icon={<Plus className="size-4" />} disabled={meta && !meta.snapshots} onClick={() => setAdding(true)}>
            Add world
          </Button>
        )
      }
    />
  );
  if (worlds.isPending) return <Loading />;
  if (!worlds.data) {
    return (
      <>
        {header}
        <Notice tone="danger">{worlds.error instanceof ApiError ? worlds.error.message : "Could not load worlds."}</Notice>
      </>
    );
  }
  const list = worlds.data;
  const latest = (w: LibraryWorld | null) => (w ? (list.find((x) => x.id === w.id) ?? null) : null);

  return (
    <div>
      {header}
      {/* As the servers' page has them: the search close under the title, and the list close under it. */}
      <div className="flex flex-col gap-3">
      {meta && !meta.snapshots && <Notice>Worlds are kept with snapshots, which are not set up on this panel.</Notice>}
      {list.length === 0 ? (
        <Empty title="No worlds yet">Upload a map, or save a server's world.</Empty>
      ) : (
        <>
          <ListBar list={listed} label="Search worlds" grouping={sections.available || canDelete ? { on: sections.on, toggle: sections.available ? sections.toggle : undefined, onNew: canDelete ? () => groupDialog.open(null) : undefined } : undefined}>
            <ArchivedSwitch on={archivedView} count={archivedCount} onChange={setArchivedView} />
          </ListBar>
          {listed.shown.length === 0 ? (
            <p className="rounded-lg border border-line bg-surface px-4 py-8 text-center text-[13px] text-muted">
              {listed.total > 0 ? "No worlds match." : archivedView ? "No archived worlds." : "Every world is archived."}
            </p>
          ) : (
            <div className="overflow-hidden rounded-lg border border-line bg-surface">
              {canDelete && shown.length > 1 && <SelectAllRow selection={selection} ids={shownIds} noun="world" />}
              <GroupedRows label="Worlds" sections={sections} items={shown} idOf={(w) => w.id} onEdit={canDelete ? (g) => groupDialog.open(g) : undefined} selection={canDelete ? selection : undefined} row={(w) => (
                <li key={w.id} className={cx("group flex items-center gap-3 px-4 py-3", selection.has(w.id) && "bg-accent-wash")} aria-label={w.name}>
                  {canDelete && <RowCheckbox checked={selection.has(w.id)} quiet={selection.count === 0} label={`Select ${w.name}`} onChange={(range) => selection.toggle(w.id, range)} className="mr-1" />}
                  <PictureZoom name={w.name} url={worldIcon(org, w.id)} retryKey={w.updatedAt} size={36} path={canAdd ? `/orgs/${org}/worlds/${w.id}/icon` : undefined} />
                  <div className="min-w-0 flex-1">
                    <p className="text-[13px] font-medium">
                      {/* The way into what the world has. */}
                      <button type="button" onClick={() => setLooking(w)} className="max-w-full rounded-sm text-left hover:text-accent" aria-label={`About ${w.name}`} title={w.name}>
                        <span className="line-clamp-2 break-words">{w.name}</span>
                      </button>
                      {!sections.shown && <GroupTag group={groups.byId.get(w.group)} className="ml-2 align-middle font-normal max-sm:hidden" />}
                    </p>
                    {w.description && <p className="line-clamp-2 text-xs text-muted">{w.description}</p>}
                    <p className={cx("mt-0.5 text-xs", w.error ? "text-danger" : "text-faint", w.saving && "flex items-center gap-1.5")}>
                      {w.ready ? (
                        `${worldSummary(w)} · added ${ago(w.createdAt)}`
                      ) : w.saving ? (
                        <>
                          <Spinner className="size-3" />
                          Saving
                        </>
                      ) : (
                        `Not saved${w.error ? `: ${w.error}` : "."}`
                      )}
                    </p>
                    {/* One kept as an archive, as worlds were before, is unpacked as the panel starts; it is used as it is meanwhile. */}
                    {w.ready && w.unpacking && (
                      <p className="mt-0.5 flex items-center gap-1.5 text-xs text-faint">
                        <Spinner className="size-3" />
                        Unpacking
                      </p>
                    )}
                    {w.ready && !w.unpacking && w.unpackError && <p className="mt-0.5 text-xs text-warn">Could not unpack: {w.unpackError}</p>}
                  </div>
                  {canMake && (
                    <Button size="sm" disabled={!w.ready} onClick={() => navigate(`/o/${org}/new?${qs({ world: w.id })}`)}>
                      New server
                    </Button>
                  )}
                  {canAdd && (
                    <Menu>
                      <MenuTrigger asChild>
                        <Button size="sm" variant="ghost" icon={<MoreHorizontal className="size-4" />} aria-label={`Actions for ${w.name}`} />
                      </MenuTrigger>
                      <MenuContent>
                        <MenuItem icon={<Pencil />} onSelect={() => setEditing(w)}>
                          Edit
                        </MenuItem>
                        <MenuItem icon={<Download />} disabled={!w.ready} onSelect={() => window.location.assign(`/api/v1/orgs/${org}/worlds/${w.id}/archive`)}>
                          Download
                        </MenuItem>
                        <GroupSubmenu groups={groups.list} current={w.group} onPick={(g) => void move([w], g)} onNew={canDelete ? () => groupDialog.open(null, (made) => void move([w], made)) : undefined} />
                        <MenuItem icon={w.archivedAt ? <ArchiveRestore /> : <Archive />} onSelect={() => void archive([w], !w.archivedAt)}>
                          {w.archivedAt ? "Unarchive" : "Archive"}
                        </MenuItem>
                        {canDelete && (
                          <MenuItem icon={<Trash2 />} danger disabled={w.saving} onSelect={() => setDeleting(w)}>
                            Delete
                          </MenuItem>
                        )}
                      </MenuContent>
                    </Menu>
                  )}
                </li>
              )} />
            </div>
          )}
        </>
      )}
      </div>
      {adding && <AddWorld org={org} onClose={() => setAdding(false)} />}
      {latest(editing) && <EditWorld key={editing?.id} org={org} world={latest(editing)!} onClose={() => setEditing(null)} />}
      {latest(looking) && <WorldDetails org={org} world={latest(looking)!} onClose={() => setLooking(null)} />}
      <DeleteWorld org={org} world={deleting} onClose={() => setDeleting(null)} />
      {canDelete && (
        <DeleteWorlds org={org} chosen={list.filter((w) => selection.has(w.id))} selection={selection}>
          <GroupButton
            groups={groups.list}
            chosen={list.filter((w) => selection.has(w.id)).map((w) => w.group)}
            busy={grouping}
            onPick={(g) => void move(list.filter((w) => selection.has(w.id)), g).then(selection.clear)}
            onNew={() => groupDialog.open(null, (made) => void move(list.filter((w) => selection.has(w.id)), made).then(selection.clear))}
          />
          <Button size="sm" icon={archivedView ? <ArchiveRestore className="size-3.5" /> : <Archive className="size-3.5" />} disabled={grouping} onClick={() => void archive(list.filter((w) => selection.has(w.id)), !archivedView).then(selection.clear)}>
            {archivedView ? "Unarchive" : "Archive"}
          </Button>
        </DeleteWorlds>
      )}
      {groupDialog.dialog}
    </div>
  );
}

/** One world opened up: what it is, and the datapacks that come with it. */
function WorldDetails({ org, world, onClose }: { org: string; world: LibraryWorld; onClose: () => void }) {
  const count = world.datapacks ?? 0;
  const datapacks = useQuery({
    queryKey: [...keys.worlds(org), world.id, "datapacks", count],
    queryFn: () => api.get<WorldDatapack[]>(`/orgs/${org}/worlds/${world.id}/datapacks`),
    enabled: count > 0,
  });
  return (
    <Modal open onOpenChange={(o) => !o && onClose()} size="lg" title={world.name} description={world.ready ? worldSummary(world) : undefined}>
      <div className="flex flex-col gap-5">
        {world.description && <p className="text-[13px] whitespace-pre-line text-muted">{world.description}</p>}
        <section aria-label="Datapacks" className="flex flex-col gap-2.5">
          <h3 className="text-[13px] font-semibold">Datapacks</h3>
          {world.datapacks === undefined ? (
            world.readingDatapacks ? (
              <p className="flex items-center gap-1.5 text-[13px] text-muted">
                <Spinner className="size-3" />
                Reading
              </p>
            ) : (
              <p className="text-[13px] text-muted">Not known yet.</p>
            )
          ) : count === 0 ? (
            <p className="text-[13px] text-muted">None.</p>
          ) : datapacks.isPending ? (
            <Loading />
          ) : !datapacks.data ? (
            <Notice tone="danger">{datapacks.error instanceof ApiError ? datapacks.error.message : "Could not load the datapacks."}</Notice>
          ) : (
            <ul className="overflow-hidden rounded-lg border border-line bg-surface" aria-label="Datapacks">
              {datapacks.data.map((d) => (
                <li key={d.name} className="flex items-center gap-3 border-b border-line px-4 py-2.5 last:border-b-0" title={d.name} aria-label={d.title}>
                  <ProjectIcon url={d.picture ? worldDatapackIcon(org, world.id, d.name) : undefined} size={32} kind="datapack" name={d.title} />
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-[13px] font-medium">{d.title}</p>
                    {d.about && <p className="truncate text-xs text-faint">{d.about}</p>}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </Modal>
  );
}

type From = "upload" | "server" | "snapshot";

/** Puts a world in the library: uploaded, or saved from a server or a snapshot. */
function AddWorld({ org, onClose }: { org: string; onClose: () => void }) {
  const qc = useQueryClient();
  const [from, setFrom] = useState<From>("upload");
  const [file, setFile] = useState<File | null>(null);
  const [found, setFound] = useState<FoundWorld | null>(null);
  const [reading, setReading] = useState(false);
  const [picked, setPicked] = useState<{ server?: Server; snapshot?: Snapshot; label: string } | null>(null);
  // Which of its worlds: the main one unless another is picked.
  const serverWorlds = useServerWorlds(picked?.server);
  const snapshotWorlds = useSnapshotWorlds(org, picked?.snapshot);
  const itsWorlds = (picked?.server ? serverWorlds.data : picked?.snapshot ? snapshotWorlds.data : undefined) ?? [];
  const [level, setLevel] = useState<string | null>(null);
  const itsWorld = itsWorlds.find((w) => w.level === level) ?? itsWorlds.find((w) => w.main);
  // Left alone, one saved from a server is in that server's group.
  const [group, setGroup] = useState<string | null>(null);
  const membership = useOrg();
  const canManage = !!membership && atLeast(membership.role, "admin");
  const [name, setName] = useState("");
  // A name typed in is kept; one filled in follows what is picked.
  const typed = useRef(false);
  const fillName = (named: string) => {
    if (!typed.current) setName(named.slice(0, 60));
  };
  const [description, setDescription] = useState("");
  const [picture, setPicture] = useState<PictureChange>({ kind: "none" });
  // The resource pack a map ships with, used unless switched off.
  const [usePack, setUsePack] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const { sending, sendStaged, cancel } = useUpload();
  const worlds = useWorlds(org);
  const input = useRef<HTMLInputElement>(null);
  const reads = useRef(0);

  const choose = (next: From) => {
    setFrom(next);
    setError(null);
    setPicked(null);
    setLevel(null);
    setFile(null);
    setFound(null);
    // A picture read from an archive is that world's.
    setPicture({ kind: "none" });
  };
  const pickFile = async (chosen: File) => {
    setError(null);
    setFile(chosen);
    setFound(null);
    setUsePack(true);
    setPicture({ kind: "none" });
    // Named as the file is, at once: what it was downloaded as says what it
    // is better than what it calls itself.
    fillName(archiveName(chosen));
    setReading(true);
    const read = ++reads.current;
    try {
      const world = await inspectWorld(chosen);
      if (read !== reads.current) return;
      setFound(world);
      setPicture(world.icon ? { kind: "file", file: new File([world.icon.slice()], "icon.png", { type: "image/png" }) } : { kind: "none" });
    } catch (err) {
      if (read === reads.current) setError(err instanceof ArchiveError ? err.message : "Could not read this archive.");
    } finally {
      if (read === reads.current) setReading(false);
    }
  };

  const save = async () => {
    // Said now rather than after a large file has been sent.
    const wanted = name.trim();
    if (worlds.data?.some((w) => w.name.toLowerCase() === wanted.toLowerCase())) return setError(`There is already a world called ${wanted}.`);
    setBusy(true);
    setError(null);
    try {
      let made: LibraryWorld;
      if (from === "upload") {
        if (!file || !found) return setError("Choose a world archive.");
        // In parts, as large as there is room for, and again from where it
        // got to if the connection drops.
        const uploads = (q: Record<string, string | number | undefined>) => `/orgs/${org}/uploads?${qs(q)}`;
        made = await sendStaged(file.name, file, uploads, uploads, (upload) =>
          api.post<LibraryWorld>(`/orgs/${org}/worlds/upload?${qs({ name, description, root: found.root, version: found.version, file: file.name, upload, size: file.size, group: group ?? "" })}`, undefined),
        );
      } else {
        if (!picked) return setError(from === "server" ? "Pick a server." : "Pick a snapshot.");
        made = await api.post<LibraryWorld>(`/orgs/${org}/worlds`, {
          name,
          description,
          ...(picked.server ? { server: picked.server.name } : { snapshot: picked.snapshot?.id }),
          ...(itsWorld && !itsWorld.main ? { level: itsWorld.level } : {}),
          ...(group !== null ? { group } : {}),
        });
      }
      if (from === "upload" && picture.kind === "file") await api.putRaw(`/orgs/${org}/worlds/${made.id}/icon`, picture.file).catch(() => undefined);
      if (from === "upload" && usePack && found?.pack) {
        await api.putRaw(`/orgs/${org}/worlds/${made.id}/resource-pack?${qs({ name: found.pack.name })}`, found.pack).catch((err) => {
          toast.error(`${made.name} was added without its resource pack: ${err instanceof ApiError ? err.message : "the upload failed."}`);
        });
      }
      await qc.invalidateQueries({ queryKey: keys.worlds(org) });
      onClose();
    } catch (err) {
      setError(cancelled(err) ? "The upload was stopped. Nothing was added." : err instanceof ApiError ? err.message : "Could not add the world.");
    } finally {
      setBusy(false);
    }
  };

  const segment = (on: boolean) => cx("h-7 rounded-sm px-3 text-xs font-medium", on ? "bg-hover text-fg" : "text-muted hover:text-fg");
  const ready = from === "upload" ? !!found : !!picked;
  return (
    <Modal open onOpenChange={(o) => !o && !busy && onClose()} title="Add a world" size="lg">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div role="group" aria-label="From" className="flex w-fit flex-wrap gap-1 rounded-md border border-line bg-bg p-0.5">
          {(
            [
              ["upload", "Upload"],
              ["server", "Server"],
              ["snapshot", "Snapshot"],
            ] as const
          ).map(([f, label]) => (
            <button key={f} type="button" aria-pressed={from === f} className={segment(from === f)} disabled={busy} onClick={() => choose(f)}>
              {label}
            </button>
          ))}
        </div>
        {from === "upload" ? (
          <>
            <input
              ref={input}
              type="file"
              accept=".zip,.tar,.tgz,.gz"
              className="hidden"
              aria-label="World archive"
              onChange={(e) => {
                const chosen = e.target.files?.[0];
                e.target.value = "";
                if (chosen) void pickFile(chosen);
              }}
            />
            {file ? (
              <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">{file.name}</p>
                  <p className="truncate text-xs text-muted" data-testid="world-summary">
                    {found ? (
                      <>
                        World "<McText text={found.level ?? found.name} />"{found.version ? ` · last opened in ${found.version}` : ""} · {bytes(found.size)}
                      </>
                    ) : reading ? (
                      <span className="flex items-center gap-1.5">
                        <Spinner className="size-3" />
                        Reading the world…
                      </span>
                    ) : (
                      ""
                    )}
                  </p>
                </div>
                <Button size="sm" disabled={busy || reading} onClick={() => input.current?.click()}>
                  Change
                </Button>
              </div>
            ) : (
              <div className="flex flex-col items-start gap-2 rounded-md border border-dashed border-line-strong px-4 py-4">
                <Button icon={<Upload className="size-4" />} loading={reading} onClick={() => input.current?.click()}>
                  Choose a world
                </Button>
                <p className="text-xs leading-relaxed text-muted">A .zip or .tar.gz of a world or a save.</p>
              </div>
            )}
          </>
        ) : picked ? (
          <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
            <p className="min-w-0 flex-1 truncate text-[13px] font-medium">{picked.label}</p>
            <Button
              size="sm"
              disabled={busy}
              onClick={() => {
                setPicked(null);
                setLevel(null);
              }}
            >
              Change
            </Button>
          </div>
        ) : from === "server" ? (
          <ServerPicker
            org={org}
            onPick={(s) => {
              setPicked({ server: s, label: s.spec.displayName || s.name });
              fillName(s.spec.displayName || s.name);
            }}
          />
        ) : (
          <SnapshotPicker
            org={org}
            onPick={(s) => {
              setPicked({ snapshot: s, label: `${s.server} · ${new Date(s.time).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}` });
              fillName(s.server);
            }}
          />
        )}
        {from === "upload" && found?.pack && (
          <Toggle checked={usePack} onChange={setUsePack} disabled={busy} label="Use the map's resource pack" hint={`resources.zip · ${bytes(found.pack.size)}. Given to each server made with this world.`} />
        )}
        {picked && itsWorld && (
          <div className="flex flex-col gap-1.5">
            <p className="text-[13px] font-medium">World</p>
            <WorldInPicker
              worlds={itsWorlds}
              picked={itsWorld.level}
              onPick={(w) => {
                setLevel(w.level);
                fillName(w.main ? (picked.server ? picked.server.spec.displayName || picked.server.name : (picked.snapshot?.server ?? "")) : worldLabel(w));
              }}
            />
          </div>
        )}
        {from === "server" && picked && <p className="text-xs text-muted">A snapshot of the server is taken first, and the world is saved from that.</p>}
        <Field label="Name" missing="Give it a name.">
          {(id) => (
            <Input
              id={id}
              required
              maxLength={60}
              value={name}
              onChange={(e) => {
                typed.current = e.target.value.trim() !== "";
                setName(e.target.value);
              }}
            />
          )}
        </Field>
        <NotesField value={description} onChange={setDescription} />
        <GroupField org={org} value={group ?? picked?.server?.group ?? ""} onChange={setGroup} canManage={canManage} />
        {from === "upload" && <PictureChange name={name} value={picture} onChange={setPicture} optional="Optional. Shown in the library." />}
        {error && <Notice tone="danger">{error}</Notice>}
        {sending && <UploadProgress sending={sending} onCancel={cancel} />}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" loading={busy} disabled={!ready || !name.trim()}>
            Add world
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** The resource pack a world is being given: the one it has, none, one from an address, or a file from here. */
type PackDraft = { kind: "keep" } | { kind: "none" } | { kind: "url"; pack: ResourcePack } | { kind: "file"; file: File };

/** A world's name, description, picture and resource pack. */
function EditWorld({ org, world, onClose }: { org: string; world: LibraryWorld; onClose: () => void }) {
  const qc = useQueryClient();
  const [name, setName] = useState(world.name);
  const [description, setDescription] = useState(world.description);
  const [group, setGroup] = useState(world.group);
  const membership = useOrg();
  const canManage = !!membership && atLeast(membership.role, "admin");
  const [picture, setPicture] = useState<PictureChange>({ kind: "keep" });
  const [pack, setPack] = useState<PackDraft>({ kind: "keep" });
  const [required, setRequired] = useState(!!world.resourcePack?.enforce);
  const [prompt, setPrompt] = useState(world.resourcePack?.prompt ?? "");
  const [pickingPack, setPickingPack] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const had = world.resourcePack ?? null;
  // The pack as it will be once saved.
  const shown: ResourcePack | null =
    pack.kind === "keep"
      ? had
      : pack.kind === "none"
        ? null
        : pack.kind === "url"
          ? pack.pack
          : { url: "", uploaded: { name: pack.file.name, size: pack.file.size, time: new Date().toISOString() }, project: null };
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      // A file goes first: the rest says whether players must take it.
      if (pack.kind === "file") await api.putRaw(`/orgs/${org}/worlds/${world.id}/resource-pack?${qs({ name: pack.file.name })}`, pack.file);
      const settings = { enforce: required, prompt: prompt.trim() };
      const settingsChanged = required !== !!had?.enforce || prompt.trim() !== (had?.prompt ?? "");
      const resourcePack =
        pack.kind === "none"
          ? { resourcePack: null }
          : pack.kind === "url"
            ? { resourcePack: { url: pack.pack.url, sha1: pack.pack.sha1 ?? "", project: pack.pack.project ?? null, formats: pack.pack.formats ?? null, ...settings } }
            : pack.kind === "file" || (had && settingsChanged)
              ? { resourcePack: settings }
              : {};
      await api.patch(`/orgs/${org}/worlds/${world.id}`, { name, description, ...(group !== world.group ? { group } : {}), ...resourcePack });
      if (picture.kind === "file") await api.putRaw(`/orgs/${org}/worlds/${world.id}/icon`, picture.file);
      else if (picture.kind === "none") await api.del(`/orgs/${org}/worlds/${world.id}/icon`);
      await qc.invalidateQueries({ queryKey: keys.worlds(org) });
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save the world.");
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
    {/* Set aside while a pack is picked, and back once it is. */}
    <Modal open={!pickingPack} onOpenChange={(o) => !o && !busy && onClose()} title={`Edit ${world.name}`}>
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <PictureChange name={name} current={worldIcon(org, world.id)} value={picture} onChange={setPicture} optional="Optional. Shown in the library." kept="" />
        <Field label="Name" missing="Give it a name.">{(id) => <Input id={id} required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
        <NotesField value={description} onChange={setDescription} />
        <GroupField org={org} value={group} onChange={setGroup} canManage={canManage} />
        <section aria-label="Resource pack" className="flex flex-col gap-2.5">
          <p className="text-[13px] font-medium">Resource pack</p>
          {shown ? (
            <div className="flex items-center gap-3 rounded-md border border-line bg-surface px-3 py-2.5">
              <ProjectIcon url={shown.project?.iconUrl} size={32} kind="resourcepack" name={packTitle(shown)} />
              <div className="min-w-0 flex-1">
                <p className="truncate text-[13px] font-medium">{packTitle(shown)}</p>
                <p className="truncate text-xs text-faint">{shown.uploaded ? bytes(shown.uploaded.size) : shown.url}</p>
              </div>
              <Button size="sm" disabled={busy} onClick={() => setPickingPack(true)}>
                Replace
              </Button>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setPack({ kind: "none" })}>
                Remove
              </Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-3">
              <p className="min-w-0 flex-1 text-[13px] text-muted">None. A pack added here is given to each server made with this world.</p>
              <Button size="sm" icon={<Plus className="size-4" />} disabled={busy} onClick={() => setPickingPack(true)}>
                Add resource pack
              </Button>
            </div>
          )}
          {shown && (
            <>
              <Toggle checked={required} onChange={setRequired} label="Required" hint="Players who decline the pack are disconnected." />
              <Field label="Prompt" hint="Shown when the game asks to download the pack.">
                {(id) => <Input id={id} value={prompt} maxLength={500} onChange={(e) => setPrompt(e.target.value)} placeholder="A pack made for this world" />}
              </Field>
            </>
          )}
        </section>
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" loading={busy} disabled={!name.trim()}>
            Save
          </Button>
        </div>
      </form>
    </Modal>
    {pickingPack && (
      <AddContentDialog
        software={{ loader: "vanilla", version: world.version || "LATEST" }}
        mods={[]}
        onAdd={() => undefined}
        description=""
        start="resourcepack"
        only
        pack={{
          current: shown,
          onPick: async (picked) => setPack({ kind: "url", pack: picked }),
          keep: (file) => setPack({ kind: "file", file }),
        }}
        onClose={() => setPickingPack(false)}
      />
    )}
    </>
  );
}

function DeleteWorld({ org, world, onClose }: { org: string; world: LibraryWorld | null; onClose: () => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <Confirm
      open={!!world}
      onOpenChange={(o) => {
        if (!o && !busy) {
          setError(null);
          onClose();
        }
      }}
      title={world ? `Delete ${world.name}?` : ""}
      description={error ?? "Servers made with this world keep theirs. This cannot be undone."}
      action="Delete"
      loading={busy}
      onConfirm={async () => {
        if (!world) return;
        setBusy(true);
        try {
          await api.del(`/orgs/${org}/worlds/${world.id}`);
          await qc.invalidateQueries({ queryKey: keys.worlds(org) });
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

/** Deletes the worlds ticked, one after another. */
function DeleteWorlds({ org, chosen, selection, children }: { org: string; chosen: LibraryWorld[]; selection: Selection; children?: React.ReactNode }) {
  const qc = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const many = `${chosen.length} world${chosen.length === 1 ? "" : "s"}`;
  const remove = async () => {
    setBusy(true);
    const failed: string[] = [];
    for (const w of chosen) {
      try {
        await api.del(`/orgs/${org}/worlds/${w.id}`);
      } catch (err) {
        failed.push(`${w.name}: ${err instanceof ApiError ? err.message : "not deleted"}`);
      }
    }
    await qc.invalidateQueries({ queryKey: keys.worlds(org) });
    setBusy(false);
    setConfirming(false);
    selection.clear();
    if (failed.length > 0) toast.error(failed.join(" "));
    else toast.info(`Deleted ${many}`);
  };
  return (
    <>
      <SelectionBar count={selection.count} noun="world" onClear={selection.clear}>
        {children}
        <Button size="sm" variant="danger" icon={<Trash2 className="size-3.5" />} onClick={() => setConfirming(true)}>
          Delete
        </Button>
      </SelectionBar>
      <Confirm
        open={confirming}
        onOpenChange={(o) => !busy && setConfirming(o)}
        title={`Delete ${many}?`}
        description="Servers made with them keep theirs. This cannot be undone."
        action={`Delete ${many}`}
        loading={busy}
        onConfirm={() => void remove()}
      />
    </>
  );
}
