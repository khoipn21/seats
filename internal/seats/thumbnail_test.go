package seats

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInterruptedThumbnailCannotBeCachedAsComplete(t *testing.T) {
	// Send enough bytes to commit the HTTP headers before the upstream fails.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, writer := io.Pipe()
		defer reader.Close()
		writer.CloseWithError(io.ErrUnexpectedEOF)
		body := io.MultiReader(bytes.NewReader(make([]byte, 32<<10)), reader)
		writeThumbnail(w, `"photo"`, body)
	}))
	defer server.Close()

	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	n, err := io.Copy(io.Discard, response.Body)
	if n == 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected an interrupted response after partial data, got %d bytes, %v", n, err)
	}
}
