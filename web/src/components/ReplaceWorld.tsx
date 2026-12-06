import { useQueryClient } from "@tanstack/react-query";
import { Download, Trash2 } from "lucide-react";
import { useRef, useState } from "react";
import { api, ApiError, type LibraryWorld, qs, serverPath, type Server, type ServerWorld, snapshotIcon, type Template, worldIcon } from "../lib/api";
import { ArchiveError } from "../lib/archive";
import { bytes } from "../lib/format";
import { keys, useMeta, useUpdateServer, useWorlds, watchReplace } from "../lib/queries";
import { useGameVersions } from "../lib/software";
import { type FoundWorld, inspectWorld } from "../lib/serverImport";
import { levelTypes } from "../lib/properties";
import { newerThan, newerWorldWarning, runsOn, worldSummary } from "../lib/worlds";
import { packTitle } from "./Content";
import { McText } from "./McText";
import { NewerWorldConfirm } from "./NewerWorld";
import { Picture } from "./Picture";
import { libraryWorldOf, useWorldFacts, WorldNow } from "./WorldNow";
import { levelSetting, ServerWorlds, useServerWorlds, withLevel, worldLabel } from "./ServerWorlds";
import { SaveWorld } from "./SaveWorld";
import { TemplatePicker, WorldPicker } from "./StartPicker";
import { Button, ButtonLink, Confirm, cx, Field, Input, Modal, Notice, Select, Toggle } from "./ui";
import { cancelled, UploadProgress, useUpload } from "./Uploading";

/** How a new world is to be made, as the server's settings have it to begin with. */
const madeOf = (p: Record<string, string> | undefined) => ({
  seed: "",
  levelType: p?.["level-type"] ?? "",
  structures: p?.["generate-structures"] !== "false",
  hardcore: p?.["hardcore"] === "true",
});

/** A folder name for a world called this: its letters and digits, the rest as _. */
export const folderFor = (name: string) =>
  name
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^A-Za-z0-9_-]+/g, "_")
    .replace(/^[_.-]+|_+$/g, "")
    .slice(0, 60);

/** Why a world cannot go in a new folder of this name, if it cannot. */
function badFolder(folder: string, worlds: ServerWorld[]): string | null {
  const f = folder.trim();
  if (!f) return "Name the folder.";
  if (f.startsWith(".") || /[/\\]/.test(f) || f.length > 100) return "Use letters, digits, _ and -.";
  if (worlds.some((w) => w.level === f || (w.with ?? []).includes(f))) return "There is a world in that folder.";
  // Its Nether and End go beside it, where another world may be.
  if (worlds.some((w) => [`${f}_nether`, `${f}_the_end`].some((b) => w.level === b || (w.with ?? []).includes(b)))) return "There is a world beside that folder.";
  return null;
}

/**
 * What a server's world is, and puts another in its place while it is
 * stopped: a new one, one from the organization's library, or one of one's
 * own, a save or a world folder in an archive. One from the library can be
 * put back as it is there. A snapshot is taken first, so it can be undone
 * from the server's backups.
 */
export function ReplaceWorld({ server }: { server: Server }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const meta = useMeta().data;
  // A new one, one of one's own, uploaded, or one from the organization's library.
  const [from, setFrom] = useState<"new" | "upload" | "library" | "template">("upload");
  // A template's own world.
  const [theirs, setTheirs] = useState<Template | null>(null);
  const [made, setMade] = useState(() => madeOf(server.spec.properties));
  const [picked, setPicked] = useState<LibraryWorld | null>(null);
  // The resource pack the world from the library names, given with it unless switched off.
  const [withPack, setWithPack] = useState(true);
  const [file, setFile] = useState<File | null>(null);
  const [world, setWorld] = useState<FoundWorld | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // A world from a newer version than the server runs: asked about first.
  const [asking, setAsking] = useState(false);
  const { sending, sendParts, cancel } = useUpload();
  const reads = useRef(0);
  // The library world it came from, while the library has it: it can be put back.
  const origin = server.spec.worldOrigin;
  const library = useWorlds(server.org, !!meta?.snapshots && origin?.kind === "library");
  const back = libraryWorldOf(origin, library.data);
  // Putting that one back: the same as picking it from the library.
  const [puttingBack, setPuttingBack] = useState(false);
  // The worlds in its folder, and the one replaced: the main one, another by
  // its folder, or "" for a new one beside them, in a folder named here.
  const worldList = useServerWorlds(server);
  const worlds = worldList.data ?? [];
  const mainLevel = worlds.find((w) => w.main)?.level ?? levelSetting(server) ?? "world";
  const [into, setInto] = useState<string | null>(null);
  const target = into ?? mainLevel;
  const adding = target === "";
  const [folder, setFolder] = useState("");
  const [folderTouched, setFolderTouched] = useState(false);
  const isMain = target === mainLevel;
  const targetWorld = worlds.find((w) => w.level === target);
  const stopped = server.spec.state === "Stopped" && server.status.phase === "Stopped";
  // Stopped, but held while the panel works on its files, which it says.
  const held = stopped && server.status.message ? server.status.message : null;

  const pick = async (picked: File | undefined) => {
    setWorld(null);
    setError(null);
    setFile(picked ?? null);
    if (!picked) return;
    const read = ++reads.current;
    try {
      const found = await inspectWorld(picked);
      if (read === reads.current) {
        setWorld(found);
        if (!folderTouched) setFolder(folderFor(found.name || picked.name.replace(/\.(zip|tar|tar\.gz|tgz)$/i, "")));
      }
    } catch (err) {
      if (read === reads.current) setError(err instanceof ArchiveError ? err.message : "Could not read this archive.");
    }
  };

  const close = (o: boolean) => {
    // An upload under way is stopped by Cancel on it, not by closing.
    if (busy) return;
    setOpen(o);
    if (!o) {
      setFile(null);
      setWorld(null);
      setPicked(null);
      setTheirs(null);
      setWithPack(true);
      setFrom("upload");
      setMade(madeOf(server.spec.properties));
      setError(null);
      setPuttingBack(false);
      setInto(null);
      setFolder("");
      setFolderTouched(false);
    }
  };

  /** Replaces this world, or with "" adds one beside them. */
  const openFor = (level: string) => {
    setInto(level);
    if (level !== mainLevel && from === "new") setFrom("upload");
    setOpen(true);
  };
  const pickLibrary = (w: LibraryWorld | null) => {
    setPicked(w);
    if (w && !folderTouched) setFolder(folderFor(w.name));
  };
  const pickTemplate = (t: Template | null) => {
    setTheirs(t);
    if (t && !folderTouched) setFolder(folderFor(t.ownWorld?.name || t.name));
  };

  // The world the library one went into, which may no longer be the main one.
  const backInto = origin?.level || mainLevel;
  const putBack = () => {
    if (!back) return;
    setFrom("library");
    setPicked(back);
    setPuttingBack(true);
    setInto(backInto);
    setOpen(true);
  };

  const replace = async (sure = false) => {
    if (!ready) return;
    if (newer && !sure) return setAsking(true);
    setAsking(false);
    // Said to be meant once asked; the panel refuses it otherwise.
    const meant = newer ? { newerWorld: "true" } : {};
    // Which world: none named for the main one.
    const level = isMain ? {} : { level: adding ? folder.trim() : target };
    setBusy(true);
    setError(null);
    // Answered once the archive is in. The panel does the rest, which the
    // server's page shows, and this tab says how it went.
    const watch = watchReplace(server.org, server.name, server.spec.displayName || server.name);
    try {
      const path = serverPath(server.org, server.name);
      if (from === "new") {
        // Made with these when the server next starts; left out, the game's own.
        const properties = {
          "level-seed": made.seed.trim() || null,
          "level-type": made.levelType || null,
          "generate-structures": made.structures ? null : "false",
          hardcore: made.hardcore ? "true" : null,
        };
        await api.put<Server>(`${path}/import?${qs({ world: "new", replace: "true" })}`, { properties });
      } else if (from === "template" && theirs) await api.put<Server>(`${path}/import?${qs({ world: "true", replace: "true", ...level, template: theirs.id, ...(theirs.ownWorld?.resourcePack && withPack ? { pack: "true" } : {}), ...meant })}`, undefined);
      else if (from === "library" && picked) await api.put<Server>(`${path}/import?${qs({ world: "true", replace: "true", ...level, library: picked.id, ...(picked.resourcePack && withPack ? { pack: "true" } : {}), ...meant })}`, undefined);
      else if (file && world) await sendParts<Server>(file.name, path, file, (upload) => api.put<Server>(`${path}/import?${qs({ root: world.root, world: "true", replace: "true", ...level, version: world.version, ...meant, from: "upload", file: file.name, upload, size: file.size })}`, {}));
      watch.taken();
      setBusy(false);
      close(false);
    } catch (err) {
      watch.refused();
      setBusy(false);
      setError(cancelled(err) ? "The upload was stopped. Nothing was changed." : err instanceof ApiError ? err.message : puttingBack ? "Could not put the world back." : "Could not replace the world.");
    } finally {
      void qc.invalidateQueries({ queryKey: keys.servers(server.org) });
      void qc.invalidateQueries({ queryKey: keys.snapshots(server.org) });
    }
  };

  // Told newer by the order the game's versions came out in, newest first.
  const versions = useGameVersions();
  // A modpack's is the one the pack is built for.
  const version = runsOn(server.spec, versions.data?.latest) ?? "";
  const order = versions.data?.ordered ?? [];
  const given = from === "library" ? picked?.version : from === "template" ? theirs?.ownWorld?.version : from === "upload" ? world?.version : undefined;
  const newer = newerThan(order, given, version);
  const folderProblem = adding ? badFolder(folder, worlds) : null;
  const ready = !folderProblem && (from === "new" || (from === "library" ? !!picked : from === "template" ? !!theirs : !!world && !!file));
  const segment = (on: boolean) => cx("h-7 rounded-sm px-3 text-xs font-medium", on ? "bg-hover text-fg" : "text-muted hover:text-fg");
  const action = puttingBack ? "Put back" : adding ? "Add the world" : isMain ? "Replace the world" : "Replace";
  const title = server.spec.displayName || server.name;

  // Downloaded as it is now, running or stopped, while its files can be read.
  const facts = useWorldFacts(server);
  const phase = server.status.phase ?? "";
  const noDownload = server.unfinished
    ? "The server's files are not all in."
    : !["Running", "Stopped", "Sleeping"].includes(phase)
      ? "Wait for the server to start or stop."
      : facts.isError
        ? "Can't reach the server's files."
        : facts.data && !facts.data.exists
          ? "No world yet."
          : null;

  // Deleted: a new world in its place, made as the server's settings say when it next starts.
  // The world being deleted: the main one, or another.
  const [deleting, setDeleting] = useState<{ main: boolean; level: string; label: string } | null>(null);
  const deletingMain = !!deleting?.main;
  const [removing, setRemoving] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const deleteWorld = async () => {
    setRemoving(true);
    setDeleteError(null);
    const watch = watchReplace(server.org, server.name, title, true);
    try {
      const level = deletingMain || !deleting ? {} : { level: deleting.level };
      await api.put<Server>(`${serverPath(server.org, server.name)}/import?${qs({ world: "new", replace: "true", ...level })}`, undefined);
      watch.taken();
      setDeleting(null);
    } catch (err) {
      watch.refused();
      setDeleteError(err instanceof ApiError ? err.message : "Could not delete the world.");
    } finally {
      setRemoving(false);
      void qc.invalidateQueries({ queryKey: keys.servers(server.org) });
      void qc.invalidateQueries({ queryKey: keys.snapshots(server.org) });
    }
  };

  // Saved to the library from here, one world at a time.
  const [saving, setSaving] = useState<ServerWorld | null>(null);
  // Made the main one: the server opens it from its next start.
  const update = useUpdateServer(server.org, server.name);
  const knownLevel = levelSetting(server) !== null;
  const actions = {
    noDownload,
    canChange: stopped && !held,
    canMakeMain: knownLevel && !update.isPending,
    canSave: !!meta?.snapshots,
    onReplace: openFor,
    onDelete: (w: ServerWorld) => setDeleting({ main: w.main, level: w.level, label: worldLabel(w) }),
    onSave: setSaving,
    onMakeMain: (w: ServerWorld) => update.mutate({ env: withLevel(server, w.level) }),
  };

  return (
    <>
      <WorldNow server={server} library={!origin?.level || origin.level === mainLevel ? back : null} mainLevel={mainLevel} />
      <div className="flex flex-wrap items-center gap-3">
        {noDownload ? (
          <Button icon={<Download className="size-3.5" />} disabled>
            Download
          </Button>
        ) : (
          <ButtonLink href={`/api/v1${serverPath(server.org, server.name)}/world/archive${worldList.data ? `?${qs({ level: mainLevel })}` : ""}`} download icon={<Download className="size-3.5" />}>
            Download
          </ButtonLink>
        )}
        <Button onClick={() => setOpen(true)} disabled={!stopped || !!held}>
          Replace the world
        </Button>
        {back && (
          <Button onClick={putBack} disabled={!stopped || !!held}>
            Put back {back.name}
          </Button>
        )}
        <Button variant="danger" icon={<Trash2 className="size-3.5" />} onClick={() => setDeleting({ main: true, level: mainLevel, label: title })} disabled={!stopped || !!held}>
          Delete the world
        </Button>
      </div>
      {(noDownload || !stopped || held) && (
        <div className="flex flex-col gap-0.5 text-xs text-muted" data-testid="world-why">
          {noDownload && <p>{noDownload}</p>}
          {!stopped && <p>Stop the server to replace or delete the world.</p>}
          {held && <p>{held}</p>}
        </div>
      )}
      {worlds.length > 0 && (
        <>
          <ServerWorlds server={server} worlds={worlds} actions={actions} />
          <div>
            <Button onClick={() => openFor("")} disabled={!stopped || !!held}>
              Add a world
            </Button>
          </div>
        </>
      )}
      {saving && <SaveWorld org={server.org} server={server} level={saving.main ? undefined : saving.level} named={worldLabel(saving)} onClose={() => setSaving(null)} />}
      <Confirm
        open={!!deleting}
        onOpenChange={(o) => {
          if (removing) return;
          if (!o) setDeleting(null);
          setDeleteError(null);
        }}
        title={deletingMain ? `Delete the world of ${title}?` : `Delete ${deleting?.label ?? "the world"}?`}
        description={deletingMain ? "A snapshot is taken first, so it can be put back from Backups. The next start makes a new world." : "A snapshot is taken first, so it can be put back from Backups."}
        action="Delete the world"
        loading={removing}
        onConfirm={() => void deleteWorld()}
      >
        {deleteError && <Notice tone="danger">{deleteError}</Notice>}
      </Confirm>
      <Modal
        open={open}
        onOpenChange={close}
        title={puttingBack && picked ? `Put back ${picked.name}?` : adding ? "Add a world" : isMain ? "Replace the world?" : `Replace ${targetWorld ? worldLabel(targetWorld) : target}?`}
        description={adding ? "It goes beside the server's other worlds. A snapshot is taken first." : "A snapshot is taken first. The server's other files stay as they are."}
      >
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            // Shown over the server's settings, whose own form it is within
            // as React sees it: those are not saved with it.
            e.stopPropagation();
            void replace();
          }}
        >
          {meta?.snapshots && !puttingBack && (
            <div role="group" aria-label="World" className="flex w-fit flex-wrap gap-1 rounded-md border border-line bg-bg p-0.5">
              {isMain && (
                <button type="button" aria-pressed={from === "new"} className={segment(from === "new")} disabled={busy} onClick={() => setFrom("new")}>
                  New world
                </button>
              )}
              <button type="button" aria-pressed={from === "library"} className={segment(from === "library")} disabled={busy} onClick={() => setFrom("library")}>
                Library world
              </button>
              <button type="button" aria-pressed={from === "template"} className={segment(from === "template")} disabled={busy} onClick={() => setFrom("template")}>
                Template world
              </button>
              <button type="button" aria-pressed={from === "upload"} className={segment(from === "upload")} disabled={busy} onClick={() => setFrom("upload")}>
                Upload world
              </button>
            </div>
          )}
          {from === "new" ? (
            <div className="flex flex-col gap-4">
              <div className="grid grid-cols-2 gap-4">
                <Field label="World type">
                  {(id) => (
                    <Select id={id} value={made.levelType} disabled={busy} onChange={(e) => setMade((m) => ({ ...m, levelType: e.target.value }))}>
                      <option value="">Default</option>
                      {levelTypes.map(([value, label]) => (
                        <option key={value} value={value}>
                          {label}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
                <Field label="Seed">
                  {(id) => <Input id={id} value={made.seed} disabled={busy} onChange={(e) => setMade((m) => ({ ...m, seed: e.target.value }))} placeholder="Random" className="font-mono" spellCheck={false} />}
                </Field>
              </div>
              <Toggle checked={made.structures} disabled={busy} onChange={(on) => setMade((m) => ({ ...m, structures: on }))} label="Generate structures" />
              <Toggle checked={made.hardcore} disabled={busy} onChange={(on) => setMade((m) => ({ ...m, hardcore: on }))} label="Hardcore" hint="Hard difficulty. Players who die become spectators." />
            </div>
          ) : from === "template" ? (
            theirs ? (
              <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                <Picture name={theirs.name} url={theirs.current ? snapshotIcon(server.org, theirs.current.id) : undefined} size={32} />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">{theirs.ownWorld?.name || theirs.name}</p>
                  <p className="truncate text-xs text-muted" data-testid="world-summary">
                    {[`From ${theirs.name}`, theirs.ownWorld?.version ? `last opened in ${theirs.ownWorld.version}` : null, theirs.ownWorld ? bytes(theirs.ownWorld.size) : null].filter(Boolean).join(" · ")}
                  </p>
                </div>
                <Button size="sm" disabled={busy} onClick={() => setTheirs(null)}>
                  Change
                </Button>
              </div>
            ) : (
              <TemplatePicker org={server.org} onPick={pickTemplate} only={(t) => !!t.ownWorld && !t.settingsOnly} />
            )
          ) : from === "library" ? (
            picked ? (
              <div className="flex items-center gap-3 rounded-md border border-accent bg-accent-wash px-3 py-2.5">
                <Picture name={picked.name} url={worldIcon(server.org, picked.id)} size={32} />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">{picked.name}</p>
                  <p className="truncate text-xs text-muted" data-testid="world-summary">
                    {worldSummary(picked)}
                  </p>
                </div>
                {!puttingBack && (
                  <Button size="sm" disabled={busy} onClick={() => setPicked(null)}>
                    Change
                  </Button>
                )}
              </div>
            ) : (
              <WorldPicker org={server.org} onPick={pickLibrary} />
            )
          ) : (
          <>
          <label className="flex flex-col gap-1.5 text-[13px]">
            <span className="font-medium">World archive</span>
            <input
              type="file"
              accept=".zip,.tar,.tar.gz,.tgz"
              disabled={busy}
              onChange={(e) => void pick(e.target.files?.[0])}
              className="text-xs text-muted file:mr-3 file:rounded-md file:border file:border-line-strong file:bg-raised file:px-3 file:py-1.5 file:text-fg"
            />
          </label>
          {world && (
            <p className="text-[13px] text-muted" data-testid="world-summary">
              World "<McText text={world.level ?? world.name} />"{world.version ? ` · last opened in ${world.version}` : ""} · {bytes(world.size)}
            </p>
          )}
          </>
          )}
          {from === "template" && theirs?.ownWorld?.resourcePack && (
            <Toggle
              checked={withPack}
              onChange={setWithPack}
              disabled={busy}
              label="Use the world's resource pack"
              hint={`${packTitle(theirs.ownWorld.resourcePack)}.${server.spec.resourcePack?.url ? " Replaces the server's resource pack." : ""}`}
            />
          )}
          {from === "library" && picked?.resourcePack && (
            <Toggle
              checked={withPack}
              onChange={setWithPack}
              disabled={busy}
              label="Use the world's resource pack"
              hint={`${packTitle(picked.resourcePack)}.${server.spec.resourcePack?.url ? " Replaces the server's resource pack." : ""}`}
            />
          )}
          {from !== "new" && !puttingBack && worlds.length > 0 && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="In place of">
                {(id) => (
                  <Select id={id} value={target} disabled={busy} onChange={(e) => setInto(e.target.value)}>
                    {worlds.map((w) => (
                      <option key={w.level} value={w.level}>
                        {worldLabel(w)}
                        {w.main ? " (main)" : ""}
                      </option>
                    ))}
                    <option value="">None, add it</option>
                  </Select>
                )}
              </Field>
              {adding && (
                <Field label="Folder" hint={folder ? folderProblem : null}>
                  {(id) => (
                    <Input
                      id={id}
                      value={folder}
                      disabled={busy}
                      maxLength={100}
                      onChange={(e) => {
                        setFolder(e.target.value);
                        setFolderTouched(true);
                      }}
                      className="font-mono"
                      spellCheck={false}
                    />
                  )}
                </Field>
              )}
            </div>
          )}
          {newer && given && <Notice tone="warn">{newerWorldWarning(given, version)}</Notice>}
          {error && <Notice tone="danger">{error}</Notice>}
          {sending && <UploadProgress sending={sending} onCancel={cancel} />}
          <div className="flex justify-end gap-2">
            <Button onClick={() => close(false)} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="danger" disabled={!ready} loading={busy}>
              {action}
            </Button>
          </div>
        </form>
      </Modal>
      <NewerWorldConfirm
        open={asking}
        onOpenChange={setAsking}
        world={given ?? ""}
        version={version}
        action={`${action} anyway`}
        loading={busy}
        onConfirm={() => void replace(true)}
      />
    </>
  );
}
