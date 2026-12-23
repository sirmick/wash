package engine

import (
	"context"
	"runtime"
	"sync"

	"github.com/sirmick/wash/codeindex/extract"
	"github.com/sirmick/wash/codeindex/model"
	"github.com/sirmick/wash/codeindex/store"
)

// Read in scanner order, parallelize only parsing/validation/compression, and
// drain in the original order. Both the backlog and concurrent parsers are
// bounded. Reused entries need no parsing and never cross the worker queue.
type task struct {
	tags     []extract.Tag
	input    model.FileInput
	prepared *store.Prepared
	record   model.FileRecord
	err      error
	done     chan struct{}
}
type pipeline struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	pub    *store.Publication
	m      *model.Manifest
	work   chan *task
	queue  []*task
	bytes  int64
}

func newPipeline(parent context.Context, n int, pub *store.Publication, m *model.Manifest) *pipeline {
	if n == 0 {
		n = min(4, runtime.GOMAXPROCS(0))
	}
	ctx, cancel := context.WithCancel(parent)
	p := &pipeline{ctx: ctx, cancel: cancel, pub: pub, m: m, work: make(chan *task, 4*n)}
	for i := 0; i < n; i++ {
		p.wg.Go(func() {
			extractor := extract.New()
			for t := range p.work {
				if ctx.Err() != nil {
					return
				}
				f := model.FileFacts{File: t.input.File, Versions: t.input.Versions}
				if eligible(f.File) {
					f, t.err = extractor.Extract(ctx, t.input)
					if t.err == nil {
						t.err = extract.Supplement(ctx, &f, t.input.Content, t.tags)
					}
				}
				if t.err == nil {
					t.prepared, t.err = store.Prepare(t.input, f)
				}
				t.record = f.File
				close(t.done)
			}
		})
	}
	return p
}
func (p *pipeline) close() { p.cancel(); close(p.work); p.wg.Wait() }
func (p *pipeline) append(v model.FileRecord) {
	p.m.Files = append(p.m.Files, model.ManifestFile{Path: v.Path, Kind: v.Kind, Source: v.Source, Content: v.Content, Language: v.Language, Mode: v.Stat.Mode, Disposition: v.Disposition, Reason: v.Reason, ExclusionReason: v.ExclusionReason})
}
func (p *pipeline) reuse(f model.FileRecord) error {
	if err := p.pub.Reuse(p.ctx, f); err != nil {
		return fileError(f.Path, err)
	}
	p.append(f)
	return nil
}
func (p *pipeline) submit(in model.FileInput, tags []extract.Tag) error {
	for len(p.queue) > 0 && (len(p.queue) >= cap(p.work) || p.bytes+int64(len(in.Content)) > 32<<20) {
		if err := p.drain(); err != nil {
			return err
		}
	}
	t := &task{input: in, tags: tags, done: make(chan struct{})}
	p.bytes += int64(len(in.Content))
	p.queue = append(p.queue, t)
	select {
	case p.work <- t:
		return nil
	case <-p.ctx.Done():
		return p.ctx.Err()
	}
}
func (p *pipeline) drain() error {
	t := p.queue[0]
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-t.done:
	}
	p.queue[0] = nil
	p.queue = p.queue[1:]
	p.bytes -= int64(len(t.input.Content))
	if t.err != nil {
		return fileError(t.input.File.Path, t.err)
	}
	if err := p.pub.Stage(p.ctx, t.prepared); err != nil {
		return fileError(t.record.Path, err)
	}
	p.append(t.record)
	return nil
}
func (p *pipeline) finish() error {
	for len(p.queue) > 0 {
		if err := p.drain(); err != nil {
			return err
		}
	}
	return nil
}
