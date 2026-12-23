# Exploring relationships

Select an entry point or search hit, then choose **Relationships**. A hit
starts at its file. A definition starts at that symbol. Use the overview for
repository coverage and syntax diagnostics.

- Click a node to inspect it. Double-click it or press Shift+Enter to center
  the graph there. Back and Forward return to previous centers.
- Click a line or its label to inspect the underlying source. For repeated
  calls, use the numbered evidence buttons to move between sites.
- Right-click a node to expand its neighborhood, center it, open the target
  or show the containing folder in Files. Click a folder group to unfold it.
- Drag the background to pan, scroll to zoom, or choose Fit. Escape dismisses
  the evidence strip or clears the inspector. Drag the divider for more room.
- List shows individual relationships grouped by direction and kind. Sort by
  name, path or confidence. Graph combines repeated connections and groups
  dense columns by directory. Both views use the same filters.

Blue arrows show confirmed syntax. Dashed amber arrows show inferences,
including Go calls. These never imply verified runtime execution. Unresolved
references and external dependencies are off by default. Filters apply to
the loaded neighborhood, with direction relative to the nearest endpoint
to the center. Disconnected nodes stay hidden.

Depth starts at one hop. Choose two or three for a wider query. The service
returns up to 250 edges per page and the view marks partial results. Use
**More results** to extend the graph at the same index revision. An explicit
refresh is needed to recompute links in older indexes, including the Go
correction for false calls to init. After a refresh, select the symbol again
from the updated overview or search results if its ID changed.
