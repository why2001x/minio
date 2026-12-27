// Copyright (c) 2015-2021 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package cmd

import (
	"context"
	"io"
)

// ObjectOptions carries S3 request parameters only. An implementation must
// enforce write conditions atomically, and consume a successful upload to EOF
// so the protocol reader can verify its declared length, digest and trailers.
type ObjectOptions struct {
	VersionID                       string
	PartNumber                      int
	UserDefined                     map[string]string
	IfMatch, IfNoneMatch            string
	BypassGovernance                bool
	ChecksumAlgorithm, ChecksumType string
	Checksums                       map[string]string
	Encryption                      EncryptionOptions
}

// EncryptionOptions contains parsed SSE request parameters. The customer
// key must never be put into object metadata, logs or a response.
type EncryptionOptions struct {
	Algorithm   string
	KeyID       string
	Context     map[string]string
	CustomerKey *[32]byte
}

// CopySource includes the original conditions so a future storage hook can
// recheck them against the source at the instant it performs the copy.
type CopySource struct {
	Bucket, Object, VersionID           string
	Range                               *HTTPRangeSpec
	Encryption                          EncryptionOptions
	MetadataDirective, TaggingDirective string
	IfMatch, IfNoneMatch                string
	IfModifiedSince, IfUnmodifiedSince  string
}

// Subresource identifies a bucket or object configuration. Object is empty
// for bucket requests. Name is the S3 query key, e.g. "tagging" or "policy".
type Subresource struct {
	CannedACL                       string
	Bucket, Object, VersionID, Name string
	BypassGovernance                bool
}

// ObjectLayer contains only the operations the S3 handlers need.
// The default is UnimplementedObjectLayer. No storage is initialized.
type ObjectLayer interface {

	// Buckets and listings
	MakeBucket(ctx context.Context, bucket, location string, lockEnabled bool) error
	GetBucketInfo(ctx context.Context, bucket string) (BucketInfo, error)
	ListBuckets(ctx context.Context) ([]BucketInfo, error)
	DeleteBucket(ctx context.Context, bucket string) error
	ListObjects(ctx context.Context, bucket, prefix, marker, delimiter string, maxKeys int) (ListObjectsInfo, error)
	ListObjectsV2(ctx context.Context, bucket, prefix, continuationToken, delimiter string, maxKeys int, fetchOwner bool, startAfter string) (ListObjectsV2Info, error)
	ListObjectVersions(ctx context.Context, bucket, prefix, marker, versionMarker, delimiter string, maxKeys int) (ListObjectVersionsInfo, error)

	// Objects
	GetObjectInfo(ctx context.Context, bucket, object string, opts ObjectOptions) (ObjectInfo, error)
	// GetObjectNInfo returns the requested range or part, plus full object metadata.
	// The caller closes the reader on success. Return a nil reader on error.
	GetObjectNInfo(ctx context.Context, bucket, object string, rs *HTTPRangeSpec, opts ObjectOptions) (io.ReadCloser, ObjectInfo, error)
	PutObject(ctx context.Context, bucket, object string, data io.Reader, size int64, opts ObjectOptions) (ObjectInfo, error)
	CopyObject(ctx context.Context, src CopySource, bucket, object string, opts ObjectOptions) (ObjectInfo, error)
	DeleteObject(ctx context.Context, bucket, object string, opts ObjectOptions) (ObjectInfo, error)
	DeleteObjects(ctx context.Context, bucket string, objects []ObjectToDelete, opts ObjectOptions) ([]DeletedObject, []DeleteError, error)
	RestoreObject(ctx context.Context, bucket, object string, request RestoreObjectRequest, opts ObjectOptions) error

	// Multipart uploads
	ListMultipartUploads(ctx context.Context, bucket, prefix, keyMarker, uploadIDMarker, delimiter string, maxUploads int) (ListMultipartsInfo, error)
	NewMultipartUpload(ctx context.Context, bucket, object string, opts ObjectOptions) (NewMultipartUploadResult, error)
	CopyObjectPart(ctx context.Context, src CopySource, bucket, object, uploadID string, partNumber int, opts ObjectOptions) (PartInfo, error)
	PutObjectPart(ctx context.Context, bucket, object, uploadID string, partNumber int, data io.Reader, size int64, opts ObjectOptions) (PartInfo, error)
	ListObjectParts(ctx context.Context, bucket, object, uploadID string, partNumberMarker, maxParts int) (ListPartsInfo, error)
	AbortMultipartUpload(ctx context.Context, bucket, object, uploadID string) error
	CompleteMultipartUpload(ctx context.Context, bucket, object, uploadID string, parts []CompletePart, opts ObjectOptions) (ObjectInfo, error)

	// Bucket and object subresources. Documents are S3 XML, except policy JSON.
	GetConfig(ctx context.Context, resource Subresource) ([]byte, error)
	PutConfig(ctx context.Context, resource Subresource, document []byte) error
	DeleteConfig(ctx context.Context, resource Subresource) error
}
