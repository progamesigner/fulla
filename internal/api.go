package fulla

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const maxSize = 128 << 10

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var envelope = regexp.MustCompile(`^syn1\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)

func readSealed(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxSize+3))
	if err != nil {
		return "", err
	}
	s := string(b)
	if strings.HasSuffix(s, "\n") {
		s = strings.TrimSuffix(s[:len(s)-1], "\r")
	}
	if len(s) > maxSize || !envelope.MatchString(s) {
		return "", errors.New("expected one sealed line of at most 128 KiB")
	}
	return s, nil
}

func logDatabase(msg string, err error) {
	// pgx may include part of a malformed password in parse errors.
	if _, ok := errors.AsType[*pgconn.ParseConfigError](err); ok {
		err = errors.New("cannot parse database_url")
	}
	slog.Error(msg, "error", err)
}

func handler(db *sql.DB, l lofn) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.PingContext(r.Context()); err != nil {
			logDatabase("ping database", err)
			w.WriteHeader(503)
		}
	})
	items := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		m, status := l.authenticate(ctx, r.Header.Get("Authorization"))
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		name := r.PathValue("name")
		if name == "" {
			names, err := list(ctx, db, m.Tenant)
			if err != nil {
				logDatabase("list items", err)
				w.WriteHeader(500)
				return
			}
			for _, n := range names {
				fmt.Fprintln(w, n)
			}
			return
		}
		if !validName.MatchString(name) {
			w.WriteHeader(400)
			return
		}
		if r.Method == "GET" || r.Method == "HEAD" {
			v, err := get(ctx, db, m.Tenant, name)
			if errors.Is(err, sql.ErrNoRows) {
				w.WriteHeader(404)
				return
			}
			if err != nil {
				logDatabase("get item", err)
				w.WriteHeader(500)
				return
			}
			w.Header().Set("ETag", v.tag())
			fmt.Fprintln(w, v.sealed)
			return
		}
		var sealed string
		if r.Method == "PUT" {
			var err error
			sealed, err = readSealed(r.Body)
			if err != nil {
				w.WriteHeader(400)
				return
			}
		}
		tag := r.Header.Get("If-Match")
		if tag == "" {
			w.WriteHeader(428)
			return
		}
		err := write(ctx, db, m, name, tag, sealed)
		switch {
		case errors.Is(err, conflict):
			w.WriteHeader(409)
		case err != nil:
			logDatabase("write item", err)
			w.WriteHeader(500)
		default:
			w.WriteHeader(204)
		}
	}
	mux.HandleFunc("GET /v1/items", items)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		mux.HandleFunc(method+" /v1/items/{name}", items)
	}
	return mux
}
