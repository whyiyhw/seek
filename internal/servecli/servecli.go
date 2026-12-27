// Package servecli implements the `seek serve` command (remote control plane,
// docs/prd/feature-remote-control-plane.md — M1b CLI skeleton).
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

// SDK-backed adapters live behind their own build tags (D-F1): a chat frontend
// registers itself from its `//go:build <name>` file's init() in THIS package,
// so the default binary stays SDK-free while tagged builds gain the frontend
// here.
//
// The section they get is already flag-folded — Run's --listen overrides
// web_addr before construction (effectiveServe) — so the one mapping serves
// both sources. The address is scope-gated to loopback + tailnet CGNAT
// (controlplane.checkWebAddr); what slips past the gate dies at the listen —
// startup fails loud either way, never a silent fallback to the default.
var frontends = map[string]func(*config.ServeConfig) controlplane.Frontend{
	"fake": func(*config.ServeConfig) controlplane.Frontend { return fake.New() },
	"web": func(sc *config.ServeConfig) controlplane.Frontend {
		addr := ""
		if sc != nil {
			addr = sc.WebAddr
		}
		fe := controlplane.NewWeb(controlplane.WebConfig{Addr: addr})
		// Register before Run; store resolution is lazy, so this wiring has no
		// filesystem side effects.
		reg := fe.RPCRegistry()
		methods.NewSessionsFromEnv().RegisterAll(reg)
		methods.NewMemories().RegisterAll(reg)
		methods.NewProjectsFromEnv().RegisterAll(reg)
		methods.NewStatsFromEnv().RegisterAll(reg)
		methods.NewHooksFromEnv().RegisterAll(reg)
		// fs/list reach: project_roots ∪ projects ∪ memory roots, plus HOME
		// while project_roots is empty.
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
		fe.RegisterSettingsMethods(reg)
		fe.SetSettingsWriter(newSettingsWriter())
		return fe
	},
	// Voice needs the web page's recorder UI. A missing DEEPSEEK_API_KEY fails
	// per upload, not at startup.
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

// Every error returned is already printed to stderr — cmd/seek maps it onto
// the process exit code via controlplane.ExitCode WITHOUT re-printing.
func Run(args []string, stdout, stderr io.Writer) error {
	// Help is honoured anywhere before "--": flag.Parse's -h returns
	// flag.ErrHelp, which badConfig would turn into exit 2.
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
			// A help request must exit 0, never badConfig's exit 2.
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
	// Filled here, not in the constructor: default_provider / model /
	// auto_compact are top-level config fields the frontend registry never
	// sees.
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

// Projects the current file values with defaults resolved; the --listen fold
// is deliberately not applied, or a web_addr write would be invisible on the
// next read.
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
// : a settings/set that just landed must be visible on the
// next read, and a cached startup snapshot cannot do that.
func projectSettings() (controlplane.ServeSettings, error) {
	cfg, err := config.Load()
	if err != nil {
		return controlplane.ServeSettings{}, err
	}
	return webSettings(cfg), nil
}

// --listen wins over serve.web_addr, by copy and never mutation: cfg stays the
// file's truth.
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

// Duplicates are left to Serve to reject (it owns the "two frontends sharing a
// ConvID prefix is crosstalk" rule); unknown names die here.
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

// Config model / temperature are deliberately not copied into child argv: each
// `seek -p` child re-reads config.json, so a settings/set lands on the next
// message.
func executorConfig(maxParallel int) controlplane.ExecutorConfig {
	return controlplane.ExecutorConfig{MaxParallel: maxParallel}
}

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

	// The model write must use the router's binding store, the sole writer; a
	// second handle has its own mutex and could lose a session writeback.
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

// The store is resolved per call: Router.Handle runs a goroutine per inbound,
// and a cached store would need synchronisation.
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
