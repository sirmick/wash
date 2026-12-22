package history

import (
	"bytes"
	"context"
	"fmt"
	"github.com/sirmick/wash/codeindex/model"
	"sort"
	"strconv"
	"strings"
)

func (p *Provider) Collect(ctx context.Context, r model.HistoryCollectRequest) (model.HistoryBatch, error) {
	return p.collect(ctx, r, 64<<20, 256<<20)
}

// Explicit internal limits allow exercising subprocess and aggregate boundaries
// with small real-Git fixtures, without mutable package-global test settings.
func (p *Provider) collect(ctx context.Context, r model.HistoryCollectRequest, commandLimit, batchLimit int) (result model.HistoryBatch, err error) {
	defer func() {
		if err != nil {
			result = model.HistoryBatch{}
			err = mapped(ctx, err)
		}
	}()
	if err = rootOK(r.Root); err != nil {
		return
	}
	if r.MaxCommits < 0 || (r.Mode != model.HistoryMerge && r.Mode != model.HistoryReplace) {
		err = failure(model.InvalidArgument, "invalid history mode or limit")
		return
	}
	if r.Policy == "" {
		r.Policy = "reachable-v1"
	}
	if r.Policy != "reachable-v1" {
		err = failure(model.InvalidArgument, "unsupported history policy")
		return
	}
	refs := append([]model.RefName(nil), r.Refs...)
	if len(refs) == 0 {
		refs = []model.RefName{"HEAD"}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i] < refs[j] })
	result = model.HistoryBatch{Mode: r.Mode, Policy: r.Policy, BaseRefs: append([]model.RefTarget(nil), r.BaseRefs...)}
	bases := map[string]bool{}
	baseNames := map[model.RefName]bool{}
	for _, ref := range r.BaseRefs {
		if ref.Name.Validate() != nil || !oid(ref.ObjectID) || baseNames[ref.Name] {
			err = failure(model.InvalidArgument, "invalid base refs")
			return
		}
		baseNames[ref.Name] = true
		if r.Mode == model.HistoryMerge {
			bases[ref.ObjectID] = true
		}
	}
	if r.Mode == model.HistoryMerge && len(baseNames) > 0 && len(baseNames) != len(refs) {
		err = failure(model.InvalidArgument, "scope changed: replacement required")
		return
	}
	queue := []string{}
	for i, ref := range refs {
		if ref.Validate() != nil || (i > 0 && ref == refs[i-1]) {
			err = failure(model.InvalidArgument, "invalid or duplicate ref")
			return
		}
		if r.Mode == model.HistoryMerge && len(baseNames) > 0 && !baseNames[ref] {
			err = failure(model.InvalidArgument, "scope changed: replacement required")
			return
		}
		var out []byte
		out, err = runLimited(ctx, r.Root, commandLimit, "rev-parse", "--verify", "--end-of-options", string(ref)+"^{commit}")
		if err != nil {
			return
		}
		id := strings.TrimSpace(string(out))
		if !oid(id) {
			err = fmt.Errorf("invalid captured object")
			return
		}
		result.Coverage.Refs = append(result.Coverage.Refs, model.RefTarget{Name: ref, ObjectID: id})
		queue = append(queue, id)
	}
	// Reject rewrites early; storage independently proves ancestry from immutable edges.
	if r.Mode == model.HistoryMerge {
		for _, old := range r.BaseRefs {
			for _, now := range result.Coverage.Refs {
				if old.Name != now.Name || old.ObjectID == now.ObjectID {
					continue
				}
				if e := command(ctx, r.Root, "merge-base", "--is-ancestor", old.ObjectID, now.ObjectID).Run(); e != nil {
					if ctx.Err() != nil {
						err = ctx.Err()
					} else {
						err = failure(model.InvalidArgument, "rewrite or unknown ancestry: replacement required")
					}
					return
				}
			}
		}
	}
	var shallow []byte
	shallow, err = runLimited(ctx, r.Root, commandLimit, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return
	}
	result.Coverage.Shallow = string(shallow) == "true\n"
	var b *batch
	b, err = startBatch(ctx, r.Root)
	if err != nil {
		return
	}
	defer b.close()
	seen := map[string]bool{}
	miss := map[string]bool{}
	frontier := false
	used := 0
	for len(queue) > 0 {
		if ctx.Err() != nil {
			err = ctx.Err()
			return
		}
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		if bases[id] {
			frontier = true
			continue
		}
		// A side branch may rejoin cached ancestry below the old tip. Do not resend it.
		cached := false
		for base := range bases {
			c := command(ctx, r.Root, "merge-base", "--is-ancestor", id, base)
			e := c.Run()
			if e == nil {
				cached = true
				break
			}
			if ctx.Err() != nil {
				err = ctx.Err()
				return
			}
			if c.ProcessState == nil || c.ProcessState.ExitCode() != 1 {
				err = failure(model.InvalidArgument, "cached ancestry unavailable: replacement required")
				return
			}
		}
		if cached {
			frontier = true
			continue
		}
		if r.MaxCommits > 0 && len(result.Commits) >= r.MaxCommits {
			result.Coverage.Bounded = true
			break
		}
		var typ string
		var data []byte
		typ, data, err = b.smallLimited(id, min(16<<20, batchLimit-used))
		if missing(err) {
			miss[id] = true
			err = nil
			continue
		}
		if err != nil {
			return
		}
		if typ != "commit" {
			err = fmt.Errorf("expected commit")
			return
		}
		used += len(data)
		var commit model.Commit
		commit, err = parseCommit(id, data)
		if err != nil {
			return
		}
		available := true
		for _, parent := range commit.Parents {
			_, _, e := b.small(parent)
			if missing(e) {
				miss[parent] = true
				available = false
			} else if e != nil {
				err = e
				return
			}
		}
		if !available {
			miss[id] = true
			continue
		}
		var changes []model.Change
		for n := -1; n < len(commit.Parents); n++ {
			if n == -1 && len(commit.Parents) > 0 {
				continue
			}
			var raw []byte
			args := []string{"diff-tree", "--no-ext-diff", "--no-textconv", "--no-renames", "--raw", "-z", "--no-abbrev", "-r", "--no-commit-id"}
			if n < 0 {
				args = append(args, "--root", id)
			} else {
				args = append(args, commit.Parents[n], id)
			}
			args = append(args, "--")
			raw, err = runLimited(ctx, r.Root, min(commandLimit, batchLimit-used), args...)
			if err != nil {
				return
			}
			used += len(raw)
			var rows []model.Change
			rows, err = parseChanges(id, n, raw)
			if err != nil {
				return
			}
			changes = append(changes, rows...)
		}
		result.Commits = append(result.Commits, commit)
		result.Changes = append(result.Changes, changes...)
		queue = append(queue, commit.Parents...)
	}
	for id := range miss {
		result.Coverage.MissingObjects = append(result.Coverage.MissingObjects, id)
	}
	sort.Strings(result.Coverage.MissingObjects)
	orderCommits(&result)
	result.TraversalComplete = true
	result.Coverage.Complete = !frontier && !result.Coverage.Shallow && !result.Coverage.Bounded && len(miss) == 0
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return
}
func oid(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func person(s []byte) (model.GitPerson, error) {
	var p model.GitPerson
	a := bytes.LastIndex(s, []byte(" <"))
	z := bytes.LastIndex(s, []byte("> "))
	if a < 0 || z < a {
		return p, fmt.Errorf("invalid identity")
	}
	f := strings.Fields(string(s[z+2:]))
	if len(f) != 2 {
		return p, fmt.Errorf("invalid identity date")
	}
	n, e := strconv.ParseInt(f[0], 10, 64)
	if e != nil {
		return p, e
	}
	p = model.GitPerson{Name: append([]byte(nil), s[:a]...), Email: append([]byte(nil), s[a+2:z]...), UnixSeconds: n, Timezone: f[1]}
	return p, nil
}
func parseCommit(id string, data []byte) (c model.Commit, err error) {
	c.ObjectID = id
	parts := bytes.SplitN(data, []byte("\n\n"), 2)
	if len(parts) != 2 {
		return c, fmt.Errorf("invalid commit")
	}
	c.Message = append([]byte(nil), parts[1]...)
	author, committer := false, false
	for _, line := range bytes.Split(parts[0], []byte("\n")) {
		switch {
		case bytes.HasPrefix(line, []byte("parent ")):
			v := string(line[7:])
			if !oid(v) {
				return c, fmt.Errorf("invalid parent")
			}
			c.Parents = append(c.Parents, v)
		case bytes.HasPrefix(line, []byte("author ")):
			c.Author, err = person(line[7:])
			author = true
		case bytes.HasPrefix(line, []byte("committer ")):
			c.Committer, err = person(line[10:])
			committer = true
		}
		if err != nil {
			return
		}
	}
	if !author || !committer {
		err = fmt.Errorf("missing commit identity")
	}
	return
}
func parseChanges(id string, n int, raw []byte) (rows []model.Change, err error) {
	parts := bytes.Split(raw, []byte{0})
	if len(parts)%2 != 1 || len(parts[len(parts)-1]) != 0 {
		return nil, fmt.Errorf("invalid diff framing")
	}
	for i := 0; i < len(parts)-1; i += 2 {
		f := strings.Fields(string(parts[i]))
		if len(f) != 5 || !strings.HasPrefix(f[0], ":") {
			return nil, fmt.Errorf("invalid diff")
		}
		a, e := strconv.ParseUint(f[0][1:], 8, 32)
		if e != nil {
			return nil, e
		}
		z, e := strconv.ParseUint(f[1], 8, 32)
		if e != nil {
			return nil, e
		}
		c := model.Change{Commit: id, ParentOrdinal: n, Path: model.Path(parts[i+1]), BeforeMode: uint32(a), AfterMode: uint32(z), BeforeBlob: f[2], AfterBlob: f[3], Kind: model.Modified}
		if e = c.Path.Validate(); e != nil {
			return nil, e
		}
		if a == 0 {
			c.BeforeBlob = ""
			c.Kind = model.Added
		}
		if z == 0 {
			c.AfterBlob = ""
			c.Kind = model.Deleted
		}
		rows = append(rows, c)
	}
	return
}
func orderCommits(b *model.HistoryBatch) {
	by := map[string]model.Commit{}
	children := map[string]int{}
	for _, c := range b.Commits {
		by[c.ObjectID] = c
	}
	for _, c := range b.Commits {
		for _, p := range c.Parents {
			if _, ok := by[p]; ok {
				children[p]++
			}
		}
	}
	ready := []string{}
	for id := range by {
		if children[id] == 0 {
			ready = append(ready, id)
		}
	}
	b.Commits = nil
	rank := map[string]int{}
	for len(ready) > 0 {
		sort.Strings(ready)
		id := ready[0]
		ready = ready[1:]
		c := by[id]
		rank[id] = len(b.Commits)
		b.Commits = append(b.Commits, c)
		for _, p := range c.Parents {
			if _, ok := by[p]; ok {
				children[p]--
				if children[p] == 0 {
					ready = append(ready, p)
				}
			}
		}
	}
	sort.Slice(b.Changes, func(i, j int) bool {
		a, z := b.Changes[i], b.Changes[j]
		if a.Commit != z.Commit {
			return rank[a.Commit] < rank[z.Commit]
		}
		if a.ParentOrdinal != z.ParentOrdinal {
			return a.ParentOrdinal < z.ParentOrdinal
		}
		return a.Path < z.Path
	})
}
