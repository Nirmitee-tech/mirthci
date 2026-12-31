![MirthCI: CI/CD for Mirth Connect and Open Integration Engine](docs/images/mirthci-overview.png)

# MirthCI: CI/CD and Git version control for Mirth Connect and Open Integration Engine

[![ci](https://github.com/Nirmitee-tech/mirthci/actions/workflows/ci.yml/badge.svg)](https://github.com/Nirmitee-tech/mirthci/actions/workflows/ci.yml) [![release](https://img.shields.io/github/v/release/Nirmitee-tech/mirthci)](https://github.com/Nirmitee-tech/mirthci/releases/latest) [![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

MirthCI is an open source CLI for **Mirth Connect CI/CD**, **Git version control** and automated **channel deployment**. It works the same way with **Open Integration Engine (OIE)**. It puts the engine configuration under source control: channels, code templates, alerts, global scripts and the configuration map. It turns a merge into a safe, repeatable release.

Git holds what the engine must look like. MirthCI shows every change before it happens and applies only that change. It compares the managed configuration on the engine with Git, finds changes made outside a release, and can undo the last release.

It is one binary with no runtime to install. It uses the engine's own REST API, so nothing is installed on the engine. It runs the same way on a laptop and in GitHub Actions, GitLab CI, Jenkins or Azure DevOps.

```text
files in Git  ->  validate  ->  plan  ->  apply  ->  verify
                                  |          |
                           a file you     a snapshot,
                           can review     so rollback works
```

Built and maintained by [Nirmitee](https://nirmitee.io/?utm_source=github&utm_medium=readme&utm_campaign=mirthci), a healthcare interoperability engineering company. License: Apache 2.0.

## Contents

- [Why Mirth Connect needs Git source control](#why-mirth-connect-needs-git-source-control)
- [What you can do with it](#what-you-can-do-with-it)
- [Install](#install)
- [Quick start: put a Mirth Connect server in Git](#quick-start-put-a-mirth-connect-server-in-git)
- [How it works](#how-it-works)
- [Command reference](#command-reference)
- [File layout reference](#file-layout-reference)
- [Environment file reference](#environment-file-reference)
- [Mirth Connect deployment automation workflows](#mirth-connect-deployment-automation-workflows)
- [Mirth Connect CI/CD pipeline examples](#mirth-connect-cicd-pipeline-examples)
- [Security](#security)
- [Compatibility](#compatibility)
- [Limits](#limits)
- [Questions people ask](#questions-people-ask)
- [Troubleshooting](#troubleshooting)
- [Roadmap](#roadmap)
- [Build and test](#build-and-test)
- [Mirth Connect guides and services from Nirmitee](#mirth-connect-guides-and-services-from-nirmitee)
- [License](#license)

## Why Mirth Connect needs Git source control

An interface engine carries admissions, orders and results between clinical systems. Its channels are code, but they live in the engine's database and people edit them in the Administrator on a live server. That makes four everyday questions hard to answer:

1. **What will this release change?** A channel export is one large XML file with the JavaScript escaped inside it. A reviewer cannot read it.
2. **Is production what we approved?** Someone can change a filter on the server at 2 a.m. and nobody sees it.
3. **Can two people release in the same week?** The second import can overwrite the first without a warning.
4. **How do we go back?** The usual answer is "re-import the last export". That works only for a team that kept the export.

MirthCI answers each one with a command:

| Question | Answer |
|---|---|
| What will this release change? | `mirthci plan` lists every object that it will create, update or delete. It writes the full content to a plan file. |
| Is production what we approved? | `mirthci verify` compares the managed configuration on the engine with Git. `mirthci drift` finds changes made on the engine since the last release. |
| Can two people release safely? | If an affected object changed on the engine after the plan was made, `mirthci apply` refuses the plan. |
| How do we go back? | Every apply takes a snapshot first. `mirthci rollback` restores it, including objects the release deleted. |

## What you can do with it

| You want to | Command |
|---|---|
| Put an existing Mirth Connect or OIE server under Git | `mirthci import` |
| Test the files in a pull request, with no engine | `mirthci validate` |
| See what a deployment will change | `mirthci plan` |
| Deploy exactly what was reviewed | `mirthci apply plan.json --deploy` |
| Compare the engine with Git, object by object | `mirthci verify` |
| Find changes someone made by hand on the engine | `mirthci drift` |
| Undo the last release | `mirthci rollback` |
| Promote the same channels from dev to test to production | `mirthci plan --env test`, then `--env prod` |
| Move channels from Mirth Connect to Open Integration Engine | `import` from one, `apply` to the other |

What MirthCI manages today: channels (with their enabled flag, tags and dependencies), channel groups, code templates, code template libraries, alerts, global scripts and the configuration map.

## Install

MirthCI is one file. There are three ways to get it.

**1. Download a release.** The [releases page](https://github.com/Nirmitee-tech/mirthci/releases/latest) has archives for Linux, macOS and Windows, for Intel (`amd64`) and ARM (`arm64`) processors. Each release has a `checksums.txt` file, a signature and a build attestation.

```sh
# Linux on Intel. Change the file name for your system.
curl -sSLO https://github.com/Nirmitee-tech/mirthci/releases/download/v0.1.0/mirthci_0.1.0_linux_amd64.tar.gz
curl -sSLO https://github.com/Nirmitee-tech/mirthci/releases/download/v0.1.0/checksums.txt
sha256sum --check --ignore-missing checksums.txt
tar -xzf mirthci_0.1.0_linux_amd64.tar.gz mirthci
sudo mv mirthci /usr/local/bin/
mirthci version
```

**2. Install with Go** (1.26 or later):

```sh
go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest
```

**3. Build from a clone:**

```sh
git clone https://github.com/Nirmitee-tech/mirthci.git
cd mirthci
make build          # writes bin/mirthci
```

The engine needs no plugin and no change. MirthCI needs two things: the URL of the engine's API, and a user that can read and save channels. The URL ends with `/api`, for example `https://mirth.example.org:8443/api`.

## Quick start: put a Mirth Connect server in Git

```sh
mkdir my-interfaces && cd my-interfaces && git init

mirthci init --server https://mirth-dev.example.org:8443/api --username admin
export MIRTHCI_PASSWORD='...'      # never stored in a file

mirthci import
```

Before the first commit, read `environments/dev/config-map.xml` and the connector properties in each `channel.xml`. They can hold passwords for other systems. For a configuration map with secrets, set `config_map: false` in `env.yaml` and delete the file. Then commit:

```sh
git add -A && git commit -m "Import the dev server"
```

Now change something. For example, edit `channels/Admissions/ADT-Inbound/scripts/preprocessor.js`, then:

```console
$ mirthci plan
  update   channel                ADT Inbound  (11111111-1111-4111-8111-111111111111)
Plan: 1 change(s), of which 0 delete. Written to plan.json.

$ mirthci apply plan.json --deploy
  updated  channel                ADT Inbound  (11111111-1111-4111-8111-111111111111)
  deployed 11111111-1111-4111-8111-111111111111
Applied 1 change(s), deployed 1 channel(s).

$ mirthci verify
The engine equals the files.
```

If the release was a mistake:

```console
$ mirthci rollback --deploy
  updated  channel                ADT Inbound  (11111111-1111-4111-8111-111111111111)
  deployed 11111111-1111-4111-8111-111111111111
Rolled back 1 change(s) to the snapshot 20261231T030121.475683000Z.
```

## How it works

![MirthCI architecture diagram for Mirth Connect CI/CD: files in Git, a plan, an approved apply through the REST API, and a comparison with Git](docs/images/mirthci-architecture.png)

The diagram is editable: open [mirthci-architecture.drawio](docs/images/mirthci-architecture.drawio) in draw.io. A [version for a phone screen](docs/images/mirthci-architecture-phone.png) is in the same folder.

MirthCI is built on four ideas.

**1. Desired state.** The files in Git describe what the engine must hold. MirthCI compares that with what the engine holds now and works out the difference. You do not tell it which channels to push.

**2. The plan is the release.** `plan` writes a file with each step and the full content it will write. A person or a pipeline approves that file. `apply` writes that content and nothing else. If the files change after the plan was made, the plan still holds what was approved.

**3. Checks before any write.** `apply` reads the engine again and stops, before it writes anything, when:

- an object in the plan changed on the engine after the plan was made (a stale plan).
- the plan deletes something and you did not pass `--allow-delete`.
- the plan was made for a different server.

**4. A snapshot before every apply.** The snapshot holds the engine's managed configuration. `rollback` computes the steps from the engine's current state back to the snapshot and applies them.

How MirthCI compares two copies of an object:

1. It reads both as XML.
2. It sets aside the fields the engine changes on every save: the revision number, the last modified time and the last editor.
3. It sorts the collections the engine keeps in no fixed order.
4. It compares what is left byte for byte.

An unchanged engine therefore gives an unchanged import, and a pull request shows only real changes.

Fields MirthCI does not know, such as the properties of a connector plugin, pass through unchanged. MirthCI never rebuilds a channel from a fixed model.

## Command reference

Every command accepts these flags:

| Flag | Default | Meaning |
|---|---|---|
| `--dir DIR` | `.` | The folder that holds the files. |
| `--env NAME` | `dev` | The environment to work on. |
| `--json` | off | Print the result as JSON, for a pipeline. |

Flags can come before or after a file argument. The password comes from an environment variable, by default `MIRTHCI_PASSWORD`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. For `verify` and `drift`: no difference. |
| 1 | Failure. One line on standard error says what failed. |
| 2 | `verify` or `drift` found a difference. |

When `plan` finds changes, it still exits 0. If a pipeline needs the change count, read it from the `--json` report.

### `mirthci init`

Writes the starting files for one environment: `mirthci.yaml`, `environments/<env>/env.yaml`, `.gitignore` and `.gitattributes`. It keeps files that exist, and it refuses to replace an existing `env.yaml`.

| Flag | Default | Meaning |
|---|---|---|
| `--server URL` | `https://localhost:8443/api` | The engine's API URL. |
| `--username NAME` | `admin` | The engine user. |
| `--insecure-tls` | off | Accept a certificate that cannot be checked. For a test engine only. |

```sh
mirthci init --env prod --server https://mirth-prod.example.org:8443/api --username deploy
```

### `mirthci import`

Reads the engine and writes its configuration as files. It replaces the content of the folders `channels`, `templates`, `alerts` and `globals`, and the configuration map of the environment. Run it once to start, and again whenever you want to take changes that were made in the Administrator.

```console
$ mirthci import
Imported 2 channel(s), 1 code template(s) and 1 alert(s) into ..
```

### `mirthci validate`

Checks the files without an engine. Use it in every pull request. It reports:

- XML that cannot be read, with the line number.
- an object without an id.
- two folders that hold the same id.
- a script file that `channel.xml` refers to and that is missing.
- a script file that nothing refers to.
- a channel folder without `channel.xml`, or a group folder without `group.xml`.

### `mirthci plan`

Compares the files with the engine and writes the plan.

| Flag | Default | Meaning |
|---|---|---|
| `--out FILE` | `plan.json` | Where to write the plan. |

```console
$ mirthci plan
  update   channel                ADT Inbound  (11111111-1111-4111-8111-111111111111)
  delete   alert                  Any error  (66666666-6666-4666-8666-666666666666)
Plan: 2 change(s), of which 1 delete. Written to plan.json.
```

### `mirthci apply`

Carries out a plan file. It takes the environment from the plan.

| Flag | Default | Meaning |
|---|---|---|
| `--allow-delete` | off | Let the plan delete from the engine. |
| `--deploy` | off | Deploy the changed channels after saving. |

```console
$ mirthci apply plan.json
mirthci apply: this plan deletes from the engine: alert "Any error". Run apply with --allow-delete if that is intended

$ mirthci apply plan.json --allow-delete --deploy
  updated  channel                ADT Inbound  (11111111-1111-4111-8111-111111111111)
  deleted  alert                  Any error  (66666666-6666-4666-8666-666666666666)
  deployed 11111111-1111-4111-8111-111111111111
Applied 2 change(s), deployed 1 channel(s).
```

Order of work: code templates, code template libraries, channels, channel groups, alerts, global scripts, configuration map, then deletes, then deployment. If a step fails, `apply` stops, reports how many steps finished, and tells you to run `rollback`.

What `--deploy` deploys: every enabled channel the plan saved. Shared code is a code template, a library or a global script. When shared code changed, `--deploy` also deploys every channel that is deployed now. The reason is that a deployed channel keeps its old copy of shared code until the next deployment.

### `mirthci verify`

Compares the engine with the files. Exit code 0 means equal. Exit code 2 means different, with a list:

- `missing`: in the files, not on the engine.
- `differs`: on both, with different content.
- `extra`: on the engine, not in the files.

### `mirthci drift`

Compares the engine with the state MirthCI recorded at the end of the last apply. It answers "did anyone change this server by hand since our last release?". The answer does not depend on newer commits in Git. Exit code 2 means drift, with a list: `changed`, `removed` or `added` on the engine.

### `mirthci rollback`

Puts the engine back to the snapshot taken before the last apply. It restores changed objects, recreates deleted ones and removes created ones.

| Flag | Default | Meaning |
|---|---|---|
| `--deploy` | off | Deploy the restored channels. |

A rollback is itself an apply, so it also takes a snapshot first. Running `rollback` a second time therefore undoes the rollback.

### `mirthci version`

Prints the version.

### The JSON report

With `--json`, every command prints one object on standard output:

```json
{
  "command": "plan",
  "ok": true,
  "exit_code": 0,
  "env": "dev",
  "message": "Plan: 2 change(s), of which 1 delete. Written to plan.json.",
  "changes": [
    { "action": "update", "kind": "channel", "id": "11111111-1111-4111-8111-111111111111", "name": "ADT Inbound" },
    { "action": "delete", "kind": "alert", "id": "66666666-6666-4666-8666-666666666666", "name": "Any error" }
  ],
  "plan_file": "plan.json"
}
```

Three more fields can appear: `problems` (from `validate`), `deployed` (channel ids), and `warnings`.

### The plan file

```json
{
  "format": 1,
  "env": "dev",
  "server_id": "280176af-126e-4b26-a393-488d78b69984",
  "engine_version": "4.5.2",
  "created": "2026-12-31T03:01:20Z",
  "steps": [
    {
      "action": "update",
      "kind": "channel",
      "id": "11111111-1111-4111-8111-111111111111",
      "name": "ADT Inbound",
      "was": "c74fb957ba4f38f6...",
      "xml": "<channel version=\"4.5.2\">..."
    }
  ]
}
```

`was` is the fingerprint that the object had on the engine at plan time. `apply` uses it to refuse a stale plan. `xml` is the full content that will be written.

## File layout reference

```text
mirthci.yaml                               project file
environments/dev/env.yaml                  server URL and user for this environment (no password)
environments/dev/config-map.xml            the configuration map of this server
channels/<group>/group.xml                 the group
channels/<group>/<channel>/channel.xml     the channel, with script text moved out
channels/<group>/<channel>/scripts/*.js    one file per script
channels/_ungrouped/<channel>/...          channels that are in no group
templates/<library>/library.xml            the code template library
templates/<library>/<template>/template.xml
templates/<library>/<template>/code.js     the code of the template
templates/_unassigned/<template>/...       code templates that are in no library
alerts/<alert>.xml
globals/deploy.js, undeploy.js, preprocessor.js, postprocessor.js
.mirthci/                                  snapshots and the last apply record (not for Git)
```

Rules that keep reviews readable:

- **Scripts are plain JavaScript files.** A pull request shows the code, with no XML escapes. `channel.xml` holds a reference such as `mirthci:file:scripts/preprocessor.js` where the script was.
- **Script file names say where the script runs**, for example `source-transformer-0-Set-patient-id.js`, `source-filter-0-Only-A01.js` or `dest-1-Log-it-connector.js`.
- **Folders decide membership.** To move a channel to another group, move its folder. To move a code template to another library, move its folder.
- **Folder names are labels for people.** The id inside each XML file identifies the object. A rename on the engine gives one renamed folder, never a duplicate. Names are cleaned so they are legal on Linux, macOS and Windows.
- **The configuration map sits with the environment**, because its values differ per server. Its keys are sorted.
- **MirthCI owns** `channels`, `templates`, `alerts` and `globals`. `import` replaces their content, so keep your own notes elsewhere.

## Environment file reference

`environments/<env>/env.yaml` holds one `key: value` per line. Lines that start with `#` are comments.

| Key | Default | Meaning |
|---|---|---|
| `server` | none, required | The engine's API URL, for example `https://mirth.example.org:8443/api`. |
| `username` | none, required | The engine user. |
| `password_env` | `MIRTHCI_PASSWORD` | Name of the environment variable that holds the password. Use a different name per environment in one pipeline, for example `MIRTH_PROD_PASSWORD`. |
| `insecure_tls` | `false` | `true` accepts a certificate that cannot be checked. Use it only for a test engine. |
| `config_map` | `true` | `false` leaves the configuration map of this server alone: it is not imported, planned or applied. |

`.gitattributes` from `init` contains `* -text`. Keep it. Scripts must reach the engine byte for byte, so Git must not change line ends.

## Mirth Connect deployment automation workflows

### One server, one team

Work in a branch, open a pull request, run `mirthci validate` and `mirthci plan` in the pull request, merge, then run `mirthci apply plan.json --deploy` and `mirthci verify`. This is the quick start with a review step added.

### Dev, test and production

Add one environment per server:

```sh
mirthci init --env test --server https://mirth-test.example.org:8443/api --username deploy
mirthci init --env prod --server https://mirth-prod.example.org:8443/api --username deploy
```

Channels, templates, alerts and global scripts are shared by all environments. The server address, the configuration map, the snapshots and the last apply record are kept per environment. To promote a change, apply the same commit to each environment in turn:

```sh
mirthci plan --env test --out test.json && mirthci apply test.json --deploy && mirthci verify --env test
mirthci plan --env prod --out prod.json   # review this, then:
mirthci apply prod.json --deploy && mirthci verify --env prod
```

Keep values that differ per server (hosts, ports, folders) in the configuration map and read them in channels with `$cfg('key')` or `${key}`. Then the channel files are the same everywhere and only `config-map.xml` differs.

### Approval before production

MirthCI does not have its own approval screen. Use the one your pipeline has: required reviewers on a GitHub environment, a manual job in GitLab CI, an input step in Jenkins, or an approval check in Azure DevOps. Upload the plan file from the plan job and apply that same file in the approved job. The plan holds the full content, and `apply` refuses it after a change on the engine. So what was approved is what is released.

### A nightly check for changes made by hand

Run `mirthci drift --env prod` on a schedule. Exit code 2 means production differs from the last release. The usual cause is a change made in the Administrator. Then either take the change into Git (`mirthci import`, review, commit) or remove it (`mirthci plan`, `mirthci apply`).

### An urgent fix made directly in the Administrator

Fix it on the engine, then run `mirthci import`, review the difference and commit. Git and the engine are equal again, and the next plan does not undo the fix.

### Moving from Mirth Connect to Open Integration Engine

Import from the old engine, point the environment at the new engine, then plan and apply:

```sh
mirthci import --env old
cp environments/old/config-map.xml environments/new/config-map.xml
mirthci plan --env new --out move.json
mirthci apply move.json --deploy
mirthci verify --env new
```

The integration suite does this between Mirth Connect 4.5.2 and Open Integration Engine 4.5.2. It then tests that a second import gives equal files. Other version pairs are not tested yet.

## Mirth Connect CI/CD pipeline examples

These examples show the shape of a pipeline. Adapt the names of the secrets and the environments. The GitHub Actions example is the layout this project uses for its own tests. None of the four has run against a production engine by us, so test it against a non-production engine first.

MirthCI keeps snapshots and the last apply record in `.mirthci/`. A pipeline starts with an empty folder each time. To make `drift` and `rollback` work across runs, store `.mirthci/` as a cache or an artifact.

### GitHub Actions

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

### GitLab CI

```yaml
image: golang:1.26
stages: [check, plan, apply]
before_script:
  - go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest
validate:
  stage: check
  script: mirthci validate
plan:
  stage: plan
  script: mirthci plan --env prod --out plan.json
  artifacts: { paths: [plan.json] }
apply:
  stage: apply
  when: manual                   # the approval step
  only: [main]
  script:
    - mirthci apply plan.json --deploy
    - mirthci verify --env prod
```

Set `MIRTHCI_PASSWORD` as a masked CI/CD variable.

### Jenkins

```groovy
pipeline {
  agent { docker { image 'golang:1.26' } }
  environment { MIRTHCI_PASSWORD = credentials('mirth-prod-password') }
  stages {
    stage('Install')  { steps { sh 'go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest' } }
    stage('Validate') { steps { sh 'mirthci validate' } }
    stage('Plan')     { steps { sh 'mirthci plan --env prod --out plan.json'; archiveArtifacts 'plan.json' } }
    stage('Approve')  { when { branch 'main' } steps { input 'Apply this plan to production?' } }
    stage('Apply')    { when { branch 'main' } steps { sh 'mirthci apply plan.json --deploy && mirthci verify --env prod' } }
  }
}
```

### Azure DevOps

```yaml
trigger: [main]
pool: { vmImage: ubuntu-latest }
steps:
  - task: GoTool@0
    inputs: { version: '1.26' }
  - script: go install github.com/Nirmitee-tech/mirthci/cmd/mirthci@latest
  - script: $(go env GOPATH)/bin/mirthci validate
  - script: $(go env GOPATH)/bin/mirthci plan --env prod --out plan.json
    env: { MIRTHCI_PASSWORD: $(MIRTH_PROD_PASSWORD) }
  - publish: plan.json
    artifact: plan
```

Apply the published plan from a deployment job that targets an environment with an approval check.

## Security

- **The password is never written to a file.** MirthCI reads it from an environment variable and sends it only to the engine's login call.
- **Plan files, snapshots and the configuration map can hold secrets.** A configuration map often holds passwords for downstream systems. Channel XML can hold connector passwords. `plan.json` and the files in `.mirthci/` contain that content. MirthCI writes those two readable by the owner only. The imported files, such as `config-map.xml`, are normal files meant for Git, so read them before you commit. Treat plan files and snapshots like the engine's own backup. Do not attach them to public build logs. Keep `.mirthci/` out of Git, which the `.gitignore` from `init` does.
- **Think before you commit a configuration map.** A map with secrets needs one of two things: `config_map: false` for that environment, or a private and restricted repository.
- **Use a dedicated engine user** for pipelines, with only the rights it needs, and a different password variable per environment.
- **Keep certificate checks on.** `insecure_tls: true` is for a local test engine.
- **MirthCI talks only to the engine you name.** It sends no usage data anywhere.

## Compatibility

| Engine | Version | Status |
|---|---|---|
| Open Integration Engine | 4.5.2 | Tested by the integration suite, in Docker |
| Mirth Connect | 4.5.2 | Tested by the integration suite, in Docker |
| Mirth Connect / NextGen Connect | 4.6 and later | Not tested |
| Mirth Connect | 3.x, 4.0 to 4.5.1 | Not tested |
| Other forks of Mirth Connect | any | Not tested |

What "tested" covers:

- every command, for every managed kind.
- a release from one engine product to the other, with equal files afterwards.
- channel names with `/`, `\`, `%`, a trailing dot, `CON`, Unicode, tabs and quotes.
- scripts with carriage returns, control characters, Unicode and trailing blank lines, byte for byte.
- refusal of a stale plan, and of deletes without the flag.
- one-line errors for a wrong password, a wrong URL and an engine that is down.

Not tested yet, so treat as unknown: clustered engines, servers with thousands of channels, and engines with commercial or custom plugins. The unit tests pass on Linux, macOS and Windows. The engine suite runs on Linux only. Fields MirthCI does not know pass through unchanged, and a unit test covers that. No test ran against an engine with such a plugin.

## Limits

- **Not managed yet:** users, the server configuration, TLS and keystores, the data pruner, resources (custom libraries) and plugin properties.
- **Scripts that stay inside `channel.xml`:** JavaScript in a database connector (`useScript`) and in the attachment handler.
- **Channel names:** the engine limits a channel name to 40 characters and refuses a second channel with the same name. MirthCI reports the engine's refusal and stops.
- **Channels written by hand:** the engine can add default fields to a channel it did not write itself. `apply` warns about that. Run `import` once to take the engine's form.
- **Tags:** a tag lists every channel that carries it, so tagging one channel shows as a change in the other channels with that tag.
- **Rollback restores configuration.** It cannot take back messages that were already sent to other systems.
- **Message history:** deleting a channel deletes its message history on the engine. That is why deletes need `--allow-delete`.

## Questions people ask

### Does Mirth Connect have built-in version control?

Channels are stored in the engine's database and edited in the Administrator. There is no Git history, no pull request and no review step in the engine itself. MirthCI adds source control from outside: `import` writes the engine's configuration as files, and Git does the rest.

### How do I put Mirth Connect channels in Git?

Run `mirthci init`, then `mirthci import`, then commit. Each channel becomes a folder with one `channel.xml` and one `.js` file per script. See the [quick start](#quick-start-put-a-mirth-connect-server-in-git).

### Is there a CI/CD tool for Mirth Connect?

MirthCI is one. It covers the delivery side: validation in a pull request, a reviewable plan, a guarded apply, deployment, proof that the engine equals Git, drift detection and rollback. Message-level tests (send a sample HL7 message, compare the output) are on the [roadmap](#roadmap).

### How do I deploy Mirth Connect channels with GitHub Actions?

Run `mirthci plan` in the pull request and `mirthci apply plan.json --deploy` after the merge. A complete workflow is in [Mirth Connect CI/CD pipeline examples](#mirth-connect-cicd-pipeline-examples).

### How do I automate Mirth Connect channel deployment?

Keep the channels in Git with `mirthci import`. In the pipeline, run `mirthci plan` to compute the change and `mirthci apply plan.json --deploy` to save and deploy it. `mirthci verify` then compares the result with Git. The same three commands promote the change to the next server with `--env`.

### What exactly does a rollback restore?

The managed configuration as it was just before the last apply: channels, channel groups, code templates, libraries, alerts, global scripts and the configuration map. It recreates objects the release deleted and removes objects the release created. It does not restore message history, users or the server configuration, and it cannot recall messages that were already sent.

### Does MirthCI work with Open Integration Engine (OIE)?

Yes. Open Integration Engine 4.5.2 is one of the two engines the integration suite runs against.

### Does it work with Mirth Connect 4.6 and later?

It is not tested there yet. Mirth Connect 4.6 and later are commercial releases, and the test suite uses the open 4.5.2 images. If you run it against a newer version, try it on a non-production engine first and tell us what you see.

### Can MirthCI move channels from Mirth Connect to Open Integration Engine?

Yes, between the tested versions. See [Moving from Mirth Connect to Open Integration Engine](#moving-from-mirth-connect-to-open-integration-engine). For a production migration, also plan the parts MirthCI does not manage yet: users, the server configuration, keystores and message history.

### Do I need to install a plugin on the engine?

No. MirthCI uses the REST API that the engine already has. It runs on a laptop or a CI runner that can reach the API port.

### Will it overwrite a change that someone made on the server?

Not silently. If the change was made after your plan, `apply` refuses the plan. If it was made before your plan, the plan lists that object as an update or a delete, so the reviewer sees it. `drift` reports such changes on its own.

### Does it handle HL7 v2, FHIR, DICOM or X12 channels differently?

No. MirthCI manages the engine's configuration and does not read messages. A channel is handled the same way whatever data type it carries.

### How is this different from exporting channels by hand?

An export is a copy. MirthCI is a process. It knows what the engine must hold, shows the difference, applies it with safeguards, and can compare the result with Git. Scripts are stored as plain files, so a review shows code.

### Where can I get help with Mirth Connect or OIE itself?

For questions about MirthCI, open an issue. For interface development, migration or support work, see the [Nirmitee services](#mirth-connect-guides-and-services-from-nirmitee) below.

## Troubleshooting

| Message | Cause and fix |
|---|---|
| `the password is not set: put it in the variable MIRTHCI_PASSWORD` | Export the variable, or set `password_env` in `env.yaml` to the name your pipeline uses. |
| `log in: the engine answered HTTP 401: Incorrect username or password.` | Check `username` in `env.yaml` and the password variable. |
| `the engine answered HTTP 404 ... check that the URL ends with /api` | `server` must be the API URL, for example `https://host:8443/api`. |
| `no answer from the engine: ... certificate ...` | The certificate cannot be checked. Install the engine's certificate authority on the machine, or for a test engine set `insecure_tls: true`. |
| `no answer from the engine: ... connection refused` | The engine is down, or a firewall blocks the API port. |
| `environment "x" is not set up` | Run `mirthci init --env x`. |
| `the files have N problem(s)` | Run `mirthci validate` and fix each listed file. |
| `the engine changed after this plan was made` | Someone changed an object in the plan. Run `mirthci plan` again and review the new plan. |
| `this plan deletes from the engine` | Check that the deletes are intended, then add `--allow-delete`. |
| `this plan was made for server A, and environment "x" now points at server B` | The plan belongs to another engine. Make a new plan for this one. |
| `stopped after N of M step(s)` | The engine refused a step. Fix the cause named in the message, or run `mirthci rollback` to undo the finished steps. |
| `no apply is recorded for environment "x"` | `drift` needs one apply first, or the `.mirthci/` folder from the last run. Use `verify` to compare with the files. |
| `the engine stored ... in a different form than the files` | The engine added default fields. Run `mirthci import` and commit the result. |
| `A channel with that name already exists` | Two channels have the same name. The engine allows one. |

## Roadmap

Planned, in this order. Nothing here is built yet.

1. **Values per environment and promotion:** one release file promoted from test to production. Values and secret references per environment. Secrets read from the pipeline or a vault.
2. **Tests:** send sample messages to a channel and compare the output, lint for scripts, a scan for secrets in files.
3. **Larger installations:** many servers in one run, an owner per folder, a lock against two releases at once, a signed audit record.
4. **More of the engine:** the server configuration, keystores, the data pruner, tags as their own files, resources and plugin properties.
5. **Packaging:** a container image and a ready GitHub Action. Release binaries exist from version 0.1.0.

Open an issue to tell us which one you need first.

## Build and test

```sh
make test               # unit tests against an in-memory fake engine, a few seconds
make cover              # unit tests with line coverage
make lint               # gofmt and go vet
make engines-up         # start Open Integration Engine 4.5.2 and Mirth Connect 4.5.2 in Docker
make test-integration   # the scenarios on the real engines; it resets them
make engines-down
```

The integration suite resets the engines it uses. Never point it at an engine whose content matters.

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) first. Release notes are in [CHANGELOG.md](CHANGELOG.md), and the way to report a security problem is in [SECURITY.md](SECURITY.md).

## Mirth Connect guides and services from Nirmitee

MirthCI is built by [Nirmitee](https://nirmitee.io/?utm_source=github&utm_medium=readme&utm_campaign=mirthci). Our team has built more than 350 interfaces on Mirth Connect.

Related tool:

- [MirthPulse](https://github.com/Nirmitee-tech/mirthpulse): a Prometheus exporter and Grafana dashboard for Mirth Connect and Open Integration Engine. Run `mirthpulse check` after a release to see whether the engine is healthy.

Guides:

- [Mirth Connect REST API deployment guide](https://nirmitee.io/blog/mirth-connect-rest-api-gotchas-channel-deployment-automation/?utm_source=github&utm_medium=readme&utm_campaign=mirthci): the API calls behind channel deployment automation, and where they surprise you.
- [Running Mirth Connect on AWS, Azure and Docker](https://nirmitee.io/blog/running-mirth-connect-cloud-aws-azure-docker-deployment/?utm_source=github&utm_medium=readme&utm_campaign=mirthci): how to host the engine that MirthCI deploys to.
- [Reliable Mirth Connect monitoring for production](https://nirmitee.io/blog/what-reliable-mirth-connect-monitoring-looks-like-in-production/?utm_source=github&utm_medium=readme&utm_campaign=mirthci): what to watch after a release.
- [Mirth Connect alternatives after the licensing change](https://nirmitee.io/blog/mirth-connect-alternatives-2026-after-licensing-change/?utm_source=github&utm_medium=readme&utm_campaign=mirthci): the options, including Open Integration Engine.

Services:

- [Mirth Connect integration services and support](https://nirmitee.io/healthcare-interoperability/mirth-connect-integration-services/?utm_source=github&utm_medium=readme&utm_campaign=mirthci): interface development, upgrades and production support.
- [Open Integration Engine migration and support](https://nirmitee.io/open-integration-engine-services/?utm_source=github&utm_medium=readme&utm_campaign=mirthci): moving from Mirth Connect to OIE.
- [Case study: 15 hospital systems on Mirth Connect, zero lost messages](https://nirmitee.io/case-study/mirth-connect-integration-engine-hospital-hl7-fhir/?utm_source=github&utm_medium=readme&utm_campaign=mirthci).

To talk to the team about a Mirth Connect or OIE project, [book a 30 minute call](https://cal.com/nirmitee.io/30min?utm_source=github&utm_medium=readme&utm_campaign=mirthci).

## License

Apache License 2.0. See [LICENSE](LICENSE).

MirthCI is an independent open source project by Nirmitee. It is not affiliated with, endorsed by or sponsored by NextGen Healthcare or the Open Integration Engine project. Mirth and NextGen are trademarks of their owners.
