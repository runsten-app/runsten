// Package archtest checks the import graph of the module against an allowlist, in the
// spirit of the standard library's go/build deps_test.go.
package archtest

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "runsten"

// allowed lists, for each package of the module, the imports it may use: packages of the
// module (written without the module prefix), third-party modules, and the watched
// standard packages. An entry also allows its subpackages. A package missing from the
// list fails the test, so a new package has to declare its dependencies here.
//
// depguard (.golangci.yml) reports the main violations in the editor, with their reason;
// this list is exhaustive. Test files are not checked: depguard covers them where it
// matters.
var allowed = map[string][]string{
	// The binaries wire the adapters together. Only runsten-simulator knows the simulator.
	"cmd/runsten-api": {
		"net/http", "golang.org/x/term", "internal/api", "internal/auth", "internal/aximote", "internal/bmw", "internal/catalog", "internal/core",
		"internal/archive", "internal/demo", "internal/derive", "internal/exporter", "internal/flags", "internal/ford", "internal/fuelprice", "internal/geocode", "internal/importer", "internal/notify", "internal/oauth", "internal/picture",
		"internal/platform", "internal/pleos", "internal/polestar", "internal/polestarid", "internal/release", "internal/renault", "internal/skoda", "internal/store",
		"internal/tesla", "internal/teslamate", "internal/volvo", "internal/volvoportal", "internal/vwdataact", "internal/aaoslogging",
	},
	"cmd/runsten-collector": {
		"encoding/json", "net/http", "internal/api", "internal/bmw", "internal/catalog", "internal/collector", "internal/core", "internal/debugui", "internal/demo", "internal/derive",
		"internal/flags", "internal/ford", "internal/notify", "internal/oauth", "internal/platform", "internal/pleos", "internal/polestar", "internal/polestarid",
		"internal/publish", "internal/renault", "internal/skoda",
		"internal/store", "internal/tesla", "internal/volvo", "internal/webhook",
	},
	"cmd/runsten-simulator": {"net/http", "internal/platform", "internal/simulator"},
	"cmd/runsten-web":       {"net/http", "internal/platform", "internal/web"},

	// The domain imports nothing: vendor formats are converted by the adapters.
	"internal/core": nil,
	// The variants' data sheet is pure data: its embedded file and the YAML decoder.
	"internal/catalog": {"go.yaml.in/yaml/v3"},
	// The feature flags' declarations are pure data too; eval, which the binaries wire, is
	// the only package that knows OpenFeature.
	"internal/flags":      nil,
	"internal/flags/eval": {"github.com/open-feature/go-sdk", "internal/flags"},

	// Orchestration: each declares the interfaces it needs, the binaries wire them.
	"internal/collector": {"internal/platform/clock", "internal/volvo"},
	// The collector's Source of the Polestar Data Portal: the client, adapted.
	"internal/collector/polestarsource": {"internal/collector", "internal/core", "internal/polestar"},
	// The collector's Source of Tesla's Owner API: the client, adapted.
	"internal/collector/teslasource":      {"internal/collector", "internal/core", "internal/tesla"},
	"internal/collector/polestaridsource": {"internal/collector", "internal/core", "internal/polestarid"},
	// CarData's, which holds each connection's subscription to the stream.
	"internal/collector/bmwsource": {"internal/bmw", "internal/collector", "internal/core", "internal/platform/clock"},
	// The collector's Source of the Pleos Vehicle Data API: the client, adapted, whose
	// tokens it keeps until their end.
	"internal/collector/pleossource": {"internal/collector", "internal/core", "internal/platform/clock", "internal/pleos"},
	// The MyŠkoda Public API's: the client, adapted, which holds a VIN back on its quota.
	"internal/collector/skodasource": {"internal/collector", "internal/core", "internal/platform/clock", "internal/skoda"},
	// The My Renault app's: the client, adapted, which lists each account's vehicles.
	"internal/collector/renaultsource": {"internal/collector", "internal/core", "internal/platform/clock", "internal/renault"},
	// FordConnect Query's: the client, adapted, which keeps the refresh token Ford gives
	// and never makes two calls of a connection close together.
	"internal/collector/fordsource": {"internal/collector", "internal/core", "internal/ford", "internal/platform/clock"},
	// The demo vehicle's: the simulation, read at the collector's time.
	"internal/collector/demosource": {"internal/collector", "internal/demo", "internal/platform/clock"},
	"internal/derive":               {"internal/core"},
	"internal/oauth":                {"golang.org/x/oauth2", "internal/platform/clock"}, // PKCE helpers only
	// It reads the catalog, pure data like core, to recognize the vehicles' variants, and
	// the flags' declarations (never flags/eval: depguard).
	"internal/api": {
		"net/http", "encoding/json", "github.com/danielgtaylor/huma/v2", "internal/auth", "internal/catalog", "internal/core",
		"internal/flags", "internal/notify", "internal/oauth", "internal/platform/clock", "internal/platform/httpserver",
		"internal/platform/netguard", "internal/receipt",
		"github.com/disintegration/imaging", "golang.org/x/image/webp",
	},
	"internal/auth": {"golang.org/x/crypto", "internal/platform/clock"}, // argon2id
	// The addresses' worker declares its Store and its Geocoder.
	"internal/geocode": {"internal/core", "internal/platform/clock"},
	// The import worker declares its Store and its Source, Aximote's client, whose
	// values it converts, as it converts the Volvo Data Portal's files and TeslaMate's
	// backup.
	"internal/importer": {
		"internal/aaoslogging", "internal/aximote", "internal/core", "internal/platform/clock", "internal/teslamate", "internal/volvoportal",
		"internal/vwdataact",
	},
	// The export worker builds an account's archive from the account's export: it
	// declares its Store, which holds the archive, and is given the export; it knows
	// neither the API nor the database.
	"internal/exporter": {"internal/platform/clock"},
	// What is published to an MQTT broker, built from the domain: neither network nor
	// database; Home Assistant's discovery configurations are JSON.
	"internal/publish": {"encoding/json", "internal/core"},
	// What a webhook's delivery is made of: the signature, the calendar of its attempts.
	"internal/webhook": nil,
	// The webhooks' sender: the only one of them to do network, the queue its Store.
	"internal/webhook/sender": {"net/http", "internal/platform/clock", "internal/platform/netguard", "internal/webhook"},
	// The notifications: events, preferences and their delivery, without the network or
	// the database; an extension's PushSender reaches the devices.
	"internal/notify": {"internal/core", "internal/platform/clock", "internal/publish"},

	// Adapters.
	"internal/volvo":      {"net/http", "encoding/json", "golang.org/x/oauth2", "internal/core", "internal/oauth"},
	"internal/polestar":   {"net/http", "encoding/json", "internal/core"},
	"internal/tesla":      {"net/http", "encoding/json", "internal/core"},
	"internal/polestarid": {"net/http", "encoding/json", "google.golang.org/protobuf", "internal/core"},
	// The reader of the Pleos Vehicle Data API of Hyundai, Kia and Genesis.
	"internal/pleos": {"net/http", "encoding/json", "internal/core"},
	// The reader of the MyŠkoda Public API.
	"internal/skoda": {"net/http", "encoding/json", "internal/core"},
	// The reader of FordConnect Query: its sign-in, its token endpoint and its API.
	"internal/ford": {"net/http", "encoding/json", "internal/core"},
	// The reader of the My Renault app's API: Gigya and Kamereon.
	"internal/renault": {"net/http", "encoding/json", "internal/core"},
	// CarData's REST and its MQTT stream; the YAML decoder for its embedded paints' names.
	"internal/bmw":               {"net/http", "encoding/json", "github.com/eclipse/paho.mqtt.golang", "go.yaml.in/yaml/v3", "internal/core"},
	"internal/geocode/nominatim": {"net/http", "encoding/json", "internal/core", "internal/geocode"},
	"internal/geocode/opencage":  {"net/http", "encoding/json", "internal/core", "internal/geocode"},
	"internal/geocode/geoapify":  {"net/http", "encoding/json", "internal/core", "internal/geocode"},
	"internal/aximote":           {"net/http", "encoding/json"},
	// The latest release on GitHub, compared with the one running.
	"internal/release": {"net/http", "encoding/json", "internal/platform/clock"},
	// The European Union's weekly average pump prices, for the refuels without a cost.
	"internal/fuelprice": {"net/http", "internal/core", "internal/platform/clock"},
	// The accounts' export archives, out of the database: a directory, or an S3 bucket.
	"internal/archive": {"net/http", "github.com/minio/minio-go/v7"},
	// The vendors' pictures of the vehicles, relayed to the browser.
	"internal/picture": {"net/http", "internal/platform/clock"},
	// AAOS Logging's export: JSON files in ZIPs.
	"internal/aaoslogging": {"encoding/json"},
	"internal/volvoportal": nil,
	// The export of the Volkswagen group's EU Data Act portal: a JSON file, maybe zipped.
	"internal/vwdataact": {"encoding/json"},
	"internal/teslamate": nil,
	// Receipt and statement parsers (Runsten CSV, Factur-X): pure parsing into core.ReceiptLine.
	"internal/receipt": {"internal/core"},
	// It knows paho, as bmw does for CarData's stream: no other package.
	"internal/publish/mqtt": {
		"github.com/eclipse/paho.mqtt.golang", "internal/core", "internal/platform/clock", "internal/platform/netguard",
		"internal/publish",
	},
	// The Polestar credential is sealed as one JSON value.
	"internal/store": {
		"encoding/json", "github.com/jackc/pgx/v5", "internal/api", "internal/auth", "internal/collector", "internal/core", "internal/derive",
		"internal/exporter", "internal/geocode", "internal/importer", "internal/notify", "internal/oauth", "internal/platform/secretbox",
		"internal/publish", "internal/volvo", "internal/webhook",
	},
	"internal/debugui": {"net/http", "encoding/json", "internal/collector", "internal/platform/clock", "internal/volvo"},
	// The front end's server knows runsten-api only by URL: it relays requests.
	"internal/web": {"net/http", "internal/platform/httpserver", "internal/platform/maptiles"},

	// Technical building blocks: no business code.
	"internal/platform/clock":      nil,
	"internal/platform/health":     {"net/http", "encoding/json", "internal/platform/clock"},
	"internal/platform/httpserver": {"net/http"},
	"internal/platform/maptiles":   nil,
	"internal/platform/netguard":   nil,
	"internal/platform/secretbox":  nil,

	// The demo vehicle runs the simulator's pure models, the one use of them outside the simulator
	// and the tests: never a provider's handler (depguard). The collector reads it through
	// collector/demosource.
	"internal/demo": {"encoding/json", "internal/core", "internal/simulator/vehicle", "internal/simulator/scenario"},

	// Simulator: the vehicle model is pure, the scenario engine drives it, volvoapi exposes it.
	"internal/simulator/vehicle":  nil,
	"internal/simulator/scenario": {"go.yaml.in/yaml/v3", "internal/simulator/vehicle"},
	"internal/simulator/volvoapi": {
		"net/http", "encoding/json", "golang.org/x/oauth2", "internal/platform/clock", "internal/simulator/vehicle",
	},
	// The fake Polestar Data Portal exposes the same vehicle model; it never imports the client.
	"internal/simulator/polestarapi":   {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/vehicle"},
	"internal/simulator/polestaridapi": {"net/http", "encoding/json", "google.golang.org/protobuf", "internal/platform/clock", "internal/simulator/vehicle"},
	"internal/simulator/teslaapi":      {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/vehicle"},
	// The simulated CarData stream is a broker of its own: the embedded one.
	"internal/simulator/bmwapi": {
		"net/http", "net", "encoding/json", "github.com/mochi-mqtt/server/v2", "internal/platform/clock", "internal/simulator/mqttlistener",
		"internal/simulator/vehicle",
	},
	// The embedded broker's listener, which the stream and the tests that embed a broker serve on.
	"internal/simulator/mqttlistener": {"github.com/mochi-mqtt/server/v2"},
	// The fake Pleos Vehicle Data API exposes the same vehicle model; it never imports the client.
	"internal/simulator/pleosapi": {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/vehicle"},
	// The fake MyŠkoda Public API, the same; it never imports the client.
	"internal/simulator/skodaapi": {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/vehicle"},
	// The fake My Renault API, the same; it never imports the client.
	"internal/simulator/renaultapi": {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/vehicle"},
	// The fake FordConnect Query, the same; it never imports the client.
	"internal/simulator/fordapi": {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/vehicle"},
	"internal/simulator/control": {"net/http", "encoding/json", "internal/platform/clock", "internal/simulator/scenario"},
	// The webhooks' receiver of compose-test verifies signatures with the pure package.
	"internal/simulator/webhookrecv": {"net/http", "encoding/json", "internal/platform/clock", "internal/webhook"},
	// The fake Aximote writes its API's JSON on its own: it never imports the client.
	"internal/simulator/aximoteapi": {"net/http", "encoding/json"},
	// The simulated Volvo ID's grants, kept across restarts.
	"internal/simulator/pgledger": {"github.com/jackc/pgx/v5", "internal/simulator/volvoapi"},
}

// watchedStd are the standard packages that mark an adapter: transport, wire format,
// storage. The rest of the standard library is free.
var watchedStd = []string{"net/http", "encoding/json", "database/sql"}

type pkg struct {
	ImportPath string
	GoFiles    []string
	Imports    []string
}

func TestDependencies(t *testing.T) {
	allowed := maps.Clone(allowed)
	for name, imports := range premium {
		allowed[name] = append(slices.Clone(allowed[name]), imports...)
	}
	pkgs := listPackages(t)
	seen := map[string]bool{}
	for _, p := range pkgs {
		if len(p.GoFiles) == 0 {
			continue // test-only package, such as this one
		}
		name := strings.TrimPrefix(p.ImportPath, module+"/")
		seen[name] = true
		allow, ok := allowed[name]
		if !ok {
			t.Errorf("%s is not in allowed: declare the imports it may use", name)
			continue
		}
		for _, imp := range p.Imports {
			if watched(imp) && !slices.ContainsFunc(allow, func(a string) bool { return within(imp, qualify(a)) }) {
				t.Errorf("%s imports %s, which its allowlist does not permit", name, imp)
			}
		}
	}
	for name := range allowed {
		if !seen[name] {
			t.Errorf("allowed lists %s, which is not a package of the module", name)
		}
	}
}

// listPackages lists the packages of the module with go list, as deps_test.go does.
func listPackages(t *testing.T) []pkg {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-json=ImportPath,GoFiles,Imports", module+"/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	var pkgs []pkg
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		t.Fatal("go list found no package")
	}
	return pkgs
}

// watched reports whether an import is subject to the allowlist: a package of the
// module, a third-party module (a dot in its first element) or a watched standard package.
func watched(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	if first == module || strings.Contains(first, ".") {
		return true
	}
	return slices.ContainsFunc(watchedStd, func(s string) bool { return within(path, s) })
}

func qualify(entry string) string {
	if strings.HasPrefix(entry, "internal/") || strings.HasPrefix(entry, "cmd/") || strings.HasPrefix(entry, "premium/") {
		return module + "/" + entry
	}
	return entry
}

func within(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}
