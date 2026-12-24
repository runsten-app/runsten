// Command runsten-simulator is a fake backend mimicking the Volvo Cars API, the
// Polestar Data Portal's M2M API (under polestarapi.Prefix, for the scenarios of
// brand polestar, with the credential polestarapi.DevCredential), Tesla's Owner API
// (under teslaapi.APIPrefix, its token under teslaapi.AuthPrefix and its faults under
// teslaapi.ControlPrefix, for the scenarios of brand tesla, with the refresh token
// teslaapi.DevRefreshToken), the Pleos Vehicle Data API of Hyundai, Kia and Genesis (its
// key, its vehicles and their status under pleosapi.Prefix, its faults under
// pleosapi.ControlPrefix, for the scenarios of brand hyundai, kia or genesis, with the key
// pleosapi.DevCredential), the MyŠkoda Public API (its one endpoint under skodaapi.Prefix,
// its faults under skodaapi.ControlPrefix, for the scenarios of brand skoda, with the key
// skodaapi.DevAPIKey), the My Renault app's API (Gigya under renaultapi.GigyaPrefix and
// Kamereon under renaultapi.KamereonPrefix, its faults under renaultapi.ControlPrefix, for
// the scenarios of brand renault, dacia or alpine, signed in as renaultapi.DevEmail with the
// keys renaultapi.DevGigyaKey and DevKamereonKey), FordConnect Query (its sign-in, its token
// endpoint and its API under fordapi.Prefix, its faults under fordapi.ControlPrefix, for the
// scenarios of brand ford, with the application fordapi.DevApplication), the Polestar app's API read with the Polestar ID (under
// polestaridapi.Prefix, its faults under polestaridapi.ControlPrefix, its gRPC services at
// their paths over HTTP/2 without TLS, for the scenarios of brand polestar with source
// polestar_id, signed in as polestaridapi.DevEmail), BMW CarData (its device flow and
// tokens under bmwapi.AuthPrefix, its API under bmwapi.APIPrefix and its faults under
// bmwapi.ControlPrefix, for the scenarios of brand bmw or mini, with the client ID
// bmwapi.DevClientID; its MQTT stream, without TLS, on SIM_BMW_STREAM_ADDR), and
// Aximote's public
// API for the imports (/api/public/v1/, its token
// aximoteapi.DevToken): an electric car with the first scenario's VIN, whose history
// ends a month before the simulator started. For compose-test, it also receives
// webhooks (under webhookrecv.Prefix, /_webhooks): it verifies their signature with the
// secret it is given, and tells what it received.
//
// Configuration through environment variables:
//
//	SIM_ADDR                listen address (default :8080)
//	SIM_SCENARIO            path to the YAML scenario, or a comma-separated list of them,
//	                        one vehicle each (required)
//	SIM_SPEED               time acceleration factor (default 1)
//	SIM_DRIVE_UPLOAD        upload interval while driving (default 1m)
//	SIM_DAILY_QUOTA         calls per day, per API and per key (default 10000, 0 = unlimited)
//	SIM_API_KEYS            application keys accepted, comma separated, each with its own
//	                        quota (default: any key); another key is refused (401)
//	SIM_RATE_PER_MINUTE     requests per minute, per token and key (default 100, 0 = unlimited)
//	SIM_TOKEN_TTL           validity of a token not issued by the simulator, from its
//	                        first use (default 0 = unlimited)
//	SIM_CLIENT_ID           registered application (default runsten-dev)
//	SIM_CLIENT_SECRET       its secret (default runsten-dev-secret)
//	SIM_REDIRECT_URI        its redirect URI (default http://127.0.0.1:8081/auth/volvo/callback)
//	SIM_ACCESS_TOKEN_TTL    lifetime of the access tokens issued (default 1799s)
//	SIM_REFRESH_TOKEN_TTL   a refresh token must be used within (default 168h)
//	SIM_GRANT_TTL           grant lifetime from the authorization (default 4320h)
//	SIM_DATABASE_URL        PostgreSQL database of its own where the simulated Volvo ID
//	                        keeps its grants and tokens across restarts (default: none,
//	                        in memory only)
//	SIM_ERROR_RATE          share of random 5xx errors, in [0, 1] (default 0)
//	SIM_LATENCY             latency added to each response, in real time (default 0)
//	SIM_POLESTAR_CLIENT_ID  the Polestar credential's client ID (default runsten-dev)
//	SIM_POLESTAR_CLIENT_SECRET  its secret (default runsten-dev-secret)
//	SIM_POLESTAR_ACCOUNT_ID its account, the x-client-id header (default
//	                        polestarapi.DevCredential's)
//	SIM_POLESTAR_CREDENTIAL_TTL  the credential's lifetime from the start (default 0 =
//	                        unlimited)
//	SIM_POLESTAR_PARKED_UPLOAD  how often a Polestar not driving uploads its battery and
//	                        availability (default 10m, 0 = only on a change)
//	SIM_TESLA_SLEEP_AFTER   how long a Tesla neither driving, charging nor read falls asleep
//	                        after its last activity (default 10m, 0 = never)
//	SIM_TESLA_TOKEN_TTL     lifetime of the Tesla access tokens issued (default 8h)
//	SIM_BMW_STREAM_ADDR     listen address of CarData's MQTT stream, opened when a scenario
//	                        is a BMW's or a Mini's (default :9000, BMW's port)
//	SIM_BMW_TOKEN_TTL       lifetime of CarData's access and ID tokens issued (default 1h);
//	                        the stream is closed when its ID token expires
//	SIM_BMW_SEND_EVERY      how often at most a BMW sends a value that changes all along a
//	                        drive or a charge (default 30s, in simulated time)
//	SIM_PLEOS_SEND_EVERY    how often at most a Hyundai, Kia or Genesis sends its state
//	                        while it drives or charges (default 5m; 0 = only at a
//	                        change, in simulated time)
//	SIM_PLEOS_CLIENT_ID     the Pleos key's client ID, the one of every brand (default
//	                        runsten-dev)
//	SIM_PLEOS_CLIENT_SECRET its secret (default the development key's)
//	SIM_PLEOS_TOKEN_TTL     lifetime of the Pleos tokens issued (default 1h, read in
//	                        their JWT)
//	SIM_SKODA_API_KEY       the MyŠkoda key accepted (default skodaapi.DevAPIKey)
//	SIM_SKODA_PER_HOUR      calls a VIN is allowed an hour (default 20, the real API's;
//	                        0 = unlimited, without the RateLimit-* headers), in
//	                        simulated time
//	SIM_SKODA_KEY_LIFETIME  how long the key reads from the start (default 8760h); its
//	                        expiry rides in X-API-Key-Expires-At
//	SIM_SKODA_SEND_EVERY    how often at most a Škoda sends its state while it drives or
//	                        charges (default 5m; 0 = only at a change, in simulated time)
//	SIM_FORD_CLIENT_ID      the application FordConnect Query accepts (default
//	                        fordapi.DevApplication's); SIM_FORD_CLIENT_SECRET, its secret
//	SIM_FORD_MIN_GAP        least time between two calls of one endpoint with one access,
//	                        a call sooner answered 429 (default 30s, Ford's stated limit;
//	                        0 = no limit), in simulated time
//	SIM_FORD_ACCESS_TTL     lifetime of the Ford accesses issued (default 20m; a second
//	                        at least)
//	SIM_FORD_SEND_EVERY     how often at most a Ford sends its state while it drives or
//	                        charges (default 1m; 0 = only at a change, in simulated time)
//	SIM_RENAULT_GIGYA_KEY   the key of Renault's apps that Gigya accepts (default
//	                        renaultapi.DevGigyaKey); SIM_RENAULT_KAMEREON_KEY, Kamereon's
//	                        (default renaultapi.DevKamereonKey)
//	SIM_RENAULT_PER_HOUR    calls the account is allowed an hour (default 60, Home
//	                        Assistant's budget; 0 = unlimited), in simulated time
//	SIM_RENAULT_SEND_EVERY  how often at most a Renault, Dacia or Alpine sends its state
//	                        while it drives or charges (default 5m; 0 = only at a change,
//	                        in simulated time)
//	SIM_RENAULT_TFA         true: the account asks for its one-time code
//	                        (renaultapi.DevCode) at the first sign-in of each device
//	SIM_POLESTAR_ID_TOKEN_TTL  lifetime of the Polestar ID's access tokens issued (default
//	                        300s, the real one's)
//	SIM_LOG_LEVEL           debug, info, warn, error (default info)
//
// SIM_DAILY_QUOTA and SIM_RATE_PER_MINUTE also set the Polestar credential's limits.
//
// Limits, faults and token lifetimes can also be set by the scenario's api section;
// environment variables take precedence.
//
// Several scenarios simulate the vehicles of one account: one Volvo ID and one API
// list them all and share limits and faults. Their VINs must be distinct, and only the
// first may have an api section (its outages count from its own start). The clock
// starts at the earliest start; a vehicle whose scenario starts later stays parked
// until then.
//
// The simulated Volvo ID serves /as/authorization.oauth2 (the simulated user consents
// at once) and /as/token.oauth2 (PKCE, refresh token rotation), and the same on
// Keycloak's paths under /realms/volvocars (/protocol/openid-connect/auth and /token).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"runsten/internal/platform/clock"
	"runsten/internal/platform/httpserver"
	"runsten/internal/simulator/aximoteapi"
	"runsten/internal/simulator/bmwapi"
	"runsten/internal/simulator/control"
	"runsten/internal/simulator/fordapi"
	"runsten/internal/simulator/pgledger"
	"runsten/internal/simulator/pleosapi"
	"runsten/internal/simulator/polestarapi"
	"runsten/internal/simulator/polestaridapi"
	"runsten/internal/simulator/renaultapi"
	"runsten/internal/simulator/scenario"
	"runsten/internal/simulator/skodaapi"
	"runsten/internal/simulator/teslaapi"
	"runsten/internal/simulator/vehicle"
	"runsten/internal/simulator/volvoapi"
	"runsten/internal/simulator/webhookrecv"
)

type config struct {
	addr        string
	scenarios   []string
	speed       float64
	driveUpload time.Duration
	logLevel    slog.Level

	// Overrides for limits, faults and tokens: nil or empty when the variable is unset.
	dailyQuota, perMinute               *int
	tokenTTL, latency                   *time.Duration
	errorRate                           *float64
	accessTTL, refreshTTL, grantTTL     *time.Duration
	clientID, clientSecret, redirectURI string
	apiKeys                             []string
	databaseURL                         string

	polestar         polestarapi.Credential
	polestarCredTTL  time.Duration
	polestarBehavior polestarapi.Behavior
	pleos            pleosapi.Credential
	pleosBehavior    pleosapi.Behavior
	skodaKey         string
	skodaBehavior    skodaapi.Behavior
	renaultKeys      renaultapi.Keys
	renaultBehavior  renaultapi.Behavior
	fordApp          fordapi.Application
	fordBehavior     fordapi.Behavior
	tesla            teslaapi.Behavior
	polestarID       polestaridapi.Behavior
	bmw              bmwapi.Behavior
	bmwStreamAddr    string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "runsten-simulator:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.logLevel}))

	scs, fleet, err := loadFleet(cfg.scenarios, vehicle.UploadPolicy{DriveInterval: cfg.driveUpload})
	if err != nil {
		return err
	}
	var (
		srcs       []volvoapi.Source
		polestar   []polestarapi.Source
		polestarID []polestaridapi.Source
		pleos      []pleosapi.Source
		skoda      []skodaapi.Source
		renault    []renaultapi.Source
		ford       []fordapi.Source
		tesla      []teslaapi.Source
		bmw        []bmwapi.Source
	)
	vins := make([]string, 0, len(scs))
	for _, sim := range fleet.Simulations() {
		switch {
		case sim.Brand() == scenario.BrandPolestar && sim.Source() == scenario.SourcePolestarID:
			polestarID = append(polestarID, sim)
		case sim.Brand() == scenario.BrandPolestar:
			polestar = append(polestar, sim)
		case sim.Brand() == scenario.BrandTesla:
			tesla = append(tesla, sim)
		case sim.Brand() == scenario.BrandBMW || sim.Brand() == scenario.BrandMini:
			bmw = append(bmw, sim)
		case sim.Brand() == scenario.BrandHyundai || sim.Brand() == scenario.BrandKia ||
			sim.Brand() == scenario.BrandGenesis:
			pleos = append(pleos, sim)
		case sim.Brand() == scenario.BrandSkoda:
			skoda = append(skoda, sim)
		case sim.Brand() == scenario.BrandRenault || sim.Brand() == scenario.BrandDacia ||
			sim.Brand() == scenario.BrandAlpine:
			renault = append(renault, sim)
		case sim.Brand() == scenario.BrandFord:
			ford = append(ford, sim)
		default:
			srcs = append(srcs, sim)
		}
		vins = append(vins, sim.VIN())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	limits, faults, auth := cfg.apiBehavior(scs[0])
	if cfg.databaseURL != "" {
		ledger, err := pgledger.Open(ctx, cfg.databaseURL)
		if err != nil {
			return fmt.Errorf("grants: %w", err)
		}
		defer ledger.Close()
		if auth.Issued, err = ledger.Load(ctx); err != nil {
			return fmt.Errorf("grants: %w", err)
		}
		auth.Ledger = ledger
	}
	clk := clock.NewAccelerated(clock.Real{}, fleet.Start(), cfg.speed)
	mux := http.NewServeMux()
	mux.Handle("/sim/", control.NewHandler(fleet, clk, cfg.speed))
	// The webhooks' receiver of compose-test: wall time, the sender's timestamps being.
	recv := webhookrecv.NewHandler(clock.Real{})
	mux.Handle(webhookrecv.Prefix, recv)
	mux.Handle(webhookrecv.Prefix+"/", recv)
	// In real time: the history must stay before the collector's first reading, which
	// it stamps with its own clock.
	mux.Handle(aximoteapi.Prefix, aximoteapi.NewHandler(aximoteapi.DevToken, aximoteapi.Default(clock.Real{}.Now(), vins[0])))
	psLimits := cfg.polestarLimits()
	mux.Handle(polestarapi.Prefix, polestarapi.NewHandler(polestar, clk, cfg.polestar, psLimits, cfg.polestarBehavior))
	pleosHandler := pleosapi.NewHandler(pleos, clk, cfg.pleos, cfg.pleosBehavior)
	for _, prefix := range []string{pleosapi.Prefix, pleosapi.ControlPrefix} {
		mux.Handle(prefix, pleosHandler)
	}
	skodaHandler := skodaapi.NewHandler(skoda, clk, cfg.skodaKey, cfg.skodaBehavior)
	for _, prefix := range []string{skodaapi.Prefix, skodaapi.ControlPrefix} {
		mux.Handle(prefix, skodaHandler)
	}
	renaultHandler := renaultapi.NewHandler(renault, clk, cfg.renaultKeys, cfg.renaultBehavior)
	for _, prefix := range []string{renaultapi.Prefix, renaultapi.ControlPrefix} {
		mux.Handle(prefix, renaultHandler)
	}
	fordHandler := fordapi.NewHandler(ford, clk, cfg.fordApp, cfg.fordBehavior)
	for _, prefix := range []string{fordapi.Prefix, fordapi.ControlPrefix} {
		mux.Handle(prefix, fordHandler)
	}
	th := teslaapi.NewHandler(tesla, clk, cfg.tesla)
	for _, prefix := range []string{teslaapi.APIPrefix, teslaapi.AuthPrefix, teslaapi.ControlPrefix} {
		mux.Handle(prefix, th)
	}
	bh := bmwapi.NewHandler(bmw, clk, cfg.bmw.Scaled(cfg.speed))
	for _, prefix := range []string{bmwapi.AuthPrefix, bmwapi.APIPrefix, bmwapi.ControlPrefix} {
		mux.Handle(prefix, bh)
	}
	if len(bmw) > 0 {
		ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.bmwStreamAddr)
		if err != nil {
			return fmt.Errorf("CarData stream: %w", err)
		}
		stream, err := bmwapi.NewStream(bh, ln, log)
		if err != nil {
			return fmt.Errorf("CarData stream: %w", err)
		}
		go func() {
			if err := stream.Run(ctx, time.Second); err != nil {
				log.Error("CarData stream", "error", err)
			}
		}()
	}
	pid := polestaridapi.NewHandler(polestarID, clk, cfg.polestarID)
	for _, prefix := range []string{polestaridapi.Prefix, polestaridapi.ControlPrefix, polestaridapi.BatteryPath, polestaridapi.TargetSoCPath, polestaridapi.MyCarsPath, polestaridapi.OTAPath} {
		mux.Handle(prefix, pid)
	}
	mux.Handle("/", volvoapi.NewHandler(srcs, clk, limits, faults, auth))

	log.Info("simulation ready", "vins", vins, "start", fleet.Start(), "speed", cfg.speed,
		"daily_quota", limits.DailyQuota, "api_keys", len(limits.Keys), "per_minute", limits.PerMinute, "token_ttl", limits.TokenTTL.String(),
		"error_rate", faults.ErrorRate, "latency", faults.Latency.String(), "outages", len(faults.Outages),
		"client_id", auth.ClientID, "redirect_uri", auth.RedirectURI, "access_token_ttl", auth.AccessTokenTTL.String(),
		"refresh_token_ttl", auth.RefreshTokenTTL.String(), "grant_ttl", auth.GrantTTL.String(),
		"grants_kept", auth.Ledger != nil, "grants_restored", len(auth.Issued.Grants),
		"polestar_vehicles", len(polestar), "polestar_client_id", cfg.polestar.ClientID,
		"polestar_credential_ttl", psLimits.CredentialTTL.String(), "polestar_parked_upload", cfg.polestarBehavior.ParkedUpload.String(),
		"pleos_vehicles", len(pleos), "pleos_client_id", cfg.pleos.ClientID,
		"pleos_send_every", cfg.pleosBehavior.SendEvery.String(), "pleos_token_ttl", cfg.pleosBehavior.TokenTTL.String(),
		"skoda_vehicles", len(skoda), "skoda_per_hour", cfg.skodaBehavior.PerHour,
		"skoda_key_expires_at", skodaHandler.ExpiresAt(), "skoda_send_every", cfg.skodaBehavior.SendEvery.String(),
		"renault_vehicles", len(renault), "renault_per_hour", cfg.renaultBehavior.PerHour,
		"renault_tfa", cfg.renaultBehavior.TFA, "renault_send_every", cfg.renaultBehavior.SendEvery.String(),
		"ford_vehicles", len(ford), "ford_client_id", cfg.fordApp.ClientID, "ford_min_gap", cfg.fordBehavior.MinGap.String(),
		"ford_access_ttl", cfg.fordBehavior.AccessTTL.String(), "ford_send_every", cfg.fordBehavior.SendEvery.String(),
		"tesla_vehicles", len(tesla), "tesla_sleep_after", cfg.tesla.SleepAfter.String(), "tesla_token_ttl", cfg.tesla.TokenTTL.String(),
		"bmw_vehicles", len(bmw), "bmw_stream_addr", cfg.bmwStreamAddr, "bmw_token_ttl", cfg.bmw.TokenTTL.String(),
		"polestar_id_vehicles", len(polestarID), "polestar_id_token_ttl", cfg.polestarID.AccessTokenTTL.String())

	srv := httpserver.New(cfg.addr, httpserver.LogRequests(log, mux), log)
	// HTTP/2 without TLS too, with prior knowledge: the Polestar app's gRPC needs HTTP/2.
	srv.Protocols = new(http.Protocols)
	srv.Protocols.SetHTTP1(true)
	srv.Protocols.SetUnencryptedHTTP2(true)
	if err := httpserver.Run(ctx, srv, log); err != nil {
		return fmt.Errorf("server: %w", err)
	}
	return nil
}

// loadFleet reads the scenario files, in their order, and prepares their simulation.
func loadFleet(files []string, policy vehicle.UploadPolicy) ([]*scenario.Scenario, *scenario.Fleet, error) {
	scs := make([]*scenario.Scenario, len(files))
	for i, file := range files {
		data, err := os.ReadFile(file) //nolint:gosec // path chosen by the operator
		if err != nil {
			return nil, nil, fmt.Errorf("reading scenario: %w", err)
		}
		if scs[i], err = scenario.Parse(data); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
	}
	fleet, err := scenario.NewFleet(scs, policy)
	if err != nil {
		return nil, nil, fmt.Errorf("simulation of %s: %w", strings.Join(files, ", "), err)
	}
	return scs, fleet, nil
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		addr:        ":8080",
		speed:       1,
		driveUpload: vehicle.DefaultUploadPolicy().DriveInterval,
		logLevel:    slog.LevelInfo,

		polestar:         polestarapi.DevCredential(),
		polestarBehavior: polestarapi.DefaultBehavior(),
		pleos:            pleosapi.DevCredential(),
		pleosBehavior:    pleosapi.DefaultBehavior(),
		skodaKey:         skodaapi.DevAPIKey,
		skodaBehavior:    skodaapi.DefaultBehavior(),
		renaultKeys:      renaultapi.DevKeys(),
		renaultBehavior:  renaultapi.DefaultBehavior(),
		fordApp:          fordapi.DevApplication(),
		fordBehavior:     fordapi.DefaultBehavior(),
		tesla:            teslaapi.DefaultBehavior(),
		bmw:              bmwapi.DefaultBehavior(),
		bmwStreamAddr:    ":9000",
		polestarID:       polestaridapi.DefaultBehavior(),
	}
	var errs []error
	if v := getenv("SIM_ADDR"); v != "" {
		cfg.addr = v
	}
	if v := getenv("SIM_SCENARIO"); v == "" {
		errs = append(errs, errors.New("SIM_SCENARIO is required"))
	} else {
		for file := range strings.SplitSeq(v, ",") {
			if file = strings.TrimSpace(file); file == "" {
				errs = append(errs, fmt.Errorf("SIM_SCENARIO %q: empty entry in the list", v))
				break
			}
			cfg.scenarios = append(cfg.scenarios, file)
		}
	}
	if v := getenv("SIM_SPEED"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			errs = append(errs, fmt.Errorf("SIM_SPEED %q: number > 0 expected", v))
		}
		cfg.speed = f
	}
	if v := getenv("SIM_DRIVE_UPLOAD"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("SIM_DRIVE_UPLOAD %q: duration > 0 expected", v))
		}
		cfg.driveUpload = d
	}
	for name, dst := range map[string]**int{"SIM_DAILY_QUOTA": &cfg.dailyQuota, "SIM_RATE_PER_MINUTE": &cfg.perMinute} {
		if v := getenv(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				errs = append(errs, fmt.Errorf("%s %q: integer ≥ 0 expected", name, v))
			}
			*dst = &n
		}
	}
	for name, dst := range map[string]**time.Duration{"SIM_TOKEN_TTL": &cfg.tokenTTL, "SIM_LATENCY": &cfg.latency} {
		if v := getenv(name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				errs = append(errs, fmt.Errorf("%s %q: duration ≥ 0 expected", name, v))
			}
			*dst = &d
		}
	}
	for name, dst := range map[string]**time.Duration{
		"SIM_ACCESS_TOKEN_TTL": &cfg.accessTTL, "SIM_REFRESH_TOKEN_TTL": &cfg.refreshTTL, "SIM_GRANT_TTL": &cfg.grantTTL,
	} {
		if v := getenv(name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				errs = append(errs, fmt.Errorf("%s %q: duration > 0 expected", name, v))
			}
			*dst = &d
		}
	}
	cfg.clientID, cfg.clientSecret, cfg.redirectURI = getenv("SIM_CLIENT_ID"), getenv("SIM_CLIENT_SECRET"), getenv("SIM_REDIRECT_URI")
	cfg.databaseURL = getenv("SIM_DATABASE_URL")
	if v := getenv("SIM_API_KEYS"); v != "" {
		for key := range strings.SplitSeq(v, ",") {
			if key = strings.TrimSpace(key); key == "" {
				errs = append(errs, errors.New("SIM_API_KEYS: empty entry in the list"))
				break
			}
			cfg.apiKeys = append(cfg.apiKeys, key)
		}
	}
	if v := getenv("SIM_ERROR_RATE"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			errs = append(errs, fmt.Errorf("SIM_ERROR_RATE %q: number in [0, 1] expected", v))
		}
		cfg.errorRate = &f
	}
	for name, dst := range map[string]*string{
		"SIM_POLESTAR_CLIENT_ID": &cfg.polestar.ClientID, "SIM_POLESTAR_CLIENT_SECRET": &cfg.polestar.ClientSecret,
		"SIM_POLESTAR_ACCOUNT_ID": &cfg.polestar.AccountID,
		"SIM_PLEOS_CLIENT_ID":     &cfg.pleos.ClientID, "SIM_PLEOS_CLIENT_SECRET": &cfg.pleos.ClientSecret,
		"SIM_SKODA_API_KEY":     &cfg.skodaKey,
		"SIM_RENAULT_GIGYA_KEY": &cfg.renaultKeys.Gigya, "SIM_RENAULT_KAMEREON_KEY": &cfg.renaultKeys.Kamereon,
		"SIM_FORD_CLIENT_ID": &cfg.fordApp.ClientID, "SIM_FORD_CLIENT_SECRET": &cfg.fordApp.ClientSecret,
	} {
		if v := getenv(name); v != "" {
			*dst = v
		}
	}
	for name, dst := range map[string]*time.Duration{
		"SIM_POLESTAR_CREDENTIAL_TTL": &cfg.polestarCredTTL, "SIM_POLESTAR_PARKED_UPLOAD": &cfg.polestarBehavior.ParkedUpload,
		"SIM_PLEOS_SEND_EVERY": &cfg.pleosBehavior.SendEvery, "SIM_PLEOS_TOKEN_TTL": &cfg.pleosBehavior.TokenTTL,
		"SIM_SKODA_KEY_LIFETIME": &cfg.skodaBehavior.KeyLifetime, "SIM_SKODA_SEND_EVERY": &cfg.skodaBehavior.SendEvery,
		"SIM_RENAULT_SEND_EVERY": &cfg.renaultBehavior.SendEvery,
		"SIM_FORD_MIN_GAP":       &cfg.fordBehavior.MinGap, "SIM_FORD_ACCESS_TTL": &cfg.fordBehavior.AccessTTL,
		"SIM_FORD_SEND_EVERY": &cfg.fordBehavior.SendEvery,
	} {
		if v := getenv(name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				errs = append(errs, fmt.Errorf("%s %q: duration ≥ 0 expected", name, v))
			}
			*dst = d
		}
	}
	// An access of less than a second would be told to last none, which a client takes
	// for a lifetime untold.
	if v := getenv("SIM_FORD_ACCESS_TTL"); v != "" && cfg.fordBehavior.AccessTTL < time.Second {
		errs = append(errs, fmt.Errorf("SIM_FORD_ACCESS_TTL %q: a duration of a second at least expected", v))
	}
	if v := getenv("SIM_SKODA_PER_HOUR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			errs = append(errs, fmt.Errorf("SIM_SKODA_PER_HOUR %q: integer ≥ 0 expected", v))
		}
		cfg.skodaBehavior.PerHour = n
	}
	if v := getenv("SIM_RENAULT_PER_HOUR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			errs = append(errs, fmt.Errorf("SIM_RENAULT_PER_HOUR %q: integer ≥ 0 expected", v))
		}
		cfg.renaultBehavior.PerHour = n
	}
	if v := getenv("SIM_RENAULT_TFA"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("SIM_RENAULT_TFA %q: true or false expected", v))
		}
		cfg.renaultBehavior.TFA = b
	}
	if v := getenv("SIM_TESLA_SLEEP_AFTER"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			errs = append(errs, fmt.Errorf("SIM_TESLA_SLEEP_AFTER %q: duration ≥ 0 expected", v))
		}
		cfg.tesla.SleepAfter = d
	}
	if v := getenv("SIM_TESLA_TOKEN_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("SIM_TESLA_TOKEN_TTL %q: duration > 0 expected", v))
		}
		cfg.tesla.TokenTTL = d
	}
	if v := getenv("SIM_BMW_STREAM_ADDR"); v != "" {
		cfg.bmwStreamAddr = v
	}
	if v := getenv("SIM_BMW_TOKEN_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("SIM_BMW_TOKEN_TTL %q: duration > 0 expected", v))
		}
		cfg.bmw.TokenTTL = d
	}
	if v := getenv("SIM_BMW_SEND_EVERY"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			errs = append(errs, fmt.Errorf("SIM_BMW_SEND_EVERY %q: duration ≥ 0 expected", v))
		}
		cfg.bmw.SendEvery = d
	}
	if v := getenv("SIM_POLESTAR_ID_TOKEN_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("SIM_POLESTAR_ID_TOKEN_TTL %q: duration > 0 expected", v))
		}
		cfg.polestarID.AccessTokenTTL = d
	}
	if v := getenv("SIM_LOG_LEVEL"); v != "" {
		if err := cfg.logLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("SIM_LOG_LEVEL %q: %w", v, err))
		}
	}
	return cfg, errors.Join(errs...)
}

// apiBehavior combines, in increasing order of priority, the documented limits,
// the scenario's api section and the environment variables.
func (c config) apiBehavior(sc *scenario.Scenario) (volvoapi.Limits, volvoapi.Faults, volvoapi.OAuth) {
	limits := volvoapi.DefaultLimits()
	a := sc.API
	faults := volvoapi.Faults{ErrorRate: a.ErrorRate, Latency: a.Latency}
	limits.TokenTTL = a.TokenTTL
	limits.Keys = c.apiKeys
	for _, o := range a.Outages {
		from := sc.Start.Add(o.After)
		faults.Outages = append(faults.Outages, volvoapi.Outage{From: from, To: from.Add(o.Duration)})
	}
	pick := func(dst *int, values ...*int) {
		for _, v := range values {
			if v != nil {
				*dst = *v
			}
		}
	}
	pick(&limits.DailyQuota, a.DailyQuota, c.dailyQuota)
	pick(&limits.PerMinute, a.PerMinute, c.perMinute)
	if c.tokenTTL != nil {
		limits.TokenTTL = *c.tokenTTL
	}
	if c.latency != nil {
		faults.Latency = *c.latency
	}
	if c.errorRate != nil {
		faults.ErrorRate = *c.errorRate
	}
	return limits, faults, c.oauth(sc)
}

// polestarLimits are the observed limits of the Polestar API, with the environment's
// quota, rate and credential lifetime.
func (c config) polestarLimits() polestarapi.Limits {
	l := polestarapi.DefaultLimits()
	if c.dailyQuota != nil {
		l.DailyQuota = *c.dailyQuota
	}
	if c.perMinute != nil {
		l.PerMinute = *c.perMinute
	}
	l.CredentialTTL = c.polestarCredTTL
	return l
}

func (c config) oauth(sc *scenario.Scenario) volvoapi.OAuth {
	auth := volvoapi.DefaultOAuth()
	a := sc.API
	pick := func(dst *time.Duration, scenario time.Duration, env *time.Duration) {
		if scenario > 0 {
			*dst = scenario
		}
		if env != nil {
			*dst = *env
		}
	}
	pick(&auth.AccessTokenTTL, a.AccessTokenTTL, c.accessTTL)
	pick(&auth.RefreshTokenTTL, a.RefreshTokenTTL, c.refreshTTL)
	pick(&auth.GrantTTL, a.GrantTTL, c.grantTTL)
	for dst, v := range map[*string]string{&auth.ClientID: c.clientID, &auth.ClientSecret: c.clientSecret, &auth.RedirectURI: c.redirectURI} {
		if v != "" {
			*dst = v
		}
	}
	return auth
}
