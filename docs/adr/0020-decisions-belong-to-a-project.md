# ADR 20: Decisions belong to a project

- Status: accepted
- Date: 2026-12-31

## Context

A keyed decision (ADR 16) applies to its whole namespace, and every IDE and every moon with `mode: shared` uses the namespace `shared`. So a rule recorded in one repo reaches all of them. Following the public guide on a machine with other projects showed three problems:

- **Wrong rule:** when two projects use the same key, such as `test.runner`, the newest one replaces the other project's value without a warning.
- **Privacy:** a reviewer working in one project read decisions from the others, and sent them to its model.
- **Room:** `brief` lists 8 facts, the most recent ones from any project. `--project` sorts decisions without a key, errors and sessions, but not facts.

The project isn't reliably known either. A decision has only its session's folder: with `--session` and a new id there is none, and without `--session` it joins the latest session, which can be in another project.

## Decision

- **Recording:** `basalto record decision` stores the project in the event's payload. It is the current folder's main Git repository, so all worktrees count as one project, or the folder itself outside Git. `--global` records a decision for every project, and `--project <folder>` one for another project.
- **Reading:** `brief` and `facts` show the current project's decisions and the global ones. For the same key, the project's value wins, and `facts` says that it overrides a global one.
- **Other projects** stay reachable on request: `facts` takes `project` (a folder) or `all_projects`, which names the project of each value. It says how many it left out.
- **No project:** a server started in the home folder or at the top of the disk can't know the project, so it shows every project's decisions and names each one. That is safer than hiding a rule without saying so.
- **Old decisions** count as global, as they were, so no rule disappears. Their session's folder isn't used: on a real machine most of them had joined a session of another project. No event is rewritten (ADR 2) and the database layout doesn't change.
- **The pack's rule** tells agents to use `--global` only when the user says that a decision applies everywhere.
- **Not a security boundary.** `search`, `read` and the other parts of `brief` still cover the whole namespace. A moon that must not see other projects uses `mode: isolated`.

## Alternatives

- **Sort the project's facts first, but keep the rest:** the smallest change. It fixes the room, not the wrong rule or the privacy.
- **One namespace per project:** a real boundary, but it also ends searching across projects, which is a main use of Basalto, and existing history would have to move.
- **Ask people to prefix keys** (`shop.test.runner`): no code, but it depends on every agent remembering it, and fixes no privacy.
- **Also limit `search` to the project by default:** stronger privacy, at the same cost to searching across projects. It could come later as an option of `basalto mcp`.

## Consequences

- Old decisions with the same key still replace each other, until one is recorded again in its project.
- A team with several related repos has to use `--global`, or record a decision in each. A group of repos could be a later step.
- Decisions made in one repo about another, such as from a planning repo, stop showing in the other. `all_projects` finds them.
- A repo that is moved or cloned again is a new project; its old decisions need `all_projects`.
- An older Basalto ignores the project and shows everything, as today. The released pack and Moons keep working, because no command loses an argument.
- `basalto mcp` has to know its project. It uses the folder it starts in. Claude Code, Codex and Moons use the project's folder (checked on 2026-12-31). Cursor and Antigravity weren't checked; one that uses the home folder shows every project.

## How to check it

- Two projects with the same key each see their own value, in `brief` and in `facts`.
- A worktree sees its main repository's decisions.
- A global decision shows everywhere, and a project's value wins over it.
- A database from v0.3.1 opens, and every old decision is reachable.
- The guide's demo rule doesn't show in another project.
