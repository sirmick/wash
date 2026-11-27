# The workspace repository and Wash-managed worktrees

> Superseded on 2026-11-27 by [AGENTS_DESIGN.md](AGENTS_DESIGN.md), sections 10–17. That
> spec records the owner's decisions; where this page differs, it wins. Wash now merges on
> accept, runs the required gates itself, supports several repositories from v1, and keeps
> its state in a standalone repository.

Status: proposal, 2026-11-26, from a design discussion with the owner after the November
firmware runs and the field survey (`~/reports/Swarm dev tools vs wash.md`). Not built. It
replaces four items in the [backlog](AGENT_SWARM_BACKLOG.md) section "From the November
firmware runs and the field survey": Wash owns commit identity, gate receipts bound to a tree,
handoffs generated from state, and per-member resources. It reverses two earlier decisions in
[AGENT_SWARM.md](AGENT_SWARM.md): worktree allocation is no longer the orchestrator's, and
"Wash never runs git" no longer holds.

## 1. The problem

Wash records what members *say* about commits, tests and verdicts, and checks none of it. In
November that showed up as a wrong hash typed from memory, verification started on the wrong
commit, oldnew run 0/17 against the wrong tree, stale review snapshots, and false failures from
a shared rtlsim and stale build directories. A result such as "f940990 + 294dc1a: oldnew 17/17,
both boards" depends on two repositories, a harness script in `~/rtlpg-bench`, a loop in
`/tmp`, and prebuilt base images. Only the first of those has a hash, and the agent typed it.

The field agrees on the cause: in one audit, 35% of agents' "tests pass" claims were false
when made, nearly all because they were stale rather than invented. Prompt rules did not fix
it; checking against the world did.

## 2. The principle

**A result's identity is a commit.** Anything a result depends on is either in a worktree
at a recorded commit, or an artifact named by its content hash. Wash records the identity;
members never type it.

Two mechanisms carry it:

- **Wash-managed worktrees.** Every member works in a worktree Wash created, on a branch
  Wash named, from a base Wash recorded. Commit identity is intrinsic to the member.
- **The workspace repository.** One git repository per project holds the swarm's
  instructions, the project state and the evidence, and pins the code repositories. Wash is
  its only committer. Code repositories carry code and nothing else.

## 3. The workspace repository

What `.wash/` holds today, moved into its own repository and given the evidence it lacks.

```
workspace.toml          the workspace definition: repos, roles, limits     owner
SWARM.md, PROJECT.md    the process and the orchestrator's setup            owner
plan.toml               the plan graph                                      Wash
qa/<thread>.md          one file per question, the record of why            Wash
handoffs/<key>.md       Wash's state block, then the member's narrative     Wash, member
accepted/<node>.toml    what was accepted: identities, evidence, verdicts   Wash
repos.lock              the accepted head of every code repository          Wash
```

Logs and other large outputs are not committed. They go to a content-addressed store
(`$XDG_STATE_HOME/wash/artifacts/<sha256>`, or LFS), and the repository records the hash
and one summary line.

**Wash is the only committer.** The owner's files (`workspace.toml`, `SWARM.md`,
`PROJECT.md`) are edited by the owner or the Architect through a tool that Wash commits,
or by the owner directly with Wash noticing the new commit. Members write through tools:
results, handoffs, QA. Wash serialises every change into one commit per event, with a
structured message. A crash leaves at most one event uncommitted, and the state store
already marks such deliveries uncertain.

The repository's history is the swarm's log: it diffs, bisects and can be signed. It
replaces Redoubt's `wash-local` branch, most of `save.sh` and `restore.sh`, and the need for
a history rewrite to get process out of the code. Process never enters the code repositories
in the first place.

### `workspace.toml` names the code repositories

```toml
[repos.fw]
path = "~/src/RTLPlayground"     # the main clone; worktrees are added from it
target = "feat/om"               # where accepted work lands

[repos.sim]                      # only if the project keeps it separate (section 6)
path = "~/src/ovs-rtlpg"
target = "om/oldnew"

[gates.oldnew]
command = "tests/oldnew/run.sh"  # runs in the member's worktree
repos = ["fw", "sim"]            # the identities its receipt carries
paths = { fw = ["src/", "tests/oldnew/"], sim = ["."] }   # see section 5
```

A plan node names the repositories it changes (`repos = ["fw"]`); one is the default.

## 4. Wash-managed worktrees

A member is a session, a worktree per repository its node names, a branch and a recorded
base. `cwd` is no longer given in a member definition; Wash sets it.

| Member | Worktree | Branch |
|---|---|---|
| Implementer | `<worktrees>/<workspace>/<key>/<repo>`, from the node's base | `wash/<node>/<key>`, new |
| Reviewer | the same layout, detached at the head under review | none: reviewers commit nothing |
| Resident (Architect) | the workspace repository's own checkout | none |

- **Launch.** Wash runs `git worktree add` from the repository's main clone at the base
  (the target's tip, or a `base` the assignment names) and records the base commit. The
  review snapshot becomes a launch the orchestrator asks for, not a worktree it remembers to
  make.
- **Per-member resources.** The worktree holds the build directories, so they are per
  member by construction. Wash also exports `WASH_MEMBER`, `WASH_WORKTREE` and a
  `WASH_PORT_BASE` block of ports, so simulators and servers do not collide. Tools that a
  result depends on belong in the worktree; a shared harness outside it is the case section
  2 rules out.
- **Base tracking.** Wash watches each target. The team view shows a member as "behind
  feat/om by 3", and the member is told when its base moves.
- **Handoff.** `handoff_from` gives the successor the predecessor's worktree and branch, so
  continuity comes from the tree, not from the narrative.
- **End.** Wash removes the worktree, refusing a dirty one: it asks for a WIP commit or an
  explicit discard. It keeps the branch while it is unmerged.

Disk and build time scale with members. That is trivial for the firmware but heavy for Rust
(a `target/` per worktree). A content-addressed cache such as sccache is safe to share; a
shared `target/` brings the race back.

## 5. Identity and evidence

On every result, handoff and gate receipt, Wash reads, for each repository in the member's
node:

```
repo  commit  tree  clean|dirty  base
```

using `git rev-parse HEAD`, `git rev-parse HEAD^{tree}`, `git status --porcelain` and the
recorded base. Submodules are recorded with `git submodule status --recursive`, and an
uncommitted pin counts as dirty. Wash keeps every recorded commit reachable with a ref,
`refs/wash/<workspace>/<n>`, so rebasing and garbage collection cannot leave evidence
pointing at nothing. Wash deletes these refs when the workspace repository archives the
node.

**Gate receipts** come in two kinds:

- **Run:** Wash ran the project's gate command in the member's worktree, or in a clean
  worktree at the recorded commit, and recorded the exit code and the log's hash.
- **Reported:** a member ran it and reported the result. The receipt carries the identity
  Wash read *at report time*, and is labelled `reported`. A dirty tree makes it
  `reported, dirty`.

A receipt holds for its identity only. It lapses when any of its repositories moves, unless
the move cannot affect it: the new tree is the same tree, or the diff between the two
commits touches none of the gate's `paths`. Wash decides that, not the orchestrator. Redoubt's
"dd3342126 (same userland code)" becomes a check git performs.

A gate also flags edits to test files since the base (paths named in the gate). Agents
bending the acceptance tests to fit the code is a measured failure mode.

## 6. Several repositories

The workspace repository is what makes several code repositories manageable. Acceptance is
no longer a multi-repository merge problem: each code repository merges on its own, and
"accepted" means the combination the workspace repository pinned.

- **Fold co-evolving tools into the code repository** where possible. rtlsim and oldnew
  change with the firmware (the LAG work changed `om.expect` rows with the code), so they
  belong in its tree. `git subtree` keeps a separable history for upstream.
- **Order cross-repository work with the plan.** A change that needs a new simulator feature
  is two nodes, sim first, with a `needs` edge. Dependencies nearly always run one way.
- **Separate projects stay separate workspaces.** A fork with its own releases (uIP,
  nextpnr) is a supplier: the consumer names a released commit in `workspace.toml`, and
  nothing coordinates the two orchestrators. Two orchestrators negotiating one change is a
  distributed transaction run by two models, which is the topology the evidence warns against.
- **The workspace repository is the lockfile.** Code repositories do not also pin each
  other. A build of a code repository alone says nothing about what it was tested with;
  `repos.lock` does.

## 7. Acceptance

`plan_accept {node}` replaces `plan_accept {node, gates}`:

1. The orchestrator merges each of the node's branches into its target, as now. Wash may
   take over merging later as a merge queue; this proposal does not.
2. Wash checks, for each repository: the target contains the member's last recorded commit;
   every required gate has a receipt that holds for the merged tree (by tree equality or
   `paths`); and every reviewer's latest verdict names a commit the merge contains.
3. Wash commits `accepted/<node>.toml` and the new `repos.lock` to the workspace repository
   as one commit. It returns one trailer for the code merge commit, `Wash-Accept: <commit>`,
   so code history points at the evidence without carrying it.

A failed check names the repository and the missing or lapsed evidence. `override:"<reason>"`
accepts anyway and is recorded, as needs overrides are now.

An accept record, for B45:

```toml
node = "B45"
title = "a long printed line is drawn a slice at a time"
[repos.redoubt]
commit = "a1abb1e33"
tree = "7f3c…"
target = "main"
merge = "…"
[[gates]]
name = "shell-cases"
kind = "run"
on = { redoubt = "a1abb1e33" }
result = "rv64 41/41, rv32 41/41"
exit = 0
log = "sha256:0ad…"
[[gates]]
name = "test-shell"
kind = "reported"
on = { redoubt = "dd3342126" }
holds_by = "paths: userland/ unchanged dd3342126..a1abb1e33"
exit = 0
[[verdicts]]
reviewer = "steward-red"
verdict = "OK"
on = { redoubt = "dd3342126" }
```

## 8. Handoffs

A handoff file starts with a block Wash writes: node, assignment, each repository's identity,
base and distance behind the target, receipts with whether each still holds, open QA threads,
and queued mail. The member's narrative follows, labelled advisory. A successor reads the
state block as fact and the narrative as notes. An agent resuming after a reset trusting its
own earlier text over the disk was a reported failure. At `context_warn`, Wash asks for the
narrative and triggers `checkpoint` itself, instead of waiting for a nearly exhausted member
to notice.

## 9. What this does not solve

- **A member can still reach outside its worktree.** Shell commands run as the owner, so
  `cd ../other-member` works. A clean-tree check catches writes to the member's own tree, but
  not reads of a neighbour's, or writes to unmanaged paths. ACP terminal working directories
  could at least be recorded. Containment is a sandbox's job.
- **Reported receipts are still claims**, now bound to the right commit. Only `run` receipts
  are facts. Projects decide which gates must be `run`.
- **Prebuilt inputs**, such as the base images oldnew compares against, are named by hash
  until Wash can build them from a base worktree.
- **Shared git state across worktrees**: the stash, hooks and config. Members are told never
  to use bare `git stash`.

## 10. Delivery

| Step | Deliverable | Evidence |
|---|---|---|
| W0 | Identity: Wash reads commit, tree, dirty and base in a member's `cwd` on every result and handoff, and shows them in results, the team view and `plan_get` | Fake-adapter e2e: a result from a dirty tree is labelled; a result after a new commit carries it; nothing is taken from the member |
| W1 | Managed worktrees: launch, review snapshot, base tracking, `handoff_from` transfer, end with a dirty-tree refusal, per-member env | e2e on a temporary repository: two implementers and a reviewer, a rebase, an end |
| W2 | The workspace repository: layout, Wash as sole committer, migration from `.wash/` | Redoubt's `.wash/` moved out with plan and QA intact; a resume from a fresh clone |
| W3 | Receipts and acceptance: `reported` and `run` receipts, lapsing by tree and `paths`, the new `plan_accept`, `Wash-Accept:` | Accept refused for a lapsed receipt, a missing verdict and an unmerged commit; accepted across a rebase that left gate paths alone |
| W4 | Several repositories: `[repos]`, node `repos`, `repos.lock` | rtlpg-om with rtlsim separate, a two-node sim-then-firmware change |

W0 is useful alone and changes no API shape that later steps undo; it can land first, inside
today's `cwd` model.

## 11. Decided and open

Decided with the owner on 2026-11-26: a worktree per member, not per node; branch and commit
are Wash's when it manages members; the workspace repository holds the instructions, the
project state and the evidence; it is the only lockfile; separate workspaces do not coordinate
through Wash.

Open:

- Whether rtlsim/oldnew folds into the firmware repository (a project choice, not Wash's).
- Whether Wash pushes the workspace repository and the code branches, or the owner does.
  Today `save.sh` pushes.
- Whether the workspace repository sits beside the code (`~/src/<project>-wash`) or inside
  Wash's state directory with a remote.
- How the Architect edits owner files: a Wash tool, or ordinary edits in its checkout that
  Wash commits at a turn boundary.
- QA thread size: Redoubt's `qa/` is 4.7 MB. That is fine in its own repository, but the
  checkpoint item in the backlog still applies.
