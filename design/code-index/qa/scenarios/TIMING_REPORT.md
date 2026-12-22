# Formal correction follow-up: ctime boundary cause

Assignment `8954062756ca93f8b607b8a5d09363bb`, QA thread
`scenarios-git-status-race`. **PASS: corrected fixture verification; index acceptance
BLOCKED.** Parent `7c30f3133c66c21dca91d2b3539805d492b9fbb2` already contains the
content-derived oracle, preserved failure and forced-clean-status regression.
This follow-up identifies the timing condition and adds executable delayed probes.

## Cause established from retained evidence

The original first build's index records alpha.py ctime `1797979697:981406210`,
while its edited source observation records `1797979698:016147214`: the ctime
second changed and Git reported modified. The second build's index records
`1797979698:919743270`, while its edited source observation is
`1797979698:954416161`: only ctime nanoseconds changed and Git reported clean.
Both preserved source manifests contain the same edited content hash, restored old
mtime and size. The index debug records show ordinary flags 0 (not assume-unchanged).

Two new controlled probes reproduced the behavior without setting assume-unchanged:
create baseline near a clock-second start, edit with identical byte length and restored
mtime within the index ctime second, then wait 1.1 seconds and edit again. Both
immediate edits returned empty porcelain; both delayed edits returned ` M alpha.py`.
The content oracle reported modified bytes at both checkpoints. Full original index
records, per-file source observations, new probe manifests, raw statuses and toolchain
are retained in `timing-verification.json`.

The effective cause on this Git/filesystem setup is stat-cache comparison that does
not detect a ctime-nanosecond-only change when the other compared file metadata stays
the same. Crossing the ctime-second boundary triggers detection. Fixed old mtimes
prevent relying on mtime changes; identical size/inode/device leave ctime as the
changed stat signal. This explains which original build failed the cleanliness
observation. Git's compile-time nanosecond configuration was not inspected, so no
specific build flag is claimed. Other Git/filesystem combinations may detect the
immediate edit; the verifier records that outcome rather than requiring the bug.

## Checks

```sh
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-status-timing-1 --repeats 5 --timing
PYTHONDONTWRITEBYTECODE=1 python3 design/code-index/qa/scenarios/verify.py \
  --root /tmp/sourcegraph-status-timing-2 --repeats 5 --timing
```

Both exited 0 with **51 checks each**, including complete canonical equality across
five builds, forced-clean-stat regression, natural same-second/delayed probes,
source deltas, protected-root refusal and 13 Git connectivity checks. Ten more
independent builds matched the corrected canonical SHA-256:

`dd6ce951ec6c90fd651f9be4e5f8334afdb5bc2b3a82bd5fa9dde460ef52a608`

Combined with the earlier correction's ten builds, twenty corrected builds matched.
Generated repos and full raw reports remain under the command roots; no generated
repo is committed. The original failure evidence remains untouched. `--timing` is
optional and uses bounded alignment attempts, recording exact observed metadata;
it requires the delayed edit to be detected and both source changes to remain visible.

No production code, owner tree or pinned corpus changed. No index invocation,
refresh, rollback, ingestion acceptance or target runtime success is claimed.
