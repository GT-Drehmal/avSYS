# API reference

The web UI is a client of this API, so anything it does can be scripted.
This page lists every route the panel serves. A test
(`internal/api/docs_test.go`) fails when a route is served without a
heading here.

- [Conventions](#conventions)
- [Sign-in and the public routes](#sign-in-and-the-public-routes)
- [Your account](#your-account)
- [The instance](#the-instance)
- [Organizations](#organizations)
- [Snapshots and backups](#snapshots-and-backups)
- [Recently deleted](#recently-deleted)
- [Templates](#templates)
- [Uploads](#uploads)
- [Saved player lists](#saved-player-lists)
- [World library](#world-library)
- [Servers](#servers)
- [A server's content](#a-servers-content)
- [A server's console, logs and players](#a-servers-console-logs-and-players)
- [A server's snapshots and operations](#a-servers-snapshots-and-operations)
- [A server's terminal, picture and resource pack](#a-servers-terminal-picture-and-resource-pack)
- [A server's files](#a-servers-files)
- [Live events](#live-events)
- [Catalog](#catalog)
- [Outside the API](#outside-the-api)

## Conventions

### Base address

Every route below is under `/api/v1`: `GET /me` is
`https://panel.example.com/api/v1/me`.

### Signing in

Two ways, both as the person they belong to:

- **An API token**, for scripts. Make one under **Account → API tokens**
  (or with [`POST /me/tokens`](#post-metokens)) and send it as
  `Authorization: Bearer avsys_...`. A token carries everything its owner
  may do. The panel keeps only a hash of it; it is shown once.
- **A session cookie**, `avsys_session`, which the browser gets from
  signing in. It lasts 30 days from sign-in, is `HttpOnly` and
  `SameSite=Lax`, and is `Secure` when the panel's address is `https://`.

A request with a token is never also read as a cookie request.

### The CSRF header

A request that is not `GET` or `HEAD` and has no API token must carry the
header `X-Avsys` (any value). Without it the answer is
`403 {"code":"csrf"}`. A browser cannot add a custom header to a request
from another site without asking first, which the panel never allows, so
this keeps other sites from acting with someone's cookie. Requests with a
token do not need it.

### Who may call a route

Each route says who may call it:

- **Public**: anyone, signed in or not.
- **Signed in**: any account.
- **Instance admin**: only the instance administrator.
- **Viewer**, **Operator**, **Admin**, **Owner**: that role or above in the
  organization in the path. The instance administrator counts as an owner
  in organizations they are not a member of. Someone outside the organization gets `404`, never `403`, so
  they cannot tell it exists. A member below the role gets
  `403 {"code":"forbidden"}`.

A route that needs a sign-in answers `401 {"code":"unauthorized"}` without
one. A browser session of someone who has to use two-factor (see
[`PUT /settings/two-factor`](#put-settingstwo-factor)) and has not set it
up, however they signed in, gets `403 {"code":"two_factor_required"}` from
everything but `GET /me` and the two routes that set it up. API tokens are
not asked for a code and are not held to this: a token acts as its owner,
who can make one only once they have two-factor, where they have to.

### Requests and answers

- Request bodies are JSON unless a route says it takes a file, in which
  case the body is the file's bytes. JSON bodies are at most 1 MiB.
- A body that sends nothing for a minute is given up on with
  `408 stalled`, and an answer nobody reads for a minute is cut off. There
  is no limit on how long a body or answer that keeps moving takes.
- Answers are JSON unless said otherwise.
- A failure is `{"code": "...", "message": "..."}` with a matching status.
  `message` is a sentence meant for a person. Common codes: `invalid`
  (400), `unauthorized` (401), `forbidden` (403), `not_found` (404),
  `conflict` (409), `rate_limited` (429), `internal` (500). Routes list
  others where they matter.
- A server, in answers and in [events](#live-events), is
  `{org, name, createdAt, revision, generation, java: {game, effective}, spec, status, unfinished?, notes, group, found}`;
  `found` is content in its folders the panel did not add and has not
  taken into its list yet (see [A server's content](#a-servers-content)).
  `spec` is the `MinecraftServer` resource's spec, the same as in
  Kubernetes, so GitOps tools can manage servers as manifests. See
  [The server resource](#the-server-resource).

### Long work: `?wait=true`

Snapshots, restores, copies, moves, deletes, imports and archiving run in
the background. The request that starts one answers at once, and progress
arrives on the [event stream](#live-events) as `operation.progress` and
`operation.done`, and in [`GET .../operation`](#get-orgsorgserversserveroperation).
Routes that say so take `?wait=true`, which holds the answer until the work
is done and answers with how it ended.

```sh
export AVSYS=https://panel.example.com/api/v1
export TOKEN=avsys_...
curl -H "Authorization: Bearer $TOKEN" -X POST "$AVSYS/orgs/friends/servers/creative/snapshots?wait=true"
```

### Rate limits

Wrong passwords are counted per address and username: eight within ten
minutes hold that pair off (`429 rate_limited`) until the oldest is ten
minutes old. Two-factor codes are counted the same way per account, from
anywhere. The address is the connection's own. Only from a proxy the panel
is set to trust (see
[Behind a reverse proxy](install.md#behind-a-reverse-proxy)) is it read
from `X-Forwarded-For` instead; forwarded-for headers from anyone else are
not read.

## Sign-in and the public routes

### `GET /meta`

What the sign-in page needs. **Public.**

Returns `{version, setupRequired, allowSignups, providers: [{id, name}], passwords, ssh: {host, port}, snapshots, binDays, curseforge, accent}`.
`setupRequired` is true while there is no account; `passwords` false when
password sign-in is off; `snapshots` whether restic is there; `binDays` how
many days a deleted snapshot is kept in [Recently deleted](#recently-deleted)
(0: removed at once); `curseforge` whether a CurseForge key is set; `accent`
the panel's accent, for anyone who has not picked one.

### `POST /auth/register`

Make an account with a password, and sign in. **Public**, and allowed only
for the first account (which becomes the instance administrator), with a
usable invite, or when sign-ups are open.

Body: `{username, password, displayName?, invite?}`. `username` is 2–32 of
`a-z 0-9 _ -`, starting with a letter or digit; `password` at least 8
characters.

Returns `201` with the user `{id, username, displayName, email, avatarUrl, isAdmin, createdAt}` and sets the session cookie.
Errors: `passwords_off` (403), `signup_closed` (403), `invite_unusable`
(410), `conflict` (409, the name is taken).

### `POST /auth/login`

Sign in with a password. **Public.**

Body: `{username, password}`. Returns `200` with the user and sets the
session cookie. If the account has two-factor, it returns
`{"twoFactor": true}` instead, with a short-lived challenge cookie, and the
sign-in finishes at [`POST /auth/login/code`](#post-authlogincode).
Errors: `bad_credentials` (401), `rate_limited` (429), `passwords_off` (403).

### `POST /auth/logout`

Sign this browser out. **Public.** Returns `204`.

### `GET /auth/{provider}/start`

Begin signing in through a provider: `github`, `discord`, `google` or
`oidc`. **Public.** A browser route: it redirects to the provider.

Query: `next` (a path on the panel to return to), `invite` (an invite
token to accept on the way), `setup` (the setup code from the panel's log,
when passwords are off and there is no account yet). An unknown provider is
`404`; other failures redirect to `/login?error=...`.

### `GET /auth/{provider}/callback`

Where the provider sends the browser back. **Public.** Register
`<publicURL>/api/v1/auth/<provider>/callback` with the provider.

- An account already linked to this provider account is signed in. One
  signed in already, as themselves, is signed in again: the session they
  had ends, and the new one counts as a recent sign-in for an account
  with no password (see
  [`POST /me/two-factor/setup`](#post-metwo-factorsetup)).
- Someone signed in already has the provider account linked to theirs.
- Otherwise a new account is made, under the same rules as
  `POST /auth/register`.

It redirects to `next`, or to `/login?error=...` on failure. For an
account with two-factor, it redirects instead to
`/login?step=code&next=...` with a short-lived challenge cookie, and the
sign-in finishes at [`POST /auth/login/code`](#post-authlogincode); an
invite it came with is accepted then. Accounts are matched by the
provider's own ID for the person, never by email.

### `POST /auth/login/code`

The second step of a sign-in with two-factor, with a password or through a
provider. **Public**, with the challenge cookie from `POST /auth/login` or
the provider's callback.

Body: `{code}`, a code from the authenticator app or a recovery code.
Returns `200` with the user and sets the session cookie. Errors:
`wrong_code` (400), `sign_in_again` (401: the challenge ran out after five
minutes or five wrong codes), `rate_limited` (429).

### `GET /reset-links/{token}`

What a reset link is. **Public.** Returns
`{username, displayName, newPassword, twoFactorOff}`: whether it sets a
new password, and whether it turns two-factor off. A link that turns
two-factor off sets no password for an account without one, or with
passwords off. `404` for a link that was used or ran out; `passwords_off`
(403) for one that would set a password with passwords off.

### `POST /reset-links/{token}`

Use a reset link. **Public.** Body: `{password}`, the new one, where the
link sets one. Signs the account out everywhere and, if the link says so,
turns its two-factor off. Returns `{username}`.

### `GET /invites/{token}`

What an invite is for. **Public.** Returns `{org: {name, slug}, role, usable}`.

### `POST /invites/{token}/accept`

Join an organization with an invite. **Signed in.** Returns the
organization. `invite_unusable` (410) for one that was used up or ran out.

## Your account

All of these are **signed in**, and act on the caller's own account.

### `GET /me`

Who you are. Returns `{user, orgs, identities, hasPassword, look, twoFactor, recoveryCodes, twoFactorRequired, mustSetUpTwoFactor, twoFactorLevel, recentSignIn, minecraftAccounts, minecraft?}`.
`orgs` is `[{id, slug, name, createdAt, hasIcon, role}]` (every
organization, as owner, for the instance administrator); `identities` the
linked providers `[{provider, login}]`; `look` is `{theme, accent}` (see
[`PATCH /me/look`](#patch-melook)); `recoveryCodes` how many are left;
`twoFactorRequired` whether you have to use two-factor, and
`mustSetUpTwoFactor` whether this session is held until you set it up;
`twoFactorLevel` who has to (see
[`PUT /settings/two-factor`](#put-settingstwo-factor)); `recentSignIn`
whether this session's sign-in will do in place of the password (see
[`POST /me/two-factor/setup`](#post-metwo-factorsetup));
`minecraftAccounts` `[{uuid, name, linkedAt, main, verified}]`.

### `PATCH /me`

Body: `{displayName}` (up to 64 characters). Returns the user.

### `PATCH /me/look`

How the panel looks to you. Body: any of `{theme, accent}`. `theme` is
`auto` (as the system), `light` or `dark`; `accent` is `amethyst`, `gold`,
`teal`, `blue`, `rose`, or `""` for the panel's. Only what is given
changes. Returns `{theme, accent}`. An unknown value is a `400`.

### `POST /me/password`

Set or change your password. Body: `{current, new}`; `current` is not
asked of an account with no password yet. Signs out your other sessions.
Returns `204`. Errors: `wrong_password` (400), `rate_limited`,
`passwords_off`.

### `DELETE /me`

Delete your own account. Body: `{password}`, always, for an account with
one; for one with none, a recent sign-in as for
[setting up two-factor](#post-metwo-factorsetup). What goes and what stays
is as for [`DELETE /users/{user}`](#delete-usersuser). Signs you out and
returns `204`. Errors: `password_needed` (400), `wrong_password` (400),
`recent_sign_in` (403), `last_owner` (409, you are the only owner of an
organization: make someone else an owner first), `last_admin` (409, the
panel's administrator).

### `PUT /me/minecraft`

Link a Minecraft account by name (looked up at Mojang). Body: `{name}`.
Returns `{uuid, name, linkedAt, main, verified}`. Errors:
`no_such_player` (404), `upstream` (502), `invalid` (more than 10 linked).

### `DELETE /me/minecraft`

Unlink your Minecraft account. Returns `204`.

### `POST /me/minecraft-accounts`

Link another Minecraft account. Body: `{name, main}`. Returns all your
linked accounts.

### `DELETE /me/minecraft-accounts/{uuid}`

Unlink one. Returns the accounts left.

### `POST /me/minecraft-accounts/{uuid}/main`

Make one your main account. Returns your accounts.

### `POST /me/minecraft-accounts/{uuid}/verify`

Prove a linked account is yours. With no body, opens a check and returns
`{name, until, address}`: join `address` in the game as that account before
`until` to get a code. `address` is `verify.<router domain>`, or with no
router domain the panel's own host; empty where that is `localhost` or an
IP address. Then send `{code}` to finish; returns
`{name, verified: true}`. Errors: `no_check` (409), `wrong_code` (400).

### `PUT /me/avatar`

Set your picture. Body: a PNG, JPEG, GIF or WebP of up to 4 MB. Returns `204`.
`too_large` (413).

### `DELETE /me/avatar`

Remove your picture; one from a sign-in provider comes back. Returns `204`.

### `GET /users/{user}/avatar`

Someone's uploaded picture, as PNG. **Signed in.** `404` if they have none.

### `GET /me/ssh-keys`

Your SSH keys: `[{id, name, publicKey, fingerprint, createdAt, lastUsedAt}]`.

### `POST /me/ssh-keys`

Add one. Body: `{name, publicKey}` (one `authorized_keys` line). Returns
`201` with the key. `conflict` (409) if the key is on an account already.

### `POST /me/ssh-keys/import`

Add the keys a GitHub account publishes. Body: `{githubUsername}`. Returns
`{added, keys}`.

### `DELETE /me/ssh-keys/{id}`

Remove one, ending SSH connections open with it. Returns `204`.

### `GET /me/sessions`

Where you are signed in: `[{id, userAgent, address, method, createdAt, lastUsedAt, expiresAt, current}]`.
`method` is `password` or `provider`.

### `DELETE /me/sessions`

Sign out everywhere else. With an API token, which is no session, that is
every session. Returns `204`.

### `DELETE /me/sessions/{id}`

Sign one session out. Returns `204`.

### `POST /me/two-factor/setup`

Begin setting up two-factor. Body: `{password}`. Returns
`{secret, url, qr}` for the authenticator app. Errors: `password_needed`
(400), `wrong_password` (400), `conflict` (409, already on),
`recent_sign_in` (403).

The password can be left out within ten minutes of this session signing
in: with the password, or making the account, for an account with one;
through the provider for an account with none (one that signs in only
through a provider, or any account while passwords are off). An API token
never has. After that, an account with a password gives it
(`password_needed` without it), and one with none gets `recent_sign_in`:
signing in again through the provider, from the same browser, makes it
recent. The same goes for new recovery codes.

### `POST /me/two-factor`

Finish setting it up. Body: `{code}` from the app. Returns
`{recoveryCodes}`: ten one-time codes, shown this once. Errors:
`no_setup` (409), `wrong_code` (400).

### `POST /me/two-factor/off`

Turn it off. Body: `{password}`, always, for an account with one; for one
with none, a recent sign-in as for setting it up. Returns `204`. `required` (409) for someone who has to use two-factor.

### `POST /me/two-factor/recovery-codes`

Replace your recovery codes. Body: `{password}`, or a recent sign-in as for
setting it up. Returns `{recoveryCodes}`.

### `GET /me/tokens`

Your API tokens: `[{id, name, createdAt, lastUsedAt}]`.

### `POST /me/tokens`

Make one. Body: `{name}` (1–64 characters). Returns `201`
`{token: {id, name, createdAt, lastUsedAt}, secret}`. The secret is shown
only here. Someone who has to use two-factor and has not set it up gets
`two_factor_required` (403), with an older token too.

### `DELETE /me/tokens/{id}`

Revoke one. Returns `204`.

## The instance

### `PUT /settings/two-factor`

Who has to use two-factor. **Instance admin.** Body: `{level}`, one of:

| `level` | Who has to |
| --- | --- |
| `nobody` | Nobody. |
| `admins` | Admins and owners of any organization. |
| `operators` | Operators, admins and owners of any organization. |
| `everyone` | Every account. |

A person's highest role in any organization counts, and the instance
administrator has to whenever the level is not `nobody`. It holds for
every way of signing in: a password, GitHub, Discord, Google and OIDC.
Returns `204`; `400` for another level. A panel just installed has
`admins`. `GET /me` says it as `twoFactorLevel`.

### `POST /users/{user}/reset-link`

Make a one-time link for someone to set a new password with.
**Instance admin.** Body: `{twoFactorOff}`, true to also turn their
two-factor off. Returns `201 {url, expiresAt}`. The link works once, for a
day, and replaces any earlier one. For an account with no password, a link
that turns two-factor off does only that. With passwords off, only such a
link can be made: `passwords_off` without `twoFactorOff`.

### `GET /users`

Every account on the panel. **Instance admin.** Returns
`[{id, username, displayName, avatarUrl, isAdmin, createdAt, orgs: [{slug, name, role}], minecraft: [name]}]`,
by username; `minecraft` is the names of their linked players, the main one
first.

### `DELETE /users/{user}`

Delete someone's account. **Instance admin.** Their sign-in links
(Discord, GitHub and the rest), sessions, API tokens, SSH keys, two-factor,
linked Minecraft accounts, picture and memberships go, and so do the
invite and reset links they made. Everything they have open (pages, the
console, SSH) is ended at once. Their players come off the whitelists and
operators of the servers they were on for being a member, as when someone
leaves. What they did stays in the activity log, under their username, and
what they made (servers, worlds, templates, lists, snapshots) stays with
its organization. Logged as `user.delete`. Returns `204`. Errors: `self`
(409, your own: use [`DELETE /me`](#delete-me)), `last_owner` (409, they
are the only owner of an organization), `not_found`.

### `GET /nodes`

The cluster's nodes. **Signed in**; the instance administrator sees more.

Query: `memory` (as `4Gi`), to have each node say whether a server of that
size would be placed there automatically.

Returns `{nodes: [{name, ready, cordoned?, automatic, hosts, score, memory, free, cores, inUse?}]}`.
`automatic` is whether the node takes new servers. For the instance
administrator, each node also has `players` and
`servers: [{org, name, memory, phase?, players?}]`, and the answer has
`measuring` and `measured`.

### `GET /panel`

The panel itself, for Instance settings. **Instance admin.** Returns
`{panel: {version, canUpdate, autoUpdate, updating?, curseforge, accent, binDays, storageClass}, update?}`,
where `update` is a newer release: `{version, notes, command?, manifest?}`.

### `GET /storage-classes`

The cluster's storage classes, to pick the one new servers are made on.
**Instance admin.** Returns `{classes: [{name, provisioner, default?}],
storageClass}`, by name, where `default` marks the cluster's default class
and `storageClass` is the one picked (`""` for the cluster's default).
`cannot_list` (409) where the panel's ClusterRole may not list storage
classes.

### `GET /nodes/usage`

Recent memory and CPU of each node. **Instance admin.** Returns
`{available, every, nodes: {<node>: [samples]}}`.

### `GET /usage`

How much of the whole cluster is taken, for the bars at the foot of the
sidebar. **Anyone signed in**, with the same figures for everyone: totals
only, no servers or organizations. Returns `{available, memory?, cpu?,
storage?}`: `memory` is `{given, used, total, servers?}` in bytes (given is
what servers that run may use, used what the nodes use of everything, total
what they have for pods, servers what servers' pods use of it, game and
workspace, left out unless every server that runs was measured), `cpu` is
`{used, total, servers?}` in thousandths of a core, with servers as for
memory, and
`storage` is `{used, servers, snapshots, disk?, total?}` in bytes (`used` is
servers' storage plus snapshots; `disk` is what the nodes' disks hold of
everything and `total` how large they are, from each node's kubelet, both
left out where a node does not say). The bars show `memory.used`,
`cpu.used` and `storage.disk`, with `memory.servers`, `cpu.servers` and
`storage.used` (no more than `disk`) bright within them. Nodes that are down are left out. `available` is `false`, with
nothing else, where the cluster has no metrics API. Worked out again once
per usage sample, every 30 seconds.

### `PATCH /nodes/{node}`

Whether a node takes new servers. **Instance admin.** Body: `{automatic}`.
Returns `204`.

### `POST /nodes/measure`

Measure every node's speed and set its score. **Instance admin.** Returns
`202 {measuring: true}`; the result shows in `GET /nodes`. `busy` (409)
while a measurement runs.

### `PATCH /panel`

The panel's own settings. **Instance admin.**

Body: any of `{autoUpdate, curseforgeKey, accent, binDays, storageClass}`. `autoUpdate` has the
panel install fix releases by itself. `curseforgeKey` sets the CurseForge
API key (checked with CurseForge first), and `""` removes the one entered
in the panel. `accent` is the accent of everyone who has not picked their
own: `amethyst` (the default), `gold`, `teal`, `blue` or `rose`. `binDays`
is how many days a deleted snapshot is kept before it is removed for good,
0 to 90 (default 7); 0 removes deleted snapshots at once. `storageClass`
is the storage class new servers' volumes are asked for with: one the
cluster has (`invalid`, 400, otherwise), or `""` for the cluster's default.
It is written into each server made from then on (new, copied, from a
snapshot or a template) that does not name its own class or come from one
that did; servers made before keep theirs. Returns
`{version, canUpdate, autoUpdate, updating?, curseforge, accent, binDays, storageClass}`, where
`curseforge` is `panel`, `install` or `""` for where the key comes from.
The key itself is never returned. An empty body is a `400`.

### `POST /panel/update`

Move the panel to the newest release. **Instance admin.** Body:
`{version?}`, which if given must be the newest release. Returns `202`
with the panel as above. Errors: `no_update` (409), `cannot_update` (409:
the panel may not change its Deployment).

### `POST /orgs`

Make an organization. **Instance admin.** Body: `{name, slug}`; `slug` is
the short name in addresses and the namespace, up to 32 of `a-z 0-9 -`.
Returns `201` with the organization. `conflict` (409) for a slug in use.

## Organizations

An organization is named in paths by its short name (`slug`), as
`/orgs/friends`.

### `GET /orgs/{org}`

**Viewer.** Returns `{id, slug, name, createdAt, hasIcon, role}`, `role`
being yours.

### `PATCH /orgs/{org}`

Rename it. **Owner.** Body: `{name}` (1–64 characters). Returns the
organization.

### `DELETE /orgs/{org}`

Delete it, with its namespace and its snapshots. **Owner.** It must have no
servers left (`409 not_empty`). If it has snapshots, add
`?snapshots=delete` to say they go too (`409 has_snapshots` without it).
While deleted snapshots are kept (`binDays` above 0), anyone but the
instance admin is refused while its servers have snapshots listed
(`409 has_snapshots`) or in [Recently deleted](#recently-deleted)
(`409 snapshots_kept`): they are deleted first and wait out their days.
Where they cannot be counted, as when the panel has no restic, it is
refused too (`409 has_snapshots`) unless there is no repository at all.
Templates and library worlds go with it. An offsite copy is left alone.
Returns `204`.

### `GET /orgs/{org}/members`

**Viewer.** Returns
`[{userId, username, displayName, avatarUrl, role, joinedAt, minecraftName?, minecraftAccounts}]`.

### `PATCH /orgs/{org}/members/{user}`

Change someone's role. **Admin**; only an owner can make an owner or change
one, and the last owner cannot step down (`409 last_owner`). Body:
`{role}`: `viewer`, `operator`, `admin` or `owner`. Returns `204`.

### `DELETE /orgs/{org}/members/{user}`

Remove someone. **Admin**, or anyone for themselves (leaving). Only an
owner can remove an owner, and the last owner cannot leave. Returns `204`.

### `GET /orgs/{org}/invites`

**Admin.** Returns `[{token, role, createdBy, createdAt, expiresAt, maxUses, uses}]`;
`maxUses` 0 is no limit.

### `POST /orgs/{org}/invites`

Make an invite link. **Admin**, for a role no higher than their own. Body:
`{role, expiresInHours?, maxUses?}` (0 for none). Returns `201` with the
invite; the link is `<publicURL>/invite/<token>`.

### `DELETE /orgs/{org}/invites/{token}`

Revoke one. **Admin.** Returns `204`.

### `GET /orgs/{org}/icon`

The organization's picture, as a 128-pixel PNG. **Viewer.** `404` if none.

### `PUT /orgs/{org}/icon`

Set it. **Owner.** Body: a PNG, JPEG, GIF or WebP of up to 4 MB. Returns `204`.

### `DELETE /orgs/{org}/icon`

Remove it. **Owner.** Returns `204`.

### `GET /orgs/{org}/domains`

Domains given to the organization: hostnames at or under them are its
servers' alone. **Viewer.** Returns `{domains, editable}`.

### `PUT /orgs/{org}/domains`

Set them. **Instance admin.** Body: `{domains: [...]}`; `*.example.org` is
taken as `example.org`. Returns `{domains, editable, inUse}`, where `inUse`
lists other organizations' servers already under one (they keep working).
`domain_claimed` (409) for a domain another organization has.

### `GET /orgs/{org}/server-defaults`

What the organization's New server form starts with. **Admin.** Returns
`{loader?, version?, memory?, storage?, node?, aikarFlags?, extraFlags?, properties?, join?, enforceWhitelist?, autoOp?, whitelistLists?, opLists?, expose?, sleep?, idleMinutes?}`;
each left out is the panel's own. `memory` and `storage` are quantities
(`6Gi`), kept in whole MiB (`6144Mi`); `properties` are server.properties entries (`motd`, `gamemode`,
`difficulty`, `view-distance`, `simulation-distance` and any other);
`join` is `anyone`, `list` (only the whitelist) or a role from which
members can join; `expose` is a connection type, as `spec.expose.type`.
Saved lists the organization no longer has are left out.

They only fill in the form. `POST /orgs/{org}/servers` does not apply
them, and a server made from a template, another server, a snapshot or an
archive does not take them. Changing them changes no server.

### `PUT /orgs/{org}/server-defaults`

Replace them, whole. **Admin.** Body: as above; `{}` is the panel's own for
everything. Each is checked as the form checks it: a known server type,
memory of at least `512Mi`, storage of at least `1Gi`, JVM flags as for a
server, a game mode and difficulty the game has, view distance 3–32 and
simulation distance 5–32 chunks, `white-list` and `enforce-whitelist` set
by `join` and `enforceWhitelist` rather than as properties, and sleep
after 1–1440 minutes. Saved lists the organization does not have are
dropped. Returns them as kept.

### `GET /orgs/{org}/groups`

The organization's groups, by name. **Viewer.** Each is `{id, name, color?}`.
One set of groups is shared by servers, library worlds and templates; each
of those is in one group at most, said by its `group` (the group's `id`,
`""` for none). Groups are the panel's own, like notes: not in a server's
`spec`, its files or the game.

### `POST /orgs/{org}/groups`

Make one. **Admin.** Body: `{name, color?}`: a name of up to 40
characters, unique in the organization whatever its case, and a colour of
`amethyst`, `gold`, `teal`, `blue` or `rose`. `conflict` (409) for a name in
use. Returns `201` with the group.

### `PATCH /orgs/{org}/groups/{group}`

Rename it or change its colour (`""` for none). **Admin.** Body: any of
`{name, color}`. Returns the group.

### `DELETE /orgs/{org}/groups/{group}`

Delete it. **Admin.** What was in it stays, in no group. Returns `204`.

## Snapshots and backups

A snapshot is `{id, time, server, trigger, by?, version?, loader?, size, added, files, offsite?, name?, color?}`.
`size` is its files' size in bytes; `added` is what it added to the
repository when it was taken (restic's `data_added_packed`), which later
snapshots and worlds may share since.
`trigger` is how it came to be: `manual`, `scheduled`, `pre-restore`,
`pre-replace`, `final` (before a delete), `copy`, `move`, `template` or
`archive`.
`name` and `color` are what it was given with
[`PATCH`](#patch-orgsorgsnapshotsid); they are kept by the panel, not in
the repository, and go when the snapshot does.
Where an `id` is taken, an unambiguous prefix of at least 8 characters
will do. All of these answer `503 backups_unavailable` where the panel has
no restic.

### `GET /orgs/{org}/backup-policy`

The organization's daily snapshots. **Viewer.** Returns
`{enabled, minute, keep: {daily, weekly, monthly, yearly}, next?}`.
`minute` is when they begin, in minutes after midnight UTC. The default is
on, at 540 (09:00 UTC, 05:00 US Eastern in summer), keeping 7 daily, 4
weekly, 12 monthly and 2 yearly.

### `PUT /orgs/{org}/backup-policy`

Change it. **Admin.** Body: the whole policy, as above. `keep.daily` is
1–90, `weekly` 0–104, `monthly` 0–120, `yearly` 0–20. Returns the policy.

### `POST /orgs/{org}/backup-policy/run`

Take the scheduled snapshots now, even with the schedule off; servers that
switched their own off are passed over. **Admin.** Returns
`202 {servers}`; with `?wait=true`,
`{results: [{server, outcome, snapshot?, reason?, removed?}]}`, where
`outcome` is `snapshot`, `unchanged`, `skipped` or `failed`. `busy` (409)
while a run is going.

### `GET /orgs/{org}/offsite`

How the offsite copy stands. **Viewer.** Returns
`{configured, lastAttempt?, lastSuccess?, error?, snapshots, pending, running}`.

### `POST /orgs/{org}/offsite/run`

Copy now. **Admin.** Returns `202` with the status; with `?wait=true`,
`{copied, removed, snapshots}`, or `502 offsite_failed`. `no_offsite`
(503) where no offsite place is set.

### `GET /orgs/{org}/offsite/snapshots`

What the offsite copy holds that could be brought back. **Instance admin.**
Returns `{snapshots}`. Those in [Recently deleted](#recently-deleted) are
among them until they are removed for good here.

### `POST /orgs/{org}/offsite/fetch`

Bring the offsite copy back, into an organization that has no snapshots
here. **Instance admin.** Holds the answer until done. Returns
`{fetched}`. `has_snapshots` (409) if it has some;
`name_has_history` (409) if a server here now was made after the copy's
newest snapshot of that name.

### `GET /orgs/{org}/snapshots`

Every snapshot of the organization's servers, including deleted ones.
**Viewer.** Returns `{available, snapshots, operations, usage?: {bytes, snapshots}}`;
`operations` are those running now. Template and world library snapshots
are not listed, nor are those in [Recently deleted](#recently-deleted).
`usage` is the whole repository: those in Recently deleted, templates and
library worlds included.

### `GET /orgs/{org}/snapshots/{id}`

One snapshot, with the server as it was: the snapshot's fields plus `spec`,
`retention: {scheduled, kept?, paused?, named?}`, which says whether the
schedule keeps it and why (`named`: a scheduled one it passes over, as it
has a name), and `notes` and `group`, the notes and group of the server it is of as they are now.
**Viewer**; below admin the spec's `image`, `env` and JVM flags are left
out. `no_record` (422) for a snapshot with no record of its settings.

### `GET /orgs/{org}/snapshots/{id}/icon`

The server's icon in that snapshot. **Viewer.**

### `GET /orgs/{org}/snapshots/{id}/worlds`

The worlds in that snapshot's files. **Viewer.** As
[a server's](#get-orgsorgserversserverworlds), read from the snapshot's
list of its files: `{level, exists, main, size, lastPlayed?, with?, alias?,
environment?, loads?}` for each, without what is read out of a
`level.dat`; `lastPlayed` is when its `level.dat` was last written. The
main one is the one its record of the server names. Pass a world's `level`
to [`POST /orgs/{org}/worlds`](#post-orgsorgworlds) to save it to the
library.

### `DELETE /orgs/{org}/snapshots`

Delete several. **Admin.** Body: `{ids: [...]}` (1–500). All of them, or
none if any is unknown or in use. They go to
[Recently deleted](#recently-deleted) for `keptDays`, or with 0 are removed
for good at once. Returns `{deleted, keptDays}`. `in_use` (409) for
one being restored or still needed by a server being made; `template`
(409) for one belonging to a template or the world library.

### `PATCH /orgs/{org}/snapshots/{id}`

Name a snapshot, give it a colour, or both. **Admin.** Body: any of
`{name, color}`. `name` is one line of up to 60 characters; `color` is
one of `amethyst`, `gold`, `teal`, `blue` and `rose`, the panel's accents.
What is left out stays; `""` takes it away. A scheduled snapshot with a
name is kept until someone deletes it, as one taken by hand is: the
schedule passes over it. A colour alone does not keep it. Returns the
snapshot. `template` (409) for one belonging to a template or the world
library.

```sh
curl -H "Authorization: Bearer $TOKEN" -X PATCH -d '{"name":"Before 1.22","color":"teal"}' $AVSYS/orgs/friends/snapshots/1a2b3c4d
```

### `DELETE /orgs/{org}/snapshots/{id}`

Delete one. **Admin.** It goes to [Recently deleted](#recently-deleted), or
with `binDays` 0 is removed for good at once. Returns `204`.

## Recently deleted

A deleted snapshot is kept, hidden, for the panel's `binDays` (see
[`PATCH /panel`](#patch-panel)), then removed for good. Until then no list,
lookup, restore or copy finds it, and a deleted server's name stays its
own. Retention does not go through here: what the schedule lets go of is
removed at once, and it leaves alone what is here.

A snapshot here is a snapshot (with `name` and `color`) plus
`{deletedAt, deletedBy?, until}`: when and by whom it was deleted, and
when it is removed for good.

### `GET /orgs/{org}/bin`

**Viewer.** Returns `{available, days, canEmpty, snapshots}`, the most
recently deleted first. `canEmpty` is whether you may remove them early.

### `POST /orgs/{org}/bin/{id}/put-back`

Put one back in the list, as it was. **Admin.** Returns the snapshot.
`not_found` (404) for one not here.

### `DELETE /orgs/{org}/bin/{id}`

Remove one for good now. **Instance admin**: an organization's owners and
admins get `403`. Returns `{removed}`.

### `DELETE /orgs/{org}/bin`

Remove every one here for good now. **Instance admin.** Returns
`{removed}`.

## Templates

A template is a server kept to make others from: its files and settings,
in versions, each a snapshot. A **settings-only** template has settings and
no files. A template can also have its own world, given to the servers made
from it.

A template is `{id, name, description, createdBy, createdAt, updatedAt, current, versions, settingsOnly, spec?, world?, ownWorld?, extraFlags?, group}`.
`current` is the version new servers get (`null`: always the newest);
`world` is `new` (servers made from it start a new world) or `own` (it has
its own world, described in `ownWorld`).

### `GET /orgs/{org}/templates`

**Viewer.** Returns the templates. Below admin, the spec and JVM flags are
left out.

### `POST /orgs/{org}/templates`

Make one. **Admin.** Body: `{name, description?}` and one source:

- `server`: save a server as it is now (a snapshot is taken). Returns
  `202` with the template and an `operation`; with `?wait=true`, `201`
  once it is saved.
- `snapshot` or `template`: from a snapshot, or a copy of another
  template's version. Returns `201`.
- `spec`: a settings-only template. Returns `201`.

With `server`, `snapshot` or `template`, `changes` is a partial spec laid
over what was saved. `group` puts it in one of the organization's
[groups](#get-orgsorggroups) (`""` for none); left out, it is in the group
of the server, the snapshot's server or the template it is made from.
`conflict` (409) for a name in use.

### `GET /orgs/{org}/templates/{template}`

**Viewer.** Returns the template, with `spec` as its servers would get it.

### `PATCH /orgs/{org}/templates/{template}`

**Admin.** Body: any of `{name, description, current, spec, changes, group, archived}`.
`current` is a version's ID (the newest means "always the newest"); `spec`
is for settings-only templates; `changes` for the others. `archived: true`
archives it: it is kept and can still be used, but the panel lists it apart
and leaves it out of what it offers to pick; it then has `archivedAt`.
`false` takes it out. Returns the template.

### `DELETE /orgs/{org}/templates/{template}`

Delete it, with every version and its own world. **Admin.** `in_use` (409)
while a server is being made from it. Returns `204`.

### `POST /orgs/{org}/templates/{template}/versions`

Save a new version. **Admin.** Body: `{server}` or `{snapshot}`. As for
making a template, including `?wait=true`. Returns the template.

### `DELETE /orgs/{org}/templates/{template}/versions/{id}`

Delete a version. **Admin.** The last one cannot be (`409 last_version`).
Returns the template.

### `PUT /orgs/{org}/templates/{template}/world`

Give the template its own world, replacing any it had. **Admin.** One
source:

- the world as an archive in the body (up to 2 GB), or `?upload=<id>&size=<bytes>`
  for one sent [in parts](#uploads); with `root` (the folder in the archive
  that is the world) and optionally `name`, `version` (the game version it
  was last opened in) and `file`;
- `?library=<world id>`, a world from the library;
- `?from=<template id>`, another template's own world.

`?pack=true` also takes that world's resource pack. Returns the template.

### `DELETE /orgs/{org}/templates/{template}/world`

Remove its own world. **Admin.** Returns the template.

### `PATCH /orgs/{org}/templates/{template}/world`

Change its world's resource pack settings. **Admin.** Body:
`{resourcePack: null | {enforce?, prompt?}}`. Returns the template.

## Uploads

Large files are sent in parts, then used by another request. An upload is
named by an ID you choose (8–64 of `A-Z a-z 0-9 -`). Parts are up to
64 MB. An upload nobody adds to for a day is thrown away; one that is used
is thrown away after.

The routes that take an upload sent here, as `?upload=<id>&size=<bytes>`:
[`POST /orgs/{org}/worlds/upload`](#post-orgsorgworldsupload),
[`PUT /orgs/{org}/templates/{template}/world`](#put-orgsorgtemplatestemplateworld)
and [`PUT .../modpack`](#put-orgsorgserversservermodpack). `size` must be
the whole file's size. An archive to import into a server is sent in parts
to the server itself instead, with
[`PUT .../import/upload`](#put-orgsorgserversserverimportupload).

### `GET /orgs/{org}/uploads`

How much has arrived. **Operator.** Query: `upload`. Returns `{received}`.

### `PUT /orgs/{org}/uploads`

Send a part. **Operator.** Query: `upload`, `offset` (bytes sent so far;
0 starts over), `size?` (the whole file, to check there is room),
`length?` (this part's length, to notice one cut short). Body: the part.
Returns `{received}`. A part that is not the next one gets
`409 {"code":"offset","received":N}`. A part that stops arriving gets
`408 stalled`, and nothing of it is kept: ask how much has arrived, and
send it again from there. Send it again too after a `5xx`, or when the
connection is lost.

### `DELETE /orgs/{org}/uploads`

Throw an upload away. **Operator.** Query: `upload`. Returns `204`.

## Saved player lists

Lists of players kept once and used on any number of servers, as their
whitelist or operators. A list is
`{id, name, createdBy?, updatedAt, players: [{uuid, name, kind, xuid?}], servers: [{name, displayName?, whitelist?, ops?}]}`.
`kind` is `java` or `bedrock`; `servers` are those using it.

### `GET /orgs/{org}/player-lists`

**Viewer.** Returns the lists.

### `POST /orgs/{org}/player-lists`

Make one. **Admin.** Body: `{name, names?: [Java names], bedrock?: [gamertags]}`,
or `{name, fromServer, list}` to copy a server's `whitelist` or `ops`.
Returns `201` with the list, plus the names that were not added:
`missing` and `missingBedrock`, names and gamertags no account has, and
`unchecked` and `uncheckedBedrock`, those Mojang or GeyserMC did not
answer for, after trying again. The rest are added either way; send the
unchecked ones again to add them. Up to 1000 players a list and 200 lists.
`name_taken` (409).

### `GET /orgs/{org}/player-lists/{list}`

**Viewer.** Returns the list.

### `PATCH /orgs/{org}/player-lists/{list}`

Rename it. **Admin.** Body: `{name}`.

### `DELETE /orgs/{org}/player-lists/{list}`

Delete it, and take it off every server using it. **Admin.** Returns `204`.

### `POST /orgs/{org}/player-lists/{list}/players`

Add players. **Admin.** Body: `{names?, bedrock?}`. Returns the list with
`missing`, `missingBedrock`, `unchecked` and `uncheckedBedrock`, as above:

```json
{"id": "…", "name": "Event", "players": […], "servers": [],
 "missing": ["Herobrine"], "missingBedrock": [],
 "unchecked": ["late_one", "Grumm"], "uncheckedBedrock": []}
```

### `DELETE /orgs/{org}/player-lists/{list}/players/{uuid}`

Take one off. **Admin.** Returns the list.

### `GET /orgs/{org}/known-players`

The players the organization knows, offered as a name is typed: its
members' Minecraft accounts, the players on its saved lists, who is on its
servers, and everyone who has joined them (each server's `usercache.json`,
read again every 2 minutes). **Viewer.** Returns
`[{name, uuid, bedrock?}]`, each player once, sorted by name. A Bedrock
player's `name` is their gamertag. With `?server=<name>` (**Operator**), as
the console asks, each player also says which of that server's lists they
are on, as its files have them: `lists: ["whitelist", "ops", "banned"]`,
and players on one who are not known otherwise are added.

### `GET /orgs/{org}/known-players/{name}`

Who has a Java name: a known player, or else whoever Mojang says has it,
asked again as Mojang needs and cached for 5 minutes. **Viewer.** Returns
`{name, uuid}` as the account has it. `no_such_player` (404) for a name
nobody has, `upstream` (502) when Mojang didn't answer.

## World library

Worlds kept to give to servers. A world is
`{id, name, description, createdBy, createdAt, updatedAt, root, version?, file?, size, unpacked?, source, saving?, ready, error?, kept?, unpacking?, unpackError?, resourcePack?, datapacks?, readingDatapacks?, group}`.
`source` is `upload`, `server:<name>` or `snapshot:<server>`; `ready` is
false while it is being saved. `kept` is `folders` for a world kept as its
own files, whose `size` is the world's, or `archive` for one kept as the
archive it came in, as worlds were before; such a one says `unpacking`
while it is being kept as its own files instead, and `unpackError` if it
could not be, and is used as it is meanwhile. `datapacks` is how many
datapacks its `datapacks` folder has, once they have been read: as it is
added, or for a world added before, in the background, when the panel
starts or the world is first listed, which says `readingDatapacks` while
they are read.

### `GET /orgs/{org}/worlds`

**Viewer.** Returns the worlds.

### `POST /orgs/{org}/worlds`

Save a server's world into the library. **Operator.** Body:
`{name, description?, server | snapshot, level?, group?}`. `level` is the folder of
another of its [worlds](#get-orgsorgserversserverworlds) than the main one.
From a server, a snapshot is taken first. Left out, `group` is the server's. The world, its nether and its end are kept, with the server's
resource pack and icon. Returns `202` with the world (`saving: true`);
with `?wait=true`, `201` once saved.

### `POST /orgs/{org}/worlds/upload`

Add a world from an archive. **Operator.** Query: `name`, `description?`,
`root?` (the folder in the archive that is the world), `version?`,
`file?`, `group?`. Body: the archive, a `.zip`, `.tar` or `.tar.gz` (up to 2 GB), or
`?upload=<id>&size=<bytes>`. The archive is unpacked and the world kept as
its own files: `400` if `root` has no `level.dat`, `507` if it does not fit
on the panel's disk. Returns `201` with the world, once it is kept.

### `GET /orgs/{org}/worlds/{world}`

**Viewer.** Returns the world.

### `PATCH /orgs/{org}/worlds/{world}`

**Operator.** Body: any of `{name, description, resourcePack, group, archived}`.
`resourcePack` is `null` (remove it), `{url, sha1?, project?, enforce?, prompt?}`
(a pack from an address), or `{enforce?, prompt?}`. `archived` archives it,
or takes it out, as for a template; an archived one has `archivedAt`.
Returns the world.

### `DELETE /orgs/{org}/worlds/{world}`

**Admin.** Servers that were given it keep it. Returns `204`.

### `GET /orgs/{org}/worlds/{world}/archive`

Download it. **Operator.** A zip of a single-player save, made as it is
sent. One uploaded and still kept as an archive comes back as the file that
was uploaded.

### `GET /orgs/{org}/worlds/{world}/icon`

**Viewer.** A 64-pixel PNG.

### `PUT /orgs/{org}/worlds/{world}/icon`

**Operator.** Body: a PNG, JPEG, GIF or WebP of up to 4 MB. Returns `204`.

### `DELETE /orgs/{org}/worlds/{world}/icon`

**Operator.** Returns `204`.

### `GET /orgs/{org}/worlds/{world}/datapacks`

**Viewer.** The world's datapacks, by name: each
`{name, title, about?, folder?, picture?}`. `name` is its name in the
`datapacks` folder, `title` that without `.zip`, `about` what its
`pack.mcmeta` says, on one line, `folder` for one that is a folder, and
`picture` for one with a `pack.png`. Empty until they have been read.

### `GET /orgs/{org}/worlds/{world}/datapacks/icon`

**Viewer.** A datapack's `pack.png`, as a 64-pixel PNG. Query: `name`.
`404` for one without a picture.

### `PUT /orgs/{org}/worlds/{world}/resource-pack`

Give the world a resource pack. **Operator.** Body: a zip of up to 250 MB;
`?name=` its file name. Returns the world.

## Servers

A server is named in paths by its short name. While another piece of work
holds a server, changes to it are refused with `409` and a code that says
what holds it: `restoring`, `creating`, `deleting`, `moving`, `importing`,
`archiving`, `unarchiving`, `busy` (a snapshot is being taken) or
`move_unfinished`. A server whose files did not all arrive will not start:
`create_incomplete`, `restore_incomplete` or `import_incomplete`. An
archived server is not started, snapshotted, restored, copied, moved or
opened: `archived` (409).

Giving a server a world last opened in a newer game version than it runs
is refused with `409 newer_world`, unless the request adds
`?newerWorld=true` to say that is meant. That covers making a copy, a
`PATCH` that changes the version, `PUT .../modpack` and `PUT .../import`.

### `GET /orgs/{org}/servers`

**Viewer.** Returns the organization's servers, by name, archived ones too:
those have `archived`, `"kept"` or `"freed"`.

### `POST /orgs/{org}/servers`

Make a server. **Admin.** Body:

| Field | |
| --- | --- |
| `name` | Short name: a lowercase letter, then up to 39 of `a-z 0-9 -`. |
| `spec` | The server's settings: see [The server resource](#the-server-resource). `eula` must be `true`. |
| `fromSnapshot` | Make it from a snapshot. Whatever `spec` leaves out is as the snapshot has it. |
| `fromServer` | A copy of another server of the organization, as it is now. |
| `fromTemplate` | From a template's current version. |
| `world` | With one of the three above: `new` for a new world in place of the source's, `kept` to keep a template's world even where it gives its servers new ones. |
| `node` | A node to put it on, in place of the panel's choice. |
| `picture` | With one of the three above: a PNG, JPEG, GIF or WebP as base64, or `null` for none. |
| `notes` | Notes for the panel, up to 500 characters. Left out, a server made from a snapshot or server has its original's notes, and one made from a template the template's `description`. |
| `group` | One of the organization's [groups](#get-orgsorggroups), `""` for none. Left out, a server made from a snapshot or server is in its original's group, and one made from a template in the template's. |
| `uploads` | With `?dryRun=true`: the files to be uploaded once it is made, `[{name, kind, provides}]`, `provides` as `POST /orgs/{org}/content/ids` reads it. |

At most one of `fromSnapshot`, `fromServer` and `fromTemplate`.

With `?dryRun=true` nothing is made: the request is checked and its content
worked out as it would be, and the answer is what the panel would do to
`mods` beyond what was asked (see the dry run under `PATCH` below).

- **A new server** is made from `spec`. What it leaves out: running, the
  newest release (settled to a version number now, so it never upgrades
  by itself), Vanilla, 4Gi of memory, 10Gi of storage, the shared router,
  and an address of `<name>.<org>.<domain>` where the panel has a router
  domain. Content is pinned to versions now. Known mods' ports are opened
  if `spec.ports` is not given. Through the API, nobody is whitelisted by
  membership unless `spec.autoWhitelist` says so (the web form whitelists
  every member).
- **From a snapshot, a server or a template**, the server is made stopped
  and its files are copied in the background; it then takes the state
  asked for. `fromServer` takes a snapshot of the original first, unless
  its newest already has everything. A snapshot of a deleted server, under
  its own name, brings it back with its history. Game settings in
  `spec.properties` are laid over the source's, and `null` stops the
  panel setting one. The modpack, and the source's mods, always come from
  the source. A copy never takes the source's `image`, `env` or JVM flags
  unless `spec` names them.
- **A modpack** from Modrinth or CurseForge is
  `spec.modpack: {source, project, version?}`; the panel pins it to a
  version, its game version and loader. For an uploaded `.mrpack`, make
  the server stopped with `spec.modpack: {source: "upload", project: "pack.mrpack"}`,
  then send the file to [`PUT .../modpack`](#put-orgsorgserversservermodpack).
- **A world** from an archive, the library or a template, and uploaded
  content and pictures, are sent after the server is made, to
  [`PUT .../import`](#put-orgsorgserversserverimport),
  [`PUT .../content`](#put-orgsorgserversservercontent) and
  [`PUT .../icon`](#put-orgsorgserversservericon), with `?wait=true` so
  each waits for the new server's files. This is what the web form does.

Returns `201` with the server. With `?wait=true`, a copy answers once its
files are in. Errors: `conflict` (409, the name is taken),
`name_has_history` (409, a deleted server had the name: bring it back from
its snapshot or pick another), `hostname_taken` (409, another server has
the address), `domain_claimed` (409, the address is under another
organization's domain), `unsettled` (409, the original is starting or
stopping), `invalid` (400).

```sh
# From a snapshot, stopped.
curl -H "Authorization: Bearer $TOKEN" -d '{"name":"creative-copy","fromSnapshot":"<id>","spec":{"state":"Stopped"}}' "$AVSYS/orgs/friends/servers?wait=true"
# A copy on another game version, with game settings laid over the original's.
curl -H "Authorization: Bearer $TOKEN" -d '{"name":"creative-next","fromServer":"creative","spec":{"version":"1.21.5","properties":{"difficulty":"peaceful","pvp":null}}}' "$AVSYS/orgs/friends/servers?wait=true"
```

### `GET /orgs/{org}/servers/{server}`

**Viewer.** Returns the server.

### `PATCH /orgs/{org}/servers/{server}`

Change a server's settings. **Admin.** Body: `{spec: {...}}`, applied as a
JSON merge patch: what is left out stays, `null` clears, lists are
replaced whole. Most changes to a running server apply at its next restart
(`status.pendingRestart` says so). Changing the version or loader pins its
content again for the new one. Returns the server. `stale` (409) if it kept
changing underneath.

On a server with `dependenciesListed`, a Modrinth entry added (or given
another version) brings what it needs into `mods`, and an entry taken off
takes what the panel added for it alone; an entry other content needs
(its `neededBy`), whoever added it, cannot be taken off while that stays
(400). A change that has the image stop downloading dependencies (taking
off a `MODRINTH_DOWNLOAD_DEPENDENCIES` override, or a modpack while its
extra mods stay) works out what every Modrinth entry needs. When Modrinth
does not answer, nothing is changed: `upstream` (502). A file on the
server whose mod IDs are not noted yet (an upload from before the panel
noted them) is read first; when the server's files cannot be reached,
nothing is changed: `workspace` (502). The same holds for a
new server made with content, and an upload (`PUT .../content`) that is the
same mod as one the panel added takes its place.

**Dry run.** With `?dryRun=true` the change is checked and worked out by
the same code, and refused the same way, but not made. The answer is what
it would do to `mods` beyond what was asked:
`{adds, has, changes, removes}`, each a list of
`{project, title, iconUrl, versionName, from, neededBy}`. `adds` are
entries the panel would add for what needs them; `has` are what content
added needs that the server has already, on the list or in its folders;
`changes` are entries something needs whose version the panel would
change (`from` is the version before); `removes` are entries the panel
added that nothing would need. `neededBy` are the titles of what newly
needs each.

`notes`, beside `spec` or alone, sets the server's notes: plain text, up to
500 characters, `""` for none. Notes are the panel's own, for those who
look after the server; they are not in `spec`, its files or anything the
game shows, and changing them alone works whatever the server is doing. A
deleted server keeps its notes while it has snapshots to be brought back
from. `group` does the same for the group it is in: one of the
organization's [groups](#get-orgsorggroups), `""` for none.

```sh
curl -H "Authorization: Bearer $TOKEN" -X PATCH -d '{"spec":{"resources":{"memory":"6Gi"}}}' $AVSYS/orgs/friends/servers/creative
# Its own snapshot schedule; null goes back to the organization's.
curl -H "Authorization: Bearer $TOKEN" -X PATCH -d '{"spec":{"backups":{"keep":{"daily":30}}}}' $AVSYS/orgs/friends/servers/creative
```

### `DELETE /orgs/{org}/servers/{server}`

Delete a server. **Admin.** The server is stopped and a last snapshot is
taken first, so it can be brought back; `?snapshot=false` skips that. The
request holds until the snapshot is taken. If the snapshot fails, the
server is not deleted (`502 snapshot_failed`). Returns `204`.

### `POST /orgs/{org}/servers/{server}/{action}`

`start`, `stop` or `restart`. **Operator.** Each also wakes a sleeping
server. Restarting a running server whose settings have not changed
restarts the game in place; otherwise its pod is made again. Returns the
server. `no_modpack` (409) for a server waiting for its `.mrpack`. Any
other action is `404`.

### `POST /orgs/{org}/servers/{server}/archive`

Archive it. **Admin.** Body: `{free?}`. The server is stopped and, where
snapshots are set up, a snapshot is taken (trigger `archive`); then it
has no pod and holds no memory, and nothing starts or wakes it, joining
included, until it is unarchived. It keeps its address, settings,
snapshots and group; scheduled snapshots pass it over, and its own are
not let go of. With `free: true` (needs snapshots) its volume is removed
too, so that its files are in its snapshots alone: that snapshot is then
whole, the workspace home in it (`.workspace`, as a move's), and always
taken, and unarchiving puts the home back. Its `archived` is then
`"freed"`, otherwise `"kept"`. Deleting an archived server takes no final
snapshot: it has one. One archived where snapshots were not set up has
none, and is only deleted with `?snapshot=false` (`409 no_snapshot`). Returns `202` with the operation; with `?wait=true`,
the server. `snapshot_failed` (502) leaves it stopped, not archived.

### `POST /orgs/{org}/servers/{server}/unarchive`

Bring it back, stopped. **Admin.** One archived with its files is back at
once, and this returns the server. One whose space was freed is made again
from its newest snapshot: the body is `{snapshot}`, the ID (or its first
8 characters or more) of the newest snapshot as it was shown, and
`snapshot_changed` (409) says a newer one came since. Its volume is made
again, the snapshot's files and the settings they go with put back, and
this returns `202` with the operation; with `?wait=true`, the server. If
that is cut short, the server says its restore did not finish, and
restoring that snapshot finishes it. `freeing` (409) while its old volume
is still being removed.

### `POST /orgs/{org}/servers/{server}/discard`

Put back the settings that wait for a restart as the running game started
with them, so that nothing waits any more. **Admin.** It is a change of
settings like `PATCH`, with the same checks, logged as `server.discard`.
Only what waits is put back: a change that needs no restart stays, as do
`ops`, `whitelist` and `playerUUIDs`, which the game is given as they change. So do
content (`mods`, `modpack`, `dependenciesListed`), whose files changed
already, and with content changed, the software it is pinned to
(`version`, `loader`, `loaderVersion`, `gameJava`) and `ports`, opened
for it; a resource pack uploaded or replaced since; and a new picture.
`jvm` and `env` go back together, since launch flags an older server has
in `env` (`USE_AIKAR_FLAGS`, `JVM_OPTS`) move into `jvm` when its
settings are saved. Those still wait for the
restart. `status.discardable` names what it would put back. Returns the
server. `nothing_pending` (409) when nothing can be put back: the server
is not running, nothing waits, or only what cannot be put back does.

### The server resource

The `spec` of a server, as in `kubectl get mcs -o yaml`:

| Field | What it is |
| --- | --- |
| `displayName` | Name shown in the panel and the server list. |
| `state` | `Running` or `Stopped`. |
| `eula` | Must be `true`: you accept the Minecraft EULA. |
| `version` | Game version, or `LATEST`. Ignored with a modpack. |
| `loader` | `vanilla`, `paper`, `purpur`, `folia`, `fabric`, `quilt`, `forge` or `neoforge`. |
| `loaderVersion` | A loader build to stay on; empty for the newest. |
| `gameJava` | The Java the game version ships with. Set by the panel. |
| `modpack` | `{source: modrinth\|curseforge\|upload, project, version, gameVersion, loader, title, versionName, iconUrl}`. |
| `mods` | Mods, plugins and datapacks: `[{source: modrinth\|curseforge\|url\|upload, kind: mod\|plugin\|datapack, project, version, java, file, title, versionName, iconUrl, description, provides, dependency, neededBy}]`. `file`, for an upload, is where one found in the server's files is kept, which the image is not handed; it is the panel's to say: a request's is not taken, and an entry sent back without it keeps it; `description` is what an uploaded datapack says of itself. `provides`, `dependency` and `neededBy` are the panel's too, kept as they were whatever a request says: the mod IDs the entry's file gives the server; whether the panel added it because other Modrinth content needs it; and what on the list needs it (by `project`), whoever added it. |
| `dependenciesListed` | Set by the panel on the servers it makes, copies following their original: what Modrinth entries need is added to `mods` as they are added, and the image downloads none (`MODRINTH_DOWNLOAD_DEPENDENCIES=none`). Not set on a server made before, or with a modpack, the image downloads it at each start. The panel turns it on for a server made before by itself, while the server is stopped (see the user guide); a `PATCH` with `dependenciesListed: true` does the same at once: every Modrinth entry's needs are worked out in that change (refused with `upstream` (502) if Modrinth does not answer), and a `MODRINTH_DOWNLOAD_DEPENDENCIES` in `env` is taken off. A request that does not name it leaves it as it is; `MODRINTH_DOWNLOAD_DEPENDENCIES` in `env` overrides both. |
| `resourcePack` | `{url, sha1, enforce, prompt, uploaded, project, formats, stack}`. |
| `properties` | `server.properties` entries the panel sets. |
| `ops`, `whitelist` | Players, by name or UUID, up to 1000 each. |
| `playerUUIDs` | The account of each Java player `ops` and `whitelist` name, by the name lowercased: `{"steve": "8667ba71-b85a-4004-af54-457a9734eed7"}`. Filled in by the panel as names are added, and in the background for names that have none, whether the server runs or not: from the game's `whitelist.json` and `ops.json`, the accounts of members and saved lists, or Mojang for a name just added (never for one already there). The server is given those players by UUID, so an entry stays the same player when they are renamed; the panel looks the names up a few times a day and renames them in `ops`, `whitelist` and here. A name with no account, as one written with kubectl is until the panel finds it, goes by name. A request may give accounts; one left from before for a name just added is dropped and looked up again. Up to 4000: a player taken out of the lists keeps theirs until the panel has taken them off in game, by UUID. Not used where `online-mode` is `false`, in the settings or the server's `server.properties`. |
| `autoWhitelist` | Members at this role or above are whitelisted: `viewer`, `operator`, `admin`, `owner`, or `off`/empty for none. |
| `autoOp` | Members at this role or above are operators: empty (operator), `operator`, `admin`, `owner` or `off`. |
| `whitelistMembers`, `opMembers` | `{also: [user IDs], except: [user IDs]}`: members picked one by one. |
| `whitelistLists`, `opLists` | IDs of saved player lists, up to 50. |
| `resources` | `{memory, cpu?}`. Memory is the limit; the game's heap is sized under it. At least 512Mi. |
| `jvm` | `{aikarFlags, extraFlags}`. Extra flags may not set the heap. |
| `storage` | `{size, storageClassName?}`. Can grow, not shrink. At least 1Gi. A new server without `storageClassName` takes the panel's (see [`PATCH /panel`](#patch-panel)), where one is set. |
| `expose` | `{type: Router\|LoadBalancer\|NodePort\|None, hostname, loadBalancerIP, nodePort, serviceAnnotations}`. |
| `ports` | Extra ports, up to 8: `[{name, port, protocol: TCP\|UDP, for?}]`. Not 25565 or 25575. |
| `sleep` | `{enabled, idleMinutes}` (default 15). Only with the router. |
| `backups` | The server's own snapshot schedule: any of `{enabled, minute, keep}`; what is left out follows the organization. |
| `worldOrigin` | Where its world came from. Set by the panel; a request cannot set it. See [Where a world came from](#where-a-world-came-from). |
| `image` | Another image in place of `itzg/minecraft-server`. |
| `env` | More environment variables for the game, applied last. |
| `nodeSelector` | Leave placing to the scheduler, on these nodes. |

#### Where a world came from

`spec.worldOrigin` is `{kind, library?, seed?, file?, server?, snapshot?, template?, time, level?}`,
written by the panel whenever it puts a world in. `time` is when. `level`
is the world's folder once another has become the server's main world (by
`LEVEL` in `spec.env`); it is left out while it is the main one. A world
put in another folder with `import?level=` is noted here only when it
replaces the one this names. `kind` is:

| `kind` | |
| --- | --- |
| `new` | Made by the game: a new server, `world=new` or `world=none` on import, or a copy or snapshot made with `world: "new"`. `seed` is the one asked for, if any. |
| `library` | `library: {id, name}`: the library's world, named as it was then. |
| `upload` | A world sent to `PUT .../import?world=true`; `file` is its name as the request's `file` gave it. |
| `archive` | A server's archive imported with its world; `file` as above. |
| `copy`, `snapshot`, `template` | The world came with a copy, a snapshot or a template that knew nothing of where it came from. |

A copy (`fromServer`), a server made from another's snapshot or a template
keep the source's `worldOrigin`, with `server` (the original, or the
server the snapshot is of), `snapshot` (its ID) or `template: {id, name}`
saying what it came by way of, and `time` now: a copy of a server made
from the library is still that library world. A server brought back from
its own snapshot, and a restore, have the snapshot's, as it was then. A
server made before the panel kept this, or outside it, has none.

`status` has `phase` (`Stopped`, `Stopping`, `Starting`, `Running`,
`Sleeping` or `Error`), `message`, `address` (what players type),
`ports` (where each extra port is reached), `version` (as the running game
says), `players: {online, max, names}`, `maxPlayers`, `node`,
`lastActive`, `restarts`, `pendingRestart`, `pendingPicture`, `outdated`,
`discardable`, `snapshots` (the last one, and the last error) and
`observedGeneration`. `discardable` names the settings, as in `spec`,
that wait for a restart and that a discard would put back.
`pendingRestart` is true when its settings changed while the game was up
in a way the game takes only when it starts again. `pendingPicture` is true
when the picture was set or removed while the game was up, which shows it
only once it starts again; `pendingRestart` is then true too, and a
restart is made in place. `outdated` is true when its pod is not the one
the panel would make now, as after the panel was upgraded: nothing waits
for a restart then, but the next one makes the pod again rather than
starting the game again in place.

## A server's content

### `PUT /orgs/{org}/servers/{server}/content`

Upload a mod, plugin or datapack. **Admin.** Query: `kind` (`mod`,
`plugin` or `datapack`), `name` (the file's name: `.jar`, or `.zip` for a
datapack), `wait=true` (for a server made a moment ago). Body: the file, up
to 256 MiB. It is kept in the server's files and installed at the next
start. Returns the server.

Content from Modrinth, CurseForge or an address is added by changing
`spec.mods` with `PATCH`; the panel pins each entry to a version that fits
the server's loader, game version and Java.

**Content found in the server's folders.** Mods, plugins and datapacks in
the server's folders that the panel did not add (put there by hand, over
SFTP or the terminal, or brought in with its files) are taken into
`spec.mods` as if they had been added, without a file being changed:

- A file Modrinth has by its SHA-1, under the name Modrinth gives it,
  becomes that project pinned to that version (`source: modrinth`), if
  every project that version requires is in `spec.mods` too. The image
  finds the file in place, with the right hash, and keeps it.
- Anything else becomes an upload (`source: upload`), named and versioned
  as the file says of itself (`fabric.mod.json`, `quilt.mod.json`,
  `mods.toml`, `neoforge.mods.toml`, `plugin.yml`, `paper-plugin.yml`),
  kept where it was found: its `file` is that place (`mods/x.jar`,
  `world/datapacks/x.zip`, or a datapack's folder), and the image is not
  handed it, so nothing is copied and nothing is ever put over it. A file
  is listed only once it has been read whole.
- A running server is not marked as waiting for a restart for it: the
  annotation `avsys.dev/settled` notes that its pod already runs what the
  list now says.
- Taken off through `PATCH`, or changed to another version, its file is
  deleted, while it is still the file that was taken in. A list changed
  any other way deletes nothing: what is no longer on it is taken in again.

Until then, and for a file that cannot be listed (a name the list cannot
hold, another copy of a project already listed), it is in the server's
`found`: `{path, kind, size, modified, sha1?, title?, version?, about?,
project?, slug?, versionId?, iconUrl?, picture?, folder?, looked?, java?,
filename?, requires?, provides?}`, with `path` under the server's folder
(`mods/x.jar`, `plugins/x.jar`, `world/datapacks/x.zip`). Files the panel
or the server's image installed are never in it. The panel looks every
few minutes, sooner once the server starts or stops, its files are changed
through the panel, or an import or restore is done; not while its game is
starting or stopping.

### `POST /orgs/{org}/content/ids`

**Admin.** Body: a mod or plugin file. Returns `{provides}`: the mod IDs
it gives a server, as an upload of it is noted (`provides` in `spec.mods`).
For the `uploads` of a dry run of a new server.

### `POST /orgs/{org}/servers/{server}/content/look`

Look at the server's folders now, unless that was done in the last few
seconds, and take what is found into its list. **Viewer.** Answers at once
(`202`) with the server as it is: what the look changes comes as the
server's next [event](#live-events). With `wait=true`, answers once the
look is done (`200`). The look goes on if the request is cut short.
Folders that cannot be reached leave everything as it was.

### `DELETE /orgs/{org}/servers/{server}/content/found`

Delete a file in `found`. **Admin.** Query: `path`, as `found` has it. A
running game has it until it restarts. Returns the server. `404` for a
path not in `found`; `502 workspace` when the server's files cannot be
reached.

### `GET /orgs/{org}/servers/{server}/content/icon`

The picture a mod, plugin or datapack has of its own, as a PNG: an upload
in `spec.mods`, or a file in `found`. **Viewer.** Query: `kind` and
`name` (the upload's name, or the file's). `404` where it has none.

### `PUT /orgs/{org}/servers/{server}/modpack`

Upload the server's `.mrpack`, or a newer one. **Admin.** The server must
have an uploaded modpack set. Query: `name` (ends in `.mrpack`), `wait`,
`newerWorld`, or `upload` and `size` for one sent [in parts](#uploads).
Body: the file, up to 2 GiB. Returns the server.

### `GET /orgs/{org}/servers/{server}/modpack/contents`

What the server's modpack holds. **Viewer.** Returns
`{files: [{path, server, project?, version?, slug?, title?, iconUrl?, source?, page?, manual?}]}`.
`server` is false for files only players need; `manual` marks a CurseForge
file that has to be downloaded by hand.

### `GET /orgs/{org}/servers/{server}/modpack/icon`

The picture in an uploaded `.mrpack`. **Viewer.**

### `PUT /orgs/{org}/servers/{server}/import`

Put files into a server from an archive: a whole server folder, or a world.
**Admin.** The server must be stopped (`409 running`). Query:

| Parameter | |
| --- | --- |
| `world` | Empty: the archive is a server folder, for a server with no files yet. `true`: it is a world. `new`: no archive; the game makes a new world, with `{"properties": {"level-seed", "level-type", "generate-structures", "hardcore"}}` as the body. `none`: a server folder, leaving its world out. |
| `replace=true` | Replace the world the server has. A snapshot is taken first. |
| `level` | With `replace=true`: the folder of another of the server's [worlds](#get-orgsorgserversserverworlds) to replace, or of a new one to add beside them, instead of the main one. Refused (`409 not_a_world`) for a folder with other files in it, or the Nether or End of another world. |
| `root` | The folder in the archive to take. |
| `template=<id>`, `library=<id>` | No archive: the world of a template or of the library. `pack=true` also takes its resource pack. |
| `from=upload`, `upload`, `size` | The archive was sent in parts with [`PUT .../import/upload`](#put-orgsorgserversserverimportupload). |
| `file` | The archive's name, kept in `spec.worldOrigin.file`. |
| `version` | The game version the world was last opened in. |
| `content=listed` | Leave out the archive's mods, plugins and datapacks; those in `spec.mods` are installed instead. |
| `players=listed` | Trim the archive's operators and whitelist to the server's lists. |
| `wait`, `newerWorld` | |

Body: the archive (`.zip` or `.tar.gz`), up to 2 GiB. Returns `202` with the
server once the archive is in; the rest goes on in the background. With
`?wait=true`, `200` when all is done. Errors: `has_files` and `has_world`
(409) when there is something to replace and `replace` was not said.
Once the world is in, `spec.worldOrigin` says where it came from. Putting a
library world back is this with `world=true&replace=true&library=<id>`.
Deleting the world is `world=new&replace=true` with no body: the server's
settings stay as they are, and the next start makes a new world from them;
`spec.worldOrigin` is then `new`, with the seed `server.properties` sets,
if any. With `level`, the same deletes another world, all of it (its
datapacks too), and no settings may be given; whatever opens it next makes
it again, as Multiverse does for a world it loads.

### `GET /orgs/{org}/servers/{server}/world`

What the server's world says of itself, read from its files. **Viewer.**
Returns `{level, exists, name?, seed?, version?, lastPlayed?, size?}`:
the world's folder (as `server.properties` names it), whether it is there
yet, its `level.dat`'s name (as the game has it, `§` formatting codes
and all), seed, the game version it was last opened in
and when it was last played, and its folders' size in bytes, left out if
counting them takes too long. `502 workspace` when the files cannot be
reached; `409 busy` while files are being put in.

### `GET /orgs/{org}/servers/{server}/worlds`

Every world in the server's folder. **Viewer.** Returns a list, the main
world first and the rest by folder, of `{level, exists, name?, seed?,
version?, lastPlayed?, size?, main, with?, alias?, environment?, loads?}`:
as for [the world](#get-orgsorgserversserverworld) above, for each folder
with a `level.dat` at the top of the server's folder, and for the main one
(`main: true`, the folder the server's settings name, `LEVEL` in its
environment, else `world`) whether or not the game has made it yet. Hidden
folders and the panel's own are left out. `with` are the folders kept with
a world as part of it, its Nether and End beside it (`world_nether`,
`world_the_end`), which are not listed on their own. `alias`,
`environment` (`normal`, `nether`, `the_end`) and `loads` are as
Multiverse-Core's `plugins/Multiverse-Core/worlds.yml` has them (its alias
with `&` codes as `§`, and whether it loads the world at start), where it
says. Sizes not counted within 15 seconds in all are left out. Errors as
above.

A world is made the main one by setting `LEVEL` in `spec.env` with
[`PATCH`](#patch-orgsorgserversserver), which applies at the next start.

### `GET /orgs/{org}/servers/{server}/world/archive`

Download the server's world as it is now. `?level=` names another of its
[worlds](#get-orgsorgserversserverworlds) by its folder; that zip is named
`<server> <folder> world.zip`. **Operator**, as for the
server's files. A zip of a single-player save named `<server> world.zip`,
made as it is sent: the world (the folder `server.properties` names) in a
folder named after the server, with a Nether and End kept beside it, as
Paper and Spigot keep them (`world_nether/DIM-1`, `world_the_end/DIM1`), put
in it as `DIM-1` and `DIM1`, as for a
[library world](#get-orgsorgworldsworldarchive). A running game is told to
save everything and then hold its saves (`save-all flush`, `save-off`) while
the files are read, and to save again (`save-on`) as the download ends,
however it ends; a game that does not answer is read as its files are. Saves
are held for an hour at most: a download that takes longer is cut off, also
one to a client that stopped reading. One download of a server's world at a
time (`409 busy`). While it is sent no snapshot, restore or import begins, and a game restarted
meanwhile cuts it off, which the browser shows as a failed download. Errors:
`404 no_world` before the game has made a world; `409` while another
operation runs, or while the server starts or stops; `502 workspace` when
the files cannot be reached.

### `GET /orgs/{org}/servers/{server}/import/upload`

How much of an archive sent in parts to this server has arrived. **Admin.**
Query: `upload`. Returns `{received}`.

### `PUT /orgs/{org}/servers/{server}/import/upload`

Send a part of an archive straight into the server's volume. **Admin.**
Query: `upload`, `offset`, `length?`, `wait?`. Body: up to 64 MiB. Returns
`{received}`; `409 offset` and `408 stalled` as for [uploads](#uploads);
`502 workspace` when the server's files stop answering partway, which is
sent again the same way. Then call
`PUT .../import?from=upload&upload=<id>&size=<bytes>`.

### `DELETE /orgs/{org}/servers/{server}/import/upload`

Throw such an upload away. **Admin.** Returns `204`.

## A server's console, logs and players

### `GET /orgs/{org}/servers/{server}/console`

The live console, as [server-sent events](#live-events). **Viewer.**
Events: `reset` (the game started or the stream joined it; up to 500 recent
lines follow), `lines` (an array of lines), `waiting` (no game running yet).
It stays open across restarts.

### `POST /orgs/{org}/servers/{server}/console`

Run a command. **Operator.** Body: `{command, as?}`. With no `as`, it goes
through RCON and its answer comes back as `{output}`. With
`"as":"server"`, it is typed at the server console: players see it come
from `[Server]` rather than `[Rcon]`, and what it prints goes to the log.
Errors: `not_running` (409), `snapshotting` (409: `save-off`, `save-on`
and `save-all` wait while a snapshot holds the game's saves).

```sh
curl -H "Authorization: Bearer $TOKEN" -d '{"command":"list"}' $AVSYS/orgs/friends/servers/creative/console
curl -H "Authorization: Bearer $TOKEN" -d '{"command":"say hello","as":"server"}' $AVSYS/orgs/friends/servers/creative/console
```

### `GET /orgs/{org}/servers/{server}/console/commands`

The commands a server has, for completing them. **Operator.** Returns the
game's command tree for the version the server runs, as its data generator
writes it in `reports/commands.json`: nodes of `type` `root`, `literal` or
`argument`, with `children`, `executable`, `redirect`, and an argument's
`parser` and `properties`. The game version is in the header
`X-Game-Version`. The first time a version is asked for, the panel makes
its tree: the answer is `202` with `{making: true}` until it is ready, a
minute at most. A version older than 1.13, or one whose tree could not be
made, is `no_commands` (404).

While the server runs, the commands its mods and plugins add are in the
tree too, after the game's own, read from the server's help once each time
it starts (also `202` for the few seconds that takes). They are nodes of
the same kinds; an argument of one has no `parser`, as what it takes is
not known, and a part whose subcommands are not known runs as it is. A
command the game has stays as the game has it. A server that is not
running, or whose help could not be read, has the game's commands only.

### `GET /orgs/{org}/servers/{server}/logs`

Earlier logs and crash reports. **Viewer.** Returns
`{logs: [{name, kind, size, modTime}]}`, `kind` being `current`, `log` or
`crash`.

### `GET /orgs/{org}/servers/{server}/logs/file`

One of them. **Viewer.** Query: `name` (as listed), `q` (search),
`from` / `before` (page by line, 2000 lines a page), `download` (the file
itself; `download=text` unpacks a `.gz`). Returns
`{name, total, truncated, firstError, lines: [{n, text, match?}], search?, capped?, more?}`.

### `GET /orgs/{org}/servers/{server}/activity`

What was done to the server, and by whom: the newest 50. **Viewer**; file
and terminal activity is shown from operator up. Returns
`[{at, action, detail?, user?}]`; `user` is `{id, name, avatarUrl?}`, and
for an account deleted since, `{id, name}` with the username it had.

### `GET /orgs/{org}/servers/{server}/lists`

Players on the server's whitelist and operators that were added in game,
not by the panel. **Admin.** Returns
`{ops: {known, inGame: [{name, uuid?, bedrock?}]}, whitelist: {...}}`;
`known` is false if the lists could not be read.

### `DELETE /orgs/{org}/servers/{server}/lists/{list}/{name}`

Take a player added in game off `ops` or `whitelist`. **Admin.** Returns
`204`. A player the panel put there is refused: `member`, `saved_list` or
`listed` (409). So is one taken off the whitelist of a running server whose
game has its whitelist off: `whitelist_off` (409).

While a server's game runs with its whitelist off (the `server.properties`
in its files says `white-list=false`), the panel only puts players on it.
Who is to come off is taken off once the game has it on: as it starts with
it on, or within a minute of `/whitelist on` at its console. A file that
cannot be read, or does not say, counts as on. With
`enforce-whitelist` on, vanilla up to 1.21.8, and the loaders built on it,
put out everyone not on the whitelist when someone is taken off it, even
with it off. Paper, and 1.21.9 and newer, do not.

## A server's snapshots and operations

### `GET /orgs/{org}/servers/{server}/snapshots`

**Viewer.** Returns `{available, snapshots, operations}`.

### `POST /orgs/{org}/servers/{server}/snapshots`

Take a snapshot. **Operator.** A running game is told to write everything
out and hold its saves while the files are copied. Returns `202` with the
operation; with `?wait=true`, `201` with the snapshot. `unsettled` (409)
while the server is starting or stopping.

### `POST /orgs/{org}/servers/{server}/snapshots/{id}/restore`

Put the server back to one of its own snapshots. **Admin.** A snapshot is
taken first, so a restore can be undone. The server is stopped, its files
are put back, and so are its game version, loader, modpack, mods, resource
pack, ports, game settings, operators and whitelist. Memory, storage,
address, sleep, image and environment are left as they are. It is started
again if it was running. Returns `202` with the operation; with
`?wait=true`, the snapshot.

### `GET /orgs/{org}/servers/{server}/operation`

The work going on now, or `null`. **Viewer.** Returns
`{kind, org, server, snapshot?, stage, percent, startedAt}`, `kind` being
`snapshot`, `restore`, `create`, `delete-server`, `move`, `import`,
`template`, `archive` or `unarchive`.

### `GET /orgs/{org}/servers/{server}/usage`

Recent use, for the graphs. **Viewer.** Returns
`{available, limit, cpuLimit?, noTicks?, every, samples: [{t, cpu?, memory?, players, tps?, tickTarget?, mspt?}]}`.

### `GET /orgs/{org}/servers/{server}/placement`

Where the server's files are. **Admin.** Returns
`{node?, local, labels?, down?, newest?, unable?}`. `local` is whether
they are on one node's own disk; `down`, `newest` (the newest snapshot)
and `unable` are there when that node is down.

### `POST /orgs/{org}/servers/{server}/move`

Move the server to another node. **Admin.** Body: `{node, fromSnapshot?}`.
Files on a node's own disk go by snapshot: the server is stopped, a
snapshot taken, and it is restored on the new node. When the old node is
down, give `fromSnapshot`, the ID of the newest snapshot, to rebuild from
it (`409 node_down` without). Returns `202` with the operation; with
`?wait=true`, the server.

## A server's terminal, picture and resource pack

Paths are under `/orgs/{org}/servers/{server}`.

### `GET /orgs/{org}/servers/{server}/terminal`

A shell in the server's workspace. **Operator.** A WebSocket. Binary
messages carry the terminal's bytes both ways. A text message
`{"type":"resize","cols":N,"rows":N}` resizes it. The shell starts at
80×24 as `xterm-256color`, in `/data`.

### `GET /orgs/{org}/servers/{server}/icon`

The server's icon, as the 64-pixel PNG players see. **Viewer.** `404` if
it has none.

### `PUT /orgs/{org}/servers/{server}/icon`

Set it. **Admin.** Body: a PNG, JPEG, GIF or WebP of up to 4 MB, at most 4096
pixels a side. The panel crops it square, scales it to 64 pixels and writes
`server-icon.png`. Query: `wait=true` waits for a server made a moment ago
to have its files; with it, `start=true` starts the server afterwards.
Returns `204`.

### `DELETE /orgs/{org}/servers/{server}/icon`

Remove it. **Admin.** Returns `204`.

The game reads its picture only as it starts: either change, made while
the game is up, sets `status.pendingPicture` until it starts again.

### `PUT /orgs/{org}/servers/{server}/resource-pack`

Give the server a resource pack, replacing the one it has. **Admin.** Body:
a zip with `pack.mcmeta` at its top. Query: `name` (the file's name), or
`world=<id>` / `template=<id>` to use the pack of a library world or
template in place of a body; `wait=true`. The pack is kept in the server's
files and served to players from the panel. It can be up to 250 MB for
1.18 and later, 100 MB for 1.15–1.17, 50 MB before. Returns the server.
`packs_unavailable` (503) where the panel has nowhere to keep packs.

### `DELETE /orgs/{org}/servers/{server}/resource-pack`

Remove the server's resource pack. **Admin.** Returns the server.

### `POST /orgs/{org}/servers/{server}/resource-packs`

Add a pack on top of the server's packs; several are joined into one,
higher ones winning where two have the same file. **Admin.** Body and query
as for `PUT .../resource-pack`. Up to 32 packs. Returns the server.

### `POST /orgs/{org}/servers/{server}/resource-packs/url`

Add a pack from an address. **Admin.** Body:
`{url, sha1?, project?: {source, id, ...}}`. `source` is `modrinth` or
`curseforge`. Returns the server.

### `PUT /orgs/{org}/servers/{server}/resource-packs`

Reorder the joined packs. **Admin.** Body: `{order: [sha1, ...]}`, top
first; packs left out are taken off, and an empty list removes the pack.
Takes `wait=true`. Returns the server.

## A server's files

Paths are under `/orgs/{org}/servers/{server}`. All need **Operator**.
`path` is a path in the server's directory, as `/world/level.dat`; leaving
it out means the top. Nothing outside the server's directory can be named.
A server that is being restored, made, moved, deleted or imported refuses
changes with `409` and a code that says which. `workspace` (502) when the
server's workspace cannot be reached.

### `GET /orgs/{org}/servers/{server}/files`

List a folder. Returns `{path, entries: [{name, size, dir, link?, modTime}]}`,
folders first.

### `DELETE /orgs/{org}/servers/{server}/files`

Delete a file or folder, with everything in it. A link is removed, never
what it points to. Returns `204`.

### `GET /orgs/{org}/servers/{server}/files/content`

A file's bytes. Query: `path`, `download` (to save it as a file), `view`
(to show a picture as one). A file of 2 MB or less comes with an `ETag`,
to send back as `If-Match` when saving. Ranges work.

### `PUT /orgs/{org}/servers/{server}/files/content`

Write a file. Body: its bytes, up to 2 GB in one request.

- With `If-Match: <etag>` (as the editor does), the save is refused with
  `412 changed` if the file changed since it was read, or `412 removed` if
  it is gone. Files saved this way are up to 2 MB.
- With `If-None-Match: *`, it is refused with `409 exists` if something is
  there.
- `no_room` (507) if it does not fit.

**In parts**, for large files: add `upload=<id>` (8–64 of
`A-Z a-z 0-9 -`, chosen by you), `offset=<bytes sent so far>` and
`size=<whole size>`, and send parts of up to 64 MB in order. Each answers
`{received}`. A part that is not the next one gets
`409 {"code":"offset", "received": N}`, saying where to go on from. When
the last part is in, the file is put in place.

### `GET /orgs/{org}/servers/{server}/files/upload`

How much of an upload in parts has arrived. Query: `path`, `upload`,
`size?`. Returns `{received}`; with `size`, an upload that is all there is
put in place.

### `DELETE /orgs/{org}/servers/{server}/files/upload`

Throw away an upload in parts. Query: `path`, `upload`. Returns `204`.

### `POST /orgs/{org}/servers/{server}/files/mkdir`

Make a folder, and any above it. Query: `path`. Returns `204`.

### `POST /orgs/{org}/servers/{server}/files/rename`

Rename or move. Query: `path` and `to`. Returns `204`. `exists` (409) if
something is at `to`.

### `POST /orgs/{org}/servers/{server}/files/extract`

Unpack an archive (`.zip`, `.tar`, `.tar.gz`, `.tar.xz`, `.tar.bz2`, `.7z`,
`.rar`) next to it. Query: `path`. Nothing is overwritten. Returns
`{path}`, the folder it made or filled.

### `GET /orgs/{org}/servers/{server}/files/archive`

Download as a zip. Query: `path`, any number of times (up to 500): none for
the whole server, one folder, or several files and folders.

### `GET /orgs/{org}/servers/{server}/files/search`

Find files by name. Query: `q` (part of a name, 1–100 characters).
Searches the whole server. Returns `{results: [{name, path, dir, size, modTime}], more}`,
at most 200. `slow` (504) if it takes over ten seconds.

## Live events

### `GET /events`

A stream of what changes, as
[server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html).
**Signed in.** Each event is `event: <type>` and `data: <json>`. You get
events of the organizations you are in (all of them, for the instance
administrator). Query: `tab`, an ID of your choosing for this page, used
for showing who has which server open.

| Event | Data |
| --- | --- |
| `server.updated`, `server.deleted` | The server |
| `operation.progress` | `{kind, org, server, snapshot?, stage, percent, startedAt}` |
| `operation.done` | `{kind, org, server, error?, scheduled?, calledOff?, snapshot?}` |
| `activity` | `{org, server}`: something was done to the server; read its activity again |
| `offsite.done` | `{org, error?}` |
| `presence` | `{org, people: [{user: {id, name, avatarUrl?}, server, file?}]}` |
| `cluster` | `{reachable, since?}` |
| `resync` | The stream missed something: read again what you show |
| `ping` | Every 20 seconds, to keep the connection open |

`kind` is as in [`GET .../operation`](#get-orgsorgserversserveroperation);
`operation.done` also comes with `delete` for a snapshot deleted.

### `GET /orgs/{org}/presence`

Who has which of the organization's servers open. **Viewer.** Returns
`[{user, server, file?}]`, as `people` in the `presence` event. `file` is
shown from operator up.

### `PUT /orgs/{org}/presence`

Say which server this page has open. **Viewer.** Body:
`{tab, server?, file?}`; an empty `server` says the page left. A page is
forgotten a minute after it last said so. Returns `204`.

## Catalog

Looking things up for the forms. All are **signed in**. Answers from
Modrinth and CurseForge are cached by the panel.

### `GET /players/{uuid}/head`

A player's face from their skin, as a PNG. **Signed in.** Takes Java UUIDs
and Bedrock players' Floodgate UUIDs. `404` if there is none.

### `GET /catalog/minecraft/versions`

Game versions a loader has builds for. Query: `loader`. Returns
`{latest: {release, snapshot}, versions: [{id, type, releaseTime, java?}], loader?}`.

### `GET /catalog/minecraft/pack-formats`

The resource pack formats of game versions. Query: `versions`
(comma-separated). Returns `{min, max}`.

### `GET /catalog/modrinth/search`

Search Modrinth. Query: `type` (`mod`, `plugin`, `datapack`, `modpack`,
`resourcepack`), `q`, `loader`, `gameVersion`, `side`, `categories`,
`sort` (`relevance`, `downloads`, `follows`, `newest`, `updated`),
`offset`. Returns Modrinth's own search answer.

### `GET /catalog/modrinth/categories`

Modrinth's categories for a `type`. Returns a list of names.

### `GET /catalog/modrinth/projects`

Several projects at once. Query: `ids` (comma-separated, up to 50).
Returns `[{id, slug, title, icon_url, project_type}]`.

### `GET /catalog/modrinth/projects/{id}/versions`

A project's versions, narrowed by `loader` and `gameVersion`. Returns
Modrinth's own list.

### `POST /catalog/sha1`

Download a file to learn its SHA-1. Body: `{url}` (a public `http` or
`https` address; up to 512 MB). Returns `{sha1, size, formats?}`.

### `POST /catalog/modrinth/files`

Which Modrinth files these are. Body: `{hashes: [sha1, ...]}` (up to 1000).
Returns `[{hash, project, version, versionName, url}]`.

### `GET /catalog/curseforge/search`

Search CurseForge. Query as for Modrinth. Returns
`{hits: [...], offset, limit, total_hits}`, in Modrinth's shape. Each hit
has `downloadable`: false for a file its author allows to be downloaded only
on CurseForge. Every CurseForge route answers `404 no_curseforge` when no
key is set.

### `GET /catalog/curseforge/categories`

CurseForge's categories for a `type`.

### `GET /catalog/curseforge/projects`

Several projects at once. Query: `ids` (numbers, up to 50).

### `GET /catalog/curseforge/projects/{id}/versions`

A project's files, as versions in Modrinth's shape, narrowed by `loader`
and `gameVersion`.

### `GET /catalog/curseforge/projects/{id}/page`

Redirects to the project's page on CurseForge.

## Outside the API

- `GET /packs/<sha1>.zip` serves the resource packs uploaded to servers, to
  players' games, with no sign-in. Only packs some server has are served.
  This can also be on a listener of its own: see
  [Install](install.md#resource-packs-on-a-separate-address).
- Anything else under `/api/` is `404 not_found`. Every other path is the
  web UI.
- **SSH** on port 2222 is not HTTP: `ssh <server>.<org>@<panel host> -p 2222`,
  with a key from your account. See the [user guide](user-guide.md#ssh-sftp-and-vs-code).
