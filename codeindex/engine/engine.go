// Package engine wires the standalone index components without implicit refresh.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter/grammars"
	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/history"
	"github.com/sirmick/wash/codeindex/hostproto"
	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/overview"
	"github.com/sirmick/wash/codeindex/scan"
	"github.com/sirmick/wash/codeindex/store"
)

type Options struct {
	Root, Index string
	Host        model.HostOpener
}
type Engine struct {
	root                model.Root
	store               *store.Store
	host                model.HostOpener
	history             model.HistoryProvider
	beforeCommit        func() error
	afterCommit         func()
	beforeHistoryCommit func() error
	afterHistoryCommit  func()
}

var _ model.Operations = (*Engine)(nil)

func invalid(s string) error { return &model.APIError{Code: model.InvalidArgument, Message: s} }

// realPath resolves all existing ancestors, including a symlinked parent of a new file.
func realPath(p string) (string, error) {
	p = filepath.Clean(p)
	if _, err := os.Lstat(p); err == nil {
		return filepath.EvalSymlinks(p)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	parent := filepath.Dir(p)
	if parent == p {
		return "", os.ErrNotExist
	}
	resolved, err := realPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(p)), nil
}
func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func New(o Options) (*Engine, error) {
	if !filepath.IsAbs(o.Root) || filepath.Clean(o.Root) != o.Root {
		return nil, invalid("root must be an absolute clean directory")
	}
	root, err := filepath.EvalSymlinks(o.Root)
	if err != nil {
		return nil, invalid("root must exist")
	}

	info, err := os.Lstat(o.Root)
	if err != nil || !info.IsDir() {
		return nil, invalid("root must be a directory")
	}
	id := string(model.FactID("local-root-v1", root))
	if o.Index == "" {
		cache, e := os.UserCacheDir()
		if e != nil {
			return nil, e
		}
		o.Index = filepath.Join(cache, "codeindex", id, hostproto.IndexFilename)
	}
	if !filepath.IsAbs(o.Index) {
		return nil, invalid("index must be absolute")
	}
	index, err := realPath(o.Index)
	if err != nil {
		return nil, err
	}
	if inside(root, index) {
		return nil, invalid("index must be outside source root, including symlink parents")
	}
	// Validation above precedes every mkdir and store.Open.
	if err = os.MkdirAll(filepath.Dir(index), 0700); err != nil {
		return nil, err
	}
	hp := history.New()
	s, err := store.Open(index, store.Options{ReadBlob: hp.ReadBlob, Materialize: true})
	if err != nil {
		return nil, err
	}
	e := &Engine{root: model.Root{ID: id, Host: "local", AbsolutePath: o.Root}, store: s, host: o.Host, history: hp}
	st, err := e.Status(context.Background(), model.StatusRequest{Root: o.Root})
	if err != nil {
		s.Close()
		return nil, err
	}
	if st.Indexed {
		e.root = st.Root
	}
	return e, nil
}
func Factory(ctx context.Context, c cli.Config) (model.Operations, func() error, error) {
	if c.Host != "" {
		return nil, nil, &model.APIError{Code: model.HostUnavailable, Message: "local engine cannot satisfy an attached host request"}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	e, err := New(Options{Root: c.Root, Index: c.Index})
	if err != nil {
		return nil, nil, err
	}
	return e, e.Close, nil
}
func (e *Engine) Close() error { return e.store.Close() }
func (e *Engine) snapshot(ctx context.Context, q model.Query) (model.Snapshot, error) {
	if q.Root != e.root.AbsolutePath {
		return nil, invalid("root mismatch")
	}
	return e.store.Snapshot(ctx, q)
}
func (e *Engine) Overview(ctx context.Context, r model.OverviewRequest) (model.OverviewResult, error) {
	s, err := e.snapshot(ctx, r.Query)
	if err != nil {
		return model.OverviewResult{}, err
	}
	defer s.Close()
	return s.Overview(ctx, r)
}
func (e *Engine) Inspect(ctx context.Context, r model.InspectRequest) (model.InspectResult, error) {
	s, err := e.snapshot(ctx, r.Query)
	if err != nil {
		return model.InspectResult{}, err
	}
	defer s.Close()
	return s.Inspect(ctx, r)
}
func (e *Engine) Search(ctx context.Context, r model.SearchRequest) (model.SearchResult, error) {
	s, err := e.snapshot(ctx, r.Query)
	if err != nil {
		return model.SearchResult{}, err
	}
	defer s.Close()
	return s.Search(ctx, r)
}
func (e *Engine) Related(ctx context.Context, r model.RelatedRequest) (model.RelatedResult, error) {
	s, err := e.snapshot(ctx, r.Query)
	if err != nil {
		return model.RelatedResult{}, err
	}
	defer s.Close()
	return s.Related(ctx, r)
}
func (e *Engine) Status(ctx context.Context, r model.StatusRequest) (model.StatusResult, error) {
	s, err := e.snapshot(ctx, model.Query{Root: r.Root})
	if err != nil {
		return model.StatusResult{}, err
	}
	defer s.Close()
	return s.Status(ctx, r)
}
func (e *Engine) Open(ctx context.Context, r model.OpenRequest) (model.OpenResult, error) {
	if err := r.Validate(); err != nil {
		return model.OpenResult{}, err
	}
	var v model.InspectResult
	if r.Directory != nil {
		snapshot, err := e.snapshot(ctx, r.Query)
		if err != nil {
			return model.OpenResult{}, err
		}
		status, err := snapshot.Status(ctx, model.StatusRequest{Root: r.Root})
		snapshot.Close()
		if err != nil {
			return model.OpenResult{}, err
		}
		if !status.Indexed {
			return model.OpenResult{}, &model.APIError{Code: model.NotIndexed, Message: "scan source before opening directories"}
		}
		v.Meta = status.Meta
		v.Location = &model.Location{Root: status.Root, Path: *r.Directory, Kind: model.Directory}
	} else {
		var err error
		v, err = e.Inspect(ctx, model.InspectRequest{Query: r.Query, ID: r.ID})
		if err != nil {
			return model.OpenResult{}, err
		}
		if v.Location == nil {
			return model.OpenResult{}, invalid("selected node has no file location")
		}
		if v.File == nil || v.File.Kind != model.Regular {
			return model.OpenResult{}, &model.APIError{Code: model.UnsupportedOperation, Message: "native open requires a regular file"}
		}
		v.Location.Kind = model.Regular
		v.Location.IndexedText = eligible(*v.File)
	}

	if e.host == nil {
		return model.OpenResult{}, &model.APIError{Code: model.HostUnavailable, Message: "no attached host opener"}
	}
	state, err := e.host.Open(ctx, *v.Location)
	if err != nil {
		return model.OpenResult{}, err
	}
	return model.OpenResult{Meta: v.Meta, Location: *v.Location, State: state}, nil
}
func (e *Engine) History(ctx context.Context, r model.HistoryRequest) (out model.HistoryResult, err error) {
	var published model.Revision
	defer func() {
		if published != "" && err != nil {
			err = &model.APIError{Code: model.IOFailure, Message: "history published but completion failed", CurrentRevision: published}
		}
	}()
	if err := r.Validate(); err != nil {
		return model.HistoryResult{}, err
	}
	if r.Limit < 0 || r.Limit > 500 {
		return model.HistoryResult{}, invalid("page limit must be 0..500")
	}
	if r.Path != "" {
		if err := r.Path.Validate(); err != nil {
			return model.HistoryResult{}, invalid("invalid history path")
		}
	}
	if r.Enrich && r.Cursor != "" {
		return model.HistoryResult{}, invalid("enrichment cannot continue a query cursor")
	}
	if r.Enrich {
		s, err := e.snapshot(ctx, r.Query)
		if err != nil {
			return model.HistoryResult{}, err
		}
		st, err := s.Status(ctx, model.StatusRequest{Root: r.Root})
		s.Close()
		if err != nil {
			return model.HistoryResult{}, err
		}
		if !st.Indexed {
			return model.HistoryResult{}, &model.APIError{Code: model.NotIndexed, Message: "scan source before enriching history"}
		}
		m, err := e.store.Manifest(ctx, model.Query{Root: r.Root, Revision: st.Revision})
		if err != nil {
			return model.HistoryResult{}, err
		}
		refs := []model.RefName{}
		if r.Ref != "" {
			refs = append(refs, r.Ref)
		} else {
			for _, ref := range m.Refs {
				refs = append(refs, ref.Name)
			}
		}
		mode := r.Mode
		if mode == "" {
			mode = model.HistoryMerge
		}
		batch, err := e.history.Collect(ctx, model.HistoryCollectRequest{Root: r.Root, Refs: refs, BaseRefs: m.Refs, Policy: m.HistoryPolicy, Mode: mode, MaxCommits: r.MaxCommits})
		if err != nil {
			return model.HistoryResult{}, err
		}
		if e.beforeHistoryCommit != nil {
			if err := e.beforeHistoryCommit(); err != nil {
				return model.HistoryResult{}, err
			}
		}
		rev, err := e.store.PublishHistory(ctx, e.root, st.Revision, batch)
		if err != nil {
			return model.HistoryResult{}, err
		}
		published = rev
		if e.afterHistoryCommit != nil {
			e.afterHistoryCommit()
		}
		var complete context.CancelFunc
		ctx, complete = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer complete()
		r.Revision = rev
		r.Enrich = false
		r.Mode = ""
		r.MaxCommits = 0
	}
	s, err := e.snapshot(ctx, r.Query)
	if err != nil {
		return model.HistoryResult{}, err
	}
	defer s.Close()
	return s.History(ctx, r)
}
func versions() model.Versions {
	return model.Versions{Grammar: extract.GrammarVersion, Extractor: extract.Version, Resolver: extract.ResolverVersion, Ranking: "fts5-bm25-v1", Ignore: "git-standard-and-explicit-globs-v2"}
}
func configuration(r model.ScanRequest, tags *tagger) model.Digest {
	exclusions := append([]string{}, r.Exclusions...)
	sort.Strings(exclusions)
	exclusions = compact(exclusions)
	overrides := map[string]string{}
	for k, v := range r.LanguageOverrides {
		overrides[k] = v
	}
	b, _ := json.Marshal(struct {
		Schema     string
		Exclusions []string
		Overrides  map[string]string
		Versions   model.Versions
		Overview   string
	}{"engine-config-v2", exclusions, overrides, versions(), overview.Version})
	if tags != nil {
		b = append(b, tags.signature...)
	}
	return model.HashContent(b)
}
func compact(s []string) []string {
	out := s[:0]
	for _, v := range s {
		if len(out) == 0 || out[len(out)-1] != v {
			out = append(out, v)
		}
	}
	return out
}
func eligible(f model.FileRecord) bool {
	return f.Kind == model.Regular && (f.Disposition == model.DispositionIndexed || f.Disposition == model.DispositionUnsupported || f.Disposition == model.DispositionTextOnly)
}
func (e *Engine) Scan(ctx context.Context, r model.ScanRequest) (model.ScanResult, error) {
	tags := startTags(ctx)
	if tags == nil {
		return e.scan(ctx, r, nil)
	}
	out, err := e.scan(ctx, r, tags)
	tags.close()
	if !errors.Is(err, errTags) || ctx.Err() != nil {
		return out, err
	}
	// Do not cache a partially supplemented scan under a successful tool signature.
	out, err = e.scan(ctx, r, nil)
	if err == nil {
		out.Diagnostics = append(out.Diagnostics, model.Diagnostic{Severity: model.Warning, Code: "ctags_failed", Message: "Universal Ctags failed. Retried with Tree-sitter alone."})
	}
	return out, err
}
func (e *Engine) scan(ctx context.Context, r model.ScanRequest, tags *tagger) (out model.ScanResult, err error) {
	model.ReportProgress(ctx, model.Progress{Phase: "Discovering source files (Git ignore rules enabled)"})
	committed := false
	var published model.Revision
	defer func() {
		if committed && err != nil {
			err = &model.APIError{Code: model.IOFailure, Message: "scan published but completion failed", CurrentRevision: published}
		}
		if !committed && ctx.Err() != nil && err != nil {
			out = model.ScanResult{}
			err = &model.APIError{Code: model.Canceled, Message: "scan canceled"}
		}
	}()
	if r.Workers < 0 || r.Workers > 4 {
		return out, invalid("workers must be 0 (automatic) or 1 to 4")
	}
	r.Exclusions = compactSorted(r.Exclusions)
	for path := range r.LanguageOverrides {
		if err := model.Path(path).Validate(); err != nil {
			return out, invalid("language override requires root-relative file path")
		}
	}
	st, err := e.Status(ctx, model.StatusRequest{Root: r.Root})
	if err != nil {
		return out, err
	}
	pub, err := e.store.BeginScan(ctx, e.root, st.Revision)
	if err != nil {
		return out, err
	}
	defer pub.Abort(context.Background())
	prior, records := pub.Previous()
	m := model.Manifest{Versions: versions(), Configuration: configuration(r, tags), Refs: prior.Refs, HistoryPolicy: prior.HistoryPolicy}
	compatible := prior.Configuration == m.Configuration && prior.Versions == m.Versions
	var previous []model.FileRecord
	if compatible {
		previous = records
	}
	old := make(map[model.Path]model.FileRecord, len(records))
	for _, f := range records {
		old[f.Path] = f
	}
	out.Deleted = int64(len(records))
	pipeline := newPipeline(ctx, r.Workers, pub, &m)
	defer pipeline.close()
	inv, err := scan.New(scan.Options{Previous: previous, TrustCachedLanguage: true, Versions: m.Versions, DetectLanguage: detectLanguage}).Scan(ctx, r, func(in model.FileInput) error {
		out.Discovered++
		if out.Discovered == 1 || out.Discovered%25 == 0 {
			model.ReportProgress(ctx, model.Progress{Phase: "Indexing source files", FilesDone: out.Discovered})
		}
		if in.Content != nil {
			out.Read++
		}
		prev, ok := old[in.File.Path]
		if ok {
			out.Deleted--
		}
		// Binary records carry hashes and metadata only.
		searchableReuse := eligible(in.File) && eligible(prev)
		binaryReuse := in.File.Kind == model.Regular && prev.Kind == model.Regular && in.File.Disposition == model.DispositionBinary && prev.Disposition == model.DispositionBinary
		sameMetadata := ok && in.File.Disposition == model.DispositionSkipped && prev.Disposition == in.File.Disposition && prev.Kind == in.File.Kind && prev.Size == in.File.Size && prev.Reason == in.File.Reason
		if compatible && ok && (searchableReuse || binaryReuse || sameMetadata) && in.File.Content == prev.Content {
			prev.Stat = in.File.Stat
			// Reused counts searchable fact reuse, excluding binary metadata.
			if searchableReuse {
				out.Reused++
			}
			return pipeline.reuse(prev)
		}
		var extra []extract.Tag
		if tags != nil && eligible(in.File) {
			var err error
			extra, err = tags.tags(in)
			if err != nil {
				return err
			}
		}
		return pipeline.submit(in, extra)
	})
	if err != nil {
		return model.ScanResult{}, err
	}
	if !inv.Complete {
		return model.ScanResult{}, errors.New("incomplete inventory")
	}
	if err = pipeline.finish(); err != nil {
		return model.ScanResult{}, err
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	model.ReportProgress(ctx, model.Progress{Phase: "Resolving relationships", FilesDone: out.Discovered, FilesTotal: out.Discovered})
	if e.beforeCommit != nil {
		if err = e.beforeCommit(); err != nil {
			return model.ScanResult{}, err
		}
	}

	rev, err := pub.CommitScan(ctx, m)
	if err != nil {
		return model.ScanResult{}, err
	}
	committed = true
	published = rev
	if e.afterCommit != nil {
		e.afterCommit()
	}
	var complete context.CancelFunc
	ctx, complete = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer complete()
	out.Meta = model.Meta{Root: e.root, Revision: rev}
	s, err := e.snapshot(ctx, model.Query{Root: r.Root, Revision: rev})
	if err != nil {
		return out, err
	}
	defer s.Close()
	status, err := s.Status(ctx, model.StatusRequest{Root: r.Root})
	if err == nil {
		out.Meta = status.Meta
		out.Health = status.Health
	}
	return out, err
}

func fileError(path model.Path, err error) error {
	var api *model.APIError
	if errors.As(err, &api) {
		copy := *api
		copy.Message = fmt.Sprintf("%q: %s", path, api.Message)
		return &copy
	}
	return fmt.Errorf("%q: %w", path, err)
}

// Facts and Manifest are maintenance/QA helpers, not extra CLI or MCP query operations.
func (e *Engine) Facts(ctx context.Context) ([]model.FileFacts, error) {
	return e.store.Facts(ctx, model.Query{Root: e.root.AbsolutePath})
}
func (e *Engine) Manifest(ctx context.Context) (model.Manifest, error) {
	return e.store.Manifest(ctx, model.Query{Root: e.root.AbsolutePath})
}
func (e *Engine) GC(ctx context.Context) error { return e.store.GC(ctx) }

var verilogModule = regexp.MustCompile(`(?m)^[ \t]*(?:module|macromodule)[ \t]+[a-zA-Z_]`)

func detectLanguage(path model.Path, content []byte) string {
	if strings.HasSuffix(string(path), ".v") && verilogModule.Match(content) && bytes.Contains(content, []byte("endmodule")) {
		return "verilog"
	}
	ent := grammars.DetectLanguage(string(path))
	if ent == nil {
		line, _, _ := strings.Cut(string(content), "\n")
		ent = grammars.DetectLanguageByShebang(line)
	}
	if ent != nil {
		return ent.Name
	}
	return ""
}

func compactSorted(in []string) []string {
	s := append([]string{}, in...)
	sort.Strings(s)
	return compact(s)
}
