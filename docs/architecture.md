# Architecture

How avSYS is put together: the parts, what a server is made of, how one
lives and sleeps, how content and snapshots work, and how the panel keeps
people to what they may do.

## The parts

One binary, `avsys`, runs in one pod and does five jobs:

| Part | Port | Code | What it does |
| --- | --- | --- | --- |
| Controller | – | `internal/controller` | Turns each `MinecraftServer` resource into a pod, a volume, services and secrets, and keeps its status. Also watches players and puts idle servers to sleep. |
| Web UI and API | 8080 | `internal/api`, `web` | The panel, and the REST API under `/api/v1` that it is built on. Serves uploaded resource packs at `/packs/`. |
| SSH gateway | 2222 | `internal/sshgw` | Checks people's SSH keys and relays them to a server's workspace. |
| Router | 25565 | `internal/router` | Sends players to the server their address names. Answers for sleeping and stopped servers, and wakes them. |
| Stand-in | any | `internal/router/standin.go` | Answers on a server's extra ports while its game is not running, and wakes it. |

The panel also keeps, on its own volumes:

- a SQLite database (`internal/store`) for people: accounts, sessions,
  organizations and roles, invites, API tokens, SSH keys, linked Minecraft
  accounts, saved player lists, templates and the world library's records,
  notes on servers, the groups servers, worlds and templates are sorted
  into, names and colours of snapshots (by snapshot ID), each
  organization's defaults for new servers (which only fill in the New
  server form), and the panel's settings, including its two SSH keys.
  Notes, groups and names are the panel's alone: never in a `MinecraftServer`, its
  files or the game;
- one [restic](https://restic.net) repository per organization
  (`internal/backup`) for snapshots;
- the game's command tree of each game version its servers run, in
  `commands/`, for the console to complete commands from.

Servers themselves live in Kubernetes. An organization `friends` gets the
namespace `mc-friends`, and each of its servers is a `MinecraftServer`
(short name `mcs`) there.

```mermaid
flowchart LR
  subgraph people[People]
    browser[Browser]
    ssh[SSH, SFTP, VS Code]
    game[Minecraft]
  end
  subgraph panel[avsys pod]
    api[Web UI and API :8080]
    gw[SSH gateway :2222]
    router[Router :25565]
    standin[Stand-in]
    ctrl[Controller]
    db[(SQLite)]
    repos[(restic repositories)]
  end
  subgraph ns[Namespace mc-org]
    mcs[MinecraftServer]
    subgraph pod[Server pod]
      mc[Game: itzg/minecraft-server]
      ws[Workspace: sshd, restic, rcon-cli]
    end
    pvc[(Volume /data)]
    ports[Service name-ports]
  end
  browser --> api
  ssh --> gw
  game --> router
  game -. extra ports .-> ports
  api --> db
  api --> mcs
  ctrl --> mcs
  ctrl --> pod
  api -- SFTP and commands over SSH --> ws
  gw -- relay --> ws
  router -- proxy --> mc
  ports -. game running .-> mc
  ports -. game not running .-> standin
  api -- RCON --> mc
  ws -- snapshots, append only --> repos
  mc --- pvc
  ws --- pvc
```

The panel is the only thing that reaches into the cluster. It runs as one
replica, replaced with `Recreate`, because the database is a single file on
a ReadWriteOnce volume. Game servers keep running while the panel is away;
connections through the router and the SSH gateway drop for that moment.

Nothing that moves data waits for ever. A connection to a workspace that
goes silent, even when asked whether it is still there (a stalled tunnel, a
pod on a node that stopped), is closed after 90 seconds, which fails the
file transfer, command or snapshot using it; one that never answers is
given up on after 20 (`internal/sshgw`). A browser's upload that sends
nothing for a minute, or a download it stops reading, is given up on too
(`internal/api/stall.go`), letting go of the server's files and its upload
lock. None of these limit how long something that keeps moving takes. The
page sends a part that failed again, from where the panel says it got to.

## The `MinecraftServer` resource

`api/v1alpha1` defines it. The `spec` is the same in the API as in the
cluster, so servers can be managed with `kubectl` or a GitOps tool as well
as with the panel; the API reference lists
[every field](api.md#the-server-resource). The panel installs and upgrades
the CRD itself each time it starts.

```console
$ kubectl get mcs -A
NAMESPACE       NAME       PHASE     VERSION   LOADER   PLAYERS   ADDRESS
mc-friends      creative   Running   1.21.4    paper    3         creative.friends.mc.example.org
mc-gt-drehmal   drehmal    Sleeping  1.20.1    fabric             mc.example.com
```

Work the panel has in hand on a server is kept as annotations on it
(`avsys.dev/asleep`, `avsys.dev/archived`, `avsys.dev/restoring`, `avsys.dev/importing`,
`avsys.dev/moving`, `avsys.dev/node`, and others), so a restart of the
panel picks it up where it was.

## What a server is made of

For a server `creative`, the controller makes, in its organization's
namespace, each owned by the `MinecraftServer` so that deleting it removes
them:

| Object | What it is |
| --- | --- |
| Pod `creative` | The game and the workspace, side by side. A bare pod: the controller decides when it is made again. |
| PersistentVolumeClaim `creative-data` | The server's files, mounted at `/data` in both containers. 10Gi unless set. It can grow, not shrink. |
| Service `creative` | Port 25565. `ClusterIP` for servers behind the router; `LoadBalancer` or `NodePort` for servers with an address of their own. |
| Service `creative-ports` | The extra ports of a server behind the router. See [Extra ports](#extra-ports-and-the-stand-in). |
| Secret `creative-rcon` | The RCON password. |
| Secret `avsys-workspace` | One per namespace: the key the gateway uses to reach workspaces. |
| Secret `avsys-curseforge` | One per namespace, where a server installs from CurseForge: the API key, read by the game as `CF_API_KEY`. |

The pod has two containers and no init containers:

- **`minecraft`**: [itzg/minecraft-server](https://github.com/itzg/docker-minecraft-server),
  tagged by the Java the server needs (`java8`, `java17`, `java21`,
  `java25`), unless `spec.image` names another. Its memory request and limit
  are both `spec.resources.memory`; the game's heap is sized under it. The
  controller gives it its settings as the image's environment variables:
  `TYPE`, `VERSION` and the loader build; `MODRINTH_PROJECTS`,
  `CURSEFORGE_FILES`, `MODS`, `PLUGINS` and `DATAPACKS` for content;
  `MODPACK_PLATFORM` and its fellows for a modpack; `RESOURCE_PACK` and
  `RESOURCE_PACK_SHA1`; `CUSTOM_SERVER_PROPERTIES`; `OPS` and `WHITELIST`;
  and `spec.env` last. Launch flags go in `USE_AIKAR_FLAGS` and
  `JVM_OPTS`, which the image puts last on the `java` command line.
  On Java 17 and newer (by the image's tag; an unknown version runs on
  `latest`), the panel also sets `JDK_JAVA_OPTIONS=-XX:-UseBASE64Intrinsics`.
  It turns off Java's AVX-512 Base64 decoding, which some x86-64 CPUs
  can be made to run out of bounds with
  ([CVE-2026-114938](https://www.wiz.io/blog/cve-2026-114938-rce-java4shell-openjdk),
  fixed in 17.0.21.1, 21.0.13.1 and 25.0.5.1); decoding takes the plain
  path instead. The `java` launcher, which every way the image starts the
  game goes through, puts `JDK_JAVA_OPTIONS` ahead of the command line, so
  the server's own flags and environment stay as they are. A server that
  adds `-XX:+UseBASE64Intrinsics` itself turns it back on. Where
  `spec.env` sets `JDK_JAVA_OPTIONS`, the panel's entry comes after it as
  `$(JDK_JAVA_OPTIONS) -XX:-UseBASE64Intrinsics`. Java 8 would not start
  with the flag, and 8 and 11 are not affected, so they get none. It is in
  the pod, not in the server's settings, so it goes into no copy or
  template, and the settings show only the server's own flags. A running
  server takes it at its next start.
  The image is pulled as Kubernetes does by default for a tag other than
  `latest`: once per node, then kept (see
  [Server images](install.md#server-images)).
- **`workspace`**: the image `avsys-workspace` of the panel's own version,
  with sshd, restic, rcon-cli and `mc`, running as the same user as the
  game. It is what SSH, the web terminal, the file browser and snapshots
  reach. It stays while the game is stopped or asleep, so a server that
  will not start can still be fixed.

Both share `/data` and a small in-memory volume holding the console's
input pipe, which is how a command typed "as the server" reaches the game.

### The console's commands

The console completes commands from the game's own command tree: every
command, subcommand and argument, as the game's parser has them. The game
writes it out as `reports/commands.json` when its data generator is run
with `--reports`, so the panel does that once for each game version, the
first time someone at a console of that version asks:

1. It looks up the version's server jar and its Java in Mojang's list.
   Versions before 1.13 have no command tree, and get none.
2. It makes a pod `avsys-commands-<random>` in the server's namespace,
   owned by the server and preferring its node: the server image of that
   Java, which downloads the jar and checks its SHA-1, runs the generator
   (`-DbundlerMainClass=net.minecraft.data.Main` from 1.18 on, the jar's
   own `net.minecraft.data.Main` before) and prints the tree, gzipped. It
   asks for 512 MiB, may use 1 GiB, and takes 5 to 20 seconds.
3. The panel reads the tree from the pod's log, checks it, removes the
   pod, and keeps the tree, compacted and gzipped (10 to 25 KB), in
   `commands/<version>.json.gz` on its volume. Browsers are sent it as it
   is kept, and keep it by its ETag.

Mojang's sites do not always answer (see [Asking Mojang](#asking-mojang)),
so both are asked again:

- The list of versions and a version's page, at `launchermeta.mojang.com`
  and `piston-meta.mojang.com` in turn. Where neither answers, what was
  read from it before is used, however old.
- The jar, in the pod, at `piston-data.mojang.com` and
  `launcher.mojang.com` in turn, in up to three rounds 5 and 10 seconds
  apart: 4 seconds to connect, 3 minutes to download, and curl tries twice
  more, on a new connection, on any error (only after a timeout or a
  server error in the image of Java 17, whose curl is older). A jar that
  is not the one Mojang lists is not used.

One version is made at a time. One that could not be made is tried again
a minute later, then two, four and so on up to 30 minutes; the first ask
once the wait is over starts it again. Meanwhile, and for versions without
a tree, the console completes from the running server's help alone (below).

Commands that mods and plugins add are not in that tree. The game sends
its whole tree only to players, as a packet when they join; what it tells
anyone else is its `help`, one line per command in Brigadier's short form
of usage:

```
/bingo [card|difficulty|reroll|lobby|goal|mode|options|timelimit|start]
/bingostats [<player>|reset]
/xp -> experience
```

`[a|b]` are subcommands the command runs without, `(a|b)` one it needs,
`<name>` an argument, `-> name` another name for a command, and `...` a
command starting again. So when a console asks for a running server's
commands, the panel reads its help over RCON (`internal/api/modcommands.go`):

1. `help`, or on Paper and its kind, where `help` is Bukkit's pages of
   topics, `minecraft:help`. Over RCON the lines come with nothing between
   them, so they are split at each `/` outside brackets.
2. It keeps the commands the version's tree does not have, leaving out a
   namespaced name (`luckperms:lp`) of one there is without.
3. For each subcommand named only among others (`card` in `bingo
   [card|…]`), it asks for the help of the command it is under
   (`help bingo`, then `help bingo card`, …), which says what comes after
   each of them, as far down as words go: an argument cannot be asked
   about. At most 512 asks, 6 words deep, and 20 seconds.
4. What it read is added to the version's tree after the game's own
   commands, as nodes of the same kinds; an argument of no known kind has
   no `parser`, and the console offers it by its name only. A command the
   game has stays as the game has it.

Where `minecraft:help` says nothing, the command names on Bukkit's pages
are taken, as commands with nothing known after them. Only `help` and
`minecraft:help` are ever run. What was read is kept in memory for that
run of the game (its container), and read again once it is started again.
A server that is not running has the game's commands only; one whose help
could not be read too, and it is asked again a minute later. Requests wait
up to 4 seconds for the help, then are answered `202` to ask again.

Where the version's tree is not there (being made, could not be made a
moment ago, or a version before 1.13), a running server's help alone is
what the console completes from: every command it lists, the game's own
included, read as above with nothing left out as the tree's. The tree sent
says so at its root, `"partial": "making"` or `"partial": "later"` (none
before 1.13, where nothing better is to come), and browsers ask again every
3 or 15 seconds until the game's tree is there. Then the game's commands
are the tree's, and the same reading of the help adds the rest: the help is
not read again. Before 1.13 the game's help is pages of usage of its own
kind (`--- Showing help page 1 of 9 (/help <page>) ---`, then
`/ban <name> [reason ...]`); every page is read, for names only, and on
Spigot, whose `minecraft:help` is that, Bukkit's pages are.

The console in a server's terminal, `mc console` (`cmd/mc`, in the
workspace image), completes from the same tree. The workspace has no
account on the panel to ask with, and a key put there would be open to
everyone with a shell on the server, so the panel brings the tree to it:
while a terminal is open on a server, over SSH or in the browser, it keeps
the tree, as a browser would be sent it, in the workspace's
`/tmp/avsys/commands.json.gz` with its ETag beside it, looks every 15
seconds (3 while it is being made) and puts it there again when it has
changed (`internal/api/terminalcommands.go`). `mc` reads it again when the
file changes. The completion itself is `web/src/lib/completion.ts` in Go
(`internal/console`); both are tested against the answers in
`web/unit/completion-cases.json`, which the web's tests write, so the two
complete alike. `mc` asks who is on with a server list ping, which the
game does not log, and not over RCON, where a second connection could mix
up the panel's answers.

## The life of a server

`spec.state` is what people want: `Running` or `Stopped`. `status.phase`
is what is: `Stopped`, `Stopping`, `Starting`, `Running`, `Sleeping` or
`Error`.

```mermaid
stateDiagram-v2
  [*] --> Starting: made, state Running
  [*] --> Stopped: made, state Stopped
  Starting --> Running: game ready
  Starting --> Error: crashed, or will not start
  Error --> Starting: restart
  Running --> Stopping: stop, restart
  Stopping --> Stopped
  Stopped --> Starting: start
  Running --> Sleeping: no players for idleMinutes
  Sleeping --> Starting: a player joins, or an extra port is reached
  Running --> Starting: restart
```

- A stopped or sleeping server still has its pod, with only the workspace
  in it. Starting it makes the pod again with the game.
- A change to a running server's settings is not applied under it:
  `status.pendingRestart` says it waits for the next restart. Each pod
  notes the settings it was made with (the `avsys.dev/started-with`
  annotation), and only a difference between the pod made from those and
  the pod made from the settings now counts, both as this panel makes
  pods. A panel upgrade, which makes pods a little differently (other
  images, environment, labels), so asks no running server to restart: its
  pod is `status.outdated`, runs on as the earlier panel made it, and is
  made again at its next restart. A stopped or sleeping server's pod,
  with no game in it, is made again at once. Pods made before the note
  are taken as made with the settings they have. Operators and the
  whitelist, which the panel gives a running game as they change, wait
  for nothing. The same note is what a discard puts settings back to:
  `status.discardable` names what waits and can be put back
  (`controller.Discard`), which leaves out content and what is tied to
  its files.
- **Restart.** A running server whose settings have not changed, in a
  pod that is not outdated, is told to stop over RCON, and its container
  starts again in place. Otherwise its pod is made again.
- **RCON.** The panel keeps one RCON connection open to each running game,
  to ask how fast it ticks and to read its lists: the game logs each
  connection made to it. A stopping game waits for every RCON connection to
  close, logging a warning a second, so the panel closes its own first:
  before it tells the game to stop or restart, when `stop` is typed at its
  console, when the game logs `Stopping server` (the panel follows its log
  while the connection is open), and when the server is seen asked to stop,
  sleep or restart, or no longer running. It makes none again until the
  server is seen running again, or two minutes later if it never stopped
  (`internal/api/rconlines.go`). The game gathers what an RCON command
  prints in one place for all its connections, emptied as each command
  starts, so two commands at once on two connections can each get the
  other's output. The panel sends one game one command at a time, on
  whichever connection: console commands, the lists, how fast it ticks,
  reading its help and the saves around a snapshot take turns. Commands
  from elsewhere, such as `mc run` in a server's shell, are not in that
  queue.
- **Health.** The image's own health check decides when the game is
  ready. A game still loading is given time before the pod is replaced.
- **Players.** Every ten seconds the controller asks each running game, as
  the server list does, who is on it, and writes `status.players` and
  `status.lastActive`.
- **Delete.** The panel stops the server and takes a last snapshot, then
  deletes the resource; Kubernetes removes what it owns. There are no
  finalizers. A new server with the same name waits until the old one's
  objects are gone.

### Sleeping and waking

A server behind the router can sleep: `spec.sleep.enabled`, after
`idleMinutes` (default 15) with nobody on it. The controller's player watch
decides it, and marks the server with the annotation `avsys.dev/asleep`;
the pod is then made again without the game, so it holds no memory.

The router keeps answering for it:

```mermaid
sequenceDiagram
  participant P as Player
  participant R as Router
  participant K as MinecraftServer
  participant C as Controller
  P->>R: server list ping, creative.friends.mc.example.org
  R->>K: look up by hostname
  R-->>P: "Asleep. Join to wake it up."
  P->>R: join
  R->>K: remove avsys.dev/asleep
  R-->>P: "Waking up. Join again in a minute."
  C->>K: sees the change
  C->>C: makes the pod again, with the game
  P->>R: join, a minute later
  R->>P: proxied to the game
```

For a stopped server the router says "Offline", for one starting "Starting
up", for an archived one "Archived.", and for an address that is no
server's "Unknown server". In the server list, a server shows its own icon
whatever its state.

### Archived servers

An archived server has the annotation `avsys.dev/archived`, `kept` or
`freed`. The controller then deletes its pod (and, for `freed`, the volume
it made for it), makes nothing else for it, and says `Archived.` in its
status. Its Services stay, so its address and public ports are kept. It
holds no memory in the nodes' count, and nothing wakes it: the router and
the stand-in answer as for a stopped server, and the panel's start, copy,
snapshot, restore and move refuse it. Unarchiving `freed` sets
`avsys.dev/restoring` to its newest snapshot in place of the mark, so the
controller makes a new volume and holds the game off while the panel puts
the snapshot back, as a restore does. The snapshot an archive that frees
its space takes is whole (restic tag `whole=yes`): like a move's, it has
the workspace home, and is put back with it.

### Extra ports and the stand-in

A server behind the router can have up to eight extra ports (voice chat,
Geyser, a web map). They are on the Service `<server>-ports`: a
`LoadBalancer` taking ports from the install's range, on the router's
address where the load balancer can share it, or `NodePort`s where no range
is set. The public port given to each is kept in the annotation
`avsys.dev/public-ports`, and shown in `status.ports`.

While the game is not running, the controller has that Service select no
pod, so the cluster gives it no endpoints of its own, and points it at the
panel's pod instead with an EndpointSlice it makes. The panel listens
there:

- A UDP ping from a Bedrock client is answered with the server's state;
  any other UDP packet (a Bedrock join, a voice chat client) wakes it.
- A TCP connection that sends anything wakes it. A web browser, such as
  one opening a map, is told the server is starting and to wait.

When the game is running again, the Service goes back to the pod.

### Which node

A game's speed is mostly one core's speed, which Kubernetes does not know,
so the controller places servers itself. A new server goes to the node with
the highest `avsys.dev/score` label that is ready, does not have
`avsys.dev/game-servers=false`, and has the server's memory free (counted
from what pods request, and what placed servers will). The choice is the
annotation `avsys.dev/node`, and the pod is pinned there with node
affinity. A server with its own `nodeSelector` is left to the scheduler.

**Moving** a server whose files are on one node's own disk goes by
snapshot: it is stopped, snapshotted, its volume deleted, a new volume made
on the new node, and the snapshot restored there. If that fails, it is put
back where it was. A server on a node that is down can be rebuilt elsewhere
from its newest snapshot.

## How content gets installed

Content is settled when it is added, not when the server starts.

1. The panel pins each Modrinth or CurseForge entry to one version that has
   a build for the server's loader and game version. It reads the file to
   see which Java it was compiled for, and prefers a version that runs on
   the game's own Java. The entry, with its version and Java, goes into
   `spec.mods`.
2. If some content needs a newer Java than the game's, the server's Java is
   raised to match, which picks the image's tag.
3. The controller hands the list to the image: Modrinth entries as
   `MODRINTH_PROJECTS`, CurseForge mods and plugins as `CURSEFORGE_FILES`,
   files from an address as `MODS`, `PLUGINS` or `DATAPACKS`. Uploaded files
   are kept in the server's own files under `.avsys/content` and named the
   same way.
4. At each start the image downloads what is listed and removes what is
   not. What Modrinth content needs is listed with it (below); on a server
   made before that, it is fetched by the image and not pinned.

**What content needs** (`internal/api/dependencies.go`). The image fetches
a project's required dependencies by Modrinth project, and so cannot tell
that a server has one already as a fork, a renamed jar or a mod inside
another; it also takes a dependency that is a modpack. So on the servers
it makes (`spec.dependenciesListed`, which copies and restores take from
their original), the panel lists them itself and tells the image
`MODRINTH_DOWNLOAD_DEPENDENCIES=none`, unless the server's own `env` says
otherwise or it runs a modpack:

- Only when someone adds a Modrinth entry, or gives it another version:
  through the Content page, the new-server form, an import or the API.
  Never at a start, nor in a look at the server's folders.
- For each required dependency of the version: nothing is added if the
  list has that project, or if any jar on the list or found in the
  server's folders gives its mod ID. The IDs are read from each file as it
  is added (`modmeta.go`): `fabric.mod.json` and `quilt.mod.json` (`id`,
  `provides`), `mods.toml` (`modId`), `plugin.yml` (`name`), and the jars
  nested in it, kept as the entry's `provides`.
- Nothing is worked out while the IDs of a jar of the server's own are
  unknown. An upload with none kept (one noted before the panel kept them,
  as on a server imported then) or a found file not read whole is read
  first, from the server's files through its workspace, and what an upload
  gives is kept on its entry. A file that is not there gives nothing. Where the server's files cannot be reached,
  a person's change is refused ("Can't check this server's files right
  now"), and the move of an older server (below) waits for the next round,
  with nothing changed. Otherwise a fork kept as an upload would look
  missing and the original be added beside it.
- Otherwise it is added as an entry with `dependency` and `neededBy`, at
  the version Modrinth names if that is for the server's game version and
  loader, else the newest that is, and its own needs are worked out the
  same way. A project that is not a mod, plugin or datapack (a modpack, a
  resource pack, a shader) is left out, and said once in the log.
- Modrinth is asked up to three times; with no answer the change is
  refused and nothing is changed. A version on the list is never changed.
- An entry the panel added goes when nothing that someone added needs it
  any more, and when a file someone adds gives its mod ID (an import's
  fork, uploaded after the server is made with its Modrinth entries).
- What gives a needed mod ID, added by the panel or by someone, notes what
  needs it (`neededBy`) and cannot be taken off while that stays.
- A version picked for an entry is read again, for what its file gives.
- A change that has the image stop downloading dependencies (its env's
  override taken off, or its modpack with extra mods kept) works out what
  every Modrinth entry on the list needs, in that change.
- Servers made before (`listolder.go`): a loop goes over the servers a
  minute after the panel starts and every 10 minutes after. Each one
  without the flag, with a Modrinth entry, no modpack, and no
  `MODRINTH_DOWNLOAD_DEPENDENCIES` in `env` other than `none` or
  `required`, is moved while it is stopped, asleep or failed, one at a
  time: the same change as a `PATCH` naming `dependenciesListed: true`,
  written once or not at all, and noted in its activity
  (`content.dependencies`, by no one). One that fails (Modrinth not
  answering) is left as it is and tried again 4 hours later. When those
  tries are due is only kept in memory: a panel started anew tries at
  once.

A restart never changes what is installed. Changing the game version or
loader pins each entry again for the new one. A file of the server's own
that a list names (an upload) and that is not there is left out of what
the image is given, with a line in the log, rather than the start
failing over it.

**Content found in a server's folders.** A server may have mods, plugins
and datapacks the panel did not add: put in its folders by hand, or
brought in with an import or a snapshot. The panel looks for them
(`internal/api/found.go`) through the workspace, in `mods/`, `plugins/`
and the world's `datapacks/`, leaving out what it or the image put there:
its own uploads and datapacks, and every file in the image's records
(`.modrinth-manifest.json`, `.curseforge-files-manifest.json`,
`.var-list-manifest.json` in each folder, and a modpack's), and what the
software keeps there by itself: only `.jar` files right in `mods/` and
`plugins/` count, never their folders (Paper's `.paper-remapped`,
plugins' own folders), and in `datapacks/` only `.zip` files and folders
with a `pack.mcmeta`, but Bukkit's own `bukkit`. Names and descriptions
are kept as one line of plain text. It hashes each
new or changed file (SHA-1), asks Modrinth about all of them in one
`POST /v2/version_files`, and names those it has from
`GET /v2/projects`; the rest are named by their `fabric.mod.json`,
`quilt.mod.json`, `mods.toml`, `neoforge.mods.toml`, `plugin.yml`,
`paper-plugin.yml` or `pack.mcmeta`, or by file name. It looks every five
minutes, and sooner once a server starts or stops, its files are changed
through the panel, an import or restore is done, or its Content page is
opened; not while the game is starting or stopping. A look runs on its
own, not on the request that asked for it, which is answered at once; the
page hears what it changed as an event. Each new file is read whole for
its hash, a few at a time, which over a slow connection to the workspace
is most of what a look takes.

What it finds it takes into `spec.mods` (`internal/api/foundimport.go`),
without changing a file:

- A file Modrinth has, under the name Modrinth gives it, becomes that
  project pinned to that version, if every project it requires is listed
  too. Given it, the image finds the file there (it skips a file that
  exists and checks its hash), and does not fetch what an explicitly
  listed project needs again. A mod that needs a project that is not
  listed would make the image fetch a second copy of it, so it becomes an
  upload instead.
- Anything else becomes an upload kept where it was found: the entry's
  `file` is its place, and the image is not handed it, so nothing is
  copied and no copy can ever be put over it. A file read only part of the
  way, as over a connection dropped mid-read, is not listed until a later
  look reads it whole. Taken off the list, the file is deleted.
- The pod is noted as already running what the list says (the
  annotation `avsys.dev/settled`, `<pod UID>@<generation>`), so the
  controller neither restarts it nor says it waits for a restart. A pod
  restarted in place keeps the settings it was made with, and the image,
  whose records do not list the taken files, leaves them as they are.
- The projects taken from Modrinth are also noted in
  `.avsys/imported-modrinth`, which the game container's command counts
  as installed: a server starts with them while Modrinth does not answer,
  before the image has recorded them itself.
- Which files were taken is noted on the server (`avsys.dev/imported`),
  with each one's SHA-1 (a folder's from the files in it), until the image
  has them in its records. When someone takes an entry off through the
  panel, or changes it to another version, its file is noted to go
  (`avsys.dev/content-removed`) in the same change, and deleted while it
  still has that hash: one changed since stays, and is found again. A list
  changed any other way (kubectl, a restore, a template) deletes nothing:
  what is no longer on it is found again and taken in again.

**Starting while a site is down.** The image asks the sites it installs
from about the loader and the content on every start, even when the server
has them, and the start fails when one does not answer. So the game
container's command, before the image starts, asks first, for a few
seconds. When a site does not answer and the server already has what it
asks for, the image is told to start with that: the Paper or Folia build,
the Fabric, Forge or NeoForge loader, the Quilt or Purpur jar (started as
the image's `CUSTOM` type), Modrinth content and files from an address. The
container's log says so, as `[avsys] <site> does not answer: starting with
the installed …`. A first start, and another game version, build or pack
version, still need the sites. Vanilla asks nothing once installed.

A modpack's start asks Modrinth or CurseForge about the pack, an uploaded
pack's asks the loader's site (Fabric's, or Mojang's for Quilt), and a
CurseForge Fabric pack's asks both. When one does not answer and the
server has that pack version with all its files, the image is not given
the pack: it starts the loader the pack set up, as for a server of that
loader, and leaves the files as they are.

**Modpacks** are the image's own: `MODPACK_PLATFORM=MODRINTH` with the
pinned version, `AUTO_CURSEFORGE` with the pinned file, or an uploaded
`.mrpack` kept in the server's files. A new pack version is installed with
its own files; an uploaded pack's own files are put back on each start.

**Resource packs.** A server offers players one pack. Several are joined
into one by the panel (`internal/packmerge`). An uploaded or joined pack is
kept in the server's files, so snapshots carry it, and served by the panel
at `/packs/<sha1>.zip`; players' games fetch it from there, so that address
must be reachable by them.

**Players.** The whitelist and operators are the image's `WHITELIST` and
`OPS`, from the server's own lists, its saved lists, and its members by
role. While the game runs, the panel keeps them up with `whitelist` and
`op` commands over RCON, and reads the game's lists once a minute.

### Asking Mojang

From some networks, a new connection to Mojang's sites (Azure Front Door,
150.171.110.x) never gets an answer: about one in six from a home line, and
one in four to seven from a pod, whose source port the cluster's NAT picks
at random from 1024 to 65535. It is the port: one that fails fails every
time, and a new connection almost always works. So everything the panel and
the router ask Mojang goes through `internal/mojang`:

- Connecting gives up after 4 seconds, and each try is on a new connection
  (an HTTP/2 connection that stops answering is pinged and closed).
- A request is tried up to 5 times, 6 seconds each, 0.5, 1, 2 and 4 seconds
  apart: under 40 seconds at most. No answer, 408, 429 and 5xx are tried
  again; any other answer, such as 404 for a name nobody has, is Mojang's
  answer and is not.

This covers the version lists, name and UUID lookups
(`api.mojang.com`, `sessionserver.mojang.com`), skins
(`textures.minecraft.net`), and the router's check that a player joined.
Names pasted for a saved list are checked ten at a time
(`api.minecraftservices.com`'s bulk lookup), four batches at once, 45 seconds
for all. The players of batches that are answered are added; the names of
a batch that never is come back as `unchecked`, apart from those no account
has (`missing`), and the page offers to try them again. Names looked up in
the last 5 minutes are not asked again. A name or UUID lookup kept past its
time is never used, as the version list's is: who a name belongs to can
change. Members' accounts are looked up for new names in turn, those looked
up longest ago first, 20 seconds a look.

A server's `playerUUIDs` are filled in as its settings are saved, and as
its game runs. Those of a server that is asleep or stopped, as one made
before the panel kept them, are filled in by the minute's look, 20 servers
a look: from `whitelist.json` and `ops.json` in its files, read through its
workspace, and from members' and saved lists' accounts, never Mojang by
name, as an old name may be someone else's now. A server is looked at again
in 6 hours, or in 10 minutes if its files could not be reached. Accounts
alone ask no restart: the running game is given them as they change. The
names are then kept current with the others, 30 lookups a look over all
servers and saved lists, each account at most every 6 hours.

The game looks names up with Mojang itself, once, for `whitelist add` and
`op`, and says "That player does not exist" when it gets no answer. For such
a name the panel finds the account itself: from its saved lists and members'
links, or Mojang. No game takes a UUID in these commands, so a whitelisted
player goes into `whitelist.json` by UUID, followed by `whitelist reload`,
and an operator is asked for three more times, 2 seconds apart. A name is
left out for an hour only when Mojang says no account has it; one that
still could not be added is tried again in 2 minutes.

## Snapshots

Each organization has one restic repository on the panel's backups volume,
`/backups/<org>`, with its password in `/backups/<org>.key`. Servers that
share files store them once.

A snapshot is taken **inside the server's workspace**, which has the files:

1. The panel opens an SSH connection to the workspace and forwards a Unix
   socket into it, behind which it serves the organization's repository as
   a restic REST server in **append-only** mode.
2. If the game is running, the panel tells it over RCON to stop saving and
   to write everything out (`save-off`, `save-all flush`). While the
   snapshot runs, the workspace's `mc` command refuses to turn saving back on.
3. The workspace runs `restic backup /data`, with a record of the server's
   settings written into the files first (`.avsys/snapshot.json`). The
   workspace's own home and download caches are left out.
4. The panel turns saving back on. If the game restarted underneath, the
   snapshot is thrown away.

Through that channel a server can add to its organization's repository and
read from it, but not delete or overwrite anything. Only the panel removes
snapshots, with `restic forget` and `prune`, as retention says, or once a
snapshot a person deleted has waited out its days (see Recently deleted
below). Retention works out what the policy would remove itself, as
restic's `forget --keep-*` does (a test holds the two to the same answer),
over the server's scheduled snapshots that are neither rejected nor in the
bin, which restic cannot be told to leave out. It leaves out snapshots that
have a name in the panel (read while it holds the repository, which naming
a snapshot holds too), and forgets the rest by ID. A snapshot's name goes
when it does; any left for a snapshot the repository no longer holds are
dropped the next time the organization's snapshots are listed, read in the
same pass as the list.

**Recently deleted.** A snapshot someone deletes is not forgotten at once.
The panel notes it in `/backups/<org>.bin`, beside the repository, with
when and by whom, and leaves it in the repository whole, under its own ID. Every list and lookup
of the repository leaves out what that file names, as it does rejected
snapshots (`<org>.rejected`), so nothing can restore it, copy it or make a
server of it; its name in the panel and its server's notes are kept for
when it is put back. **Put back** takes it off the file. Once its days are
up (`binDays`, a setting of the panel, 7 unless changed; 0 forgets at once
as before), the panel's bin loop, which looks once a minute at each file
alone, forgets and prunes what is due in one `restic forget --prune`, with
the repository held alone and the same lock handling as any removal
(`unlock --remove-all`, `--retry-lock`), and only then takes it off the
file. Only the instance admin can do that sooner, and deleting an
organization, which removes the repository and the file, is refused to its
owners while anything is there to remove, also when restic cannot be run to
count it.

Retention never goes through the bin: what the policy lets go of is
forgotten at once. The policy is applied as if what is in the bin were not
there: a deleted snapshot never takes the place of one that was not, and
waits out its days whatever the policy says. A snapshot taken only if
something changed (the daily
one, the final one, the one a copy is made from) is compared with the
newest of its server's that is not in the bin (`--parent`), or taken
whatever changed if all of them are: otherwise emptying the bin would leave
no copy of the files as they are. A deleted server's name stays reserved
while it has snapshots in the bin. The repository is what counts: losing
the file only brings what was in the bin back into the lists, and the
offsite copy keeps a snapshot in the bin until it is removed for good here.

**Restore** takes a snapshot first, stops the server, restores the files
with `restic restore --delete --overwrite if-changed` inside the
workspace, and puts the server's software settings back from the record.
A file whose size and modification time are the snapshot's is not read,
only its permissions and times set, so putting a server back to the same
snapshot again, as between rounds of an event, reads and writes only what
changed. Snapshots are taken with `--ignore-ctime`: a restore sets the
times of every file it puts back, which changes their change time, and the
snapshot taken before the next restore would otherwise read every file
again. A file is still read when its size, modification time or inode
changed.

**Templates and the world library** live in the same repository, as
snapshots the organization's snapshot list does not show (tag
`trigger=template`). A library world is one snapshot under the host
`world-<id>`, of the world's own files laid out as a server has them:
`/data/world`, and `/data/world_nether` and `/data/world_the_end` where the
Nether and the End were kept apart (tag `form=folders`). restic stores data
in content-defined chunks, once per repository, so a server made from that
world, and every snapshot of it, store only what changed from the library's
copy.

- **Upload.** The archive (`.zip`, `.tar`, `.tar.gz`) is unpacked on the
  panel, in Go, into `/backups/.work/<org>/<random>/data/world`, and that
  folder is backed up there with the panel's restic. The rules are the
  import's: only files and folders, never links or `session.lock`, nothing
  outside the folder, the world's folder as the page found it and the
  Nether and End beside it, a `level.dat` in it, and no more than the free
  space on the panel's volume. The snapshot is checked against what was
  unpacked (file count, bytes, `level.dat`) before it is kept.
- **Save from a server or a snapshot.** The server's snapshot (taken first,
  for a running server) is copied with `restic rewrite --include` of its
  world folders under the world's host: no file data is read or copied.
- **Use** (new server, **Replace the world**, **Put back**, a template's
  copy of the world, `import?library=`). The workspace restores the
  world's snapshot with `restic restore` straight into the import's
  staging folder, and the import's script moves it into place as it does
  for an unpacked archive: the Nether and End where the server's software
  keeps them, links dropped, the snapshot first for a replace.
- **Download** builds a single-player save zip as it is sent, from
  `restic dump` of the world's folders.
- **Datapacks** (`internal/api/worlddatapacks.go`) are read as the world is
  kept, by the rules and code of content found in a server's folders, and
  kept with it in the store, their pictures with the images: listing the
  library reads no snapshot. An upload's are read where it was unpacked; a
  saved one's from its snapshot, with `restic ls` of its `datapacks` folder
  and the folders in it, and a `restic restore` of only each `.zip` and
  each folder's `pack.mcmeta` and `pack.png`, by the sizes listed: for at
  most the 400 datapacks read, each `.zip` up to 64 MB and each picture or
  `pack.mcmeta` up to 4 MB, 512 MB in all, and only with that and the
  room kept free while a world is unpacked free on the panel. A datapack
  past those is listed by its name alone. Those of a world kept before are
  read so once, in the background, as the panel starts or when the library
  is first listed.

Before, a library world was one file in its snapshot, the archive as it was
uploaded or a tar of the saved folders, which shares nothing with a
server's snapshots. As the panel starts it converts each such world, one at
a time and under the same ID: the archive is unpacked and kept under
`world-<id>-unpacking`, checked, copied under `world-<id>` with the world
held, and only then is the archive removed. A world that fails keeps its
archive, works as before, and shows why in the library; leftovers of a run
that was cut short are removed on the next start. Templates' own uploaded
worlds are still kept as archives.

**Offsite.** The panel copies each organization's repository to a second
place with `restic copy`, a couple of minutes after it changes, and removes
there what was removed here. The offsite password is the operator's, not
the one beside the local repository.

## Security

### Who people are

- **Sessions.** Signing in in a browser sets the cookie `avsys_session`: a
  random token, kept in the database only as its SHA-256. It lasts 30 days
  from sign-in. It is `HttpOnly` and `SameSite=Lax`, and `Secure` when the
  panel's address is `https://`. Each session records its browser and
  address; the Account page lists them and ends any of them. Changing a
  password, or using a reset link, ends the others.
- **API tokens** are `avsys_` and a random string, sent as
  `Authorization: Bearer`. They too are kept only as a hash. A token acts
  as its owner.
- **Passwords** are hashed with argon2id. A sign-in for an account that
  does not exist takes as long as a wrong password.
- **Two-factor.** A sign-in for an account with two-factor, by password
  or through a provider, gives a five-minute challenge, held in memory
  under a cookie; the code (from an authenticator app, or a one-time
  recovery code) finishes it, and only then is a session made (and an
  invite it came with taken). The setting `signin.two-factor` says who
  has to have it: `nobody`, `admins`, `operators` or `everyone`, by each
  person's highest role in any organization, and always the instance
  administrator unless `nobody`. It is checked on every request: a
  browser session of someone who has to and has not set it up answers
  `two_factor_required` to all but setting it up, so someone made an admin
  is held at their next request. API tokens are not asked for a code; a
  token is made only by someone who has two-factor where they have to.
  Setting it up, turning it off and new recovery codes take the password,
  or, for an account with none, a session signed in within ten minutes.
  A panel just installed has `admins`; one from before took its old
  switch, `signin.admin-two-factor`, as `admins` where on and `nobody`
  where off.
- **Providers.** GitHub, Discord, Google and OpenID Connect sign-in use the
  authorization code flow with state and PKCE. An account is linked by the
  provider's ID for the person, never by email. With passwords off, the
  first account can only be made through the setup link in the panel's
  log.
- **Rate limits.** Eight wrong passwords for one username from one address
  within ten minutes hold that pair off; two-factor codes are limited per
  account, from anywhere. The address is the connection's own.

### What they may do

- **Roles.** Each membership has a role: viewer, operator, admin or owner,
  each able to do what the one before can and more. The instance
  administrator acts as an owner in every organization they are not a
  member of, and alone can make organizations, give domains, see the
  Nodes and Instance settings pages, and make reset links. See the
  [user guide](user-guide.md#roles).
- **Checked on every request.** Each route decides the role it needs, from
  the organization in its path. Someone outside the organization is told
  it does not exist. A test runs every organization route as every role,
  and fails for a route added without that decision.
- **CSRF.** A request that changes something must carry the header
  `X-Avsys`, unless it has an API token. Browsers cannot add a custom header
  to a request from another site without the panel's leave, which it never
  gives. The page is not shown in frames on other sites.
- **SSH.** The gateway knows people by the SSH keys on their account, and
  lets in operators and above, to servers of their organizations only. It
  reaches the workspace with a key of its own, which no person has. It
  takes no passwords. An address that keeps failing to sign in is turned
  away for a while, and only so many connections may wait to sign in, so
  that it can face the internet (see the install guide).
- **Uploaded pictures** are drawn again by the panel as small PNGs before
  they are stored or served.

### What the panel may do in the cluster

The panel's service account has a ClusterRole for what it manages:
`MinecraftServer` resources, namespaces (one per organization), pods,
services, PVCs, endpoint slices, the secrets it makes (read one at a time,
never listed), node labels it sets, metrics, each node's kubelet stats
summary (`get` on `nodes/proxy`, for how full the disks are), the
cluster's storage classes (`get` and `list`, to pick the one new servers
are made on), pod logs and port forwards, and the CRD. To update itself it has, in its own namespace only, `get` and
`patch` on its own Deployment by name (`selfUpdate`).

### One organization, one trust boundary

Servers of an organization share a snapshot repository, and someone with
a shell on one of them could, with effort, read snapshots of another. Put
servers that must not see each other's files in different organizations.

## Updates

The panel asks GitHub for its newest release every six hours. Pressing
**Update** in Instance settings patches the image of its own Deployment, and
the cluster starts the new version in its place. With "Install fixes by
itself" on, it does so for a newer patch release by itself, every ten
minutes looking for a moment when no game has anyone on it. The workspace
image follows the panel's version.

## Where to look in the code

| Path | What is there |
| --- | --- |
| `api/v1alpha1` | The `MinecraftServer` resource |
| `cmd/avsys` | The binary: flags, and how the parts are started |
| `cmd/avsys-uitest` | The panel with stand-ins for the cluster and the internet, for browser tests |
| `internal/controller` | Reconciler, pod rendering, placement, extra ports, player watch |
| `internal/api` | HTTP API, live events, console, terminal, files, snapshots, templates, worlds |
| `internal/auth` | Passwords, two-factor, sign-in providers |
| `internal/sshgw` | SSH gateway |
| `internal/router` | Hostname router and the stand-in |
| `internal/store` | The SQLite database |
| `internal/backup` | Snapshot repositories, snapshot, restore and offsite |
| `internal/packmerge` | Joining resource packs |
| `internal/mojang` | Asking Mojang's sites again on a new connection |
| `internal/release` | Looking for newer releases |
| `images/workspace` | The workspace image |
| `web` | The React web UI |
| `deploy` | CRD, Helm chart and `install.yaml` |
