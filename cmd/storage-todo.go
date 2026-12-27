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

// UnimplementedObjectLayer marks the integration points for future storage.
// Every operation fails explicitly. It never consumes or saves an upload,
// invents an empty listing, or acknowledges a write or deletion.
type UnimplementedObjectLayer struct{}

var _ ObjectLayer = UnimplementedObjectLayer{}

func (UnimplementedObjectLayer) MakeBucket(ctx context.Context, bucket, location string, lockEnabled bool) error {
	// TODO(storage): Create the bucket in the requested region with its lock setting.
	return ErrNotImplemented
}

func (UnimplementedObjectLayer) GetBucketInfo(ctx context.Context, bucket string) (BucketInfo, error) {
	// TODO(storage): Resolve bucket existence, location and creation time.
	return BucketInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) ListBuckets(ctx context.Context) ([]BucketInfo, error) {
	// TODO(storage): Return the buckets visible to the caller.
	return nil, ErrNotImplemented
}

func (UnimplementedObjectLayer) DeleteBucket(ctx context.Context, bucket string) error {
	// TODO(storage): Reject a nonempty bucket and remove an empty one.
	return ErrNotImplemented
}

func (UnimplementedObjectLayer) ListObjects(ctx context.Context, bucket, prefix, marker, delimiter string, maxKeys int) (ListObjectsInfo, error) {
	// TODO(storage): Return keys and common prefixes starting after the marker.
	return ListObjectsInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) ListObjectsV2(ctx context.Context, bucket, prefix, continuationToken, delimiter string, maxKeys int, fetchOwner bool, startAfter string) (ListObjectsV2Info, error) {
	// TODO(storage): Page through keys using an opaque continuation token.
	return ListObjectsV2Info{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) ListObjectVersions(ctx context.Context, bucket, prefix, marker, versionMarker, delimiter string, maxKeys int) (ListObjectVersionsInfo, error) {
	// TODO(storage): Page through versions and delete markers.
	return ListObjectVersionsInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) GetObjectInfo(ctx context.Context, bucket, object string, opts ObjectOptions) (ObjectInfo, error) {
	// TODO(storage): Read metadata for the requested key and version.
	return ObjectInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) GetObjectNInfo(ctx context.Context, bucket, object string, rs *HTTPRangeSpec, opts ObjectOptions) (io.ReadCloser, ObjectInfo, error) {
	// TODO(storage): Return the requested byte range or part and full metadata.
	return nil, ObjectInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) PutObject(ctx context.Context, bucket, object string, data io.Reader, size int64, opts ObjectOptions) (ObjectInfo, error) {
	// TODO(storage): Check conditions atomically and commit only after verified EOF.
	return ObjectInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) CopyObject(ctx context.Context, src CopySource, bucket, object string, opts ObjectOptions) (ObjectInfo, error) {
	// TODO(storage): Apply source conditions and the metadata and tagging directives.
	return ObjectInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) DeleteObject(ctx context.Context, bucket, object string, opts ObjectOptions) (ObjectInfo, error) {
	// TODO(storage): Remove a version or create the appropriate delete marker.
	return ObjectInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) DeleteObjects(ctx context.Context, bucket string, objects []ObjectToDelete, opts ObjectOptions) ([]DeletedObject, []DeleteError, error) {
	// TODO(storage): Return per-key outcomes separately from whole-request failures.
	return nil, nil, ErrNotImplemented
}

func (UnimplementedObjectLayer) RestoreObject(ctx context.Context, bucket, object string, request RestoreObjectRequest, opts ObjectOptions) error {
	// TODO(storage): Check the source and destination and request restoration.
	return ErrNotImplemented
}

func (UnimplementedObjectLayer) ListMultipartUploads(ctx context.Context, bucket, prefix, keyMarker, uploadIDMarker, delimiter string, maxUploads int) (ListMultipartsInfo, error) {
	// TODO(storage): List pending uploads using both markers.
	return ListMultipartsInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) NewMultipartUpload(ctx context.Context, bucket, object string, opts ObjectOptions) (NewMultipartUploadResult, error) {
	// TODO(storage): Begin an upload and return its opaque ID.
	return NewMultipartUploadResult{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) CopyObjectPart(ctx context.Context, src CopySource, bucket, object, uploadID string, partNumber int, opts ObjectOptions) (PartInfo, error) {
	// TODO(storage): Copy the requested source range into this upload part.
	return PartInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) PutObjectPart(ctx context.Context, bucket, object, uploadID string, partNumber int, data io.Reader, size int64, opts ObjectOptions) (PartInfo, error) {
	// TODO(storage): Validate the upload and accept the part only after verified EOF.
	return PartInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) ListObjectParts(ctx context.Context, bucket, object, uploadID string, partNumberMarker, maxParts int) (ListPartsInfo, error) {
	// TODO(storage): Return uploaded parts and pagination markers.
	return ListPartsInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) AbortMultipartUpload(ctx context.Context, bucket, object, uploadID string) error {
	// TODO(storage): Discard the specified pending upload.
	return ErrNotImplemented
}

func (UnimplementedObjectLayer) CompleteMultipartUpload(ctx context.Context, bucket, object, uploadID string, parts []CompletePart, opts ObjectOptions) (ObjectInfo, error) {
	// TODO(storage): Verify the part manifest and publish the completed object atomically.
	return ObjectInfo{}, ErrNotImplemented
}

func (UnimplementedObjectLayer) GetConfig(ctx context.Context, resource Subresource) ([]byte, error) {
	// TODO(storage): Return the requested XML or policy JSON document.
	return nil, ErrNotImplemented
}

func (UnimplementedObjectLayer) PutConfig(ctx context.Context, resource Subresource, document []byte) error {
	// TODO(storage): Check existing state before applying the validated document.
	return ErrNotImplemented
}

func (UnimplementedObjectLayer) DeleteConfig(ctx context.Context, resource Subresource) error {
	// TODO(storage): Remove only the specified bucket or object configuration.
	return ErrNotImplemented
}
