import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type ChangeEvent, useState } from "react";
import { api, type ExposeType, type Loader, type NodeInfo, type ServerDefaults } from "../lib/api";
import { difficulties, gameModes, parseProperties } from "../lib/properties";
import { keys, useAction, useServerDefaults } from "../lib/queries";
import { fromGigabytes, loaders, toGigabytes, useGameVersions } from "../lib/software";
import { toast } from "../lib/toast";
import { SavedListsField } from "./PlayerLists";
import { propertiesDocs } from "./ServerFields";
import { Button, Field, Input, Section, Select, Textarea } from "./ui";
import { VersionOptions } from "./VersionOptions";

/** The defaults as the fields have them: "" for the panel's own. */
interface Draft {
  loader: string;
  version: string;
  memory: string;
  storage: string;
  node: string;
  aikar: string;
  extraFlags: string;
  motd: string;
  gamemode: string;
  difficulty: string;
  viewDistance: string;
  simulationDistance: string;
  other: string;
  join: string;
  enforceWhitelist: string;
  autoOp: string;
  whitelistLists: string[];
  opLists: string[];
  expose: string;
  sleep: string;
  idleMinutes: string;
}

/** The fields that hold text. */
type TextKey = { [K in keyof Draft]: Draft[K] extends string ? K : never }[keyof Draft];

/** The server.properties entries with a field of their own here. */
const ownFields = ["motd", "gamemode", "difficulty", "view-distance", "simulation-distance"];

const yesNo = (b: boolean | undefined) => (b === undefined ? "" : String(b));

function draftOf(d: ServerDefaults): Draft {
  const p = d.properties ?? {};
  return {
    loader: d.loader ?? "",
    version: d.version ?? "",
    memory: toGigabytes(d.memory),
    storage: toGigabytes(d.storage),
    node: d.node ?? "",
    aikar: yesNo(d.aikarFlags),
    extraFlags: d.extraFlags ?? "",
    motd: p["motd"] ?? "",
    gamemode: p["gamemode"] ?? "",
    difficulty: p["difficulty"] ?? "",
    viewDistance: p["view-distance"] ?? "",
    simulationDistance: p["simulation-distance"] ?? "",
    other: Object.entries(p)
      .filter(([k]) => !ownFields.includes(k))
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
    join: d.join ?? "",
    enforceWhitelist: yesNo(d.enforceWhitelist),
    autoOp: d.autoOp ?? "",
    whitelistLists: d.whitelistLists ?? [],
    opLists: d.opLists ?? [],
    expose: d.expose ?? "",
    sleep: yesNo(d.sleep),
    idleMinutes: d.idleMinutes ? String(d.idleMinutes) : "",
  };
}

function defaultsOf(d: Draft): ServerDefaults {
  const properties: Record<string, string> = { ...parseProperties(d.other) };
  const set = (key: string, value: string) => {
    if (value.trim() !== "") properties[key] = value.trim();
  };
  set("motd", d.motd);
  set("gamemode", d.gamemode);
  set("difficulty", d.difficulty);
  set("view-distance", d.viewDistance);
  set("simulation-distance", d.simulationDistance);
  const bool = (s: string) => (s === "" ? undefined : s === "true");
  const text = (s: string) => s.trim() || undefined;
  return {
    loader: (d.loader || undefined) as Loader | undefined,
    version: text(d.version),
    memory: d.memory.trim() ? fromGigabytes(d.memory) : undefined,
    storage: d.storage.trim() ? fromGigabytes(d.storage) : undefined,
    node: text(d.node),
    aikarFlags: bool(d.aikar),
    extraFlags: text(d.extraFlags),
    properties: Object.keys(properties).length > 0 ? properties : undefined,
    join: (d.join || undefined) as ServerDefaults["join"],
    enforceWhitelist: bool(d.enforceWhitelist),
    autoOp: text(d.autoOp),
    whitelistLists: d.whitelistLists.length > 0 ? d.whitelistLists : undefined,
    opLists: d.opLists.length > 0 ? d.opLists : undefined,
    expose: (d.expose || undefined) as ExposeType | undefined,
    sleep: bool(d.sleep),
    idleMinutes: d.idleMinutes.trim() ? Number(d.idleMinutes) : undefined,
  };
}

/** Choices with the panel's own first, said to be the default, as "". */
function Choices({ choices, builtIn }: { choices: readonly (readonly [string, string])[]; builtIn: string }) {
  const own = choices.find(([v]) => v === builtIn)?.[1] ?? builtIn;
  return (
    <>
      <option value="">{own} (default)</option>
      {choices
        .filter(([v]) => v !== builtIn)
        .map(([v, label]) => (
          <option key={v} value={v}>
            {label}
          </option>
        ))}
    </>
  );
}

const onOff = [
  ["true", "On"],
  ["false", "Off"],
] as const;

const joins = [
  ["anyone", "Anyone with the address"],
  ["viewer", "Every member"],
  ["operator", "Operators and above"],
  ["admin", "Admins and above"],
  ["owner", "Owners"],
  ["list", "Only the whitelist"],
] as const;

const autoOps = [
  ["operator", "Operators and above"],
  ["admin", "Admins and above"],
  ["owner", "Owners"],
  ["off", "Nobody"],
] as const;

const exposes = [
  ["Router", "Shared address"],
  ["LoadBalancer", "A dedicated IP address"],
  ["NodePort", "A port on every node"],
  ["None", "Inside the cluster only"],
] as const;

/**
 * What the organization's New server form starts with. Each field left
 * empty is the panel's own, which it shows.
 */
export function NewServerDefaults({ org }: { org: string }) {
  const qc = useQueryClient();
  const saved = useServerDefaults(org);
  const [draft, setDraft] = useState<Draft | null>(null);
  const shown = draft ?? (saved.data ? draftOf(saved.data) : null);
  const versions = useGameVersions((shown?.loader || null) as Loader | null);
  const nodes = useQuery({ queryKey: ["nodes", ""], queryFn: () => api.get<{ nodes: NodeInfo[] }>("/nodes") });
  const save = useAction(() => api.put<ServerDefaults>(`/orgs/${org}/server-defaults`, defaultsOf(shown as Draft)));
  if (!shown) return null;
  const set = <K extends keyof Draft>(key: K, value: Draft[K]) => setDraft({ ...shown, [key]: value });
  const pick = (key: TextKey) => (e: ChangeEvent<HTMLSelectElement | HTMLInputElement | HTMLTextAreaElement>) => set(key, e.target.value);
  const nodeNames = (nodes.data?.nodes ?? []).map((n) => [n.name, n.name] as const);
  return (
    <Section region title="New servers" description="The New server form starts with these. Empty fields use the panel's defaults.">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(undefined, {
            onSuccess: (answer) => {
              qc.setQueryData(keys.serverDefaults(org), answer);
              setDraft(null);
              toast.info("Defaults saved");
            },
          });
        }}
      >
        <div className="grid grid-cols-2 gap-4">
          <Field label="Server type">
            {(id) => (
              <Select id={id} value={shown.loader} onChange={(e) => setDraft({ ...shown, loader: e.target.value, version: "" })}>
                <option value="">Choose each time (default)</option>
                {loaders.map((l) => (
                  <option key={l.id} value={l.id}>
                    {l.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label="Game version">
            {(id) => (
              <Select id={id} value={shown.version || "LATEST"} onChange={(e) => set("version", e.target.value === "LATEST" ? "" : e.target.value)}>
                <VersionOptions versions={versions.data} previews={false} keep={shown.version ? { value: shown.version, label: shown.version } : undefined} />
              </Select>
            )}
          </Field>
          <Field label="Memory (GB)">{(id) => <Input id={id} type="number" min={0.5} step={0.5} value={shown.memory} onChange={pick("memory")} placeholder="4" />}</Field>
          <Field label="Storage (GB)">{(id) => <Input id={id} type="number" min={1} step={1} value={shown.storage} onChange={pick("storage")} placeholder="10" />}</Field>
          <Field label="Node">
            {(id) => (
              <Select id={id} value={shown.node} onChange={pick("node")}>
                <Choices choices={shown.node && !nodeNames.some(([n]) => n === shown.node) ? [...nodeNames, [shown.node, shown.node]] : nodeNames} builtIn="Automatic" />
              </Select>
            )}
          </Field>
          <Field label="Aikar's flags">
            {(id) => (
              <Select id={id} value={shown.aikar} onChange={pick("aikar")}>
                <Choices choices={onOff} builtIn="true" />
              </Select>
            )}
          </Field>
        </div>
        <Field label="Extra JVM flags" hint="One per line.">
          {(id) => <Textarea id={id} rows={2} value={shown.extraFlags} onChange={pick("extraFlags")} placeholder="-XX:+AlwaysPreTouch" className="font-mono" spellCheck={false} />}
        </Field>
        <Field label="Message of the day">{(id) => <Input id={id} value={shown.motd} onChange={pick("motd")} placeholder="A Minecraft Server" />}</Field>
        <div className="grid grid-cols-2 gap-4">
          <Field label="Game mode">
            {(id) => (
              <Select id={id} value={shown.gamemode} onChange={pick("gamemode")}>
                <Choices choices={gameModes} builtIn="survival" />
              </Select>
            )}
          </Field>
          <Field label="Difficulty">
            {(id) => (
              <Select id={id} value={shown.difficulty} onChange={pick("difficulty")}>
                <Choices choices={difficulties} builtIn="easy" />
              </Select>
            )}
          </Field>
          <Field label="View distance">{(id) => <Input id={id} type="number" min={3} max={32} value={shown.viewDistance} onChange={pick("viewDistance")} placeholder="10" />}</Field>
          <Field label="Simulation distance">{(id) => <Input id={id} type="number" min={5} max={32} value={shown.simulationDistance} onChange={pick("simulationDistance")} placeholder="10" />}</Field>
        </div>
        <Field label="Other properties" docs={propertiesDocs} hint="One key=value per line.">
          {(id) => <Textarea id={id} rows={2} value={shown.other} onChange={pick("other")} placeholder="spawn-protection=0" className="font-mono" spellCheck={false} />}
        </Field>
        <div className="grid grid-cols-2 gap-4">
          <Field label="Who can join">
            {(id) => (
              <Select id={id} value={shown.join} onChange={pick("join")}>
                <Choices choices={joins} builtIn="viewer" />
              </Select>
            )}
          </Field>
          <Field label="Kick players taken off the whitelist">
            {(id) => (
              <Select id={id} value={shown.enforceWhitelist} onChange={pick("enforceWhitelist")}>
                <Choices choices={onOff} builtIn="true" />
              </Select>
            )}
          </Field>
          <Field label="Operators by role">
            {(id) => (
              <Select id={id} value={shown.autoOp} onChange={pick("autoOp")}>
                <Choices choices={autoOps} builtIn="operator" />
              </Select>
            )}
          </Field>
        </div>
        <SavedListsField org={org} title="Whitelist from saved lists" label="whitelist" value={shown.whitelistLists} onChange={(ids) => set("whitelistLists", ids)} />
        <SavedListsField org={org} title="Operators from saved lists" label="operators" value={shown.opLists} onChange={(ids) => set("opLists", ids)} />
        <div className="grid grid-cols-2 gap-4">
          <Field label="Connection">
            {(id) => (
              <Select id={id} value={shown.expose} onChange={pick("expose")}>
                <Choices choices={exposes} builtIn="Router" />
              </Select>
            )}
          </Field>
          <Field label="Sleep when empty">
            {(id) => (
              <Select id={id} value={shown.sleep} onChange={pick("sleep")}>
                <Choices choices={onOff} builtIn="false" />
              </Select>
            )}
          </Field>
          <Field label="After minutes with no players">{(id) => <Input id={id} type="number" min={1} value={shown.idleMinutes} onChange={pick("idleMinutes")} placeholder="15" />}</Field>
        </div>
        <div>
          <Button type="submit" variant="primary" disabled={draft === null} loading={save.isPending}>
            Save defaults
          </Button>
        </div>
      </form>
    </Section>
  );
}
