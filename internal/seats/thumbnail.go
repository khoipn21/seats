package seats

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"
)

var (
	errInvalidThumbnail     = errors.New("Choose a JPEG, PNG or WebP up to 20 megapixels and 8,192 pixels per side.")
	errThumbnailUnavailable = errors.New("Thumbnail storage is unavailable. Try again in a moment.")
)

// Treat the actual image bytes, not the browser MIME type or filename, as
// authoritative. Re-encoding drops metadata and any non-image payload.
func normalizePhoto(photo []byte) ([]byte, error) {
	switch http.DetectContentType(photo) {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return nil, errInvalidThumbnail
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(photo))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 8192 || config.Height > 8192 ||
		config.Width > 20_000_000/config.Height {
		return nil, errInvalidThumbnail
	}
	img, err := imaging.Decode(bytes.NewReader(photo), imaging.AutoOrientation(true))
	if err != nil {
		return nil, errInvalidThumbnail
	}
	const edge = 1440
	if img.Bounds().Dx() > edge || img.Bounds().Dy() > edge {
		img = imaging.Fit(img, edge, edge, imaging.Linear)
	}
	if opaque, ok := img.(interface{ Opaque() bool }); !ok || !opaque.Opaque() {
		paper := image.NewRGBA(img.Bounds())
		draw.Draw(paper, paper.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(paper, paper.Bounds(), img, img.Bounds().Min, draw.Over)
		img = paper
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, img, &jpeg.Options{Quality: 86}) != nil {
		return nil, errInvalidThumbnail
	}
	return out.Bytes(), nil
}

func (s *server) stageThumbnail(ctx context.Context, photo []byte) (string, error) {
	data, err := normalizePhoto(photo)
	if err != nil {
		return "", err
	}
	key := accountToken()
	if err := s.trackThumbnail(ctx, key); err != nil {
		return "", err
	}
	if err := s.images.put(ctx, key, data); err != nil {
		log.Printf("thumbnail upload failed (%T)", err)
		// A timed-out PUT may still complete. Leave its staged cleanup row
		// for the delayed sweep rather than racing it with an early DELETE.
		return "", errThumbnailUnavailable
	}
	return key, nil
}

func (s *server) thumbnail(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(50 * time.Second))
	key := r.PathValue("key")
	if !tokenPattern.MatchString(key) {
		http.NotFound(w, r)
		return
	}
	var active bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE id = $1 AND thumbnail = $2)`,
		r.PathValue("id"), key).Scan(&active)
	if err != nil {
		storeError(w, err)
		return
	}
	if !active {
		http.NotFound(w, r)
		return
	}
	etag := `"` + key + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, no-cache")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body, err := s.images.open(ctx, key)
	if err != nil {
		storeError(w, errThumbnailUnavailable)
		return
	}
	defer body.Close()
	writeThumbnail(w, etag, body)
}

func writeThumbnail(w http.ResponseWriter, etag string, body io.Reader) {
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "image/jpeg")
	if _, err := io.Copy(w, body); err != nil {
		// Finishing with a normal 200 would let a cache revalidate a partial
		// image with this key's ETag on the next directory visit.
		panic(http.ErrAbortHandler)
	}
}
