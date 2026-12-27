// Copyright (c) 2015-2022 MinIO, Inc.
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

	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
)

func (api objectAPIHandlers) GetBucketLocationHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	info, err := api.storage.GetBucketInfo(ctx, requestFrom(ctx).BucketName)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	location := info.Location
	if location == "us-east-1" {
		location = ""
	}
	writeSuccessResponseXML(w, encodeResponse(LocationResponse{Location: location}))
}

func (api objectAPIHandlers) ListBucketsHandler(w http.ResponseWriter, r *http.Request) {
	buckets, err := api.storage.ListBuckets(r.Context())
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	writeSuccessResponseXML(w, encodeResponse(generateListBucketsResponse(buckets)))
}

func (api objectAPIHandlers) PutBucketHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket := requestFrom(ctx).BucketName
	objectLockEnabled := false
	if vs := r.Header.Get(xhttp.AmzObjectLockEnabled); len(vs) > 0 {
		v := strings.ToLower(vs)
		switch v {
		case "true", "false":
			objectLockEnabled = v == "true"
		default:
			writeErrorResponse(ctx, w, errorCodes.ToAPIErr(ErrInvalidRequest), r.URL)
			return
		}
	}

	location, code := parseLocationConstraint(r, api.region)
	if code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	if err := api.storage.MakeBucket(ctx, bucket, location, objectLockEnabled); err != nil {
		writeRequestError(w, r, err)
		return
	}
	w.Header().Set(xhttp.Location, "/"+bucket)
	writeSuccessResponseHeadersOnly(w)
}

func (api objectAPIHandlers) HeadBucketHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	info, err := api.storage.GetBucketInfo(ctx, requestFrom(ctx).BucketName)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if info.Location != "" {
		w.Header().Set(xhttp.AmzBucketRegion, info.Location)
	}
	writeSuccessResponseHeadersOnly(w)
}

func (api objectAPIHandlers) DeleteBucketHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := api.storage.DeleteBucket(ctx, requestFrom(ctx).BucketName); err != nil {
		writeRequestError(w, r, err)
		return
	}
	writeSuccessNoContent(w)
}

func (api objectAPIHandlers) ListMultipartUploadsHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket := requestFrom(ctx).BucketName
	prefix, keyMarker, uploadIDMarker, delimiter, maxUploads, encodingType, code := getBucketMultipartResources(r.Form)
	if code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	if maxUploads < 0 || maxUploads > 1<<31-1 {
		writeRequestError(w, r, ErrInvalidMaxUploads)
		return
	}
	if code := validateListObjectsArgs(prefix, encodingType, 0); code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	result, err := api.storage.ListMultipartUploads(ctx, bucket, prefix, keyMarker, uploadIDMarker, delimiter, maxUploads)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	writeSuccessResponseXML(w, encodeResponse(generateListMultipartUploadsResponse(bucket, result, encodingType)))
}

// DeleteMultipleObjectsHandler validates the entire Delete document before
// submitting it. A failure of the batch is distinct from per-key failures.
func (api objectAPIHandlers) DeleteMultipleObjectsHandler(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength <= 0 {
		writeRequestError(w, r, ErrMissingContentLength)
		return
	}
	if r.Header.Get(xhttp.ContentMD5) == "" {
		checksum, err := hash.GetContentChecksum(r.Header)
		if err != nil {
			writeRequestError(w, r, err)
			return
		}
		if checksum == nil {
			writeRequestError(w, r, ErrMissingContentMD5)
			return
		}
	}
	data, err := readDocument(r, 8<<20)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	var request DeleteObjectsRequest
	if decodeXML(data, &request) != nil || len(request.Objects) == 0 || len(request.Objects) > maxDeleteList {
		writeRequestError(w, r, ErrMalformedXML)
		return
	}
	for _, obj := range request.Objects {
		if obj.ObjectName == "" || !IsValidObjectPrefix(obj.ObjectName) || len(obj.ObjectName) > 1024 {
			writeRequestError(w, r, ErrInvalidObjectName)
			return
		}
	}
	ctx := r.Context()
	opts := ObjectOptions{BypassGovernance: strings.EqualFold(r.Header.Get(xhttp.AmzObjectLockBypassGovernance), "true")}
	deleted, errs, err := api.storage.DeleteObjects(ctx, requestFrom(ctx).BucketName, request.Objects, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	writeSuccessResponseXML(w, encodeResponse(generateMultiDeleteResponse(request.Quiet, deleted, errs)))
}
