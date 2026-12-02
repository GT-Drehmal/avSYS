import { useQuery } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useState } from "react";
import { ListBar } from "../components/ListBar";
import { Picture } from "../components/Picture";
import { Button, Chip, Confirm, Loading, Section } from "../components/ui";
import { api, type UserSummary } from "../lib/api";
import { ago } from "../lib/format";
import { byText, byTime, type ListOptions, useList } from "../lib/list";
import { keys, useAction, useMe } from "../lib/queries";

const nameOf = (u: UserSummary) => u.displayName || u.username;

const options: ListOptions<UserSummary> = {
  said: (u) => [u.displayName, u.username, ...u.minecraft, ...u.orgs.map((o) => o.name), u.isAdmin && "admin"],
  sorts: [
    { key: "name", label: "Name", compare: byText(nameOf) },
    { key: "joined", label: "Joined", compare: byTime((u) => u.createdAt) },
  ],
  then: byText(nameOf),
};

/** Everyone with an account on the panel, for its administrator to delete any but their own. */
export function InstanceUsers() {
  const me = useMe().data!;
  const users = useQuery({ queryKey: keys.users, queryFn: () => api.get<UserSummary[]>("/users") });
  const list = useList(users.data ?? [], options);
  const [deleting, setDeleting] = useState<UserSummary | null>(null);
  const remove = useAction((id: string) => api.del(`/users/${id}`), [keys.users, ["members"]]);
  return (
    <Section title="Users" region description="Everyone with an account here.">
      {users.isPending ? (
        <Loading />
      ) : (
        <>
          <ListBar list={list} label="Search users" />
          {list.shown.length === 0 && <p className="rounded-lg border border-line bg-surface px-4 py-6 text-center text-[13px] text-muted">No users match.</p>}
          <ul aria-label="Users" className="overflow-hidden rounded-lg border border-line bg-surface empty:hidden">
            {list.shown.map((u) => (
              <li key={u.id} className="flex items-center gap-3 border-b border-line px-4 py-2.5 last:border-b-0">
                <Picture name={u.username} url={u.avatarUrl || undefined} size={28} shape="round" />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[13px] font-medium">
                    {nameOf(u)}
                    {u.id === me.user.id && <span className="ml-2 text-xs font-normal text-faint">you</span>}
                  </p>
                  <p className="truncate text-xs text-faint">
                    <span className="font-mono">{u.username}</span>
                    {u.orgs.length > 0 && ` · ${u.orgs.map((o) => `${o.name} (${o.role})`).join(", ")}`}
                    {u.minecraft.length > 0 && ` · ${u.minecraft.join(", ")} in game`}
                  </p>
                </div>
                {u.isAdmin && <Chip>admin</Chip>}
                <span className="text-xs text-faint max-sm:hidden">joined {ago(u.createdAt)}</span>
                {u.id !== me.user.id && (
                  <Button size="sm" variant="ghost" icon={<Trash2 className="size-3.5" />} aria-label={`Delete ${u.username}`} title="Delete account" onClick={() => setDeleting(u)} />
                )}
              </li>
            ))}
          </ul>
        </>
      )}
      <Confirm
        open={!!deleting}
        onOpenChange={() => setDeleting(null)}
        title={`Delete ${deleting ? nameOf(deleting) : ""}?`}
        description="Their account goes for good, with its sign-ins, sessions, tokens, SSH keys, two-factor, Minecraft accounts and the invite links they made. Their players come off the servers' whitelists and operators. The activity log keeps their name, and what they made stays."
        action="Delete account"
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id, { onSuccess: () => setDeleting(null) })}
      />
    </Section>
  );
}
