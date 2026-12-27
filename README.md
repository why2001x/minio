# S3 protocol only

This is a storage-free extraction of [why2001x/minio at 7aac2a2c5](https://github.com/why2001x/minio/tree/7aac2a2c5b7c882e68c1ce017d8256be2feea27f), modified on 2026-12-27. It runs the S3 HTTP layer for development and integration work.

**Every storage operation returns HTTP 501 with the S3 code `NotImplemented`.** There are no buckets, objects, multipart sessions, or configuration records. A valid PUT saves nothing. A subsequent GET or LIST also returns 501. HEAD returns only headers. Invalid requests can fail earlier with an S3 error.

The [24 storage TODOs](cmd/storage-todo.go) implement the [S3-facing interface](cmd/object-api-interface.go). The [code map](docs/s3-protocol.md) explains which handlers use each operation and what was removed.

## Run locally

Use Go 1.24.8 or a compatible newer toolchain. Start without credentials to try unsigned requests.

```sh
go build -buildvcs=false -o minio .
./minio -address 127.0.0.1:9000
```

The address shown is the default. The process accepts no storage paths or `server` subcommand. In a second terminal try these requests.

```sh
curl -i -X PUT --data-binary 'example' http://127.0.0.1:9000/example-bucket/key
curl -i 'http://127.0.0.1:9000/example-bucket?list-type=2'
curl -I http://127.0.0.1:9000/example-bucket/key
curl -i -H 'Range: bytes=8-3' http://127.0.0.1:9000/example-bucket/key
```

The first three requests return 501. The invalid range returns 416 `InvalidRange` before the object lookup.

## Request authentication

| Setting | Behavior |
| --- | --- |
| `MINIO_ROOT_USER` and `MINIO_ROOT_PASSWORD` | Set both to require signatures for a single test key pair. Setting only one causes startup to fail. Leaving both unset permits unsigned probes. Requests claiming a signature must still verify against a configured key. |
| `MINIO_SITE_REGION` | Restrict signing and bucket-location checks to a region. An empty value accepts the client's region. |
| `MINIO_DOMAIN` | Optionally supply comma-separated host suffixes such as `s3.example.test` for virtual-hosted buckets. Path-style routing works by default. |
| `MINIO_API_SELECT_PARQUET` | Set to `on` to enable the inherited Parquet parser for S3 Select. Object access still stops at the TODO. |

Use disposable test credentials. The CLI serves plain HTTP on loopback by default. It has no IAM policy store, STS, credential rotation, or production authorization. Browser POST requires a signed form policy. SSE-C requests require TLS. To supply TLS or CORS in a test harness, mount [`cmd.NewHandler(cmd.Options{...})`](cmd/api-router.go) in a Go HTTP server.

## Verify

```sh
make verify
make race
go test -count=1 -run '^TestProtocol' ./cmd
```

These tests require no drives, cloud account, MinIO cluster, or external S3 service. The tests include signed SDK requests, multipart validation, error XML, HEAD behavior, and checks that the storage TODOs leave uploads unread.

## License

This modified source retains the upstream Go module path and MinIO attribution. See [LICENSE](LICENSE), [NOTICE](NOTICE), and [CREDITS](CREDITS). The upstream snapshot identifies itself as unmaintained.
