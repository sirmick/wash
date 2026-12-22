# System Git history provider

`history.New() *history.Provider` implements `model.HistoryProvider`:

```go
provider := history.New()
batch, err := provider.Collect(ctx, model.HistoryCollectRequest{
    Root: absoluteCheckoutPath,
    Mode: model.HistoryReplace,
    MaxCommits: 100,
})
// Only on nil error: pass batch to the authorized Store.PublishHistory boundary.
blob, err := provider.ReadBlob(ctx, model.BlobRequest{
    Root: absoluteCheckoutPath, ObjectID: exactBlobID,
    StartByte: 0, MaxBytes: 16384,
})
```

No SQLite, network fetch, checkout mutation, historical symbol extraction, or
retained snapshots. Git subprocesses disable replacement objects, grafts, external
diff, textconv, renames, global config, lazy fetching and transport protocols.
Inherited `GIT_*` environment overrides are removed. Repository-local object
alternates remain supported. Context cancellation kills subprocesses.

Empty Refs selects HEAD; names must be HEAD or fully qualified valid Git refs.
Each name is resolved to an exact commit before traversal (annotated tags peel to
commits). Ref capture is sequential, not an atomic multi-ref filesystem snapshot.
Policy defaults to and currently supports only `reachable-v1`. Mode is required.
Merge requires matching BaseRefs names and verified fast-forward tips; storage
must independently verify ancestry against its cached immutable records. Cached
tips and their ancestors are omitted from delta output. Replacement walks the
whole selected scope within declared MaxCommits, ignoring BaseRefs as a frontier.

Raw commit objects retain identity/message bytes and ordered parent IDs. Each
included commit has all parent-relative raw changes, including mode changes,
symlinks and gitlinks; root commits compare to empty tree with ordinal -1. Rename
recognition is deliberately disabled (delete/add). Gitlink IDs are commit objects,
so ReadBlob rejects them as non-blobs. Paths are NUL-framed. Git forbids newline
refs; those are rejected, while invalid UTF-8 ref names remain exact.

Returned commits have deterministic child-before-parent order, object-ID ties;
changes use commit order, parent ordinal, raw path. Reaching a cache frontier,
limit, shallow repository or missing object prevents a completeness claim.
Missing parent objects prevent a complete diff: that boundary commit is omitted,
and both it and unavailable parents appear in MissingObjects. Available records
above that boundary remain useful. TraversalComplete is true for declared bounds
and explicit missing boundaries. Cancellation, I/O and resource failures return
an error and a zero batch. Missing trees required for diffs are an I/O error.

Collection caps each Git command output at 64 MiB, individual commit objects at
16 MiB, and cumulative raw commit/diff input at 256 MiB. Exceeding a cap returns
resource_exhausted, never a publishable prefix. Struct and traversal overhead are
additional. MaxCommits=0 removes the declared commit-count bound, not operational
caps. Cached-ancestry detection launches merge-base per candidate/base tip;
large multi-ref deltas can be expensive. No claim of constant collection memory.

ReadBlob verifies exact object type via persistent batch framing. It streams the
full object to a private 0600 temporary file while computing SHA-256, then derives
zero-based byte/line/byte-column coordinates and reads the bounded window. The
temporary file is deleted before return; disk usage and I/O scale with full blob
size, memory does not. Context chooses the containing line and neighboring lines;
limits remove preceding context first, then trim the anchored window. EOF returns
an empty excerpt. Current files are never read as fallback. Authorization against
a retained Change belongs to the calling core/storage boundary.

## Validation evidence

Executed on Linux amd64 with the installed system Git and Go toolchain:

```
cd "$WASH_WORKTREE_CODE/codeindex"
GOCACHE="$WASH_RUNTIME_DIR/go-cache" \
HISTORY_CORPUS_ROOT=/home/mcloonan/wash/tmp/source-graph-corpus \
go test -race -v ./history
```

Generated fixtures check root/deleted files, invalid UTF-8/newline paths, invalid
UTF-8 refs and rejected newline refs, raw identity/message bytes, incremental
fast-forward delta, rewrite rejection/replacement, two ordered merge parents,
bounded traversal, missing shallow ancestors, pre-cancellation and in-flight
cancellation, resource-limit failure with zero batch, exact blob types/missing
objects/offset validation, SHA-256, context trimming and UTF-8/CRLF coordinates.

Opt-in TestPinnedWindows clones only local object stores into temporary bare
fixtures and checks exact parent, path set and every resulting blob against Git:

* Wash `68a27dd1a71f00d4f192689ad9b5ef76c9e26004` →
  `a9c2fd4ddf08a39b4406f38f59d0da512c952ebc`: 4 paths.
* Redoubt `f977dd51414f839e1e8cc733d8fa00cfb2abf4b0` →
  `fffbbe4918d875d1bc1f8cbffbd508a1c6cc46aa`: 7 paths.

No writes to corpus/source checkouts. No store publication integration or native
ARM64/RISC-V execution is claimed. Default tests skip pinned checks unless
HISTORY_CORPUS_ROOT is supplied. Disk-full injection and multi-gigabyte blob resource measurements are not
covered by these tests.

## Output-cap review correction

The original embedded bytes.Buffer exposed ReadFrom, allowing os/exec's io.Copy
to bypass the Write guard. The buffer is now a named field. Write checks remaining
capacity before buffering, and records its resource error so a child's failed
exit/SIGPIPE cannot replace it with io_failure. Cancellation retains precedence.
Commit-object headers and diff stdout are also checked against the remaining
aggregate input budget before buffering, instead of checking aggregate size only
after the complete subprocess output has been allocated.

Additional lasting tests use small internal limits (no global mutable settings):
real-Git command and aggregate overflows after collecting a small child commit
return resource_exhausted and an entirely zero batch; exact-cap output preserves
framing; one-byte overflow fails; a subprocess with excess output and nonzero exit
preserves resource classification. TestSHA256Repository verifies full 64-hex
commit/blob identities, root collection, exact source and content digest.

The complete race-enabled command above passes all 9 top-level tests, including
both pinned windows. The independent review's unchanged 18,000-entry / 4,000-byte
name fixture was also rerun using its probe program:

```
GOCACHE="$WASH_RUNTIME_DIR/go-cache" go run \
 /home/mcloonan/wash/.wash/local/runtime/fa88e3fc9e6b86bb17880f5cef1a621b/history-review/probe.go \
 /home/mcloonan/wash/.wash/local/runtime/fa88e3fc9e6b86bb17880f5cef1a621b/history-review/large-diff
```

Result: `err=resource_exhausted: Git output exceeds collection resource limit
complete=false commits=0 changes=0 pathBytes=0`.
