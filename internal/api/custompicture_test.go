package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

func (m *memReader) SetCustomPicture(_ context.Context, acc, id string, data []byte) (string, error) {
	if m.modelErr != nil {
		return "", m.modelErr
	}
	for i, v := range m.vehicles[acc] {
		if v.ID == id {
			if m.pictures == nil {
				m.pictures = map[string][]byte{}
			}
			m.pictures[id] = data
			version := ""
			if data != nil {
				version = "owner"
			}
			m.vehicles[acc][i].PictureVersion = version
			return version, nil
		}
	}
	return "", ErrNotFound
}

func (m *memReader) CustomPicture(_ context.Context, _, id string) ([]byte, error) {
	return m.pictures[id], m.modelErr
}

func TestCustomPicture(t *testing.T) {
	e, c := readerEnv(t)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 1280, 720)), nil); err != nil {
		t.Fatal(err)
	}
	u := e.api.URL + "/api/v1/vehicles/"
	const binary = "application/octet-stream"
	for _, id := range []string{car, parked} {
		url := u + id + "/picture"
		r, b := do(t, noFollow(), http.MethodPut, url, binary, buf.String(), c)
		if r.status != 200 || !strings.Contains(b, `"custom_picture":"owner"`) || !strings.Contains(b, `"picture":true`) {
			t.Fatalf("put: %d %s", r.status, b)
		}
		r, b = get(t, noFollow(), url+"?v=owner", c)
		cfg, err := png.DecodeConfig(strings.NewReader(b))
		if r.status != 200 || err != nil || cfg.Width != 640 || cfg.Height != 360 || r.header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("get: %d %+v %v", r.status, cfg, err)
		}
		r, b = do(t, noFollow(), http.MethodDelete, url, "", "", c)
		if r.status != 200 || strings.Contains(b, `"custom_picture":"owner"`) {
			t.Fatalf("delete: %d %s", r.status, b)
		}
		r, b = get(t, noFollow(), url, c)
		if (id == car && b != "png") || (id == parked && r.status != 404) {
			t.Errorf("fallback: %s %d", id, r.status)
		}
	}
	if len(e.pictures.asked) != 1 {
		t.Errorf("vendor called %d times", len(e.pictures.asked))
	}
	for _, bad := range []string{"", "<svg/>", buf.String()[:len(buf.Bytes())/2], strings.Repeat("x", maxPictureBytes+1)} {
		r, b := do(t, noFollow(), http.MethodPut, u+car+"/picture", binary, bad, c)
		if r.status != 400 {
			t.Errorf("bad upload: %d", r.status)
		}
		if bad == "" {
			wantError(t, b, codeInvalidParameter)
		} else {
			wantError(t, b, codeInvalidBody)
		}
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		e.reader.modelErr = nil
		r, _ := do(t, noFollow(), method, u+foreign+"/picture", binary, buf.String(), c)
		if r.status != 404 {
			t.Errorf("foreign: %d", r.status)
		}
		e.reader.modelErr = errors.New("store failed")
		r, _ = do(t, noFollow(), method, u+car+"/picture", binary, buf.String(), c)
		if r.status != 500 {
			t.Errorf("store: %d", r.status)
		}
	}
}

func TestResizedPicture(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{buf.Bytes(), webp} {
		out, err := resizedPicture(raw)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(out))
		if err != nil || cfg.Width != 1 || cfg.Height != 1 {
			t.Errorf("small: %+v %v", cfg, err)
		}
	}
}

// A valid PNG header is enough to check the limits without allocating a large raster.
func TestPictureDimensions(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	header := buf.Bytes()[:33]
	for _, size := range [][2]uint32{{16385, 1}, {1, 16385}, {6000, 4001}} {
		binary.BigEndian.PutUint32(header[16:], size[0])
		binary.BigEndian.PutUint32(header[20:], size[1])
		binary.BigEndian.PutUint32(header[29:], crc32.ChecksumIEEE(header[12:29]))
		if _, err := resizedPicture(header); err == nil || !strings.Contains(err.Error(), "megapixels") {
			t.Errorf("%v: %v", size, err)
		}
	}
}
