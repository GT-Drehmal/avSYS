import { useQuery } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import { api, atLeast, type Invite, type Member, type Role, type SSHKey } from "./api";
import { keys, useMe, useMeta, useServers } from "./queries";

// The steps of setting up that someone has yet to take, in an organization:
// worked out from what the panel holds, never ticked off by hand. Whether
// the list is hidden, and whether it was ever all done, is kept in this
// browser, for each person and organization: the panel keeps no other
// choices of a person's that a list of these could go with.

export interface SetupStep {
  key: "server" | "invite" | "minecraft" | "two-factor" | "ssh-key";
  text: string;
  action: string;
  to: string;
  done: boolean;
}

export interface SetupState {
  /** Every step that applies to them, done or not, in a fixed order; empty until all have answered. */
  steps: SetupStep[];
  /** All of them were done, before this visit: the list is gone for good. */
  finished: boolean;
  /** They have seen a step open here: only then does all done say All set. */
  seen: boolean;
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
const foldedKey = (user: string, org: string) => `avsys.setup.folded.${user}.${org}`;
const seenKey = (user: string, org: string) => `avsys.setup.seen.${user}.${org}`;

/** Whether someone has folded an organization's setup steps to their heading. */
export const useSetupFolded = (user: string | undefined, org: string) => useStored(foldedKey(user ?? "", org)) === "1";
export const setSetupFolded = (user: string, org: string, folded: boolean) => write(foldedKey(user, org), folded ? "1" : null);

/** Whether someone has hidden an organization's setup steps. */
export const useSetupHidden = (user: string | undefined, org: string) => useStored(hiddenKey(user ?? "", org)) === "1";
export const setSetupHidden = (user: string, org: string, hidden: boolean) => write(hiddenKey(user, org), hidden ? "1" : null);

/** Notes that someone has opened a server's terminal here: a sign they may want SSH too. */
export const sawTerminal = (user: string) => read(terminalKey(user)) !== "1" && write(terminalKey(user), "1");

const liveInvite = (i: Invite) => (!i.expiresAt || Date.parse(i.expiresAt) > Date.now()) && (i.maxUses === 0 || i.uses < i.maxUses);

/**
 * The setup steps for whoever is signed in, in org, where they have role.
 * Once all are done, that is noted as of visit: it says All set for the
 * rest of that visit, and the list is gone for good after it. A step undone
 * before then shows undone again. Off, it asks for nothing.
 */
export function useSetupSteps(org: string, role: Role | undefined, on = true, visit = ""): SetupState {
  const me = useMe().data;
  const meta = useMeta().data;
  const user = me?.user.id ?? "";
  const doneAt = useStored(doneKey(user, org));
  const finished = doneAt !== null && doneAt !== visit;
  const terminal = useStored(terminalKey(user)) === "1";
  const seen = useStored(seenKey(user, org)) === "1";
  const active = on && !!me && !!org && !finished;
  const admin = active && atLeast(role, "admin");
  const servers = useServers(org, admin);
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
  // Each that applies, with whether it is done; undefined where it could not be told.
  const all: [boolean, boolean | undefined, Omit<SetupStep, "done">][] =
    !active || !me || !meta
      ? []
      : [
          [admin, servers.data && servers.data.length > 0, { key: "server", text: "Make your first server", action: "Create", to: `${o}/new` }],
          [
            admin,
            members.data && invites.data && (members.data.length > 1 || invites.data.some(liveInvite)),
            { key: "invite", text: "Invite people to this organization", action: "Invite", to: `${o}/members?invite` },
          ],
          [true, !!me.minecraft, { key: "minecraft", text: "Link your Minecraft account", action: "Link", to: "/account#minecraft" }],
          // For those who run things. Where their role has to use it, they set it up before anything else.
          [admin && !me.twoFactorRequired, me.twoFactor, { key: "two-factor", text: "Turn on two-factor", action: "Turn on", to: "/account#two-factor" }],
          [wantsSSH, sshKeys.data && sshKeys.data.length > 0, { key: "ssh-key", text: "Add an SSH key", action: "Add key", to: "/account#ssh-keys" }],
        ];
  const steps = all.flatMap(([applies, done, step]) => (applies && done !== undefined ? [{ ...step, done }] : []));
  const asked = (
    [
      [admin, servers],
      [admin, members],
      [admin, invites],
      [wantsSSH, sshKeys],
    ] as const
  ).flatMap(([on, q]) => (on ? [q] : []));
  // Shown once everything asked for has answered, so that steps do not
  // come in one by one; all done only when it has answered without fault.
  const answered = asked.every((q) => !q.isPending);
  const allDone = active && !!visit && doneAt === null && steps.length > 0 && steps.every((s) => s.done) && asked.every((q) => q.isSuccess);
  const someOpen = active && !!visit && answered && steps.some((s) => !s.done);
  useEffect(() => {
    if (someOpen && !seen) write(seenKey(user, org), "1");
  }, [someOpen, seen, user, org]);
  useEffect(() => {
    // Someone who never saw a step open here, set up already, is shown nothing at all.
    if (allDone) write(doneKey(user, org), seen ? visit : "-");
  }, [allDone, seen, user, org, visit]);
  return { steps: answered ? steps : [], finished, seen };
}
