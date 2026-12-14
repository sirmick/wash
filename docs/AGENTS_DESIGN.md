# Wash Agents: design specification

2026-11-27
[Resume implementation at step 4](AGENTS_RESTART.md) · 2026-12-14


Wash Agents turns one agent conversation into a team that builds large features: an
orchestrator plans, members implement and review, and the runtime keeps the record. The
goal is a swarm whose work a human can follow live and audit afterwards: every result
tied to the exact code it came from, and every accepted change traceable to the plan,
the reviews and the gates behind it. Sections 2–9 describe what is built. Sections 10–17
describe what is decided and planned: the runtime, not the agents, becomes the source of
truth. Redoubt and the RTL firmware work are the reference runs: the pattern worked there,
and the gaps here are the ones those runs exposed.

## 1. Principles

1. **The owner's conversation is the hub.** The orchestrator is the owner's own session,
   and members are launched from it. Judgment stays with the owner and the strongest model.
2. **One writer per unit of work.** Each package has one implementer. Reviewers only read.
3. **Central, not peer.** Members may ask each other questions, but work flows through the
   orchestrator. In compute-matched studies, central topologies spread errors least.
4. **State lives outside model context.** The plan, roster, assignments, questions and
   handoffs are files in a repository, so any agent, including the orchestrator, can be
   replaced.
5. **The runtime enforces truth, not flow.** It guarantees that delivery is durable, that
   the plan and evidence are accurate, and that only tested trees reach a target. Process,
   such as stages and review counts, is project instruction.
6. **Agents' claims are not facts.** Commit identity, gate results, merges and whether work
   is done come from the runtime, never from an agent's report.
7. **Auditable by default.** Everything the owner needs to check a decision is one click
   from it: the plan node, the diff, the gate logs, the verdicts, the questions, and who
   and what wrote each line.
8. **Provider-neutral.** Any agent that speaks the hosting protocol can join, and each role
   gets the model the project's instructions choose.

## 2. Core model (built)

A workspace is created when an ordinary agent conversation configures one. That
conversation becomes its orchestrator. Ending the workspace stops its members and keeps the
history, and the conversation continues as an ordinary one.

| Entity | What it is | Key fields |
| --- | --- | --- |
| Workspace | One team working on one project | name, project root, member and concurrency limits, model catalog, plan file, questions directory |
| Member | A hosted agent session with a role | stable key, role, lifetime, model, working directory, instructions, launch settings as resolved |
| Plan node | A unit of work in the plan graph | id, title, kind, parent, needs, state, overrides |
| Assignment | One piece of work given to one member, on one node | assigner, assignee, node, title, body, state, result |
| Message | A typed, attributed envelope between members or the owner | sender, recipient, type, assignment, reply-to, body |
| Question thread | A recorded discussion behind a decision | asker, answerer, messages, evidence, resolution |

**Roles** are names that carry responsibilities, not permissions. A typical team has a
resident Architect for design authority, one implementer per package, and reviewers with
narrow lenses: red team, simplifier, editor.

**Lifetime** says how long a member lasts, not how fast it works:

- **Resident** members stay available across assignments. The Architect and reviewers who
  carry context across fix rounds are resident.
- **Ephemeral** members retire once their assignment is complete and their turn has ended.
  Their transcript and result are archived first.

**Models** come from a catalog with three slots, frontier, coding and small, each mapped to
a provider, model and effort. Members name a slot, not a model, and the slot is resolved
once at launch. One team can mix providers. Unsupported settings fail the launch; they are
never silently substituted.

## 3. Messaging (built)

Every member has a durable inbox, and no one polls. A member that has to wait records why
and ends its turn. The runtime wakes it with the next actionable message.

| Type | Use | Wakes the recipient |
| --- | --- | --- |
| instruction | Assign or redirect work | yes |
| question / answer | A concrete ask and its reply, correlated by message id | yes |
| progress | An intermediate update | no; rides with the next delivery |
| result | An assignment's outcome, created by completing or failing it | yes, the assigner |
| decision request / response | An owner choice, and the owner's attributed answer | yes |
| lifecycle | Runtime-generated: a member failed, ended or was handed off | yes, the orchestrator |

An ordinary message cannot impersonate a result, a decision or a lifecycle event. The
runtime stamps the sender from the session's credentials, never from the payload.

**Delivery rules:**

1. A message is persisted before its send is reported as successful.
2. One dispatcher per session serialises owner prompts and inbox deliveries, so prompts
   never overlap.
3. An idle recipient starts a turn. A busy one gets the message when its current turn
   ends, in order, possibly batched.
4. A paused or failed member keeps its mail. Stopping a turn pauses dispatch until it is
   explicitly resumed.
5. Waiting is recorded and then takes effect at the turn boundary. The inbox is checked
   again after that boundary, so a reply that lands just before the yield is not lost.
6. Each message is tracked through accepted, queued, dispatched and delivered. Delivered
   means the carrying turn ended cleanly; there is no acknowledgment call. A message that
   may not have reached the model is kept and shown as uncertain, never silently replayed.

**Waiting sets:** an orchestrator that creates several assignments can wait on all of
them. The results are held and delivered together in one turn, so a review round wakes it
once.

**Limits:** a message holds at most 32 KiB, and a result at most 2,000 bytes (planned:
longer results spill to a file, section 15). At most 4 member turns run at once by
default; idle residents take no slot.

## 4. Plan graph (built)

The plan is the backbone: every assignment and every member hangs off a node, and the
runtime keeps the plan true.

- **Nodes** are barely structured. Each has an id, a one-line title, a kind (milestone,
  package, step or note), an optional parent, needs (nodes, question threads or, planned,
  owner decisions that must be done first), a short body that links to detail, a state and
  a revision.
- **States** run todo → active → reported → done, plus failed. The orchestrator may add
  states of its own. Creating an assignment makes a node active. Its last result makes it
  reported. Only the orchestrator sets done, and only when nothing on the node is still
  open.
- **Needs gate the start of work.** Starting work on a node whose needs are not done is
  refused, unless the call gives a reason. The reason is recorded on the node, with who
  gave it and when.
- **Sketch, then expand.** A milestone with nothing in it is a sketch. The orchestrator
  expands each one as it is reached, and the Architect may edit nodes that have not
  started.
- **Acceptance today** sets a node done and returns a trailer block for the merge commit
  (node, threads, gates as the orchestrator reports them, verdicts). Section 13 replaces it.
- **Nudges** reach the orchestrator once each: a milestone is complete, the next milestone
  is still a sketch, or a node is active with nobody on it.
- **Reading the plan:** one line per node, with live member activity and context use.
  Status questions are answered from it. If the plan does not explain what is happening,
  the plan is wrong.

## 5. Assignments and review rounds (built)

An assignment is a correlation and completion record on a node. A turn ending never
completes it; only an explicit complete or fail does.

- **One at a time.** A member works on one assignment. A resident may hold one more queued
  behind it, which goes out as its next turn once the first resolves. A third is refused,
  and ephemeral members queue none.
- **Separate dimensions:** assignment state (assigned, active, blocked, completed, failed,
  cancelled), member lifecycle (starting, available, paused, failed, ended), turn activity
  (idle, working) and self-reported status text never stand in for each other.
- **Results** can be copied to other members without waking them, so a reviewer's
  findings reach the implementer without being retyped.
- **A review round** is one waiting set. The orchestrator assigns each reviewer, waits on
  all of them, and is woken once with every verdict. Reviewers stay resident through every
  round of a package, so they keep its context.
- **Plan approval:** a member can be launched in plan-first mode. Its request to leave
  that mode is always declined. The runtime saves the plan and wakes the orchestrator, who
  approves it by reconfiguring the member.

## 6. Questions and the owner (built)

- **Question threads** are the record of why. Each thread is one file holding a readable
  transcript and its machine state: asker, answerer, revisions, evidence, resolution. A
  question can be a plan node's need. Asking wakes the answerer, and answering wakes the
  asker. A resolved thread links to the page where its rule was written.
- **Owner decisions** are structured: a question, options, a recommendation and free text.
  The answer is attributed to the owner, delivered to the asker and recorded verbatim. An
  orchestrator cannot fabricate an owner approval. (Planned: what a decision blocks,
  section 15.)
- **Notifications** are short, attributed messages that reach the owner even when the team
  view is hidden. They never pause work; anything that needs an answer is a decision.
- **Human access:** the owner can inspect any member and message it directly, through the
  same dispatcher, marked as the owner's.

## 7. Lifecycle, recovery and handoffs (built)

Sessions are independent of windows. Closing a view leaves the team running, and
reloading rebuilds the view from the runtime's state.

- **Persistence:** workspaces, members, assignments, messages, delivery transitions and
  plan revisions are stored as an atomic snapshot. Writes are guarded by revisions, so a
  stale write fails as a whole, and retried setup or teardown never duplicates a team.
- **Restart:** the workspace comes back paused, with interrupted members identified and
  uncertain deliveries marked. Resuming is deliberate. Sessions reload only where the
  provider supports it, with fresh credentials, and are otherwise replaced explicitly.
- **Orchestrator failure** pauses new dispatch once current turns settle, and is surfaced.
- **Member controls:** pause, resume, interrupt, checkpoint (a safe stop with a handoff),
  end, and reconfigure live settings.
- **Handoffs:** a member keeps a handoff file current. Writes stay silent until its context
  passes a warning threshold (default 60%). A successor reads the handoff in its first
  message. The orchestrator can write one for a hung member.
- **Teardown** ends members, cancels open work, revokes credentials and keeps all history
  and files. Ending with work active needs confirmation.

## 8. Authority and isolation (built, partly)

- **Identity:** each session gets its own credentials over a private local channel. The
  caller is derived from them, never from a name it supplies, and they are revoked when
  the session ends.
- **Authority:** only the orchestrator configures the workspace, sets nodes done and
  accepts work. It can let other members launch members, within its own authority.
- **Approvals:** a member inherits auto-approval only from an auto-approved launcher; any
  other grant is explicit and recorded.
- **Read-only reviewers** launch with a restricted tool allowlist. Some providers enforce
  it, and elsewhere it rests on instruction. The level that held is recorded.
- **Limits:** 1–16 concurrent turns, 1–64 members, 500 nodes and 10,000 messages per
  workspace, 1 MiB per tool call.
- **Not isolated today:** members share ports, simulators, build directories and anything
  outside their tree, and run shell commands as the owner. Section 12 isolates what a
  result depends on; containment stays out of scope (section 17).

## 9. Observability (built)

The runtime reports from live session events. It never asks a model what it is doing.

- **Activity:** thinking, using a tool (named), responding, working, awaiting a message,
  waiting on the owner, failed. Lifecycle overrides activity.
- **Self-reported status** is display only: "done" in a status line is not a result.
- **Context use** per member, against its window, as the provider reports it.
- **Views:** a team view grouped by plan node, a plan graph with "needs you" badges, a tab
  per member (transcript, assignments, controls, message box), and a questions tab.
- **Read back** is compact by default and paged, so a long run is never replayed whole.

## 10. Decisions (2026-11-27)

| # | Decision |
| --- | --- |
| D1 | Wash performs the merge on accept. Accepting is one event: merge, evidence and record together. |
| D2 | Wash runs the required gates itself, in a clean worktree. Members' own test runs are shown as reported and never satisfy a required gate. |
| D3 | Each project has a standalone workspace repository with its own remote, holding the swarm instructions, the project state, the agent state and the evidence: what worked with what. |
| D4 | The workspace repository holds the roster, assignments and results, not mail. |
| D5 | Wash commits once per significant event, coalescing events within 5 s. |
| D6 | The UI has four audit views: the node review packet, the project timeline, live team and activity, and provenance lookup. |
| D7 | The orchestrator accepts once evidence holds; the owner audits afterwards. No owner sign-off per node. |
| D8 | After an audit, the owner can raise a follow-up node or comment. Neither reverts anything. |
| D9 | Several code repositories per workspace from v1. A node touching two repositories merges both or neither. |
| D10 | Wash pushes to remotes on accept and on save, fast-forward only, never forced. |
| D11 | Split paths: wash commits only `state/`, and the owner edits `instructions/` with ordinary git. The Architect proposes instruction changes as owner decisions. |
| D12 | Provenance is a map in the workspace repository. Code commits keep the owner's identity and clean messages. |
| D13 | A pending owner decision blocks only the plan nodes that name it. |
| D14 | Reviewer models are left to project instructions. The review packet shows every model used. |
| D15 | Pilot: the shakedown project extended to two repositories, then the RTL firmware work. |
| D16 | The audit views group by milestone. Wash does no read-tracking or risk ranking. |
| D17 | Each milestone carries human tests, and a milestone cannot be done until the owner has run them. A failed step becomes a follow-up node. Nodes inside a milestone still accept on their own. |
| D18 | Evidence is kept and scratch is dropped. Refs and gate logs cited by accept records are kept forever. Scratch worktrees, uncited refs and merged member branches are removed at accept. |
| D19 | Build in wash for now, behind an extraction-ready boundary. The swarm core (state, worktrees, gates, merge, the workspace-repository writer) imports nothing from the desktop: no router, apps or windows. The audit UI speaks only the agent protocol. Extract when there is a second user, a second frontend, or agent hosts on other machines. A test enforces the import boundary. |

Defaults taken without a question, open to change: accepts are serialised per target;
at most 2 wash-run gates execute at once; untracked files count as dirty; a git read that
times out records `unavailable` and never blocks a report; every git call wash makes in a
member's tree disables `core.fsmonitor` and hooks.

## 11. The workspace repository (planned)

One repository per project, beside the code repositories it pins, with its own remote.

```
instructions/                 owner, ordinary git
  workspace.toml              repos, remotes, roles, limits, gates
  SWARM.md, PROJECT.md        process and orchestrator setup
state/                        wash only
  plan.toml                   the plan graph
  roster.toml                 members: key, role, model as resolved, worktrees, branches, lifecycle, tenure
  assignments/<id>.toml       assigner, member, node, text, body, state, result, identity, commit ranges
  qa/<thread>.md              question threads
  decisions/<id>.md           question, options, recommendation, answer, the nodes it blocks
  handoffs/<key>.md           wash state block, then the member's narrative
  accepted/<node>.toml        merge, identities, gate runs, verdicts, overrides
  findings/<id>.md            owner comments and follow-ups, anchored to file:line
  human-tests/<milestone>.md  the milestone's test script, and each run's results per step
  repos.lock                  the accepted commit of every code repository
```

- **Wash commits through plumbing** (its own index, `commit-tree`, ref update), so it never
  touches the owner's index or working changes. The owner commits under `instructions/`
  normally, and wash reads instruction changes at the next launch.
- **Events that commit:** assignment created, completed or failed; plan change; member
  launched, ended or handed off; question thread opened or resolved; decision asked or
  answered; gate run finished; accept; finding raised; save. Status lines, activity and
  individual messages do not. Events within 5 s coalesce into one commit.
- **Commit messages are structured:** a subject of the form `<event>: <one line>`, plus
  trailers `Node:`, `Member:`, `Assignment:` and `Repos:`, so the timeline can be rendered
  and filtered straight from `git log`.
- **Large outputs stay out.** Gate logs and archived transcripts live in a
  content-addressed store; the repository records each one's hash and a summary line.
- **It is the lockfile.** Code repositories never pin each other. "What was this tested
  with" is answered by `repos.lock` and the accept records.
- **Rebuilding:** a fresh clone of the workspace repository plus the code remotes is enough
  to restore the plan, the roster as definitions, open assignments, handoffs and the
  evidence. Live sessions and mail are not restored; members are relaunched from their
  handoffs.

## 12. Members, worktrees and identity (planned)

The rule: **a result's identity is a commit per repository.** Anything a result depends on
is in a member's worktree at a recorded commit, or an artifact named by its content hash.

**Managed worktrees.** A member is a session plus one worktree per repository its node
names, a branch per repository, and a recorded base.

| Member | Worktree | Branch |
| --- | --- | --- |
| Implementer | new, from each target's tip, or a base the assignment names | its own per repo, named by wash |
| Reviewer | detached at the implementer's last recorded identity (`review_of`) | none; reviewers commit nothing |
| Architect, orchestrator | the workspace repository checkout | none |

- Worktree operations are serialised per repository, because `git worktree add` locks the
  main clone.
- Build outputs live in the tree, so they are per member. Each member also gets its own
  port block and environment (`WASH_MEMBER`, `WASH_WORKTREE_<repo>`, `WASH_PORT_BASE`).
  Tools a result depends on, such as a simulator, belong in a repository the node names.
- Wash watches each target and shows how far each member is behind it.
- A successor launched from a handoff inherits the worktrees, branches and open
  assignment.
- Ending a member with a dirty tree is refused. A forced end commits the dirty state to
  the member's branch as a WIP commit, so nothing is lost. Branches are kept until they
  are merged.

**Identity.** On every result, handoff, gate run and accept, wash reads each repository's:

```
commit  tree  dirty  untracked  base  ahead/behind target  read_at
```

Wash keeps a ref for every recorded commit (`refs/wash/<workspace>/<n>`), so rebases and
garbage collection cannot orphan evidence. A member's own text may quote hashes; wash
never parses them, it stamps the real identity beside them.

**Provenance.** At each report and handoff, wash records the member's commit range per
repository (`base..head`) in the assignment. Rebased commits keep their attribution by
patch id. The provenance view joins `git blame` on a target to those ranges and to the
accept records.

## 13. Gates, merge and accept (planned)

**Gates** are declared by the project:

```toml
[gates.oldnew]
repos = ["fw", "sim"]              # the identities a run carries
command = "tests/oldnew/run.sh"    # run in a clean worktree set at the recorded commits
paths = { fw = ["src/", "tests/oldnew/"], sim = ["."] }
required = true
needs_base = true                  # wash also provides worktrees at the target's tip
timeout = "30m"
```

- **Run by wash.** A gate runs in a clean scratch worktree set, never in a member's tree.
  The run records the identities, exit code, duration and log hash, and commits a gate-run
  event. The orchestrator or a member can ask for a run at any time; accept asks for any
  that are missing.
- **A run holds** for its identities. It still holds for a later tree when, for every
  repository it names, the diff between the two touches none of the gate's `paths`.
  Otherwise it lapses. Wash decides this.
- **Test edits are flagged:** any change since the base to files under a gate's test paths
  appears in the run and in the review packet.

**Accept** (`plan_accept {node}`, orchestrator only, serialised per target):

1. **Refuse early** if anything on the node is open, a decision it names is unanswered, or
   a member's tree is dirty.
2. **Build the merge** of each node branch into its target, in a scratch worktree set. A
   conflict refuses the accept and returns the node to its implementer to rebase.
3. **Re-gate.** For each required gate, reuse a run that holds for the merged trees, or
   run it now. A failure refuses the accept, with the log.
4. **Check verdicts.** Each reviewer's latest verdict must name an identity the merge
   contains. A stale or missing verdict refuses the accept.
5. **Land.** Fast-forward every target to its merge, local refs first. If any ref fails to
   update, the rest roll back. Then write `accepted/<node>.toml` and `repos.lock` as one
   workspace-repository commit.
6. **Push** the targets and the workspace repository, fast-forward only. A refused push is
   reported and retried, never forced. Local state stays the truth.

**Milestone human tests.** Gates catch what can be scripted. The rest is caught by the
owner using the thing, as Redoubt's B114 was found in a demo. So each milestone carries a
short human test script:

- **Written when the milestone is expanded.** The Architect drafts the steps and expected
  results from the milestone's goal. The owner agrees to them as a decision, and wash
  commits them to `human-tests/<milestone>.md`.
- **Run against a recorded state.** A run is pinned to `repos.lock` at the time, so the
  owner tests exactly what was accepted. The UI walks through the steps and records pass,
  fail or skip per step, with notes.
- **Gating.** A milestone can be set done only after a run in which every step passed or
  was explicitly skipped with a reason. A failed step becomes a follow-up node automatically,
  with the notes as its body. The next run comes after that node is accepted.
- **Nodes are not gated.** Nodes inside the milestone accept on their own, as before.

An `override:"<reason>"` can skip a check. It is recorded in the accept record and shown in
the packet and the timeline. The code merge commit carries one trailer, `Wash-Accept:
<workspace commit>`, and a plain message.

## 14. Audit UI (planned)

All four views read from the workspace repository and live state, never from an agent's
summary. They group by milestone (D16): each milestone shows its nodes, its accepts, its
findings and its human-test runs, with counts, and the owner drills down from there. A
milestone's human-test run is started from its group.

| View | Shows | Actions |
| --- | --- | --- |
| **Node review packet** | Goal and links; the diff per repository (branch against target, or the merge once accepted); gate runs with their identities, logs and test-edit flags; each reviewer's verdicts with findings anchored to file:line; question threads, decisions, overrides; members, models and commit ranges | Comment (anchored); raise a follow-up node |
| **Project timeline** | The workspace repository's history as a log: launches, assignments, reports, gate runs, decisions, accepts, overrides, findings. Filter by node, member, repository or event | Open the packet or evidence behind any entry |
| **Live team and activity** | Per member: role, model, worktrees and branches, ahead/behind target, dirty state, current tool, context use, queued work, waiting reason, unreported flag. The plan graph with live states and a "needs you" inbox ordered by age | Message, interrupt, checkpoint, end; answer decisions |
| **Provenance lookup** | From any line or commit on a target: the node, the member and model that wrote it, the reviews and gate runs that covered it, the accept record | Jump to the packet or timeline entry |

- **Comments** are anchored to a file and line at an identity, stored under `findings/`,
  and visible to the orchestrator and Architect in their next turn.
- **A follow-up** creates a plan node linked to the original ("follows up B45") with the
  finding as its body, for the orchestrator to schedule. The original accept stands and
  shows "finding raised".
- Every view shows identities as short hashes that link to the diff, and marks any
  evidence that rests on a reported rather than a wash-run result.

## 15. Smaller changes (planned)

| Change | Failure it fixes |
| --- | --- |
| Fixed 2026-11-27: an idle member with queued instructions never took a turn (a missing `idle` after Wash's turn) | Reviews sat undelivered for hours |
| `unreported` state: set when a turn ends with an assignment active, no result and no wait; cleared by a result, wait or handoff; wakes the assigner. Each member's queue is visible | Finished work never reported; a review stuck behind a warm-up |
| `plan_set` refuses an upsert over a done or reported node unless it carries `update:true` | Task numbers reused and clashing |
| Results over 2,000 bytes spill to the workspace repository; the first line and the path are delivered | Verdicts rejected for size and resent |
| A verdict field on results, naming the identity reviewed; renewed verdicts replace old ones | Merge records showing a superseded block |
| A decision names the nodes it blocks (D13); its asker yields and is woken by the answer; the orchestrator is never blocked by its own question | One owner question stalling a wide team |
| At the context warning threshold, wash queues a checkpoint as the member's next turn | Members exhausting context mid-task |
| Check the tool protocol's newest revision for compatibility | Unverified report of a stateless core that cannot interoperate |

## 16. Delivery order

1. The queued-instruction bug (done 2026-11-27).
2. Identity recorded on results and handoffs, within today's working-directory model (done
   2026-11-27, with launch identity and commit ranges by patch id).
3. The unreported state, queue view, upsert guard, result spill and automatic checkpoint
   (done 2026-11-27, with the verdict field, decisions that block named nodes, the swarm
   core boundary and the sidebar showing unreported work, queues and checkouts).
4. Managed worktrees, single repository: launch, `review_of`, handoff transfer, forced end.
5. The workspace repository: layout, plumbing commits, events, migration from `.wash/`.
6. Gates and accept: wash-run gates, holding by paths, merge and re-gate, verdict field,
   `Wash-Accept:`, pushing.
7. Several repositories: identities, gates and atomic accept across repositories.
8. Audit UI: live team view extensions first, then the review packet, timeline and
   provenance lookup, all grouped by milestone; then milestone human tests.
9. Pilot: the shakedown extended to two repositories, then the RTL firmware work.

Each step lands with unit tests, fake-adapter end-to-end tests, and the protocol
documents updated. Accept's new shape is a breaking change (API 5).

## 17. Non-goals and open questions

**Non-goals:**

- A workflow engine. Stages, order and review counts stay in project instructions.
- Worker-to-worker chatter beyond question threads, or more parallel writers per package.
- Orchestrators coordinating with each other. Separate projects pin each other's releases.
- Exactly-once execution. Delivery is durable, and anything uncertain is surfaced.
- Containment. Members run as the owner and can reach outside their trees; sandboxing is a
  separate system.
- Reverting accepted work from the UI. Problems become follow-up nodes.

**Retention (D18):** refs and gate logs that accept records cite, and the workspace
repository itself, are kept forever. At accept, wash removes scratch worktrees, refs no
record cites, and merged member branches, whose commits stay reachable through the cited
refs. Nothing an audit can reach ever dangles.

**Per-member environment:** wash both launches the agent adapter and implements the
terminals it creates, so it sets the per-member variables on both paths. A provider whose
agent runs commands through its own shell, rather than the hosted terminals, gets them from
the adapter's environment only. That is to be confirmed per adapter.

**Open questions:**

- Disk and build cost of a worktree per member: whether to offer a content-addressed build
  cache, such as sccache, per project.
