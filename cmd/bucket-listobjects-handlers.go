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
	"strings"
)

// validateListObjectsArgs checks only protocol constraints. A continuation
// token is opaque and must never be interpreted as a node or disk identifier.
func validateListObjectsArgs(prefix, encodingType string, maxKeys int) APIErrorCode {
	if maxKeys < 0 || maxKeys > 1<<31-1 {
		return ErrInvalidMaxKeys
	}
	if encodingType != "" && !strings.EqualFold(encodingType, "url") {
		return ErrInvalidEncodingMethod
	}
	if !IsValidObjectPrefix(prefix) {
		return ErrInvalidObjectName
	}
	return ErrNone
}

// ListObjectVersionsHandler handles GET /{bucket}?versions.
func (api objectAPIHandlers) ListObjectVersionsHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket := requestFrom(ctx).BucketName
	prefix, marker, delimiter, maxKeys, encodingType, versionIDMarker, code := getListBucketObjectVersionsArgs(r.Form)
	if code == ErrNone {
		code = validateListObjectsArgs(prefix, encodingType, maxKeys)
	}
	if code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	result, err := api.storage.ListObjectVersions(ctx, bucket, prefix, marker, versionIDMarker, delimiter, maxKeys)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	response := generateListVersionsResponse(bucket, prefix, marker, versionIDMarker, delimiter, encodingType, maxKeys, result)
	writeSuccessResponseXML(w, encodeResponseList(response))
}

// ListObjectsV2Handler handles GET /{bucket}?list-type=2.
func (api objectAPIHandlers) ListObjectsV2Handler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket := requestFrom(ctx).BucketName
	prefix, token, startAfter, delimiter, fetchOwner, maxKeys, encodingType, code := getListObjectsV2Args(r.Form)
	if code == ErrNone {
		code = validateListObjectsArgs(prefix, encodingType, maxKeys)
	}
	if code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	result, err := api.storage.ListObjectsV2(ctx, bucket, prefix, token, delimiter, maxKeys, fetchOwner, startAfter)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	response := generateListObjectsV2Response(bucket, prefix, token, result.NextContinuationToken, startAfter,
		delimiter, encodingType, fetchOwner, result.IsTruncated, maxKeys, result.Objects, result.Prefixes)
	writeSuccessResponseXML(w, encodeResponseList(response))
}

// ListObjectsV1Handler handles the legacy GET /{bucket} request.
func (api objectAPIHandlers) ListObjectsV1Handler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket := requestFrom(ctx).BucketName
	if r.Form.Has("list-type") {
		writeRequestError(w, r, ErrInvalidArgument)
		return
	}
	prefix, marker, delimiter, maxKeys, encodingType, code := getListObjectsV1Args(r.Form)
	if code == ErrNone {
		code = validateListObjectsArgs(prefix, encodingType, maxKeys)
	}
	if code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	result, err := api.storage.ListObjects(ctx, bucket, prefix, marker, delimiter, maxKeys)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	response := generateListObjectsV1Response(bucket, prefix, marker, delimiter, encodingType, maxKeys, result)
	writeSuccessResponseXML(w, encodeResponseList(response))
}
