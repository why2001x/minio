// Copyright (c) 2015-2023 MinIO, Inc.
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
	"strconv"
	"strings"

	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
)

func (api objectAPIHandlers) NewMultipartUploadHandler(w http.ResponseWriter, r *http.Request) {
	opts, err := putOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	result, err := api.storage.NewMultipartUpload(ctx, name.BucketName, name.ObjectName, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if result.ChecksumAlgo != "" {
		w.Header().Set(xhttp.AmzChecksumAlgo, result.ChecksumAlgo)
	}
	if result.ChecksumType != "" {
		w.Header().Set(xhttp.AmzChecksumType, result.ChecksumType)
	}
	response := generateInitiateMultipartUploadResponse(name.BucketName, name.ObjectName, result.UploadID)
	writeSuccessResponseXML(w, encodeResponse(response))
}

func uploadPartArgs(r *http.Request) (string, int, error) {
	uploadID := r.Form.Get(xhttp.UploadID)
	if uploadID == "" {
		return "", 0, ErrNoSuchUpload
	}
	part, err := strconv.Atoi(r.Form.Get(xhttp.PartNumber))
	if err != nil || part < 1 {
		return "", 0, ErrInvalidPart
	}
	if part > maxPartsList {
		return "", 0, ErrInvalidMaxParts
	}
	return uploadID, part, nil
}

func (api objectAPIHandlers) CopyObjectPartHandler(w http.ResponseWriter, r *http.Request) {
	uploadID, part, err := uploadPartArgs(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	opts, err := putOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	src, ok := api.copySource(w, r, true)
	if !ok {
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.CopyObjectPart(ctx, src, name.BucketName, name.ObjectName, uploadID, part, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if src.VersionID != "" {
		w.Header().Set(xhttp.AmzCopySourceVersionID, src.VersionID)
	}
	writeSuccessResponseXML(w, encodeResponse(generateCopyObjectPartResponse(info.ETag, info.LastModified)))
}

func (api objectAPIHandlers) PutObjectPartHandler(w http.ResponseWriter, r *http.Request) {
	uploadID, part, err := uploadPartArgs(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	opts, err := putOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	data, err := uploadReader(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.PutObjectPart(ctx, name.BucketName, name.ObjectName, uploadID, part, data, data.Size(), opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	w.Header()[xhttp.ETag] = []string{strconv.Quote(info.ETag)}
	hash.TransferChecksumHeader(w, r)
	writeSuccessResponseHeadersOnly(w)
}

// CompleteMultipartUploadHandler validates the XML manifest. The existence,
// sizes and stored ETags of the parts can only be checked by storage.
func (api objectAPIHandlers) CompleteMultipartUploadHandler(w http.ResponseWriter, r *http.Request) {
	uploadID := r.Form.Get(xhttp.UploadID)
	if uploadID == "" {
		writeRequestError(w, r, ErrNoSuchUpload)
		return
	}
	if r.ContentLength == 0 {
		writeRequestError(w, r, ErrMissingPart)
		return
	}
	if objectlock.IsObjectLockRequested(r.Header) || objectlock.IsObjectLockGovernanceBypassSet(r.Header) {
		writeRequestError(w, r, ErrInvalidRequest)
		return
	}
	data, err := readDocument(r, 8<<20)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	var manifest CompleteMultipartUpload
	if err := decodeXML(data, &manifest); err != nil {
		writeRequestError(w, r, err)
		return
	}
	if len(manifest.Parts) == 0 {
		writeRequestError(w, r, ErrMissingPart)
		return
	}
	if len(manifest.Parts) > maxPartsList {
		writeRequestError(w, r, ErrInvalidMaxParts)
		return
	}
	last := 0
	for i := range manifest.Parts {
		p := &manifest.Parts[i]
		p.ETag = canonicalizeETag(p.ETag)
		if p.PartNumber <= 0 || p.PartNumber > maxPartsList || p.ETag == "" {
			writeRequestError(w, r, ErrInvalidPart)
			return
		}
		if p.PartNumber <= last {
			writeRequestError(w, r, ErrInvalidPartOrder)
			return
		}
		last = p.PartNumber
	}
	opts, err := putOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if api.preconditionFailed(w, r, opts) {
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.CompleteMultipartUpload(ctx, name.BucketName, name.ObjectName, uploadID, manifest.Parts, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	setPutObjHeaders(w, info, false)
	location := getObjectLocation(r, api.domains, name.BucketName, name.ObjectName)
	response := generateCompleteMultipartUploadResponse(name.BucketName, name.ObjectName, location, info)
	writeSuccessResponseXML(w, encodeResponse(response))
}

func (api objectAPIHandlers) AbortMultipartUploadHandler(w http.ResponseWriter, r *http.Request) {
	uploadID := r.Form.Get(xhttp.UploadID)
	if uploadID == "" {
		writeRequestError(w, r, ErrNoSuchUpload)
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	if err := api.storage.AbortMultipartUpload(ctx, name.BucketName, name.ObjectName, uploadID); err != nil {
		writeRequestError(w, r, err)
		return
	}
	writeSuccessNoContent(w)
}

func (api objectAPIHandlers) ListObjectPartsHandler(w http.ResponseWriter, r *http.Request) {
	uploadID, marker, maxParts, encodingType, code := getObjectResources(r.Form)
	if code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	if uploadID == "" {
		writeRequestError(w, r, ErrNoSuchUpload)
		return
	}
	if marker < 0 {
		writeRequestError(w, r, ErrInvalidPartNumberMarker)
		return
	}
	if maxParts < 0 || maxParts > maxPartsList {
		writeRequestError(w, r, ErrInvalidMaxParts)
		return
	}
	if encodingType != "" && !strings.EqualFold(encodingType, "url") {
		writeRequestError(w, r, ErrInvalidEncodingMethod)
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.ListObjectParts(ctx, name.BucketName, name.ObjectName, uploadID, marker, maxParts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	writeSuccessResponseXML(w, encodeResponse(generateListPartsResponse(info, encodingType)))
}
