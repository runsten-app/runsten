package api

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp" // register WebP alongside JPEG and PNG
)

// CustomPictures stores a single resized PNG per vehicle. A nil write removes it.
type CustomPictures interface {
	SetCustomPicture(ctx context.Context, accountID, vehicleID string, data []byte) (string, error)
	CustomPicture(ctx context.Context, accountID, vehicleID string) ([]byte, error)
}

const maxPictureBytes = 10 << 20

type customPictureInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	RawBody []byte `contentType:"application/octet-stream"`
}

// Check dimensions before allocating the raster. Re-encoding drops the original
// metadata (including GPS), after applying the camera's JPEG orientation.
func resizedPicture(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") ||
		cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width*cfg.Height > 24000000 {
		return nil, invalidBody("picture", "expected PNG, JPEG or WebP up to 24 megapixels and 16384 pixels per side")
	}
	src, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return nil, invalidBody("picture", "invalid picture")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, imaging.Fit(src, 640, 640, imaging.Linear)); err != nil {
		return nil, invalidBody("picture", "cannot encode picture")
	}
	return out.Bytes(), nil
}

func (s *Server) pictureError(err error) error {
	if errors.Is(err, ErrNotFound) {
		return apiError(http.StatusNotFound, codeNotFound, "no such vehicle")
	}
	return s.internal("custom picture", err)
}

func (s *Server) putPicture(ctx context.Context, in *customPictureInput) (*body[vehicleJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	data, err := resizedPicture(in.RawBody)
	if err != nil {
		return nil, err
	}
	return s.changePicture(ctx, v, data)
}

func (s *Server) deletePicture(ctx context.Context, in *vehicleInput) (*body[vehicleJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	return s.changePicture(ctx, v, nil)
}

func (s *Server) changePicture(ctx context.Context, v Vehicle, data []byte) (*body[vehicleJSON], error) {
	version, err := s.CustomPictures.SetCustomPicture(ctx, sessionFrom(ctx).AccountID, v.ID, data)
	if err != nil {
		return nil, s.pictureError(err)
	}
	v.PictureVersion = version
	out, err := s.vehicleOf(ctx, v)
	if err != nil {
		return nil, err
	}
	return respond(out), nil
}

func (s *Server) registerCustomPicture(api huma.API) {
	const path = "/vehicles/{vehicle}/picture"
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "putVehiclePicture", Method: http.MethodPut, Path: path, Tags: []string{"vehicles"},
		Summary:      "Choose a picture of the vehicle",
		Description:  "Send the bytes of a PNG, JPEG or WebP up to 10 MiB, 24 megapixels and 16384 pixels per side. Only a PNG fitting within 640 by 640 pixels is kept, without the original metadata.",
		MaxBodyBytes: maxPictureBytes,
	}, "The vehicle with its new picture.", map[int]string{
		http.StatusBadRequest:          "`invalid_body`: invalid, unsupported or oversized picture. `invalid_parameter`: missing body.",
		http.StatusUnauthorized:        errUnauthorized,
		http.StatusForbidden:           errCrossOrigin,
		http.StatusNotFound:            errVehicle,
		http.StatusInternalServerError: errInternal,
	}), s.putPicture)
	api.OpenAPI().Paths[path].Put.RequestBody.Required = true
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "deleteVehiclePicture", Method: http.MethodDelete, Path: path, Tags: []string{"vehicles"},
		Summary:     "Remove the owner's picture",
		Description: "Use the vendor's picture again if available.",
	}, "The vehicle without a custom picture.", map[int]string{
		http.StatusUnauthorized:        errUnauthorized,
		http.StatusForbidden:           errCrossOrigin,
		http.StatusNotFound:            errVehicle,
		http.StatusInternalServerError: errInternal,
	}), s.deletePicture)
}
