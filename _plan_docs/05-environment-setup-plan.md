# Environment setup plan

State checked on 2026-12-02 (macOS, Apple silicon assumed from the paths, 141 GB free):

| Tool | State |
|---|---|
| Docker | installed and running (27.5.1) |
| Node | installed (v26) |
| Homebrew, git | installed |
| Go | **missing** (Homebrew offers 1.27.x) |
| Wails CLI | **missing** |
| pnpm | **missing** |
| golangci-lint | **missing** |
| Java (JDK 17+) | OpenJDK 25.0.5.1 (latest LTS) installed 2026-12-02 with `brew install openjdk@25`; keg-only, so use `/opt/homebrew/opt/openjdk@25` (`JAVA_HOME`); the `java` on PATH is still only a stub |
| Rust | not needed |

Nothing below has been run yet. It changes the machine, so it waits for your go-ahead at the start of Phase 0.

## Steps

1. Install tools (Homebrew): `go`, `golangci-lint`, `pnpm`, a JDK 17 or newer (Temurin), `govulncheck` through `go install`.
2. Install the Wails v3 CLI with `go install` following the current Wails documentation (verify the exact module path and command on the day).
3. `wails3 doctor` must report no errors.
4. Create the repository folder structure from the HLD in `brain-storm/dbview/`, run `git init`, add `.gitignore` (build outputs, `node_modules`, local data, `the local reference folder (not published)/`), and make the first commit of the docs.
5. Create `frontend/` with Vite, React, TypeScript, Tailwind, shadcn/ui, and the `tsconfig` and lint settings (oxlint) in `05-frontend-lld.md`.
6. Add `Makefile` (or `task` file) targets: `setup`, `dev`, `test`, `lint`, `typecheck`, `build`, `bench`, `compose-up FAMILY=postgres`.
7. Add `testdata/compose/*.yml` for the Tier A databases and a seed loader.
8. Add CI scripts (local first; a hosted workflow later if the repo goes public): vet, lint, `go test -race`, `govulncheck`, `pnpm typecheck`, `pnpm lint`, `pnpm test`, `pnpm build`, bundle size check.
9. Pin versions in `go.mod`, `pnpm-lock.yaml` and a `docs/tool-versions` note.
10. Verify the Docker images for Tier A databases run on Apple silicon; move any that do not to Tier B.

## Repository hygiene

- Public from the first push means: no secrets, no private notes, no reference material. `the local reference folder (not published)/` (the two cloned reference repos and the parity evidence) sits in the project folder but is git-ignored, so nothing in it can be pushed.
- Licence file and README credit line before the first push (A28, A29).
- Commit messages describe why. One logical change per commit.
- Branches: `main` plus short feature branches; nothing merges with a red check.

## Machine safety

- Test databases bind to `127.0.0.1` only.
- Compose files use throwaway passwords that exist only in the compose files and are never used elsewhere.
- Tests never read your real keychain: they use a fake secret store.
