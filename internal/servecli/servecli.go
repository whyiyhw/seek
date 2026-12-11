// Package servecli implements the `seek serve` command (remote
// control plane, docs/prd/feature-remote-control-plane.md — M1b CLI
// skeleton). Mirrors routinescli / keyscli structure: Run(args,
// stdout, stderr) entry, dispatched ahead of flag.Parse in cmd/seek.
//
// What it owns: flag parsing (--frontend multi-value, --listen), frontend
// construction from the registry, config loading (the `serve` section
// with top-level backward compat), SIGINT/SIGTERM → graceful drain,
// and the exit-code handoff — controlplane.ExitCode is the single
// mapping (0 clean / 1 work dropped / 2 frontend-layer or bad
// config); cmd/seek routes serve errors through it verbatim.
//
// What it deliberately does NOT own: routing and reply delivery —
// those are controlplane.Router's. servePlane wires the frontends,
// binding store, executor and config into one Router and hands it to
// Serve as the inbound handler (M2).
package servecli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"github.com/whyiyhw/seek/internal/buildinfo"
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/controlplane"
	"github.com/whyiyhw/seek/internal/controlplane/fake"
	"github.com/whyiyhw/seek/internal/rpc/methods"
	"github.com/whyiyhw/seek/internal/session"
)

// frontends maps --frontend names to constructors. The default build
// registers the fake (M1b acceptance) and the web frontend (net/http
// is stdlib, so the D-F1 SDK gate does not apply — card c_qucxtu).
// SDK-backed adapters live behind their own build tags (D-F1): a chat
// frontend registers itself from its `//go:build <name>` file's init()
// in THIS package, so the default binary stays SDK-free while tagged
// builds gain the frontend here. (The feishu adapter M4/M5 was descoped
// 2026-11-13 — the slot stays open for any channel.)
//
// Constructors take the serve section (nil = absent) so config-file
// settings reach every frontend: web maps serve.web_addr onto
// WebConfig.Addr ("" → DefaultWebAddr). The section they get is
// already flag-folded — Run's --listen overrides web_addr before
// construction (effectiveServe) — so the one mapping serves both
// sources. The address is scope-gated to loopback + tailnet CGNAT
// (controlplane.checkWebAddr); what slips past the gate dies at the
// listen — startup fails loud either way, never a silent fallback to
// the default.
var frontends = map[string]func(*config.ServeConfig) controlplane.Frontend{
	"fake": func(*config.ServeConfig) controlplane.Frontend { return fake.New() },
	"web": func(sc *config.ServeConfig) controlplane.Frontend {
		addr := ""
		if sc != nil {
			addr = sc.WebAddr
		}
		fe := controlplane.NewWeb(controlplane.WebConfig{Addr: addr})
		// W4.2/W4.3/W4.6: hang the asset-plane method sets on /rpc
		// before Run (the §3.2 phase contract — NewWeb itself registers
		// nothing, so its empty-registry contract test stays true).
		// Store resolution is lazy inside the methods, so this wiring
		// stays free of filesystem side effects (buildFrontends runs
		// in tests).
		reg := fe.RPCRegistry()
		methods.NewSessionsFromEnv().RegisterAll(reg)
		methods.NewMemories().RegisterAll(reg)
		methods.NewProjectsFromEnv().RegisterAll(reg)
		methods.NewStatsFromEnv().RegisterAll(reg)
		methods.NewHooksFromEnv().RegisterAll(reg)
		// c_heffj3: fs/list — the /bind picker's read-only directory
		// enumeration. Reach is the browsable root set (project_roots ∪
		// projects ∪ memory roots, + HOME while project_roots is empty);
		// nil serve section passes nil slices — HOME-only reach.
		fsProjectRoots, fsProjects := []string(nil), []string(nil)
		if sc != nil {
			fsProjectRoots, fsProjects = sc.ProjectRoots, sc.Projects
		}
		methods.NewFs(fsProjectRoots, fsProjects).RegisterAll(reg)
		// inspect-rpc §6 #12 close-out: subagent/list|get on the /rpc
		// plane (the M12.1 rows). GET /subagents stays as the panel's
		// compatibility口 — both read the same disk fold.
		methods.NewSubagents().RegisterAll(reg)
		// W5 c_n37tnr: the approval hub methods are frontend-native
		// state (not a disk-backed asset family), so they register on
		// the frontend itself — still pre-Run, same phase contract.
		fe.RegisterApprovalMethods(reg)
		// W5 c_ni7mzw: the settings panel's method is registered here
		// (frontend-native, like approval/*); its PAYLOAD is filled in
		// Run via SetSettings once config.Load has produced the snapshot.
		// c_rek5gq adds the write half: settings/set gets its config
		// writer here (the whitelist + validation + unknown-key-preserving
		// file write live in settings_write.go — controlplane never
		// touches config.json).
		fe.RegisterSettingsMethods(reg)
		fe.SetSettingsWriter(newSettingsWriter())
		return fe
	},
	// Voice v2 push-to-talk (feature-deepseek-app-api §4.3 V2): rides
	// the web page's recorder UI, so it only starts together with web
	// (buildFrontends attaches the two below). The ASR adapter reads
	// DEEPSEEK_API_KEY like every other DeepSeek consumer; a missing
	// key fails per upload with a visible error in the page, not at
	// startup.
	"voice": func(*config.ServeConfig) controlplane.Frontend {
		return controlplane.NewVoice(controlplane.NewDeepSeekVoiceASR())
	},
}

// frontendList is a repeatable string flag: --frontend=fake
// --frontend=feishu. flag's builtin String can't accumulate.
type frontendList []string

func (f *frontendList) String() string { return strings.Join(*f, ",") }

func (f *frontendList) Set(v string) error {
	*f = append(*f, v)
	return nil
}

// Run is the public entry. args is everything after `seek serve`.
// Every error returned is already printed to stderr — cmd/seek maps
// it onto the process exit code via controlplane.ExitCode WITHOUT
// re-printing.
func Run(args []string, stdout, stderr io.Writer) error {
	// Help is honoured anywhere before the "--" terminator, not just at
	// args[0]: `seek serve --frontend=web -h` used to fall through to
	// flag.Parse, whose -h comes back as flag.ErrHelp — routed through
	// badConfig that read as exit 2 with the usage text buried on
	// stderr. A requested help is a clean exit 0 on stdout (the
	// skillcli/keyscli posture). "help" stays first-position-only: it
	// is the verb alias, and a stray positional must keep failing as one.
	for i, a := range args {
		if a == "--" {
			break
		}
		if (i == 0 && a == "help") || a == "-h" || a == "--help" {
			printHelp(stdout)
			return nil
		}
	}

	var fes frontendList
	var listen string
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Var(&fes, "frontend", "frontend to launch; repeat the flag for multiple (v1: fake, web, voice)")
	fs.StringVar(&listen, "listen", "", "web frontend listen address; overrides serve.web_addr (loopback + tailnet CGNAT only)")
	fs.Usage = func() { printHelp(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			// Belt and braces: the scan above covers -h/--help, so this
			// is unreachable today — but if a future flag-set change
			// lets one through, fs.Usage has already printed the text,
			// and a help request must still be a clean exit 0, never
			// badConfig's exit 2.
			return nil
		}
		// flag already printed the error + help to fs.Output().
		return badConfig(nil, err)
	}
	if fs.NArg() > 0 {
		return badConfig(stderr, fmt.Errorf("unexpected argument %q (try --frontend=<name>)", fs.Arg(0)))
	}

	cfg, err := config.Load()
	if err != nil {
		// A corrupted config is fatal, same posture as seek core:
		// never silently run a plane off a file we can't read.
		return badConfig(stderr, fmt.Errorf("read config: %w", err))
	}

	// Built AFTER the config load so the serve section reaches the
	// constructors (web_addr → WebConfig.Addr); a --listen flag folds
	// over web_addr first (flag > config).
	eff := effectiveServe(cfg.Serve, listen)
	srcs, err := buildFrontends(fes, eff)
	if err != nil {
		return badConfig(stderr, err)
	}
	// W5 c_ni7mzw / W6-6 / c_o4v4h7: the web page's settings panel is
	// EDITABLE and reads what THIS process actually resolved. The startup
	// snapshot fills the non-editable half (the effective listen address
	// after --listen folding, the candidate projects the running plane
	// uses); the projector re-reads config.json on every settings/get so a
	// settings/set is visible on the next read. Filled here rather than in
	// the constructor because default_provider / model / auto_compact are
	// top-level config fields the frontend registry never sees.
	//
	// settings/models rides modelcap's curated lane menus (credential
	// filtered) — the same table the ACP dropdown renders, so the page
	// never carries a model list of its own.
	for _, fe := range srcs {
		if w, ok := fe.(*controlplane.WebFrontend); ok {
			w.SetSettings(webSettings(cfg))
			w.SetSettingsCatalog(newSettingsCatalog())
			w.SetSettingsProjector(projectSettings)
		}
	}

	// SIGINT/SIGTERM start the graceful drain; Serve owns the
	// choreography (stop ingress → drain → settle, bounded).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := servePlane(ctx, srcs, cfg, stderr); err != nil {
		fmt.Fprintf(stderr, "serve: %v\n", err)
		return err
	}
	return nil
}

// webSettings projects the loaded config into the panel's settings
// snapshot (W5 c_ni7mzw; the panel EDITS it since c_o4v4h7). The values
// are the FILE's, with the documented defaults resolved — because that
// is what the panel edits, and "write then read back" has to answer what
// the file now says:
//
//   - max_concurrency 0/absent → the executor's default (4), read off
//     controlplane.NewExecutor so the number keeps one home.
//   - web_addr "" → DefaultWebAddr.
//   - auto_compact is projected RAW (at_tokens / at_fraction, both zero
//     = off): the panel edits those two keys, and a display string would
//     be a second representation to keep in step.
//   - model / temperature come from the top-level config keys (c_c2hckz);
//     Temperature stays a pointer so "unset" keeps meaning "no
//     temperature key on the wire". Empty Model still means "no
//     preference" — the child resolves the lane default.
//
// The --listen fold is deliberately NOT applied here: it is a startup
// flag, not a persisted value, and letting it override an editable row
// would make a web_addr write invisible on the next read. The restart
// note on those rows is the honest place for "this needs a restart";
// the actual listening address is on the startup banner.
//
// The same function backs SettingsProjector (re-run on every
// settings/get), so the panel reads the CURRENT file, not a startup
// snapshot: that is what makes a settings/set visible on the next read.
func webSettings(cfg config.Config) controlplane.ServeSettings {
	ss := controlplane.ServeSettings{
		Version:         buildinfo.Version(),
		DefaultProvider: cfg.DefaultProvider,
		Model:           cfg.ModelOr(""),
		Temperature:     cfg.TemperatureValue(),
		MaxConcurrency:  controlplane.NewExecutor(controlplane.ExecutorConfig{}).MaxParallel(),
		Yolo:            cfg.ServeYolo(),
		WebAddr:         controlplane.DefaultWebAddr,
	}
	if sc := cfg.Serve; sc != nil {
		if sc.MaxConcurrency > 0 {
			ss.MaxConcurrency = sc.MaxConcurrency
		}
		if sc.WebAddr != "" {
			ss.WebAddr = sc.WebAddr
		}
		ss.Projects = append([]string(nil), sc.Projects...)
	}
	if cfg.AutoCompact != nil {
		ss.AutoCompactTokens = cfg.AutoCompact.AtTokens
		ss.AutoCompactFraction = cfg.AutoCompact.AtFraction
	}
	return ss
}

// projectSettings re-reads config.json for the panel's settings/get
// (c_o4v4h7): a settings/set that just landed must be visible on the
// next read, and a cached startup snapshot cannot do that.
func projectSettings() (controlplane.ServeSettings, error) {
	cfg, err := config.Load()
	if err != nil {
		return controlplane.ServeSettings{}, err
	}
	return webSettings(cfg), nil
}

// effectiveServe folds the --listen flag over the loaded serve
// section: an empty flag returns the section untouched (nil included —
// the absent-section compat path), a set one wins over serve.web_addr
// (flag > config, core's --provider-over-default_provider posture) by
// copy, never mutation — cfg stays the file's truth for servePlane.
// The folded WebAddr walks the exact same constructor path as the
// config value, so the scope gate (checkWebAddr) and the listen own
// bad --listen values with the same exit-2, no-fallback posture.
func effectiveServe(sc *config.ServeConfig, listen string) *config.ServeConfig {
	if listen == "" {
		return sc
	}
	folded := new(config.ServeConfig)
	if sc != nil {
		*folded = *sc
	}
	folded.WebAddr = listen
	return folded
}

// buildFrontends resolves --frontend names against the registry.
// Duplicates are left to Serve to reject (it owns the "two frontends
// sharing a ConvID prefix is crosstalk" rule); unknown names die here.
// After construction, cross-frontend wiring runs: voice hosts its
// upload endpoint on web (pre-Run only, the mount contract).
func buildFrontends(names []string, sc *config.ServeConfig) ([]controlplane.Frontend, error) {
	if len(names) == 0 {
		return nil, errors.New("no frontends selected — pass --frontend=<name> (v1: fake, web, voice)")
	}
	out := make([]controlplane.Frontend, 0, len(names))
	for _, n := range names {
		ctor, ok := frontends[n]
		if !ok {
			return nil, fmt.Errorf("unknown frontend %q (registered: %s)", n, registeredNames())
		}
		out = append(out, ctor(sc))
	}

	// V2 wiring pass: the voice frontend has no transport of its own —
	// attach it to the web frontend built in THIS call (the page is its
	// recorder UI). Voice without web is a config mistake: fail here,
	// not later as a dead frontend.
	var web *controlplane.WebFrontend
	for _, f := range out {
		if w, ok := f.(*controlplane.WebFrontend); ok {
			web = w
		}
	}
	for _, f := range out {
		if v, ok := f.(*controlplane.VoiceFrontend); ok {
			if web == nil {
				return nil, errors.New("--frontend=voice needs --frontend=web in the same serve (voice uses the web page as its recorder UI)")
			}
			v.Attach(web)
		}
	}
	return out, nil
}

func registeredNames() string {
	names := make([]string, 0, len(frontends))
	for n := range frontends {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// executorConfig maps the loaded config onto the executor's config —
// the plane's single child-argv surface, extracted so a test can
// assert the wiring without booting a plane.
//
// MaxParallel is the ONLY config value that rides here. config `model` /
// `temperature` are deliberately NOT copied: each `seek -p` child re-reads
// ~/.seek/config.json at startup (cmd/seek's runCfg.ModelOr /
// runCfg.TemperatureValue — the single read point), which is what makes
// a settings/set write land on the very next message. Snapshotting them
// into an argv flag at serve startup made the panel's "live" classification
// a lie (the stale flag shadowed the child's re-read until a serve
// restart); c_rek5gq's rework removed that path.
func executorConfig(maxParallel int) controlplane.ExecutorConfig {
	return controlplane.ExecutorConfig{MaxParallel: maxParallel}
}

// servePlane runs the plane to completion: frontends fan into the
// Serve supervisor, the Router answers each inbound (commands, bound
// prompts via the executor), ctx cancellation (signal or test)
// triggers the drain. Split from Run so tests drive it with their own
// ctx instead of real signals.
func servePlane(ctx context.Context, fes []controlplane.Frontend, cfg config.Config, stderr io.Writer) error {
	// Config → plane wiring. MaxConcurrency passes through as-is: the
	// zero value means "unset" and controlplane.NewExecutor owns the
	// default, so the number lives in exactly one place (executor.go).
	maxParallel := 0
	var projects []string
	if cfg.Serve != nil {
		maxParallel = cfg.Serve.MaxConcurrency
		projects = cfg.Serve.Projects
	}
	exec := controlplane.NewExecutor(executorConfig(maxParallel))

	store, err := controlplane.OpenBindingStore()
	if err != nil {
		return fmt.Errorf("open bindings store: %w", err)
	}

	// The M2 router is the inbound handler: dedup → DirectAt →
	// command/binding route → exec → session writeback → Send.
	router := controlplane.NewRouter(fes, store, exec, controlplane.RouterConfig{
		Projects:      projects,
		Yolo:          cfg.ServeYolo(),
		LookupSession: sessionLookup(),
	})

	// c_sbiect: the composer's model chip — conv/models (menu) +
	// conv/model (write). Registered here rather than in buildFrontends
	// because the write MUST ride the ROUTER's binding store (the
	// process's sole writer; a second handle would carry its own mutex
	// and could lose a concurrent session writeback). Still pre-Run: Serve
	// is what builds the route tables.
	for _, fe := range fes {
		if w, ok := fe.(*controlplane.WebFrontend); ok {
			w.RegisterConvModelMethods(w.RPCRegistry(), store)
		}
	}

	names := make([]string, len(fes))
	sources := make([]controlplane.ServeSource[controlplane.Inbound], len(fes))
	for i, f := range fes {
		names[i] = f.Name()
		sources[i] = f
	}
	fmt.Fprintf(stderr, "serve: plane up: frontends=[%s] max_parallel=%d yolo=%v candidate_projects=%d\n",
		strings.Join(names, ","), exec.MaxParallel(), cfg.ServeYolo(), len(projects))

	// ServeSource[Inbound] ← Frontend is the structural seam asserted
	// in controlplane/serve.go; Serve handles the rest.
	err = controlplane.Serve(ctx, sources, router.Handle, controlplane.ServeConfig{})
	if err == nil {
		fmt.Fprintln(stderr, "serve: plane down: drained cleanly")
	}
	return err
}

// sessionLookup adapts the sessions store to the router's /resume seam.
// A store is resolved per call rather than cached: session.NewStore is
// stateless (env ladder + MkdirAll, both idempotent), /resume is a
// user-initiated action far from any hot path, and a cached store would
// need synchronisation — Router.Handle runs one goroutine per inbound, so
// two conversations can /resume concurrently. Only the header is read: a
// resume needs the session's cwd, not its messages. Resolution happens at
// CALL time, so serve still touches no filesystem before a frontend exists.
func sessionLookup() func(string) (string, error) {
	return func(id string) (string, error) {
		store, err := session.NewStore()
		if err != nil {
			return "", err
		}
		hdr, lerr := store.LoadHeader(id)
		if lerr != nil {
			return "", lerr
		}
		return hdr.CWD, nil
	}
}

// badConfig prints (unless out is nil — the flag package already
// printed) and returns a usage/config-shaped error wrapped so
// controlplane.ExitCode routes it to exit 2 (frontend-layer / bad
// config) instead of the generic 1.
func badConfig(out io.Writer, err error) error {
	if out != nil {
		fmt.Fprintf(out, "serve: %v\n", err)
	}
	return fmt.Errorf("%w: %v", controlplane.ErrNoFrontends, err)
}

func printHelp(out io.Writer) {
	fmt.Fprintln(out, `seek serve — run the remote control plane

Usage:
  seek serve [--frontend=<name>]...

      Run the plane: the named frontends fan into one inbound queue,
      SIGINT/SIGTERM trigger a graceful drain, and the process exits
      0 (clean) / 1 (work dropped at the drain deadline) / 2 (bad
      config or every frontend failed).

      Flags:
        --frontend N   frontend to launch; repeat for multiple.
                       Registered in the default build: fake, web,
                       voice (voice needs web too — it uses the web
                       page's push-to-talk button as its recorder UI).

        --listen ADDR  web frontend listen address; overrides
                       serve.web_addr for this run. Loopback
                       (127.0.0.1/::1/localhost) and tailnet CGNAT
                       100.64.0.0/10 only — anything else refuses
                       to start (exit 2).

      The web frontend listens on 127.0.0.1:8790 and prints its
      token-bearing URL to stderr on startup; the token also lives
      in ~/.seek/serve/web.token (regenerate by deleting the file).
      To reach it from a tailnet: keep loopback and run
      "tailscale serve --tcp=8790", or set serve.web_addr (one-off:
      --listen) to the machine's tailnet IP (e.g. "100.x.y.z:8790").
      Both accept loopback and tailnet CGNAT (100.64.0.0/10) hosts
      only — 0.0.0.0 and any other address are refused at startup.

      --frontend=voice adds push-to-talk to the web page (hold 🎤,
      speak ≤120 s, release): the clip is transcribed by DeepSeek's
      ASR (DEEPSEEK_API_KEY, billed per second) and enters the plane
      as a message of its own conversation voice:<device-id> — bind
      it separately with "/bind <项目路径>" by voice or from the
      same page after a voice message. Microphone access needs a
      secure context: localhost works out of the box; over a tailnet
      use an HTTPS front ("tailscale serve", not --tcp) or browsers
      deny getUserMedia.

      Config: the optional "serve" section of ~/.seek/config.json
      (projects / max_concurrency / yolo / web_addr — default
      yolo=false, web_addr=127.0.0.1:8790). The top-level "model" /
      "temperature" keys are read by every child run itself at startup
      (the child reloads config.json on each spawn, so a write lands on
      the next message; a resumed conversation keeps its own saved model
      unless the composer chip passes --model).
      Older configs without the section work unchanged.`)
}
