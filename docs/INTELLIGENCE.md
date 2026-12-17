# Intelligence and Commander on the 2D desktop

## Getting started

1. Launch **Commander** from Apps. Its Summary, Activity and Window titles
   tabs work in a normal floating window. An empty report needs no provider.
2. Under **Window titles**, right-click a window or use its ellipsis and choose **Edit title and project…**. Enter an existing project name
   to join it or type a new one. A pinned label wins over future inference.
   Clearing the title returns to automatic naming. A local taskbar button
   also has **Rename taskbar entry** in its context menu.
3. In **Settings → Intelligence → Providers**, choose the default for new
   interactive agents and a separate background catalog. An empty background
   catalog delegates to the existing one-shot connection selector, which
   defaults to Off. Agents → Setup continues to own catalogs, keys and
   advanced launch options. Both apps use the same interactive launch default.
4. Review **Privacy & data** before sending anything. On a fresh install,
   remote processing and automatic work are both off. **File → Inspect inputs…**
   shows the first batch locally. **File → Refresh briefs** reads current eligible
   windows again, including later batches, even in manual mode. Both use
   the same source filters. An individual project can be excluded.
5. Enable automatic briefs under **Commander** if desired. Check the
   **Usage** tab for service counters, request budget and provider errors.

Windows linked through [Places](PLACES.md) appear together immediately,
even before the first brief. Each app reports its own group ID. Commander
uses the Agent’s project for linked windows, including Files when the
folder is empty. A manual assignment on a companion stays in place. A
group without a project appears as **Linked** until you assign one or a
brief identifies it. Unrelated windows can still share a project by name.

These features don't move windows, change Places associations or require a
local model. Each Commander window manages the router that hosts it. The
existing 2D window manager owns focus, restoration and viewport changes.

## How it runs

The background service remains `com.wash.commander`. The single-instance
Commander window keeps the `com.wash.session-summary` ID and binary, so
existing launchers and packaging still work. Installations without the
service retain the explicit [Session Summary](SESSION_SUMMARY.md) action,
which has its own broader capture policy.

ACP jobs go to `agentd`. It resolves the catalog, adapter, connection and
model using the launcher implementation. Each job gets a fresh temporary
directory and a new session with no injected MCP servers or Wash file,
terminal or approval capabilities. A tool call or permission request aborts
the job. No session appears in the interactive roster, receives a steering
message or contributes to coding transcripts. A trusted adapter can still
have its own built-in tools, local configuration, storage and network access.
The temporary working directory is **not an OS sandbox**. Use a trusted
provider. ACP and CLI jobs require remote consent even when their executable
is local. A loopback HTTP endpoint may itself forward data elsewhere.

Automatic checks run every five minutes by default, back off to four times
that interval when idle, and wake early after two completed agent turns.
The local desktop sends only the journal event sequence to wake the service.
Multiple browsers observing the same turn count once. No attached shell,
no eligible changes or no permitted provider means no inference request.
The service runs one batch at a time. The default budget is 40 requests
per hour from the first request, including manual refreshes and repair calls.
Counters reset when the service restarts. Reported tokens cover providers
that supply them. ACP usage is not billed or estimated by Wash.

Commander reads bounded excerpts. Agent windows contribute up to eight recent
user and assistant messages within 8 KiB, using transcript epoch and revision
to catch edits to an existing row. Files exports only the displayed directory, including on first open and
in empty folders. Selecting a file in that directory does not change its
observation. Commander discards Files saved-state fallbacks because their
path can name a selection. Editor contributes path metadata.
A terminal contributes a redacted output tail. Other eligible apps contribute
their export, PTY tail or selected state metadata. The router still determines
eligibility. Redaction is best effort. A prior brief and project label can
accompany the next observation. The model may suggest a project name and
taskbar label alongside a per-window brief. Related windows are grouped by
project name. User assignments are retained until changed or cleared.
The journal keeps events and generated briefs, never a second raw transcript.
The UI separates reported events from model-generated conclusions.

## Storage and lifetime

- `agents.json` retains the interactive launch choice and permissions.
- `inference.json` retains one-shot connections and their credentials.
- `commander.json` stores schedule, source filters, budget, remote consent,
  taskbar preference and optional background catalog/model.
- `commander-projects.json` stores named project definitions and exclusions.
  Empty projects can be removed. All four files live under the Wash user
  configuration directory (`$XDG_CONFIG_HOME/wash` or `~/.config/wash`).
- Live membership, pins and latest per-window briefs survive browser
  reconnects while the same Commander service and windows remain alive.
  They are deliberately not restored from a reused router instance number.
  If a window is recreated, recheck exclusions before resuming automation.
  The activity journal has its own retention and clear controls.

Captions remain app-owned. The shell uses per-origin title hints from
hostgw. Without inference it can still display file and folder basenames,
and distinguish duplicate Agent, Terminal, Editor and Files labels by window
number. Privileged windows keep their native captions.

## Verification and follow-up

`e2e/tests/intelligence.spec.ts` drives a real Wash session and a deterministic
local ACP executable. The Commander and Session Summary suites cover HTTP
inference, budget gating, observation and the legacy fallback. For live
validation use an explicitly selected trusted adapter with a disposable
project. Check returned model/effort options and elapsed time before
enabling automatic work. Richer cross-window rollups, restoration across
router restarts, generated artwork and spatial presentation remain separate
work.
