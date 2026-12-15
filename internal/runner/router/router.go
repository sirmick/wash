// Package routerrun is the wash-router CLI's compiled-in form.
//
// Both the standalone shim (cmd/wash-router/main.go) and the
// multi-call dispatcher (cmd/wash, argv[0]="wash-router" or `wash
// router …` subcommand) call Run with the remaining argv slice.
// Run owns its own flag set so the multi-call host can drive it
// without leaking flag state.
//
// Package is named routerrun (not "router") to avoid colliding with
// the internal/router import it depends on. Directory stays
// internal/runner/router for symmetry with internal/runner/launch.
package routerrun

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"github.com/sirmick/wash/internal/version"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sirmick/wash/internal/loginenv"
	"github.com/sirmick/wash/internal/router"
	"github.com/sirmick/wash/internal/shellassets"
	"github.com/sirmick/wash/internal/tlsutil"
	"github.com/sirmick/wash/pkg/wire"
)

const (
	defaultListen       = "0.0.0.0:11000"
	defaultSessionAppID = "com.wash.session"
)

// buildInfo is the version/commit/build-date trio the router logs at
// startup and exports to spawned apps via WASH_ROUTER_* env vars
// (consumed by wash-session for the desktop banner). Commit/Built
// come from runtime/debug.ReadBuildInfo when available — `go build`
// and `go install` populate vcs.* automatically. For non-vcs builds
// (Makefile-staged dev binaries with -trimpath) Commit may be empty;
// the FE renders just the version in that case.
type buildInfo struct {
	Version string
	Commit  string // short git hash, e.g. "5370839"
	Built   string // ISO-8601 of the commit time; empty if unknown
}

func gatherBuildInfo() buildInfo {
	bi := buildInfo{Version: version.Version}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return bi
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) >= 7 {
				bi.Commit = s.Value[:7]
			} else {
				bi.Commit = s.Value
			}
		case "vcs.time":
			bi.Built = s.Value
		}
	}
	return bi
}

func (bi buildInfo) String() string {
	parts := []string{"v" + bi.Version}
	if bi.Commit != "" {
		parts = append(parts, bi.Commit)
	}
	if bi.Built != "" {
		parts = append(parts, bi.Built)
	}
	return strings.Join(parts, " ")
}

// resolvedExe returns the EvalSymlinks-resolved path of the running
// wash-router binary, or "" on failure. The dev-reload watcher and
// the apps-dir default both want the canonicalised path so their
// later comparisons match.
func resolvedExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// defaultAppsDir returns the directory of the wash-router binary
// itself — so `out/wash-router` finds its siblings in `out/` with
// no further config.
func defaultAppsDir() string {
	exe := resolvedExe()
	if exe == "" {
		return "."
	}
	return filepath.Dir(exe)
}

// shellAssets exposes the shell-runtime filesystem served over HTTP and
// the transport-agnostic asset.read channel. It's an overlay: a runtime
// drop directory (~/.config/wash/assets) shadows the embedded chrome, so
// a user can drop assets — theme wallpapers, icons — there and have them
// served live with no rebuild, while built-in chrome stays in the binary.
func shellAssets() (http.FileSystem, error) {
	sub, err := fs.Sub(shellassets.FS, "assets")
	if err != nil {
		return nil, err
	}
	embedded := http.FS(sub)
	dir := userAssetsDir()
	if dir == "" {
		return embedded, nil
	}
	return overlayFS{disk: http.Dir(dir), embedded: embedded}, nil
}

// userAssetsDir is the runtime drop spot overlaid on the embedded
// assets: $XDG_CONFIG_HOME/wash/assets (or ~/.config/wash/assets). A
// dedicated subdir, not ~/.config/wash itself, so config files
// (desktop.json) are never web-served. "" if no home is resolvable.
func userAssetsDir() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "wash", "assets")
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".config", "wash", "assets")
	}
	return ""
}

// overlayFS serves a path from the disk drop spot when it exists there,
// else from the embedded fallback. Disk wins, so a dropped file shadows
// a built-in of the same name. The drop spot is the user's own config
// dir (trusted); a missing disk file simply falls through to the embed.
type overlayFS struct {
	disk     http.FileSystem
	embedded http.FileSystem
}

func (o overlayFS) Open(name string) (http.File, error) {
	if o.disk != nil {
		if f, err := o.disk.Open(name); err == nil {
			return f, nil
		}
	}
	return o.embedded.Open(name)
}

// Run drives the wash-router with the given argv (excluding the
// program name). Returns a process exit code — 0 on normal
// shutdown, non-zero on setup / runtime failure. Callers use
// os.Exit on the returned value.
//
// All flag parsing happens against a local FlagSet so the
// multi-call host's argv[0]-dispatch can drive Run without
// touching the global flag state.
func Run(args []string) int {
	// Not an app: decline discovery's probe before flag parsing, which
	// would otherwise dump this whole usage block into the router's boot
	// log (pkg/wire.DeclineManifestProbe).
	wire.DeclineManifestProbe(args)
	// A directly launched router may start with a sparse service environment.
	// Resolve HOME before any app, login profile or configuration lookup.
	if os.Getenv("HOME") == "" {
		if account, err := user.LookupId(strconv.Itoa(os.Geteuid())); err == nil && filepath.IsAbs(account.HomeDir) {
			_ = os.Setenv("HOME", account.HomeDir)
		}
	}
	fs := flag.NewFlagSet("wash-router", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	listen := fs.String("listen", "", "host:port to bind (overrides WASH_LISTEN)")
	appsDir := fs.String("apps-dir", "", "colon-separated apps dirs (overrides WASH_APPS_DIR)")
	sessionID := fs.String("session-app-id", "", "id of the desktop-surface app (overrides WASH_SESSION_APP_ID)")
	noSession := fs.Bool("no-session", false, "do not spawn the session app (kiosk / e2e)")
	initialApp := fs.String("initial-app", "", "spawn this app full-screen on first shell connect (kiosk)")
	showHidden := fs.Bool("show-hidden", false, "include manifest.hidden apps in the catalog (e2e / debug)")
	dev := fs.Bool("dev", false, "watch apps dir + router binary; auto-kill instances and broadcast shell.reload on change")
	fsRoot := fs.String("fs-root", "", "filesystem sandbox shipped to every app in the handshake (overrides WASH_FS_ROOT; legacy WASH_FM_ROOT honored if neither set)")
	controlSocket := fs.String("control-socket", "", "Unix socket for wash-launch (default: /tmp/wash-<uid>.sock; \"none\" disables)")
	screenshotDir := fs.String("screenshot-dir", "", "directory for POST /screenshot uploads (overrides WASH_SCREENSHOT_DIR; default: /tmp/wash-screenshots; \"none\" disables)")
	transport := fs.String("transport", "ws", `shell transport: "ws" (default; HTTP/WebSocket listener) or "virtio-console:<path>" / "serial:<path>" for a single-shell raw byte-stream — used in the v86 online demo where the kernel has no TCP/IP and the FE talks to the router over a virtio-console port.`)
	readyPath := fs.String("ready-path", "", `after the shell transport is open, write "WASH_READY\n" to this path. v86 demo: --ready-path=/dev/vport0p1 so the outer JS knows the BE is live.`)
	sessionPreopened := fs.Bool("session-preopened", false, `the leading SessionOpen frame was already consumed by an upstream login front (wash-vm/guest), so synthesize the first viewer session immediately instead of waiting for SessionOpen. Subsequent SessionOpen/SessionClose (reconnects) flow normally. Only meaningful with a non-ws --transport.`)
	listenUnix := fs.String("listen-unix", "", `multi-user ctl socket path. When set, the router does not bind --listen; instead it listens on this Unix socket for SCM_RIGHTS handoffs from wash-login (see docs/MULTIUSER.md). Mutually exclusive with --transport=virtio-console / --transport=serial / --transport=fd.`)
	name := fs.String("name", "", "human-readable session name; surfaced in stat RPC and /proc/<pid>/cmdline. Informational; immutable.")
	idleTimeout := fs.Duration("idle-timeout", 0, "self-exit after this duration with no attached shell, once a shell has attached at least once. Zero disables; default 24h when --listen-unix is set. An app holding an idle-inhibit (e.g. a running agent) suspends it.")
	idleTimeoutUnattached := fs.Duration("idle-timeout-unattached", 0, "self-exit after this duration when NO shell has ever attached — the abandoned-spawn case. Zero disables; default 2m when --listen-unix is set.")
	allowUID := fs.Uint("allow-uid", 0, "uid whose SCM_RIGHTS handoffs the --listen-unix listener accepts (SO_PEERCRED-verified). When UNSET, defaults to the router's own uid; pass it explicitly (including 0 for root — the production wash-login runs as root) to override.")
	authToken := fs.String("auth-token", "", "explicit token gating the --transport=ws TCP listener (/, /ws, /screenshot). Empty ⇒ a random 128-bit token is generated and logged at startup. Ignored for --listen-unix and byte-stream transports, which are gated by OS perms / device ownership.")
	noAuth := fs.Bool("no-auth", false, "serve the --transport=ws listener with NO token gate. The bound address then hands a full session to anyone who can reach it — only for trusted-loopback dev.")
	allowCrossOrigin := fs.Bool("allow-cross-origin", false, "relax the /ws same-origin check so a browser can open a shell connection from a different origin. Needed for remote apps (docs/REMOTE.md R2): a desktop served by router A opens a second connection to this router (B) over an ssh -L tunnel. Gate it with the tunnel/loopback bind, not the same-origin policy.")
	authTokenFile := fs.String("auth-token-file", "", "path the gate token is written to (mode 0600) and recovered from. Empty ⇒ a per-pid file under $XDG_RUNTIME_DIR/wash (or /tmp/wash-<uid>), removed on clean exit. An explicit path that already holds a token is reused as-is, so the token (and existing browser cookies) survive a restart.")
	noTLS := fs.Bool("http", false, "serve plain HTTP instead of the default self-signed HTTPS. Browser secure-context features (clipboard copy/paste, service workers) need HTTPS, so this is only for a TLS-terminating front (nginx/Caddy/Tailscale-serve) or trusted-loopback dev. Only affects the --transport=ws TCP listener.")
	tlsCert := fs.String("tls-cert", "", "PEM certificate for the HTTPS listener. Empty ⇒ a cached self-signed cert under $XDG_CONFIG_HOME/wash/tls (minted on first run, reused across restarts). Ignored with --http, --listen-unix, --listen-raw, and byte-stream transports.")
	tlsKey := fs.String("tls-key", "", "PEM private key matching --tls-cert. Empty ⇒ the cached self-signed key. Ignored with --http and the non-ws transports.")
	listenRaw := fs.String("listen-raw", "", `serve the shell wire (raw length-prefixed frames, NO HTTP/WebSocket) on a listening socket: "unix:/path" or "tcp:host:port". Each accepted connection is one shell (HandleShell over a StreamTransport). This is host B's endpoint for the remote-apps relay (docs/REMOTE.md): A's com.wash.remote ssh -L's a unix socket to here, and A's router splices a browser's muxed channel to it. Replaces --listen for that role; gated by the ssh tunnel + socket perms, so no token/origin check applies.`)
	listenIngress := fs.String("listen-ingress", "", `serve the /app/ ingress registry as plain HTTP on a unix socket: "unix:/path". Host B's side of remote ingress (docs/REMOTE.md §17, issue #15): com.wash.remote forwards this socket over the same ssh as the relay socket and registers it on A, whose router proxies locally-unknown /app/<token>/ requests here. Requires --listen-raw; gated by socket perms + the ssh tunnel, like the relay socket.`)
	peerIngress := fs.String("peer-ingress", "", `register a peer's forwarded ingress socket at startup: "<origin>=<unix-socket-path>". Dev/test seam mirroring what com.wash.remote registers via EvtPeerRegister — locally-unknown /app/<token>/ requests are resolved against (and proxied to) this peer. The e2e remote harness uses it in place of the ssh supervisor.`)
	loginEnv := fs.String("login-env", "auto", `source the user's login-shell environment into the router at startup: "on", "off", or "auto". The router runs the user's shell once with -l and adopts the env it exports (~/.profile PATH edits et al), so wash-term/wash-edit shells and every spawned app see the user's real PATH instead of the spawner's. "auto" enables it only for --listen-unix routers — the wash-login-spawned sessions whose inherited env is systemd's minimal one — and honors WASH_LOGIN_ENV=off as a kill-switch (tests). Identity/session vars (HOME, USER, XDG_RUNTIME_DIR, WASH_*, …) are never overridden; failures log and fall back to the inherited env.`)
	logFile := fs.String("log-file", "", "redirect stdout+stderr to this file (created mode 0640, parent dir made on demand). Used by wash-login for per-session router logs: the router runs as the target user, so the log is owned by them and readable without privilege. Empty leaves stdout/stderr inherited from the parent.")
	noActivity := fs.Bool("no-activity", false, "turn the activity journal off (kiosk, CI): nothing is recorded and the Timeline is empty")
	activityRetention := fs.Duration("activity-retention", 0, "how long the activity journal keeps a day (default 30 days)")
	activityMaxBytes := fs.Int64("activity-max-bytes", 0, "cap on the activity journal's directory, oldest day first (default 64 MiB)")
	detach := fs.Bool("detach", false, `with --listen-raw unix:<path>: start (or reuse) a relay router serving these flags DETACHED from this process (its own session, log at <path>.log), print its "listening on" line, and stay in the foreground as its keeper until stdin closes. Host B's bring-up under com.wash.remote (docs/REMOTE.md §2/§9): an ssh drop then ends only the keeper, and the router lingers for --idle-timeout so A's re-dial finds it with the apps still running. A "stop" line on stdin shuts the router down instead.`)
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		// flag already printed the message.
		return 2
	}
	if *detach {
		network, addr, perr := parseListenRaw(*listenRaw)
		if perr != nil || network != "unix" {
			fmt.Fprintf(os.Stderr, "wash-router: --detach needs --listen-raw unix:<path> (got %q)\n", *listenRaw)
			return 2
		}
		return runKeeper(addr, detachedArgv(args, addr), os.Stdin, os.Stdout, os.Stderr)
	}

	bi := gatherBuildInfo()
	if *showVersion {
		fmt.Printf("wash-router %s\n", bi)
		return 0
	}

	// --log-file: redirect stdout+stderr to a per-session log before any
	// logger is constructed. Done at the fd level (dup2 onto 1 and 2) so it
	// captures the package loggers (all log.New(os.Stderr, ...)) AND anything
	// the router itself execs. The router runs as the target uid under
	// wash-login, so the file lands owned by that user — no chown needed.
	// Best-effort: a failure leaves the inherited fds in place (output then
	// flows to wash-login's journal) rather than aborting the session.
	if *logFile != "" {
		if err := redirectOutput(*logFile); err != nil {
			log.New(os.Stderr, "wash-router ", 0).Printf("log-file %s: %v (falling back to inherited stderr)", *logFile, err)
		} else {
			go capLogLoop(*logFile)
		}
	}

	// A login router runs as the account now. Start its apps in the
	// account home, even if the login service started in /. Keep the
	// desktop usable when a home mount is temporarily unavailable.
	if *listenUnix != "" {
		if home := os.Getenv("HOME"); filepath.IsAbs(home) {
			if err := os.Chdir(home); err != nil {
				log.Printf("login home unavailable: %v", err)
			} else {
				_ = os.Setenv("PWD", home)
			}
		}
	}

	// --login-env: adopt the user's login-shell environment before
	// anything reads PATH or spawns. Done here — after the log-file
	// redirect so the outcome lands in the session log, before app
	// probing/spawning so every child inherits the result.
	if adoptLoginEnv(*loginEnv, *listenUnix != "") {
		lg := log.New(os.Stderr, "wash-router ", log.LstdFlags)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		n, err := loginenv.Adopt(ctx)
		cancel()
		if err != nil {
			lg.Printf("loginenv: adopt failed (continuing with inherited env): %v", err)
		} else {
			lg.Printf("loginenv: adopted %d vars from login shell: PATH=%s", n, os.Getenv("PATH"))
		}
	}

	cs := *controlSocket
	if cs == "" {
		cs = fmt.Sprintf("/tmp/wash-%d.sock", os.Getuid())
	}
	if cs == "none" {
		cs = ""
	}
	// Settle the path BEFORE anything spawns. The default is per-UID and
	// a user routinely has several routers alive at once (a session that
	// outlived its browser, a dev router, an e2e run); taking a name
	// somebody is still answering on would send THEIR apps to US. Every
	// app we start is told this path, and background apps come up during
	// bring-up, so deciding any later leaves a window where an app is
	// handed a path we are about to abandon.
	cs = router.ResolveControlSocket(cs, log.New(os.Stderr, "wash-router ", log.LstdFlags).Printf)

	sd := firstNonEmpty(*screenshotDir, os.Getenv("WASH_SCREENSHOT_DIR"), "/tmp/wash-screenshots")
	if sd == "none" {
		sd = ""
	}

	rawRoot := firstNonEmpty(*fsRoot, os.Getenv("WASH_FS_ROOT"), os.Getenv("WASH_FM_ROOT"))
	normRoot := rawRoot
	if rawRoot != "" {
		if abs, err := filepath.Abs(rawRoot); err == nil {
			normRoot = filepath.Clean(abs)
		}
	}

	// Defaults apply only when the flag was not passed AT ALL. An
	// explicit `--idle-timeout 0` must mean "never reap" — the router has
	// always documented that escape hatch, and silently overriding it
	// with a default made the one value meaning "never" the one value
	// that could not be expressed.
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	idleTimeoutVal := *idleTimeout
	idleUnattachedVal := *idleTimeoutUnattached
	if *listenUnix != "" {
		// A session someone actually used gets a day, not half an hour.
		//
		// The number is a compromise between two real failure modes. Too
		// short destroys work: the reported case was a lid closed at 23:09
		// and reopened at 06:28, which 30m ate and 24h survives. Too long
		// (or never) leaks: wash-login spawns a full session per hit on a
		// public port, and a user who logs in once and closes the tab
		// would otherwise hold a compositor and a dozen processes forever.
		//
		// 24h is not the real protection — the agent veto is. A session
		// with work in flight holds itself alive past this, so the timer
		// only ever collects sessions that are genuinely finished. Set
		// --idle-timeout 0 to disable it outright; that now works.
		if !setFlags["idle-timeout"] {
			idleTimeoutVal = 24 * time.Hour
		}
		// A router nobody ever reached is a leak. Two minutes is
		// generous for a handoff that takes hundreds of milliseconds.
		if !setFlags["idle-timeout-unattached"] {
			idleUnattachedVal = 2 * time.Minute
		}
	}
	// allow-uid: honor an explicitly-passed value literally — including 0,
	// which is root. The production wash-login runs as root and is the
	// SCM_RIGHTS handoff source, so it spawns routers with `--allow-uid 0`
	// and must be accepted. Only when --allow-uid is entirely UNSET do we
	// default to the router's own uid. (Previously 0 doubled as the "use
	// own uid" sentinel, so a root wash-login's `--allow-uid 0` resolved to
	// the spawned router's uid and rejected root's handoff — multi-user
	// login silently failed with "router unreachable" in the browser.)
	allowUIDSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "allow-uid" {
			allowUIDSet = true
		}
	})
	allowUIDVal := uint32(*allowUID)
	if *listenUnix != "" && !allowUIDSet {
		allowUIDVal = uint32(os.Getuid())
	}

	// Token gate: armed only for the standalone TCP listener
	// (--transport=ws, no --listen-unix). The unix-socket and
	// byte-stream transports carry their own access control (OS perms /
	// device ownership) and never bind an open port, so they stay
	// ungated.
	//
	// Token resolution order: explicit --auth-token wins; else an
	// existing --auth-token-file is reused (so a restart keeps the same
	// token and live browser cookies stay valid); else mint a fresh one.
	// The resolved token is persisted to a 0600 file so it's recoverable
	// long after the startup line has scrolled off the console — the
	// console-is-huge-and-the-token's-gone case.
	authTokenVal := ""
	tokenFilePath := ""
	tokenFileIsDefault := false
	tcpListener := *transport == "ws" && *listenUnix == "" && *listenRaw == ""
	if tcpListener && !*noAuth {
		tokenFilePath = *authTokenFile
		if tokenFilePath == "" {
			tokenFilePath = defaultTokenFilePath(os.Getpid())
			tokenFileIsDefault = true
		}
		switch {
		case *authToken != "":
			authTokenVal = *authToken
		default:
			if existing, err := readTokenFile(tokenFilePath); err == nil && existing != "" {
				authTokenVal = existing
			} else {
				t, err := router.MintToken()
				if err != nil {
					log.New(os.Stderr, "wash-router ", 0).Printf("mint auth token: %v", err)
					return 1
				}
				authTokenVal = t
			}
		}
		if err := writeTokenFile(tokenFilePath, authTokenVal); err != nil {
			log.New(os.Stderr, "wash-router ", 0).Printf("write token file %s: %v", tokenFilePath, err)
			return 1
		}
		// A per-pid default file is this process's to clean up; an
		// explicit --auth-token-file is the operator's and is left in
		// place so the next run can reuse it.
		if tokenFileIsDefault {
			defer func() { _ = os.Remove(tokenFilePath) }()
		}
	}

	cfg := router.Config{
		Listen:        firstNonEmpty(*listen, os.Getenv("WASH_LISTEN"), defaultListen),
		AppsDirs:      router.SplitAppsDir(firstNonEmpty(*appsDir, os.Getenv("WASH_APPS_DIR"), defaultAppsDir())),
		SessionAppID:  firstNonEmpty(*sessionID, os.Getenv("WASH_SESSION_APP_ID"), defaultSessionAppID),
		NoSession:     *noSession,
		InitialAppID:  *initialApp,
		ShowHidden:    *showHidden,
		ControlSocket: cs,
		ScreenshotDir: sd,
		Dev:           *dev || os.Getenv("WASH_DEV") != "",
		FSRoot:        normRoot,
		ListenUnix:    *listenUnix,
		// A --listen-raw router is a remote-apps relay endpoint (host B):
		// mark it so the remote-family apps refuse to nest here.
		Relayed:               *listenRaw != "",
		Name:                  *name,
		IdleTimeout:           idleTimeoutVal,
		IdleTimeoutUnattached: idleUnattachedVal,
		AllowUID:              allowUIDVal,
		AuthToken:             authTokenVal,
		AllowCrossOrigin:      *allowCrossOrigin,
		NoActivity:            *noActivity || os.Getenv("WASH_NO_ACTIVITY") != "",
		ActivityDir:           router.ActivityDir(),
		ActivityRetention:     *activityRetention,
		ActivityMaxBytes:      *activityMaxBytes,
	}

	logger := log.New(os.Stderr, "wash-router ", log.LstdFlags|log.Lmsgprefix)
	logf := func(format string, args ...any) { logger.Printf(format, args...) }

	// The default ws listener terminates self-signed TLS, so the URL the
	// operator opens is https unless --http was passed. Only the TCP ws
	// listener has a URL at all (authTokenVal is set only for it).
	urlScheme := "https"
	if *noTLS {
		urlScheme = "http"
	}
	tokenURL := fmt.Sprintf("%s://%s/?token=%s", urlScheme, cfg.Listen, authTokenVal)
	switch {
	case authTokenVal != "":
		logger.Printf("auth token enabled — open: %s", tokenURL)
		logger.Printf("  token also saved to %s (cat it if this line scrolls away)", tokenFilePath)
		// If we're attached to an interactive terminal, let the operator
		// reprint the URL on demand (press Enter) so a long-lived router
		// whose console history is gone can still surface its token
		// without a restart. No-ops when stdin isn't a foreground TTY
		// (systemd, nohup, &, pipes) — there the token file is the
		// recovery path.
		startTokenReprint(tokenURL, tokenFilePath, logger)
	case tcpListener && *noAuth:
		logger.Printf("WARNING: --no-auth — the %s listener serves a full session to anyone who can reach it.", cfg.Listen)
	}

	reg := router.NewRegistry()
	// Trust gate for reservedIDs (e.g. com.wash.priv). Two opt-in
	// paths: --dev opts the apps dirs into trusted by virtue of "this
	// is a dev box," and WASH_TRUSTED_APPS_DIRS lets e2e tests +
	// non-dev integration setups declare specific dirs as trusted
	// without inheriting --dev's fsnotify + auto-restart behavior.
	// Production runs (no --dev, no env) require reserved-id binaries
	// to be uid-0 owned.
	var trustedDirs []string
	if cfg.Dev {
		trustedDirs = append(trustedDirs, cfg.AppsDirs...)
	}
	if v := os.Getenv("WASH_TRUSTED_APPS_DIRS"); v != "" {
		trustedDirs = append(trustedDirs, router.SplitAppsDir(v)...)
	}
	if len(trustedDirs) > 0 {
		reg.SetTrustedDirs(trustedDirs)
	}
	scanCtx, scanCancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := reg.Scan(scanCtx, cfg.AppsDirs); err != nil {
		scanCancel()
		logger.Printf("scan: %v", err)
		return 1
	}
	scanCancel()

	if len(reg.Entries()) == 0 {
		logf("no apps found in %s", strings.Join(cfg.AppsDirs, ":"))
	}
	for _, e := range reg.Entries() {
		if e.Enabled() {
			logf("registered %s (surface=%s)", e.Manifest.ID, e.Manifest.Surface)
		} else {
			id := "?"
			if e.Manifest != nil {
				id = e.Manifest.ID
			}
			logf("disabled %s (%s): %s", e.Path, id, e.Reason)
		}
	}

	assets, err := shellAssets()
	if err != nil {
		logger.Printf("embedded assets: %v", err)
		return 1
	}

	// Build info goes into the router's process env so every spawned
	// app inherits WASH_ROUTER_VERSION / _COMMIT / _BUILT / _DEV via
	// the os.Environ() copy in internal/router/spawn.go. wash-session
	// reads these and ships them in the system.info app_msg the
	// desktop banner renders.
	logf("wash-router %s (dev=%v)", bi, cfg.Dev)
	_ = os.Setenv("WASH_ROUTER_VERSION", bi.Version)
	if bi.Commit != "" {
		_ = os.Setenv("WASH_ROUTER_COMMIT", bi.Commit)
	}
	if bi.Built != "" {
		_ = os.Setenv("WASH_ROUTER_BUILT", bi.Built)
	}
	if cfg.Dev {
		_ = os.Setenv("WASH_ROUTER_DEV", "1")
	}
	if cfg.Name != "" {
		_ = os.Setenv("WASH_SESSION_NAME", cfg.Name)
	}

	r := router.NewRouter(cfg, reg, logf)
	defer r.CloseJournal()
	// Make the embedded shell asset FS available for TShellAssetRead
	// regardless of transport. NewHTTPServer also calls SetAssets
	// (redundant when transport=ws, but the ws branch may be skipped
	// when we run over fd:3 / unix sockets).
	r.SetAssets(assets)
	r.SetShellPacks(shellassets.Packs)

	// Start AutostartAtBoot background services now, before any shell
	// connects — chiefly the mDNS advertiser, so an idle host is still
	// discoverable on the LAN (otherwise a box only announces itself once
	// someone has browsed it since the last router restart). Idempotent
	// with the per-shell EnsureBackgroundAppsRunning.
	r.EnsureBootAutostartApps()

	// A-side remote-ingress seam: pre-register a peer's forwarded ingress
	// socket, exactly as com.wash.remote does via EvtPeerRegister. The e2e
	// remote harness (?peer= two local routers, no ssh) is the consumer.
	if *peerIngress != "" {
		origin, sock, ok := strings.Cut(*peerIngress, "=")
		if !ok || origin == "" || sock == "" {
			logger.Printf("--peer-ingress: want <origin>=<unix-socket-path>, got %q", *peerIngress)
			return 2
		}
		r.AddPeer(origin, "", "", sock)
	}

	// Remote ingress (issue #15): serve the /app/ registry as plain HTTP on
	// its own unix socket. Host B pairs it with --listen-raw — bound HERE,
	// before the raw listener's readiness line, so "listening on" implies
	// both sockets are up. It also runs alongside the ws transport, which
	// is how the e2e harness stands in for a relayed peer without ssh.
	if *listenIngress != "" {
		inet, iaddr, ierr := parseListenRaw(*listenIngress)
		if ierr != nil || inet != "unix" {
			logger.Printf(`--listen-ingress: want "unix:/path", got %q (%v)`, *listenIngress, ierr)
			return 2
		}
		ictx, icancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer icancel()
		if err := runIngressListener(ictx, r, iaddr, logf); err != nil {
			logger.Printf("listen-ingress: %v", err)
			return 1
		}
	}

	// Remote-apps relay endpoint (docs/REMOTE.md): serve the raw shell wire
	// on a listening socket, one HandleShell per accepted connection. This is
	// host B's side of the relay — A's com.wash.remote ssh -L's a unix socket
	// here and A's router splices a browser's muxed channel to it. It bypasses
	// the ws/unix/transport machinery entirely (no HTTP, no token, no origin
	// check): the ssh tunnel + socket perms are the boundary.
	if *listenRaw != "" {
		network, addr, perr := parseListenRaw(*listenRaw)
		if perr != nil {
			logger.Printf("--listen-raw: %v", perr)
			return 2
		}
		rctx, rcancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer rcancel()
		if cs != "" {
			go func() {
				if err := r.ListenControl(rctx); err != nil {
					logf("control socket: %v", err)
				}
			}()
		}
		// The keep socket (unix relays only) is how a --detach keeper holds
		// this router open and how a deliberate disconnect stops it; bound
		// once the relay socket serves, so reaching it implies both are up.
		var ready func()
		if network == "unix" {
			ready = func() {
				if err := serveKeepSocket(rctx, r, addr+keepSuffix, rcancel, logf); err != nil {
					logf("keep socket: %v", err)
				}
			}
		}
		// A relay router has no ssh session to die with once it is detached,
		// so it reaps itself like a --listen-unix session: the idle clock runs
		// only while no browser shell AND no keeper is attached (the linger
		// after an ssh drop). Unset flags leave it disabled, as before.
		go func() {
			pol := router.IdlePolicy{Unattached: idleUnattachedVal, Established: idleTimeoutVal}
			if err := r.ReapWhenIdle(rctx, pol); err == nil {
				rcancel()
			}
		}()
		if err := runRawListener(rctx, r, network, addr, logf, ready); err != nil {
			logger.Printf("listen-raw: %v", err)
			return 1
		}
		logf("shutdown complete")
		return 0
	}

	// Parse transport selection up-front so we error before any
	// listener / fs work happens on a bad flag.
	transportScheme, transportPath, err := parseTransport(*transport)
	if err != nil {
		logger.Printf("--transport: %v", err)
		return 2
	}

	// Multi-user mode (--listen-unix) is mutually exclusive with the
	// non-ws transports (virtio-console / serial / fd) which carry a
	// single byte-stream from a kernel-owned device, not a TCP-fd to
	// hand off. See docs/MULTIUSER.md.
	if cfg.ListenUnix != "" && transportScheme != "ws" {
		logger.Printf("--listen-unix is mutually exclusive with --transport=%s", transportScheme)
		return 2
	}

	var srv *router.HTTPServer
	switch {
	case cfg.ListenUnix != "":
		// Multi-user mode: no TCP listener; wash-login hands off
		// upgraded WS fds via SCM_RIGHTS on the ctl socket.
	case transportScheme == "ws":
		srv = router.NewHTTPServer(r, assets)
		// Default to self-signed HTTPS so browser secure-context features
		// (clipboard copy/paste, service workers) work with no reverse
		// proxy. --http opts out for a TLS-terminating front or loopback
		// dev. The cert is cached under $XDG_CONFIG_HOME/wash/tls so it —
		// and the browser's one-time trust decision — survive a restart.
		if !*noTLS {
			certPath, keyPath := *tlsCert, *tlsKey
			if certPath == "" && keyPath == "" {
				certPath, keyPath = defaultTLSCertKey()
			}
			cert, terr := tlsutil.LoadOrGenerate(certPath, keyPath, logf)
			if terr != nil {
				logger.Printf("tls: %v", terr)
				return 1
			}
			srv.TLS = &tls.Config{
				Certificates: []tls.Certificate{cert},
				MinVersion:   tls.VersionTLS12,
			}
			logf("serving self-signed HTTPS (pass --http for plain HTTP)")
		}
		if !strings.HasPrefix(cfg.Listen, "127.0.0.1:") && !strings.HasPrefix(cfg.Listen, "[::1]:") {
			host, _, splitErr := net.SplitHostPort(cfg.Listen)
			if splitErr == nil && host != "localhost" {
				logf("WARNING: binding to non-loopback address %s; ensure trusted-network exposure", cfg.Listen)
			}
		}
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	switch {
	case cfg.ListenUnix != "":
		logf("ctl socket %s (name=%q allow-uid=%d idle=%s idle-unattached=%s apps=%s session=%s)",
			cfg.ListenUnix, cfg.Name, cfg.AllowUID, fmtIdle(cfg.IdleTimeout), fmtIdle(cfg.IdleTimeoutUnattached),
			strings.Join(cfg.AppsDirs, ":"), cfg.SessionAppID)
	case transportScheme == "ws":
		logf("listening on %s (apps dirs: %s; session: %s)", cfg.Listen, strings.Join(cfg.AppsDirs, ":"), cfg.SessionAppID)
	default:
		logf("shell transport %s://%s (apps dirs: %s; session: %s)", transportScheme, transportPath, strings.Join(cfg.AppsDirs, ":"), cfg.SessionAppID)
	}
	if cfg.FSRoot != "" {
		logf("fs sandbox root: %s", cfg.FSRoot)
	}
	if cfg.ControlSocket != "" {
		go func() {
			if err := r.ListenControl(ctx); err != nil {
				logf("control socket: %v", err)
			}
		}()
	}

	// Dev mode: watch binaries + apps dir for change events.
	// resolveRouterExe pulls the resolved-symlink path so the
	// watcher's later EvalSymlinks comparison matches.
	if cfg.Dev {
		r.StartDevReload(resolvedExe())
	}

	switch {
	case cfg.ListenUnix != "":
		// Idle reaper runs in parallel with the listener. When it
		// returns nil (idle threshold hit), we cancel the parent
		// context so the listener tears down its accept loop and
		// HandleShell goroutines drain naturally.
		listenCtx, listenCancel := context.WithCancel(ctx)
		go func() {
			pol := router.IdlePolicy{Unattached: cfg.IdleTimeoutUnattached, Established: cfg.IdleTimeout}
			if err := r.ReapWhenIdle(listenCtx, pol); err == nil {
				listenCancel()
			}
		}()
		if err := r.RunUnixListener(listenCtx); err != nil {
			listenCancel()
			logger.Printf("listen-unix: %v", err)
			return 1
		}
		listenCancel()
	case transportScheme == "ws":
		if err := srv.Run(ctx); err != nil {
			logger.Printf("http: %v", err)
			return 1
		}
	default:
		if err := runShellOverStream(ctx, r, transportScheme, transportPath, *readyPath, *sessionPreopened, logf); err != nil {
			logger.Printf("%s transport: %v", transportScheme, err)
			return 1
		}
	}
	logf("shutdown complete")
	return 0
}

// parseListenRaw splits a --listen-raw value ("unix:/path" or
// "tcp:host:port") into a net.Listen (network, address) pair.
func parseListenRaw(s string) (network, address string, err error) {
	i := strings.Index(s, ":")
	if i < 0 {
		return "", "", fmt.Errorf("expected unix:/path or tcp:host:port, got %q", s)
	}
	switch scheme := s[:i]; scheme {
	case "unix":
		return "unix", s[i+1:], nil
	case "tcp":
		return "tcp", s[i+1:], nil
	default:
		return "", "", fmt.Errorf("unknown scheme %q (want unix or tcp)", scheme)
	}
}

// runIngressListener binds the --listen-ingress unix socket and serves the
// /app/ ingress registry (plus the peer-resolution endpoint) on it as plain
// HTTP. Binding is synchronous — the caller starts the raw listener (and its
// readiness line) only after this returns — while serving runs in the
// background for the listener's lifetime. 0600 for the same reason as the
// relay socket: the ssh -L from A must be the only way in.
func runIngressListener(ctx context.Context, r *router.Router, address string, logf func(string, ...any)) error {
	_ = os.Remove(address) // clear a stale socket from a previous run
	ln, err := net.Listen("unix", address)
	if err != nil {
		return err
	}
	if cerr := os.Chmod(address, 0o600); cerr != nil {
		ln.Close()
		return fmt.Errorf("chmod ingress socket: %w", cerr)
	}
	srv := &http.Server{Handler: router.NewIngressServer(r)}
	go func() {
		<-ctx.Done()
		_ = srv.Close() // unblocks Serve; in-flight proxies drop with the relay
		_ = os.Remove(address)
	}()
	go func() {
		if serr := srv.Serve(ln); serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			logf("ingress listener: %v", serr)
		}
	}()
	logf("ingress listening on unix://%s", address)
	return nil
}

// runRawListener serves the raw shell wire on a listening socket: each
// accepted connection gets its own HandleShell over a StreamTransport (the
// ws path minus HTTP/WebSocket framing). For unix sockets it removes a
// stale socket file first and on shutdown. Blocks until ctx is cancelled.
// ready (optional) runs once the socket is bound and chmodded — the detached
// relay router binds its keep socket there, so a keeper that can reach it
// knows the relay socket is already serving.
func runRawListener(ctx context.Context, r *router.Router, network, address string, logf func(string, ...any), ready func()) error {
	if network == "unix" {
		_ = os.Remove(address) // clear a stale socket from a previous run
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		return err
	}
	defer ln.Close()
	if network == "unix" {
		// 0600 so ONLY this uid can connect — the socket is the wash session
		// (no token), reached solely via the ssh -L from A (docs/REMOTE.md
		// §10). Without this, default umask could leave it group/other-
		// connectable, defeating the "ssh is the boundary" guarantee.
		if cerr := os.Chmod(address, 0o600); cerr != nil {
			return fmt.Errorf("chmod relay socket: %w", cerr)
		}
		defer os.Remove(address)
	}
	// "listening on" is the readiness marker com.wash.remote greps for over
	// ssh (apps/remote/be/supervisor.go), so keep the wording.
	logf("listening on %s://%s", network, address)
	if ready != nil {
		ready()
	}
	go func() {
		<-ctx.Done()
		ln.Close() // unblocks Accept
	}()
	// Track in-flight sessions so a clean shutdown joins them before returning:
	// each HandleShell honours ctx and unwinds (logging its disconnect summary)
	// on cancel, and the caller's "listener stopped" signal must not race ahead
	// of that teardown.
	var sessions sync.WaitGroup
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				sessions.Wait()
				return nil // clean shutdown
			default:
				return err
			}
		}
		sessions.Add(1)
		go func() {
			defer sessions.Done()
			defer conn.Close()
			// One browser session per connection (the ssh -L forwards a fresh
			// connection per attach). No SessionOpen/Close splitter — that's
			// for a single shared serial; here each viewer has its own conn.
			_ = r.HandleShell(ctx, wire.NewStreamTransport(conn))
		}()
	}
}

// parseTransport splits the --transport flag value into its scheme and
// path components. Schemes recognized:
//
//   - "ws"                                — default, HTTP/WebSocket listener.
//   - "virtio-console:/dev/vport0p2"      — v86 online demo, single shell over a virtio-console port.
//   - "serial:/dev/ttyS2"                 — legacy serial fallback if virtio-console is unavailable.
//
// Returns an error for unknown schemes or missing paths on non-ws
// schemes.
func parseTransport(s string) (scheme, path string, err error) {
	if s == "" || s == "ws" {
		return "ws", "", nil
	}
	i := strings.Index(s, ":")
	if i < 0 {
		return "", "", fmt.Errorf("expected <scheme>:<path>, got %q", s)
	}
	scheme = s[:i]
	path = s[i+1:]
	switch scheme {
	case "ws":
		return "", "", fmt.Errorf("ws scheme does not take a path")
	case "virtio-console", "serial", "fd":
		// fd:<N> takes an integer; supervisor pre-opens the device
		// and we wrap the inherited fd. Sidesteps a TinyEMU kernel
		// hang on first virtio-console RDWR open from inside wash.
	default:
		return "", "", fmt.Errorf("unsupported scheme %q (expected virtio-console, serial, fd, or ws)", scheme)
	}
	if path == "" {
		return "", "", fmt.Errorf("%s: path is empty", scheme)
	}
	return scheme, path, nil
}

// runShellOverStream opens path as a bidirectional byte stream, wraps
// it in a wash StreamTransport, and runs HandleShell over it. After
// the device is open and before HandleShell starts (which blocks for
// the lifetime of the shell session), it writes the WASH_READY token
// to readyPath if non-empty.
//
// readyPath errors are logged but non-fatal — a broken readiness
// channel shouldn't prevent the shell from running. In the v86 demo
// the outer JS treats the absence of a READY token as "still booting,"
// which the user sees as the boot xterm staying visible longer.
func runShellOverStream(ctx context.Context, r *router.Router, scheme, path, readyPath string, sessionPreopened bool, logf func(string, ...any)) error {
	// fd:N inherits an already-open fd (supervisor's `exec 3<>/dev/hvc2`)
	// and uses RAW syscall.Read/Write — never wrapping it in *os.File —
	// so Go's runtime poller doesn't register the fd (no
	// fcntl(F_SETFL,O_NONBLOCK), no epoll_ctl). On Linux's HVC tty
	// subsystem, that registration wedges khvcd and blocks I/O on every
	// other /dev/hvcN. Direct blocking syscalls keep us out of the
	// shared tty paths entirely.
	var rwc io.ReadWriteCloser
	switch scheme {
	case "fd":
		n, err := strconv.Atoi(path)
		if err != nil {
			return fmt.Errorf("transport fd:%s: %w", path, err)
		}
		logf("raw-syscall transport on inherited fd=%d", n)
		rwc = &rawFD{fd: n}
	default:
		logf("open %s O_RDWR|O_NONBLOCK", path)
		f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		if err != nil {
			return fmt.Errorf("open %s: %w", path, err)
		}
		logf("open %s succeeded fd=%d", path, f.Fd())
		rwc = f
	}
	defer rwc.Close()
	if readyPath != "" {
		if err := writeReadyToken(readyPath); err != nil {
			logf("ready signal to %s: %v", readyPath, err)
		}
	}
	// The serial is one byte-stream shared across every browser for the VM's
	// whole life — it has no per-browser connection lifecycle of its own. The
	// splitter re-manufactures one: the host proxy delimits each browser with
	// SessionOpen/SessionClose frames, and the splitter turns each span into a
	// fresh virtual connection. We then call HandleShell once per browser,
	// exactly as a TCP/WS listener would — the router core stays oblivious to
	// the transport. The persistent apps (session desktop, background
	// services) are spawned by HandleShell on the first session and survive
	// across viewers (HandleShell's Ensure*Running calls are idempotent and
	// never tear apps down on disconnect), so a reconnecting browser just
	// reattaches. The port stays open for the splitter's life, so the host
	// side is never orphaned.
	raw := wire.NewStreamTransport(rwc)
	split := newSessionSplitter(raw, logf)
	// --session-preopened: an upstream login front (wash-vm/guest) authenticated
	// the browser and already consumed the leading SessionOpen off this stream
	// before forking us. Synthesize the first viewer NOW — before run() starts,
	// so the active viewer is set before any router-protocol data frame (the
	// FE's first asset.read) is read and would otherwise be dropped. Subsequent
	// SessionClose/SessionOpen (the browser reconnecting) flow through run()
	// normally, so a re-attach doesn't require another login.
	if sessionPreopened {
		logf("session-preopened: synthesizing initial viewer (login front consumed SessionOpen)")
		split.beginSession()
	}
	go split.run()

	for {
		v := split.nextSession(ctx)
		if v == nil {
			// Serial gone or ctx cancelled — the router process exits and the
			// guest init respawn loop catches a genuine crash.
			if err := split.doneErr; err != nil &&
				!errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		}
		logf("viewer session: open")
		if err := r.HandleShell(ctx, v); err != nil &&
			!errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
			logf("viewer session ended: %v", err)
		} else {
			logf("viewer session: closed")
		}
	}
}

// rawFD performs blocking I/O directly via syscall.Read/Write on a raw
// kernel fd. Unlike *os.File, it never registers the fd with Go's
// runtime poller, so the fd's open flags stay exactly as the caller
// set them (no automatic O_NONBLOCK, no epoll registration).
type rawFD struct {
	fd int
}

func (r *rawFD) Read(p []byte) (int, error) {
	n, err := syscall.Read(r.fd, p)
	if err != nil {
		return n, err
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (r *rawFD) Write(p []byte) (int, error) {
	written := 0
	for written < len(p) {
		n, err := syscall.Write(r.fd, p[written:])
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrShortWrite
		}
		written += n
	}
	return written, nil
}

func (r *rawFD) Close() error {
	return syscall.Close(r.fd)
}

// writeReadyToken writes "WASH_READY\n" to path. The token format is
// stable: the outer JS watcher in the v86 demo matches the exact
// string. Open with O_WRONLY|O_APPEND so we don't truncate (a future
// caller could legitimately want to write multiple readiness signals
// over the same channel).
func writeReadyToken(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write([]byte("WASH_READY\n"))
	return err
}

// adoptLoginEnv resolves the --login-env tri-state. "auto" means: only
// multi-user routers (--listen-unix, spawned by wash-login with
// systemd's minimal env) — a standalone/dev router already inherits
// the env of whoever launched it. WASH_LOGIN_ENV=off (or 0) vetoes
// auto so test harnesses stay deterministic and don't run the
// developer's real profile per spawned session. Unknown values are
// treated as auto rather than aborting a production session boot.
func adoptLoginEnv(mode string, multiUser bool) bool {
	switch mode {
	case "on":
		return true
	case "off":
		return false
	}
	if v := os.Getenv("WASH_LOGIN_ENV"); v == "off" || v == "0" {
		return false
	}
	return multiUser
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// redirectOutput points stdout (fd 1) and stderr (fd 2) at path, creating the
// parent dir and the file on demand. Done at the fd level via dup2 so every
// writer that captured os.Stdout/os.Stderr — including loggers constructed
// later and any child processes — lands in the same file. The opened *os.File
// is intentionally leaked: its fd is duplicated onto 1/2 which live for the
// process lifetime, and closing the original would not affect the dups.
func redirectOutput(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	// Dup3 (not Dup2): syscall.Dup2 is absent on linux/arm64 and linux/riscv64,
	// which only expose dup3. The fresh fd is always >= 3, so it differs from
	// 1/2 (Dup3 rejects oldfd == newfd), and flags=0 matches dup2 semantics.
	fd := int(f.Fd())
	if err := syscall.Dup3(fd, int(os.Stdout.Fd()), 0); err != nil {
		_ = f.Close()
		return err
	}
	if err := syscall.Dup3(fd, int(os.Stderr.Fd()), 0); err != nil {
		return err
	}
	return nil
}

// maxLogBytes caps a --log-file. It lives under /run, which is RAM, and a
// session runs for weeks: one reached 97MB in twelve days.
const maxLogBytes = 32 << 20

// capLogLoop keeps a --log-file under maxLogBytes for the process lifetime.
func capLogLoop(path string) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for range t.C {
		if err := capLog(path, maxLogBytes); err != nil {
			log.Printf("wash-router log cap %s: %v", path, err)
		}
	}
}

// capLog moves a log over limit to path.1 (replacing the previous one) and
// empties it. Copy then truncate, not rename: fds 1 and 2 stay on the same
// file, and since it is opened O_APPEND every writer's next line simply
// lands at the new end. A line written between the copy and the truncate is
// lost, which a log can afford.
func capLog(path string, limit int64) error {
	st, err := os.Stat(path)
	if err != nil || st.Size() < limit {
		return err
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(path+".1", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return os.Truncate(path, 0)
}

// fmtIdle renders an idle threshold for a log line. Zero is spelled
// "never" rather than "0s", because a reader scanning for why a session
// died should not have to know that zero is the disabling value.
func fmtIdle(d time.Duration) string {
	if d <= 0 {
		return "never"
	}
	return d.String()
}
