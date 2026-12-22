# Source graph — interaction study 01

Open [source-graph.html](source-graph.html) in a browser for the clickable mock. It is a self-contained HTML/CSS/JavaScript file with no external assets, network requests or runtime dependencies. Static screenshots are linked below. Wash's sandboxed HTML preview strips JavaScript, so use a browser for interaction; the screenshots are suitable for a static review.

All graph data and state transitions are illustrative. No files are indexed, no Git operations run and no inference model is called. File/function examples are drawn from the repositories, but the diagram is not an extracted or validated call graph.

**Accepted direction:** indexing on the source machine; lean dependencies and reasonable scaling rather than a fixed RAM budget; system Git assumed; HEAD-rooted history loaded and accumulated on demand; refresh only when requested; optional architecture explanation kept separate from facts; dedicated Source graph app with close CLI/MCP parity.

## Screens and review routes

| Screen | Review focus |
|---|---|
| [Overview](01-overview.png) | At-a-glance purpose, languages, entry points, reading route and component map |
| [Graph](02-graph.png) | Focus a component, select a node, inspect relationships, choose edge types and candidate links |
| [Search](03-search.png) | Search symbols/files/docs, inspect a result and continue into its graph |
| [History before loading](04-history-empty.png) | Explicit on-demand action; current source remains useful without historical materialization |
| [History with symbol links](05-history.png) | Commit → changed files → definitions, with separate symbol-history expansion |
| [Architecture explanation](06-explanation.png) | Short cited narrative and investigation starting points; visibly separate from graph facts |
| [CLI/MCP equivalent](07-interface.png) | Current view/query expressed as a command and a structured request |
| [Initial build](08-build.png) | Select a folder and explicitly build its index |

Try these paths:

1. Overview → main entry → Related → select a graph node.
2. Graph → Focus agent service → select acpMCPServers → inspect the CLI/MCP equivalent.
3. Search for `MCP` → select a result → Related.
4. History → Load recent history → Load symbol history → select a changed definition.
5. Overview → Explain architecture → Generate explanation → Refresh. The explanation is then marked as predating the refreshed snapshot.
6. Select Redoubt → Build index → inspect its custom kernel entry rather than a conventional main.

The earlier interaction mock includes lightweight menu and Open-in-Edit dialogs. The later API-only constraint below supersedes the editor-launch action; production source inspection must use Inspect. Fit is a placeholder action; graph pan/zoom, actual folder access, query execution and app launching are not implemented. Keyboard: Ctrl/Cmd-K focuses search, Enter searches, Escape closes a dialog, Enter selects a focused graph node.

## Operation map

These names are proposed interface contracts, not existing implemented commands. A view can compose several operations (for example, graph plus selection inspector), but each individual operation has a direct equivalent.

| App action | CLI | MCP |
|---|---|---|
| Repository overview | `codeindex overview --root …` | `source_overview` |
| Inspect a node | `codeindex inspect ID --root …` | `source_inspect` |
| Open a file/directory in Wash | `codeindex open ID --root …` | `source_open` |
| Expand relationships | `codeindex related ID --root …` | `source_related` |
| Search | `codeindex search QUERY --root …` | `source_search` |
| Load history | `codeindex history --root …` | `source_history` |
| Explain architecture | `codeindex explain --root …` | `source_explain` |
| Check status/coverage | `codeindex status --root …` | `source_status` |
| Build or refresh | `codeindex scan FOLDER` | `source_scan` |

Inspect is a general node operation: file, symbol, component, target or commit. Name lookup belongs to Search; this avoids presenting two competing ways to inspect a selected symbol. IDs displayed in the mock are readable stand-ins, not the final canonical-ID format.

Scan changes index state, and Explain invokes inference; neither should be included automatically in a read-only reviewer tool surface. Source inspection uses the same Inspect request for people and agents. The owner subsequently requested native navigation: the shared Open operation opens directories in Wash Files and files in Edit/Image or their registered app. Graph selection inspects; path links or Open perform that operation. The mock editor dialog is a placeholder for this broader action, not a human-only API exemption.

The terminal button in the toolbar describes the active view and its filters. The corresponding button in the inspector describes the selected node. Generated explanations retain snapshot provenance and become stale when their supporting source changes. The mock conservatively marks them stale after any refresh to make that state discussable.

## Accepted layout and simplicity constraint

The owner accepted the overall mock and emphasized keeping it simple and mirroring the MCP/CLI API. The defaults below stand; detailed styling can follow Wash's shared components during implementation. All three interfaces call the same typed operations and share result/error semantics. Every meaningful UI action must have a clean MCP API; features without an agent use case are omitted. No frontend-only ranking, resolution, refresh or enrichment behavior.

- Three persistent areas: repository/navigation, primary graph or result view, selection inspector.
- Overview is the default landing page. It exposes starting points before asking the user to navigate a graph.
- Component-level map first; expand toward files and symbols. Avoid dumping the entire KG into one dense diagram.
- Edge labels are always visible. Candidate relationships require an explicit toggle.
- Refresh reports the last check; it never implies background monitoring.
- History and explanation are explicit enrichment operations, not hidden startup work.
- The UI has no model/chat composer as its primary surface. An explanation is a bounded optional operation, with citations and next steps.
- Wash tokens inform the surfaces, spacing, typography and colors. Production would use shared Wash components and theme tokens rather than duplicate this stylesheet.

Implement this layout without expanding it into a general dashboard or chat product. Validate API parity before adding visual refinements. Overview remains the landing page, the inspector stays visible on desktop, and the graph starts at component level. History starts at project scope; a selection can supply an explicit filter through the same history operation.

The index revision label identifies the currently published data; it is not a retained-snapshot browser. Older code is investigated by checking out that Git revision separately and building a fresh index. Retained working-tree snapshots and historical symbol graphs are out of first-release scope. The earlier screenshot containing “Load symbol history” is superseded by this scope decision.
