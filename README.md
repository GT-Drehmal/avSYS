<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
    <img src="docs/logo-light.svg" alt="avSYS" width="221" height="64">
  </picture>
</h1>

**A Kubernetes-native Minecraft panel for communities running many servers.**

avSYS is a web panel for clubs, friend groups and communities that run lots
of Minecraft servers on their own machines: a survival world, a creative
world, last season's event, a modpack someone wanted to try. It runs on k3s
or any Kubernetes, so it fits a homelab. Members sign in with the role you
give them, and every world is saved.

The name comes from [**Drehmal: APOTHEΩSIS**](https://www.drehmal.net/), an
open-world adventure map for Minecraft that is well worth playing. avSYS is
a fan project: it is not affiliated with or endorsed by Primordial Team, who
make the map.

**[Documentation](https://gt-drehmal.github.io/avSYS/)** · [Install](https://gt-drehmal.github.io/avSYS/install) · [User guide](https://gt-drehmal.github.io/avSYS/user-guide)

![The server list: one online, one asleep, one stopped](docs/images/servers.png)

<table>
  <tr>
    <td width="33%"><img src="docs/images/server.png" alt="A server's page, with its live console"></td>
    <td width="33%"><img src="docs/images/backups.png" alt="The Backups page: the daily schedule and each server's snapshots"></td>
    <td width="33%"><img src="docs/images/terminal-console.png" alt="mc console in the browser terminal, completing a command"></td>
  </tr>
  <tr>
    <td align="center">A server and its console</td>
    <td align="center">Snapshots</td>
    <td align="center"><code>mc console</code></td>
  </tr>
</table>

## Why avSYS

- **Servers sleep when empty** and wake when someone joins. A sleeping
  server holds no memory, so many fit on one machine, all on one address.
- **Snapshots** of every server, daily and with one click, while it runs.
  Put one back, make a new server from it (even of a deleted server), or
  save it as a template.
- **Organizations**, each with its own members, servers and backups. Roles
  from viewer to owner. Sign in with Discord, GitHub, Google, a password or
  your own OpenID Connect; join by invite link.
- **A terminal and file editor in the browser**, and SSH and SFTP with your
  own keys: `ssh`, `scp`, `rsync` and VS Code Remote work.
- **`mc console`**: the live log, who is on, and commands completed as you
  type, in the browser or over SSH.
- **Mods and plugins** from Modrinth and CurseForge, with what they need.
  Files you put there yourself, over SFTP or in an import, are recognised
  and listed too.
- **Every world on a server**, Multiverse maps included. Change the main
  one, or keep worlds in a library.
- **Archive** a server you are done with, without deleting it.
- **One form** for every way of making a server: new, a template, a copy, a
  snapshot, or a server you ran somewhere else.
- **Runs on k3s or any Kubernetes.** Each server is a `MinecraftServer`
  resource running [itzg/minecraft-server](https://github.com/itzg/docker-minecraft-server).

## How it compares

|  | avSYS | [Pterodactyl](https://pterodactyl.io) / [Pelican](https://pelican.dev) | [Crafty Controller](https://craftycontrol.com) | [AMP](https://cubecoders.com/AMP) |
| --- | --- | --- | --- | --- |
| Games | Minecraft Java (Bedrock players through Geyser) | Hundreds | Minecraft Java and Bedrock | Hundreds |
| Runs on | Kubernetes (k3s is enough) | Docker on Linux | Docker, Linux, Windows, macOS | Windows, Linux |
| License | Apache-2.0 | MIT / AGPL-3.0 | GPL-3.0 | Paid, from $10 |

Choose one of the others for other games, for no Kubernetes, for Windows,
or for a large community with years of guides and plugins: they are older
and far more widely used. AMP can also put Minecraft servers to sleep.

avSYS fits when one group runs many Minecraft servers and wants them to
sleep when nobody plays, to be snapshotted and copied freely, and to live
in Kubernetes with the rest of the homelab.

## Quick start

On a Linux machine with no cluster yet, install [k3s](https://k3s.io) and
[Helm](https://helm.sh/docs/intro/install/), then avSYS:

```sh
curl -sfL https://get.k3s.io | sh -s - --disable traefik
mkdir -p ~/.kube && sudo cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
sudo chown "$(id -u):$(id -g)" ~/.kube/config && export KUBECONFIG=~/.kube/config
helm install avsys oci://ghcr.io/gt-drehmal/charts/avsys -n avsys --create-namespace \
  --set publicURL=http://my-server
```

Open `http://my-server` and create the first account: it becomes the
administrator. Players join on port 25565; SSH is on 2222.

With a cluster already, run only `helm install`, or apply the
[release's](https://github.com/GT-Drehmal/avSYS/releases) `install.yaml`
after setting `AVSYS_PUBLIC_URL` in it. HTTPS, ports, sign-in providers,
CurseForge, offsite backups and the rest are in
[Install and operate](https://gt-drehmal.github.io/avSYS/install).

## Documentation

Read it at **[gt-drehmal.github.io/avSYS](https://gt-drehmal.github.io/avSYS/)**, or here in [`docs/`](docs/):

| | |
| --- | --- |
| [User guide](docs/user-guide.md) | Signing in, organizations and roles, making servers, content, players, the console and files, SSH, backups, templates and worlds |
| [Install and operate](docs/install.md) | k3s, Helm and `install.yaml`, every setting, sign-in providers, CurseForge, offsite backups, addresses and DNS, updating, troubleshooting |
| [Architecture](docs/architecture.md) | The parts, what a server is made of, its life, sleeping and waking, content, snapshots, security |
| [API reference](docs/api.md) | Every route, who may call it, and what it takes and gives |
| [Development](docs/development.md) | Building, running locally, tests, releases |
| [Long actions](docs/long-actions.md) | How the panel shows work that takes a while |

## Status

v0.1.0, the first release, and early: expect rough edges.
[Issues](https://github.com/GT-Drehmal/avSYS/issues) are welcome.

## Contributing

Bug reports and pull requests are welcome. [Development](docs/development.md)
covers building, running it locally and the tests.

## License

Apache-2.0. See [LICENSE](LICENSE). The software logos in
[web/src/assets/software](web/src/assets/software) are their projects' own,
under their own terms; its README says which.

Not affiliated with Mojang, Microsoft or Primordial Team.
