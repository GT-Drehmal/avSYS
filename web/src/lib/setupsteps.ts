import { useQuery } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import { api, atLeast, type Invite, type Member, type Role, type SSHKey } from "./api";
import { keys, useBackupPolicy, useMe, useMeta, useServers } from "./queries";

// The steps of setting up that someone has yet to take, in an organization:
// worked out from what the panel holds, never ticked off by hand. Whether
// the list is hidden, and whether it was ever all done, is kept in this
// browser, for each person and organization: the panel keeps no other
// choices of a person's that a list of these could go with.

export interface SetupStep {
  key: "server" | "invite" | "snapshots" | "minecraft" | "two-factor" | "ssh-key";
  text: string;
  action: string;
  to: string;
}

const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  const fromOtherTab = (e: StorageEvent) => e.key?.startsWith("avsys.setup.") && l();
  window.addEventListener("storage", fromOtherTab);
  return () => {
    listeners.delete(l);
    window.removeEventListener("storage", fromOtherTab);
  };
};
const read = (key: string) => {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
};
const write = (key: string, value: string | null) => {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    // Not remembered, then.
  }
  changed();
};
const useStored = (key: string) => useSyncExternalStore(subscribe, () => read(key));

const hiddenKey = (user: string, org: string) => `avsys.setup.hidden.${user}.${org}`;
const doneKey = (user: string, org: string) => `avsys.setup.done.${user}.${org}`;
const terminalKey = (user: string) => `avsys.setup.terminal.${user}`;

/** Whether someone has hidden an organization's setup steps. */
export const useSetupHidden = (user: string | undefined, org: string) => useStored(hiddenKey(user ?? "", org)) === "1";
export const setSetupHidden = (user: string, org: string, hidden: boolean) => write(hiddenKey(user, org), hidden ? "1" : null);

/** Notes that someone has opened a server's terminal here: a sign they may want SSH too. */
export const sawTerminal = (user: string) => read(terminalKey(user)) !== "1" && write(terminalKey(user), "1");

const liveInvite = (i: Invite) => (!i.expiresAt || Date.parse(i.expiresAt) > Date.now()) && (i.maxUses === 0 || i.uses < i.maxUses);

/**
 * The steps left for whoever is signed in, in org, where they have role.
 * Empty once there are none, and from then on: a step undone later does not
 * bring the list back. Off, it asks for nothing.
 */
export function useSetupSteps(org: string, role: Role | undefined, on = true): SetupStep[] {
  const me = useMe().data;
  const meta = useMeta().data;
  const user = me?.user.id ?? "";
  const done = useStored(doneKey(user, org)) === "1";
  const terminal = useStored(terminalKey(user)) === "1";
  const active = on && !!me && !!org && !done;
  const admin = active && atLeast(role, "admin");
  const servers = useServers(org, admin);
  const policy = useBackupPolicy(org, admin && !!meta?.snapshots);
  // Kept apart from what the Members page loads, which loads them afresh;
  // changed there, these are asked for again with them.
  const members = useQuery({ queryKey: [...keys.members(org), "setup"], queryFn: () => api.get<Member[]>(`/orgs/${org}/members`), enabled: admin });
  const invites = useQuery({ queryKey: [...keys.invites(org), "setup"], queryFn: () => api.get<Invite[]>(`/orgs/${org}/invites`), enabled: admin });
  // SSH is for those who can open a server's shell, and is offered only to
  // those who have opened one here: most never need it.
  const sshOn = !!meta && meta.ssh.port > 0;
  const wantsSSH = active && sshOn && terminal && atLeast(role, "operator");
  const sshKeys = useQuery({ queryKey: ["ssh-keys"], queryFn: () => api.get<SSHKey[]>("/me/ssh-keys"), enabled: wantsSSH });

  const o = `/o/${org}`;
  const steps: (SetupStep | false)[] = !active || !me || !meta ? [] : [
    admin && servers.data?.length === 0 && { key: "server", text: "Make your first server", action: "Create", to: `${o}/new` },
    admin &&
      members.data?.length === 1 &&
      invites.data?.some(liveInvite) === false && { key: "invite", text: "Invite people to this organization", action: "Invite", to: `${o}/members?invite` },
    admin && policy.data?.enabled === false && { key: "snapshots", text: "Turn on daily snapshots", action: "Set up", to: `${o}/backups#schedule` },
    !me.minecraft && { key: "minecraft", text: "Link your Minecraft account", action: "Link", to: "/account#minecraft" },
    // Where everyone like them has to use it, they set it up before anything else.
    !me.twoFactor && !me.twoFactorRequired && { key: "two-factor", text: "Turn on two-factor", action: "Turn on", to: "/account#two-factor" },
    wantsSSH && sshKeys.data?.length === 0 && { key: "ssh-key", text: "Add an SSH key", action: "Add key", to: "/account#ssh-keys" },
  ];
  const left = steps.filter((s): s is SetupStep => !!s);
  const asked = (
    [
      [admin, servers],
      [admin && !!meta?.snapshots, policy],
      [admin, members],
      [admin, invites],
      [wantsSSH, sshKeys],
    ] as const
  ).flatMap(([on, q]) => (on ? [q] : []));
  // Shown once everything asked for has answered, so that steps do not
  // come in one by one; all done only when it has answered without fault.
  const answered = asked.every((q) => !q.isPending);
  const allDone = active && !!meta && left.length === 0 && asked.every((q) => q.isSuccess);
  useEffect(() => {
    if (allDone) write(doneKey(user, org), "1");
  }, [allDone, user, org]);
  return answered ? left : [];
}
