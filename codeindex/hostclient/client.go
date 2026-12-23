// Package hostclient connects attached CLI/MCP operations to an authenticated
// Source service over a private Unix socket. It never falls back to local work.
package hostclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sirmick/wash/codeindex/cli"
	"github.com/sirmick/wash/codeindex/hostproto"
	"github.com/sirmick/wash/codeindex/model"
)

type Config struct {
	Socket, Token, BindingID, Root, Index string
	// ExchangeTimeout bounds one HTTP exchange; zero uses ten seconds. This is
	// local transport configuration, not a source argument or cancellation claim.
	ExchangeTimeout time.Duration
}
type ProxyOperations struct {
	client          *http.Client
	transport       *http.Transport
	token           string
	binding         hostproto.Binding
	exchangeTimeout time.Duration
}

var _ model.Operations = (*ProxyOperations)(nil)

func api(code model.ErrorCode, msg string) *model.APIError {
	return &model.APIError{Code: code, Message: msg}
}
func domain(e *hostproto.APIError) *model.APIError {
	if e == nil {
		return nil
	}
	return &model.APIError{Code: model.ErrorCode(e.Code), Message: e.Message, Retryable: e.Retryable, CurrentRevision: model.Revision(e.CurrentRevision)}
}
func FromEnv(ctx context.Context, root, index string) (*ProxyOperations, error) {
	return New(ctx, Config{Socket: os.Getenv("WASH_SOURCE_SOCKET"), Token: os.Getenv("WASH_SOURCE_TOKEN"), BindingID: os.Getenv("WASH_SOURCE_BINDING"), Root: root, Index: index})
}
func Factory(ctx context.Context, c cli.Config) (model.Operations, func() error, error) {
	p, e := FromEnv(ctx, c.Root, c.Index)
	if e != nil {
		return nil, nil, e
	}
	return p, p.Close, nil
}
func New(ctx context.Context, c Config) (*ProxyOperations, error) {
	if !filepath.IsAbs(c.Socket) || c.Token == "" || c.BindingID == "" {
		return nil, api(model.HostUnavailable, "attached Source credentials unavailable")
	}
	if c.ExchangeTimeout < 0 {
		return nil, api(model.InvalidArgument, "exchange timeout must be nonnegative")
	}
	if c.ExchangeTimeout == 0 {
		c.ExchangeTimeout = 10 * time.Second
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	}, DisableCompression: true, MaxConnsPerHost: 4}
	p := &ProxyOperations{exchangeTimeout: c.ExchangeTimeout, transport: transport, token: c.Token, client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("redirect forbidden") }}}
	var response hostproto.BindingResponse
	if e := p.request(ctx, "GET", "/source/binding?binding_id="+url.QueryEscape(c.BindingID), nil, &response); e != nil {
		p.Close()
		if a, ok := e.(*model.APIError); ok && a.Code == model.IOFailure {
			return nil, api(model.HostUnavailable, "Source binding handshake unavailable")
		}
		return nil, e
	}
	if response.Error != nil {
		p.Close()
		return nil, domain(response.Error)
	}
	b := response.Binding
	if b == nil || b.BindingID != c.BindingID || response.APIVersion != hostproto.APIVersion || response.SchemaHash != hostproto.SchemaHash || !filepath.IsAbs(b.Root) || filepath.Clean(b.Root) != b.Root || !filepath.IsAbs(b.Index) || filepath.Clean(b.Index) != b.Index {
		p.Close()
		return nil, api(model.HostUnavailable, "invalid or incompatible Source binding")
	}
	for _, pair := range [][2]string{{c.Root, b.Root}, {c.Index, b.Index}} {
		if pair[0] != "" {
			v, e := filepath.Abs(pair[0])
			if e != nil || v != pair[1] {
				p.Close()
				return nil, api(model.InvalidArgument, "supplied root/index differs from attached binding")
			}
		}
	}
	p.binding = *b
	return p, nil
}
func (p *ProxyOperations) SelectRoot(root string) (string, error) {
	base := p.binding.Root
	if !filepath.IsAbs(root) {
		root = filepath.Join(base, root)
	}
	rel, err := filepath.Rel(base, root)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", api(model.InvalidArgument, "root outside attached folder")
	}
	return filepath.Clean(root), nil
}

func (p *ProxyOperations) Binding() hostproto.Binding { return p.binding }
func (p *ProxyOperations) BoundConfig() (cli.Config, bool) {
	return cli.Config{Root: p.binding.Root, Index: p.binding.Index, Host: "wash"}, p.binding.ReadOnly
}
func (p *ProxyOperations) Close() error { p.transport.CloseIdleConnections(); return nil }
func (p *ProxyOperations) request(ctx context.Context, method, path string, in, out any) error {
	caller := ctx
	ctx, stop := context.WithTimeout(ctx, p.exchangeTimeout)
	defer stop()
	var body io.Reader
	if in != nil {
		b, e := json.Marshal(in)
		if e != nil {
			return api(model.InvalidArgument, "cannot encode Source request")
		}
		if len(b) > hostproto.MaxFrameBytes {
			return api(model.ResourceExhausted, "Source request exceeds limit")
		}
		body = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, "http://source"+path, body)
	if e != nil {
		return api(model.InvalidArgument, "invalid Source request")
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	res, e := p.client.Do(req)
	if e != nil {
		if caller.Err() != nil {
			return caller.Err()
		}
		if ctx.Err() != nil {
			return api(model.IOFailure, "Source exchange deadline exceeded; operation outcome unknown")
		}
		return api(model.IOFailure, "Source connection lost; operation outcome may be unknown")
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return api(model.HostUnavailable, "Source credentials revoked or unavailable")
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, hostproto.MaxFrameBytes+1))
	if e != nil {
		return api(model.IOFailure, "Source response interrupted; outcome may be unknown")
	}
	if len(b) > hostproto.MaxFrameBytes {
		return api(model.ResourceExhausted, "Source response exceeds limit")
	}
	if e = json.Unmarshal(b, out); e != nil {
		return api(model.IOFailure, "invalid Source response; outcome may be unknown")
	}
	// Service errors retain full domain envelopes even on a non-2xx status.
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var envelope struct {
			Error *hostproto.APIError `json:"error"`
		}
		if json.Unmarshal(b, &envelope) == nil && envelope.Error != nil {
			return domain(envelope.Error)
		}
		return api(model.IOFailure, "Source HTTP failure; outcome may be unknown")
	}
	return nil
}
func (p *ProxyOperations) call(ctx context.Context, operation string, request, response any) error {
	raw, e := json.Marshal(request)
	if e != nil {
		return api(model.InvalidArgument, e.Error())
	}
	var scope struct {
		Root   string `json:"root"`
		Enrich bool   `json:"enrich"`
	}
	if e = json.Unmarshal(raw, &scope); e != nil {
		return e
	}
	if root, err := p.SelectRoot(scope.Root); err != nil || root != scope.Root {
		return api(model.InvalidArgument, "request root differs from attached binding")
	}
	if p.binding.ReadOnly && (operation == "scan" || operation == "open" || (operation == "history" && scope.Enrich)) {
		return api(model.UnsupportedOperation, "operation disabled in read-only binding")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	var accepted hostproto.CallResponse
	if e = p.request(context.WithoutCancel(ctx), "POST", "/source/call", hostproto.CallRequest{BindingID: p.binding.BindingID, Operation: operation, Arguments: raw}, &accepted); e != nil {
		return e
	}
	if accepted.Error != nil {
		return domain(accepted.Error)
	}
	job := accepted.Job
	if e = p.checkJob(job, "", operation); e != nil {
		return e
	}
	id := job.ID
	for {
		done, err := terminal(job, response)
		if done {
			return err
		}
		select {
		case <-ctx.Done():
			return p.cancelAndWait(id, operation, response)
		case <-time.After(25 * time.Millisecond):
		}
		var polled hostproto.JobResponse
		if e = p.request(ctx, "GET", "/source/jobs/"+url.PathEscape(id), nil, &polled); e != nil {
			if ctx.Err() != nil {
				return p.cancelAndWait(id, operation, response)
			}
			return e
		}
		if polled.Error != nil {
			return domain(polled.Error)
		}
		if e = p.checkJob(polled.Job, id, operation); e != nil {
			return e
		}
		job = polled.Job
	}
}
func (p *ProxyOperations) checkJob(j *hostproto.Job, id, op string) error {
	if j == nil || j.ID == "" || (id != "" && j.ID != id) || j.BindingID != p.binding.BindingID || j.Operation != op {
		return api(model.IOFailure, "Source returned mismatched job")
	}
	return nil
}
func terminal(j *hostproto.Job, out any) (bool, error) {
	if j.OutcomeUnknown {
		return true, api(model.IOFailure, "Source operation outcome unknown; inspect status before retrying")
	}
	if j.ResultUnavailable {
		return true, api(model.IOFailure, "Source result unavailable; no result can be reconstructed")
	}
	switch j.State {
	case "queued", "running":
		if len(j.Result) > 0 || j.Error != nil {
			return true, api(model.IOFailure, "nonterminal Source job has terminal payload")
		}
		return false, nil
	case "succeeded":
		if j.Error != nil || len(j.Result) == 0 || string(j.Result) == "null" {
			return true, api(model.IOFailure, "Source success result unavailable")
		}
		if e := json.Unmarshal(j.Result, out); e != nil {
			return true, api(model.IOFailure, "invalid Source operation result")
		}
		return true, nil
	case "failed", "canceled":
		if j.Error == nil || len(j.Result) > 0 {
			return true, api(model.IOFailure, "invalid Source failure result")
		}
		return true, domain(j.Error)
	default:
		return true, api(model.IOFailure, "invalid Source job state")
	}
}

// A disconnect detaches at the server. Only explicit operation-context
// cancellation sends cancellation, once, then observes the actual terminal race.
func (p *ProxyOperations) cancelAndWait(id, op string, out any) error {
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	var reply hostproto.JobResponse
	if e := p.request(ctx, "POST", "/source/jobs/"+url.PathEscape(id)+"/cancel", nil, &reply); e != nil {
		return api(model.IOFailure, "cancellation outcome unknown")
	}
	for {
		if reply.Error != nil {
			return domain(reply.Error)
		}
		if e := p.checkJob(reply.Job, id, op); e != nil {
			return e
		}
		if done, e := terminal(reply.Job, out); done {
			return e
		}
		select {
		case <-ctx.Done():
			return api(model.IOFailure, "cancellation outcome unknown; job may still complete")
		case <-time.After(25 * time.Millisecond):
		}
		if e := p.request(ctx, "GET", "/source/jobs/"+url.PathEscape(id), nil, &reply); e != nil {
			return api(model.IOFailure, "cancellation outcome unknown")
		}
	}
}

// Keep secrets out of default formatting/logging of the client value.
func (p *ProxyOperations) String() string { return "Source proxy (credentials redacted)" }

func (p *ProxyOperations) Overview(ctx context.Context, r model.OverviewRequest) (out model.OverviewResult, err error) {
	err = p.call(ctx, "overview", r, &out)
	return
}

func (p *ProxyOperations) Inspect(ctx context.Context, r model.InspectRequest) (out model.InspectResult, err error) {
	err = p.call(ctx, "inspect", r, &out)
	return
}

func (p *ProxyOperations) Search(ctx context.Context, r model.SearchRequest) (out model.SearchResult, err error) {
	err = p.call(ctx, "search", r, &out)
	return
}

func (p *ProxyOperations) Related(ctx context.Context, r model.RelatedRequest) (out model.RelatedResult, err error) {
	err = p.call(ctx, "related", r, &out)
	return
}

func (p *ProxyOperations) History(ctx context.Context, r model.HistoryRequest) (out model.HistoryResult, err error) {
	err = p.call(ctx, "history", r, &out)
	return
}

func (p *ProxyOperations) Status(ctx context.Context, r model.StatusRequest) (out model.StatusResult, err error) {
	err = p.call(ctx, "status", r, &out)
	return
}

func (p *ProxyOperations) Scan(ctx context.Context, r model.ScanRequest) (out model.ScanResult, err error) {
	err = p.call(ctx, "scan", r, &out)
	return
}

func (p *ProxyOperations) Open(ctx context.Context, r model.OpenRequest) (out model.OpenResult, err error) {
	err = p.call(ctx, "open", r, &out)
	return
}
