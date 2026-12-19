package seats

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ThumbnailStore holds only normalized JPEGs under server-generated keys.
type ThumbnailStore interface {
	put(context.Context, string, []byte) error
	open(context.Context, string) (io.ReadCloser, error)
	remove(context.Context, string) error
}

// LocalThumbnails keeps development and CI independent of cloud credentials.
func LocalThumbnails(db *pgxpool.Pool) ThumbnailStore { return localThumbnails{db} }

type localThumbnails struct{ db *pgxpool.Pool }

func (l localThumbnails) put(ctx context.Context, key string, data []byte) error {
	_, err := l.db.Exec(ctx, `INSERT INTO local_thumbnails (key, data) VALUES ($1, $2)`, key, data)
	return err
}

func (l localThumbnails) open(ctx context.Context, key string) (io.ReadCloser, error) {
	var data []byte
	if err := l.db.QueryRow(ctx, `SELECT data FROM local_thumbnails WHERE key = $1`, key).Scan(&data); err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (l localThumbnails) remove(ctx context.Context, key string) error {
	_, err := l.db.Exec(ctx, `DELETE FROM local_thumbnails WHERE key = $1`, key)
	return err
}

type r2Thumbnails struct {
	origin string
	token  string
	client *http.Client
}

// R2Thumbnails authenticates to a Worker bound to just the thumbnails bucket.
// Reject redirects so this capability can never be forwarded to another host.
func R2Thumbnails(endpoint, token string) (ThumbnailStore, error) {
	origin := strings.TrimSuffix(endpoint, "/")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || origin != "https://"+u.Host || !tokenPattern.MatchString(token) {
		return nil, errors.New("set R2_WORKER_URL to an HTTPS origin and R2_WORKER_TOKEN to 64 lowercase hex characters")
	}
	return &r2Thumbnails{origin: origin, token: token, client: &http.Client{
		Timeout:       45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (r *r2Thumbnails) request(ctx context.Context, method, key string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.origin+"/"+key, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	if method == http.MethodPut {
		req.Header.Set("Content-Type", "image/jpeg")
	}
	return r.client.Do(req)
}

func (r *r2Thumbnails) open(ctx context.Context, key string) (io.ReadCloser, error) {
	res, err := r.request(ctx, http.MethodGet, key, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" {
		res.Body.Close()
		return nil, errThumbnailUnavailable
	}
	return res.Body, nil
}

func (r *r2Thumbnails) put(ctx context.Context, key string, data []byte) error {
	return r.change(ctx, http.MethodPut, key, bytes.NewReader(data))
}

func (r *r2Thumbnails) remove(ctx context.Context, key string) error {
	return r.change(ctx, http.MethodDelete, key, nil)
}

func (r *r2Thumbnails) change(ctx context.Context, method, key string, body io.Reader) error {
	res, err := r.request(ctx, method, key, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return errThumbnailUnavailable
	}
	return nil
}
