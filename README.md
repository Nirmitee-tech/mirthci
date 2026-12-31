# MirthCI

MirthCI is a command line tool for continuous delivery of Mirth Connect and Open Integration Engine (OIE) servers. Git holds what the server must look like. MirthCI shows every change before it happens, applies only that change, proves the server equals Git, and can undo the last release.

It is one file with no runtime to install. It talks to the engine through the engine's own REST API, so nothing is installed on the server.

```text
files in Git  ->  validate  ->  plan  ->  apply  ->  verify
                                  |          |
                           a file you     a snapshot,
                           can review     so rollback works
```

## What you can do with it

| You want to | Command |
|---|---|
| Put an existing server under Git | `mirthci import` |
| Check the files in a pull request, with no server | `mirthci validate` |
| See what a release will change | `mirthci plan` |
| Release exactly what was reviewed | `mirthci apply plan.json` |
| Prove the server equals Git | `mirthci verify` |
| Find changes someone made by hand on the server | `mirthci drift` |
| Undo the last release | `mirthci rollback` |

## Start in five minutes

```sh
go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest

mkdir my-interfaces && cd my-interfaces && git init
mirthci init --server https://mirth-dev.example.org:8443/api --username admin
export MIRTHCI_PASSWORD='...'      # never stored in a file
mirthci import
git add -A && git commit -m "Import the dev server"
```

Now edit a script, for example `channels/Admissions/ADT-Inbound/scripts/preprocessor.js`, and release it:

```sh
mirthci plan --out plan.json       # lists one changed channel
mirthci apply plan.json --deploy   # saves it and deploys it
mirthci verify                     # exit 0: the server equals the files
```

If the release was a mistake:

```sh
mirthci rollback --deploy
```

## What the files look like

```text
mirthci.yaml
environments/dev/env.yaml            server URL and user for this environment (no password)
environments/dev/config-map.xml      the configuration map of this server
channels/<group>/group.xml
channels/<group>/<channel>/channel.xml
channels/<group>/<channel>/scripts/  one .js file per script
channels/_ungrouped/<channel>/...    channels that are in no group
templates/<library>/library.xml
templates/<library>/<template>/template.xml and code.js
alerts/<alert>.xml
globals/deploy.js, undeploy.js, preprocessor.js, postprocessor.js
```

- Scripts are plain JavaScript files, so a review shows the code and not escaped XML.
- Folders decide membership. To move a channel to another group, move its folder.
- Folder names are labels for people. The id inside each XML file identifies the object, so a rename never makes a duplicate.
- MirthCI owns the folders `channels`, `templates`, `alerts` and `globals`. `import` replaces their content.
- Fields the engine changes on every save (revision, last modified) are left out, so an unchanged server gives an unchanged import.

## How a release stays safe

- **The plan is the release.** `plan.json` holds the full content that will be written. `apply` writes that and nothing else.
- **A stale plan is refused.** If anyone changes an affected object on the server after the plan was made, `apply` stops before it writes anything and asks for a new plan.
- **Deletes need a flag.** A plan that deletes anything is refused unless you pass `--allow-delete`.
- **Every apply takes a snapshot first.** `rollback` puts the server back to that snapshot, including objects the release deleted.
- **A plan is bound to one server.** A plan made for one server is refused on another.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. For `verify` and `drift`: no difference. |
| 1 | Failure. One line on standard error says what failed. |
| 2 | `verify` or `drift` found a difference. |

Add `--json` to any command for a report a pipeline can read.

## In a pipeline

A GitHub Actions example. A pull request checks the files and shows the plan. A merge to `main` applies it. Put the `apply` job behind a protected environment to require an approval.

```yaml
name: interfaces
on:
  pull_request:
  push:
    branches: [main]
jobs:
  plan:
    runs-on: ubuntu-latest
    env:
      MIRTHCI_PASSWORD: ${{ secrets.MIRTH_TEST_PASSWORD }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: '1.26.x' }
      - run: go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest
      - run: mirthci validate
      - run: mirthci plan --env test --out plan.json
      - uses: actions/upload-artifact@v4
        with: { name: plan, path: plan.json }
  apply:
    if: github.ref == 'refs/heads/main'
    needs: plan
    runs-on: ubuntu-latest
    environment: test            # add required reviewers here for an approval step
    env:
      MIRTHCI_PASSWORD: ${{ secrets.MIRTH_TEST_PASSWORD }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: '1.26.x' }
      - run: go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest
      - uses: actions/download-artifact@v4
        with: { name: plan }
      - run: mirthci apply plan.json --deploy
      - run: mirthci verify --env test
```

A nightly job that runs `mirthci drift --env prod` tells you when someone changed production by hand.

## Environments

Each environment has its own folder under `environments/`, with its own server, its own configuration map and its own snapshots. Add one with `mirthci init --env prod --server ...`. Set `config_map: false` in `env.yaml` to leave that server's configuration map alone.

`.mirthci/` holds the snapshots and the record of the last apply for each environment. It is not for Git. In a pipeline, keep it as a cache or an artifact if you want `drift` and `rollback` to work across runs.

## What is tested, and what is not

Tested on every change, against real engines in Docker (Open Integration Engine 4.5.2 and Mirth Connect 4.5.2):

- import, plan, apply, verify, drift and rollback for channels, channel groups, code templates, code template libraries, alerts, global scripts and the configuration map;
- a release from one engine product to the other, with equal files afterwards;
- channel names with `/`, `\`, `%`, a trailing dot, `CON`, Unicode, tabs and quotes;
- scripts with carriage returns, control characters, Unicode and trailing blank lines, byte for byte.

Not tested yet, so treat as unknown:

- engine versions other than 4.5.2, including Mirth Connect 4.6 and later;
- clustered engines, and servers with thousands of channels;
- commercial or custom plugins. Fields MirthCI does not know are passed through unchanged, and a unit test checks that, but no test has run against an engine with such a plugin;
- Windows as the machine that runs MirthCI.

Not managed yet: users, server settings, TLS, the data pruner, resources and plugin settings. Scripts inside a database connector (`useScript`) and the attachment handler stay inside `channel.xml`.

Things to know:

- The engine limits a channel name to 40 characters and refuses a second channel with the same name. MirthCI reports the engine's refusal and stops.
- When shared code changes (a code template, a library or a global script), `--deploy` deploys every channel that is deployed now, because a deployed channel keeps its old copy of shared code.
- A channel written by hand may come back from the engine with default fields added. `apply` warns about that. Run `import` once to take the engine's form.
- A tag lists every channel that carries it, so tagging one channel shows as a change in the other channels with that tag.
- `rollback` restores configuration. It cannot take back messages that were already sent.

## Build and test

```sh
make test               # unit tests, a few seconds
make cover              # unit tests with coverage
make engines-up         # start the two test engines in Docker
make test-integration   # the scenarios on the real engines; resets them
make engines-down
```

## License

Apache License 2.0. See [LICENSE](LICENSE).

MirthCI is an independent project by Nirmitee. It is not affiliated with NextGen Healthcare or the Open Integration Engine project. Mirth is a trademark of its owner.
