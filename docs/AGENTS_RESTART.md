# Resuming Wash Agents after the reliability work

Local implementation, 2026-12-20. Steps 4 and 5 are opt-in through
[managed Git workspaces](AGENT_SWARM_BULK.md#managed-git-workspaces-api-43).
`TestManagedWorkspace` exercises the fake ACP adapter and local Git repositories.
Before building step 6, trial [one reviewer per implementation worker and
one resident Functional QA worker](AGENT_SWARM_BULK.md#resident-package-workflow)
on an integrated change with a real provider. Check its shell environment
and whether another person can reproduce the QA result from the evidence.
Keep this instruction-only and revisit automation after the trial. The project writer makes local commits. Remote publication,
acceptance and pruning accepted branches remain outside this slice.

Decision recorded 2026-12-14. Keep the swarm core in Wash and preserve its
desktop-independent boundary. Resume [the November design](AGENTS_DESIGN.md#16-delivery-order)
at step 4. Steps 1–3 shipped on November 27. The six reliability fixes are a
separate project using the existing workspace tools. Keep their scope independent.

## Why we chose this design

The RTLPG switch work had a firmware revision, a simulator build, a harness in
`~/rtlpg-bench`, scratch scripts and prebuilt images. The oldnew run scored
0/17 against the wrong tree. A green result must identify every input, including
the tests. Sharing a simulator or stale build directory can also give false failures.

One orchestrator owns one project. A standalone project repository records the
swarm instructions, project state, handoffs, pinned code revisions and evidence.
Firmware and simulator keep their own histories. Human audit should answer
“what exactly worked together?” from a single accepted project commit.

## First implementation slice

1. Read [decisions D1–D19](AGENTS_DESIGN.md#10-decisions-2026-11-27) and
   [worktree lifecycle](AGENTS_DESIGN.md#12-members-worktrees-and-identity-planned).
   Check current code before relying on the November delivery checklist.
   Start with `internal/swarmgit`, `internal/swarm`, `internal/workspacemcp`
   and the workspace launch, handoff and acceptance paths in `apps/agentd/be`.
2. Implement managed worktrees for one repository on devel. Record base, branch
   and working directory at launch. Give a reviewer a detached checkout at the
   actual result commit. Isolate outputs, ports, runtime directories and test
   fixtures per member. Test dirty exits, failed launches, handoff transfer,
   restart reconciliation and cleanup without losing unmerged work.
3. Follow with the standalone workspace repo, then runtime-run gates and
   acceptance on the proposed merge. A reported exit code cannot establish
   a required gate. Invalidate stale verdicts and preserve cited logs and refs.
4. Extend to multiple repos. Pilot with the two-repo shakedown before RTLPG.
   Exercise a paired change that only passes when both revisions are present,
   a moved target, failed second push, restart mid-accept and repeat submission.
   Complete the audit views and milestone human checks in the design.

## Open design point before multi-repository acceptance

D9 requires all-or-nothing acceptance. Independent Git remotes cannot publish
several refs atomically. Proposed refinement for discussion: record a durable
prepare operation with expected old and new revisions, stage reachable commits,
then publish a single workspace manifest as the acceptance point. Consumers
must pin that manifest. Track remote publication separately, reconcile interrupted
operations on restart, and never force a moved target. Define what readers of
individual branches can observe. Resolve this against D1, D9 and D10 before
implementing the protocol.

## Where to recover the original discussion

- November 26–27 Claude session `727cf47f-41b2-4b38-a828-ad9632b6ae66`
  under `~/.claude/projects/-home-mick/`. See messages around lines 192–210,
  358 and 530. Field report in `~/reports/Swarm dev tools vs wash.md`.
- [Firmware findings](AGENT_SWARM_BACKLOG.md#L160) and the
  [superseded proposal](AGENT_WORKSPACE_REPO.md) explain the motivation.
  The [design spec](AGENTS_DESIGN.md) takes precedence. Git history starts at
  `231b35fa`, with delivery status updated in `e46006dd`.
- Inspect the Wash Reliability workspace for evidence of manual steps worth
  automating. Keep development independent of Furnace and the installed desktop.
