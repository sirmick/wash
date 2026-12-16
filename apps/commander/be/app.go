// Package commander owns passive desktop organization. Its scheduler
// uses the selected agent catalog or the existing one-shot provider.
// Short title hints flow through hostgw. The detailed report is private
// to the Commander window on this router.
package commander

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/sirmick/wash/internal/places"
	"github.com/sirmick/wash/internal/version"
	"github.com/sirmick/wash/pkg/apps/registry"
	"github.com/sirmick/wash/pkg/inference"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

const AppID = "com.wash.commander"

// Who may change the settings or ask for a tick: the session app (its
// rail toggle goes through its own BE) and Settings. Attested senders
// only — a FE cannot reach this directly.
var settingsCallers = map[string]bool{"com.wash.session": true, "com.wash.settings": true}

var def *sdk.AppDef

func init() {
	def = &sdk.AppDef{
		Manifest: sdk.Manifest{
			ID: AppID, Name: "Mission Commander", Version: version.Version,
			ProtocolVersion: sdk.ProtocolVersion,
			Surface:         sdk.SurfaceBackground, Instancing: sdk.InstancingSingleton,
			Capabilities: []string{sdk.CapObserve, sdk.CapActivityNote},
			// Up with the router, so a person's switch is honoured from the
			// first attach; idle costs a sleeping goroutine while off.
			AutostartAtBoot: true,
			Observation:     sdk.ObservationNone,
		},
		OnReady: onReady,
		OnInstanceGone: func(_ *sdk.Conn, _ string, id string) {
			schedMu.Lock()
			s := sched
			schedMu.Unlock()
			if s != nil {
				s.d.org.forget(id)
				s.d.publish(s.state())
			}
		},
	}
	registry.Register(&registry.App{Name: "wash-commander", Manifest: def.Manifest, Run: run})
}

func Def() *sdk.AppDef              { return def }
func run(ctx context.Context) error { return sdk.Run(ctx, def) }

// setReq is a partial update: only the fields present change.
type setReq struct {
	TurnThreshold  *int      `json:"turn_threshold,omitempty"`
	Catalog        *string   `json:"catalog,omitempty"`
	Model          *string   `json:"model,omitempty"`
	OriginalTitles *bool     `json:"original_titles,omitempty"`
	Disabled       *[]string `json:"disabled,omitempty"`
	InputKiB       *int      `json:"input_kib,omitempty"`

	Automatic     *bool `json:"automatic,omitempty"`
	Hosted        *bool `json:"hosted,omitempty"`
	IntervalSec   *int  `json:"interval_sec,omitempty"`
	BudgetPerHour *int  `json:"budget_per_hour,omitempty"`
	BatchMax      *int  `json:"batch_max,omitempty"`
}

var (
	schedMu sync.Mutex
	sched   *scheduler
)

func onReady(c *sdk.Conn, instanceID string, _ uint32) {
	log.Printf("wash-commander ready instance=%s", instanceID)
	settings, err := loadSettings()
	if err != nil {
		log.Printf("wash-commander: config: %v; using defaults", err)
	}
	bus := sdk.NewBus(c)
	client := inference.NewClient(bus)
	org := newOrganization(bus)
	states := sdk.NewStateService(bus, State{Settings: settings}, sdk.WithSubscribeGate(func(from wire.Sender) bool { return settingsCallers[from.AppID] || from.AppID == "com.wash.hostgw" }))

	// Every round trip to the router is bounded: a verb that goes
	// unanswered must cost one tick, never the loop.
	const routerGrace = 10 * time.Second
	s := newScheduler(deps{
		org: org, bus: bus,
		roster: func(ctx context.Context) (sdk.Roster, error) {
			ctx, cancel := context.WithTimeout(ctx, routerGrace)
			defer cancel()
			return c.ObserveRoster(ctx)
		},
		observe: func(ctx context.Context, id string) (wire.Observation, error) {
			ctx, cancel := context.WithTimeout(ctx, routerGrace)
			defer cancel()
			return c.Observe(ctx, id, 0)
		},
		gen: client,
		provider: func(ctx context.Context) (ProviderInfo, error) {
			in, err := client.Info(ctx)
			if err != nil {
				return ProviderInfo{}, err
			}
			return ProviderInfo{Connection: in.Connection, Adapter: in.Adapter, Model: in.Model, Local: in.Local, Available: in.Available, Detail: in.Detail}, nil
		},
		note:    c.Note,
		publish: func(st State) { states.Mutate(func(cur *State) { *cur = org.publish(st) }) },
		logf:    log.Printf,
	}, settings)
	schedMu.Lock()
	sched = s
	schedMu.Unlock()

	sdk.HandleFromVoid(bus, "commander.set", func(_ *sdk.Conn, _ string, req setReq, from wire.Sender) error {
		if !settingsCallers[from.AppID] {
			log.Printf("wash-commander: set refused from=%s", from.AppID)
			return nil
		}
		cur := s.state().Settings
		if from.AppID == "com.wash.settings" {
			if req.TurnThreshold != nil {
				cur.TurnThreshold = *req.TurnThreshold
			}
			if req.Catalog != nil {
				cur.Catalog = *req.Catalog
			}
			if req.Model != nil {
				cur.Model = *req.Model
			}
			if req.InputKiB != nil {
				cur.InputKiB = *req.InputKiB
			}
			if req.Disabled != nil {
				cur.Disabled = *req.Disabled
			}
		}
		if req.OriginalTitles != nil {
			cur.OriginalTitles = *req.OriginalTitles
		}
		if req.Automatic != nil {
			cur.Automatic = *req.Automatic
		}
		if req.Hosted != nil {
			cur.Hosted = *req.Hosted
		}
		if req.IntervalSec != nil {
			cur.IntervalSec = *req.IntervalSec
		}
		if req.BudgetPerHour != nil {
			cur.BudgetPerHour = *req.BudgetPerHour
		}
		if req.BatchMax != nil {
			cur.BatchMax = *req.BatchMax
		}
		cur = cur.normalised()
		if err := saveSettings(cur); err != nil {
			log.Printf("wash-commander: save: %v", err)
			return bus.EmitTo(wire.Recipient{InstanceID: from.InstanceID}, "commander.error", map[string]string{"msg": err.Error()})
		}
		log.Printf("wash-commander: set automatic=%v hosted=%v interval=%ds budget=%d/h batch=%d by=%s", cur.Automatic, cur.Hosted, cur.IntervalSec, cur.BudgetPerHour, cur.BatchMax, from.AppID)
		s.setSettings(cur)
		return nil
	})
	// The shell forwards only a journal sequence, never message bodies.
	sdk.HandleFromVoid(bus, "commander.turn", func(_ *sdk.Conn, _ string, r struct {
		Seq uint64 `json:"seq"`
	}, from wire.Sender) error {
		if from.AppID == "com.wash.session" {
			s.turn(r.Seq)
		}
		return nil
	})
	// A tick now, dedup and budget still applying — the "Brief now"
	// button, and a test's way of not waiting for the cadence.
	sdk.HandleFromVoid(bus, "commander.run", func(_ *sdk.Conn, _ string, _ struct{}, from wire.Sender) error {
		if !settingsCallers[from.AppID] {
			return nil
		}
		s.kick()
		return nil
	})

	sdk.HandleFromVoid(bus, places.MsgGroup, func(_ *sdk.Conn, _ string, r places.GroupNotice, from wire.Sender) error {
		changed, excluded := org.link(from, r.Group)
		if changed {
			if excluded {
				s.interrupt()
			}
			s.d.publish(s.state())
		}
		return nil
	})
	sdk.HandleFromVoid(bus, "commander.view", func(_ *sdk.Conn, _ string, _ struct{}, from wire.Sender) error {
		if from.AppID == viewerID {
			org.Lock()
			org.viewer = from.InstanceID
			org.Unlock()
			org.publish(s.state())
		}
		return nil
	})
	sdk.HandleFromVoid(bus, "commander.edit", func(_ *sdk.Conn, _ string, e edit, from wire.Sender) error {
		if from.AppID == "com.wash.session" && e.Pin != nil {
			e = edit{Instance: e.Instance, Pin: e.Pin}
		} else if from.AppID != viewerID {
			return nil
		}
		if err := org.apply(e); err != nil {
			return bus.EmitTo(wire.Recipient{InstanceID: from.InstanceID}, "commander.error", map[string]string{"msg": err.Error()})
		}
		if e.Excluded != nil || e.Project != nil {
			s.interrupt()
		}
		s.d.publish(s.state())
		return nil
	})
	sdk.HandleFromVoid(bus, "commander.refresh", func(_ *sdk.Conn, _ string, _ struct{}, from wire.Sender) error {
		if from.AppID == viewerID {
			s.manual()
		}
		return nil
	})
	sdk.HandleFromVoid(bus, "commander.titles", func(_ *sdk.Conn, _ string, req setReq, from wire.Sender) error {
		if from.AppID != viewerID || req.OriginalTitles == nil {
			return nil
		}
		cur := s.state().Settings
		cur.OriginalTitles = *req.OriginalTitles
		if err := saveSettings(cur); err != nil {
			return bus.EmitTo(wire.Recipient{InstanceID: from.InstanceID}, "commander.error", map[string]string{"msg": err.Error()})
		}
		s.setSettings(cur)
		return nil
	})
	var inspecting sync.Mutex
	sdk.HandleFromVoid(bus, "commander.inspect", func(_ *sdk.Conn, _ string, _ struct{}, from wire.Sender) error {
		if from.AppID != viewerID || !inspecting.TryLock() {
			return nil
		}
		go func() {
			defer inspecting.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			inputs, err := s.preview(ctx)
			to := wire.Recipient{InstanceID: from.InstanceID}
			if err != nil {
				_ = bus.EmitTo(to, "commander.error", map[string]string{"msg": err.Error()})
				return
			}
			_ = bus.EmitToBulk(to, "commander.preview", map[string]any{"inputs": inputs})
		}()
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-c.Done(); cancel() }()
	go s.run(ctx)
}
