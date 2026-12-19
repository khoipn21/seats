package seats

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"
)

const (
	maxEventJSON = 64 << 10
	maxPhoto     = 5 << 20
	maxMultipart = maxEventJSON + maxPhoto + 16<<10 // boundaries and part headers
)

// Only authenticated event uploads get the longer deadlines and body budget.
// Take a slot before reading file bytes, not after buffering the whole upload.
func eventWrite[T any](s *server, save func(http.ResponseWriter, *http.Request, organizer, T, []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		user, ok := s.requireOrganizer(w, r.WithContext(ctx))
		if !ok {
			return
		}
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || (mediaType != "application/json" && mediaType != "multipart/form-data") {
			problem(w, http.StatusUnsupportedMediaType, "Send event details as JSON or with a thumbnail as multipart/form-data.")
			return
		}
		var input T
		if mediaType == "application/json" {
			if decodeJSON(w, r.Body, r.ContentLength, maxEventJSON, &input) {
				save(w, r.WithContext(ctx), user, input, nil)
			}
			return
		}
		select {
		case s.processing <- struct{}{}:
			defer func() { <-s.processing }()
		default:
			w.Header().Set("Retry-After", "5")
			problem(w, http.StatusTooManyRequests, "Other images are uploading. Please try again in a moment.")
			return
		}
		upload, stop := context.WithTimeout(r.Context(), 90*time.Second)
		defer stop()
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(time.Minute))
		_ = controller.SetWriteDeadline(time.Now().Add(95 * time.Second))
		if photo, ok := readMultipartEvent(w, r, &input); ok {
			save(w, r.WithContext(upload), user, input, photo)
		}
	}
}

// Multipart keeps file and settings in a single save, without a base64 copy
// or a temporary file on disk.
func readMultipartEvent(w http.ResponseWriter, r *http.Request, input any) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMultipart)
	reader, err := r.MultipartReader()
	var photo []byte
	var details bool
	for err == nil {
		part, nextErr := reader.NextPart()
		if nextErr != nil {
			if nextErr == io.EOF && details && len(photo) != 0 {
				return photo, true
			}
			err = nextErr
			break
		}
		switch {
		case part.FormName() == "event" && !details && part.FileName() == "":
			if !decodeJSON(w, part, -1, maxEventJSON, input) {
				return nil, false
			}
			details = true
		case part.FormName() == "thumbnail" && photo == nil && part.FileName() != "":
			photo, err = io.ReadAll(io.LimitReader(part, maxPhoto+1))
			if len(photo) > maxPhoto {
				problem(w, http.StatusRequestEntityTooLarge, "Choose a thumbnail up to 5 MiB.")
				return nil, false
			}
		default:
			problem(w, http.StatusBadRequest, "Send just one event and one thumbnail.")
			return nil, false
		}
	}
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		problem(w, http.StatusRequestEntityTooLarge, "The upload is too large.")
	} else {
		problem(w, http.StatusBadRequest, "Send event details and a thumbnail file.")
	}
	return nil, false
}
