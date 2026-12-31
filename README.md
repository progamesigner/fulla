# Fulla

Fulla stores sealed files in PostgreSQL. It checks the envelope and leaves the
contents untouched. Every write adds a version. Removing an item hides its
history and frees the name for reuse.

## CLI

Download the [release binary](https://github.com/progamesigner/fulla/releases)
for Linux or macOS (amd64 or arm64) or Windows (amd64). On Linux and macOS,
rename it to `fulla` and run `chmod +x fulla`. On Windows, rename it to
`fulla.exe`. Put it on PATH. You can also build it with Go 1.27.5.

```sh
go build -ldflags "-X main.version=v$(cat VERSION)" ./cmd/fulla
fulla version
```

Create `fulla.yaml` in the working directory or set `FULLA_CONFIG_FILE` to
its path. Clients need just two lines.

```yaml
version: 1
url: https://fulla.example.org
```

For a private CA, set `ca_file` to a PEM bundle. It replaces the system
roots only for CLI requests to Fulla.

The CLI runs `lofn token <url>`. The instance needs the `fulla` scope.
Names start with a lowercase ASCII letter or digit and may contain up to
62 more lowercase letters, digits or hyphens.

```sh
syn seal github < github.env | fulla put github
fulla list
fulla get github > github.sealed
fulla rm github
```

Input must be one sealed line up to 128 KiB. The 30-second timeout starts
after `put` reads the input. `put` replaces the latest version, even one that
another machine just saved, and the CLI cannot read older versions. If a
write conflicts, check the latest file before retrying.

To open these files with `syn run`, put `fetch: [fulla, get]` in Syn's workstation
file. Set `FULLA_CONFIG_FILE` to an absolute path so that it works in any directory.

## Server

Copy `fulla.example.yaml` to `fulla.yaml`. Set the HTTPS origins without
trailing slashes and set `tls.cert_file` and `tls.key_file` to the server certificate
and key paths.
Set `FULLA_DATABASE_URL` to the PostgreSQL connection URL and `FULLA_PRIVATE_KEY`
to the private P-256 JWK for the service registered with Lofn. Fulla expands
`${VAR}` after parsing YAML and rejects unset variables and unknown keys.

Create the key pair outside the checkout. The `-priv.json` file holds the value
of `FULLA_PRIVATE_KEY`. Register the contents of the `-pub.json` file with Lofn.

```sh
go run github.com/go-jose/go-jose/v4/jose-util@v4.1.9 generate-key --use sig --alg ES256
```

```sh
DATABASE_URL="$FULLA_DATABASE_URL" go tool dbmate --migrations-dir migrations --no-dump-schema --migration-lock migrate
fulla serve
```

Both replicas share a database. Run the image's `/dbmate` with the same
flags and `/migrations` before starting each replica. Use `/healthz` for
liveness and `/readyz` for database readiness.

Fulla asks Lofn for the instance and tenant on every API request.
`GET /v1/items` lists names, one per line. `GET /v1/items/{name}` returns
the sealed line. Use the ETag from GET or HEAD as `If-Match` for PUT and
DELETE. Use `If-Match: "0"` to create an item. A stale write returns 409.

## Development

Run the migration above on a disposable database named `fulla`, then run
`DATABASE_URL="$FULLA_DATABASE_URL" go generate ./internal` to refresh the Jet
tables and `FULLA_TEST_POSTGRES_URL="$FULLA_DATABASE_URL" go test -race ./...`
to test.
