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
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/minio/minio-go/v7/pkg/s3utils"
	"github.com/minio/minio/internal/amztime"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/mux"
)

const (
	SlashSeparator                 = "/"
	globalMinioDefaultRegion       = ""
	globalMinioDefaultStorageClass = "STANDARD"
	globalMinioDefaultOwnerID      = "02d6176db174dc93cb1b899f7c6078f08654445fe8cf1b6ce98d8855f66bdbf4"
	globalMaxSkewTime              = 15 * time.Minute
	globalMaxObjectSize            = 5 << 40
	nullVersionID                  = "null"
	httpScheme                     = "http"
	httpsScheme                    = "https"
	maxHeaderSize                  = 8 << 10
	maxUserDataSize                = 2 << 10
	ReservedMetadataPrefixLower    = "x-minio-internal-"
)

func UTCNow() time.Time { return time.Now().UTC() }

type requestInfo struct {
	BucketName, ObjectName, Region string
	Head                           bool
}

type requestKey struct{}

func requestFrom(ctx context.Context) requestInfo {
	info, _ := ctx.Value(requestKey{}).(requestInfo)
	return info
}

// isHTTPHeaderSizeTooLarge returns true if the provided
// header is larger than 8 KB or the user-defined metadata
// is larger than 2 KB.
func isHTTPHeaderSizeTooLarge(header http.Header) bool {
	var size, usersize int
	for key, values := range header {
		length := 0
		for _, value := range values {
			length += len(key) + len(value)
		}
		size += length
		for _, prefix := range userMetadataKeyPrefixes {
			if stringsHasPrefixFold(key, prefix) {
				usersize += length
				break
			}
		}
		if usersize > maxUserDataSize || size > maxHeaderSize {
			return true
		}
	}
	return false
}

var amzDateHeaders = []string{
	// Do not change this order, x-amz-date value should be
	// validated first.
	"x-amz-date",
	"date",
}

// parseAmzDateHeader - parses supported amz date headers, in
// supported amz date formats.
func parseAmzDateHeader(req *http.Request) (time.Time, APIErrorCode) {
	for _, amzDateHeader := range amzDateHeaders {
		amzDateStr := req.Header.Get(amzDateHeader)
		if amzDateStr != "" {
			t, err := amztime.Parse(amzDateStr)
			if err != nil {
				return time.Time{}, ErrMalformedDate
			}
			return t, ErrNone
		}
	}
	// Date header missing.
	return time.Time{}, ErrMissingDateHeader
}

// Check if client is sending a malicious request.
func hasMultipleAuth(r *http.Request) bool {
	authTypeCount := 0
	for _, hasValidAuth := range []func(*http.Request) bool{
		isRequestSignatureV2, isRequestPresignedSignatureV2,
		isRequestSignatureV4, isRequestPresignedSignatureV4,
		isRequestPostPolicySignatureV4,
	} {
		if hasValidAuth(r) {
			authTypeCount++
		}
	}
	return authTypeCount > 1
}

// The mux matches escaped paths. Unescape each component exactly once and
// preserve repeated slashes, plus signs and other legal characters in S3 keys.
func (api objectAPIHandlers) prepare(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w = &trackingResponseWriter{ResponseWriter: w}
		vars := mux.Vars(r)
		bucket, berr := url.PathUnescape(vars["bucket"])
		object, oerr := url.PathUnescape(vars["object"])
		info := requestInfo{BucketName: bucket, ObjectName: object, Region: api.region, Head: r.Method == http.MethodHead}
		r = r.WithContext(context.WithValue(r.Context(), requestKey{}, info))
		w.Header().Set(xhttp.AmzRequestID, mustGetRequestID(UTCNow()))
		if api.region != "" {
			w.Header().Set(xhttp.AmzBucketRegion, api.region)
		}
		setCommonHeaders(w)
		var err error
		r.Form, err = url.ParseQuery(r.URL.RawQuery)
		switch {
		case err != nil:
			writeRequestError(w, r, ErrInvalidQueryParams)
		case berr != nil || oerr != nil:
			writeRequestError(w, r, ErrInvalidResourceName)
		case bucket != "" && s3utils.CheckValidBucketNameStrict(bucket) != nil:
			writeRequestError(w, r, ErrInvalidBucketName)
		case len(object) > 1024:
			writeRequestError(w, r, ErrKeyTooLongError)
		case !IsValidObjectPrefix(object):
			writeRequestError(w, r, ErrInvalidObjectName)
		case isHTTPHeaderSizeTooLarge(r.Header):
			writeRequestError(w, r, ErrMetadataTooLarge)
		default:
			for k := range r.Header {
				if stringsHasPrefixFold(k, ReservedMetadataPrefixLower) {
					writeRequestError(w, r, ErrUnsupportedMetadata)
					return
				}
			}
			if isRequestPostPolicySignatureV4(r) && (object != "" || bucket == "" || r.Form.Has("delete")) {
				writeRequestError(w, r, ErrInvalidRequest)
				return
			}
			if code := api.authenticate(r); code != ErrNone {
				writeRequestError(w, r, code)
				return
			}
			next.ServeHTTP(w, r)
		}
	})
}

func IsValidObjectPrefix(key string) bool {
	return utf8.ValidString(key) && !strings.ContainsRune(key, 0)
}
