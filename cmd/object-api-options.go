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
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/minio/minio-go/v7/pkg/s3utils"
	"github.com/minio/minio-go/v7/pkg/tags"
	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/crypto"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
)

// Parse only the client-facing SSE fields. Key generation, key lookup and
// encryption at rest belong to the future storage implementation.
func encryptionOptions(r *http.Request, write bool) (opts EncryptionOptions, err error) {
	h := r.Header
	switch {
	case crypto.SSEC.IsRequested(h):
		if crypto.S3.IsRequested(h) || crypto.S3KMS.IsRequested(h) {
			return opts, ErrIncompatibleEncryptionMethod
		}
		if r.TLS == nil {
			return opts, ErrInsecureSSECustomerRequest
		}
		key, err := crypto.SSEC.ParseHTTP(h)
		if err != nil {
			return opts, err
		}
		opts.CustomerKey = &key
		opts.Algorithm = xhttp.AmzEncryptionAES
	case !write && crypto.Requested(h):
		return opts, ErrInvalidEncryptionParameters
	case crypto.S3KMS.IsRequested(h):
		opts.Algorithm = xhttp.AmzEncryptionKMS
		opts.KeyID, opts.Context, err = crypto.S3KMS.ParseHTTP(h)
		if err != nil {
			return opts, ErrInvalidEncryptionMethod
		}
	case crypto.S3.IsRequested(h):
		if err := crypto.S3.ParseHTTP(h); err != nil {
			return opts, err
		}
		opts.Algorithm = xhttp.AmzEncryptionAES
	}
	return opts, nil
}

func getOpts(r *http.Request) (opts ObjectOptions, err error) {
	opts.VersionID = r.Form.Get(xhttp.VersionID)
	if r.Form.Has(xhttp.PartNumber) {
		opts.PartNumber, err = strconv.Atoi(r.Form.Get(xhttp.PartNumber))
		if err != nil || opts.PartNumber < 1 || opts.PartNumber > maxPartsList {
			return opts, ErrInvalidPartNumber
		}
	}
	if mode := r.Header.Get(xhttp.AmzChecksumMode); mode != "" && mode != "ENABLED" {
		return opts, ErrInvalidArgument
	}
	opts.Encryption, err = encryptionOptions(r, false)
	return opts, err
}

func putOpts(r *http.Request) (opts ObjectOptions, err error) {
	h := r.Header
	opts.IfMatch = h.Get(xhttp.IfMatch)
	opts.IfNoneMatch = h.Get(xhttp.IfNoneMatch)
	if h.Get(xhttp.AmzWriteOffsetBytes) != "" {
		return opts, ErrNotImplemented
	}
	switch h.Get(xhttp.AmzStorageClass) {
	case "", "STANDARD", "REDUCED_REDUNDANCY", "STANDARD_IA", "ONEZONE_IA", "INTELLIGENT_TIERING", "GLACIER", "DEEP_ARCHIVE", "GLACIER_IR", "EXPRESS_ONEZONE", "OUTPOSTS", "SNOW", "FSX_OPENZFS":
	default:
		return opts, ErrInvalidStorageClass
	}
	if t := h.Get(xhttp.AmzObjectTagging); t != "" {
		if _, err := tags.ParseObjectTags(t); err != nil {
			return opts, ErrInvalidArgument
		}
	}
	if objectlock.IsObjectLockRetentionRequested(h) {
		if _, _, err := objectlock.ParseObjectLockRetentionHeaders(h); err != nil {
			return opts, err
		}
	}
	if _, err := objectlock.ParseObjectLockLegalHoldHeaders(h); err != nil {
		return opts, err
	}
	if opts.Encryption, err = encryptionOptions(r, true); err != nil {
		return opts, err
	}
	if opts.UserDefined, err = extractMetadataFromReq(r.Context(), r); err != nil {
		return opts, err
	}

	opts.ChecksumType = h.Get(xhttp.AmzChecksumType)
	opts.ChecksumAlgorithm = h.Get(xhttp.AmzChecksumAlgo)
	if opts.ChecksumAlgorithm != "" && hash.NewChecksumHeader(h) == hash.ChecksumInvalid {
		return opts, ErrInvalidChecksum
	}
	cs, err := hash.GetContentChecksum(h)
	if err != nil {
		return opts, err
	}
	if cs != nil {
		opts.Checksums = cs.AsMap()
		opts.ChecksumAlgorithm = cs.Type.String()
	}
	return opts, nil
}

func parseCopySource(r *http.Request, part bool) (src CopySource, err error) {
	h := r.Header
	if !isDirectiveValid(h.Get(xhttp.AmzMetadataDirective)) {
		return src, ErrInvalidMetadataDirective
	}
	if !isDirectiveValid(h.Get(xhttp.AmzTagDirective)) {
		return src, ErrInvalidTagDirective
	}
	src.MetadataDirective = h.Get(xhttp.AmzMetadataDirective)
	src.TaggingDirective = h.Get(xhttp.AmzTagDirective)
	src.IfMatch = h.Get(xhttp.AmzCopySourceIfMatch)
	src.IfNoneMatch = h.Get(xhttp.AmzCopySourceIfNoneMatch)
	src.IfModifiedSince = h.Get(xhttp.AmzCopySourceIfModifiedSince)
	src.IfUnmodifiedSince = h.Get(xhttp.AmzCopySourceIfUnmodifiedSince)
	path, query, _ := strings.Cut(h.Get(xhttp.AmzCopySource), "?")
	path, err = url.PathUnescape(path)
	if err != nil {
		return src, ErrInvalidCopySource
	}
	src.Bucket, src.Object, _ = strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if s3utils.CheckValidBucketNameStrict(src.Bucket) != nil || src.Object == "" || !IsValidObjectPrefix(src.Object) || len(src.Object) > 1024 {
		return src, ErrInvalidCopySource
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return src, ErrInvalidCopySource
	}
	src.VersionID = values.Get(xhttp.VersionID)
	if value := h.Get(xhttp.AmzCopySourceRange); value != "" {
		if !part {
			return src, ErrInvalidCopyPartRange
		}
		src.Range, err = parseCopyPartRangeSpec(value)
		if err != nil {
			return src, ErrInvalidCopyPartRange
		}
	}
	if crypto.SSECopy.IsRequested(h) {
		if r.TLS == nil {
			return src, ErrInsecureSSECustomerRequest
		}
		key, err := crypto.SSECopy.ParseHTTP(h)
		if err != nil {
			return src, err
		}
		src.Encryption = EncryptionOptions{Algorithm: xhttp.AmzEncryptionAES, CustomerKey: &key}
	}
	return src, nil
}

// uploadReader leaves the payload as a stream, even for signed AWS chunks.
// Only a storage implementation should pull object data through this reader.
func uploadReader(r *http.Request) (*hash.Reader, error) {
	size := r.ContentLength
	switch getRequestAuthType(r) {
	case authTypeStreamingSigned, authTypeStreamingSignedTrailer, authTypeStreamingUnsignedTrailer:
		n, err := strconv.ParseInt(r.Header.Get(xhttp.AmzDecodedContentLength), 10, 64)
		if err != nil {
			return nil, ErrMissingContentLength
		}
		size = n
	}
	if size < 0 {
		return nil, ErrMissingContentLength
	}
	if size > globalMaxObjectSize {
		return nil, ErrEntityTooLarge
	}
	return payloadReader(r, size, true)
}

func parseObjectAttributes(h http.Header) map[string]struct{} {
	attributes := make(map[string]struct{})
	for _, headerVal := range h.Values(xhttp.AmzObjectAttributes) {
		for v := range strings.SplitSeq(headerVal, ",") {
			if v = strings.TrimSpace(v); v != "" {
				attributes[v] = struct{}{}
			}
		}
	}
	return attributes
}
