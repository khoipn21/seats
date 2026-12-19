package seats_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"
)

const richDescription = `{"type":"doc","content":[
	{"type":"paragraph","content":[
		{"type":"text","text":"Bring water","marks":[{"type":"bold"}]},
		{"type":"hardBreak"},
		{"type":"text","text":"and arrive early."}
	]},
	{"type":"bulletList","content":[
		{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"Warm up"}]}]},
		{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"Tune together"}]}]}
	]},
	{"type":"orderedList","attrs":{"start":2},"content":[
		{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"Listen"}]}]}
	]}
]}`

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	return tinyPNGColor(t, color.RGBA{R: 18, G: 74, B: 173, A: 255})
}

func tinyPNGColor(t *testing.T, pixel color.RGBA) []byte {
	t.Helper()
	var out bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, pixel)
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func (b *browser) uploadThumbnail(t *testing.T, method, path, eventJSON, filename, contentType string, data []byte) *http.Response {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	field, err := writer.CreateFormField("event")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := field.Write([]byte(eventJSON)); err != nil {
		t.Fatal(err)
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="thumbnail"; filename="%s"`, filename))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return b.send(method, path, writer.FormDataContentType(), &body)
}

func (b *browser) createWithThumbnail(t *testing.T, title string, data []byte) event {
	t.Helper()
	start := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	body := fmt.Sprintf(`{"title":%q,"startsAt":%q,"capacity":1,"description":%s}`, title, start, richDescription)
	res := b.uploadThumbnail(t, "POST", "/api/events", body, "thumbnail.png", "image/png", data)
	return decode[event](t, res, http.StatusCreated)
}

func publicContentAt(t *testing.T, b *browser, path string) event {
	t.Helper()
	return get(t, &browser{handler: b.handler}, path)
}

func eventJSON(e event, extra string) string {
	return fmt.Sprintf(`{"version":%d,"title":%q,"startsAt":%q,"capacity":%d%s}`,
		e.Version, e.Title, e.StartsAt.Format(time.RFC3339Nano), e.Capacity, extra)
}

func assertJSON(t *testing.T, got *json.RawMessage, want string) {
	t.Helper()
	if got == nil {
		t.Fatalf("description is null, want %s", want)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal(*got, &gotValue); err != nil {
		t.Fatalf("invalid JSON in response: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("invalid expected JSON: %v", err)
	}
	gotCanonical, _ := json.Marshal(gotValue)
	wantCanonical, _ := json.Marshal(wantValue)
	if !bytes.Equal(gotCanonical, wantCanonical) {
		t.Fatalf("description JSON = %s, want %s", gotCanonical, wantCanonical)
	}
}

func assertThumbnail(t *testing.T, b *browser, path string, wantStatus int) {
	t.Helper()
	reader := &browser{handler: b.handler}
	res := reader.request("GET", path, "")
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != wantStatus {
		t.Fatalf("GET %s returned HTTP %d, want %d", path, res.StatusCode, wantStatus)
	}
	contentType := res.Header.Get("Content-Type")
	if wantStatus == http.StatusOK && (!strings.HasPrefix(contentType, "image/jpeg") || len(data) == 0) {
		t.Fatalf("GET %s returned %q (%d bytes), want normalized JPEG", path, contentType, len(data))
	}
}

func TestEventContentValidationAndSerialization(t *testing.T) {
	db, owner := setup(t)
	start := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	nodes := strings.TrimSuffix(strings.Repeat(`{"type":"text","text":"x"},`, 5000), ",")
	largeDescription := `{"type":"doc","content":[{"type":"paragraph","content":[` + nodes + `]}]}`
	cases := []struct {
		name, description string
		status            int
	}{
		{"not a document", `"plain text"`, http.StatusBadRequest},
		{"unsupported heading", `{"type":"doc","content":[{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"No headings"}]}]}`, http.StatusBadRequest},
		{"unsupported link mark", `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"No links","marks":[{"type":"link","attrs":{"href":"https://example.test"}}]}]}]}`, http.StatusBadRequest},
		{"too many characters", fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":%q}]}]}`, strings.Repeat("界", 5001)), http.StatusBadRequest},
		{"too much JSON", largeDescription, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"title":"Invalid description","startsAt":%q,"capacity":1,"description":%s}`, start, tc.description)
			reject(t, owner.request("POST", "/api/events", body), tc.status)
		})
	}

	created := decode[event](t, owner.request("POST", "/api/events", fmt.Sprintf(
		`{"title":"Serialized description","startsAt":%q,"capacity":1,"description":%s}`, start, richDescription)), http.StatusCreated)
	if created.ID == "" || created.Thumbnail != "" || created.Description == nil {
		t.Fatalf("unexpected serialized event metadata: %+v", created)
	}
	assertJSON(t, created.Description, richDescription)
	got := publicContentAt(t, owner, "/api/events/"+url.PathEscape(created.ID))
	assertJSON(t, got.Description, richDescription)
	if got.Thumbnail != "" {
		t.Fatalf("JSON-only event unexpectedly has thumbnail %q", got.Thumbnail)
	}

	fake := fmt.Sprintf(`{"title":"Fake image","startsAt":%q,"capacity":1}`, start)
	reject(t, owner.uploadThumbnail(t, "POST", "/api/events", fake, "fake.jpg", "image/jpeg", []byte("not a JPEG")), http.StatusBadRequest)
	oversize := make([]byte, 5*1024*1024+1)
	reject(t, owner.uploadThumbnail(t, "POST", "/api/events", fake, "oversize.jpg", "image/jpeg", oversize), http.StatusRequestEntityTooLarge)

	if _, err := db.Exec(t.Context(), `INSERT INTO events (id, title, starts_at, capacity)
		VALUES ('legacy-content', 'Legacy content', clock_timestamp() + interval '1 hour', 1)`); err != nil {
		t.Fatal(err)
	}
	legacy := publicContentAt(t, owner, "/api/events/legacy-content")
	if legacy.Description != nil || legacy.Thumbnail != "" {
		t.Fatalf("legacy event content defaults changed: %+v", legacy)
	}
}

func TestEventMultipartThumbnailLifecycle(t *testing.T) {
	_, owner := setup(t)
	original := tinyPNG(t)
	created := owner.createWithThumbnail(t, "Image rehearsal", original)
	if created.Thumbnail == "" || created.Description == nil {
		t.Fatalf("multipart response omitted content: %+v", created)
	}
	assertJSON(t, created.Description, richDescription)
	path := "/api/events/" + created.ID
	manage := managementPath(path)
	thumbnailBase := "/api/events/" + url.PathEscape(created.ID) + "/thumbnail/"
	imagePath := thumbnailBase + url.PathEscape(created.Thumbnail)
	assertThumbnail(t, owner, imagePath, http.StatusOK)

	current := get(t, owner, manage)
	reject(t, owner.uploadThumbnail(t, "PATCH", manage, eventJSON(current, `,"removeThumbnail":true`),
		"replacement.png", "image/png", original), http.StatusBadRequest)
	newImage := tinyPNGColor(t, color.RGBA{R: 216, G: 58, B: 74, A: 255})
	res := owner.uploadThumbnail(t, "PATCH", manage, eventJSON(current, ""), "replacement.png", "image/png", newImage)
	replacement := decode[event](t, res, http.StatusOK)
	assertJSON(t, replacement.Description, richDescription)
	if replacement.Thumbnail == "" || replacement.Thumbnail == created.Thumbnail {
		t.Fatalf("replacement did not receive a new thumbnail key: before=%q after=%q", created.Thumbnail, replacement.Thumbnail)
	}
	assertThumbnail(t, owner, imagePath, http.StatusNotFound)
	replacementPath := thumbnailBase + url.PathEscape(replacement.Thumbnail)
	assertThumbnail(t, owner, replacementPath, http.StatusOK)

	preserved := decode[event](t, owner.request("PATCH", manage, eventJSON(replacement, "")), http.StatusOK)
	assertJSON(t, preserved.Description, richDescription)
	if preserved.Thumbnail != replacement.Thumbnail {
		t.Fatalf("omitted thumbnail changed from %q to %q", replacement.Thumbnail, preserved.Thumbnail)
	}

	clearBody := eventJSON(preserved, `,"description":null,"removeThumbnail":true`)
	cleared := decode[event](t, owner.request("PATCH", manage, clearBody), http.StatusOK)
	if cleared.Description != nil || cleared.Thumbnail != "" {
		t.Fatalf("content was not cleared: %+v", cleared)
	}
	final := publicContentAt(t, owner, path)
	if final.Description != nil || final.Thumbnail != "" {
		t.Fatalf("cleared content returned after reload: %+v", final)
	}
	assertThumbnail(t, owner, imagePath, http.StatusNotFound)
	assertThumbnail(t, owner, replacementPath, http.StatusNotFound)
}

func TestRejectedThumbnailReplacementKeepsOnlyThePublishedImage(t *testing.T) {
	db, owner := setup(t)
	first := owner.createWithThumbnail(t, "Print workshop", tinyPNG(t))
	current := decode[event](t, owner.edit(first, first.Title, 2), http.StatusOK)
	path := "/api/events/" + first.ID
	guest := owner.newGuest(t, path)
	decode[signup](t, guest.join(path, "Ada"), http.StatusCreated)
	decode[signup](t, guest.join(path, "Bea"), http.StatusCreated)

	// The image is staged before the locked capacity check. The failed edit
	// must neither publish it nor leave it taking up storage.
	current.Capacity = 1
	photo := tinyPNGColor(t, color.RGBA{R: 255, A: 255})
	reject(t, owner.uploadThumbnail(t, "PATCH", managementPath(path), eventJSON(current, ""),
		"new.png", "image/png", photo), http.StatusConflict)
	after := get(t, guest, path)
	assertJSON(t, after.Description, richDescription)
	if after.Thumbnail != first.Thumbnail || after.Capacity != 2 || after.Version != current.Version {
		t.Fatal("the rejected replacement changed the published event")
	}
	assertThumbnail(t, guest, path+"/thumbnail/"+first.Thumbnail, http.StatusOK)
	var stored int
	if err := db.QueryRow(t.Context(), `SELECT count(*) FROM local_thumbnails`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("expected only the published image in storage, got %d files", stored)
	}
}

func TestOrganizerContentUpdatesRespectOwnershipAndVersion(t *testing.T) {
	_, owner := setup(t)
	created := owner.createWithThumbnail(t, "Protected content", tinyPNG(t))
	manage := managementPath("/api/events/" + created.ID)
	current := get(t, owner, manage)
	updatedDescription := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Updated safely","marks":[{"type":"underline"}]}]}]}`
	updated := decode[event](t, owner.request("PATCH", manage, eventJSON(current, `,"description":`+updatedDescription)), http.StatusOK)
	assertJSON(t, updated.Description, updatedDescription)
	if updated.Thumbnail != created.Thumbnail || updated.Version <= current.Version {
		t.Fatalf("content update changed thumbnail or version unexpectedly: before=%+v after=%+v", current, updated)
	}

	stale := eventJSON(current, `,"description":`+richDescription)
	reject(t, owner.request("PATCH", manage, stale), http.StatusConflict)
	final := get(t, owner, manage)
	assertJSON(t, final.Description, updatedDescription)
	if final.Thumbnail != created.Thumbnail || final.Version != updated.Version {
		t.Fatalf("stale update changed current content: %+v", final)
	}

	link := issueInvitation(t, owner, "Content viewer")
	otherCredentials := newCredentials("content_other")
	other := &browser{handler: owner.handler}
	checkSignIn(t, other.redeem(link, otherCredentials), http.StatusCreated, session{otherCredentials.Username, "organizer"})
	reject(t, other.request("PATCH", manage, eventJSON(final, `,"description":null`)), http.StatusNotFound)
	untouched := get(t, owner, manage)
	assertJSON(t, untouched.Description, updatedDescription)
	if untouched.Thumbnail != created.Thumbnail {
		t.Fatalf("unauthorized update changed thumbnail: %q", untouched.Thumbnail)
	}
}
