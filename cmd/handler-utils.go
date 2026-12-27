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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/minio/minio/internal/etag"
	"github.com/minio/minio/internal/hash"

	xhttp "github.com/minio/minio/internal/http"
)

const (
	copyDirective    = "COPY"
	replaceDirective = "REPLACE"
)

// The region may be empty to accept the client's signing region.
func parseLocationConstraint(r *http.Request, region string) (string, APIErrorCode) {
	var config createBucketLocationConfiguration
	data, err := readDocument(r, 1<<16)
	if err != nil {
		return "", toAPIErrorCode(err)
	}
	if len(data) != 0 && decodeXML(data, &config) != nil {
		return "", ErrMalformedXML
	}
	if config.Location == "" {
		return region, ErrNone
	}
	if region != "" && config.Location != region {
		return "", ErrInvalidRegion
	}
	return config.Location, ErrNone
}

// Supported headers that needs to be extracted.
var supportedHeaders = []string{
	"content-type",
	"cache-control",
	"content-language",
	"content-encoding",
	"content-disposition",
	"x-amz-storage-class",
	xhttp.AmzStorageClass,
	xhttp.AmzObjectTagging,
	"expires",
	xhttp.AmzObjectLockMode,
	xhttp.AmzObjectLockRetainUntilDate,
	xhttp.AmzObjectLockLegalHold,
	xhttp.AmzACL,
}

// isDirectiveValid - check if tagging-directive is valid.
func isDirectiveValid(v string) bool {
	// Check if set metadata-directive is valid.
	return isDirectiveCopy(v) || isDirectiveReplace(v)
}

// Check if the directive COPY is requested.
func isDirectiveCopy(value string) bool {
	// By default if directive is not set we
	// treat it as 'COPY' this function returns true.
	return value == copyDirective || value == ""
}

// Check if the directive REPLACE is requested.
func isDirectiveReplace(value string) bool {
	return value == replaceDirective
}

// userMetadataKeyPrefixes contains the prefixes of used-defined metadata keys.
// All values stored with a key starting with one of the following prefixes
// must be extracted from the header.
var userMetadataKeyPrefixes = []string{
	"x-amz-meta-",
	"x-minio-meta-",
}

// extractMetadataFromReq extracts metadata from HTTP header and HTTP queryString.
func extractMetadataFromReq(ctx context.Context, r *http.Request) (metadata map[string]string, err error) {
	return extractMetadata(ctx, textproto.MIMEHeader(r.Form), textproto.MIMEHeader(r.Header))
}

func extractMetadata(ctx context.Context, mimesHeader ...textproto.MIMEHeader) (metadata map[string]string, err error) {
	metadata = make(map[string]string)

	for _, hdr := range mimesHeader {
		// Extract all query values.
		err = extractMetadataFromMime(ctx, hdr, metadata)
		if err != nil {
			return nil, err
		}
	}

	// Set content-type to default value if it is not set.
	if _, ok := metadata[strings.ToLower(xhttp.ContentType)]; !ok {
		metadata[strings.ToLower(xhttp.ContentType)] = "binary/octet-stream"
	}

	// https://github.com/google/security-research/security/advisories/GHSA-76wf-9vgp-pj7w
	for k := range metadata {
		if equals(k, xhttp.AmzMetaUnencryptedContentLength, xhttp.AmzMetaUnencryptedContentMD5) {
			delete(metadata, k)
		}
	}

	if contentEncoding, ok := metadata[strings.ToLower(xhttp.ContentEncoding)]; ok {
		contentEncoding = trimAwsChunkedContentEncoding(contentEncoding)
		if contentEncoding != "" {
			// Make sure to trim and save the content-encoding
			// parameter for a streaming signature which is set
			// to a custom value for example: "aws-chunked,gzip".
			metadata[strings.ToLower(xhttp.ContentEncoding)] = contentEncoding
		} else {
			// Trimmed content encoding is empty when the header
			// value is set to "aws-chunked" only.

			// Make sure to delete the content-encoding parameter
			// for a streaming signature which is set to value
			// for example: "aws-chunked"
			delete(metadata, strings.ToLower(xhttp.ContentEncoding))
		}
	}

	// Success.
	return metadata, nil
}

// extractMetadata extracts metadata from map values.
func extractMetadataFromMime(ctx context.Context, v textproto.MIMEHeader, m map[string]string) error {
	if v == nil {

		return ErrInvalidArgument
	}

	nv := make(textproto.MIMEHeader, len(v))
	for k, kv := range v {
		// Canonicalize all headers, to remove any duplicates.
		nv[http.CanonicalHeaderKey(k)] = kv
	}

	// Save all supported headers.
	for _, supportedHeader := range supportedHeaders {
		value, ok := nv[http.CanonicalHeaderKey(supportedHeader)]
		if ok {
			m[supportedHeader] = strings.Join(value, ",")
		}
	}

	for key := range v {
		for _, prefix := range userMetadataKeyPrefixes {
			if !stringsHasPrefixFold(key, prefix) {
				continue
			}
			value, ok := nv[http.CanonicalHeaderKey(key)]
			if ok {
				m[key] = strings.Join(value, ",")
				break
			}
		}
	}
	return nil
}

func trimAwsChunkedContentEncoding(contentEnc string) (trimmedContentEnc string) {
	if contentEnc == "" {
		return contentEnc
	}
	var newEncs []string
	for enc := range strings.SplitSeq(contentEnc, ",") {
		if !strings.EqualFold(strings.TrimSpace(enc), streamingContentEncoding) {
			newEncs = append(newEncs, enc)
		}
	}
	return strings.Join(newEncs, ",")
}

func requestHostname(r *http.Request) string {
	return (&url.URL{Host: r.Host}).Hostname()
}

// getResource builds the canonical resource used by Signature V2. Object
// keys are opaque strings, so do not normalize slashes or dot components.
func getResource(path, host string, domains []string) (string, error) {
	name := strings.ToLower((&url.URL{Host: host}).Hostname())
	for _, domain := range domains {
		if bucket, ok := strings.CutSuffix(name, "."+domain); ok && bucket != "" {
			return "/" + bucket + path, nil
		}
	}
	return path, nil
}

// decodeXML also rejects a second document or non-whitespace after the root.
func decodeXML(data []byte, out any) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	if err := d.Decode(out); err != nil {
		return ErrMalformedXML
	}
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrMalformedXML
		}
		switch token := t.(type) {
		case xml.Comment, xml.ProcInst:
		case xml.CharData:
			if len(bytes.TrimSpace(token)) != 0 {
				return ErrMalformedXML
			}
		default:
			return ErrMalformedXML
		}
	}
}

// readDocument buffers only bounded S3 control documents. Object bodies are
// always streamed. Reading through EOF verifies any supplied payload digest.
func readDocument(r *http.Request, limit int64) ([]byte, error) {
	if r.ContentLength > limit {
		return nil, ErrEntityTooLarge
	}
	reader, err := payloadReader(r, r.ContentLength, !r.Form.Has(xhttp.UploadID))
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrEntityTooLarge
	}
	if r.ContentLength >= 0 && int64(len(data)) != r.ContentLength {
		return nil, ErrIncompleteBody
	}
	return data, nil
}

func payloadReader(r *http.Request, size int64, verifyChecksum bool) (*hash.Reader, error) {
	digest, err := etag.FromContentMD5(r.Header)
	if err != nil {
		return nil, ErrInvalidDigest
	}
	var sha string
	if !skipContentSha256Cksum(r) && !isRequestSignStreamingV4(r) && !isRequestSignStreamingTrailerV4(r) {
		sha = getContentSha256Cksum(r, serviceS3)
		if len(sha) != sha256.Size*2 {
			return nil, ErrContentSHA256Mismatch
		}
	}
	body := r.Body
	if body == nil {
		body = http.NoBody
	}
	reader, err := hash.NewReader(r.Context(), body, size, digest.String(), sha, size)
	if err != nil {
		return nil, err
	}
	if verifyChecksum {
		if err := reader.AddChecksum(r); err != nil {
			return nil, err
		}
	}
	return reader, nil
}
