import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, ApiError, atLeast, type LibraryWorld, type Server, type Snapshot, type SnapshotDetail } from "../lib/api";
import { keys } from "../lib/queries";
import { toast } from "../lib/toast";
import { Button, Field, Input, Modal, Notice } from "./ui";
import { NotesField } from "./Notes";
import { useServerWorlds, useSnapshotWorlds, WorldInPicker, worldLabel } from "./ServerWorlds";
import { GroupField } from "./Groups";
import { useOrg } from "./Shell";

/**
 * Puts a server's world in the organization's library, as it is now (a
 * snapshot is taken first), or a snapshot's: its main one, or another by its
 * folder.
 */
export function SaveWorld({ org, server, snapshot, level, named: given, onClose }: { org: string; server?: Server; snapshot?: Snapshot; level?: string; named?: string; onClose: () => void }) {
  const qc = useQueryClient();
  // Its worlds, to pick one of where none was named: the main one to begin with.
  const fromServer = useServerWorlds(server);
  const fromSnapshot = useSnapshotWorlds(org, server ? undefined : snapshot);
  const worlds = level ? [] : ((server ? fromServer.data : fromSnapshot.data) ?? []);
  const [chosen, setChosen] = useState<string | null>(null);
  const picked = worlds.find((w) => w.level === chosen) ?? worlds.find((w) => w.main);
  const other = level ?? (picked && !picked.main ? picked.level : undefined);
  const owner = server ? server.spec.displayName || server.name : (snapshot?.server ?? "");
  const named = given || (picked && !picked.main ? worldLabel(picked) : owner);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  // Until changed here, the group of the server it is saved from.
  const [group, setGroup] = useState<string | null>(null);
  const membership = useOrg();
  // A snapshot's world is in the group its server is in now.
  const detail = useQuery({
    queryKey: ["snapshot", org, snapshot?.id],
    queryFn: () => api.get<SnapshotDetail>(`/orgs/${org}/snapshots/${snapshot?.id}`),
    enabled: !server && !!snapshot,
    retry: false,
  });
  const inherited = server ? server.group : (detail.data?.group ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      const made = await api.post<LibraryWorld>(`/orgs/${org}/worlds`, { name: name.trim() || named, description, ...(server ? { server: server.name } : { snapshot: snapshot?.id }), ...(other ? { level: other } : {}), group: group ?? inherited });
      await qc.invalidateQueries({ queryKey: keys.worlds(org) });
      if (server) void qc.invalidateQueries({ queryKey: keys.snapshots(org) });
      toast.info(`Saving ${made.name} to Worlds`);
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save the world.");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open
      onOpenChange={(o) => !o && !busy && onClose()}
      title="Save world to library"
      description={server ? "A snapshot of the server is taken first, and the world is saved from that." : "The snapshot's world is kept in Worlds, to start servers from."}
    >
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        {worlds.length > 0 && picked && (
          <div className="flex flex-col gap-1.5">
            <p className="text-[13px] font-medium">World</p>
            <WorldInPicker worlds={worlds} picked={picked.level} onPick={(w) => setChosen(w.level)} />
          </div>
        )}
        <Field label="Name">{(id) => <Input id={id} maxLength={60} value={name} placeholder={named} onChange={(e) => setName(e.target.value)} />}</Field>
        <NotesField value={description} onChange={setDescription} />
        <GroupField org={org} value={group ?? inherited} onChange={setGroup} canManage={atLeast(membership?.role, "admin")} />
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" loading={busy}>
            Save
          </Button>
        </div>
      </form>
    </Modal>
  );
}
