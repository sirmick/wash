package sourcegraphd

import (
	"context"
	"encoding/json"
	"fmt"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/pkg/sdk"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"
)

type NativeOpenFunc func(context.Context, *sdk.Bus, p.Binding, p.Location) (string, *p.APIError)
type ManagerOptions struct {
	StateDir, SocketPath, WorkerPath          string
	NativeOpen                                NativeOpenFunc
	Bus                                       *sdk.Bus
	Now                                       func() time.Time
	MaxWorkers, MaxReads, MaxJobs, MaxDurable int
	IdleTimeout, ResultTTL, DurableTTL        time.Duration
	IdleInhibit                               func(bool)
	Event                                     func(string, p.Job)
}
type jobRecord struct {
	Job      p.Job  `json:"job"`
	Owner    string `json:"owner"`
	Mutation bool   `json:"mutation"`
	cancel   context.CancelFunc
}
type workerSlot struct {
	init          sync.Mutex
	child         *child
	active, reads int
	used          time.Time
}
type Manager struct {
	lockFile    *os.File
	mu          sync.Mutex
	idleMu      sync.Mutex
	opts        ManagerOptions
	now         func() time.Time
	bindings    map[string]*grant
	tokens      map[string]credential
	jobs        map[string]*jobRecord
	workers     map[string]*workerSlot
	subscribers map[string]map[string]bool
	writer      string
	closed      bool
	wg          sync.WaitGroup
}

func NewManager(o ManagerOptions) (*Manager, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxWorkers == 0 {
		o.MaxWorkers = 4
	}
	if o.MaxReads == 0 {
		o.MaxReads = 2
	}
	if o.MaxJobs == 0 {
		o.MaxJobs = 256
	}
	if o.MaxDurable == 0 {
		o.MaxDurable = 64
	}
	if o.IdleTimeout == 0 {
		o.IdleTimeout = 2 * time.Minute
	}
	if o.ResultTTL == 0 {
		o.ResultTTL = 10 * time.Minute
	}
	if o.DurableTTL == 0 {
		o.DurableTTL = 24 * time.Hour
	}
	if o.StateDir == "" {
		return nil, fmt.Errorf("private state directory required")
	}
	if e := os.MkdirAll(o.StateDir, 0700); e != nil {
		return nil, e
	}
	if st, e := os.Lstat(o.StateDir); e != nil || !st.IsDir() {
		return nil, fmt.Errorf("state directory must be a real directory")
	}
	if e := os.Chmod(o.StateDir, 0700); e != nil {
		return nil, e
	}
	if o.SocketPath == "" {
		o.SocketPath = filepath.Join(o.StateDir, "source.sock")
	}
	m := &Manager{opts: o, now: o.Now, bindings: map[string]*grant{}, tokens: map[string]credential{}, jobs: map[string]*jobRecord{}, workers: map[string]*workerSlot{}, subscribers: map[string]map[string]bool{}}
	lock, e := openStateRegular(filepath.Join(o.StateDir, "service.lock"), os.O_CREATE|os.O_RDWR)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		lock.Close()
		return nil, fmt.Errorf("Source service state already owned: %w", e)
	}
	m.lockFile = lock
	initialized := false
	defer func() {
		if !initialized {
			m.Close()
		}
	}()
	raw, e := readState(filepath.Join(o.StateDir, "jobs.json"))
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	if len(raw) > 0 {
		var records []*jobRecord
		if e = json.Unmarshal(raw, &records); e != nil {
			return nil, e
		}
		for _, r := range records {
			if r.Job.State == "running" || r.Job.State == "queued" {
				r.Job.State = "failed"
				r.Job.Error = api("io_failure", "service interrupted; publication outcome unknown")
				r.Job.OutcomeUnknown = true
				r.Job.FinishedAt = m.now().Format(time.RFC3339Nano)
				r.Job.Sequence++
			}
			r.Job.ResultUnavailable = true
			m.jobs[r.Job.ID] = r
		}
	}
	m.sweepLocked()
	if e = m.persistLocked(); e != nil {
		m.Close()
		return nil, e
	}
	initialized = true
	return m, nil
}
func (m *Manager) Call(who Principal, r p.CallRequest) p.CallResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
	if m.closed {
		return p.CallResponse{Error: api("host_unavailable", "service closed")}
	}
	encoded, err := json.Marshal(p.Frame{V: p.Version, Type: "call", ID: "000000000000000000000000000000000000000000000000", Operation: r.Operation, Arguments: r.Arguments})
	if err != nil || len(encoded) > p.MaxFrameBytes {
		return p.CallResponse{Error: api("resource_exhausted", "source call exceeds frame capacity")}
	}
	g, e := m.authorize(who, r.BindingID)
	if e != nil {
		return p.CallResponse{Error: e}
	}
	// Keep job ownership, polling and revocation on the session grant.
	// Only the worker and its server-selected cache vary by checkout.
	binding := g.binding
	workerKey := r.BindingID
	if who.Sender.AppID == "com.wash.agentd" {
		var selector struct {
			Root string `json:"root"`
		}
		if json.Unmarshal(r.Arguments, &selector) != nil {
			return p.CallResponse{Error: api("invalid_argument", "invalid root")}
		}
		if selector.Root != "" && selector.Root != binding.Root {
			if !p.WithinRoot(binding.Root, selector.Root) {
				return p.CallResponse{Error: api("invalid_argument", "root outside session")}
			}
			index, err := rootIndex(selector.Root, binding.Root)
			if err != nil {
				return p.CallResponse{Error: api("invalid_argument", "invalid descendant directory")}
			}
			binding.Root, binding.Index = selector.Root, index
			workerKey += "\x00" + index + "\x00" + binding.Root
		}
	}
	mut, e := admission(binding, r.Operation, r.Arguments)
	if e != nil {
		return p.CallResponse{Error: e}
	}
	busy := func(active string) p.CallResponse {
		return p.CallResponse{Error: &p.APIError{Code: "busy", Message: "executor at capacity", Retryable: true}, ActiveJobID: active}
	}
	if mut && m.writer != "" {
		active := ""
		if j := m.jobs[m.writer]; j != nil && j.Owner == g.owner {
			active = m.writer
		}
		return busy(active)
	}
	if len(m.jobs) >= m.opts.MaxJobs {
		var oldest *jobRecord
		for _, j := range m.jobs {
			if j.Job.State != "running" && (oldest == nil || j.Job.StartedAt < oldest.Job.StartedAt) {
				oldest = j
			}
		}
		if oldest == nil {
			return busy("")
		}
		delete(m.jobs, oldest.Job.ID)
	}
	slot := m.workers[workerKey]
	if slot == nil {
		if len(m.workers) >= m.opts.MaxWorkers {
			var oldest string
			for id, w := range m.workers {
				if w.active == 0 && (oldest == "" || w.used.Before(m.workers[oldest].used)) {
					oldest = id
				}
			}
			if oldest == "" {
				return busy("")
			}
			if m.workers[oldest].child != nil {
				m.workers[oldest].child.Close()
			}
			delete(m.workers, oldest)
		}
		slot = &workerSlot{used: m.now()}
		m.workers[workerKey] = slot
	}
	if !mut && slot.reads >= m.opts.MaxReads {
		return busy("")
	}
	ctx, cancel := context.WithCancel(context.Background())
	id := opaque()
	j := &jobRecord{Job: p.Job{ID: id, BindingID: r.BindingID, Operation: r.Operation, State: "running", Sequence: 1, StartedAt: m.now().Format(time.RFC3339Nano)}, Owner: g.owner, Mutation: mut, cancel: cancel}
	m.jobs[id] = j
	slot.active++
	if mut {
		m.writer = id
	} else {
		slot.reads++
	}
	if e := m.persistLocked(); e != nil {
		delete(m.jobs, id)
		slot.active--
		if mut {
			m.writer = ""
		} else {
			slot.reads--
		}
		cancel()
		return p.CallResponse{Error: api("io_failure", "cannot persist job admission")}
	}

	m.wg.Add(1)
	go m.execute(ctx, binding, r, j, slot)
	result := j.Job
	return p.CallResponse{Job: &result}
}
func (m *Manager) execute(ctx context.Context, b p.Binding, r p.CallRequest, j *jobRecord, w *workerSlot) {
	defer m.wg.Done()
	m.updateIdle()
	// Initialization is serialized per worker; pipe calls themselves are concurrent.
	c, e := m.childFor(b, w)
	var result json.RawMessage
	var domain *p.APIError
	if e == nil {
		result, domain, e = c.Call(ctx, j.Job.ID, r.Operation, r.Arguments, func(raw json.RawMessage) {
			// Coalesce progress in the existing job snapshot. Polling clients
			// receive updates without blocking the worker on a slow SDK viewer.
			if len(raw) > 4096 {
				return
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if j.Job.State == "running" {
				j.Job.Progress = append(json.RawMessage(nil), raw...)
				j.Job.Sequence++
			}
		})
	}
	m.mu.Lock()
	j.cancel()
	j.Job.FinishedAt = m.now().Format(time.RFC3339Nano)
	j.Job.Sequence++
	j.Job.State = "succeeded"
	j.Job.Result = result
	j.Job.Error = domain
	if j.Mutation && domain == nil && e == nil {
		var meta struct {
			Revision string `json:"revision"`
		}
		if json.Unmarshal(result, &meta) == nil {
			j.Job.Revision = meta.Revision
		}
	}
	if e != nil {
		j.Job.Error = api("io_failure", "worker transport failed; operation outcome unknown")
		j.Job.OutcomeUnknown = true
	}
	if j.Job.Error != nil {
		j.Job.State = "failed"
		if j.Job.Error.Code == "canceled" {
			j.Job.State = "canceled"
		}
	}
	w.active--
	w.used = m.now()
	if j.Mutation {
		m.writer = ""
	} else {
		w.reads--
	}
	if err := m.persistLocked(); err != nil {
		j.Job.Error = api("io_failure", "cannot record terminal outcome")
		j.Job.State = "failed"
		j.Job.OutcomeUnknown = true
	}
	var recipients []string
	for instance, bindings := range m.subscribers {
		if bindings[b.BindingID] {
			recipients = append(recipients, instance)
		}
	}
	job := j.Job
	m.mu.Unlock()
	m.updateIdle()
	for _, instance := range recipients {
		m.deliverEvent(instance, job)
	}
}

// Event eligibility is linearized under mu immediately before handing the
// event to the transport. A delivery already authorized here is in flight and
// may arrive after concurrent revoke returns; queued/unselected events recheck.
func (m *Manager) deliverEvent(instance string, job p.Job) {
	m.mu.Lock()
	g := m.bindings[job.BindingID]
	allowed := !m.closed && g != nil && g.instances[instance] && m.subscribers[instance][job.BindingID]
	event := m.opts.Event
	m.mu.Unlock()
	if allowed && event != nil {
		event(instance, job)
	}
}
func (m *Manager) updateIdle() {
	if m.opts.IdleInhibit == nil {
		return
	}
	m.idleMu.Lock()
	defer m.idleMu.Unlock()
	m.mu.Lock()
	active := false
	for _, w := range m.workers {
		active = active || w.active > 0
	}
	m.mu.Unlock()
	m.opts.IdleInhibit(active)
}
func (m *Manager) Job(who Principal, id string, cancel bool) p.JobResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
	j := m.jobs[id]
	if j == nil {
		return p.JobResponse{Error: api("invalid_argument", "job unavailable or expired")}
	}
	g, e := m.authorize(who, j.Job.BindingID)
	if e != nil || g.owner != j.Owner {
		return p.JobResponse{Error: api("unsupported", "job not authorized")}
	}
	if cancel && j.cancel != nil {
		j.cancel()
	}
	copy := j.Job
	return p.JobResponse{Job: &copy}
}
func (m *Manager) Subscribe(who Principal, id string, on bool) *p.APIError {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, e := m.authorize(who, id); e != nil {
		return e
	}
	if m.subscribers[who.Sender.InstanceID] == nil {
		m.subscribers[who.Sender.InstanceID] = map[string]bool{}
	}
	if on {
		m.subscribers[who.Sender.InstanceID][id] = true
	} else {
		delete(m.subscribers[who.Sender.InstanceID], id)
	}
	return nil
}
func (m *Manager) Sweep() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked()
	return m.persistLocked()
}
func (m *Manager) sweepLocked() {
	now := m.now()
	for id, w := range m.workers {
		if w.active == 0 && now.Sub(w.used) >= m.opts.IdleTimeout {
			if w.child != nil {
				w.child.Close()
			}
			delete(m.workers, id)
		}
	}
	for id, j := range m.jobs {
		if j.Job.State == "running" {
			continue
		}
		end, _ := time.Parse(time.RFC3339Nano, j.Job.FinishedAt)
		age := now.Sub(end)
		if age >= m.opts.ResultTTL {
			j.Job.Result = nil
			j.Job.ResultUnavailable = true
			if !j.Mutation {
				delete(m.jobs, id)
			}
		}
		if age >= m.opts.DurableTTL {
			delete(m.jobs, id)
		}
	}
	for t, c := range m.tokens {
		if !now.Before(c.expires) {
			delete(m.tokens, t)
		}
	}
}
func (m *Manager) persistLocked() error {
	var rows []*jobRecord
	for _, j := range m.jobs {
		if j.Mutation {
			copy := *j
			if copy.Job.Error != nil && len(copy.Job.Error.Message) > 4096 {
				errCopy := *copy.Job.Error
				errCopy.Message = "error detail unavailable in durable lifecycle record"
				copy.Job.Error = &errCopy
			}
			copy.Job.Result = nil
			copy.Job.Progress = nil
			copy.Job.ResultUnavailable = true
			rows = append(rows, &copy)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Job.StartedAt > rows[j].Job.StartedAt })
	if len(rows) > m.opts.MaxDurable {
		rows = rows[:m.opts.MaxDurable]
	}
	raw, e := json.Marshal(rows)
	if e != nil {
		return e
	}
	return replaceState(m.opts.StateDir, raw, os.Rename)
}
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for _, j := range m.jobs {
		if j.cancel != nil {
			j.cancel()
		}
	}
	for _, w := range m.workers {
		if w.child != nil {
			w.child.Close()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
	if m.lockFile != nil {
		_ = syscall.Flock(int(m.lockFile.Fd()), syscall.LOCK_UN)
		_ = m.lockFile.Close()
	}
}
