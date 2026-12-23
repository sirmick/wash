# Edit-style first pass

Open a folder through File → Open folder (Ctrl+O) or the folder strip. An existing
index loads automatically; otherwise Index folder starts the explicit scan.
Overview, Search, Relationships, History and Log use Wash's shared document tabs.
File contains Refresh, Verify and native folder navigation. The inspector appears
only when selected and uses a resizable split. The bottom strip is the shared
StatusBar. No query or ranking semantics live in the frontend.

Log uses the shared Terminal component in external-I/O, read-only mode. There is
no shell or PTY. Scan progress travels as correlated structured worker frames into
the existing job snapshot; ordinary job polling displays coalesced phase/file
counts. Errors and bounded result diagnostics are included. Raw protocol stdout
is never displayed; arbitrary worker stderr is not streamed. Text control codes
are stripped before terminal output. The window retains at most 1,000 entries,
with the last 100 restored from window state. Rejoining a job recovers its latest
progress/outcome, not a fabricated full process transcript.

The standalone scanner uses Git's standard ignore rules and prunes ignored trees.
The owner's Wash tree scanned successfully: 2,671 eligible paths in about ten
seconds, rather than walking roughly 793,000 files including runtime databases.
Ignored files are outside the inventory denominator; explicit exclusion metadata
continues to describe eligible files only.

Validation: core scanner/engine/worker/protocol race tests; actual-worker service
and UI bridge race tests; 18 frontend tests and typecheck; real isolated browser
folder picker → index → Terminal log → overview/search/Inspect/relationships →
native Edit caret. Evidence in `/tmp/wash-source-first-pass` and browser screenshots
under `/tmp/wash-sourcegraph-ui-preview/results`. The first browser run exposed a
container width collapse; it was corrected before the passing run. This is a new
first-pass iteration after M2 acceptance, not a retroactive extension of M2 QA.
