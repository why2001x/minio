# S3 code map

The starting revision was [`why2001x/minio@7aac2a2c5`](https://github.com/why2001x/minio/tree/7aac2a2c5b7c882e68c1ce017d8256be2feea27f). The original [`ObjectLayer`](https://github.com/why2001x/minio/blob/7aac2a2c5b7c882e68c1ce017d8256be2feea27f/cmd/object-api-interface.go#L246) mixed S3 operations with server shutdown, health, usage, locks, and healing. Bucket metadata, policy, and identity lookups also used server state outside that interface. Removing the disk driver alone would still have left startup and handlers dependent on that state.

## Following a request

1. [`main.go`](../main.go) reads explicit options and starts one HTTP listener. [`NewHandler`](../cmd/api-router.go) registers path-style and virtual-hosted S3 routes and supplies [`UnimplementedObjectLayer`](../cmd/storage-todo.go).
2. [Request preparation](../cmd/generic-handlers.go) decodes S3 names once and checks bucket names, keys, and header limits. It preserves literal plus signs, repeated slashes, and dot components. The [authenticator](../cmd/auth-handler.go) checks header and presigned V2/V4 requests, including signed streaming initialization. Browser POST checks its signed form separately.
3. Each handler parses the request and calls the [S3-only interface](../cmd/object-api-interface.go). A request can need more than one operation. A conditional write, for example, may require a metadata lookup first. Each call stops at the first unresolved storage dependency.
4. [Error mapping](../cmd/api-errors.go) and [response encoding](../cmd/api-response.go) produce S3 status codes, headers, and XML. The default error is `ErrNotImplemented` at the storage boundary. HEAD uses `X-Minio-Error-Code` and an empty body. Unknown storage errors become a generic internal error.

## Where storage would be needed

The 24 methods below each have one searchable `TODO(storage)` in [`cmd/storage-todo.go`](../cmd/storage-todo.go). The methods carry S3 concepts. Keys are opaque strings, version IDs are client-visible identifiers, and no method accepts a filesystem path, disk index, pool, or node.

| Retained handler | What the protocol layer does | Storage calls |
| --- | --- | --- |
| [Buckets](../cmd/bucket-handlers.go) | Parse location and lock settings. Format bucket lists, location, and HEAD results. | `MakeBucket`, `GetBucketInfo`, `ListBuckets`, `DeleteBucket` |
| [Listings](../cmd/bucket-listobjects-handlers.go) | Validate maximum counts, markers, encodings and continuation tokens. Encode V1, V2 and version listings. | `ListObjects`, `ListObjectsV2`, `ListObjectVersions` |
| [Object reads and attributes](../cmd/object-handlers.go) | Parse ranges, versions and part numbers. Apply conditional headers and format metadata. | `GetObjectInfo`, `GetObjectNInfo` |
| [Object writes and copies](../cmd/object-handlers.go), [browser POST](../cmd/postpolicy-handlers.go) | Parse metadata, tags, checksums, encryption headers, copy source and policy conditions. | `PutObject`, `CopyObject` |
| [Single](../cmd/object-handlers.go) and [batch deletion](../cmd/bucket-handlers.go) | Parse version selection, governance bypass and the bounded multi-delete document. Distinguish whole-request errors from per-key errors. | `DeleteObject`, `DeleteObjects` |
| [Restore](../cmd/object-restore.go) and [S3 Select](../cmd/object-select.go) | Validate restore parameters or parse the SQL and serialization formats. Select needs object metadata before opening its input stream. | `RestoreObject`, plus the two read methods above |
| [Multipart uploads](../cmd/object-multipart-handlers.go) and [upload listings](../cmd/bucket-handlers.go) | Parse upload IDs, part numbers, copy ranges, listings and strictly ordered completion manifests. | `ListMultipartUploads`, `NewMultipartUpload`, `CopyObjectPart`, `PutObjectPart`, `ListObjectParts`, `AbortMultipartUpload`, `CompleteMultipartUpload` |
| [Bucket and object settings](../cmd/subresource-handlers.go) | Route by bucket, key, version and query name. Validate policy JSON, S3 XML or canned ACLs. | `GetConfig`, `PutConfig`, `DeleteConfig` |

## What remains out of scope

- The original [server startup](https://github.com/why2001x/minio/blob/7aac2a2c5b7c882e68c1ce017d8256be2feea27f/cmd/server-main.go#L1199), [erasure pools](https://github.com/why2001x/minio/blob/7aac2a2c5b7c882e68c1ce017d8256be2feea27f/cmd/erasure-server-pool.go#L52), [drive API](https://github.com/why2001x/minio/blob/7aac2a2c5b7c882e68c1ce017d8256be2feea27f/cmd/storage-interface.go#L29), and [XL disk implementation](https://github.com/why2001x/minio/blob/7aac2a2c5b7c882e68c1ce017d8256be2feea27f/cmd/xl-storage.go#L98) have been removed. So have on-disk formats, drive discovery, parity and quorum, healing, rebalancing, peer RPCs and distributed locking.
- There is no persistent IAM or bucket metadata database, key management, data encryption, lifecycle worker, replication service, event delivery, console, admin API, or cluster deployment tooling. Configuration parsers in [`internal/bucket`](../internal/bucket) and [`internal/event`](../internal/event) only handle protocol documents. Some inherited parsers support MinIO extensions. Some legacy settings such as CORS and website configuration check only the XML envelope.
- A successful read or write is impossible with the shipped handler. It has no local, in-memory, or remote object store. Unsupported S3 subresources can also return 501 without calling storage. Full S3 conformance and authorization are outside the scope of this extraction.

## Stream ownership and future integration

[Request readers](../cmd/handler-utils.go) buffer only bounded control documents. PUT and UploadPart pass an `io.Reader`. Browser POST uses `MultipartReader` and passes the file part as a stream of unknown size. Reading multipart fields can buffer a small prefix of that part. The handler never calls `ParseMultipartForm` and never creates a staging file.

A future writer must read through EOF before accepting an upload. Digest, decoded-length and chunk-signature errors can arrive at the end. A writer must also enforce conditional changes atomically. Readers return a closeable stream for the requested range plus the full object metadata. The handler closes that stream. Existing bucket state, retention rules, part existence and actual ETags can only be checked by a storage implementation.

The protocol tests use fixed responses and readers that discard or reject bytes. These live only in `*_test.go`. To inspect coverage of the default stubs run

```sh
go test -run '^TestProtocolStorageTODO$' -coverprofile=cover.out ./cmd
go tool cover -func=cover.out | grep storage-todo.go
```
