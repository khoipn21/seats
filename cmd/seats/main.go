package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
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
	cancel()

	server := &http.Server{
		Addr:              ":8080",
		Handler:           seats.NewHandler(db, secure, os.Getenv("REVISION")),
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
