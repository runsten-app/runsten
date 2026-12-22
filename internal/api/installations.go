package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/auth"
)

// ChargerInstallation describes a fixed reporting path without disclosing its credential.
type ChargerInstallation struct {
	ID       string `json:"id"`
	Place    string `json:"place"`
	Name     string `json:"name"`
	Source   string `json:"source"`
	Received bool   `json:"received" doc:"At least one completed session has reached this installation, even outside the visible history."`
	Status   string `json:"status" enum:"paired,pending,inactive"`
}

// InstallationChange never changes the place or source of an existing installation.
type InstallationChange struct {
	Action string `json:"action" enum:"create,rotate,revoke,rename,remove"`
	ID     string `json:"id,omitempty" format:"uuid"`
	Place  string `json:"place,omitempty" format:"uuid"`
	Name   string `json:"name,omitempty" maxLength:"80"`
	Source string `json:"source,omitempty" pattern:"^[A-Za-z0-9_-]{1,64}$"`
}

type installationCode struct {
	Code string `json:"code" doc:"Place, installation and single-use secret separated by dots. Empty unless creating or rotating."`
}

type pairInput struct {
	Source   string `path:"source" pattern:"^[A-Za-z0-9_-]{1,64}$"`
	Instance string `path:"instance" format:"uuid"`
	Body     struct {
		Place  string `json:"place" format:"uuid"`
		Secret string `json:"secret" pattern:"^[a-f0-9]{64}$"`
	}
}

func (s *Server) installations(ctx context.Context, _ *struct{}) (*body[[]ChargerInstallation], error) {
	rows, err := s.Measurements.Installations(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, s.internal("listing charger installations", err)
	}
	return respond(rows), nil
}

func (s *Server) changeInstallation(ctx context.Context, in *body[InstallationChange]) (*body[installationCode], error) {
	b := in.Body
	b.Name = strings.TrimSpace(b.Name)
	switch b.Action {
	case "create":
		if b.ID != "" || b.Name == "" || b.Place == "" || b.Source == "" {
			return nil, invalidBody("name", "provide a name, place and source")
		}
	case "rename":
		if b.ID == "" || b.Name == "" || b.Source != "" || b.Place != "" {
			return nil, invalidBody("name", "provide the installation ID and name")
		}
	default:
		if b.ID == "" || b.Name != "" || b.Place != "" || b.Source != "" {
			return nil, invalidBody("id", "provide only the installation ID and action")
		}
	}
	code, err := s.Measurements.ChangeInstallation(ctx, sessionFrom(ctx).AccountID, b)
	if err != nil {
		return nil, s.costError("changing installation", "unknown place or installation", err)
	}
	return respond(installationCode{code}), nil
}

func (s *Server) pairInstallation(ctx context.Context, in *pairInput) (*struct{}, error) {
	sess := sessionFrom(ctx)
	if sess.TokenID == "" {
		return nil, apiError(http.StatusForbidden, codeInsufficientScope, "a measurement token is required")
	}
	if err := s.Measurements.PairInstallation(ctx, sess.AccountID, sess.TokenID, in.Source, in.Instance, in.Body.Place, in.Body.Secret); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, apiError(http.StatusNotFound, codeChargerRejected, "pairing unavailable")
		}
		return nil, s.internal("pairing installation", err)
	}
	return &struct{}{}, nil
}

func (s *Server) registerInstallations(a huma.API) {
	const path = "/charger-installations"
	huma.Register(a, s.sessionOperation(huma.Operation{
		OperationID: "chargerInstallations", Method: http.MethodGet, Path: path, Tags: []string{"charges"},
		Summary: "List approved and pending charger installations",
	}, "Installations.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errSessionOnly, http.StatusInternalServerError: errInternal,
	}), s.installations)
	huma.Register(a, s.sessionOperation(huma.Operation{
		OperationID: "changeChargerInstallation", Method: http.MethodPost, Path: path, Tags: []string{"charges"},
		Summary: "Manage an installation and its pairing credential", Middlewares: huma.Middlewares{s.requireJSON},
	}, "Pairing code valid for 15 minutes, or empty on revocation.", writeErrors(map[int]string{
		http.StatusForbidden: errSessionOnly + " " + errCrossOrigin, http.StatusNotFound: "Unknown place or installation.",
	})), s.changeInstallation)
	huma.Register(a, s.scopedOperation(huma.Operation{
		OperationID: "pairChargerInstallation", Method: http.MethodPut, Path: path + "/{source}/{instance}", Tags: []string{"charges"},
		Summary: "Bind one measurement credential to an installation", DefaultStatus: http.StatusNoContent, Middlewares: huma.Middlewares{s.requireJSON},
	}, auth.ScopeMeasurements, "Paired.", writeErrors(map[int]string{http.StatusNotFound: "`charger_rejected`: pairing unavailable."})), s.pairInstallation)
}

// MeasurementWriter identifies the authenticated credential. A signed-in
// session has no token ID and can still withdraw legacy observations.
func MeasurementWriter(ctx context.Context) string { return sessionFrom(ctx).TokenID }
