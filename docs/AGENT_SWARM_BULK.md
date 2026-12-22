# Bulk workspace MCP contract

Implemented API 4.3.0, 2026-12-20 (4.2.0 on 2026-10-04, 4.1.0 on 2026-10-01, 4.0.0 on 2026-09-26). This supersedes the incremental v1 catalog in
[the original design](AGENT_SWARM.md). Discovery advertises fourteen workspace tools plus the [schedule tool](AGENT_APP.md#scheduled-reports) for ordinary sessions.
Removed operations and fields return errors; there are no hidden aliases or
compatibility handlers. Agent instructions and examples use the surface below. No live desktop upgrade is implied.

API 4 makes the plan the workspace's backbone (section "The plan") and QA a directory of
thread files (section "QA"). Removed, not aliased: `workspace_configure.plan` (items and
order), `packages`, `document`, `qa_document`; a member's, a QA thread's and
`member_control`'s `package` (now `node`).

API 3 removed `inbox_ack` and `member_update.acknowledge`: a message is delivered when the
turn carrying it ends cleanly, so acknowledging was an extra full-context request per wake-up.
Results, and a member's messages to the orchestrator, are summaries of at most 2000 bytes
(`swarm.ReportLimit`): they are re-read on every later turn of the receiver, so detail goes
in the QA thread or a file. Since 2026-11-27 a longer one is not refused: Wash saves the
whole text to `.wash/local/results/` and delivers its first line and the path (a refused
verdict had been trimmed and resent, losing what was cut).

Every result carries `identity`, the reporter's checkout as Wash read it from git when the
result arrived: `dir`, `branch`, `commit`, `tree`, `dirty` (tracked changes), `untracked`,
`read_at`, or `unavailable` with the reason (2026-11-27). It is on the result message the
assigner receives and on the assignment. Wash never parses hashes out of a member's text;
the identity sits beside whatever the text claims. A handoff file starts with the same,
as one line Wash writes ahead of the member's notes. The assignment also records `since`,
the member's previous recorded commit (its last report, or `launch_identity`, the checkout
it launched on), and `commits`, what it committed since then, oldest first, each with its
stable `patch_id` so attribution survives a rebase. This is the provenance an audit joins
`git blame` to.

API 3.1 adds plan-mode control. `member_control` `configure` (orchestrator only) changes a live
member's adapter settings, e.g. `configs:{"mode":"default"}` once its plan is approved; the change
is recorded as the member's `adjusted_configs`, beside its unchanged keyed launch definition, and
reapplied on every resume. A member's request to leave plan mode (ACP tool kind `switch_mode`) is
always declined, before any policy rule or auto-approval. claude-agent-acp answers that refusal by
ending the turn, so wash treats the stop like `interrupt` (member available, mail delivered),
saves the plan from the request under `$XDG_STATE_HOME/wash/workspace-plans/`, and wakes the
orchestrator with a question carrying the plan's start, its path and the approving call. `interrupt` ends a member's current turn and leaves it
available, with what the turn carried delivered; `pause` still also stops dispatch. Both wait
up to 10 s for the turn to end; an agent that does not end it is not waited for longer: Wash
ends the turn itself, and `interrupt` returns `abandoned:true` with the turn's messages as
`uncertain` (they may not have reached the model; `message_retry` them if they matter). A
member `subagents:"deny"` removes Claude's own Agent/Task tool at launch and on resume; adapters
wash cannot restrict are refused by `workspace_configure` before the member is committed, and
`view=about` `permissions.launch_setting_support` says which providers enforce which setting.

API 3.2 lets a session end a stale workspace. `workspace_end` with `workspace_id` (the full ID or
a unique prefix of at least 8) ends another open workspace whose orchestrator session is not
running in Wash, e.g. one whose reopen failed and that still holds its QA file. The orchestrator
of a workspace, or a session in none, may do this; a member may not, and a workspace whose
orchestrator is running is refused. A QA-file conflict names the holding workspace and this call.
A member's role instructions and initial task are now one first message, with the task under
`## Your assignment (<id>)`; together they must fit the 32 KiB message limit, checked at configure.
Sent as two, the role went out alone and was taken as the go-ahead before the task's "plan first"
arrived. A member launched without a task is told to wait for its assignment.

API 3.3 adds catalogs (renamed from stacks and tiers on 2026-09-25). A catalog
(apps/agentd/be/catalogs.go) is a named, global source of models: an adapter's own list, or
three slots, `frontier`, `coding` and `small`, each an adapter, connection, model, effort and
whether the model's thinking is shown open in the transcript (`show_thinking`), and nothing
else; the launcher starts sessions from them. A workspace takes its `catalog` from
the orchestrator's own session (the catalog it was started from, or its adapter's own list),
and `workspace_configure.catalog` changes it for later launches. A member definition gives
`"model":"coding"` (a slot) or a model id, never a marketing name: the slot is resolved into the
member's launch settings when its key is reserved, so a later catalog edit changes no running
member. A member may name another `catalog` of its own. Explicit `effort` and `configs` sit on
top of the slot's; with no `model` the catalog's default slot (frontier) or the adapter's default
applies. Members never need a model string, which matters because members run on cheap models.
A slot is a model only: a reviewer that must not write says `capability:"reviewer"` beside its
`model`, and only Claude Code enforces that (about.permissions); elsewhere a reviewer is
read-only by instruction. The per-workspace `profiles` map and `default_profile` are gone.

API 4.1 is the first day's feedback from two live workspaces (NVL-AI on 0.16, Redoubt on
0.17.1; the reports are in the repository root as `BUG-REPORT-*.md`), each item below a
named finding there. A member definition takes `override:"<reason>"` beside its `task`, so a
launch on a node whose needs are not done is one call; the same reason records once on the
node however many members start on it (R06). A key whose launch failed takes the changed
fields alone: its committed definition stays and the role template is not put on twice
(R02). `capability:"reviewer"` is refused at configure and preview, before anything commits,
when the adapter this host last ran (adapter memory) is at a version Wash has not verified;
`view=about` `permissions.reviewer_capability_profiles.<provider>` says the installed version
and whether a reviewer launches here; `enforcement:"unverified"` on the member launches the
same tool allowlist on an unverified version, recorded on the member's launch settings and
as `[enforcement unverified]` on its `Reviewed-by` trailer (R01). A resident with an
assignment open takes one more, `queued`: its instruction is held until the open one
resolves, then delivered as the member's next turn; a third is refused, and nothing queues
behind an ephemeral member (R05). A thread opened with `on_behalf_of:"<member>"` answers to
that member; answers and resolutions now reach the thread's creator, assignee, participants
and everyone who has written on it (R04). `member_update {handoff}` by a member sends the
orchestrator a lifecycle message naming the file, so a resident with nothing to complete is
not forgotten (R03). The context warning repeats at each further tenth of the window, and
`plan_get` shows each member's context share beside its activity (R10). `plan_get` detail
lists threads as objects with their `revision`, which transitions need (R07). A member's
first message says where it runs and that paths in messages are absolute or relative to
the project root (R08). The first message is size-checked with its handoff included
(R09). `assignment_update` create with the same `request_id` and a different `body` is a
conflict, not a retry. `caller.catalog` in `about` names the catalog this host serves the
caller from, since a workspace file's model ids are catalog-specific.

API 4.2 makes Wash agnostic to the AI provider: a member's launch settings are advisory,
not mandated. `capability:"reviewer"` launches on every provider. Wash's own host guards
apply everywhere (file writes and terminals refused through its ACP layer, edit/execute
permissions denied, coordination tools scoped); the adapter's own tool allowlist is added
where it has one (Claude Code, OpenCode). The launch records what held on the member as
`applied.enforcement`: `adapter` (verified allowlist plus host guards), `unverified` (the
allowlist on an adapter version Wash has not verified) or `host` (host guards only;
read-only rests on instruction), and a `Reviewed-by` trailer carries `[enforcement <level>]`
when less than `adapter`. `subagents:"deny"` likewise: removed where the adapter takes
session metadata, otherwise the member is instructed, recorded as `applied.subagents`
`denied` or `instructed`. A model id, effort or config value the adapter does not offer no
longer fails the launch: the member runs on the adapter's default and `applied.notes` says
what was not applied (and what the adapter substituted). The configure receipt, in preview
too, carries `advisories` per member key — what this provider, or the adapter version this
host last ran, will not enforce — so a review panel is told before it commits.
`enforcement:"adapter"` on a reviewer is the one way to be refused instead: at configure
and preview where this host has run the provider, else at launch. The 4.1 values
`enforcement:"verified"|"unverified"` are gone; `view=about`
`permissions.reviewer_capability_profiles` now reports per provider the enforcement a
reviewer launched now would record, and `launch_setting_support` is informational.
`member_control configure` on a live member is still exact: a value its adapter does not
take is an error there, since it was asked for and nothing else.

API 4.2 also makes delivery legible (R12, R13). A message carries `dispatched_at` and
`settled_at` beside `created_at`, and a new terminal state `superseded`; `workspace_get team`
shows each member's `mail` watermarks (`queued`, `in_turn`, `oldest_queued_s`,
`last_dispatched_s_ago`, `last_settled_s_ago`), so "in its queue" and "in the turn it is
reasoning in" are different answers. Since 2026-11-27 a row also lists `queue`, the queued
instructions and questions by id, sender and first line (up to 20, R29), and `unreported`,
the assignment a member ended its turn on with no result, waiting set or handoff. That
member is reminded once; if its next turn ends the same way, its assigner gets one
lifecycle message. A result, a waiting set, a handoff or an owner question clears it. `message_send` takes `priority:"checkpoint"` on an
instruction: it leads the recipient's next turn as its one ask and supersedes the sender's
earlier queued instructions to it. `member_control checkpoint` is the safe stop: interrupt
plus that instruction (save, write the handoff, set waiting), with `body` appended; the
handoff lifecycle note (R03) follows. The supervisor's `wedged` and `undelivered` findings
now need two consecutive checks and say since when they held and when the member's last
delivery settled; the lifecycle message says when it was observed. Mail from a member that
has ended is labelled `(…, ended)` in the orchestrator's inbox.

API 4.2 also: `digest` on the workspace (top level and in the workspace file; a duration from
30s to 1h) holds the orchestrator's routine mail — `progress`, `note`, `lifecycle` — for one
turn, or until a result, question, answer or owner decision carries it (R11). Words already on
their way to a member from the same author on the same thread are not sent twice when a QA reply
and a direct answer carry them both (R14). `workspace_get view=message id=…` reads one message
(sender, recipient or orchestrator) or one QA event by id, and a `thread_id` that is really a
message or event id is refused saying so (R15). A model id not in the list the provider's adapter
last reported on this host is an advisory in the configure receipt and a note on the catalog
slot in the launcher, not a failure.

## Managed Git workspaces (API 4.3)

Existing workspaces keep their current directory behaviour. At creation,
`code_repo` opts into one managed code checkout. Set it to `"."` to keep the
orchestrator in the code repository. Set it to a separate code checkout to
record project history in the orchestrator's own Git repository. Paths resolve
from `project_root`. The normal folder approvals apply to the code checkout.

### Create a project or copy an existing plan

Run this once from the Wash source tree, with a new destination directory.

```sh
scripts/wash-workspace-init /work/firmware /work/firmware-project
```

The helper creates a local Git repository and commits a starter
`instructions/workspace.toml`. It copies Wash's `.wash/plan.toml`,
marked QA thread files under `.wash/qa/` and `.wash/{PROJECT,SWARM}.md`
when present. The code checkout stays intact. Review any old
`.wash/workspace.toml` for roles and limits to carry over. Local scratch,
private session data and legacy launch definitions stay behind.

Start the lead in `/work/firmware-project`. Read `instructions/PROJECT.md` and
`instructions/SWARM.md` if present. Call `workspace_configure` with
`{"from":"instructions/workspace.toml"}`. Use `preview:true` to validate first.
The equivalent inline call is

```json
{"workspace":{"name":"Firmware"},"code_repo":"../firmware","target":"main"}
```

`target` defaults to the code checkout's current local branch. Both settings
are fixed for the workspace. Keep the project on its own branch with one
orchestrator. New launch batches re-read role instructions from
`instructions/workspace.toml` unless the call supplies roles. Use `from`
again to reload the other settings. Put launch requests in the call so a new clone can restore its
roster before anyone starts work.

### Launch, review and replace

After adding node `build` with `plan_set`, call `workspace_configure` with

```json
{"members":{"builder":{"name":"Builder","role":"implementer","node":"build","instructions":"Build and commit the change.","lifetime":"resident","task":"Implement the fix."}}}
```

Implementers start from the target tip at configuration or a Git revision
given as `base`. A reviewer uses `role:"reviewer", review_of:"builder"`.
This applies reviewer capability and checks out the last clean recorded
result detached, even if the branch has advanced. A missing or dirty result
blocks launch. Architects work in the project root. Omit `cwd` for all managed
members.

`workspace_get` shows the checkout, base, branch, ports and current ahead/behind
counts. The sidebar header shows the target and, for a separate project,
the last local save or a retry error. While a workspace window is open,
Wash samples each managed checkout every five seconds. The branch or detached
commit, divergence and working changes are separate from the last reported
result. Hover over the live checkout for the full path, branch and commit.

Wash supplies `WASH_MEMBER`, `WASH_WORKTREE_CODE`, `WASH_RUNTIME_DIR`,
`TMPDIR`, `WASH_FIXTURES` and a block of 16 ports starting at `WASH_PORT_BASE`
to the adapter and hosted terminals. Build in the checkout and point test
tools at those directories and ports. The port allocation coordinates Wash
members on this daemon. Other processes can still bind those ports.

Use `member_control` with `action:"resume"` to retry a failed launch.
An untouched failed checkout is removed and can be recreated on the reserved
branch. Restart pauses members. Resume verifies the repository and branch or
detached review commit before launching the adapter.

Have the member write a handoff, then end it. An implementer with tracked or
untracked changes must commit first or be ended explicitly with
`{"action":"end","member_ids":["builder"],"force":true}`. This stages all
non-ignored changes and commits a WIP on the member branch. Reviewers never
commit. Launch a new resident key with the same role and node and
`handoff_from:"builder"`, omitting `task`, `base` and `review_of`. The successor
takes the checkout and any open and queued assignments. Wash keeps unmerged
branches, worktrees and recorded Git refs. Automatic merge and cleanup on
accept belong to step 6.

### Project history and recovery

In a separate project repository Wash owns `state/`. It writes `plan.toml`,
`qa/`, `roster.toml`, `assignments/`, `decisions/`, `handoffs/` and `repos.lock`.
The pin starts at the initial target. Accepting newer revisions is a later
step. The local runtime store remains authoritative for live sessions.
Significant changes coalesce in five-second batches. Workspace end flushes
the batch. Failed commits retry from local state and prevent archival.
Use `git log -- state` to inspect history.

**Commit owner edits with an explicit path.** Wash advances HEAD through a
private index. The owner's index stays at its earlier base, so plain
`git commit` can inadvertently revert Wash's state. For example, after
editing instructions, run

```sh
git add -- instructions
git commit --only -m 'Update project instructions' -- instructions
```

These commits are local. Manage the project remote independently. Recovery
requires the project commit and the relevant code commits in the code
checkout. A project clone alone cannot recover code that only exists in a
lost local worktree. Open a fresh project clone and configure from its
instructions file as above. Inspect `workspace_get` with `view:"state"`.
Previous members are historical definitions without live permissions or
sessions. Explicitly launch successors from their handoffs. A fresh checkout
starts at the recorded clean handoff commit. Mail and transcripts stay local.

## Fourteen workspace tools

| Tool | Responsibility |
| --- | --- |
| `workspace_get` | Compact team view by default (with plan state counts); `view:state` full JSON; `view:about` discovery; `view:qa` the thread index, or one thread's events |
| `workspace_configure` | Atomic setup/patch: catalog, settings, legend, QA directory, plan file, keyed member reservations |
| `workspace_end` | End children/detach sidebar; preserve owning conversation, files and history; refused while nodes are active unless `confirm:true`; `workspace_id` ends a stale workspace |
| `plan_get` | The plan, one line per node; a node's detail |
| `plan_set` | Upsert/delete nodes by id; load a plan file |
| `plan_accept` | Orchestrator only: set a node done; its merge commit trailers and files to stage |
| `member_control` | Orchestrator only: pause/resume/interrupt/end IDs, keys or everyone on a node; `configure` of live settings; per-member outcomes |
| `member_update` | Atomic own status/emoji/waiting, results and QA updates |
| `message_send` | One message or an atomic batch; optional QA opening/thread linkage |
| `inbox_read` | Paginated caller inbox history |
| `message_retry` | Explicit reconciliation/retry of uncertain delivery |
| `assignment_update` | Atomic create/complete/fail batch; every assignment is on a node |
| `decision_request` | Structured questions for the owner, blocking the nodes they name (or else the asker) until answered, optionally recorded in a QA thread |
| `flash_message` | Attributed desktop notification |

`tools/list` supplies full schemas. `workspace_get({"view":"about"})` works before
setup, returns the API/tool list, implemented capabilities, operating instructions,
caller identity/model choices and honest provider/host permission metadata.
It does not create a workspace. Default state includes members, settings, assignments,
plan and QA summaries; transcript bodies are read explicitly with pagination.

## Configuration and retries

```json
{
  "request_id":"package-setup-1",
  "workspace":{"name":"Project","project_root":"/data/project"},
  "catalog":"openai-pro",
  "members":{
    "K5-impl":{"name":"K5 implementer","model":"coding","cwd":"/data/project-worktree","lifetime":"resident","node":"K5","role":"implementer","instructions":"Implement K5. Wait for assignments."},
    "K5-red":{"name":"K5 red","model":"small","effort":"high","cwd":"/data/project-worktree","lifetime":"resident","node":"K5","role":"reviewer","instructions":"Review the package defensively; do not edit. Wait for assignments."}},
  "qa_dir":".wash/qa",
  "plan_file":".wash/plan.toml",
  "legend":"🔴 blocked on the owner; 🧪 in review"
}
```

A member's `node` must already be in the plan (`plan_set` first); a member on no node is
the team's (an Architect). A member's `task` is an assignment on its node, so it needs a
node whose needs are done.

`from` reads the definition from a TOML file, usually `.wash/workspace.toml`: `name`, `code_repo`, `target`,
`max_active`, `max_members`, `catalog`, `qa_dir`, `plan_file`, `legend`, `context_warn`,
`[supervisor]`, `[roles.<role>] instructions` and `[members.<key>]` tables. Fields in the call win, and
members merge by key, so a setup is one call and the definition is not transcribed from a
template into every setup. An unknown key is an error naming it. A role's instructions
are put before the instructions of every new member with that role. `context_warn`
(default 0.6) is the share of its context window at which a member's use is reported to
the orchestrator, with the handoff to make, and again at each further tenth of the window.
At the first crossing Wash also queues the member the checkpoint instruction itself, as
the lead of its next turn (2026-11-27), unless a checkpoint is already on its way. It does
not interrupt the running turn or supersede the orchestrator's queued instructions.

- Omitted fields stay. A member's `model` names a slot of the workspace catalog, or a
  model id that must come from provider choices. An adapter's own list (`anthropic`)
  has no slots: `model:"coding"` on it fails, in preview too, naming the catalogs with
  slots for that adapter.
- A member's `cwd` defaults to `project_root`, and a relative one is inside it; never
  the orchestrator's own folder.
- Members use stable keys; an existing matching definition is reused. Catalog edits
  affect future launches. Changed member definitions or ended keys require explicit
  end/replacement with a new key. No implicit restart or termination. The exception
  is a member whose launch failed before it had a session: its key takes the changed
  fields alone, over its committed definition (same member ID), and it holds no name.
- `plan_file` is where Wash writes the plan (TOML) as it changes; set on a workspace with
  no plan, it resumes the plan the file holds. Wash never overwrites a file it did not
  write. `plan_file:null` stops writing. `legend` says what the orchestrator's emojis and
  states mean; `plan_get` returns it.
- `expected_revision` guards workspace edits (0 may guard initial setup). A conflict
  requires fresh state and reconciliation. QA has separate per-thread revisions.
- `preview:true` validates/stages without writing or launching. It refuses a launch
  setting the provider cannot enforce, and a reviewer on an adapter version this host last
  ran unverified (`enforcement:"unverified"` passes it, recorded); it does not prove
  provider availability beyond that; launch applies mode, then model, then effort
  (Claude Code re-picks the model on a mode change and narrows effort by model).
  A preview returns only ids that already exist: a new workspace's id and new
  members' ids are empty, so address new members by key.
- Configuration and member reservations commit atomically. Processes start afterward,
  with separate `launches` outcomes. Check each; launch failure does not undo config.
  Explicit member_control resume can retry a failed reserved launch.
- `request_id` deduplicates identical configuration, reporting, message, assignment
  and decision requests. Receipts persist with state. Reusing an ID
  with different arguments fails. Preview does not consume a request ID. The config
  receipt is the original commit; launch outcomes reflect current state.
- Bulk store changes either all persist or none do. Process controls return per-member
  outcomes because process side effects cannot be rolled back. Retry uncertain delivery
  only after reconciliation; this is not an exactly-once model-execution guarantee.

Stable member keys/IDs are accepted by message recipients, assignments, QA assignees
and member_control. Keys `conversation`, `plan`, `qa` and `orchestrator` are reserved; the orchestrator is addressed as `orchestrator`. Workspace configuration
is orchestrator-only; CanSpawn grants assignment authority, not config
ownership. All members can communicate. Process control retains existing authority checks.

## The plan

The plan is a graph of nodes. A node: `id`, one-line `title`, `emoji`, `template`
(`milestone`, `package`, `step`, `note`; only how it is drawn, except that a milestone with
no children is a sketch), `parent`, `needs` (node IDs done, or QA thread IDs resolved,
before work on it or anything inside it starts), `body` (at most 2000 bytes; link to
pages), `state` (`todo`, `active`, `reported`, `done`, `failed`, or a short lower-case word
of the orchestrator's own), a per-node `revision`, and `overrides`. At most 500 nodes; ids
unique; parents and needs point at nodes; no cycles; a node cannot need its own ancestor or
descendant.

```json
{"nodes":{
  "M1":{"title":"Plan","template":"milestone","state":"active"},
  "M2":{"title":"Build","template":"milestone","needs":["M1"]},
  "K7":{"title":"Timer split","parent":"M2","needs":["K6"],"body":"docs/plan/m1.md#k7"},
  "OLD":null}}
```

`plan_set` upserts by id: omitted fields stay, `null` deletes (refused while the node has
open assignments, children, members, or is needed). A node may carry `expected_revision`;
an automatic state change on one node does not invalidate an edit to another. A new
`title` on a node that is `reported` or `done` is refused as an id used again for new
work, unless the node carries `update:true` or `expected_revision` (2026-11-27: P6-14
was rewritten in place by an upsert meant for new work). `from`
loads a plan file (`[[node]]` tables), replacing the plan while no work is open. Only the
orchestrator changes started nodes; the Architect (`role:"architect"`) may add and edit
nodes that are `todo` with nothing open, and leave them `todo`.

What Wash enforces: every assignment names a node (its member's by default); creating one
on a node whose needs (its own and its ancestors') are not done is refused unless the call
(or the member definition whose `task` it is) gives `override:"<reason>"`, recorded on the
node with who and when, the same reason once; creating one makes the
node `active`; the last result on it makes it `reported` (`failed` on failure); only the
orchestrator sets `done`, and only with nothing open on the node; `workspace_end` needs
`confirm:true` while nodes are active or reported.

`plan_accept {node, gates:[{command, exit_code}]}` sets the node done and returns its
trailer block for the merge commit, and the plan and thread files to stage with it:

```
Plan-Node: K7
QA: K7-scan, K7-pid-pool
Gates: go test ./... 0
Reviewed-by: Red team: OK, no findings
```

`Reviewed-by` is each reviewer's newest stated verdict on the node (or inside it), with the
checkout it reviewed; failing that, the first line of its latest result. A reviewer states
a verdict as `verdict` on its complete, or renews it later with `member_update {verdict:
{node, text}}` (2026-11-27, WASH-R23). `[enforcement unverified]` follows when the reviewer
was launched with `enforcement:"unverified"`.
Wash never runs git.

Nudges reach the orchestrator once each: every node in a milestone is done; a done
milestone's successor is still a sketch; a node is active with nobody on it (its member
ended with work open). A nudge the orchestrator's own call causes comes back in that call's
result, as `nudges`; any other arrives as a lifecycle message. (Queued, a nudge from the
orchestrator's own call reached it only after the turn in which it had already moved on.)

`plan_get` returns one line per node in tree order (`id · state · title · needs … · on:
Member (activity · context 45%)`), the legend and the revision; `node` or `detail:true` adds
bodies, assignments and threads (`id`, `state`, `title`, `assignee`, `revision`; the node's
own `revision` is in the node). The orchestrator answers status questions from it, and
reads the revisions a `plan_set` edit or a QA transition needs there.

## Resident package workflow

Pair each implementation worker with its own reviewer. In managed mode,
`review_of` pins a detached checkout. After a fix, launch a fresh review
against the new result. The orchestrator integrates reviewed work.

**One resident Functional QA worker tests the integrated result for the
whole team.** Give it a verification node and the user journeys to exercise.
This is a staffing convention. Use an ordinary member with test execution
permissions. The `qa` key is reserved for question threads.

For example, once `verify` exists, substitute the integrated commit for
`<sha>` and call `workspace_configure` in a managed workspace.

```json
{"members":{"functional-qa":{
  "name":"Functional QA","lifetime":"resident","node":"verify","base":"<sha>",
  "instructions":"Test the assigned revision in a clean checkout. Report PASS, FAIL or BLOCKED with the actual commit, checks, evidence and gaps. Give reproduction steps for failures. Leave product fixes to the implementer.",
  "task":"Verify <sha>. Exercise Save As during a remount and confirm the document and subsequent edits survive."
}}}
```

Send failures to the responsible worker for correction and review. Use
`assignment_update` to give the same QA worker the next integrated commit.
Have it fast-forward its clean QA branch, verify HEAD and rerun the affected
journeys. If it cannot reach the requested revision safely, report BLOCKED.
Keep QA through the last retest before entering `phase:"closing"`. Use its
assignment result as milestone evidence. Wash records the checkout identity.
The QA worker reports the checks and outcome. No runtime rule enforces this.

Residents wait between assignments without consuming model turns. Ephemeral
members retire after their assignment and turn finish. End package members
with `member_control` when their work is complete.

`assignment_update {updates, wait:{reason}}` creates assignments and sets the caller
waiting on exactly those as one set, in the same call. On `create`, `text` is the one-line
title the plan and the sidebar show and `body` the instructions to work from; the assignee
receives both. A member does one assignment at a time; a resident with one open takes one
more, `queued`, whose instruction waits until the open one resolves and then goes out as the
member's next turn (so a checkpoint reported as progress can be followed by the next step
on the plan); a third is refused, and an ephemeral member takes none behind its own. On
`complete`/`fail`, `body` is the result. `member_update {handoff}` writes the
caller's handoff to `.wash/local/handoffs/<key>.md` (`.wash/local` keeps itself out of git)
and sends the orchestrator a lifecycle message naming the file, so a resident with nothing
to complete is not left idle unnoticed. Later writes keep the same file current and are
silent unless the member's context window is past `context_warn`, so a handoff kept at every
commit boundary is not a stream of "end it" notes; a member launched with `handoff_from:"<key>"` reads
it in its first message, which is size-checked with the handoff included. A hung member
cannot write its own, so `handoff_file:"<path>"` launches from a file the orchestrator wrote
instead (inside the project, at most 32 KiB; not with `handoff_from`). A member whose
turn ends with its assignment active, no report and no waiting set is reminded once.

`member_update` can complete assignments, update status and set
`waiting:{reason,...}` together. `waiting.until_assignments` lists assignments the caller
created: their results are held and delivered together, in one turn, once the last one
completes or fails, so a review round wakes the orchestrator once rather than once per
reviewer. A complete/fail result may `cc` members, who get a non-waking progress copy; a
reviewer cc's the implementer so findings need not be retyped. Every inbox turn carries its
messages as one JSON array. A queued assignment instruction whose assignment the assignee
already resolved (it read the task early with inbox_read) is dropped, not re-delivered. Only
that assignment's own handover is: a later instruction naming the same assignment is a new ask
about finished work and still wakes its member. Waiting returns immediately with an instruction to end
the turn; actionable messages wake the member in a later turn. Never poll. Acknowledgment
is not completion. question/answer/instruction wake; progress records without waking.

## The supervisor

Every other nudge fires on an event; the supervisor notices that time passed and nothing
happened (`workspace_supervisor.go`). It is plain code on the workspace loop, checking every
5 s what Wash already holds: each member's turn, open tools, questions, background tasks,
when it last heard from the agent, and whether its adapter's process tree used CPU since the
last check. It never prompts a member; it sends the orchestrator one waking `lifecycle`
message listing what it found:

| Finding | When |
|---|---|
| `wedged` | a member in a turn with nothing from it for `quiet` (default 5m): no output, no open tool, no question, no busy process. A model composing a long answer sends nothing, so this is set well past any ordinary turn. Reported at once, whatever the rest of the team is doing |
| `stopped` | an open assignment on a member that is paused, failed, ended, or has no session |
| `idle with work` | a member idle for `idle` (default 1m) with an active assignment, no report and no waiting set |
| `undelivered` | mail queued for `quiet` that dispatch would send now, for a member whose session would take the turn. Mail held on purpose — behind the agent's own turn, an unresolved waiting set, an open owner question, or a second ask cut to the next turn — is not this |
| `reported`, `failed`, `ready`, `waiting` | the whole team idle for `idle` with the plan unfinished: reported nodes to accept, failed nodes with nobody on them, leaf nodes whose needs are met with nobody on them, and who is waiting on what. Not while a question waits on the owner |

The same findings are sent again after `repeat` (default 5m), doubling; a finding that goes
away and comes back is sent at once. After `max_prompts` (default 3) the owner gets a flash
instead, and then nothing more until something changes. A wedged orchestrator is told to
the owner directly. `supervisor:{off, quiet, idle, repeat, max_prompts}` in
`workspace_configure` (or `[supervisor]` in `workspace.toml`) replaces the whole setting;
durations are 10s to 24h.

## QA: one file per thread

Wash owns durable QA threads and writes each to its own Markdown file. The sidebar
shows open threads, blocking state and next responder; selecting one opens the main-panel
Questions tab at its heading. Configure `qa_dir` at setup (`".wash/qa"`, relative to the
project root; created if missing). Each thread is `<qa_dir>/<thread>.md`: a marker line
naming the thread, a checkpoint (the thread as one line of JSON, second in the file so
`tail` reads only events), and the thread as Markdown (every event with its ID and time).
`view=qa thread_id` takes `last:N` for the newest events without knowing an event id.
Wash skips unchanged files. If a checkout removes the QA directory, the next sync
recreates it and restores threads held in the workspace store. These files can appear
as untracked on the new branch. Archived threads with only a header in the store
still depend on their original files.
Paths under the home directory and the project root are written as `~` and `.`. No agent
edits those files or commits per reply.

A thread body, reply, evidence or thread message is at most 2000 bytes: the thread holds
the pointer, a file under version control holds the detail. (DOC1's single QA file reached
2 MB because whole plans and review reports went into thread bodies.)

Set on a new workspace, `qa_dir` resumes the threads found there, without the old backend
store: open threads come back whole and are assigned to the new orchestrator, who assigns
the current team; resolved threads come back as headers only (title, state, decision
references, evidence), marked `resumed` because their evidence is about the earlier code,
and their events stay in their files until `view=qa thread_id` reads them or a reopen loads
them. Pending owner decisions are asked again. The receipt's `qa_resumed: {open: [ids],
resolved: n}` says which threads came back open, so stale ones get triaged rather than
carried forward; `plan_get` lists open threads on no node of the current plan as
`threads_on_no_node`. Other Markdown in the directory is ignored and
never overwritten; a damaged Wash file stops the configuration, naming the file, and nothing
changes. Symlinks are not written through. Another active workspace's directory is refused,
naming it; an ended workspace's directory is taken over. `tools/qa-split` converts an API 3
single-file QA document into thread files, once.

`qa_dir:null` detaches output without deleting history or files. Configuration preview
never writes. The backend remains authoritative: a failed write does not undo a committed
QA update. Read `qa_document_status` (saved/pending/error, with the directory as its path)
in tool results or the Questions tab; the service retries failures, also after teardown,
and rewrites a file removed behind its back.

Open and deliver atomically:

```json
{"request_id":"q-open","recipient":"architect","type":"question","body":"Which approved bound applies?","qa":{"action":"open","id":"K5-clock","node":"K5","title":"Clock bound","blocking":true}}
```

Use `thread_id` on later messages and `reply_to` for correlation. Wash supplies event IDs,
author and timestamp. QA updates through `member_update.qa_updates` support:

| Action | Requirement |
| --- | --- |
| open | Unique id, node (a plan node), title, body, active assignee (message_send defaults recipient); `on_behalf_of` names the member whose question it is |
| reply | Body; append without revision guard |
| assign | expected_revision, next assignee |
| block | expected_revision; marks blocking |
| resolve | expected_revision, evidence; only the orchestrator, or a reviewer on the thread's node (or a node it sits inside) |
| reopen | expected_revision, reason in body; the thread returns to the orchestrator until reassigned |

Transitions also accept decision_refs and blocking where applicable. Only the creator,
assignee, orchestrator or a reviewer on the thread's node may transition; resolution is
stricter: the orchestrator, or a reviewer on the thread's node. A reviewer on no node is
not that reviewer for any thread. A thread's ID can be a node's need: the node waits for
it to be resolved.
There is no delete/edit-history operation. A resolved thread must be reopened before replies.
A thread resumed from a QA directory is the new orchestrator's. A resolved one is marked
`resumed` (its view says "Resolved in an earlier workspace"): its evidence is about the earlier
code, so reopen any the current code may contradict.
A reply or a resolution through `qa_updates`, and an `answer` sent on a thread, reach the
thread's audience (other than the author and the message's recipient) as an `answer`, which
wakes them: a member blocked on a thread wakes when it is answered, whoever the answer was
addressed to. The audience is the thread's creator and assignee, the member it was opened
`on_behalf_of` (the usual case when the orchestrator frames an implementer's question for the
Architect), and everyone who has written on it; the file's header names the participants.
An `assign` sends the new assignee a question naming the thread.

`decision_request {title?, questions:[{id?, question, header?, options?:[{label,
description?}], multi?, recommended?}], thread_id?, blocks?}` asks the owner up to ten questions;
each takes the owner's own words too, and any may be skipped. The call returns at once and
tells the asker to end its turn: the question blocks it, so nothing else is delivered to it
until the owner answers, and the answers lead its next turn (`decision_response`, with the
answers rendered question by question). The owner answers in the panel pinned above the
asker's composer, in its workspace tab (the sidebar's "Needs you" and the Plan tab's node
point there; the tab and the node carry a dot). Asked on `thread_id`, the questions and the
answers are both thread events, word for word, and the thread is awaiting-owner until then.
An answer does not resolve QA. Ask the owner this way, never with questions in prose.
`blocks` (2026-11-27, owner decision D13) names the plan nodes that wait for the answer
instead: they cannot start (the needs check lists "the owner's decision <id>") or be
accepted until it is answered, the asker is not held, and the answer still wakes it. The
orchestrator is never held by its own question, with or without `blocks`.
When a member asks, the orchestrator gets a `note` ("<member> asked the owner and waits
for the answer: …"). A note wakes nobody busy: it goes out with the next turn something
else starts. It does wake an orchestrator idle in a plain wait (`waiting` without
`until_assignments`), which would otherwise never hear; a waiting set keeps its one wake-up. The Architect writes
formal project decisions/specifications, links them through decision_refs and routes the
implementation back. Package reviewers verify evidence before closure. Project acceptance
policy requires no unresolved blocking QA; Wash does not infer whether a git merge satisfies it.

`workspace_get({"view":"qa"})` returns the index: one row per thread (id, node, title,
state, assignee, revision); `node` filters it (to the node and inside it). `thread_id` selects a thread's events,
paginated with after/limit. General state and reporting receipts omit QA event bodies.
Limits: 500 threads/workspace, 1,000 events/thread, 2000 bytes per body/evidence, 100
items/batch; idempotency storage is capped at 10,000 retained receipts. Commit the thread
files with ordinary project tools at acceptance; there is no automatic Git commit.

## Persistence and approval boundary

Browser refresh reconnects to server-owned state; child sessions keep running. Backend
restart retains QA, inboxes and receipts but pauses recovered members for deliberate resume.
Uncertain delivery remains explicit. Tabs/drafts are local and not restored. Teardown retains
backend history, attempts the final QA save and returns qa_document_status. Failed exports continue retrying after teardown and backend restart, and show a desktop error.
`workspace_get` selects the current attached workspace and has no archive selector.

Member transcript tabs expose pending approval controls through the existing human answer
route. Bulk tools reduce permission round trips; they do not change permission authority.
Reviewer role instructions and adapter mode names do not enforce a filesystem sandbox.
Set `capability:"reviewer"` in a member definition for the explicit restricted launch, for
example:

```json
{"members":{"K5-red":{"name":"K5 red","model":"coding","capability":"reviewer","lifetime":"resident","instructions":"…"}}}
```

This currently requires verified `@agentclientprotocol/claude-agent-acp` 0.81.1 or 0.81.2
(`reviewerVerifiedVersions` in `apps/agentd/be/workspace_capability.go`, with the points
checked in its comment). Codex and Gemini are refused at configure. An unverified version is
refused at configure too, once this host has run the adapter and remembers its version;
`enforcement:"unverified"` on the member launches the same allowlist anyway, recorded on the
member and in its `Reviewed-by` trailer, so the merge record shows which reviews rest on
enforcement and which on the owner's say-so. Inspect
about.permissions.reviewer_capability_profiles (`installed_version`, `available`) before
choosing a provider. Codex's `read-only` adapter mode uses workspaceWrite and cannot satisfy
this contract.

The Claude reviewer uses its provider tool allowlist (Read/Glob/Grep), disables ordinary
settings/hooks and unrelated MCP servers, and refuses write/terminal callbacks in Wash.
Only scoped coordination tools are approved automatically; explicit host policy denies
still win. Workspace configuration, lifecycle control and spawning are unavailable.
These are provider tool restrictions, not an OS sandbox or a claim about trusted managed
hooks. Restrictions are immutable for a session and reapplied on resume; model/effort
remain configurable. No broad auto-approval or role-prompt enforcement is substituted.

Wash's own `wash_workspace` coordination calls never ask the human, for any member: the
bridge derives the caller from session credentials and enforces every role limit itself.
Explicit host policy denies still win. Anything else a member does follows the host policy,
then workspace-scoped rules, then the member's auto-approval, then the human.

A member's approval defaults to its launcher's (2026-09-25): a member with no
`approval` of its own is launched auto-approved exactly when the session launching it is,
and follows the orchestrator's later yolo toggles, each change narrated in the member's
transcript. So yolo on the orchestrator is yolo for the workspace. `approval:"ask"` opts a
member out; `approval:"auto"` launches it auto-approved regardless, which is a grant, so
only a session that is itself auto-approved can configure one: children stay within the
launcher's authority. Neither applies to `capability:"reviewer"`, which never inherits and
cannot be combined with `auto`. A member's auto-approval, set at launch or by the human's
toggle on its tab, is kept on the member record, restored when a restart's paused member is
resumed, and ends with the workspace.

The sidebar's Needs you section shows pending approvals across all members, owner
questions and QA save errors before plan/team navigation. Approval links open the correct
member tab, where existing human controls answer the request.

## Injected instructions

`internal/workspacemcp/about.go` owns what agents are told, by role. The server
instructions sit in every hosted session's system prompt on every turn, and most sessions
never lead a team, so they are a few lines (about 430 bytes): an orchestrator's say a team
exists and to read `workspace_get {"view":"about"}` when the owner wants one; a member's say
how a member works. `about` then leads with a numbered guide for the caller's role, then the
rules everyone keeps, then the caller, and (for an orchestrator) the reference for setting up
and the permissions detail. A member's first message is its role instructions, "How you work"
(the same member guide, numbered, with its key and node), and its initial task (or, without
one, an instruction to wait for it); every inbox turn has a server-authored identity prefix
and serialized attributed message.
Children have fresh provider context, not the parent's transcript or launcher default prompt.
See [Redoubt's complete operating example](examples/redoubt-workspace.md).
