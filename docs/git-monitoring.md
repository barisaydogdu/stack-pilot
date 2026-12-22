# Git monitoring

StackPilot shows the state of repositories that contain the working directory of a Local or External service. It uses the installed Git and only reads. Without Git, the pages say so and everything else keeps working.

## Discovery

Git itself finds the repository, so nested directories, linked worktrees and submodules work. Services in one working tree share one entry. A linked worktree is a separate entry, because its files and branch are independent. Nothing outside the directories of your services is searched. The working tree and the Git directory must both be inside the permitted project roots.

## Read-only guarantees

- Fixed commands only: `rev-parse`, `config --get-regexp`, `status`, `log`, `diff`, `diff-tree` and `stash list`. There is no shell.
- `GIT_OPTIONAL_LOCKS=0` prevents the index refresh of `git status`. A test compares all files in `.git` before and after an inspection.
- No fetch, pull, push, checkout, commit, stash or merge exists. Transport protocols are disabled for every call.
- Hooks, file system monitors, pagers, external diff programs, text converters and credential helpers are disabled.
- Content filters that a repository defines itself are not run. Filters from your own Git configuration, such as Git LFS, still work. The interface tells you when filters were skipped, because files can then appear as modified.
- Git's ownership check stays active. StackPilot does not add `safe.directory` entries.

At most three commands run at a time, each for at most 10 seconds with bounded output.

## Status

Ahead and behind compare with the upstream reference that is already on this computer. They can be outdated until you fetch yourself. The time of the last fetch is shown when Git recorded it.

| Display | Meaning |
| --- | --- |
| ↑3 ↓2 | Three local commits and two known upstream commits are not shared |
| No Upstream | The branch follows nothing |
| Upstream Unavailable | The configured upstream reference does not exist locally |
| Detached HEAD | No branch is checked out |

**Changed** counts unique files. A file with staged and unstaged changes appears in both groups. Merge, rebase, cherry-pick, revert and bisect in progress are shown.

A failed inspection keeps the last result, marks it as outdated and shows its time. Repositories are read every 10 seconds while a page of the workspace is open, otherwise about once a minute. A slow repository is read less often, so inspection uses at most a tenth of the time.

## Diffs

Diffs are requested for one file and are not cached, logged, stored or sent as events. Clients send file identities and object names that StackPilot listed before, never paths, revisions or options.

- Limits are 512 KiB, 4,000 lines and 2,000 characters per line. A cut is reported.
- Binary files show no content.
- Files that commonly hold secrets, such as `.env`, private keys and credential files, never show content.
- In other files, likely credentials are replaced by `[redacted]`. This detection is best effort. Do not rely on it to find secrets.
- Links are not followed.

Remote addresses lose user names, passwords, query strings and fragments. An address that cannot be parsed safely is hidden.

## API

| Method and path under `/api/v1` | Purpose |
| --- | --- |
| GET `/git/repositories`, `/workspaces/{id}/git`, `/services/{id}/git` | Repositories and summary |
| POST `/git/refresh`, `/git/repositories/{id}/refresh` | Read again |
| GET `/git/repositories/{id}/status`, `/changes`, `/conflicts`, `/stashes` | Details |
| GET `/git/repositories/{id}/commits?skip=&limit=` | Up to 100 commits per request |
| GET `/git/repositories/{id}/diff?file=&staged=` | One working tree change |
| GET `/git/repositories/{id}/objects/{hash}/files`, `/diff?file=` | A listed commit or stash |

## Limitations

- Git 2.31 or later is required for the isolated configuration.
- Changes inside submodules are not inspected. A changed submodule commit is shown.
- A merge commit is compared with its first parent.
- Untracked files inside a stash are not listed.
- Bare repositories are not shown.
