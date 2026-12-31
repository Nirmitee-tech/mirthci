# Changelog

All notable changes to MirthCI are listed here. Versions follow [Semantic Versioning](https://semver.org). Before 1.0, a minor version can change the file layout or the plan format, and this file will say so.

## 0.1.0 (2026-12-31)

The first release. It covers the core loop on one engine per environment.

### Commands

- `init` writes the starting files for an environment.
- `import` writes the engine configuration as files.
- `validate` tests the files without an engine.
- `plan` lists each change and writes a plan file with the full content.
- `apply` carries out a plan file, with `--allow-delete` and `--deploy`.
- `verify` compares the engine with the files. Exit code 2 means a difference.
- `drift` finds changes made on the engine after the last apply. Exit code 2 means drift.
- `rollback` restores the snapshot taken before the last apply.

### What it manages

- Channels, with their enabled flag, tags and dependencies.
- Channel groups, code templates and code template libraries.
- Alerts, global scripts and the configuration map.

### Safeguards

- A plan is refused after a change to one of its objects on the engine.
- A plan that deletes is refused without `--allow-delete`.
- A plan made for one server is refused on a different server.
- Each apply takes a snapshot first.

### Tested with

- Open Integration Engine 4.5.2 and Mirth Connect 4.5.2, in Docker.
- Unit tests on Linux, macOS and Windows.

### Known limits

- Other engine versions are not tested.
- Users, the server configuration, keystores, the data pruner, resources and plugin properties are not managed.
- See the Limits section of the README for the full list.
