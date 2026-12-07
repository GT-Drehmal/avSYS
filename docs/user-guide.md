# User guide

For people who run servers and the people who play on them. Setting up
the panel itself is in [Install and operate](install.md).

- [Signing in](#signing-in)
- [Your account](#your-account)
- [Organizations and roles](#organizations-and-roles)
- [Setup steps](#setup-steps)
- [Making a server](#making-a-server)
- [The World choice](#the-world-choice)
- [A server's page](#a-servers-page)
- [Content: mods, plugins, datapacks, resource packs](#content-mods-plugins-datapacks-resource-packs)
- [Players](#players)
- [Console, files and terminal](#console-files-and-terminal)
- [SSH, SFTP and VS Code](#ssh-sftp-and-vs-code)
- [Sleeping and waking](#sleeping-and-waking)
- [Extra ports](#extra-ports)
- [Backups and snapshots](#backups-and-snapshots)
- [Templates](#templates)
- [The world library](#the-world-library)
- [Nodes and moving servers](#nodes-and-moving-servers)
- [Instance settings](#instance-settings)
- [Updating the panel](#updating-the-panel)

## Signing in

Open the panel's address and sign in with your username and password, or
with **Continue with GitHub** (or Discord, Google, or your club's own
sign-in, whichever the panel offers).

![The sign-in page, with GitHub, Discord and Google](images/sign-in.png)

**New here?** Accounts come from invite links. Open the link an
organization admin gave you, then make an account or sign in; you join
that organization as the role the invite names. Some panels let anyone
make an account: then the sign-in page has **Create an account**.

**The very first account** on a new panel becomes its administrator. The
sign-in page says **Set up avSYS**.

**Two-factor.** Under **Account → Two-factor**, press **Set up**, scan
the code with an authenticator app, and type the code it shows. If you
signed in more than ten minutes ago, enter your password first. You get ten **recovery codes**: keep them somewhere safe. Each
works once, in place of a code from the app. After that, every sign-in
asks for a code too: after your password, and after GitHub, Discord,
Google or your club's sign-in.

Making new recovery codes works the same way. Turning two-factor off
always asks for your password.

If you have no password (you sign in only through a provider), there is
none to enter: setting up, turning two-factor off and making new recovery
codes work within ten minutes of signing in. Later than that, the panel
asks you to sign in again first, with a button for it.

**Required two-factor.** The panel's administrator chooses who has to use
two-factor (see [Instance settings](#instance-settings)): by default,
admins and owners of any organization, and always the administrator. If
that is you, the panel asks you to set it up before anything else, the
first time you sign in or as soon as you become one, and you cannot turn
it off. API tokens are not asked for a code; you can make new ones only
once two-factor is set up.

**Forgot your password?** Ask the panel's administrator for a reset link.
It works once, for a day. Setting a new password with it signs you out
everywhere. If you lost your phone, the link can also turn two-factor off;
if you have no password, that is all it does. Then sign in and, if you
have to use two-factor, set it up again.

**Panels without passwords.** Some panels have passwords turned off: you
sign in only through a provider, and there is no password to set or reset.
Two-factor works as above, with no password, and a reset link from the
administrator only turns it off.

## Your account

The **Account** page, from the menu at the bottom left:

- **Profile.** Your picture and display name. Your username cannot be
  changed.
- **Appearance.** **Theme**: Auto (follows your system), Light or Dark.
  **Accent**: Amethyst, Gold, Teal, Blue or Rose, or **Default** for the
  panel's. Both are also in the menu under your name, and follow you to
  other browsers.
- **Minecraft accounts.** Link the accounts you play as. Your main one is
  shown beside your name. Servers can let members in by their linked
  accounts (see [Players](#players)). A viewer's account is let in only
  once it is **verified**: press **Verify**, join the address shown (within 10 minutes) in
  Minecraft as that account, and type the code the game shows you.
- **SSH keys.** For SSH, SFTP and VS Code. **Add key** to paste one, or
  **Import from GitHub** with your GitHub username.
- **API tokens.** For scripts and tools. A token acts as you. It is shown
  once, when you make it.
- **Sign-in.** Link GitHub, Discord, Google or your club's sign-in to your
  account with **Link account**, to sign in with it too. Change or set your
  password.
- **Two-factor.** See [Signing in](#signing-in).
- **Sessions.** Where you are signed in. Sign out any of them, or
  **Sign out everywhere else**. Changing your password signs out the rest.
- **Delete account.** Removes your account for good, after your password
  (or, without one, a fresh sign-in). Your sign-ins, sessions, tokens, SSH
  keys, two-factor and Minecraft accounts go, and your players come off the
  whitelists and operators they were on for you being a member. The
  activity log keeps your name, and what you made stays with its
  organization. If you are the only owner of an organization, make someone
  else an owner first. The panel's administrator cannot delete their own.

## Organizations and roles

Servers belong to an **organization**: a club, a group of friends, a
project. Each has its own members, servers, backups, templates, worlds and
player lists. You can be in several; switch between them at the top left.
Only the panel's administrator can make organizations (**New
organization**).

The **Servers** page lists them newest activity first: the last time each
was up, or when it was made if that is later. **Sort** puts them by name,
status or players instead. Servers, worlds and templates can be sorted
into [groups](#groups), and put away by [archiving](#archiving) them.

### Groups

![The server list in groups](images/servers-groups.png)

Admins sort the organization's servers, library worlds and templates into
**groups**, such as *Events*, *Tests* or *Dev*: one set of groups for all
three, so a group can hold an event's server, its maps and its template.
Each is in one group at most, or none.

- **Make groups** in **Settings → Groups**, or with **Sort → New group**
  on a list: a name and, if you like, a colour. Rename, recolour or delete
  one from **Settings → Groups**, or with the pencil by its name in a list
  (admins and owners). Deleting a group leaves what was in it in no group.
- **Put something in a group** from its row's **⋯** menu (**Group**),
  for several at once with the **Group** button that shows when they are
  selected, or on its form: a server's **Settings → General**, the New
  server form, a template's form, a world's **Edit**. Each of those has
  **New group** too. Operators can move worlds; servers and templates are
  admins' to move.
- **The lists** show each group as a part of its own, with how many are in
  it, in order of the groups' names and those in no group last. Press a
  group's name to fold it away; it stays folded in this browser, and its
  tick still selects all of it. What is ticked stays ticked when folded. The
  search, **Filter** and **Sort** work inside the groups. **Filter → Group**
  shows only some groups. **Sort → Show groups** switches the parts off, and
  each row then says its group.
- **What is made from something starts in its group**: a copy of a server,
  a server brought back from its snapshots, a server made from a template,
  a template or world saved from a server or a snapshot, and a copy of a
  template. Change it on the form before you make it.
- Like [notes](#notes), groups are seen only in the panel, never in game.

### Archiving

![Archiving a server](images/archive-server.png)

A server you are done with for now, such as last season's event, can be
**archived** rather than deleted (admins). From its row's **⋯** menu, or
**Settings → Archive**:

- It is stopped, and a snapshot is taken first. It then takes no memory
  on its node, and nothing starts it: not **Start**, not a player joining
  (they are told it is archived), not starting several at once.
- It leaves the server list for **Archived**, the button next to the
  search, which shows how many there are. Its address, settings, group,
  notes and snapshots stay; it keeps its address, so no other server can
  take it. Scheduled snapshots pass it over, and let none of its own go.
- **Archive and free space** also removes its files, keeping only its
  snapshots. Its last snapshot then has everything, the server's own
  tools and console history too, so it comes back as it was. Use it for
  one you may never need again.
- **Unarchive** (on its row, or **Settings → Archive**) brings it back,
  stopped. One that kept its files is back at once. One whose space was
  freed is made again from its **newest snapshot**, whose date and size
  the confirmation shows; that takes a few minutes for a big world.
- An archived server can't be copied, snapshotted, restored or moved, and
  its files and console are closed. Copy it from one of its snapshots on
  **Backups** instead. Deleting it takes no final snapshot: it has one.

Library worlds and templates can be archived too, from their row's **⋯**
menu or for several at once. They stay usable but move to their page's
**Archived** list, and the New server form leaves them out of its choices
unless you tick **Show archived**.

### Setup steps

At the top of the **Servers** page, **Finish setting up** is a short
checklist of the steps that apply to you, with how many are done. A step
is ticked and struck through once it is done; one still open has a button
that goes straight to where you do it. Click the heading to fold the list
to that one line.

- **Link your Minecraft account**, on your account page.
- **Add an SSH key**, once you have opened a server's terminal.

Admins and owners also see:

- **Make your first server**.
- **Invite people to this organization**: done once someone else has
  joined or an invite link is open.
- **Turn on two-factor**, unless their role already has to.

When every step is done, the heading says **All set** once, and the list is
gone for good after that. If everything is done already the first time it
would show, it never shows. **Hide** puts it away for you in that
organization, in this browser; **Help** › **Setup steps** brings it back.
Folding is remembered the same way.

![Finish setting up, in an organization just made](images/setup-steps.png)

### Roles

| Role | Can |
| --- | --- |
| Viewer | See servers, their status, console and snapshots |
| Operator | Also start, stop and restart servers, run commands, use files, the terminal and SSH, take snapshots, save worlds to the library, and move worlds between groups or archive them |
| Admin | Also make, change, copy and delete servers; restore, name and delete snapshots; make servers from them; set the backup schedule; archive servers and templates; manage templates, groups and player lists; invite people and change their roles |
| Owner | Also make and change other owners, change the organization's name and picture, and delete it |

The panel's administrator acts as an owner in every organization they are
not a member of, and alone sees the **Nodes** and **Instance settings**
pages.

### Members

The **Members** page lists everyone, with their role and the Minecraft
names they play as.

- **Invite**: choose a role (up to your own), how long the link works and
  how many times, then **Create link** and send it.
- **Change a role** from the list; each role in it says in a few words what
  it can do. Only an owner can make someone an owner or change an owner.
  An organization always keeps at least one owner.
- **Remove** someone with the trash button; on your own row it is
  **Leave**. Their account is kept: the panel's administrator deletes
  accounts from [Instance settings](#instance-settings).
- The panel's administrator sees a key button on each row, to make a
  **reset sign-in** link for someone who forgot their password or lost
  their phone. With passwords off, the link only turns two-factor off.
- Making someone an admin or owner, where those have to use two-factor,
  has them set it up before they go on.

### Organization settings

Owners can change the name and picture under **Settings**. The short name
cannot be changed. **Domains** are set by the panel's administrator:
addresses under them can only be used by this organization's servers.
**Delete organization** needs its servers deleted first, and deletes its
snapshots too. While deleted snapshots are kept (see
[Recently deleted](#recently-deleted)), delete its snapshots first and wait
until they are gone; the panel's administrator can delete it at once.

**Groups** (admins and owners) are the [groups](#groups) servers, worlds
and templates are sorted into.

**New servers** (admins and owners) is what the
[New server form](#making-a-server) starts with in this organization: the
server type and game version, memory, storage, node, launch flags, message
of the day, game mode, difficulty, view and simulation distance, other
server.properties, who can join, kicking players taken off the whitelist,
operators by role, saved lists, how it is reached, and sleep when empty.
An empty field shows the panel's own default and uses it. They only fill
in the form, which can still be changed before **Create server**, and a new
template starts with them too. Changing them changes no server you already
have. Scheduled snapshots are set on the **Backups** page.

![New servers, in an organization's settings](images/org-defaults.png)

## Making a server

Every way of making a server is the same form: **New server** on the
**Servers** page. It opens filled in from where you started, and you can
change anything before you press **Create server**.

![The new-server form](images/new-server.png)

### Starting point

| Choose | To |
| --- | --- |
| **New** | Start from nothing: the panel's defaults, or your organization's [New servers](#organization-settings) settings. |
| **Template** | Make a server like a [template](#templates). |
| **Server** | Copy one of your servers as it is now, world included. |
| **Snapshot** | Make a server from any [snapshot](#backups-and-snapshots), even one of a server that was deleted. |
| **Import** | Bring in a server you ran somewhere else: a `.zip` or `.tar.gz` of its folder. The form shows what it found in it: the world, plugins, mods, operators and the whitelist. |

A template, a server, a snapshot or an import fills the form from itself,
not from the organization's **New servers** settings.

Other ways in, which open the same form:

- **Duplicate**, on a server's page or the server list: a copy under a
  name of its own. The original keeps running.
- **New server** on a template, a world in the library, or a snapshot.
- **Bring back** a deleted server: on the **Backups** page, press
  **New server** on one of its snapshots. Under its own name, it comes back
  with its history.

### Software

**Game version**: choose a **Server type**. Each shows its project's logo,
as the server list, a server's page and the templates do:

| Type | |
| --- | --- |
| Vanilla | The unmodified game |
| Paper | Fast, runs plugins |
| Fabric | Lightweight mods |
| NeoForge | Modern Forge mods |
| Forge | Classic mods |
| Purpur | Paper with more options |
| Quilt | Fabric-compatible mods |
| Folia | Paper for huge servers |

Then the **Game version**. Only versions that type has a build for are
listed. **Latest release** is settled to its version number when the
server is made, so it never upgrades by itself. Tick **Snapshots and
pre-releases** to see test versions; a world opened in one may not open in
older versions. Fabric, Quilt, Forge and NeoForge also have a **Loader
build**, newest unless you choose.

**Modpack**: search Modrinth or CurseForge and pick one. Or upload a
**.mrpack** file. The pack decides the game version and loader.

![Picking a modpack on the new-server form](images/modpack.png)

### The rest of the form

- **Name and picture.** The display name, the short name (used in
  addresses and SSH; it cannot be changed later), a picture for the server
  list, the message of the day, and [notes](#notes).
- **Content.** Mods, plugins, datapacks and resource packs to start with.
  See [Content](#content-mods-plugins-datapacks-resource-packs).
- **World.** See [The World choice](#the-world-choice).
- **Players.** Who can join, and who is an operator. See
  [Players](#players).
- **Resources.** **Memory** and **Storage**. Storage can grow later, not
  shrink. **Node** picks where it runs, automatic unless you choose. Under
  **Launch flags**, Aikar's flags are on by default.

  Memory is the server's whole limit. Java needs some of it for itself,
  so the game gets 768 MB and a tenth less, but never less than half. A
  12 GB server gets about 10 GB for the game.
- **Network.** The **Hostname** players type. Under **Connection, ports
  and sleep**: how it is reached (the shared address is usual), **Sleep
  when empty**, and **Extra ports**.
- **Backups.** Follow the organization's snapshot schedule, set its own,
  or none.
- **Minecraft EULA.** Tick the box to accept it.

Copies also have **Start when ready**.

If something is missing or wrong, the form says so under the field and
takes you there.

### After Create

The panel goes to the new server's page. If there are files to send from
your computer (an archive, a world, uploaded mods, a picture), a card in
the corner shows how far along they are. Keep the tab open until it is
done: closing it stops them, and the browser asks first. A large file is
sent in parts; a part that stops or is lost is sent again by itself. The
card says what went wrong if something did, with a link to where to put it
right.
Once everything is in, the server starts.

Copies of a server, a template or a snapshot are made by the panel itself:
you can leave the page. The server says how far along it is, and cannot be
started or changed until its files are all in.

## The World choice

The **World** section of the form decides which world the server starts
with:

| Choose | For |
| --- | --- |
| **Keep world** | Copies and imports: the world that came with them. |
| **New world** | A world the game makes when it first starts. Set **Game mode**, **Difficulty**, and under **World options and more** the **World type**, **Seed**, **Generate structures** and **Hardcore**. |
| **Library world** | A world from the organization's [world library](#the-world-library). |
| **Upload world** | A `.zip` or `.tar.gz` of a world folder, the one with `level.dat`. A single-player save works. |

Modpack servers have the same choices. A world last opened in a newer game
version than the server's may not load; the form asks before it goes on.

World type, seed, structures and hardcore are fixed once the world exists.
To swap the world of a server later, use **Settings → World → Replace the
world** while it is stopped. A snapshot is taken first.

**Settings → World** also shows what the world is now:

- Where it came from: *Drehmal · from the world library* (with the world's
  picture and a link to it while the library still has it), *Uploaded ·
  my-save.zip*, *Imported · server.zip*, *New world · seed 1234*, *Copied
  from Survival*, *From a snapshot of Survival* or *From the template
  Event*, and when it was put in. A copy, a server made from a snapshot or
  a template, and a restore keep where the world first came from. Servers
  made before the panel kept this show none.
- What the world says of itself, read from its files: its name (in the
  colours and styles the game gives it), seed, the game version it was
  last opened in, when it was last played, and its size. Nothing while
  its files cannot be reached.

Its buttons:

- **Download** saves the world as it is now to your computer, as a `.zip`
  of a single-player save: unzip it into Minecraft's `saves` folder to play
  it. It works while the server runs: the game saves everything first and
  holds its saves until the download ends, then saves again. A Nether and
  End that Paper keeps beside the world go in it, where single-player has
  them. It is off while the server's files cannot be reached, before the
  game has made a world, and while the server starts or stops.
- **Replace the world** (above).
- **Put back** puts the library world back, as it is in the library, for a
  server whose world came from there: the same as **Replace the world**
  with that world picked, a snapshot taken first. Use it to reset a map
  between event rounds.
- **Delete the world** removes the world, its Nether and End included, after
  asking. A snapshot is taken first, so it can be put back from
  **Backups**. The server's settings stay as they are: the next start makes
  a new world from them, with the seed, world type and the rest set there.

Replacing, putting back and deleting the world need the server stopped.

### Servers with several worlds

![Settings → World, with a server's Multiverse maps](images/server-worlds.png)

Some servers keep more than one world: maps that Multiverse loads on
Paper, or map folders a server switches between. Under the buttons above,
**Settings → World** lists every world in the server's folder (each folder
with a `level.dat`), main first, with its name, folder, the game version it
was last opened in, when it was last played and its size. The **Main** one
is the world the server opens as it starts; the buttons above are for it.
A Nether and End that Paper keeps beside a world (`world_nether`,
`world_the_end`) are part of that world, not worlds of their own. Where
Multiverse is installed, its names for the worlds are shown, and *Not
loaded at start* for one it does not load. With more than six worlds, a
search box finds one by name or folder.

Each world has a download button, and under **⋯**:

- **Make main world**: the server opens this one from its next start. A
  running server shows **Restart to apply pending changes**. It sets the
  server's `LEVEL` (see **Settings → Advanced → Environment**), so it is
  off for a modpack whose world the pack picks.
- **Save to library**: keeps it in the [world library](#the-world-library),
  as **Save world** does for the main one.
- **Replace**: from an upload, the library or a template's own world, the
  same as **Replace the world**. The dialog's **In place of** can pick another world instead, or
  **None, add it** to add the world beside the others, in a folder you
  name.
- **Delete**: removes it, its Nether and End included, after asking.

**Add a world** puts one from an upload, the library or a template beside
the others.
As for the main world, replacing, adding and deleting need the server
stopped, and a snapshot is taken first. A world added or replaced this way
goes in its own folder; Multiverse still has to be told to load a new one
(`/mv import <folder> normal`).

## A server's page

![A server's page, with its live console](images/server.png)

At the top: the server's picture, name and status, who else has the page
open, and what was done to it last (press it for the **Activity** list).
Its [notes](#notes) are under them. The buttons:

- **Connect**: the address to add in Minecraft (**Multiplayer → Add
  Server**), the Bedrock address if it has Geyser, and the SSH command.
- **Duplicate**, **Snapshot**, and **Start**, **Restart** or **Stop**
  (**Wake** while asleep).

Below: the address, software and Java, players, and memory and node.
Press the address to copy it. **Restart to apply pending changes** shows
when settings or its picture were changed while it ran. For a new picture
the game only has to start again, so **Restart now** keeps open terminals
and editors. Upgrading the panel does not show it: a running server takes
the new version at its next restart.

Admins can press **Discard** beside it instead: the settings that wait go
back to how the server started, and nothing waits any more. Content and
a new picture can't be put back this way, as their files changed already:
they still wait for the restart, and with only those waiting there is no
**Discard**. The activity log shows who discarded.

Admins can change the **address** and **memory** right there: press the
pencil beside one (it shows when you point at it or tab to it, and always
on a touch screen), change it, then **Save** or Enter; **Cancel** or Esc
leaves it as it was. A server with no address has **Set address** instead.
If the organization has [domains](#organization-settings), type just the
name and pick the domain beside it, or **Other** for a whole address.
Both are saved as in **Settings** and refused for the same reasons, said
under the field. New memory applies at the next restart.

The tabs:

| Tab | Who | What |
| --- | --- | --- |
| Console | Everyone | The live log, earlier logs and crash reports; operators can type commands |
| Files | Operators | Browse, edit, upload and download the server's files |
| Terminal | Operators | A shell on the server |
| Content | Everyone; admins change it | Modpack, mods, plugins, datapacks, resource packs |
| Usage | Everyone | Memory, CPU, ticks per second, time per tick, players |
| Backups | Everyone | Snapshots, restore, schedule, save world, save as template |
| Settings | Admins | Everything else |

Most settings apply at the next restart. **Settings** has: **General**
(picture, name, message of the day, notes, group), **Software** (type, version, loader
build), **Gameplay**, **Players**, **Resources**, **Node**, **Network**,
**Sleep**, **Advanced** (the image's environment and image), **World**,
**Archive** and **Delete server**. **Other properties** (under **Gameplay**) and
**Environment** (under **Advanced**) link to the docs for what they take.

**Changing the game version.** Under **Settings → Software**. Going to an
older version asks first, since a world opened in a newer game may not
load. Content is matched to the new version. A modpack server changes its
pack's version under **Content** instead.

**Deleting a server.** **Settings → Delete server**. Type its name to
confirm. A last snapshot is taken first, so it can be brought back; you can
switch that off. To put one away without deleting it,
[archive](#archiving) it. Its snapshots stay on the **Backups** page until someone
deletes them, and then wait in **Recently deleted** for a while.

**Pictures.** A server's picture is the icon players see in their server
list. Upload any picture and it is cropped square; players see a new one
after the next restart. Organizations and people have pictures too. Phone
photos come out the right way up. PNG, JPEG, GIF, WebP and AVIF all work.
Instead of **Upload**, you can drag a picture file onto where a picture is
chosen, or paste one there with Ctrl/Cmd+V.

### Notes

Servers, templates and library worlds each have **Notes**: a few lines,
up to 500 characters, to say what each is for. They are seen only in the
panel, never in game, and nothing about the server changes with them.

- A server's notes are under its name on its page, and on the server list,
  whose search finds them. Admins write them on the form a server is made
  with and change them in **Settings → General**.
- A template's and a world's are on their rows, written and changed on
  their forms.
- A copy of a server, a server made from a snapshot or a template, and a
  template made from a server start with the original's notes. Change them
  on the form before you make it.
- A deleted server keeps its notes while it has snapshots, in
  **Recently deleted** too: bringing it back brings them back.

## Content: mods, plugins, datapacks, resource packs

The **Content** tab shows what is installed. Admins change it.

**Add** opens a picker with:

![Adding plugins from Modrinth](images/content-add.png)

- **Modrinth** and **CurseForge**: search, filter by category, sort, and
  look closer at a project. Results fit the server's type and game version.
  CurseForge needs a key the administrator adds in
  [Instance settings](#instance-settings); until then its tab says so.
- **From URL**: a direct link to the file.
- **Upload**: `.jar` files (or `.zip` for datapacks) from your computer.

What a server can take depends on its type: mods for Fabric, Quilt, Forge
and NeoForge; plugins for Paper, Purpur and Folia; datapacks for all.

- **Each item stays on one version** until you change it, with its version
  button. **Update to the best fit** picks the newest that fits.
- The panel picks a version that runs on the server's Java. If something
  needs a newer Java, the server is moved to it, and the page says so.
- If a project has no build for the server, adding it says so, instead of
  a broken start.
- Added content is installed at the next start. Removing an item takes it
  off at the next start.
- Some CurseForge authors allow downloads only on CurseForge. Those are
  marked: download the file there, then add it with **Upload**.

**What a mod needs.** Adding something from Modrinth also adds what it
needs to run, and what that needs, unless the server has it already:

- Already there means that project, or any file on the server that is
  the same mod: a fork, a renamed file, or a mod with it inside.
- Anything another mod needs says **Needed by** and what needs it, and
  can't be removed while that is on the server. One the panel added goes
  with it.
- Uploading a file that is the same mod replaces the one that was added.
- Only mods, plugins and datapacks are added, never a modpack or a
  resource pack.
- If Modrinth doesn't answer, nothing is added and the page says so. Try
  again in a moment.
- Servers made before this version are moved to this by the panel, while
  they are stopped: what their Modrinth content needs is added to the list
  once, and the server's activity says what was added. A running server
  is moved after it stops. If Modrinth doesn't answer, nothing changes and
  it is tried again a few hours later. A `MODRINTH_DOWNLOAD_DEPENDENCIES`
  of `none` or `required` under **Settings → Advanced → Environment** is
  taken off with it; a server with another value there, or a modpack, is
  left as it is.

**Content already on the server.** Mods, plugins and datapacks that are in
the server's folders but were not added here join the list by themselves,
like anything added here: files put in `mods`, `plugins` or the world's
`datapacks` folder over SFTP, the terminal or **Files**, or brought in
with an imported server or a snapshot. The panel finds them within a few
minutes, and at once when the page is opened or an import finishes.

![Mods already on a server, in its list](images/content-found.png)

- A file Modrinth has becomes that project, at that very version, with its
  version button to update it.
- Any other file becomes an upload, named as the file says, with its
  picture, and stays where it is. Upload a new file to replace it.
- Nothing is downloaded and no file changes, and a running server does not
  need a restart for it.
- A mod that needs another that Modrinth does not have is listed as an
  upload, so that a second copy of what it needs is never downloaded.
- A long list has a search box above it.

**Modpacks.** A modpack server shows its pack, with its version button, and
the mods in it (**Mods in this pack**). Files only players need are marked
"Client only, left out". **Mods added on top of the pack** are your own.
For an uploaded `.mrpack`, **Upload newer** replaces it; each start puts
the pack's own files back, configs too. Some CurseForge packs list files
that can only be downloaded on CurseForge: the page says which, and they go
in a folder named `downloads` on the **Files** page.

**Resource packs.** **Add resource pack** from Modrinth, CurseForge, a URL
or a `.zip`. Several are joined into one pack, in the order shown: where
two change the same thing, the higher one wins. **Required** makes players
accept it to join; **Prompt** is the message they see. A modpack's own
resource pack can be used with one press.

## Players

Under **Settings → Players** (and **Players** on the new server form).

**Who can join.** A server made in the panel is for its organization by
default: the whitelist is on, and **Every member** who has linked a
Minecraft account is on it. Choose **Operators and above**, **Admins and
above**, **Owners**, **Only the whitelist**, or **Anyone with the address**
for no whitelist.

**Operators by role.** Members from the operator role up are made
operators in game, unless you choose otherwise.

Both keep up by themselves: when the server starts, and within seconds of
someone linking an account, joining, leaving, or changing role.

- **Members** lists every member: whitelisted or operator **by role**
  (following their role), **picked** by you, or **left out**. Untick a
  member to keep them off. Point at a tick to see what it means.
- **Whitelisted players** and **Operators**: players who are not members,
  one name or UUID per line. These stay. As you type a name, players the
  organization knows are offered with their heads. See
  [Typing a player's name](#typing-a-players-name). Each stays the same
  player when they change their Minecraft name: the panel keeps their
  account, shows the new name within a few hours, and never gives the old
  name's next owner their place, in a copy, a restore or a server made from
  a template either. On a server with **Account check** off, players go by
  name.
- **Saved lists**: tick lists from the **Players** page to use them on this
  server. See below.
- **Added in game**: players someone added with `/whitelist add` or `/op`.
  **Keep** lists them in the settings; **Remove** takes them off.
- **Kick players taken off the whitelist**: ticked, someone taken off is
  put out at once; unticked, they stay until they leave. Ticked for a new
  server.
- While the whitelist is off in game, nobody is taken off it: those who
  should be come off once the server runs with it on again.
- A member taken off in game with `/whitelist remove` or `/deop` is put
  back within a minute. To keep a member off, untick them under
  **Members**.
- **Account check** off lets in accounts Mojang has not checked. Leave it
  on unless you know you need it.

### Saved player lists

The **Players** page in the sidebar keeps lists of players to use on any
number of servers, as their whitelist or operators: a group of friends, a
team, staff. **New list**, give it a name, and add players: **Java** by
Minecraft name, **Bedrock** by Xbox gamertag. A list shows which servers use
it. Changing a list changes every server using it. **Save as list** under a
server's whitelist or operators makes one from what it has.

Names are checked with Mojang (gamertags with GeyserMC) as they are added.
The list says which names were not found, and leaves them in the box to fix.
If Mojang didn't answer for some names, the rest are still added, and
**Try again** adds those.

![A saved player list with Java and Bedrock players](images/players.png)

### Typing a player's name

Wherever you type player names (the whitelist and operators, saved lists,
the new server and template forms), players the organization already
knows are offered as you type, with their heads: members' Minecraft
accounts, players on saved lists, and anyone who has joined one of its
servers. Choose one with the arrows and press **Enter** or **Tab**, or
click it. **Esc** hides them.

A name nobody knows is checked with Mojang when you stop typing: the
player is shown if the name exists, or **No such player** for a typo.
Mojang sometimes doesn't answer; typing is never held up by it.

![Players offered while typing a name](images/player-names.png)

### Bedrock players

Bedrock players (phones, consoles, Windows) join a Java server through
**Geyser** and **Floodgate**. Add both on the **Content** tab, and open
Geyser's port under **Extra ports** (it is a quick pick). The **Connect**
button then shows the Bedrock address. Put Bedrock players on saved lists
by gamertag. Until Geyser and Floodgate are added, the settings say Bedrock
players cannot join.

## Console, files and terminal

**Console.** The live log of the server, with the game's colour codes
(`§6`, `§l` and the rest) shown as colours. Operators type commands in the
box at the bottom (no `/` needed); up and down bring back earlier ones.
As you type, the commands and subcommands that fit are listed above the
box, with the argument that comes next: up and down pick one, **Tab** or a
click puts it in, and Ctrl/Cmd-Z takes it out again. The list has the
game's own commands for the server's version, ready a minute or so after a
version's first start, and those of its mods and plugins, from the
server's own help while it runs: their names and options, with each
argument by its name only, not what it takes. Until the game's own list is
ready, or where there is none (versions before 1.13), a running server's
list is all from its help, the game's commands included.

Where a command takes any player, not only one who is on
(`whitelist add`/`remove`, `op`, `deop`, `ban`, `pardon`), the players on
now come first, then everyone the organization knows; `whitelist remove`,
`deop` and `pardon` start with who is on that list. A name nobody knows is
checked with Mojang when you stop typing, as in the
[forms](#typing-a-players-name). Commands for players in the world (`tp`,
`give` and the like) offer only the players on.

![Completing a command at the console](images/console-completion.png)

The **Log** menu opens earlier runs and crash reports, with search,
**First error**, and **Download**.

**Files.** Operators browse the server's folder: **New file**, **New
folder**, **Upload** (or drag files in), **Find a file**, and on each row
**Download**, **Extract here** (for archives), **Rename**, **Move to…**,
**Delete**. Select several to download them as a `.zip`, move or delete
them. Text files up to 2 MB open in the editor; **Save** or Ctrl/Cmd-S.
If someone else changed the file since you opened it, saving says so
instead of overwriting their change. Pictures open as pictures.

![Editing server.properties in the browser](images/files.png)

**Terminal.** A shell on the server, in the server's folder, as in SSH.
Opening one, here or over SSH, first shows the server at a glance: its game
and loader, whether it is running and who is on, what it runs (mods,
plugins, datapacks), its world and how full its storage is, and the `mc`
commands below. Commands run over SSH, like `rsync` or `scp`, get nothing
extra. To hide it, make an empty file called `.hushlogin` in your home
(`touch ~/.hushlogin`).

The **Full screen** button at the terminal's top right gives it the whole
window (in Chrome, Edge and Brave the whole screen), still the same
session; the button there, or leaving the page, brings it back. Esc and
every other key stay the terminal's.

On the server, the `mc` command talks to the game:

```console
$ mc console     # the console: its log, and a line to type on
$ mc run list    # one command, with its answer
There are 3 of a max of 20 players online: ...
$ mc logs        # follow the log
$ mc restart     # restart the game, keeping this shell
```

`mc console` fills the terminal. At the top: the server's name, whether it
is running, what it runs, how many are on and how long it has been up. In
the middle, its log, with who is on and for how long beside it on a wide
enough terminal. At the bottom, the box you type in, which new log lines
never break into, and the keys you can press.

The log shows each line's time and level, with warnings yellow and errors
red, the game's own colours, and players' chat with their names set apart.
A long stack trace is folded to its first lines: click it, or press
**Ctrl-O** for all of them, to open it. When the game starts a new log
(each day, and each time it starts), the console goes on from the ones
before it, with a faint line where the day changes.

It completes commands as the **Console** tab does, from the same list of
commands: what can come next pops up above the box, each with what follows
it, and the argument wanted under them; the one marked shows faintly after
what you typed. **↑**/**↓** mark another; **Tab** (or **→** at the end of
the line) puts it in with a space after it, and what comes next pops up,
as when you type the word out and a space; **Esc** puts them away.

- **↑**/**↓** go back through what you typed before, kept for each server
  between sessions; **Ctrl-R** searches it.
- **Ctrl-F** finds text in the log, marking where it is; **Enter** goes to
  the one before.
- **PgUp**/**PgDn** or the mouse wheel scroll the log; while you are
  scrolled back, it counts the new lines, and **Esc** goes back to the end.
  To select text with the mouse, hold **Shift** (**Option** on a Mac).
- The line edits as a shell's does: **Ctrl-A**/**Home** and
  **Ctrl-E**/**End** go to its start and end, **Ctrl-B** and the arrows
  move a letter, **Alt-B**/**Alt-F** (or **Ctrl**/**Alt** with an arrow) a
  word. **Ctrl-K** cuts to the end, **Ctrl-U** to the start, **Ctrl-W** or
  **Alt-Backspace** the word before, **Alt-D** the word after, and
  **Ctrl-Y** puts back what was cut. **Ctrl-T** swaps two letters, and
  **Ctrl-L** draws the screen again at the end of the log. **Ctrl-F**
  finds in the log rather than moving a letter: **→** does that.
- **Ctrl-D** deletes the letter under the cursor; on an empty line it
  leaves, as **Ctrl-C** does. The server keeps running.

Completion needs the panel to have put the server's list of commands in
the terminal, which it does while one is open; until then, everything
else works. On a small terminal the boxes go, to leave room for the log.
With `NO_COLOR` set there are no colours. Fed from a script
(`echo list | mc console`), it types each line it reads and prints the
log, as before. `mc logs` shows the log in colour too.

![The console in a terminal](images/terminal-console.png)

The files, terminal and SSH keep working while the game is stopped, so a
server that will not start can still be fixed.

## SSH, SFTP and VS Code

Add an SSH key under **Account → SSH keys**, then use the command under
**Connect** on the server's page:

```sh
ssh creative.friends@panel.example.com -p 2222
```

`creative` is the server's short name, `friends` the organization's. You
land in the server's folder. Operators and above can connect. scp, sftp
and rsync work the same way. To copy a world in, stop the server and:

```sh
rsync -av -e 'ssh -p 2222' ./world/ creative.friends@panel.example.com:world/
```

When your connection ends, what you ran over it is stopped, as it is when
a terminal closes. For something that should keep going, start it in
`tmux` and detach.

**Open in VS Code** (under **Connect**, or on the **Files** tab) opens the
server in VS Code with Remote SSH.

Your SSH key is not covered by two-factor: whoever has the key file can
connect as you. Give it a passphrase. If a device with your key is lost,
delete that key under **Account → SSH keys** (the bin beside it): it stops
working at once, and anything open with it is ended. If you cannot sign in
to do that, ask the panel's administrator for a reset link (see
[Signing in](#signing-in)).

Several keys in your SSH agent are fine. Too many failed connections from
one address are turned away for a while; wait a minute and try again.

## Sleeping and waking

A server can sleep while nobody plays: **Settings → Sleep → Sleep when
empty**, after a number of minutes with no players (15 unless you change
it). It needs the shared address.

While asleep it holds no memory, and shows **Asleep** in the server list in
Minecraft. Joining it wakes it: the first join is told it is waking up, and
a minute later you can join. Operators and up can also press **Wake** on
the server's page.

![The server list: one asleep, one online, one offline](images/servers.png)

## Extra ports

Some mods and plugins listen on ports of their own: voice chat, Geyser
for Bedrock players, a web map. Open them under **Settings → Network →
Extra ports** (or on the form). There are quick picks for Geyser, Simple
Voice Chat, Plasmo Voice, BlueMap and Dynmap, and the panel offers to open
the port of a known mod you installed, setting the mod up to match. A
server can have up to eight.

Each shows where players reach it: usually the game's own address with a
port of its own, which the settings show. A map port adds **Open BlueMap** (or Dynmap) beside the address.

A sleeping server wakes when someone reaches one of its extra ports too,
such as a voice chat client connecting or someone opening the map.

## Backups and snapshots

A **snapshot** is a server's files and settings at one moment. Taking one
does not stop the server. Snapshots of an organization's servers share
storage, so each costs only what changed. **+1.2 GB new when taken**
beside a snapshot is what it added then; later snapshots and library
worlds can share those files, so deleting it may free less.

![The Backups page: the daily schedule and each server's snapshots](images/backups.png)

**Taking one.** **Snapshot** on the server's page (operators and up).

**Every day.** Each server is snapshotted once a day without anyone asking,
at the time on the organization's **Backups** page. A server that has not
changed since its last snapshot gets no new one. Of these daily snapshots,
the newest of each of the last 7 days, 4 weeks, 12 months and 2 years are
kept; admins can change that, or switch daily snapshots off. Days with no
change do not count, so a server that stops changing keeps its history.
A server can have its own schedule, on its **Backups** tab: off, or its
own time and how many to keep.

**What is never removed for you.** Snapshots taken by hand, the ones taken
before a restore or a delete, named ones, and every snapshot of a deleted
server stay until someone deletes them. What the schedule lets go of is
removed at once: it does not go to **Recently deleted**.

**Names and colours.** An admin can name a snapshot, such as *Before the
1.22 update*, and mark it with a colour: the tag button on its row, or
**Name** in its details. The name is shown first, on the **Backups** pages
and wherever a snapshot is picked, and search finds it; the **Backups**
page can also show only named ones. A named snapshot is kept until someone
deletes it, even a scheduled one; a colour alone does not keep it. To take
a name away, clear it and choose **None**.

**Restore.** On a server's **Backups** tab, an admin's **Restore** on a snapshot puts
the server back to it: its world, settings, game version and mods. The
server stops while its files are put back, then starts again. A snapshot
is taken first, so you can undo it. Memory, storage, address and sleep are
left as they are. Only what changed since is written back, so putting a
server back to the same snapshot again, as between rounds of an event, is
quick even for a large world.

**What it holds.** Click a snapshot to see its details: when and why it
was taken, its size, how the server was set up, and the worlds among its
files, each with its size, the main one marked.

**A new server from a snapshot.** **New server** on any snapshot. Under the
name of a server that was deleted, it brings that server back. Otherwise it
is a copy, and the original is not touched.

**The Backups page** lists every snapshot of the organization's servers,
deleted ones included, by server or by time, with search and filters. A
failed or missing snapshot shows on the server list. Its storage figure is
the whole of it: snapshots, templates, library worlds and **Recently
deleted**.

### Recently deleted

**Delete** on a snapshot (admins and up), or on several at once, moves it to
**Recently deleted**, at the bottom of the **Backups** page. It is hidden
everywhere else: it cannot be restored, copied, or made a server of. It is
kept for 7 days, with who deleted it and how long it has left, and then
removed for good. Until then it still uses storage.

![Recently deleted, at the bottom of the Backups page: a snapshot with who deleted it and the days it has left](images/recently-deleted.png)

- **Put back** (admins and up) returns it to the list as it was, name and
  all. A deleted server's snapshots can be put back and the server brought
  back from one with **New server**, as from any other. While a deleted
  server has snapshots here, its name stays its own.
- **Removing it sooner**: only the panel's administrator can, one at a time
  or **Empty** for all of them. It cannot be undone.
- **How long** is set in [Instance settings](#instance-settings), for every
  organization; there, **Not kept** removes deleted snapshots at once.
- Only deleting does this. What the schedule lets go of is removed at once,
  and a snapshot in **Recently deleted** waits out its days whatever the
  schedule says.
- The activity log of a server says who deleted, put back or removed its
  snapshots.

**Offsite copy.** Where the panel has a second place to keep snapshots,
the **Backups** page says whether the copy is up to date. If this cluster's
copy is lost, the panel's administrator can bring them all back from
there. A snapshot in [Recently deleted](#recently-deleted) stays in the
offsite copy until it is removed for good here.

## Templates

A **template** is a server kept to make others like it: a lobby, a
minigame, a modded setup. The **Templates** page.

- **New template** starts from nothing (settings only: the world is made
  when a server first starts), from a server, from a snapshot, or from
  another template.
- **Save as template** on a server's **Backups** tab saves it as it is now,
  as a new template or a new version of one.
- A template keeps **Versions**. New servers get the newest, unless you
  choose one with **Use**.
- A template can give its servers a world of its own, from the library or
  uploaded, or a new world each time.
- **New server** on a template opens the form filled in from it.
- A template has [notes](#notes), written and changed on its form.

The **Templates** page lists them newest first, by when each was last
saved. **Sort** puts them by name or size instead.

## The world library

The **Worlds** page keeps maps to start servers from.

- **Add world**: upload a `.zip` or `.tar.gz` of a world or a save, or save
  one from a server or a snapshot (operators and up). **Save world** on a
  server's **Backups** tab does the same. A server or snapshot with
  [several worlds](#servers-with-several-worlds) lists them, with their
  sizes, to pick one; the main one is picked to begin with. The nether and
  the end come along, and so does the server's resource pack.
- A world can carry a resource pack, with **Required** and **Prompt**.
- A world has [notes](#notes), written as it is added and changed with
  **Edit**.
- **New server** on a world opens the form with it chosen. **Download**
  gives it back as a single-player save.
- A world's datapacks come with it. Its row says how many (*4 datapacks*);
  click its name to see each one, with its description and picture. A
  server given the world lists them on its **Content** tab straight away.

The **Worlds** page lists them newest first, by when each was added.
**Sort** puts them by name, size or game version instead.

A world in the library is kept unpacked, as its own files, with the
organization's snapshots. An uploaded archive is unpacked on the panel
when it is added; its size in the list is the world's own. A server made
from a library world, its snapshots, **Replace the world** and **Put back**
all share those files with the library, so a 4 GB map stored once does not
take another 4 GB with each server and snapshot that has it.

Worlds added before the library kept them unpacked are unpacked once,
under the same name and link, after the panel is updated. Each shows
*Unpacking* in the list meanwhile and can be used as before. If one cannot
be unpacked, for example when the panel's disk is too full, it says *Could
not unpack* with the reason, still works as before, and is tried again the
next time the panel starts.

## Nodes and moving servers

A new server goes to the fastest node with room, unless you pick one on the
form. Its page says which.

**Moving a server.** **Settings → Node → Move to**, choose a node, and
**Move**. The server stops for a while: its files are snapshotted and put
back on the new node, and it starts again if it was running. If its node is
down, **Move from snapshot** rebuilds it on another node from its newest
snapshot.

**The Nodes page** is for the panel's administrator: each node's speed,
memory, servers and players.

- **Measure speed** measures every node, to decide which is fastest.
- **New servers on \<node\>**, when off, keeps new servers off that node
  unless someone picks it.

**Usage bars.** At the foot of the sidebar, above **Help**, three bars show
how much of the whole cluster is in use, by anything, the same for everyone:
**Memory**, **CPU** and **Storage**, each out of what the nodes have. The
bright part of each is what avSYS's servers use: their memory and CPU, and
the storage given to servers and snapshots. Point at a bar to see the
numbers, with the memory given to servers that run. A bar turns amber from 80% and red
from 95%. For the panel's administrator, each opens the Nodes page. A node
that is down is left out. The bars are not shown where the cluster does not
report use, nor on a phone; Storage alone is not shown where a node does not
say how full its disk is.

## Instance settings

Settings for the whole panel, for its administrator: **Account menu →
Instance settings**, under **Nodes**.

- **Updates**: a newer avSYS, what is new and an **Update** button, and
  **Install fixes by itself**. See [Updating the panel](#updating-the-panel).
- **Sign-in**: how people sign in and make accounts, which are set when
  avSYS is installed (see [Install and operate](install.md#sign-in-providers)),
  and **Require two-factor for**: **Nobody**, **Admins and owners** (the
  default), **Operators and up** or **Everyone**. It goes by each person's
  highest role in any organization, holds however they sign in, and always
  includes you unless it is **Nobody**. People it covers are asked to set
  two-factor up at their next sign-in or page; a panel from before this
  setting has **Admins and owners** where its old switch, **Require
  two-factor for administrators**, was on, and **Nobody** where it was off.
- **Users**: everyone with an account, with their organizations and the
  Minecraft names they play as. Search by name, organization or player.
  The trash button deletes someone's account, after asking: their
  sign-ins (Discord and the rest), sessions, tokens, SSH keys, two-factor,
  Minecraft accounts and the invite links they made go, they are signed
  out everywhere at once, and their players come off the servers'
  whitelists and operators, as when someone leaves. The activity log keeps
  their name, and what they made stays. Someone who is the only owner of
  an organization is not deleted until someone else is made an owner.
  Your own account is not deleted here.
- **Deleted snapshots**: how long a deleted snapshot waits in
  [Recently deleted](#recently-deleted) before it is removed for good, from
  1 to 90 days (7 unless you change it), or **Not kept**, which removes it
  at once. Only you can remove them sooner.
- **Storage**: the storage class new servers keep their files on, from
  the cluster's: **Cluster default** (the cluster's own default class,
  named under it) unless you pick another, such as a pool of several
  disks (see [Servers on several disks](install.md#servers-on-several-disks)).
  Servers made new, copied, imported or made from a snapshot are put on
  it, unless they name a class of their own or come from a server that
  did; servers made before keep theirs. A server's **Settings** tab
  shows its class under **Storage**.
- **CurseForge**: the API key that lets people add content and modpacks
  from CurseForge. It is never shown again once saved; **Replace** or
  **Remove** it.
- **Accent**: the accent for everyone who has not picked their own (see
  [Your account](#your-account)). Amethyst unless you change it.

## Updating the panel

When a newer avSYS is out, **Instance settings** says so to the
administrator, with what is new and an **Update** button (the **Nodes**
page points there). The panel restarts on the new
version: players are disconnected for a moment, and servers keep running.
Everyone's page offers to reload once it is back.

**Install fixes by itself** has the panel install small fix releases on its
own, at a moment when nobody is playing. Bigger releases wait for the
button.
