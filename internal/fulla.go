package fulla

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"go.yaml.in/yaml/v3"
)

type config struct {
	Version string
	URL     string
	Listen  string
	CAFile  string `yaml:"ca_file"`
	TLS     struct {
		CertFile string `yaml:"cert_file"`
		KeyFile  string `yaml:"key_file"`
	}
	DatabaseURL string `yaml:"database_url"`
	Issuer      string
	PrivateKey  string `yaml:"private_key"`
}

var variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func load(server bool) (config, error) {
	var c config
	path := os.Getenv("FULLA_CONFIG_FILE")
	if path == "" {
		path = "fulla.yaml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	var head struct{ Version string }
	if err := yaml.Unmarshal(data, &head); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if head.Version != "1" {
		return c, fmt.Errorf("%s: unsupported config version %s; expected 1", path, cmp.Or(head.Version, "(none)"))
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if d.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("%s: expected one YAML document", path)
	}
	fields := []*string{&c.URL, &c.CAFile}
	if server {
		fields = append(fields, &c.Listen, &c.TLS.CertFile, &c.TLS.KeyFile, &c.DatabaseURL, &c.Issuer, &c.PrivateKey)
	}
	for _, v := range fields {
		*v = variable.ReplaceAllStringFunc(*v, func(s string) string {
			name := s[2 : len(s)-1]
			value, ok := os.LookupEnv(name)
			if !ok {
				err = fmt.Errorf("%s is unset", name)
			}
			return value
		})
	}
	return c, err
}

func validURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func Run(args []string, version string) error {
	usage := errors.New("usage: fulla put NAME | get NAME | list | rm NAME | serve | version")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "put", "get", "rm":
		if len(args) != 2 || !validName.MatchString(args[1]) {
			return usage
		}
	case "list", "serve", "version":
		if len(args) != 1 {
			return usage
		}
	default:
		return usage
	}
	if args[0] == "version" {
		_, err := fmt.Println(version)
		return err
	}
	c, err := load(args[0] == "serve")
	if err != nil {
		return err
	}
	if !validURL(c.URL) {
		return errors.New("url must be an HTTPS origin")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if args[0] == "serve" {
		return serve(ctx, c)
	}
	return client(ctx, c, args)
}

func serve(ctx context.Context, c config) error {
	if !validURL(c.Issuer) || c.Listen == "" || c.DatabaseURL == "" || c.TLS.CertFile == "" || c.TLS.KeyFile == "" {
		return errors.New("missing server settings or invalid issuer")
	}
	auth, err := newLofn(c)
	if err != nil {
		return err
	}
	db, err := sql.Open("pgx", c.DatabaseURL)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer db.Close()
	server := http.Server{
		Addr:         c.Listen,
		Handler:      handler(db, auth),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 20 * time.Second,
		IdleTimeout:  time.Minute,
		ErrorLog:     slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServeTLS(c.TLS.CertFile, c.TLS.KeyFile) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
