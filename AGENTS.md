# Guide for coding agents

Development rules live in [`CONTRIBUTING.md`](CONTRIBUTING.md): the checks CI runs, the API contract rules, the design rules and the gotchas. Read it before changing code. The README's [Testing](README.md#testing) section shows how to run the tests.

- Requirements live in GitHub issues and in `api/openapi.yaml`; design rules live in `CONTRIBUTING.md`. There is no separate specification: the old `spec.md` is retired, and comments must not refer to it.
- Local files that are not tracked (such as notes or a `HANDOFF.md` in your checkout) are not part of the repository: never commit them and do not copy their content into tracked files. Put lasting rules in `CONTRIBUTING.md`. Hide personal or temporary files with `.git/info/exclude`, not with `.gitignore`, which lists only what the project itself generates.
- This repository is only the backend. The web frontend is a separate project; do not add frontend code here.
- Nothing organization-specific goes into the repository (see "Repository rules" in `CONTRIBUTING.md`).
- Change `api/openapi.yaml` first, then the handlers and the HTTP tests, all in the same change.
