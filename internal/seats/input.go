package seats

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

func readJSON(w http.ResponseWriter, r *http.Request, input any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "Send the request as application/json.")
		return false
	}
	return decodeJSON(w, r.Body, r.ContentLength, 8<<10, input)
}

func decodeJSON(w http.ResponseWriter, body io.ReadCloser, size, maxBody int64, input any) bool {
	if size > maxBody {
		problem(w, http.StatusRequestEntityTooLarge, "Request too large. Shorten the input and try again.")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, body, maxBody))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(input)
	if err == nil {
		err = decoder.Decode(&struct{}{})
		if err == io.EOF {
			return true
		}
	}
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		problem(w, http.StatusRequestEntityTooLarge, "Request too large. Shorten the input and try again.")
	} else {
		problem(w, http.StatusBadRequest, "Send one JSON object with the required fields and valid values.")
	}
	return false
}

func validText(value string, limit int) bool {
	if utf8.RuneCountInString(value) > limit || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return false
	}
	// Format characters and combining marks may accompany a name, not replace it.
	return strings.IndexFunc(value, func(r rune) bool {
		return unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S)
	}) >= 0
}

// time.Parse accepts a single-digit hour, a decimal comma and out-of-range zone offsets.
var timestampPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

var emailPattern = regexp.MustCompile("^[a-z0-9!#$%&'*+/=?^_`{|}~.-]{1,64}@" +
	`([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func validEmail(email string) bool {
	return len(email) <= 254 && !strings.HasPrefix(email, ".") &&
		!strings.Contains(email, "..") && !strings.Contains(email, ".@") && emailPattern.MatchString(email)
}
