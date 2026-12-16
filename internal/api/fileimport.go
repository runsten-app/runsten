package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/platform/httpserver"
)

// FileImports imports the files a user uploads, at once: the history another
// application or the manufacturer gave them (ADR 0030).
type FileImports interface {
	// ImportVolvoDataPortal imports the files the Volvo Data Portal gave, as downloaded:
	// its ZIPs, or the CSVs they hold; the trips, with their tracks from the waypoints.
	// An error wrapping ErrImportFile is a file that is not the portal's, or no trips
	// among them: its message tells why, and nothing is written.
	ImportVolvoDataPortal(ctx context.Context, accountID, vehicleID string, files []UploadedFile) (FileImport, error)
	// ImportTeslaMate imports the history of the car of the VIN in a TeslaMate backup,
	// read from r as it comes, its costs in currency (none when empty). An error wrapping
	// ErrImportFile is a file that is not TeslaMate's backup, one wrapping
	// ErrNoMatchingCar a backup without the VIN; nothing is written either way.
	ImportTeslaMate(ctx context.Context, accountID, vehicleID, vin, currency string, r io.Reader) (FileImport, error)
	// ImportAAOSLogging imports the trips of AAOS Logging's export or selected archives.
	// An error wrapping ErrImportFile explains why the entire upload was refused.
	ImportAAOSLogging(ctx context.Context, accountID, vehicleID string, files []UploadedFile) (FileImport, error)
	// ImportVWDataAct imports the charging sessions of the one-time export of the
	// Volkswagen group's EU Data Act portal, the ZIP or the JSON file r of size bytes,
	// into the vehicle of the VIN. An error wrapping ErrImportFile is an upload that is
	// not the export, one wrapping ErrOtherCar the export of another car, one wrapping
	// ErrNoHistory an export without a charging session; nothing is written then.
	ImportVWDataAct(ctx context.Context, accountID, vehicleID, vin string, r io.ReaderAt, size int64) (FileImport, error)
}

// UploadedFile is a file of a form, by its name.
type UploadedFile struct {
	Name string
	R    io.ReaderAt
	Size int64
}

// ErrImportFile is a file that is not the one expected.
var ErrImportFile = errors.New("not the file expected")

// ErrOtherCar is an export of another car than the vehicle: its message names it.
var ErrOtherCar = errors.New("another car's")

// ErrNoHistory is a manufacturer's export that holds none of the history asked for: its
// message tells what to do.
var ErrNoHistory = errors.New("no history")

// FileImport is what an import of files did.
type FileImport struct {
	Imported, Skipped, Invalid int
	Completing                 int // trips kept to complete the derived ones (ADR 0057)
	Cutoff                     time.Time
}

// maxImportFiles bounds the files of an import, together: a year of the portal's
// waypoints is a few megabytes.
const maxImportFiles = 32 << 20

// maxPortalFiles bounds how many files an import of the portal's takes: it answers in a
// few dozen.
const maxPortalFiles = 1000

type fileImportJSON struct {
	Source     string    `json:"source" doc:"The source the events were imported from." example:"volvo_data_portal"`
	Imported   int       `json:"imported" minimum:"0" doc:"Events written, new or replacing those of an earlier import of the same source."`
	Skipped    int       `json:"skipped" minimum:"0" doc:"Charges left because they start at or after the cutoff."`
	Completing int       `json:"completing" minimum:"0" doc:"Trips left out of the lists because they start at or after the cutoff, kept to complete the trips Runsten read over the same period: their track and exact times."`
	Invalid    int       `json:"invalid" minimum:"0" doc:"Rows left because they are unreadable or out of bounds (a trip that ends before it starts, a position out of range)."`
	Cutoff     time.Time `json:"cutoff" pattern:"Z$" doc:"The vehicle's first reading, or the time of the import when it has none: only what starts before it is listed as imported, the trips after it complete those Runsten read."`
}

type volvoDataPortalFiles struct {
	Files []huma.FormFile `form:"files" required:"true" doc:"The files the portal gave, as downloaded: its ZIPs of one data.csv each, a ZIP of them all, or the CSVs. The trips (Start time, End time, positions, odometers, distance, energy) and the waypoints, about one a minute while driving, which make their tracks, told apart by their header; metadata.json and final.zip are ignored."`
}

type volvoDataPortalInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	RawBody huma.MultipartFormFiles[volvoDataPortalFiles]
}

// requireMultipart refuses a body that is not a multipart form, and bounds it: huma
// applies no MaxBodyBytes to a multipart body.
func (s *Server) requireMultipart(ctx huma.Context, next func(huma.Context)) {
	s.multipart(maxImportFiles, 0)(ctx, next)
}

// multipart refuses a body that is not a multipart form, and bounds it to limit bytes;
// with idle, a sender may take as long as it needs, never pausing longer.
func (s *Server) multipart(limit int64, idle time.Duration) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		r, w := unwrap(ctx)
		if mt, _, err := mime.ParseMediaType(ctx.Header("Content-Type")); err != nil || mt != "multipart/form-data" {
			writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedMediaType, "multipart/form-data expected")
			return
		}
		if idle > 0 {
			if err := httpserver.IdleReads(w, r, idle); err != nil {
				s.Log.Warn("the deadlines of an upload are the server's", "err", err)
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next(ctx)
	}
}

// volvoDataPortalPath is the route of the import of the portal's files.
const volvoDataPortalPath = "/vehicles/{vehicle}/imports/volvo_data_portal"

func (s *Server) importVolvoDataPortal(ctx context.Context, in *volvoDataPortalInput) (*body[fileImportJSON], error) {
	files := in.RawBody.Data().Files
	defer func() {
		for _, f := range files {
			if f.IsSet {
				_ = f.Close()
			}
		}
	}()
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	// The portal's files are a Volvo's history: imported into a Polestar or a Tesla, they
	// would be another car's.
	if v.Provider != string(providerVolvo) && v.Provider != "" {
		return nil, apiError(http.StatusConflict, codeNotVolvo, "the Volvo Data Portal's files are a Volvo's: this vehicle is not a Volvo")
	}
	// The form is strict, as every body: huma decodes the known fields only.
	for name := range in.RawBody.Form.File {
		if name != "files" {
			return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
		}
	}
	for name := range in.RawBody.Form.Value {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
	}
	if len(files) > maxPortalFiles {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "more than "+strconv.Itoa(maxPortalFiles)+" files")
	}
	uploaded := make([]UploadedFile, 0, len(files))
	for _, f := range files {
		uploaded = append(uploaded, UploadedFile{Name: f.Filename, R: f, Size: f.Size})
	}
	account := sessionFrom(ctx).AccountID
	res, err := s.FileImports.ImportVolvoDataPortal(ctx, account, v.ID, uploaded)
	switch {
	case errors.Is(err, ErrImportFile):
		return nil, apiError(http.StatusBadRequest, codeInvalidFile, err.Error())
	case err != nil:
		return nil, s.internal("import not written", err)
	}
	s.Log.Info("files imported", "account", account, "vehicle", v.ID, "source", "volvo_data_portal",
		"imported", res.Imported, "skipped", res.Skipped, "completing", res.Completing, "invalid", res.Invalid)
	return respond(fileImportJSON{
		Source: "volvo_data_portal", Imported: res.Imported, Skipped: res.Skipped, Completing: res.Completing, Invalid: res.Invalid, Cutoff: res.Cutoff.UTC(),
	}), nil
}

// registerFileImports registers the imports of files.
func (s *Server) registerFileImports(api huma.API) {
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "importVolvoDataPortal", Method: http.MethodPost, Path: volvoDataPortalPath,
		Tags: []string{"events"}, Summary: "Import the files of the Volvo Data Portal",
		Description: "The trips the Volvo Data Portal (data.volvocars.com) gave an owner who asked for their " +
			"vehicle's data under the EU Data Act, with their tracks when the waypoints are among the files: every " +
			"file the portal gave at once, as downloaded. Written at once: a trip that starts before the vehicle's " +
			"first reading is listed as imported, a later one kept to complete the derived trip it matches " +
			"(`completing`); a trip imported before, the same start, is replaced. At most 1,000 files, 32 MiB together.",
		Middlewares: huma.Middlewares{s.requireMultipart},
	}, "What was imported.", writeErrors(map[int]string{
		http.StatusBadRequest: "`invalid_body`: not a multipart form with the files, more than 1,000 files or 32 MiB. " +
			"`invalid_file`: a file is not the portal's (not a ZIP of its CSVs, nor one of them), no trips among them, " +
			"or more than 256 MiB once unzipped; the message tells which and why.",
		http.StatusForbidden:            errCrossOrigin + " " + errSessionOnly,
		http.StatusNotFound:             errVehicle,
		http.StatusConflict:             "`not_volvo`: the vehicle is not a Volvo (a Polestar, a Tesla); nothing is imported.",
		http.StatusUnsupportedMediaType: "`unsupported_media_type`: the body is not `multipart/form-data`.",
	})), s.importVolvoDataPortal)
	aaosOp := s.sessionOperation(huma.Operation{
		OperationID: "importAAOSLogging", Method: http.MethodPost, Path: aaosLoggingPath,
		Tags: []string{"events"}, Summary: "Import the export of AAOS Logging",
		Description: "The trips AAOS Logging, an Android Automotive app, recorded and synced to its user's Google " +
			"Drive, with their tracks: the ZIP Google Drive gives for the vehicle's folder (`AAOSLogging/<car>_<id>`). " +
			"Full exports are checked against the newest commit. Alternatively, repeat the export field for " +
			"selected daily or monthly archives or upload a ZIP of them. These have no manifest. The export " +
			"names no VIN, it is imported into the vehicle chosen. Written at once: a trip that starts before the " +
			"vehicle's first reading is listed as imported, a later one kept to complete the derived trip it " +
			"matches (`completing`); a trip imported before, the same tripId, is replaced. At most 512 MiB.",
		Middlewares: huma.Middlewares{s.multipart(maxAAOSLogging, teslaMateIdle)},
	}, "What was imported.", writeErrors(map[int]string{
		http.StatusBadRequest: "`invalid_body`: not a multipart form with the export, or more than 512 MiB. " +
			"`invalid_file`: invalid or conflicting trip archives, or an invalid export (no commit of " +
			"the Drive sync V3, the folders of several vehicles), or one incomplete (an archive missing, or not the commit's); the message tells why.",
		http.StatusForbidden:            errCrossOrigin + " " + errSessionOnly,
		http.StatusNotFound:             errVehicle,
		http.StatusConflict:             "`import_active`: an export of the vehicle is being read; nothing is imported.",
		http.StatusUnsupportedMediaType: "`unsupported_media_type`: the body is not `multipart/form-data`.",
		http.StatusServiceUnavailable:   "`source_unavailable`: the instance is reading as many exports as it reads at once.",
	}))
	one := 1.0
	aaosOp.Responses[strconv.Itoa(http.StatusServiceUnavailable)].Headers = map[string]*huma.Param{
		"Retry-After": {
			Description: "Seconds to wait before sending the export again.", Required: true,
			Schema: &huma.Schema{Type: huma.TypeInteger, Minimum: &one},
		},
	}
	huma.Register(api, aaosOp, s.importAAOSLogging)
	huma.Register(api, s.sessionOperation(huma.Operation{
		OperationID: "importVWDataAct", Method: http.MethodPost, Path: vwDataActPath,
		Tags: []string{"events"}, Summary: "Import the export of the Volkswagen group's EU Data Act portal",
		Description: "The charging sessions the Volkswagen group's backend recorded for a car (Volkswagen, Audi, Cupra, " +
			"SEAT, Škoda), from the one-time export of historical data its owner asks for on the group's EU Data Act " +
			"portal (eu-data-act.vwgroup-datahub.com): the ZIP the portal gives, or the JSON file it holds. Each session's " +
			"charging, from its start to its stop, with its levels, its energy, its average power and whether it is AC " +
			"or DC. The export holds no position, and no trip is read from it. Written at once: only what starts " +
			"before the vehicle's first reading; a session imported before, the same identifier, is replaced, so that a " +
			"later export adds its new sessions to the earlier one's. At most 32 MiB as sent, 512 MiB once unzipped.",
		// A slow line takes longer than the server's deadlines to send 32 MiB.
		Middlewares: huma.Middlewares{s.multipart(maxImportFiles, teslaMateIdle)},
	}, "What was imported.", writeErrors(map[int]string{
		http.StatusBadRequest: "`invalid_body`: not a multipart form with the export, or more than 32 MiB. " +
			"`invalid_file`: not the portal's export (neither a ZIP nor its JSON file, a file cut short, more than " +
			"512 MiB once unzipped, the exports of several cars in one ZIP); the message tells why. `no_history`: the export holds no charging session: the " +
			"incomplete first delivery the portal often makes, to be requested again, or a car its backend records " +
			"none for.",
		http.StatusForbidden: errCrossOrigin + " " + errSessionOnly,
		http.StatusNotFound:  errVehicle,
		http.StatusConflict: "`no_matching_car`: the export is another car's than the vehicle; the message names its " +
			"VIN. Nothing is imported.",
		http.StatusUnsupportedMediaType: "`unsupported_media_type`: the body is not `multipart/form-data`.",
	})), s.importVWDataAct)
	// huma leaves a form open to other fields; the handlers refuse them.
	for _, p := range []string{volvoDataPortalPath, aaosLoggingPath, vwDataActPath} {
		api.OpenAPI().Paths[p].Post.RequestBody.Content["multipart/form-data"].Schema.AdditionalProperties = false
	}
}

// aaosLoggingPath is the route of the import of AAOS Logging's export.
const aaosLoggingPath = "/vehicles/{vehicle}/imports/aaos_logging"

// maxAAOSLogging bounds AAOS Logging's export: its trips' telemetry, a sample every
// second or so, makes it far larger than the portal's files.
const maxAAOSLogging = 512 << 20

// aaosLoggingImports is how many exports of AAOS Logging an instance reads at once: each
// holds its trips, up to a gigabyte of day files inflated, until they are written.
const aaosLoggingImports = 2

type aaosLoggingFiles struct {
	Export []huma.FormFile `form:"export" required:"true" doc:"One full export, one or more daily or monthly archives, or a ZIP of those archives."`
}

type aaosLoggingInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	RawBody huma.MultipartFormFiles[aaosLoggingFiles]
}

func (s *Server) importAAOSLogging(ctx context.Context, in *aaosLoggingInput) (*body[fileImportJSON], error) {
	files := in.RawBody.Data().Export
	defer func() {
		for _, f := range files {
			if f.IsSet {
				_ = f.Close()
			}
		}
	}()
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	for name := range in.RawBody.Form.File {
		if name != "export" {
			return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
		}
	}
	for name := range in.RawBody.Form.Value {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
	}
	ok, busy := s.aaosLogging.start(v.ID, aaosLoggingImports)
	switch {
	case busy:
		return nil, huma.ErrorWithHeaders( //nolint:wrapcheck // the error of the contract, with its header
			apiError(http.StatusServiceUnavailable, codeSourceUnavailable, "the instance is reading other exports: try again in a minute"),
			http.Header{"Retry-After": {strconv.Itoa(teslaMateRetry)}})
	case !ok:
		return nil, apiError(http.StatusConflict, codeImportActive, "an import of this vehicle is already active")
	}
	defer s.aaosLogging.done(v.ID)
	account := sessionFrom(ctx).AccountID
	uploaded := make([]UploadedFile, 0, len(files))
	for _, f := range files {
		uploaded = append(uploaded, UploadedFile{Name: f.Filename, R: f, Size: f.Size})
	}
	res, err := s.FileImports.ImportAAOSLogging(ctx, account, v.ID, uploaded)
	switch {
	case errors.Is(err, ErrImportFile):
		return nil, apiError(http.StatusBadRequest, codeInvalidFile, err.Error())
	case err != nil:
		return nil, s.internal("import not written", err)
	}
	s.Log.Info("files imported", "account", account, "vehicle", v.ID, "source", "aaos_logging",
		"imported", res.Imported, "skipped", res.Skipped, "completing", res.Completing, "invalid", res.Invalid)
	return respond(fileImportJSON{
		Source: "aaos_logging", Imported: res.Imported, Skipped: res.Skipped, Completing: res.Completing, Invalid: res.Invalid, Cutoff: res.Cutoff.UTC(),
	}), nil
}

// vwDataActPath is the route of the import of the export of the Volkswagen group's EU
// Data Act portal.
const vwDataActPath = "/vehicles/{vehicle}/imports/vw_data_act"

type vwDataActFiles struct {
	Export huma.FormFile `form:"export" required:"true" doc:"The one-time export of historical data, as downloaded from the portal: its ZIP, or the JSON file it holds."`
}

type vwDataActInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	RawBody huma.MultipartFormFiles[vwDataActFiles]
}

func (s *Server) importVWDataAct(ctx context.Context, in *vwDataActInput) (*body[fileImportJSON], error) {
	files := in.RawBody.Data()
	defer func() {
		if files.Export.IsSet {
			_ = files.Export.Close()
		}
	}()
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	for name := range in.RawBody.Form.File {
		if name != "export" {
			return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
		}
	}
	for name := range in.RawBody.Form.Value {
		return nil, apiError(http.StatusBadRequest, codeInvalidBody, "unknown field "+strconv.Quote(name))
	}
	account := sessionFrom(ctx).AccountID
	// Of no brand in particular: the export names its car, and another one's is refused.
	res, err := s.FileImports.ImportVWDataAct(ctx, account, v.ID, v.VIN, files.Export, files.Export.Size)
	switch {
	case errors.Is(err, ErrImportFile):
		return nil, apiError(http.StatusBadRequest, codeInvalidFile, err.Error())
	case errors.Is(err, ErrNoHistory):
		return nil, apiError(http.StatusBadRequest, codeNoHistory, err.Error())
	case errors.Is(err, ErrOtherCar):
		return nil, apiError(http.StatusConflict, codeNoMatchingCar, err.Error())
	case err != nil:
		return nil, s.internal("import not written", err)
	}
	s.Log.Info("files imported", "account", account, "vehicle", v.ID, "source", "vw_data_act",
		"imported", res.Imported, "skipped", res.Skipped, "completing", res.Completing, "invalid", res.Invalid)
	return respond(fileImportJSON{
		Source: "vw_data_act", Imported: res.Imported, Skipped: res.Skipped, Completing: res.Completing, Invalid: res.Invalid, Cutoff: res.Cutoff.UTC(),
	}), nil
}
