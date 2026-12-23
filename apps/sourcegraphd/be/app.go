// Package sourcegraphd owns bounded Source operation workers and job lifecycle.
package sourcegraphd

import (
	"context"
	p "github.com/sirmick/wash/internal/sourceproto"
	"github.com/sirmick/wash/internal/version"
	"github.com/sirmick/wash/pkg/apps/registry"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
	"log"
	"os"
	"path/filepath"
	"time"
)

const AppID = "com.wash.sourcegraphd"

var manager *Manager
var def = &sdk.AppDef{Manifest: sdk.Manifest{ID: AppID, Name: "Source service", Version: version.Version, ProtocolVersion: sdk.ProtocolVersion, Surface: sdk.SurfaceBackground, Instancing: sdk.InstancingSingleton, Capabilities: []string{sdk.CapOpen, sdk.CapIdleInhibit}}, OnReady: onReady, OnInstanceGone: func(_ *sdk.Conn, _ string, id string) {
	if manager != nil {
		manager.ForgetInstance(id)
	}
}}

func init() {
	registry.Register(&registry.App{Name: "wash-sourcegraphd", Manifest: def.Manifest, Run: func(ctx context.Context) error { return sdk.Run(ctx, def) }})
}
func Def() *sdk.AppDef { return def }
func onReady(c *sdk.Conn, _ string, _ uint32) {
	base, e := os.UserCacheDir()
	if e != nil {
		log.Printf("source service: %v", e)
		_ = c.Close()
		return
	}
	bus := sdk.NewBus(c)
	m, e := NewManager(ManagerOptions{StateDir: filepath.Join(base, "wash", "sourcegraphd"), Bus: bus, NativeOpen: OpenNative, IdleInhibit: func(active bool) { _ = c.IdleInhibit(active, "Source jobs") }, Event: func(instance string, j p.Job) {
		_ = bus.EmitTo(wire.Recipient{InstanceID: instance}, "source_job", p.SDKResponse{Kind: "source_job", Job: &j})
	}})
	if e != nil {
		log.Printf("source service: %v", e)
		_ = c.Close()
		return
	}
	server, e := m.ServeHTTP()
	if e != nil {
		m.Close()
		log.Printf("source service HTTP: %v", e)
		_ = c.Close()
		return
	}
	manager = m
	m.Register(bus)
	sdk.OnTerminate(func() { _ = server.Close(); m.Close() })
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-c.Done():
				return
			case <-ticker.C:
				m.Sweep()
			}
		}
	}()
}
