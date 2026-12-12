// wash-syslogs — viewer for classic /var/log/*.log files.
//
// Sibling to wash-journal. Where the journal app drives journalctl
// for structured systemd records, this app reads plain syslog-style
// text files: one selection = one open file tailed with `tail -F`.
//
// Use cases:
//   - OpenRC / Alpine / Gentoo / Devuan / non-systemd boxes.
//   - Auth / apache / nginx logs that are written outside the
//     journal even on systemd boxes.
//   - Containers / chroots without a running journald.
//
// Privilege: most /var/log/* files are root:adm 640. Users in `adm`
// can read system logs unprivileged; everyone else gets transparent
// escalation — runDirect finds the file unreadable (or tail says
// "permission denied") and retries through wash-priv (which prompts for sudo the first
// time per session, then caches). The FE's "Read with root" banner
// remains as a fallback if priv itself rejects the request.
//
// Wire shapes (BE→FE):
//   {kind:"files", page, pages, files:[{path, name, size, mtime}]}
//   {kind:"lines", gen, lines:[LogEntry]}
//   {kind:"stream_state", gen, status, error}
//
// Wire (FE→BE):
//   {kind:"select", path, as_root}
//   {kind:"refresh_files", page, refresh}
//   {kind:"stop"}

package syslogs

import (
	"context"
	"embed"
	"github.com/sirmick/wash/internal/version"
	"io/fs"
	"log"
	"sync"
	"sync/atomic"

	"github.com/sirmick/wash/pkg/apps/registry"
	"github.com/sirmick/wash/pkg/sdk"
	"github.com/sirmick/wash/pkg/wire"
)

//go:embed all:assets
var assetsFS embed.FS

// syslogsIcon matches wash-journal's "scroll-text". The two apps
// view different surfaces of the same domain (the journal's
// structured stream vs. classic flat /var/log files); using the
// same icon makes the family relationship obvious, and the launcher
// disambiguates by name.
const syslogsIcon = "scroll-text"

type be struct {
	conn *sdk.Conn

	mu      sync.Mutex
	stream  *streamCtl
	nextGen atomic.Int64
}

var st *be

var def *sdk.AppDef

func init() {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		panic("wash-syslogs: assets: " + err.Error())
	}
	def = &sdk.AppDef{
		Manifest: sdk.Manifest{
			ID:              "com.wash.syslogs",
			Name:            "System Logs",
			Version:         version.Version,
			ProtocolVersion: sdk.ProtocolVersion,
			Element:         "wash-app-syslogs",
			Surface:         sdk.SurfaceWindow,
			Icon:            syslogsIcon,
			Accent:          "#c08040",
			Instancing:      sdk.InstancingMulti,
			Window:          &sdk.WindowHints{DefaultWidth: 900, DefaultHeight: 560},
		},
		Assets:       sub,
		OnReady:      onReady,
		OnAppMsgFrom: onAppMsgFrom,
	}
	registry.Register(&registry.App{
		Name:     "wash-syslogs",
		Manifest: def.Manifest,
		Assets:   def.Assets,
		Run:      run,
	})
}

// Def is the AppDef for the standalone shim's sdk.Main call.
func Def() *sdk.AppDef { return def }

func run(ctx context.Context) error { return sdk.Run(ctx, def) }

func onReady(c *sdk.Conn, instanceID string, windowID uint32) {
	log.Printf("wash-syslogs ready instance=%s window=%d uid=%d", instanceID, windowID, currentUID())
	st = &be{conn: c}
	bus := sdk.NewBus(c)
	registerHandlers(bus)
	// No auto-stream on launch — unlike wash-journal there's no
	// natural "all sources merged" view; the user picks a file.
}

// ----- FE → BE bus -----

type selectReq struct {
	Path   string `json:"path"`
	AsRoot bool   `json:"as_root"`
}

type emptyReq struct{}

func registerHandlers(b *sdk.Bus) {
	sdk.HandlePersist(b)
	sdk.HandleVoid(b, "select", func(c *sdk.Conn, _ string, req selectReq) error {
		go startStream(c, req)
		return nil
	})
	// Keep one sorted snapshot per window so paging through a busy log
	// directory neither duplicates nor skips rows. Scan only on refresh.
	var files []LogFile
	sdk.HandleVoid(b, "refresh_files", func(c *sdk.Conn, _ string, req filesReq) error {
		if req.Refresh || files == nil {
			files = listLogFiles("/var/log")
		}
		return c.SendAppMsg(filePage(files, req.Page))
	})
	sdk.HandleVoid(b, "stop", func(_ *sdk.Conn, _ string, _ emptyReq) error {
		stopStream()
		return nil
	})
}

// onAppMsgFrom — same priv-stream dispatch as wash-journal. Only
// wash-priv senders are honored; everything else is dropped.
func onAppMsgFrom(_ *sdk.Conn, _ uint32, data any, from wire.Sender) {
	if from.AppID != sdk.PrivAppID {
		return
	}
	m := sdk.AsMap(data)
	if m == nil {
		return
	}
	reqID := sdk.ToString(m["req_id"])
	if reqID == "" {
		return
	}
	st.mu.Lock()
	s := st.stream
	st.mu.Unlock()
	if s == nil || s.privReqID != reqID {
		return
	}
	switch sdk.ToString(m["kind"]) {
	case "priv.stream":
		stream := sdk.ToString(m["stream"])
		raw := sdk.DecodeBase64(m["bytes"])
		if len(raw) > 0 {
			s.feedPriv(stream, raw)
		}
	case "priv.result":
		s.finishPriv(int(sdk.ToInt64(m["exit_code"])), sdk.ToString(m["error"]))
	case "rejected":
		s.finishPriv(1, "rejected: "+sdk.ToString(m["reason"]))
	}
}

func stopStream() {
	st.mu.Lock()
	s := st.stream
	st.stream = nil
	st.mu.Unlock()
	if s != nil {
		s.cancel()
	}
}

func startStream(c *sdk.Conn, req selectReq) {
	if req.Path == "" {
		return
	}
	gen := st.nextGen.Add(1)
	stopStream()

	s := newStream(c, gen, req)
	st.mu.Lock()
	st.stream = s
	st.mu.Unlock()

	if req.AsRoot {
		s.runPriv(context.Background())
	} else {
		s.runDirect(context.Background())
	}
}
