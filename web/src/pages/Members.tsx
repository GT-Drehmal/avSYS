import { useQuery } from "@tanstack/react-query";
import { KeyRound, Link2, Trash2 } from "lucide-react";
import { useState } from "react";
import { useParams, useSearchParams } from "react-router";
import { useOrg } from "../components/Shell";
import { ListBar } from "../components/ListBar";
import { Picture } from "../components/Picture";
import { mainAccount, PlayerHead } from "../components/PlayerLists";
import { Button, type Choice, Chip, Confirm, CopyText, Field, Input, Modal, Notice, PageHeader, Select, SelectMenu, Loading, Toggle } from "../components/ui";
import { api, atLeast, roles, roleSummary, type Invite, type Member, type Role } from "../lib/api";
import { ago } from "../lib/format";
import { keys, useAction, useMe, useMeta } from "../lib/queries";
import { byPlace, byText, byTime, type ListOptions, useList } from "../lib/list";

const inviteURL = (token: string) => `${location.origin}/invite/${token}`;

/** Each role, with a few words on what it can do. */
const roleChoices: Choice<Role>[] = (
  [
    ["viewer", "Sees servers and consoles"],
    ["operator", "Starts servers, runs commands"],
    ["admin", "Sets up servers and members"],
    ["owner", "Everything, even other owners"],
  ] as const
).map(([value, description]) => ({ value, label: value[0].toUpperCase() + value.slice(1), description }));

function InviteDialog({ org, myRole, onClose }: { org: string; myRole: Role; onClose: () => void }) {
  const [role, setRole] = useState<Role>("operator");
  const [expires, setExpires] = useState("168");
  const [maxUses, setMaxUses] = useState("1");
  const [created, setCreated] = useState<Invite | null>(null);
  const create = useAction(
    () => api.post<Invite>(`/orgs/${org}/invites`, { role, expiresInHours: Number(expires), maxUses: Number(maxUses) || 0 }),
    [keys.invites(org)],
  );
  if (created) {
    return (
      <Modal open onOpenChange={onClose} title="Invite link" description="Anyone with this link can join.">
        <div className="flex flex-col gap-4">
          <div className="rounded-md border border-line bg-bg px-3 py-2">
            <CopyText value={inviteURL(created.token)} className="text-xs" wrap />
          </div>
          <div className="flex justify-end">
            <Button variant="primary" onClick={onClose}>
              Done
            </Button>
          </div>
        </div>
      </Modal>
    );
  }
  return (
    <Modal open onOpenChange={onClose} title="Invite people">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate(undefined, { onSuccess: setCreated });
        }}
      >
        <Field label="Role" hint={roleSummary[role] + "."}>
          {(id) => (
            <Select id={id} value={role} onChange={(e) => setRole(e.target.value as Role)}>
              {roles.filter((r) => atLeast(myRole, r)).map((r) => (
                <option key={r} value={r}>
                  {r[0].toUpperCase() + r.slice(1)}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <div className="grid grid-cols-2 gap-4">
          <Field label="Expires">
            {(id) => (
              <Select id={id} value={expires} onChange={(e) => setExpires(e.target.value)}>
                <option value="24">In a day</option>
                <option value="168">In a week</option>
                <option value="720">In 30 days</option>
                <option value="0">Never</option>
              </Select>
            )}
          </Field>
          <Field label="Uses" hint="0 for unlimited.">
            {(id) => <Input id={id} type="number" min={0} value={maxUses} onChange={(e) => setMaxUses(e.target.value)} />}
          </Field>
        </div>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" loading={create.isPending}>
            Create link
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/**
 * A link for a member to set a new password with, as when they forgot
 * theirs, or to turn their two-factor off, as when they lost their phone:
 * for the panel's administrator to make and hand to them. With passwords
 * off, it can only turn two-factor off.
 */
function ResetDialog({ member, passwords, onClose }: { member: Member; passwords: boolean; onClose: () => void }) {
  const [chosen, setTwoFactorOff] = useState(false);
  const twoFactorOff = chosen || !passwords;
  const [made, setMade] = useState<{ url: string } | null>(null);
  const make = useAction(() => api.post<{ url: string }>(`/users/${member.userId}/reset-link`, { twoFactorOff }));
  const name = member.displayName || member.username;
  if (made) {
    return (
      <Modal open onOpenChange={onClose} title="Reset link" description={`Send this to ${name}. It works once, for 24 hours.`}>
        <div className="flex flex-col gap-4">
          <div className="rounded-md border border-line bg-bg px-3 py-2">
            <CopyText value={made.url} className="text-xs" wrap />
          </div>
          <Notice tone="info">Copy it now. It is not shown again.</Notice>
          <div className="flex justify-end">
            <Button variant="primary" onClick={onClose}>
              Done
            </Button>
          </div>
        </div>
      </Modal>
    );
  }
  return (
    <Modal
      open
      onOpenChange={onClose}
      title={passwords ? `Reset sign-in for ${name}?` : `Reset two-factor for ${name}?`}
      description={passwords ? "Makes a link to set a new password. Using it signs them out everywhere." : "Makes a link that turns their two-factor off. Using it signs them out everywhere."}
    >
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          make.mutate(undefined, { onSuccess: setMade });
        }}
      >
        {passwords && <Toggle checked={twoFactorOff} onChange={setTwoFactorOff} label="Turn off two-factor" hint="For a lost phone. Off when the link is used." />}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" loading={make.isPending}>
            Make link
          </Button>
        </div>
      </form>
    </Modal>
  );
}

export function Members() {
  const { org = "" } = useParams();
  const membership = useOrg();
  const me = useMe().data!;
  // A reset link sets a password; with passwords off, it only turns two-factor off.
  const passwords = useMeta().data?.passwords !== false;
  const canManage = atLeast(membership?.role, "admin");
  const isOwner = membership?.role === "owner";
  const members = useQuery({ queryKey: keys.members(org), queryFn: () => api.get<Member[]>(`/orgs/${org}/members`) });
  const invites = useQuery({ queryKey: keys.invites(org), queryFn: () => api.get<Invite[]>(`/orgs/${org}/invites`), enabled: canManage });
  // Linked to from the setup steps, it opens with the invite.
  const [params, setParams] = useSearchParams();
  const [inviting, setInviting] = useState(() => params.has("invite") && canManage);
  const [removing, setRemoving] = useState<Member | null>(null);
  const [resetting, setResetting] = useState<Member | null>(null);
  const options: ListOptions<Member> = {
    said: (m) => [m.displayName, m.username, inGame(m), m.role, m.userId === me.user.id && "you"],
    then: byText(nameOf),
    sorts: [
      { key: "name", label: "Name", compare: byText(nameOf) },
      { key: "role", label: "Role", compare: byPlace((m) => m.role, highestFirst) },
      { key: "joined", label: "Joined", compare: byTime((m) => m.joinedAt) },
    ],
    filters: [
      { key: "role", label: "Role", values: (m) => [m.role], name: (role) => role[0].toUpperCase() + role.slice(1), order: highestFirst },
      { key: "minecraft", label: "Minecraft", values: (m) => [inGame(m) ? "linked" : "unlinked"], name: (linked) => (linked === "linked" ? "Linked" : "Not linked"), order: ["linked", "unlinked"] },
    ],
  };
  const list = useList(members.data ?? [], options);
  const { shown } = list;

  const setRole = useAction(({ userId, role }: { userId: string; role: Role }) => api.patch(`/orgs/${org}/members/${userId}`, { role }), [keys.members(org)]);
  const remove = useAction((userId: string) => api.del(`/orgs/${org}/members/${userId}`), [keys.members(org), keys.me]);
  const revoke = useAction((token: string) => api.del(`/orgs/${org}/invites/${token}`), [keys.invites(org)]);

  if (members.isPending) return <Loading />;
  return (
    <>
      <PageHeader
        title="Members"
        description={membership?.name}
        actions={
          canManage && (
            <Button variant="primary" icon={<Link2 className="size-4" />} onClick={() => setInviting(true)}>
              Invite
            </Button>
          )
        }
      />
      <div className="mb-3">
        <ListBar list={list} label="Search members" />
      </div>
      {shown.length === 0 && <p className="rounded-lg border border-line bg-surface px-4 py-8 text-center text-[13px] text-muted">No members match.</p>}
      <ul className="overflow-hidden rounded-lg border border-line bg-surface empty:hidden">
        {shown.map((m) => {
          // Admins manage everyone below owner; owners manage everyone.
          const editable = canManage && (isOwner || m.role !== "owner");
          return (
            <li key={m.userId} className="flex items-center gap-3 border-b border-line px-4 py-2.5 last:border-b-0">
              <Picture name={m.username} url={m.avatarUrl || undefined} size={28} shape="round" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-[13px] font-medium">
                  {m.displayName || m.username}
                  {m.userId === me.user.id && <span className="ml-2 text-xs font-normal text-faint">you</span>}
                </p>
                <p className="flex min-w-0 items-center font-mono text-xs text-faint">
                  <span className="truncate">{m.username}</span>
                  {m.minecraftName && (
                    <span title="Minecraft accounts" className="flex min-w-0 items-center">
                      <span className="shrink-0 whitespace-pre"> · </span>
                      <span className="mr-1 flex shrink-0">
                        <PlayerHead player={mainAccount(m)} size={16} />
                      </span>
                      <span className="truncate">{inGame(m)} in game</span>
                    </span>
                  )}
                </p>
              </div>
              <span className="text-xs text-faint max-sm:hidden">joined {ago(m.joinedAt)}</span>
              {editable ? (
                <SelectMenu
                  value={m.role}
                  choices={roleChoices.filter((c) => isOwner || c.value !== "owner")}
                  onChange={(role) => setRole.mutate({ userId: m.userId, role })}
                  className="w-28"
                  aria-label={`Role of ${m.username}`}
                />
              ) : (
                <Chip>{m.role}</Chip>
              )}
              {me.user.isAdmin && m.userId !== me.user.id && (
                <Button size="sm" variant="ghost" icon={<KeyRound className="size-3.5" />} aria-label={`Reset sign-in for ${m.username}`} title="Reset sign-in" onClick={() => setResetting(m)} />
              )}
              {(editable || m.userId === me.user.id) && (
                <Button size="sm" variant="ghost" icon={<Trash2 className="size-3.5" />} aria-label={m.userId === me.user.id ? "Leave organization" : `Remove ${m.username}`} onClick={() => setRemoving(m)} />
              )}
            </li>
          );
        })}
      </ul>

      {canManage && invites.data && invites.data.length > 0 && (
        <section className="mt-10">
          <h2 className="mb-3 text-[13px] font-semibold">Invite links</h2>
          <ul className="overflow-hidden rounded-lg border border-line bg-surface">
            {invites.data.map((inv) => {
              const expired = inv.expiresAt !== null && new Date(inv.expiresAt) < new Date();
              const used = inv.maxUses > 0 && inv.uses >= inv.maxUses;
              return (
                <li key={inv.token} className="flex items-center gap-4 border-b border-line px-4 py-2.5 last:border-b-0">
                  <div className="min-w-0 flex-1">
                    <CopyText value={inviteURL(inv.token)} display={`…/invite/${inv.token.slice(0, 10)}…`} className="text-xs text-muted" />
                    <p className="mt-0.5 text-xs text-faint">
                      {expired ? "Expired" : used ? "Used up" : inv.expiresAt ? `Expires ${ago(inv.expiresAt)}` : "Never expires"} · used {inv.uses}
                      {inv.maxUses > 0 ? ` of ${inv.maxUses}` : " times"} · by {inv.createdBy}
                    </p>
                  </div>
                  <Chip>{inv.role}</Chip>
                  <Button size="sm" variant="ghost" loading={revoke.isPending && revoke.variables === inv.token} onClick={() => revoke.mutate(inv.token)}>
                    Revoke
                  </Button>
                </li>
              );
            })}
          </ul>
        </section>
      )}

      {inviting && membership && <InviteDialog org={org} myRole={membership.role} onClose={() => {
            setInviting(false);
            if (params.has("invite")) setParams({}, { replace: true });
          }} />}
      {resetting && <ResetDialog member={resetting} passwords={passwords} onClose={() => setResetting(null)} />}
      <Confirm
        open={!!removing}
        onOpenChange={() => setRemoving(null)}
        title={removing?.userId === me.user.id ? `Leave ${membership?.name}?` : `Remove ${removing?.username}?`}
        description={removing?.userId === me.user.id ? "You lose access to the organization's servers." : "They lose access to the organization's servers. Their account is kept."}
        action={removing?.userId === me.user.id ? "Leave" : "Remove"}
        loading={remove.isPending}
        onConfirm={() => removing && remove.mutate(removing.userId, { onSuccess: () => setRemoving(null) })}
      />
    </>
  );
}

/** The accounts a member plays as, the main one first: "Steve, SteveAlt". */
const nameOf = (m: Member) => m.displayName || m.username;
const highestFirst = [...roles].reverse();

function inGame(m: Member) {
  const names = (m.minecraftAccounts ?? []).map((a) => a.name);
  return names.length > 0 ? names.join(", ") : m.minecraftName;
}
