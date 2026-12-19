package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/khoipn21/seats/internal/seats"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) > 1 && (len(os.Args) != 3 || os.Args[1] != "create-owner") {
		return errors.New("usage: seats [create-owner <username>] (password on stdin)")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	var secure bool
	if value := os.Getenv("SECURE_COOKIES"); value != "" {
		var err error
		secure, err = strconv.ParseBool(value)
		if err != nil {
			return errors.New("SECURE_COOKIES must be true or false")
		}
	}

	var password string
	if len(os.Args) == 3 {
		// Allow 72 bytes plus CRLF and read one extra byte to detect overflow.
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 75))
		if err != nil {
			return errors.New("could not read password from stdin")
		}
		password = string(raw)
		if line, ok := strings.CutSuffix(password, "\n"); ok {
			password = strings.TrimSuffix(line, "\r")
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := pgxpool.New(startup, dsn)
	if err != nil {
		return errors.New("could not configure database connection")
	}
	defer db.Close()
	if err := seats.Migrate(startup, db); err != nil {
		return errors.New("could not initialize database; check connectivity and schema permissions")
	}
	if len(os.Args) == 3 {
		return seats.CreateOwner(startup, db, os.Args[2], password)
	}
	cancel()

	images := seats.LocalThumbnails(db)
	endpoint, token := os.Getenv("R2_WORKER_URL"), os.Getenv("R2_WORKER_TOKEN")
	if secure || endpoint != "" || token != "" {
		images, err = seats.R2Thumbnails(endpoint, token)
		if err != nil {
			return err
		}
	}
	go seats.RetryThumbnailCleanup(ctx, db, images)

	server := &http.Server{
		Addr:    ":8080",
		Handler: seats.NewHandler(db, secure, os.Getenv("REVISION"), images),
		// Long-lived event streams must exit before Shutdown can drain.
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	result := make(chan error, 1)
	go func() { result <- server.ListenAndServe() }()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
