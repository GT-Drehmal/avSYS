import { useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { AddContentDialog, ContentList, filtersFor, foundTitle, kindNames, kindsFor, newestPack, PackCard, PackFit, packOfVersion, type PickKind } from "../../components/Content";
import { modPortsNote } from "../../components/ExtraPorts";
import { PackContents, PackIcon } from "../../components/Modpack";
import { Button, Chip, Field, Input, Notice, SearchBox, Toggle } from "../../components/ui";
import { cancelled, UploadProgress, useUpload } from "../../components/Uploading";
import { NewerWorldConfirm } from "../../components/NewerWorld";
import { api, ApiError, atLeast, qs, serverPath, type ContentKind, type ContentPlan, type ContentRef, type FoundFile, type ModrinthVersion, type ResourcePack, type Server } from "../../lib/api";
import { ArchiveError } from "../../lib/archive";
import { softwareWords } from "../../lib/format";
import { inspectPack } from "../../lib/mrpack";
import { newerThan, pinnedOf } from "../../lib/worlds";
import { isCatalog, useSearchable, versionsKey } from "../../lib/catalog";
import { applyServer, keys, useAction, useMeta, useUpdateServer } from "../../lib/queries";
import { matches } from "../../lib/search";
import { toast } from "../../lib/toast";
import { useGameVersions } from "../../lib/software";
import { EmptySection, NeedsConfirm, PackFromModpack, PackStack, SectionHead, useNeedsFirst, VersionDialog } from "../../components/ContentParts";
import { useServerContext } from "./ServerPage";

/** How many items of content a server has before its page has a search box. */
const searchFrom = 6;

export function Mods() {
  const { server, role } = useServerContext();
  const update = useUpdateServer(server.org, server.name);
  const qc = useQueryClient();
  // Versions are looked up where the content is from, while the panel can.
  const searchable = useSearchable();
  const [adding, setAdding] = useState<PickKind | null>(null);
  // The pack there is being replaced, rather than another put on top of it.
  const [replacing, setReplacing] = useState(false);
  const [versioning, setVersioning] = useState<number | "modpack" | "pack" | null>(null);
  // A pack's version being looked up, before it is saved.
  const [looking, setLooking] = useState(false);
  const canEdit = atLeast(role, "admin");
  const latest = useGameVersions(server.spec.modpack ? null : server.spec.loader).data?.latest;
  const mods = server.spec.mods ?? [];
  const modpack = server.spec.modpack;

  // The response is the server with the upload listed.
  const upload = async (file: File, kind: ContentKind) => {
    try {
      const next = await api.putRaw<Server>(`${serverPath(server.org, server.name)}/content?${qs({ kind, name: file.name })}`, file);
      qc.setQueryData<Server[]>(keys.servers(next.org), (list) => list?.map((s) => (s.name === next.name ? next : s)));
      toast.info(`Uploaded ${file.name}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Upload failed.");
    }
  };

  // A newer .mrpack for an uploaded modpack: read here first, so that one
  // that is not a pack is said at once, then sent, in parts where the panel
  // can take them.
  const meta = useMeta().data;
  const { sending, send, sendStaged, cancel } = useUpload();
  const [reading, setReading] = useState(false);
  const packInput = useRef<HTMLInputElement>(null);
  const uploadPack = async (file: File | undefined, sure = false) => {
    if (!file) return;
    setReading(true);
    let found: Awaited<ReturnType<typeof inspectPack>>;
    try {
      found = await inspectPack(file);
    } catch (err) {
      toast.error(err instanceof ArchiveError ? err.message : "Could not read this file.");
      return;
    } finally {
      setReading(false);
    }
    // Built for an older game than the world: asked first, as for another
    // version of a pack.
    if (!sure && newerThan(order, ranOn, found.gameVersion)) return setOlderPack({ game: found.gameVersion, name: found.versionId || file.name, go: () => void uploadPack(file, true) });
    setOlderPack(null);
    const path = `${serverPath(server.org, server.name)}/modpack`;
    const meant = sure ? { newerWorld: "true" } : {};
    try {
      const next = meta?.snapshots
        ? await sendStaged<Server>(
            file.name,
            file,
            (q) => `/orgs/${server.org}/uploads?${qs(q)}`,
            (q) => `/orgs/${server.org}/uploads?${qs(q)}`,
            (upload) => api.put<Server>(`${path}?${qs({ name: file.name, upload, size: file.size, ...meant })}`, undefined),
          )
        : await send<Server>(file.name, `${path}?${qs({ name: file.name, ...meant })}`, file);
      applyServer(qc, next);
      toast.info(`${next.spec.modpack?.title || file.name} is the modpack now`);
    } catch (err) {
      if (!cancelled(err)) toast.error(err instanceof Error ? err.message : "Upload failed.");
    }
  };

  // Modrinth content added, or given another version, on a server where the
  // panel adds what it needs: what else that does is confirmed first.
  const needs = useNeedsFirst();
  const changeMods = (next: ContentRef[], changed: ContentRef, title: string) => {
    if (!server.spec.dependenciesListed || changed.source !== "modrinth") return update.mutate({ mods: next });
    needs
      .check(
        title,
        () => api.patch<ContentPlan>(`${serverPath(server.org, server.name)}?dryRun=true`, { spec: { mods: next } }),
        () => update.mutate({ mods: next }),
      )
      .catch((err) => toast.error(err instanceof Error ? err.message : "Something went wrong."));
  };
  const setMod = (index: number, patch: Partial<ContentRef>) => {
    const next = mods.map((m, i) => (i === index ? { ...m, ...patch } : m));
    changeMods(next, next[index], `Change ${next[index].title || next[index].project} to ${patch.versionName || "the newest"}?`);
  };
  // What is in its folders that the panel did not add is looked at again
  // as the page is opened: put there a moment ago, it shows.
  const found = server.found ?? [];
  const path = serverPath(server.org, server.name);
  const now = useRef(server);
  now.current = server;
  useEffect(() => {
    api.post<Server>(`${path}/content/look`).then(
      // What it found, or took into the list: nothing else is new.
      (next) => (next.revision !== now.current.revision || JSON.stringify(next.found ?? []) !== JSON.stringify(now.current.found ?? [])) && applyServer(qc, next),
      () => {},
    );
  }, [path, qc]);
  const removeFound = useAction((f: FoundFile) => api.del<Server>(`${path}/content/found?${qs({ path: f.path })}`));
  const running = server.status.phase === "Running" || server.status.phase === "Starting";
  // The picture a file has of its own: one found, or an upload.
  const foundPicture = (f: FoundFile) => (f.picture ? `/api/v1${path}/content/icon?${qs({ kind: f.kind, name: f.path.slice(f.path.lastIndexOf("/") + 1), v: f.sha1 ?? String(f.modified ?? "") })}` : undefined);
  const uploadPicture = (m: ContentRef) => (m.source === "upload" ? `/api/v1${path}/content/icon?${qs({ kind: m.kind ?? "mod", name: m.project })}` : undefined);
  // A long list is searched, every section at once.
  const [query, setQuery] = useState("");
  const shown = (...said: (string | undefined)[]) => matches(query, ...said);
  // A section for each kind the server takes, and for any it has from
  // before its software was changed, or in its folders, so nothing on it
  // goes unseen.
  const takes = kindsFor(server.spec);
  const sections = [...takes, ...(["mod", "plugin", "datapack"] as const).filter((k) => !takes.includes(k) && (mods.some((m) => (m.kind ?? "mod") === k) || found.some((f) => f.kind === k)))];
  // A file found that is on the list already, as while it is being taken
  // into it, shows once: as what it is on the list.
  const listedAlready = (f: FoundFile) => {
    const name = f.path.slice(f.path.lastIndexOf("/") + 1);
    return mods.some((m) =>
      m.source === "upload" ? m.file === f.path || ((m.kind ?? "mod") === f.kind && m.project === name) : m.source === "modrinth" && !!f.versionId && m.version === f.versionId,
    );
  };
  const total = mods.length + found.filter((f) => !listedAlready(f)).length;
  const versionTarget = typeof versioning === "number" ? mods[versioning] : null;

  // Another version of the modpack can be built for an older game than the
  // world was last opened in, which that game cannot open: asked first.
  const order = useGameVersions().data?.ordered ?? [];
  const reported = server.status.version?.split(" ").at(-1);
  const ranOn = reported && order.includes(reported) ? reported : modpack?.gameVersion;
  const [olderPack, setOlderPack] = useState<{ game: string; name: string; go: () => void } | null>(null);
  const pickPack = (v: ModrinthVersion | null, sure = false) => {
    if (!modpack) return;
    // The best fit is the version the panel pins for none picked, from the
    // list the picker showed.
    const pinned = v ?? (isCatalog(modpack.source) ? pinnedOf(qc.getQueryData<ModrinthVersion[]>(versionsKey(modpack.source, modpack.project, {})), undefined) : undefined);
    const game = pinned?.game_versions.at(-1);
    if (pinned && game && !sure && newerThan(order, ranOn, game)) return setOlderPack({ game, name: pinned.version_number, go: () => pickPack(v, true) });
    setOlderPack(null);
    const spec = { modpack: { ...modpack, version: v?.id ?? "", versionName: v?.version_number ?? "" } };
    update.mutate(sure ? { spec, newerWorld: true } : spec);
  };

  return (
    <div className="flex flex-col gap-5">
      {modpack && (
        <div className="flex flex-col gap-2 rounded-lg border border-line bg-surface px-4 py-3">
          <div className="flex items-center gap-3">
            <PackIcon modpack={modpack} server={server} size={40} />
            <div className="min-w-0 flex-1">
              <p className="label-mono">Modpack</p>
              <p className="truncate text-[13px] font-medium">{modpack.title || modpack.project}</p>
              {modpack.source === "upload" && (
                <p className="truncate text-xs text-muted">
                  {modpack.version ? [modpack.versionName, softwareWords(modpack.loader, modpack.gameVersion), modpack.project].filter(Boolean).join(" · ") : "The .mrpack file was not uploaded."}
                </p>
              )}
            </div>
            {isCatalog(modpack.source) && searchable(modpack.source) && (
              <Button size="sm" disabled={!canEdit} onClick={() => setVersioning("modpack")}>
                {modpack.versionName || "Newest release"}
              </Button>
            )}
            {modpack.source === "upload" && (
              <>
                <input
                  ref={packInput}
                  type="file"
                  hidden
                  accept=".mrpack"
                  aria-label="Modpack file"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    e.target.value = "";
                    void uploadPack(file);
                  }}
                />
                <Button size="sm" disabled={!canEdit || !!sending} loading={reading} onClick={() => packInput.current?.click()}>
                  {modpack.version ? "Upload newer" : "Upload .mrpack"}
                </Button>
              </>
            )}
          </div>
          {sending && <UploadProgress sending={sending} onCancel={cancel} />}
          {modpack.source === "upload" && modpack.version && <p className="text-xs text-muted">Each start puts the pack's own files back, configs too.</p>}
          <PackContents server={server} />
        </div>
      )}

      {server.java.effective > server.java.game && (
        <Notice tone="info">
          Uses Java {server.java.effective} instead of {server.java.game} because some content needs it.
        </Notice>
      )}

      {canEdit && !modpack && <NeededMods server={server} />}

      {/* Kept while something is searched for, to clear it, however few are left. */}
      {(total > searchFrom || query !== "") && <SearchBox value={query} onChange={setQuery} label="Search content" />}

      {sections.map((kind) => {
        // Where each is in the server's whole list, which is what is saved.
        const all = mods.flatMap((m, i) => ((m.kind ?? "mod") === kind ? [i] : []));
        const at = all.filter((i) => shown(mods[i].title, mods[i].project, mods[i].versionName));
        const inFolders = found.filter((f) => f.kind === kind && !listedAlready(f));
        const foundHere = inFolders.filter((f) => shown(f.title, f.path, f.version, f.about)).sort((a, b) => foundTitle(a).localeCompare(foundTitle(b), undefined, { sensitivity: "base" }));
        const name = kindNames[kind].toLowerCase();
        const onAdd = canEdit && takes.includes(kind) ? () => setAdding(kind) : undefined;
        // On a modpack, mods here are those added to the pack's own, and an
        // empty section is one quiet line.
        const extra = !!modpack && kind === "mod";
        const count = all.length + inFolders.length;
        if (modpack && count === 0) {
          return (
            <section key={kind} aria-label={kindNames[kind]}>
              <EmptySection text={extra ? "No mods added on top of the pack." : `No ${name}.`} addLabel={`Add ${name}`} onAdd={onAdd} />
            </section>
          );
        }
        return (
          <section key={kind} aria-label={kindNames[kind]} className="flex flex-col gap-2.5">
            <SectionHead title={extra ? "Mods added on top of the pack" : kindNames[kind]} count={count} addLabel={`Add ${name}`} onAdd={onAdd} />
            {count === 0 ? (
              <p className="text-[13px] text-muted">{`No ${name}.`}</p>
            ) : at.length + foundHere.length === 0 ? (
              <p className="text-[13px] text-muted">{`No ${name} match.`}</p>
            ) : (
              <ContentList
                mods={at.map((i) => mods[i])}
                all={mods}
                gameJava={server.java.game}
                showKind={false}
                note={(m) => modPortsNote(m, server.spec.ports)}
                found={foundHere}
                foundPicture={foundPicture}
                picture={uploadPicture}
                onRemoveFound={
                  canEdit
                    ? (f) =>
                        removeFound.mutate(f, {
                          onSuccess: (next) => {
                            applyServer(qc, next);
                            if (running) toast.info(`Removed ${foundTitle(f)}. Restart to apply.`);
                          },
                        })
                    : undefined
                }
                onRemove={canEdit ? (j) => update.mutate({ mods: mods.filter((_, i) => i !== at[j]) }) : undefined}
                extra={(m, j) =>
                  isCatalog(m.source) && searchable(m.source) ? (
                    <Button size="sm" disabled={!canEdit} onClick={() => setVersioning(at[j])} className="max-w-40">
                      <span className="truncate">{m.versionName || "Newest"}</span>
                    </Button>
                  ) : (
                    m.source === "upload" && m.versionName && <Chip className="max-w-40 truncate font-mono max-sm:hidden">{m.versionName}</Chip>
                  )
                }
              />
            )}
          </section>
        );
      })}

      <PackSection quiet={!!modpack} server={server} gameVersion={server.spec.modpack ? server.spec.modpack.gameVersion : server.spec.version === "LATEST" ? latest : server.spec.version} looking={looking} canEdit={canEdit} update={update} onChoose={() => setAdding("resourcepack")}
        onReplace={() => {
          setReplacing(true);
          setAdding("resourcepack");
        }}
        onVersion={() => setVersioning("pack")}
        suggest={canEdit && <PackFromModpack server={server} update={update} disabled={looking || update.isPending} onLooking={setLooking} />}
      />

      {adding && (
        <AddContentDialog
          software={server.spec}
          mods={mods}
          busy={update.isPending || needs.checking}
          description="Downloaded when the server next starts."
          onAdd={(ref) => changeMods([...mods, ref], ref, `Add ${ref.title || ref.project}?`)}
          onUpload={upload}
          start={adding}
          only
          pack={
            // With one there, another goes on top of it; the first is just the pack.
            server.spec.resourcePack?.url && !replacing
              ? {
                  current: server.spec.resourcePack,
                  onTop: true,
                  onPick: async (pack) => applyServer(qc, await api.post<Server>(`${serverPath(server.org, server.name)}/resource-packs/url`, { url: pack.url, sha1: pack.sha1, project: pack.project, formats: pack.formats })),
                  upload: { path: `${serverPath(server.org, server.name)}/resource-packs`, method: "POST", onDone: (next) => applyServer(qc, next) },
                }
              : {
                  current: server.spec.resourcePack,
                  onPick: (pack) => update.mutateAsync({ resourcePack: { ...pack, enforce: !!server.spec.resourcePack?.enforce, prompt: server.spec.resourcePack?.prompt ?? "" } }),
                  upload: { path: `${serverPath(server.org, server.name)}/resource-pack`, onDone: (next) => applyServer(qc, next) },
                }
          }
          onClose={() => {
            setAdding(null);
            setReplacing(false);
          }}
        />
      )}
      {versioning === "pack" && server.spec.resourcePack?.project && (
        <VersionDialog
          source={server.spec.resourcePack.project.source}
          title={server.spec.resourcePack.project.title || server.spec.resourcePack.project.id}
          project={server.spec.resourcePack.project.id}
          current={server.spec.resourcePack.project.version}
          filters={filtersFor(server.spec, "resourcepack", latest)}
          onClose={() => setVersioning(null)}
          onPick={async (v) => {
            const rp = server.spec.resourcePack;
            const project = rp?.project;
            if (!rp || !project) return;
            setVersioning(null);
            // Nothing else is done to the pack while its newest is looked up,
            // which would otherwise land after, and over, what was done.
            setLooking(true);
            try {
              const next = v ? await packOfVersion(v, project) : await newestPack(project, filtersFor(server.spec, "resourcepack", latest).gameVersion);
              await update.mutateAsync({ resourcePack: { ...next, enforce: !!rp.enforce, prompt: rp.prompt ?? "" } });
            } catch (err) {
              if (!(err instanceof ApiError)) toast.error(err instanceof Error ? err.message : "Something went wrong.");
            } finally {
              setLooking(false);
            }
          }}
        />
      )}
      {versionTarget && typeof versioning === "number" && (
        <VersionDialog
          source={isCatalog(versionTarget.source) ? versionTarget.source : undefined}
          title={versionTarget.title || versionTarget.project}
          project={versionTarget.project}
          current={versionTarget.version}
          filters={filtersFor(server.spec, versionTarget.kind ?? "mod", latest)}
          onClose={() => setVersioning(null)}
          onPick={(v) => {
            setMod(versioning, { version: v?.id ?? "", versionName: v?.version_number ?? "" });
            setVersioning(null);
          }}
        />
      )}
      {versioning === "modpack" && modpack && (
        <VersionDialog
          source={isCatalog(modpack.source) ? modpack.source : undefined}
          title={modpack.title || modpack.project}
          project={modpack.project}
          current={modpack.version}
          filters={{}}
          onClose={() => setVersioning(null)}
          onPick={(v) => {
            pickPack(v);
            setVersioning(null);
          }}
        />
      )}
      {needs.dialog}
      <NewerWorldConfirm
        open={!!olderPack}
        onOpenChange={(o) => !o && setOlderPack(null)}
        world={ranOn ?? ""}
        version={olderPack?.game ?? ""}
        action={`Change to ${olderPack?.name ?? "it"} anyway`}
        loading={update.isPending}
        onConfirm={() => olderPack?.go()}
      />
    </div>
  );
}

/**
 * Whether the panel adds what Modrinth content needs to the list, rather
 * than the server downloading it at each start: switched on once what that
 * adds and marks is seen, from a dry run of the same change.
 */
function NeededMods({ server }: { server: Server }) {
  const qc = useQueryClient();
  const path = serverPath(server.org, server.name);
  const own = (server.spec.env ?? []).some((e) => e.name === "MODRINTH_DOWNLOAD_DEPENDENCIES");
  const [plan, setPlan] = useState<ContentPlan | null>(null);
  const preview = useAction(() => api.patch<ContentPlan>(`${path}?dryRun=true`, { spec: { dependenciesListed: true } }));
  const apply = useAction((listed: boolean) => api.patch<Server>(path, { spec: { dependenciesListed: listed } }));
  const set = (listed: boolean) =>
    apply.mutate(listed, {
      onSuccess: (next) => {
        applyServer(qc, next);
        setPlan(null);
      },
    });
  return (
    <>
      <Toggle
        checked={!!server.spec.dependenciesListed && !own}
        disabled={preview.isPending || apply.isPending}
        onChange={(on) => (on ? preview.mutate(undefined, { onSuccess: setPlan }) : set(false))}
        label="Let the panel add needed mods"
        hint="What each mod needs is added to this list. Off, the server downloads it as it starts."
      />
      <NeedsConfirm
        title="Let the panel add needed mods?"
        description="Applies at the next start."
        action="Apply"
        adds="Adds"
        plan={plan}
        loading={apply.isPending}
        onClose={() => setPlan(null)}
        onConfirm={() => set(true)}
      />
    </>
  );
}

/**
 * The resource pack offered to players as they join, beside what is
 * installed, with whether it is required and what the game asks. Several
 * are joined into one, in an order, as in the game's own list of packs.
 */
function PackSection({
  quiet,
  server,
  gameVersion,
  looking,
  canEdit,
  update,
  onChoose,
  onReplace,
  onVersion,
  suggest,
}: { quiet: boolean; server: Server; gameVersion?: string; looking: boolean; canEdit: boolean; update: ReturnType<typeof useUpdateServer>; onChoose: () => void; onReplace: () => void; onVersion: () => void; suggest?: ReactNode }) {
  const qc = useQueryClient();
  const pack = server.spec.resourcePack?.url ? server.spec.resourcePack : null;
  const searchable = useSearchable();
  // An uploaded one takes its file with it, which only this does.
  const remove = useAction(() => api.del<Server>(`${serverPath(server.org, server.name)}/resource-pack`));
  const stack = pack?.stack?.length ? pack.stack : null;
  const order = useAction((order: string[]) => api.put<Server>(`${serverPath(server.org, server.name)}/resource-packs`, { order }));
  const [prompt, setPrompt] = useState(pack?.prompt ?? "");
  useEffect(() => setPrompt(pack?.prompt ?? ""), [pack?.prompt]);
  const change = (patch: Partial<ResourcePack>) => update.mutate({ resourcePack: patch as ResourcePack });
  // One change to it at a time: a prompt saved as its field is left is
  // done before the pack is replaced or removed, so neither undoes the other.
  const busy = update.isPending || remove.isPending || order.isPending || looking;
  if (quiet && !pack) {
    return (
      <section aria-label="Resource packs" className="flex flex-col gap-2">
        <EmptySection text="No resource packs." addLabel="Add resource pack" onAdd={canEdit ? onChoose : undefined} addDisabled={busy} />
        {suggest}
      </section>
    );
  }
  return (
    <section aria-label="Resource packs" className="flex flex-col gap-2.5">
      {/* Not while the pack is being changed: a version still being looked up would land over it. */}
      <SectionHead title="Resource packs" count={stack?.length} addLabel="Add resource pack" onAdd={canEdit ? onChoose : undefined} addDisabled={busy} />
      {suggest}
      {!pack ? (
        <p className="text-[13px] text-muted">None. A pack added here is offered to each player as they join.</p>
      ) : (
        <>
          {stack ? (
            <PackStack
              stack={stack}
              canEdit={canEdit}
              busy={update.isPending || remove.isPending || looking}
              onOrder={(shas) =>
                order.mutateAsync(shas).then((next) => {
                  applyServer(qc, next);
                  return (next.spec.resourcePack?.stack ?? []).map((p) => p.sha1);
                })
              }
            />
          ) : (
          <PackCard pack={pack} showKind={false}>
            {pack.project && searchable(pack.project.source) && (
              <Button size="sm" disabled={!canEdit || busy} onClick={onVersion} className="max-w-40">
                <span className="truncate">{pack.project.versionName || "Version"}</span>
              </Button>
            )}
            {canEdit && (
              <>
                <Button size="sm" disabled={busy} onClick={onReplace}>
                  Replace
                </Button>
                <Button
                  size="sm"
                  variant="danger"
                  aria-label="Remove the resource pack"
                  disabled={update.isPending || looking}
                  loading={remove.isPending}
                  onClick={() =>
                    remove.mutate(undefined, {
                      onSuccess: (next) => {
                        applyServer(qc, next);
                        toast.info("Resource pack removed");
                      },
                    })
                  }
                >
                  Remove
                </Button>
              </>
            )}
          </PackCard>
          )}
          {!stack && <PackFit pack={pack} version={gameVersion} />}
          <div className="flex flex-col gap-3 px-1">
            <Toggle checked={!!pack.enforce} disabled={!canEdit || busy} onChange={(enforce) => change({ enforce })} label="Required" hint="Players who decline the pack are disconnected." />
            <Field label="Prompt" hint="Shown when the game asks to download the pack.">
              {(id) => (
                <Input
                  id={id}
                  value={prompt}
                  disabled={!canEdit || busy}
                  onChange={(e) => setPrompt(e.target.value)}
                  onBlur={() => prompt !== (pack.prompt ?? "") && change({ prompt })}
                  onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
                  placeholder="A pack made for this world"
                />
              )}
            </Field>
          </div>
        </>
      )}
    </section>
  );
}

