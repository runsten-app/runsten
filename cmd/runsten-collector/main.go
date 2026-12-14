// Command runsten-collector polls the Volvo API, the Polestar Data Portal, Tesla's Owner
// API and the Polestar app's API for the vehicles of every account, stores the raw responses in PostgreSQL and derives trips
// and charges from them.
//
// Usage:
//
//	runsten-collector          migrates the database, then collects until SIGTERM
//	runsten-collector connect  attaches RUNSTEN_VOLVO_ACCESS_TOKEN to the instance's
//	                           single account and records its vehicles. Such a token
//	                           (a test token from the developer portal) cannot be
//	                           refreshed: runsten-api connects a Volvo ID durably.
//	runsten-collector rebuild  recomputes the trips and charges of every vehicle from
//	                           the stored snapshots, then exits
//	runsten-collector healthcheck
//	                           probes the health endpoint of a running collector
//	                           (RUNSTEN_HEALTH_ADDR) and exits 0 if it is healthy: the
//	                           image has no shell, the container healthcheck runs this
//
// Configuration through environment variables:
//
//	RUNSTEN_DATABASE_URL        PostgreSQL URL (required)
//	RUNSTEN_TOKEN_KEY           token encryption key, 32 bytes in base64 (required)
//	RUNSTEN_VOLVO_API_KEY       the instance's Volvo application key, vcc-api-key header:
//	                            it reads the connections without their own key (required
//	                            for connect; default: none, only the connections with
//	                            their own key are read)
//	RUNSTEN_VOLVO_CLIENT_ID     Volvo application client ID (default none: the Volvo IDs'
//	                            vehicles are not read, nor their tokens refreshed)
//	RUNSTEN_VOLVO_CLIENT_SECRET its client secret, with it: tokens are refreshed by the
//	                            collector
//	RUNSTEN_VOLVO_BASE_URL      API address (default https://api.volvocars.com)
//	RUNSTEN_VOLVO_AUTH_URL      Volvo ID address (default: the one of the client ID,
//	                            https://auth.volvocars.com/realms/volvocars for vid-…,
//	                            https://volvoid.eu.volvocars.com otherwise)
//	RUNSTEN_VOLVO_ACCESS_TOKEN  user's OAuth token (connect only)
//	RUNSTEN_POLESTAR_BASE_URL   Polestar Data Portal's M2M API address (default
//	                            https://pc-api.polestar.com/eu-north-1/data-portal/m2m):
//	                            the connections with a Polestar credential are read
//	                            through it
//	RUNSTEN_PLEOS_API_URL       the Pleos Vehicle Data API, which reads the Hyundais,
//	                            Kias and Genesises of the connections with a key when the
//	                            flag source.pleos is on (default https://api.pleos.ai)
//	RUNSTEN_SKODA_API_URL       the MyŠkoda Public API, which reads the Škodas of the
//	                            connections with a key when the flag source.skoda is on
//	                            (default https://public.api.connect.skoda-auto.cz)
//	RUNSTEN_FORD_TOKEN_URL      Ford's token endpoint, which refreshes the accesses of the
//	                            connections with an owner's application when the flag
//	                            source.ford is on (default ford.DefaultTokenURL)
//	RUNSTEN_FORD_API_URL        FordConnect Query, which reads their cars (default
//	                            https://api.vehicle.ford.com/fcon-query)
//	RUNSTEN_RENAULT_GIGYA_URL   Renault's Gigya and Kamereon, and the keys of its apps,
//	RUNSTEN_RENAULT_GIGYA_KEY   which read the Renaults, Dacias and Alpines of the
//	RUNSTEN_RENAULT_KAMEREON_URL connections with a sign-in when the flag source.renault
//	RUNSTEN_RENAULT_KAMEREON_KEY is on (defaults: renault-api's, for Europe)
//	RUNSTEN_TESLA_API_URL       Tesla's Owner API address (default
//	                            https://owner-api.teslamotors.com): the connections with
//	                            a Tesla refresh token are read through it; another host
//	                            serving its paths (the simulator, a proxy) may stand in
//	RUNSTEN_TESLA_AUTH_URL      Tesla's authentication address, whose /token refreshes
//	                            the tokens (default https://auth.tesla.com/oauth2/v3)
//	RUNSTEN_POLESTAR_ID_AUTH_URL
//	                            the Polestar ID, which refreshes the tokens of the
//	                            connections with one (default
//	                            https://polestarid.eu.polestar.com)
//	RUNSTEN_POLESTAR_ID_API_URL the Polestar app's API, which reads their cars when the
//	                            flag source.polestar-id is on (default
//	                            https://pc-api.polestar.com/eu-north-1/mystar-v2)
//	RUNSTEN_POLESTAR_ID_DISCOVERY_URL
//	                            the service that answers the host of the Polestar app's
//	                            gRPC battery, under its own scheme (default
//	                            https://cnepmob.volvocars.com)
//	RUNSTEN_POLESTAR_ID_PCCS_URL the Polestar app's gRPC of the charge limit (default
//	                            https://api.pccs-prod.plstr.io)
//	RUNSTEN_BMW_AUTH_URL        BMW's customer authentication, which refreshes the tokens
//	                            of the connections with a CarData client ID (default
//	                            https://customer.bmwgroup.com/gcdm/oauth)
//	RUNSTEN_BMW_API_URL         BMW CarData's API, which reads their cars when the flag
//	                            source.bmw is on (default https://api-cardata.bmwgroup.com)
//	RUNSTEN_BMW_STREAM_URL      BMW CarData's MQTT stream (default
//	                            tls://customer.streaming-cardata.bmwgroup.com:9000;
//	                            tcp:// for the simulator)
//	RUNSTEN_TOKEN_MARGIN        refresh an access token this long before it expires
//	                            (default 2m)
//	RUNSTEN_TOKEN_KEEPALIVE     refresh an idle connection whose refresh token is older
//	                            (default 24h, below the 7 days a refresh token lasts)
//	RUNSTEN_POLL_TICK           pass frequency (default 10s)
//	RUNSTEN_POLL_PARKED         parked vehicle interval (default 10m). The intervals
//	                            below are Volvo's and Polestar's: a Tesla is read at its
//	                            own, and left to sleep (teslasource), a Polestar of the
//	                            Polestar ID at its own (polestaridsource)
//	RUNSTEN_POLL_ACTIVE         driving or charging interval (default 1m)
//	RUNSTEN_POLL_RARE           location, odometer, diagnostics… (default 1h)
//	RUNSTEN_POLL_DETAILS        vehicle details (default 24h)
//	RUNSTEN_VOLVO_DAILY_QUOTA   calls a day per API granted to the Volvo application
//	                            (default 10000), per key. The collector spreads 90 % of
//	                            each key's over the day; the instance's is shared by the
//	                            accounts without their own; above, calls wait.
//	RUNSTEN_VOLVO_QUOTA_PER_USER
//	                            true when Volvo counts the quota per user (Volvo ID)
//	                            rather than per application: each account then has
//	                            its own (default false)
//	RUNSTEN_LOG_LEVEL           debug, info, warn, error (default info)
//	RUNSTEN_DEV_CLOCK_SPEED     development only: the collector's time runs this many
//	                            times faster, as the simulator's SIM_SPEED (default 1).
//	                            The intervals above are then in simulated time.
//	RUNSTEN_DEBUG_ADDR          debug page, e.g. 127.0.0.1:8090 (default: disabled).
//	                            It shows VINs and locations: expose it locally only.
//	RUNSTEN_HEALTH_ADDR         health endpoint, e.g. 127.0.0.1:8091 (default:
//	                            disabled). GET /healthz answers 503 when no pass could
//	                            list the vehicles for 15 minutes.
//	RUNSTEN_ACCESS_RESTRICTED   true when the deployment restricts access to the debug
//	                            page (container port published on the host loopback):
//	                            a non-loopback RUNSTEN_DEBUG_ADDR is then expected, and
//	                            not warned about (default false)
//	RUNSTEN_PRIVATE_DESTINATIONS
//	                            false to publish and send to the Internet only, over
//	                            TLS: an MQTT broker or a webhook's address of a private
//	                            network is refused when connecting (default true: a
//	                            self-hosted instance publishes to its local broker).
//	                            As runsten-api's. RUNSTEN_MQTT_PRIVATE_BROKERS, its
//	                            former name, is read when it is absent (deprecated).
//	RUNSTEN_FLAGS               feature flags, name=true|false separated by commas
//	                            (default: each its own). As runsten-api's.
//	RUNSTEN_GEOCODER_URL        runsten-api's reverse geocoder: when set, the trips and
//	                            charges sent to the webhooks carry the addresses it
//	                            resolved, as the API's (default none)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"runsten/internal/api"
	"runsten/internal/bmw"
	"runsten/internal/catalog"
	"runsten/internal/collector"
	"runsten/internal/collector/bmwsource"
	"runsten/internal/collector/demosource"
	"runsten/internal/collector/fordsource"
	"runsten/internal/collector/pleossource"
	"runsten/internal/collector/polestaridsource"
	"runsten/internal/collector/polestarsource"
	"runsten/internal/collector/renaultsource"
	"runsten/internal/collector/skodasource"
	"runsten/internal/collector/teslasource"
	"runsten/internal/core"
	"runsten/internal/debugui"
	"runsten/internal/demo"
	"runsten/internal/derive"
	"runsten/internal/flags"
	"runsten/internal/flags/eval"
	"runsten/internal/ford"
	"runsten/internal/notify"
	"runsten/internal/oauth"
	"runsten/internal/platform/clock"
	"runsten/internal/platform/health"
	"runsten/internal/platform/httpserver"
	"runsten/internal/platform/secretbox"
	"runsten/internal/pleos"
	"runsten/internal/polestar"
	"runsten/internal/polestarid"
	"runsten/internal/publish/mqtt"
	"runsten/internal/renault"
	"runsten/internal/skoda"
	"runsten/internal/store"
	"runsten/internal/tesla"
	"runsten/internal/volvo"
	"runsten/internal/webhook/sender"
)

type config struct {
	databaseURL  string
	tokenKey     string
	apiKey       string
	baseURL      string
	authURL      string
	polestarURL  string
	pleosURL     string
	skodaURL     string
	renault      renault.Config
	ford         ford.Hosts
	tesla        tesla.Hosts
	polestarID   polestarid.Hosts
	bmw          bmw.Hosts
	bmwStream    string
	clientID     string
	clientSecret string
	accessToken  string
	tokens       oauth.Params
	tick         time.Duration
	intervals    collector.Intervals
	quota        collector.Quota
	logLevel     slog.Level
	debugAddr    string
	healthAddr   string
	restricted   bool
	clockSpeed   float64
	// privateDestinations lets the accounts publish to a broker, and send to a webhook,
	// of a private network, or without TLS. deprecatedBrokers: it was read from
	// RUNSTEN_MQTT_PRIVATE_BROKERS.
	privateDestinations bool
	deprecatedBrokers   bool
	// geocoder: the instance has a reverse geocoder (runsten-api's), whose addresses the
	// webhooks' objects carry.
	geocoder bool
	// flags are those RUNSTEN_FLAGS sets, and unknownFlags the names it gives that this
	// release does not declare.
	flags        map[flags.Name]bool
	unknownFlags []string
}

// version is the release built, set by the build (-ldflags "-X main.version=0.11.0":
// the Dockerfile's VERSION, which a release passes); dev from the sources.
var version = "dev"

const (
	// debugCalls is the number of calls kept in memory by the debug page.
	debugCalls = 500
	// flagsShutdown bounds the flags provider's stop, so that a provider stuck never
	// holds the exit.
	flagsShutdown = 5 * time.Second
	// healthMaxAge is how long the collector stays healthy without a pass that could
	// list the vehicles. A pass calls the due endpoints of each vehicle one after the
	// other, each call bounded by the 30 s client timeout: 15 minutes leaves room for a
	// few slow vehicles and a short database outage.
	healthMaxAge = 15 * time.Minute
	// probeTimeout bounds the healthcheck subcommand, below the container healthcheck
	// timeout.
	probeTimeout = 5 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "runsten-collector:", err)
		os.Exit(1)
	}
}

type command int

const (
	collect command = iota
	connect
	rebuild
	healthcheck
)

func parseCommand(args []string) (command, error) {
	switch {
	case len(args) == 0:
		return collect, nil
	case len(args) == 1 && args[0] == "connect":
		return connect, nil
	case len(args) == 1 && args[0] == "rebuild":
		return rebuild, nil
	case len(args) == 1 && args[0] == "healthcheck":
		return healthcheck, nil
	}
	return 0, fmt.Errorf("unknown command %q (expected: connect, rebuild, healthcheck)", args)
}

func run(args []string) error {
	cmd, err := parseCommand(args)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(os.Getenv, cmd)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.logLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cmd == healthcheck {
		return health.Probe(ctx, &http.Client{Timeout: probeTimeout}, cfg.healthAddr) //nolint:wrapcheck // already has context
	}

	box, err := secretbox.FromBase64(cfg.tokenKey)
	if err != nil {
		return fmt.Errorf("RUNSTEN_TOKEN_KEY: %w", err)
	}
	applied, err := store.Migrate(ctx, cfg.databaseURL)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	if len(applied) > 0 {
		log.Info("migrations applied", "migrations", applied)
	}
	st, err := store.Open(ctx, cfg.databaseURL, box)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer st.Close()

	cat, err := catalog.Load()
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	norm := normalizers()
	deriver := derive.New(st, norm, core.DefaultParams(), capacities{catalog: cat, vehicle: vehicleOf(st)}, log)
	if cmd == rebuild {
		return rebuildAll(ctx, st, deriver, norm, log)
	}

	hc := &http.Client{Timeout: 30 * time.Second}
	api := volvo.NewClient(cfg.baseURL, cfg.apiKey, hc)

	if cmd == connect {
		account, err := st.SingleAccount(ctx)
		if err != nil {
			return fmt.Errorf("connect: account: %w", err)
		}
		vins, err := oauth.Enroll(ctx, st, api, account, oauth.APIKey{}, oauth.Credentials{AccessToken: cfg.accessToken}, oauth.Cap{})
		if err != nil {
			return fmt.Errorf("connect: %w", err)
		}
		log.Warn("connection saved with a token that cannot be refreshed: use runsten-api for a lasting connection",
			"account", account, "vehicles", len(vins))
		return nil
	}

	var clk clock.Clock = clock.Real{}
	if cfg.clockSpeed != 1 {
		latest, err := latestPass(ctx, st)
		if err != nil {
			return fmt.Errorf("development clock: %w", err)
		}
		clk = devClock(clk, cfg.clockSpeed, latest)
		// runsten-api stamps a new connection in real time, days behind this clock: the
		// lifetime of its refresh token would be over at once. The simulator decides.
		cfg.tokens.RefreshTTL = 0
		log.Warn("development clock: time runs faster than real time", "speed", cfg.clockSpeed, "now", clk.Now())
	}

	auth := volvo.NewAuthClient(volvo.AuthConfig{BaseURL: cfg.authURL, ClientID: cfg.clientID, ClientSecret: cfg.clientSecret}, hc)
	tokens := oauth.NewManager(st, auth, clk, cfg.tokens, log)

	// serve runs an optional side server until ctx is canceled.
	serve := func(addr string, h http.Handler) <-chan error {
		done := make(chan error, 1)
		if addr == "" {
			done <- nil
			return done
		}
		go func() { done <- httpserver.Run(ctx, httpserver.New(addr, h, log), log) }()
		return done
	}

	var obs collector.Observer
	var debugDone <-chan error
	if cfg.debugAddr != "" {
		journal := debugui.New(debugCalls, clock.Real{})
		obs = journal
		httpserver.WarnIfExposed(log, cfg.debugAddr, cfg.restricted, "debug page exposed beyond this machine: it shows VINs and positions")
		debugDone = serve(cfg.debugAddr, journal)
	} else {
		debugDone = serve("", nil)
	}
	beat := health.NewHeartbeat(clock.Real{}, healthMaxAge)
	healthMux := http.NewServeMux()
	healthMux.Handle("GET "+health.Path, beat)
	healthDone := serve(cfg.healthAddr, healthMux)

	// The flags of RUNSTEN_FLAGS, unless an extension brings its own provider.
	features := eval.New(log)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flagsShutdown)
		defer cancel()
		_ = features.Shutdown(ctx)
	}()
	if err := features.Use(ctx, eval.Env(cfg.flags), ""); err != nil {
		return fmt.Errorf("flags: %w", err)
	}
	for _, name := range cfg.unknownFlags {
		log.Warn("RUNSTEN_FLAGS names a flag this release does not have: ignored", "flag", name)
	}
	if cfg.deprecatedBrokers {
		log.Warn("RUNSTEN_MQTT_PRIVATE_BROKERS is deprecated: name it RUNSTEN_PRIVATE_DESTINATIONS")
	}

	cfg.quota.NoInstanceKey = cfg.apiKey == ""
	log.Info("collector started", "version", version, "tick", cfg.tick.String(), "base_url", cfg.baseURL, "auth_url", cfg.authURL,
		"polestar_base_url", cfg.polestarURL, "pleos_api_url", cfg.pleosURL, "skoda_api_url", cfg.skodaURL,
		"renault_gigya_url", cfg.renault.GigyaURL, "renault_kamereon_url", cfg.renault.KamereonURL,
		"ford_token_url", cfg.ford.Token, "ford_api_url", cfg.ford.API,
		"tesla_api_url", cfg.tesla.API, "tesla_auth_url", cfg.tesla.Auth,
		"polestar_id_auth_url", cfg.polestarID.Auth, "polestar_id_api_url", cfg.polestarID.API,
		"polestar_id_discovery_url", cfg.polestarID.Discovery, "polestar_id_pccs_url", cfg.polestarID.PCCS,
		"bmw_auth_url", cfg.bmw.Auth, "bmw_api_url", cfg.bmw.API, "bmw_stream_url", cfg.bmwStream,
		"daily_quota", cfg.quota.Daily, "quota_per_user", cfg.quota.PerUser, "instance_key", cfg.apiKey != "",
		"private_destinations", cfg.privateDestinations, "geocoder", cfg.geocoder,
		"heap_mib", collector.HeapBytes()>>20, "total_mib", collector.TotalBytes()>>20, "memory_limit_mib", memoryLimitMiB())
	// The notifications' kinds and their Notifier, which sends nothing until an extension
	// gives it a PushSender: each derivation tells of its charges and trips, a check of
	// the connections of their credentials.
	notifier := notify.New(notify.NewRegistry(), st, clk, log)
	// The alerts on a vehicle's state, evaluated on each reading and every few minutes, and
	// stated to MQTT's binary sensors.
	alerts := &stateAlerts{
		current: deriver.Current, records: deriver.Records, lowSince: deriver.LowSince, places: st.Places, targets: st.Targets,
		notifier: notifier, clk: clk, log: log,
	}
	der := variants{
		Deriver: notifying{
			update: deriver.UpdateResult, current: deriver.Current, purposes: tripPurposes(st),
			notifier: notifier, alerts: alerts, clk: clk, log: log,
		},
		capacities: capacities{catalog: cat, vehicle: vehicleOf(st)},
		current:    deriver.Current, set: st.SetVariantInEffect, clk: clk,
	}
	c := collector.New(api, st, tokens, clk, cfg.intervals, cfg.quota, log, obs, der)
	if cfg.clientID == "" {
		c.WithoutVolvo()
		log.Warn("no Volvo application (RUNSTEN_VOLVO_CLIENT_ID): the Volvo IDs' vehicles are not read")
	}
	c.AddSource(polestarsource.New(polestar.NewClient(cfg.polestarURL, hc), polestarCredential(st)), st)
	c.AddSource(teslasource.New(tesla.NewClient(cfg.tesla, hc), st), st)
	// An account whose flag is off no longer reads its Teslas (ADR 0039 F4): its token
	// and their history stay, read again once it is on.
	c.SetGate(tesla.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourceTesla, account)
	})
	c.AddSource(polestaridsource.New(polestarid.NewClient(cfg.polestarID, hc), polestarIDStore{st}), st)
	// The same for the Polestar ID, off by default: its unofficial API is the instance's
	// choice (ADR 0042).
	c.SetGate(polestarid.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourcePolestarID, account)
	})
	bmwSource := bmwsource.New(bmw.NewClient(cfg.bmw, hc), cfg.bmwStream, bmwStore{st}, clk)
	// The subscriptions to the stream, closed when the collector stops: BMW allows one per
	// account, which a collector restarted at once would find taken otherwise.
	bmwCtx, stopBMW := context.WithCancel(ctx)
	bmwDone := make(chan struct{})
	go func() { defer close(bmwDone); bmwSource.Run(bmwCtx) }()
	defer func() { stopBMW(); <-bmwDone }()
	c.AddSource(bmwSource, st)
	// BMW's too, on by default: an instance may turn it off (ADR 0045 §8).
	c.SetGate(bmw.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourceBMW, account)
	})
	pleosSource := pleossource.New(pleos.NewClient(cfg.pleosURL, hc), pleosCredential(st), clk)
	c.AddSource(pleosSource, st)
	// The same flag gates the three brands, on by default: an instance may turn it off
	// while the source is in beta (ADR 0049 §9).
	for _, b := range pleos.Brands() {
		c.SetGate(b.Provider(), func(ctx context.Context, account string) bool {
			return features.Enabled(ctx, flags.SourcePleos, account)
		})
	}
	c.AddSource(skodasource.New(skoda.NewClient(cfg.skodaURL, hc), skodaCredential(st), st, clk), st)
	// Škoda's, on by default: a self-hosted instance read by the owner is the personal use
	// Škoda's terms allow; an instance serving others turns it off.
	c.SetGate(skoda.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourceSkoda, account)
	})
	c.AddSource(renaultsource.New(renault.NewClient(cfg.renault, hc), renaultCredential(st), clk), st)
	// Ford's, off by default: not checked on a real car yet.
	c.AddSource(fordsource.New(ford.NewClient(cfg.ford, hc), fordStore{st}, clk), st)
	c.SetGate(ford.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourceFord, account)
	})
	// Renault's, off by default: the My Renault app's API is unofficial (ADR 0050 §8).
	c.SetGate(renault.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourceRenault, account)
	})
	// The demo vehicle, simulated here, off by default: it is no one's car.
	demoWeek, err := demo.New()
	if err != nil {
		return fmt.Errorf("demo vehicle: %w", err)
	}
	c.AddSource(demosource.New(demoWeek, clk), st)
	c.SetGate(demo.Source, func(ctx context.Context, account string) bool {
		return features.Enabled(ctx, flags.SourceDemo, account)
	})
	pub := mqtt.New(st, deriver, models{catalog: cat, vehicle: vehicleOf(st)}, clk, !cfg.privateDestinations, log)
	defer pub.Close()
	pub.WithAlerts(&alertStates{notifier: notifier, records: deriver.Records, places: st.Places})
	c.SetPublisher(pub)
	objects := eventServer(st, deriver, cat, cfg.geocoder, clk, log)
	c.SetReleaser(releaser{st: st, objects: objects, mqtt: pub, clk: clk, log: log})
	if err := registerExtensions(ctx, extensions{
		getenv: os.Getenv, databaseURL: cfg.databaseURL, collector: c, flags: features, notifier: notifier, objects: objects, log: log,
	}); err != nil {
		return fmt.Errorf("extensions: %w", err)
	}
	creds := credentials{
		accounts: func(ctx context.Context) ([]string, error) {
			targets, err := st.Targets(ctx)
			return accountsOf(targets, func(t collector.Target) string { return t.AccountID }), err
		},
		connections: st.NotifyConnections, purge: st.PurgeDeliveries, notifier: notifier, clk: clk, log: log,
	}
	alertsCtx, stopAlerts := context.WithCancel(ctx)
	alertsDone := make(chan struct{})
	go func() { defer close(alertsDone); alerts.run(alertsCtx) }()
	defer func() { stopAlerts(); <-alertsDone }()
	credsCtx, stopCreds := context.WithCancel(ctx)
	credsDone := make(chan struct{})
	go func() { defer close(credsDone); creds.run(credsCtx) }()
	defer func() { stopCreds(); <-credsDone }()
	// The webhooks' sender, its own loop: a delivery never holds the reading of the
	// vehicles back.
	hooks := sender.New(st, c.Withheld, clk, version, !cfg.privateDestinations, log)
	hooksCtx, stopHooks := context.WithCancel(ctx)
	hooksDone := make(chan struct{})
	go func() { defer close(hooksDone); hooks.Run(hooksCtx) }()
	defer func() { stopHooks(); <-hooksDone }()
	memoryCtx, stopMemory := context.WithCancel(ctx)
	memoryDone := make(chan struct{})
	go func() { defer close(memoryDone); logMemory(memoryCtx, log, c) }()
	defer func() { stopMemory(); <-memoryDone }()
	if err := c.Run(ctx, cfg.tick, beat.Beat); err != nil {
		return fmt.Errorf("collect: %w", err)
	}
	if err := <-debugDone; err != nil {
		return fmt.Errorf("debug page: %w", err)
	}
	if err := <-healthDone; err != nil {
		return fmt.Errorf("health endpoint: %w", err)
	}
	log.Info("collector stopped")
	return nil
}

// polestarCredential reads the credential of a Polestar connection from the store.
func polestarCredential(st *store.Store) func(ctx context.Context, accountID, connectionID string) (polestar.Credential, error) {
	return func(ctx context.Context, accountID, connectionID string) (polestar.Credential, error) {
		c, err := st.PolestarCredential(ctx, accountID, connectionID)
		if err != nil {
			return polestar.Credential{}, fmt.Errorf("polestar credential: %w", err)
		}
		return polestar.Credential{ClientID: c.ClientID, ClientSecret: c.ClientSecret, AccountID: c.AccountID}, nil
	}
}

// polestarIDStore keeps the Polestar ID connections' credentials in the store.
type polestarIDStore struct{ st *store.Store }

func (p polestarIDStore) PolestarIDCredential(ctx context.Context, accountID, connectionID string) (polestaridsource.Credential, error) {
	c, setAt, err := p.st.PolestarIDCredential(ctx, accountID, connectionID)
	if err != nil {
		return polestaridsource.Credential{}, fmt.Errorf("polestar id credential: %w", err)
	}
	return polestaridsource.Credential{Refresh: c.Refresh, Email: c.Email, Password: c.Password, SetAt: setAt}, nil
}

func (p polestarIDStore) RotatePolestarIDToken(ctx context.Context, accountID, connectionID string, setAt time.Time, token string) error {
	return p.st.RotatePolestarIDToken(ctx, accountID, connectionID, setAt, token) //nolint:wrapcheck // the store's, with its context
}

// bmwStore keeps the BMW connections' credentials in the store.
type bmwStore struct{ st *store.Store }

func (b bmwStore) BMWCredential(ctx context.Context, accountID, connectionID string) (bmwsource.Credential, error) {
	c, setAt, err := b.st.BMWCredential(ctx, accountID, connectionID)
	if err != nil {
		return bmwsource.Credential{}, fmt.Errorf("bmw credential: %w", err)
	}
	return bmwsource.Credential{
		ClientID: c.ClientID, GCID: c.GCID, Refresh: c.Refresh, ContainerID: c.ContainerID,
		ContainerName: c.ContainerName, SetAt: setAt,
	}, nil
}

func (b bmwStore) RotateBMWToken(ctx context.Context, accountID, connectionID string, setAt time.Time, token string) error {
	return b.st.RotateBMWToken(ctx, accountID, connectionID, setAt, token) //nolint:wrapcheck // the store's, with its context
}

func (b bmwStore) SetBMWContainer(ctx context.Context, accountID, connectionID string, setAt time.Time, containerID, name string) error {
	return b.st.SetBMWContainer(ctx, accountID, connectionID, setAt, containerID, name) //nolint:wrapcheck // the store's, with its context
}

// extensions is what registerExtensions gets: the premium build's modules set the
// collector's read policy, and read their own configuration with getenv. They may give
// flags a provider of their own (eval.Evaluator.Use), in place of RUNSTEN_FLAGS's. They
// give notifier its PushSender (notify.Notifier.SetSender) and its Fallback for an
// account without a device (notify.Notifier.SetFallback), register their own kinds
// of notification, and hide kinds from an account (notify.Notifier.SetHiddenKinds): a
// kind hidden from it is never evaluated nor told for it. They give objects, which
// renders the webhooks' trips and charges, the accounts' Limits runsten-api has
// (objects.Limits): an object never differs from the API's.
type extensions struct {
	getenv      func(string) string
	databaseURL string
	collector   *collector.Collector
	flags       *eval.Evaluator
	notifier    *notify.Notifier
	objects     *api.Server
	log         *slog.Logger
}

// rebuildAll recomputes the events of every vehicle norm reads the provider of.
// Rebuilding is idempotent: it replaces the events, it never adds to them. A vehicle of
// a provider no normalizer reads (an extension's, absent from this build) is left alone:
// rebuilt without its readings, it would lose its trips and charges.
func rebuildAll(ctx context.Context, st *store.Store, d *derive.Deriver, norm derive.Normalizer, log *slog.Logger) error {
	targets, err := st.Targets(ctx)
	if err != nil {
		return fmt.Errorf("rebuild: %w", err)
	}
	read := readProviders(norm)
	for _, t := range targets {
		if !read(t.Provider) {
			log.Warn("events not rebuilt: no normalizer reads the vehicle's provider", "vehicle", t.VehicleID, "provider", t.Provider)
			continue
		}
		res, err := d.Rebuild(ctx, t.AccountID, t.VehicleID)
		if err != nil {
			return fmt.Errorf("rebuild vehicle %s: %w", t.VehicleID, err)
		}
		log.Info("events rebuilt", "vehicle", t.VehicleID, "trips", len(res.Trips), "charges", len(res.Charges))
	}
	return nil
}

// readProviders tells whether norm reads the readings of a provider's connections, each
// provider being the source of its readings; Volvo's for an empty one. A source of
// several providers (the Pleos Vehicle Data API's, one per brand) reads each of theirs.
func readProviders(norm derive.Normalizer) func(provider string) bool {
	sources := map[string]bool{}
	for _, k := range norm.Kinds() {
		sources[k.Source] = true
	}
	return func(provider string) bool {
		if provider == "" {
			provider = volvo.Source
		}
		if b, ok := pleos.BrandOf(provider); ok {
			provider = b.SourceOf()
		}
		return sources[provider]
	}
}

func loadConfig(getenv func(string) string, cmd command) (config, error) {
	cfg := config{
		baseURL:     volvo.DefaultBaseURL,
		polestarURL: polestar.DefaultBaseURL,
		pleosURL:    pleos.DefaultBaseURL,
		skodaURL:    skoda.DefaultBaseURL,
		renault:     renault.DefaultConfig(),
		ford:        ford.DefaultHosts(),
		tesla:       tesla.Hosts{API: tesla.DefaultAPIURL, Auth: tesla.DefaultAuthURL},
		polestarID: polestarid.Hosts{
			Auth: polestarid.DefaultAuthURL, API: polestarid.DefaultAPIURL,
			Discovery: polestarid.DefaultDiscoveryURL, PCCS: polestarid.DefaultPCCSURL,
		},
		bmw:        bmw.Hosts{Auth: bmw.DefaultAuthURL, API: bmw.DefaultAPIURL},
		bmwStream:  bmw.DefaultStreamURL,
		tokens:     oauth.DefaultParams(),
		tick:       10 * time.Second,
		intervals:  collector.DefaultIntervals(),
		quota:      collector.DefaultQuota(),
		logLevel:   slog.LevelInfo,
		clockSpeed: 1,

		privateDestinations: true,
	}
	var errs []error
	for name, dst := range map[string]*string{"RUNSTEN_DEBUG_ADDR": &cfg.debugAddr, "RUNSTEN_HEALTH_ADDR": &cfg.healthAddr} {
		if v := getenv(name); v != "" {
			if _, _, err := net.SplitHostPort(v); err != nil {
				errs = append(errs, fmt.Errorf("%s %q: host:port expected", name, v))
			}
			*dst = v
		}
	}
	if cmd == healthcheck {
		if cfg.healthAddr == "" {
			errs = append(errs, errors.New("RUNSTEN_HEALTH_ADDR is required: the collector has no health endpoint without it"))
		}
		return cfg, errors.Join(errs...)
	}
	required := map[string]*string{
		"RUNSTEN_DATABASE_URL": &cfg.databaseURL,
		"RUNSTEN_TOKEN_KEY":    &cfg.tokenKey,
	}
	cfg.apiKey = getenv("RUNSTEN_VOLVO_API_KEY")
	if cmd == connect { // a test token of the portal, listed with the instance's key
		required["RUNSTEN_VOLVO_API_KEY"] = &cfg.apiKey
		required["RUNSTEN_VOLVO_ACCESS_TOKEN"] = &cfg.accessToken
	}
	if cmd == collect {
		cfg.clientID, cfg.clientSecret = getenv("RUNSTEN_VOLVO_CLIENT_ID"), getenv("RUNSTEN_VOLVO_CLIENT_SECRET")
		if (cfg.clientID == "") != (cfg.clientSecret == "") {
			errs = append(errs, errors.New("RUNSTEN_VOLVO_CLIENT_ID and RUNSTEN_VOLVO_CLIENT_SECRET go together: set both, or neither on an instance without Volvo"))
		}
	}
	for name, dst := range required {
		if *dst = getenv(name); *dst == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	cfg.geocoder = getenv("RUNSTEN_GEOCODER_URL") != ""
	bools := map[string]*bool{
		"RUNSTEN_ACCESS_RESTRICTED":    &cfg.restricted,
		"RUNSTEN_VOLVO_QUOTA_PER_USER": &cfg.quota.PerUser,
	}
	for name, dst := range bools {
		if v := getenv(name); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %q: true or false expected", name, v))
			}
			*dst = b
		}
	}
	{
		var err error
		if cfg.privateDestinations, cfg.deprecatedBrokers, err = privateDestinations(getenv, true); err != nil {
			errs = append(errs, err)
		}
	}
	// The keys of Renault's apps: public, in their pages and their code (ADR 0050 §3).
	for name, dst := range map[string]*string{
		"RUNSTEN_RENAULT_GIGYA_KEY": &cfg.renault.GigyaKey, "RUNSTEN_RENAULT_KAMEREON_KEY": &cfg.renault.KamereonKey,
	} {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			*dst = v
		}
	}
	for name, dst := range map[string]*string{
		"RUNSTEN_VOLVO_BASE_URL": &cfg.baseURL, "RUNSTEN_VOLVO_AUTH_URL": &cfg.authURL, "RUNSTEN_POLESTAR_BASE_URL": &cfg.polestarURL,
		"RUNSTEN_PLEOS_API_URL": &cfg.pleosURL, "RUNSTEN_SKODA_API_URL": &cfg.skodaURL,
		"RUNSTEN_RENAULT_GIGYA_URL": &cfg.renault.GigyaURL, "RUNSTEN_RENAULT_KAMEREON_URL": &cfg.renault.KamereonURL,
		"RUNSTEN_FORD_TOKEN_URL": &cfg.ford.Token, "RUNSTEN_FORD_API_URL": &cfg.ford.API,
		"RUNSTEN_TESLA_API_URL": &cfg.tesla.API, "RUNSTEN_TESLA_AUTH_URL": &cfg.tesla.Auth,
		"RUNSTEN_POLESTAR_ID_AUTH_URL": &cfg.polestarID.Auth, "RUNSTEN_POLESTAR_ID_API_URL": &cfg.polestarID.API,
		"RUNSTEN_POLESTAR_ID_DISCOVERY_URL": &cfg.polestarID.Discovery, "RUNSTEN_POLESTAR_ID_PCCS_URL": &cfg.polestarID.PCCS,
		"RUNSTEN_BMW_AUTH_URL": &cfg.bmw.Auth, "RUNSTEN_BMW_API_URL": &cfg.bmw.API,
	} {
		if v := getenv(name); v != "" {
			if u, err := url.Parse(v); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				errs = append(errs, fmt.Errorf("%s %q: http(s) URL expected", name, v))
			}
			*dst = v
		}
	}
	if v := getenv("RUNSTEN_BMW_STREAM_URL"); v != "" {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "tls" && u.Scheme != "tcp") || u.Port() == "" {
			errs = append(errs, fmt.Errorf("RUNSTEN_BMW_STREAM_URL %q: tls:// or tcp:// URL with a port expected", v))
		}
		cfg.bmwStream = v
	}
	if cfg.authURL == "" {
		cfg.authURL = volvo.AuthURL(cfg.clientID)
	}
	durations := map[string]*time.Duration{
		"RUNSTEN_TOKEN_MARGIN":    &cfg.tokens.Margin,
		"RUNSTEN_TOKEN_KEEPALIVE": &cfg.tokens.KeepAlive,
		"RUNSTEN_POLL_TICK":       &cfg.tick,
		"RUNSTEN_POLL_PARKED":     &cfg.intervals.Parked,
		"RUNSTEN_POLL_ACTIVE":     &cfg.intervals.Active,
		"RUNSTEN_POLL_RARE":       &cfg.intervals.Rare,
		"RUNSTEN_POLL_DETAILS":    &cfg.intervals.Details,
	}
	for name, dst := range durations {
		if v := getenv(name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				errs = append(errs, fmt.Errorf("%s %q: duration > 0 expected", name, v))
			}
			*dst = d
		}
	}
	if cfg.tokens.KeepAlive >= cfg.tokens.RefreshTTL {
		errs = append(errs, fmt.Errorf("RUNSTEN_TOKEN_KEEPALIVE %s: must be below %s, the lifetime of a refresh token",
			cfg.tokens.KeepAlive, cfg.tokens.RefreshTTL))
	}
	if v := getenv("RUNSTEN_VOLVO_DAILY_QUOTA"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("RUNSTEN_VOLVO_DAILY_QUOTA %q: integer > 0 expected", v))
		}
		cfg.quota.Daily = n
	}
	if v := getenv("RUNSTEN_DEV_CLOCK_SPEED"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			errs = append(errs, fmt.Errorf("RUNSTEN_DEV_CLOCK_SPEED %q: number > 0 expected", v))
		}
		cfg.clockSpeed = f
	}
	if v := getenv("RUNSTEN_LOG_LEVEL"); v != "" {
		if err := cfg.logLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("RUNSTEN_LOG_LEVEL %q: %w", v, err))
		}
	}
	var err error
	if cfg.flags, cfg.unknownFlags, err = flags.Parse(getenv("RUNSTEN_FLAGS")); err != nil {
		errs = append(errs, fmt.Errorf("RUNSTEN_FLAGS: %w", err))
	}
	return cfg, errors.Join(errs...)
}

// pleosCredential reads the key of a Pleos connection from the store, with its brand.
func pleosCredential(st *store.Store) func(ctx context.Context, accountID, connectionID string) (pleossource.Credential, error) {
	return func(ctx context.Context, accountID, connectionID string) (pleossource.Credential, error) {
		c, provider, err := st.PleosCredential(ctx, accountID, connectionID)
		if err != nil {
			return pleossource.Credential{}, fmt.Errorf("pleos credential: %w", err)
		}
		brand, ok := pleos.BrandOf(provider)
		if !ok {
			return pleossource.Credential{}, fmt.Errorf("pleos credential: %s is no brand's provider", provider)
		}
		return pleossource.Credential{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Brand: brand}, nil
	}
}

// fordStore keeps the Ford connections' credentials in the store.
type fordStore struct{ st *store.Store }

func (f fordStore) FordCredential(ctx context.Context, accountID, connectionID string) (fordsource.Credential, error) {
	c, setAt, err := f.st.FordCredential(ctx, accountID, connectionID)
	if err != nil {
		return fordsource.Credential{}, fmt.Errorf("ford credential: %w", err)
	}
	return fordsource.Credential{
		Application: ford.Application{ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURI: c.RedirectURI},
		Refresh:     c.Refresh, SetAt: setAt,
	}, nil
}

func (f fordStore) RotateFordToken(ctx context.Context, accountID, connectionID string, setAt time.Time, token string) error {
	return f.st.RotateFordToken(ctx, accountID, connectionID, setAt, token) //nolint:wrapcheck // the store's, with its context
}

func (f fordStore) SetCredentialExpiry(ctx context.Context, accountID, connectionID string, setAt, expiresAt time.Time) error {
	return f.st.SetCredentialExpiry(ctx, accountID, connectionID, setAt, expiresAt) //nolint:wrapcheck // the store's, with its context
}

// renaultCredential reads the sign-in of a Renault connection from the store.
func renaultCredential(st *store.Store) func(ctx context.Context, accountID, connectionID string) (renaultsource.Credential, error) {
	return func(ctx context.Context, accountID, connectionID string) (renaultsource.Credential, error) {
		c, err := st.RenaultCredential(ctx, accountID, connectionID)
		if err != nil {
			return renaultsource.Credential{}, fmt.Errorf("renault credential: %w", err)
		}
		return renaultsource.Credential{
			Session:  renault.Session{LoginToken: c.LoginToken, Device: renault.Device{GMID: c.GMID, UCID: c.UCID}},
			PersonID: c.PersonID, Country: c.Country,
		}, nil
	}
}

// skodaCredential reads the key of a Škoda connection from the store, and when it was set.
func skodaCredential(st *store.Store) func(ctx context.Context, accountID, connectionID string) (skodasource.Credential, error) {
	return func(ctx context.Context, accountID, connectionID string) (skodasource.Credential, error) {
		key, setAt, err := st.SkodaCredential(ctx, accountID, connectionID)
		if err != nil {
			return skodasource.Credential{}, fmt.Errorf("skoda credential: %w", err)
		}
		return skodasource.Credential{APIKey: key, SetAt: setAt}, nil
	}
}

// normalizers reads the stored responses of every source: the core's, and those an
// extension adds.
func normalizers() derive.Normalizer {
	return derive.Sources(append([]derive.Normalizer{
		volvo.Normalizer{},
		polestar.Normalizer{},
		tesla.Normalizer{},
		polestarid.Normalizer{},
		bmw.Normalizer{},
		pleos.Normalizer{},
		skoda.Normalizer{},
		renault.Normalizer{},
		ford.Normalizer{},
		demo.Normalizer{},
	}, extensionNormalizers()...)...)
}

// privateDestinations reads RUNSTEN_PRIVATE_DESTINATIONS, or RUNSTEN_MQTT_PRIVATE_BROKERS,
// its former name, when it is absent (deprecated: true when that one was read). def
// holds when neither is set.
func privateDestinations(getenv func(string) string, def bool) (value, deprecated bool, err error) {
	name, v := "RUNSTEN_PRIVATE_DESTINATIONS", getenv("RUNSTEN_PRIVATE_DESTINATIONS")
	if v == "" {
		if v = getenv("RUNSTEN_MQTT_PRIVATE_BROKERS"); v == "" {
			return def, false, nil
		}
		name, deprecated = "RUNSTEN_MQTT_PRIVATE_BROKERS", true
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def, deprecated, fmt.Errorf("%s %q: true or false expected", name, v)
	}
	return b, deprecated, nil
}
