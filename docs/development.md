# Development

Building avSYS, running it locally, testing it, and how changes get in.
[Architecture](architecture.md) explains how the parts fit.

## What you need

Go, [Bun](https://bun.sh), Docker, [restic](https://restic.net) and a
cluster in your kubectl context (OrbStack's works well). Without restic the
panel runs, with snapshots switched off.

## Running it

```sh
make dev        # builds everything and runs the panel on http://localhost:8080
```

`make dev` runs the panel on your machine against the current kubectl
context, reaching pods through the API server, and keeps its database in
`.dev/`. For UI work, also run `bun run dev` in `web/` and open the address
Vite prints; it proxies API calls to the panel.

## Tests

```sh
make test            # unit tests, static checks, type checks and lint
make test-snapshots  # the snapshot engine against a real workspace container
make test-browser    # the web UI in Chromium and WebKit, against a panel with nothing behind it
make e2e             # creates a real server through a running panel and checks it end to end
make e2e-cluster     # the same from nothing: an empty k3s in Docker, installed with the chart
make chart           # after changing deploy/chart: deploy/install.yaml and the chart's test renders
make generate        # after changing api/
```

- **API tests** in `internal/api` run the panel in-process and check every
  route against every role. A new route under an organization has to be
  added to that table (`TestOrganizationRoutes`), or the tests fail. A new
  route of any kind also needs a heading in [docs/api.md](api.md)
  (`TestEveryRouteIsDocumented`).
- **Against a real game.** Tests tagged `realgame` talk to a game's RCON
  at `AVSYS_TEST_RCON` (host:port), password `AVSYS_TEST_RCON_PASSWORD`. A
  vanilla game in plain Docker will do:
  `docker run -d -e EULA=TRUE -e VERSION=1.21.1 -e RCON_PASSWORD=secret itzg/minecraft-server`,
  then `go test -tags realgame -run RealGame ./internal/api/`.
- **Web unit tests** in `web/unit` check the web UI's own logic, such as
  completing console commands, without a browser: `bun run test:unit` in
  `web/`, and part of `make test`.
- **`make test-browser`** needs neither a cluster nor the internet. It
  starts `cmd/avsys-uitest`, which is the real API and web UI with
  stand-ins for everything they reach out to: servers are remembered but
  never run, and what the panel looks up at Modrinth, CurseForge, Mojang
  and the build sites is answered from `web/tests/upstream`. The tests in
  `web/tests` open every page, use the dialogs and forms, and check what
  each role is shown, in both engines, and fail on any error thrown in the
  page. Fetch the browsers once with `cd web && bunx playwright install`.
  A change to the web UI should come with a test here.
- **`make e2e`** needs `AVSYS_URL` and `AVSYS_TOKEN` (an instance
  administrator's API token, made once two-factor is set up where the
  panel asks for it). It makes a throwaway organization and a Paper
  server with plugins, checks the console, files, snapshots and restore,
  SSH and the router against it, and deletes both.
- **`make e2e-cluster`** needs only Docker. It starts an empty single-node
  k3s in a container, builds both images, installs the chart (with
  `signIn.twoFactor=nobody`, so that the first account makes its token at
  once), creates the first account and then runs the same check.

## Documentation

The guides are the Markdown files in `docs/`, and the site at
[gt-drehmal.github.io/avSYS](https://gt-drehmal.github.io/avSYS/) is built
from them with [VitePress](https://vitepress.dev) (its settings and theme
are in `docs/.vitepress`). Links between guides are to the `.md` files, so
they work on GitHub as well.

```sh
cd docs && bun install && bun run dev   # the site on http://localhost:5173/avSYS/, reloading as you edit
make docs                               # builds it, failing on a link to a page that is not there
make docs-screenshots                   # takes the pictures in docs/images again
```

The pictures are of the test panel (`cmd/avsys-uitest`), taken by
`web/screenshots/docs.spec.ts`. After a change to a page they show, run
`make docs-screenshots` and commit the pictures that changed. Keep them
PNG: the build reads each one's size and writes it on the page, so a jump to
a section lands on it before the pictures above it load. Search lists the
user guide first and the API reference and architecture last. CI builds
the site on every pull request and publishes it from `main`.

## How changes get in

`main` is protected. Every change is a pull request, and CI must pass on
it: `test` (Go tests, static checks, known vulnerabilities, generated code,
the chart, the web UI's checks and image scans), `e2e` (the end-to-end
check on a fresh k3s) and the browser tests. CI also runs every night on
`main`, so that a change outside the repository (a new Paper build, a new
game image, a change at Modrinth) shows up there and not on the next pull
request. Images are published only from a run that passed.

## Releases

Push a version tag on main: `git tag v0.1.0 origin/main && git push origin v0.1.0`.
CI tests it, publishes both images under that tag and the chart as version
`0.1.0`, and makes a GitHub release with notes from the pull requests
merged since the last one, the install and upgrade commands, and that
version's `install.yaml`. A tag such as `v0.2.0-rc.1` makes a prerelease.
The chart part is `hack/release-chart.sh`, which CI also runs on every
change with a made-up version, so a release is not the first to try it.
