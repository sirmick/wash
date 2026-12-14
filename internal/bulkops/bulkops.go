// Package bulkops is the queue + worker library behind the
// wash-bulk app. It handles recursive delete / move / copy of
// arbitrary path sets with progress reporting and cancellation.
//
// Design notes
//
//   - One Queue per process, one worker goroutine (v1). Adding
//     parallel workers later is a small refactor; the queue keeps
//     a slice of pending jobs and the worker dequeues sequentially.
//   - Jobs are append-only — once added they live for the manager's
//     lifetime (so the FE can see the full history). Cancelled and
//     done jobs are tagged with status; clients filter / auto-clear.
//   - Progress is reported per-job as (Done, Total) item counts. We
//     count entries (files + dirs) rather than bytes — predictable
//     across mixed-content trees and survives moves (where renames
//     don't have a byte count).
//   - Operations are best-effort, not transactional. If a recursive
//     delete fails halfway through, the items already removed stay
//     removed — the job reports failed with the first error.
//
// Why a library, not the bulk-ops BE inline: makes unit testing
// straightforward. The BE is then a thin wire-and-progress shim.
package bulkops

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Op identifies the kind of work a job represents.
type Op string

const (
	OpDelete Op = "delete"
	OpMove   Op = "move"
	OpCopy   Op = "copy"
	// OpExtract unpacks Paths[0] into Dest. OpCompress writes Paths
	// into Dest/Names[0], whose extension picks the container. Both are
	// long walks that want the queue's progress and cancel — see
	// archive.go.
	OpExtract  Op = "extract"
	OpCompress Op = "compress"
)

// Status is the lifecycle state of a single job.
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusDone      Status = "done"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// ConflictAction is what the user (via the BE's onConflict
// callback) chose to do about an overwrite. The *_All variants
// are sticky for the remainder of THIS job — subsequent conflicts
// in the same job apply the choice automatically. Merge applies
// only when both src and dst are directories — it descends into
// the source dir and resolves per-child conflicts; Replace on a
// dir-vs-dir collision replaces the dst dir wholesale. The FE decides
// which buttons to show based on src_type / dst_type in the conflict event.
type ConflictAction string

const (
	ConflictReplace    ConflictAction = "replace"
	ConflictReplaceAll ConflictAction = "replace_all"
	ConflictMerge      ConflictAction = "merge"
	ConflictMergeAll   ConflictAction = "merge_all"
	ConflictSkip       ConflictAction = "skip"
	ConflictSkipAll    ConflictAction = "skip_all"
	ConflictCancel     ConflictAction = "cancel"
	// KeepBoth writes the source alongside the existing entry under a
	// free "(copy)" name (names.go) instead of choosing between them.
	// Applies to files and dirs alike — there is nothing to merge or
	// replace, so it is the one answer that loses nothing.
	ConflictKeepBoth    ConflictAction = "keep_both"
	ConflictKeepBothAll ConflictAction = "keep_both_all"
)

// ConflictInfo is the bag of context passed to the onConflict
// callback. Includes the entry types on both sides so the FE can
// choose between "Merge?" and "Replace?" wording and the right
// button set.
type ConflictInfo struct {
	Job     Job
	Src     string
	SrcType string // "file" | "dir" | "symlink"
	Dst     string
	DstType string
}

// Job is one unit of work in the queue. Fields are mutated by the
// worker under m.mu; callers should not write to them directly.
type Job struct {
	ID    string
	Op    Op
	Paths []string // source(s). For Move/Copy these are moved/copied INTO Dest.
	Dest  string   // destination dir, for Move/Copy. Empty for Delete.
	// Names, when set, is the destination BASENAME for each entry of
	// Paths (same length). Empty — the usual case — means "keep the
	// source's own name". fm's Duplicate is what needs it: copying
	// into the folder the source already lives in only makes sense
	// under a different name.
	Names  []string
	Status Status
	Done   int    // items processed so far
	Total  int    // items the job will process (computed at start)
	Error  string // populated on Failed
	// cancel is a pointer so Job stays a safe value type — snapshots
	// and onUpdate copies share the live flag rather than copying a
	// sync/atomic value (which go vet flags and would silently zero).
	cancel *atomic.Bool
}

// snapshot returns a copy of the job safe to hand to callbacks
// without exposing the live struct.
func (j *Job) snapshot() Job {
	out := Job{
		ID:     j.ID,
		Op:     j.Op,
		Paths:  append([]string(nil), j.Paths...),
		Names:  append([]string(nil), j.Names...),
		Dest:   j.Dest,
		Status: j.Status,
		Done:   j.Done,
		Total:  j.Total,
		Error:  j.Error,
		cancel: j.cancel,
	}
	return out
}

// dstFor is the destination path for Paths[i]: Dest joined with the
// caller-supplied name when there is one, else the source's own basename.
func (j *Job) dstFor(i int, src string) string {
	if i < len(j.Names) && j.Names[i] != "" {
		return filepath.Join(j.Dest, j.Names[i])
	}
	return filepath.Join(j.Dest, filepath.Base(src))
}

// Cancel marks the job for cancellation. The worker checks the flag
// between items; an in-flight per-file operation is not interrupted
// mid-syscall, but the next iteration will see the flag and stop.
// Safe to call from any goroutine.
func (j *Job) Cancel() { j.cancel.Store(true) }

// Manager owns the queue + worker. Construct with New; tear down
// with Close (idempotent). All public methods are safe from
// multiple goroutines.
type Manager struct {
	mu      sync.Mutex
	jobs    []*Job
	pending []*Job // workers process from front to back
	closed  bool

	wakeup chan struct{}
	stop   chan struct{}
	done   chan struct{}

	// onUpdate is invoked under m.mu after any job state change.
	// The library doesn't dictate WHERE updates are delivered —
	// the BE wires this to its outbound EvtAppMsg push.
	onUpdate func(Job)

	// onConflict is consulted when a copy/move would overwrite an
	// existing path. The callback may block while it asks the user
	// (the BE round-trips through the FE). When nil, the library
	// defaults to ConflictSkip — safe for unit tests that don't
	// care about prompting.
	onConflict func(info ConflictInfo) ConflictAction

	nextID atomic.Uint64
}

// Option configures a Manager.
type Option func(*Manager)

// WithOnUpdate sets the callback for state changes.
func WithOnUpdate(fn func(Job)) Option {
	return func(m *Manager) { m.onUpdate = fn }
}

// WithOnConflict sets the callback consulted on overwrites in
// copy / move. The callback receives src/dst paths + their entry
// types so it can render the right prompt (Merge for dir-vs-dir,
// Replace for file-vs-file, destructive prompt for type
// mismatch). May block; used by wash-bulk's BE to ferry the
// prompt to the FE and wait for the user's pick.
func WithOnConflict(fn func(info ConflictInfo) ConflictAction) Option {
	return func(m *Manager) { m.onConflict = fn }
}

// New constructs a Manager and starts its worker goroutine. Close
// it when the owning process is exiting.
func New(opts ...Option) *Manager {
	m := &Manager{
		wakeup: make(chan struct{}, 1),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	for _, opt := range opts {
		opt(m)
	}
	go m.run()
	return m
}

// Close stops the worker goroutine, waits for it to drain any
// in-flight work, and returns. Idempotent.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	close(m.stop)
	<-m.done
	return nil
}

// Enqueue adds a job to the queue and returns the assigned id.
// The path set is validated first (ValidatePaths); a rejected job
// is never queued — the caller gets the error and NO id, and no
// update is emitted. Anything the validator can't see up front
// (permissions, disappearing sources) still surfaces as the job's
// Failed status.
func (m *Manager) Enqueue(op Op, paths []string, dest string) (string, error) {
	return m.EnqueueAs(op, paths, dest, nil)
}

// EnqueueAs is Enqueue with an explicit destination basename per source
// (see Job.Names). names may be nil/empty for the usual same-name case;
// otherwise it must be the same length as paths.
func (m *Manager) EnqueueAs(op Op, paths []string, dest string, names []string) (string, error) {
	if err := ValidateNamedPaths(op, paths, dest, names); err != nil {
		return "", err
	}
	id := "j-" + strconv.FormatUint(m.nextID.Add(1), 10)
	job := &Job{
		ID:     id,
		Op:     op,
		Paths:  append([]string(nil), paths...),
		Names:  append([]string(nil), names...),
		Dest:   dest,
		Status: StatusQueued,
		cancel: &atomic.Bool{},
	}
	m.mu.Lock()
	m.jobs = append(m.jobs, job)
	m.pending = append(m.pending, job)
	snap := job.snapshot()
	m.mu.Unlock()
	m.emit(snap)
	select {
	case m.wakeup <- struct{}{}:
	default:
	}
	return id, nil
}

// ValidatePaths is the single guard every job passes through (Enqueue
// calls it; it is exported so a caller can pre-flight a plan without
// queueing). It rejects the shapes that would otherwise turn a copy or
// move into data loss:
//
//   - dest == src, or dest inside src: copyTree would recurse into its
//     own output until ENAMETOOLONG; a move would EINVAL at best.
//   - any output equal to or containing any source: replacing that
//     output could destroy an input, including another selected item.
//
// The whole job is rejected on the first offending path rather than
// skipping the offenders: a paste is one gesture over one selection,
// and "3 of your 4 files moved, the 4th silently didn't" is exactly the
// partial surprise a bulk queue exists to avoid. The FE already
// filters no-op entries before dispatch (fm's planPaste / DnD guards),
// so a rejection here means a wrong plan reached the service — better
// to refuse it whole and say why than to run part of it.
//
// Symlinks: the checks run on the lexical (Cleaned) pair AND on a
// resolved pair — dest via filepath.EvalSymlinks, and src as
// (EvalSymlinks(parent) + basename), because the thing being copied
// or moved is the directory entry src itself, not what it points at
// (a symlink pasted next to its target is a legitimate job). This
// catches "paste /alias/a into /real" where /alias -> /real (same
// folder through an alias: dst is physically the source) and "copy
// /real into /alias/real/sub". Resolution is best-effort: if either
// side doesn't resolve (source vanished, dangling link) the lexical
// checks are the verdict and the job's own Lstat reports the rest.
//
// Errors are user-facing: they name the offending path and are shown
// verbatim in the bulk app's failure toast.
func ValidatePaths(op Op, paths []string, dest string) error {
	return ValidateNamedPaths(op, paths, dest, nil)
}

// ValidateNamedPaths is ValidatePaths for a job that renames as it
// copies/moves (Job.Names). A source landing in its OWN folder is
// normally a no-op and rejected; under a different name it is exactly
// what fm's Duplicate asks for, so that one check is lifted for the
// entries that carry a name of their own.
func ValidateNamedPaths(op Op, paths []string, dest string, names []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("nothing to %s", opWord(op))
	}
	// Archive ops have their own shape: extract takes one archive and a
	// destination folder, compress a set of sources and ONE archive name.
	// Neither is the per-source rename `names` otherwise means, and the
	// src/dst geometry checks below are about moving a tree into itself.
	switch op {
	case OpExtract:
		if len(paths) != 1 {
			return fmt.Errorf("extract takes one archive, got %d", len(paths))
		}
		if !IsExtractable(paths[0]) {
			return fmt.Errorf("%w: %s", ErrUnsupportedArchive, filepath.Base(paths[0]))
		}
		if dest == "" {
			return errors.New("extract requires a destination")
		}
		return nil
	case OpCompress:
		if len(names) != 1 || names[0] == "" {
			return errors.New("compress needs an archive name")
		}
		if names[0] != filepath.Base(names[0]) {
			return fmt.Errorf("compress: %q is not a valid name", names[0])
		}
		if !IsExtractable(names[0]) {
			return fmt.Errorf("%w: %s", ErrUnsupportedArchive, names[0])
		}
		if dest == "" {
			return errors.New("compress requires a destination")
		}
		return nil
	}
	if len(names) != 0 && len(names) != len(paths) {
		return fmt.Errorf("%s: %d names for %d paths", opWord(op), len(names), len(paths))
	}
	for _, n := range names {
		if n == "" {
			continue
		}
		if filepath.IsAbs(n) || n != filepath.Base(n) || n == "." || n == ".." {
			return fmt.Errorf("%s: %q is not a valid name", opWord(op), n)
		}
	}
	if op == OpDelete {
		return nil
	}
	if dest == "" {
		return fmt.Errorf("%s requires a destination", opWord(op))
	}
	// Every output is a direct child of dest. Index the names once so
	// checking every source against every output stays linear.
	plan := Job{Dest: filepath.Clean(dest), Names: names}
	outputs := make(map[string]bool, len(paths))
	for i, src := range paths {
		// The worker opens the original spelling. Cleaning alias/../file
		// before resolving alias can validate a different input entirely.
		for _, component := range strings.Split(src, string(filepath.Separator)) {
			if component == ".." {
				return fmt.Errorf("cannot %s %s: unexpected parent component", opWord(op), src)
			}
		}
		dst := plan.dstFor(i, src)
		if filepath.Dir(dst) != plan.Dest || dst == plan.Dest {
			return fmt.Errorf("invalid destination for %s", src)
		}
		outputs[filepath.Base(dst)] = true
	}
	destClean, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	destReal := resolveDir(destClean)
	for _, src := range paths {
		srcClean, err := filepath.Abs(src)
		if err != nil {
			return err
		}
		if err := checkPair(op, srcClean, destClean, outputs); err != nil {
			return err
		}
		parent := resolveDir(filepath.Dir(srcClean))
		srcReal := filepath.Join(parent, filepath.Base(srcClean))
		if srcReal != srcClean || destReal != destClean {
			if err := checkPair(op, srcReal, destReal, outputs); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkPair(op Op, src, dest string, outputs map[string]bool) error {
	switch {
	case dest == src:
		return fmt.Errorf("cannot %s %s into itself", opWord(op), src)
	case isWithin(dest, src):
		return fmt.Errorf("cannot %s %s into its own subfolder %s", opWord(op), src, dest)
	case isWithin(src, dest):
		rel, err := filepath.Rel(dest, src)
		if err != nil {
			return err
		}
		first, _, nested := strings.Cut(rel, string(filepath.Separator))
		if outputs[first] {
			if !nested {
				return fmt.Errorf("%s is already in %s", src, dest)
			}
			return fmt.Errorf("cannot %s: destination %s contains source %s", opWord(op), filepath.Join(dest, first), src)
		}
	}
	return nil
}

// isWithin reports whether p is strictly inside dir — a
// separator-aware prefix test, so "/a/bc" is NOT within "/a/b".
// Both must already be Cleaned.
func isWithin(p, dir string) bool {
	sep := string(filepath.Separator)
	if !strings.HasSuffix(dir, sep) {
		dir += sep
	}
	return strings.HasPrefix(p, dir) && p != dir
}

// Keep the lexical path when the directory cannot be resolved.
func resolveDir(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// opWord is the verb for user-facing messages: "copy", "move",
// "delete"; unknown ops fall back to "process".
func opWord(op Op) string {
	switch op {
	case OpCopy, OpMove, OpDelete, OpExtract, OpCompress:
		return string(op)
	}
	return "process"
}

// Cancel marks job id for cancellation. Returns true if found.
// A still-queued job that is cancelled jumps straight to Cancelled
// without ever entering Running.
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	var found *Job
	for _, j := range m.jobs {
		if j.ID == id {
			found = j
			break
		}
	}
	m.mu.Unlock()
	if found == nil {
		return false
	}
	found.Cancel()
	return true
}

// Jobs returns a snapshot of every job in insertion order. Used by
// the FE for initial-state queries.
func (m *Manager) Jobs() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, j.snapshot())
	}
	return out
}

// run is the worker goroutine. Drains the pending queue, one job
// at a time, until Close.
func (m *Manager) run() {
	defer close(m.done)
	for {
		// Pull the next job (FIFO).
		m.mu.Lock()
		var job *Job
		if len(m.pending) > 0 {
			job = m.pending[0]
			m.pending = m.pending[1:]
		}
		m.mu.Unlock()
		if job == nil {
			select {
			case <-m.stop:
				return
			case <-m.wakeup:
				continue
			}
		}
		m.runJob(job)
		// Yield to wakeup signals so a freshly-enqueued job is
		// picked up promptly.
		select {
		case <-m.stop:
			return
		default:
		}
	}
}

// runJob executes one job synchronously. Updates status + emits at
// every meaningful state transition.
func (m *Manager) runJob(job *Job) {
	if job.cancel.Load() {
		m.transition(job, StatusCancelled, "")
		return
	}
	m.transition(job, StatusRunning, "")
	// Paths may resolve differently after a wait in the queue. In
	// particular, an output could now contain one of the inputs.
	if job.Op == OpCopy || job.Op == OpMove {
		if err := ValidateNamedPaths(job.Op, job.Paths, job.Dest, job.Names); err != nil {
			m.transition(job, StatusFailed, err.Error())
			return
		}
	}
	var err error
	switch job.Op {
	case OpDelete:
		err = m.runDelete(job)
	case OpMove:
		err = m.runMove(job)
	case OpCopy:
		err = m.runCopy(job)
	case OpExtract:
		err = m.runExtract(job)
	case OpCompress:
		err = m.runCompress(job)
	default:
		err = fmt.Errorf("unknown op %q", job.Op)
	}
	// A cancellation arriving after the last rename cannot undo it.
	// Transfers explicitly signal where they stopped.
	if err == errTransferCancelled || (job.Op != OpCopy && job.Op != OpMove && job.cancel.Load()) {
		m.transition(job, StatusCancelled, "")
		return
	}
	if err != nil {
		m.transition(job, StatusFailed, err.Error())
		return
	}
	m.transition(job, StatusDone, "")
}

// transition updates job state under the lock and fires onUpdate.
func (m *Manager) transition(job *Job, st Status, errMsg string) {
	m.mu.Lock()
	job.Status = st
	if errMsg != "" {
		job.Error = errMsg
	}
	snap := job.snapshot()
	m.mu.Unlock()
	m.emit(snap)
}

// bumpDone increments Done by n and fires onUpdate. Used by ops
// during their walks.
func (m *Manager) bumpDone(job *Job, n int) {
	m.mu.Lock()
	job.Done += n
	snap := job.snapshot()
	m.mu.Unlock()
	m.emit(snap)
}

// setTotal records the computed total + fires onUpdate.
func (m *Manager) setTotal(job *Job, total int) {
	m.mu.Lock()
	job.Total = total
	snap := job.snapshot()
	m.mu.Unlock()
	m.emit(snap)
}

func (m *Manager) emit(j Job) {
	if m.onUpdate != nil {
		m.onUpdate(j)
	}
}

// askConflict consults the registered conflict callback (or
// defaults to Skip). While the callback is running we poll the
// job's cancel flag so a user-cancel during the prompt unblocks
// the worker — the abandoned onConflict goroutine eventually
// returns into a buffered channel and is GC'd.
func (m *Manager) askConflict(job *Job, src, dst string, srcInfo, dstInfo os.FileInfo) ConflictAction {
	if m.onConflict == nil {
		return ConflictSkip
	}
	info := ConflictInfo{
		Job:     job.snapshot(),
		Src:     src,
		SrcType: entryType(srcInfo),
		Dst:     dst,
		DstType: entryType(dstInfo),
	}
	resultCh := make(chan ConflictAction, 1)
	go func() {
		resultCh <- m.onConflict(info)
	}()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case r := <-resultCh:
			return r
		case <-ticker.C:
			if job.cancel.Load() {
				return ConflictCancel
			}
		}
	}
}

// entryType maps an os.FileInfo to the stable string we use in
// the wire (matches the fm BE's entry.Type).
func entryType(fi os.FileInfo) string {
	if fi == nil {
		return ""
	}
	mode := fi.Mode()
	if mode&os.ModeSymlink != 0 {
		return "symlink"
	}
	if fi.IsDir() {
		return "dir"
	}
	if mode.IsRegular() {
		return "file"
	}
	return "other"
}

// ---- ops -----------------------------------------------------

// runDelete handles bulk delete. Each top-level path in Paths is
// walked depth-first, files removed bottom-up so dirs are empty by
// the time we Remove them. Cancellation is checked between items.
func (m *Manager) runDelete(job *Job) error {
	total, err := countItems(job.Paths)
	if err != nil {
		return err
	}
	m.setTotal(job, total)
	for _, p := range job.Paths {
		if err := m.deleteOne(job, p); err != nil {
			return err
		}
		if job.cancel.Load() {
			return nil
		}
	}
	return nil
}

// deleteOne removes path. If it's a dir, walks it bottom-up first
// (so each Remove is on an empty dir). Counts each entry as it goes.
func (m *Manager) deleteOne(job *Job, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Already gone — treat as a no-op, count it so progress
			// stays consistent with the pre-walk total.
			m.bumpDone(job, 1)
			return nil
		}
		return err
	}
	if !info.IsDir() {
		if err := os.Remove(path); err != nil {
			return err
		}
		m.bumpDone(job, 1)
		return nil
	}
	// Recurse children, then remove the dir itself.
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if job.cancel.Load() {
			return nil
		}
		if err := m.deleteOne(job, filepath.Join(path, e.Name())); err != nil {
			return err
		}
	}
	if job.cancel.Load() {
		return nil
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	m.bumpDone(job, 1)
	return nil
}

// runMove handles bulk move. Each path is renamed into Dest with
// its existing basename. On overwrite collision the conflict
// callback is consulted.
// Cross-device renames degrade to copy+delete — Go's os.Rename
// returns syscall.EXDEV in that case, which isCrossDevice matches
// with errors.Is.
func (m *Manager) runMove(job *Job) error {
	if job.Dest == "" {
		return errors.New("move requires dest")
	}
	// Recursive merge can visit more entries than len(Paths), so
	// pre-walk to get an accurate progress total — matches the
	// copy semantics. Each visited source entry counts as 1.
	total, err := countItems(job.Paths)
	if err != nil {
		return err
	}
	m.setTotal(job, total)
	sticky := stickyConflict{}
	for i, src := range job.Paths {
		if job.cancel.Load() {
			return errTransferCancelled
		}
		dst := job.dstFor(i, src)
		if err := m.moveOne(job, src, dst, &sticky); err != nil {
			return err
		}
	}
	return nil
}

// runCopy handles bulk copy. Each path is copied recursively into
// Dest with its existing basename. On overwrite collision the
// conflict callback is consulted with the dst's entry type so the
// FE can show "Merge?" (dir-vs-dir) vs "Replace?" (file-vs-file)
// vs the destructive type-mismatch prompt. Merge recurses into
// the source dir; Replace destroys dst wholesale; Skip leaves it.
func (m *Manager) runCopy(job *Job) error {
	if job.Dest == "" {
		return errors.New("copy requires dest")
	}
	total, err := countItems(job.Paths)
	if err != nil {
		return err
	}
	m.setTotal(job, total)
	sticky := stickyConflict{}
	for i, src := range job.Paths {
		if job.cancel.Load() {
			return errTransferCancelled
		}
		dst := job.dstFor(i, src)
		if err := m.copyOne(job, src, dst, &sticky); err != nil {
			return err
		}
	}
	return nil
}

// stickyConflict carries the *_All decisions for the rest of the
// job. They're per-action: a "Merge All" doesn't preset
// "Replace All" for unrelated file conflicts later in the job;
// "Skip All" skips everything regardless of type.
type stickyConflict struct {
	replaceAll  bool
	mergeAll    bool
	skipAll     bool
	keepBothAll bool
}

// keepBothPath turns a colliding destination into a free sibling under
// the "(copy)" rule (names.go). Probing with os.Lstat rather than a
// readdir keeps it O(collisions) and correct for a directory being
// written into concurrently.
func keepBothPath(dst string, isDir bool) string {
	dir, name := filepath.Split(dst)
	free := UniqueCopyName(name, isDir, func(candidate string) bool {
		_, err := os.Lstat(filepath.Join(dir, candidate))
		return err == nil
	})
	return filepath.Join(dir, free)
}

// copyOne processes a single (src, dst) pair. The caller has
// already filtered for cancel. If dst exists we ask the conflict
// callback; if both sides are dirs and the user picks Merge,
// we recurse into the source's children and resolve per-child.
func (m *Manager) copyOne(job *Job, src, dst string, sticky *stickyConflict) error {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	dstInfo, dstErr := os.Lstat(dst)
	if dstErr != nil {
		if !errors.Is(dstErr, os.ErrNotExist) {
			return dstErr
		}
		// Clean copy — no conflict.
		return m.copyTree(job, src, dst)
	}
	action, err := confirmedConflict(m, job, src, srcInfo, dst, dstInfo, sticky)
	if err != nil {
		return err
	}
	switch action {
	case ConflictCancel:
		job.Cancel()
		return errTransferCancelled
	case ConflictSkip:
		n, _ := countOne(src)
		m.bumpDone(job, n)
		return nil
	case ConflictReplace:
		return m.stageCopy(job, src, dst, srcInfo.IsDir() || dstInfo.IsDir())
	case ConflictMerge:
		// Dir-vs-dir merge. Count the source dir itself, then
		// recurse into its children with the same sticky state.
		m.bumpDone(job, 1)
		return m.mergeCopyChildren(job, src, dst, sticky)
	case ConflictKeepBoth:
		return m.copyTree(job, src, keepBothPath(dst, srcInfo.IsDir()))
	}
	return nil
}

// moveOne mirrors copyOne for the move op. Same conflict shape;
// merge recurses, replace installs the source, skip counts
// and continues. After a successful merge, the (now-empty) source
// dir is removed.
func (m *Manager) moveOne(job *Job, src, dst string, sticky *stickyConflict) error {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	dstInfo, dstErr := os.Lstat(dst)
	if dstErr != nil {
		if !errors.Is(dstErr, os.ErrNotExist) {
			return dstErr
		}
		return m.renameOrFallback(job, src, dst, false)
	}
	action, err := confirmedConflict(m, job, src, srcInfo, dst, dstInfo, sticky)
	if err != nil {
		return err
	}
	switch action {
	case ConflictCancel:
		job.Cancel()
		return errTransferCancelled
	case ConflictSkip:
		n, _ := countOne(src)
		m.bumpDone(job, n)
		return nil
	case ConflictReplace:
		return m.renameOrFallback(job, src, dst, srcInfo.IsDir() || dstInfo.IsDir())
	case ConflictKeepBoth:
		return m.renameOrFallback(job, src, keepBothPath(dst, srcInfo.IsDir()), false)
	case ConflictMerge:
		// Recurse into source children, then remove the (now-
		// empty) source dir. We DON'T bump for the source dir
		// yet — we bump after the empty-remove succeeds, so a
		// failed merge doesn't double-count.
		if err := m.mergeMoveChildren(job, src, dst, sticky); err != nil {
			return err
		}
		if job.cancel.Load() {
			return errTransferCancelled
		}
		if err := os.Remove(src); err != nil {
			// Source dir wasn't empty after merging — could happen
			// if a child move was skipped. Leaving it is the right
			// outcome; just don't bump (we already counted via the
			// children). Logged because "merge done but the source
			// folder is still there" is otherwise inexplicable.
			log.Printf("bulkops: merge left source dir behind: %s: %v", src, err)
		}
		m.bumpDone(job, 1)
		return nil
	}
	return nil
}

var errTransferCancelled = errors.New("transfer cancelled")

func (m *Manager) renameOrFallback(job *Job, src, dst string, replaceDir bool) error {
	if err := install(job, src, dst, replaceDir); err != nil {
		if !isCrossDevice(err) {
			return err
		}
		if err := m.stageCopy(job, src, dst, replaceDir); err != nil {
			return err
		}
		// Publishing the complete tree commits the move. Finish cleanup
		// as one unit so a late cancel cannot leave a half-deleted source.
		return os.RemoveAll(src)
	}
	m.bumpDone(job, 1)
	return nil
}

// Copy into a private sibling directory so a failed or cancelled walk
// never publishes partial data or touches the previous destination.
func (m *Manager) stageCopy(job *Job, src, dst string, replaceDir bool) error {
	stage, err := os.MkdirTemp(filepath.Dir(dst), ".bulkops-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "new")
	if err := m.copyTree(job, src, next); err != nil {
		return err
	}
	return install(job, next, dst, replaceDir)
}

// Files can be replaced by a single rename. For directory conflicts
// (including type changes), preserve the old entry until rename succeeds.
// Keep rollback storage separate from staging: if restoration fails the
// backup must survive cleanup and the error must not trigger EXDEV retry.
func install(job *Job, src, dst string, replaceDir bool) error {
	if job.cancel.Load() {
		return errTransferCancelled
	}
	if !replaceDir {
		return os.Rename(src, dst)
	}
	backup, err := os.MkdirTemp(filepath.Dir(dst), ".bulkops-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(backup) // only when empty
	old := filepath.Join(backup, "old")
	if job.cancel.Load() {
		return errTransferCancelled
	}
	if err := os.Rename(dst, old); err != nil {
		return err
	}
	if job.cancel.Load() {
		err = errTransferCancelled
	} else {
		err = os.Rename(src, dst)
	}
	if err != nil {
		if restore := os.Rename(old, dst); restore != nil {
			return fmt.Errorf("install failed: %v; restore failed: %v; original saved at %s", err, restore, old)
		}
		return err
	}
	if err := os.RemoveAll(old); err != nil {
		return fmt.Errorf("installed %s but could not clean up %s: %v", dst, old, err)
	}
	return nil
}

// mergeCopyChildren copies each entry inside srcDir into dstDir,
// asking the conflict callback for each collision. Recursive via
// copyOne.
func (m *Manager) mergeCopyChildren(job *Job, srcDir, dstDir string, sticky *stickyConflict) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if job.cancel.Load() {
			return errTransferCancelled
		}
		childSrc := filepath.Join(srcDir, e.Name())
		childDst := filepath.Join(dstDir, e.Name())
		if err := m.copyOne(job, childSrc, childDst, sticky); err != nil {
			return err
		}
	}
	return nil
}

// mergeMoveChildren moves each entry inside srcDir into dstDir,
// asking the conflict callback for each collision.
func (m *Manager) mergeMoveChildren(job *Job, srcDir, dstDir string, sticky *stickyConflict) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if job.cancel.Load() {
			return errTransferCancelled
		}
		childSrc := filepath.Join(srcDir, e.Name())
		childDst := filepath.Join(dstDir, e.Name())
		if err := m.moveOne(job, childSrc, childDst, sticky); err != nil {
			return err
		}
	}
	return nil
}

// A prompt can stay open indefinitely. Never apply the user's answer to
// different entries if either path changed beneath the dialog.
func confirmedConflict(m *Manager, job *Job, src string, srcInfo os.FileInfo, dst string, dstInfo os.FileInfo, sticky *stickyConflict) (ConflictAction, error) {
	action := decideConflict(m, job, src, srcInfo, dst, dstInfo, sticky)
	if action == ConflictCancel || action == ConflictSkip {
		return action, nil
	}
	for _, entry := range []struct {
		path string
		seen os.FileInfo
	}{{src, srcInfo}, {dst, dstInfo}} {
		now, err := os.Lstat(entry.path)
		if err != nil {
			return "", err
		}
		if !os.SameFile(now, entry.seen) {
			return "", fmt.Errorf("%s changed while resolving the conflict", entry.path)
		}
	}
	// rename(2) of two links to one inode silently does nothing.
	if action == ConflictReplace && job.Op == OpMove && os.SameFile(srcInfo, dstInfo) {
		return "", fmt.Errorf("%s and %s refer to the same file", src, dst)
	}
	return action, nil
}

// decideConflict picks an action for a (src, dst) collision,
// consulting the sticky-All flags first and the user prompt
// otherwise. The *_All variants returned by the prompt flip the
// flags and reduce to the basic action.
//
// Sticky semantics:
//   - replaceAll applies only to file-vs-file collisions (and to
//     type mismatches, where it behaves as a destructive Replace).
//   - mergeAll applies only to dir-vs-dir collisions.
//   - skipAll skips any collision regardless of type.
//
// This split matches Windows Explorer: "Replace All" doesn't
// silently nuke dirs the user hadn't explicitly opted to replace,
// and "Merge All" doesn't try to merge file-vs-file pairs.
func decideConflict(m *Manager, job *Job, src string, srcInfo os.FileInfo, dst string, dstInfo os.FileInfo, sticky *stickyConflict) ConflictAction {
	srcDir := srcInfo != nil && srcInfo.IsDir()
	dstDir := dstInfo != nil && dstInfo.IsDir()
	bothDirs := srcDir && dstDir
	if sticky.skipAll {
		return ConflictSkip
	}
	// KeepBoth is type-agnostic (it renames rather than choosing), so
	// its sticky form applies to dir and file collisions alike.
	if sticky.keepBothAll {
		return ConflictKeepBoth
	}
	if bothDirs && sticky.mergeAll {
		return ConflictMerge
	}
	if !bothDirs && sticky.replaceAll {
		return ConflictReplace
	}
	switch raw := m.askConflict(job, src, dst, srcInfo, dstInfo); raw {
	case ConflictReplaceAll:
		sticky.replaceAll = true
		return ConflictReplace
	case ConflictMergeAll:
		sticky.mergeAll = true
		return ConflictMerge
	case ConflictSkipAll:
		sticky.skipAll = true
		return ConflictSkip
	case ConflictKeepBothAll:
		sticky.keepBothAll = true
		return ConflictKeepBoth
	default:
		return raw
	}
}

// ---- helpers -------------------------------------------------

// countItems walks paths and counts every entry (files + dirs +
// symlinks). Used to compute the job Total up front so the FE can
// render a stable progress bar.
func countItems(paths []string) (int, error) {
	var total int
	for _, p := range paths {
		n, err := countOne(p)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func countOne(p string) (int, error) {
	info, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 1, nil // count it; the op will no-op
		}
		return 0, err
	}
	if !info.IsDir() {
		return 1, nil
	}
	count := 1 // the dir itself
	entries, err := os.ReadDir(p)
	if err != nil {
		return 0, err
	}
	// Sort for determinism in tests.
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		n, err := countOne(filepath.Join(p, e.Name()))
		if err != nil {
			return 0, err
		}
		count += n
	}
	return count, nil
}

// copyTree copies src to dst recursively. dst's parent must exist;
// dst itself must NOT (caller checks). Report each
// entry copied (file, dir, or symlink) for progress.
func (m *Manager) copyTree(job *Job, src, dst string) error {
	if job.cancel.Load() {
		return errTransferCancelled
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
	case info.IsDir():
		if err := os.Mkdir(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		m.bumpDone(job, 1)
		for _, e := range entries {
			if err := m.copyTree(job, filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	default:
		if err := copyFile(src, dst, info.Mode().Perm()); err != nil {
			return err
		}
	}
	m.bumpDone(job, 1)
	return nil
}

// copyFile copies a regular file's contents. Atomic-ish: writes to
// a sibling temp file, then renames into place. Preserves mode.
func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".bulkops.tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// isCrossDevice reports whether err is an EXDEV — a rename across
// filesystems. os.Rename wraps the errno in *os.LinkError, which
// errors.Is unwraps.
func isCrossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// runExtract unpacks Paths[0] into Dest (archive.go). Total comes from a
// header pre-pass so the progress bar is honest; the walk polls the
// job's cancel flag between entries, so a huge tarball stops promptly.
//
// A zip-slip refusal does not abort the run — the entries that were safe
// are already on disk and removing them would be a worse surprise — but
// it does fail the job, because "it extracted, except for the parts that
// tried to escape" is something the user has to be told.
func (m *Manager) runExtract(job *Job) error {
	src := job.Paths[0]
	if total, err := CountEntries(src); err == nil {
		m.setTotal(job, total)
	}
	st, err := Extract(src, job.Dest, func() bool { return job.cancel.Load() }, func() { m.bumpDone(job, 1) })
	log.Printf("bulkops: extract %s → %s files=%d dirs=%d symlinks=%d refused=%d skipped=%d",
		src, job.Dest, st.Files, st.Dirs, st.Symlinks, st.Refused, st.Skipped)
	if err != nil {
		return err
	}
	if st.Refused > 0 {
		return fmt.Errorf("%d archive entries were refused for pointing outside %s", st.Refused, job.Dest)
	}
	return nil
}

// runCompress writes Paths into Dest/Names[0]. The archive is built at a
// temp name in the same directory and renamed on success, so a cancelled
// or failed run never leaves a half-written .zip looking finished.
func (m *Manager) runCompress(job *Job) error {
	total, err := countItems(job.Paths)
	if err != nil {
		return err
	}
	m.setTotal(job, total)
	out := filepath.Join(job.Dest, job.Names[0])
	tmp, err := os.CreateTemp(job.Dest, ".wash-archive-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(tmpName) // no-op once the rename below has moved it
	}()
	if err := WriteArchive(tmp, job.Names[0], job.Paths, func() { m.bumpDone(job, 1) }); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if job.cancel.Load() {
		return nil
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	log.Printf("bulkops: compress %d paths → %s", len(job.Paths), out)
	return os.Rename(tmpName, out)
}
