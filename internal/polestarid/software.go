package polestarid

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"runsten/internal/core"
)

// The two software endpoints on C3.
const (
	Software     Endpoint = "software"
	OTA          Endpoint = "ota"
	myCarsMethod          = "/car_information.CarInformation/GetMyCars"
	otaMethod             = "/ota_mobcache.OtaDiscoveryService/GetSoftwareInfo"
)

// SoftwareReading reads the installed version or the first message of the update
// stream. The two services are polled independently, each charged to the budget.
func (c *Client) SoftwareReading(ctx context.Context, token, vin string, ep Endpoint) ([]byte, error) {
	var result any
	switch ep {
	case Software:
		msg, err := c.c3Call(ctx, token, vin, ep, myCarsMethod, stringPair(requestID(), vin), false)
		if err != nil {
			return nil, err
		}
		version, err := installedVersion(msg, vin)
		if err != nil {
			return nil, fmt.Errorf("my cars: %w", err)
		}
		if version == "" {
			return nil, &APIError{Kind: KindNotProvisioned, Endpoint: string(ep), Status: 200, Message: "no installed version for vehicle"}
		}
		result = map[string]string{"version": version}
	case OTA:
		msg, err := c.c3Call(ctx, token, vin, ep, otaMethod, stringPair(vin, "en"), true)
		if err != nil {
			return nil, err
		}
		// A successful empty message clears a previous update.
		v, err := decode(msg, otaResponse)
		if err != nil {
			return nil, fmt.Errorf("software info: %w", err)
		}
		result = v
	default:
		return nil, fmt.Errorf("unknown software endpoint %q", ep)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ep, err)
	}
	return raw, nil
}

// GetMyCars returns every car on the account. Only the matching car's version
// may enter the stored response. Field numbers follow pypolestar/pypolestar#79.
func installedVersion(msg []byte, vin string) (string, error) {
	for len(msg) > 0 {
		num, typ, n := protowire.ConsumeTag(msg)
		if n < 0 {
			return "", errWire
		}
		msg = msg[n:]
		if num != 1 {
			size := protowire.ConsumeFieldValue(num, typ, msg)
			if size < 0 {
				return "", errWire
			}
			msg = msg[size:]
			continue
		}
		entry, size := protowire.ConsumeBytes(msg)
		if typ != protowire.BytesType || size < 0 {
			return "", errWire
		}
		msg = msg[size:]
		car, err := decode(entry, carEntry)
		if err != nil {
			return "", err
		}
		details, _ := car["details"].(map[string]any)
		if details["vin"] == vin {
			v, _ := details["version"].(string)
			return strings.TrimSpace(v), nil
		}
	}
	return "", nil
}

var carEntry = message{1: {name: "details", kind: kindMessage, inner: message{
	1: {name: "vin", kind: kindString}, 9: {name: "version", kind: kindString},
}}}

// CarSoftwareInfo and SoftwareState as observed by unofficial-polestar-api.
var otaResponse = message{1: {name: "info", kind: kindMessage, inner: message{
	4: {name: "state", kind: kindInt32},
	6: {name: "version", kind: kindString},
	8: {name: "schedule", kind: kindMessage, inner: message{2: {name: "at", kind: kindMessage, inner: timestampMessage}}},
}}}

func normalizeSoftware(ep Endpoint, raw []byte, s *core.Snapshot) error {
	var v struct {
		Version string
		Info    *struct {
			State    int
			Version  string
			Schedule struct{ At *stamp }
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return fmt.Errorf("software: %w", err)
	}
	if ep == Software {
		if version := strings.TrimSpace(v.Version); version != "" {
			s.Covers = core.FieldSoftware
			s.Software = core.Some(version, time.Time{})
		}
		return nil
	}
	s.Covers = core.FieldSoftwareUpdate
	if v.Info == nil {
		return nil
	}
	u := core.SoftwareUpdate{Version: strings.TrimSpace(v.Info.Version)}
	switch v.Info.State {
	case 1, 3, 10:
		u.Status = core.UpdateAvailable
	case 2:
		u.Status = core.UpdateDownloading
	case 5, 6, 13:
		u.Status = core.UpdateInstalling
	case 12:
		u.Status = core.UpdateScheduled
		if at := v.Info.Schedule.At.instant(); !at.IsZero() {
			u.ScheduledAt = core.Some(at, time.Time{})
		}
	case 9:
		// The installed version can arrive on a later poll.
		s.SoftwareCompleted = core.Some(u.Version, time.Time{})
		return nil
	case 4, 7, 8, 11:
		return nil // download failed, installation aborted or failed
	default:
		if u.Version == "" {
			return nil
		}
		u.Status = core.UpdateUnknown
	}
	s.SoftwareUpdate = core.Some(u, time.Time{})
	return nil
}
