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
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/hash"
	xhttp "github.com/minio/minio/internal/http"
)

// supportedHeadGetReqParams - supported request parameters for GET and HEAD presigned request.
var supportedHeadGetReqParams = map[string]string{
	"response-expires":             xhttp.Expires,
	"response-content-type":        xhttp.ContentType,
	"response-cache-control":       xhttp.CacheControl,
	"response-content-encoding":    xhttp.ContentEncoding,
	"response-content-language":    xhttp.ContentLanguage,
	"response-content-disposition": xhttp.ContentDisposition,
}

// setHeadGetRespHeaders - set any requested parameters as response headers.
func setHeadGetRespHeaders(w http.ResponseWriter, reqParams url.Values) {
	for k, v := range reqParams {
		if header, ok := supportedHeadGetReqParams[strings.ToLower(k)]; ok {
			w.Header()[header] = []string{strings.Join(v, ",")}
		}
	}
}

func (api objectAPIHandlers) GetObjectHandler(w http.ResponseWriter, r *http.Request) {
	api.readObject(w, r, false)
}

func (api objectAPIHandlers) HeadObjectHandler(w http.ResponseWriter, r *http.Request) {
	api.readObject(w, r, true)
}

func (api objectAPIHandlers) readObject(w http.ResponseWriter, r *http.Request, head bool) {
	ctx := r.Context()
	name := requestFrom(ctx)
	opts, err := getOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	var rs *HTTPRangeSpec
	if value := r.Header.Get(xhttp.Range); value != "" {
		if opts.PartNumber > 0 {
			writeRequestError(w, r, ErrInvalidRangePartNumber)
			return
		}
		rs, err = parseRequestRangeSpec(value)
		if err != nil {
			writeRequestError(w, r, ErrInvalidRange)
			return
		}
	}

	var info ObjectInfo
	var data io.ReadCloser
	if head {
		info, err = api.storage.GetObjectInfo(ctx, name.BucketName, name.ObjectName, opts)
	} else {
		data, info, err = api.storage.GetObjectNInfo(ctx, name.BucketName, name.ObjectName, rs, opts)
	}
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if !head {
		if data == nil {
			writeRequestError(w, r, ErrInternalError)
			return
		}
		defer data.Close()
	}
	if checkPreconditions(ctx, w, r, info, opts) {
		return
	}

	if opts.PartNumber > 0 {
		setPartsCountHeaders(w, info)
		rs, err = rangeForPart(info, opts.PartNumber)
		if err != nil {
			writeRequestError(w, r, err)
			return
		}
	}
	if err := setObjectHeaders(w, info, rs); err != nil {
		writeRequestError(w, r, err)
		return
	}
	if r.Header.Get(xhttp.AmzChecksumMode) == "ENABLED" && rs == nil {
		hash.AddChecksumHeader(w, info.Checksums)
	}
	setHeadGetRespHeaders(w, r.Form)
	status := http.StatusOK
	if rs != nil {
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	if !head {
		// Once the response has started a short stream must not get XML appended to it.
		if _, err := io.Copy(w, data); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func rangeForPart(info ObjectInfo, partNumber int) (*HTTPRangeSpec, error) {
	if len(info.Parts) == 0 && partNumber == 1 {
		return nil, nil
	}
	var offset int64
	for _, p := range info.Parts {
		if p.PartNumber == partNumber {
			return &HTTPRangeSpec{Start: offset, End: offset + p.Size - 1}, nil
		}
		offset += p.Size
	}
	return nil, ErrInvalidPartNumber
}

// Check conditions here for S3 error headers and pass them to ObjectLayer
// for an atomic check with the eventual write.
func (api objectAPIHandlers) preconditionFailed(w http.ResponseWriter, r *http.Request, opts ObjectOptions) bool {
	if opts.IfMatch == "" && opts.IfNoneMatch == "" {
		return false
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.GetObjectInfo(ctx, name.BucketName, name.ObjectName, opts)
	if errors.Is(err, ErrNoSuchKey) || (err == nil && info.DeleteMarker) {
		if opts.IfMatch == "" {
			return false
		}
		err = ErrPreconditionFailed
	}
	if err != nil {
		writeRequestError(w, r, err)
		return true
	}
	return checkPreconditionsPUT(ctx, w, r, info)
}

func (api objectAPIHandlers) PutObjectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Form.Has(xhttp.PartNumber) {
		writeRequestError(w, r, ErrInvalidRequest)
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
	if api.preconditionFailed(w, r, opts) {
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.PutObject(ctx, name.BucketName, name.ObjectName, data, data.Size(), opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	setPutObjHeaders(w, info, false)
	writeSuccessResponseHeadersOnly(w)
}

// copySource checks conditions that require source metadata only when
// requested. A plain copy can go straight to the storage boundary.
func (api objectAPIHandlers) copySource(w http.ResponseWriter, r *http.Request, part bool) (CopySource, bool) {
	src, err := parseCopySource(r, part)
	if err != nil {
		writeRequestError(w, r, err)
		return src, false
	}
	if r.ContentLength > 0 {
		writeRequestError(w, r, ErrInvalidRequestBody)
		return src, false
	}
	if src.Range == nil && src.IfModifiedSince == "" && src.IfUnmodifiedSince == "" &&
		src.IfMatch == "" && src.IfNoneMatch == "" {
		return src, true
	}
	ctx := r.Context()
	info, err := api.storage.GetObjectInfo(ctx, src.Bucket, src.Object, ObjectOptions{VersionID: src.VersionID, Encryption: src.Encryption})
	if err != nil {
		writeRequestError(w, r, err)
		return src, false
	}
	if err := checkCopyPartRangeWithSize(src.Range, info.Size); err != nil {
		writeCopyPartErr(ctx, w, err, r.URL)
		return src, false
	}
	if part {
		return src, !checkCopyObjectPartPreconditions(ctx, w, r, info)
	}
	return src, !checkCopyObjectPreconditions(ctx, w, r, info)
}

func (api objectAPIHandlers) CopyObjectHandler(w http.ResponseWriter, r *http.Request) {
	if r.Form.Has(xhttp.PartNumber) {
		writeRequestError(w, r, ErrInvalidRequest)
		return
	}
	opts, err := putOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	src, ok := api.copySource(w, r, false)
	if !ok {
		return
	}
	ctx := r.Context()
	name := requestFrom(ctx)
	info, err := api.storage.CopyObject(ctx, src, name.BucketName, name.ObjectName, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	setPutObjHeaders(w, info, false)
	if src.VersionID != "" {
		w.Header().Set(xhttp.AmzCopySourceVersionID, src.VersionID)
	}
	writeSuccessResponseXML(w, encodeResponse(generateCopyObjectResponse(info.ETag, info.ModTime)))
}

func (api objectAPIHandlers) DeleteObjectHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := requestFrom(ctx)
	opts := ObjectOptions{
		VersionID:        r.Form.Get(xhttp.VersionID),
		IfMatch:          r.Header.Get(xhttp.IfMatch),
		BypassGovernance: objectlock.IsObjectLockGovernanceBypassSet(r.Header),
	}
	info, err := api.storage.DeleteObject(ctx, name.BucketName, name.ObjectName, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	setPutObjHeaders(w, info, true)
	writeSuccessNoContent(w)
}

func (api objectAPIHandlers) GetObjectAttributesHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := requestFrom(ctx)
	opts, err := getOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	attrs := parseObjectAttributes(r.Header)
	if len(attrs) == 0 {
		writeRequestError(w, r, ErrInvalidAttributeName)
		return
	}
	for tag := range attrs {
		switch tag {
		case xhttp.ETag, xhttp.Checksum, xhttp.StorageClass, xhttp.ObjectSize, xhttp.ObjectParts:
		default:
			err := errorCodes.ToAPIErr(ErrInvalidAttributeName)
			header := strings.ToLower(xhttp.AmzObjectAttributes)
			resp := objectAttributesErrorResponse{
				ArgumentName: &header, ArgumentValue: &tag,
				APIErrorResponse: getAPIErrorResponse(ctx, err, r.URL.Path, w.Header().Get(xhttp.AmzRequestID), w.Header().Get(xhttp.AmzRequestHostID)),
			}
			writeResponse(w, err.HTTPStatusCode, encodeResponse(resp), mimeXML)
			return
		}
	}
	maxParts, marker := maxPartsList, 0
	if v := r.Header.Get(xhttp.AmzMaxParts); v != "" {
		maxParts, err = strconv.Atoi(v)
		if err != nil || maxParts <= 0 || maxParts > maxPartsList {
			writeRequestError(w, r, ErrInvalidMaxParts)
			return
		}
	}
	if v := r.Header.Get(xhttp.AmzPartNumberMarker); v != "" {
		marker, err = strconv.Atoi(v)
		if err != nil || marker < 0 {
			writeRequestError(w, r, ErrInvalidPartNumberMarker)
			return
		}
	}
	info, err := api.storage.GetObjectInfo(ctx, name.BucketName, name.ObjectName, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if checkPreconditions(ctx, w, r, info, opts) {
		return
	}
	if info.VersionID != "" {
		w.Header().Set(xhttp.AmzVersionID, info.VersionID)
	}
	w.Header().Set(xhttp.LastModified, info.ModTime.UTC().Format(http.TimeFormat))
	var out getObjectAttributesResponse
	if _, ok := attrs[xhttp.ETag]; ok {
		out.ETag = info.ETag
	}
	if _, ok := attrs[xhttp.ObjectSize]; ok {
		out.ObjectSize = &info.Size
	}
	if _, ok := attrs[xhttp.StorageClass]; ok {
		out.StorageClass = info.StorageClass
	}
	if _, ok := attrs[xhttp.Checksum]; ok && len(info.Checksums) > 0 {
		value := func(k string) string { v, _, _ := strings.Cut(info.Checksums[k], "-"); return v }
		out.Checksum = &objectAttributesChecksum{
			ChecksumCRC32: value("CRC32"), ChecksumCRC32C: value("CRC32C"),
			ChecksumSHA1: value("SHA1"), ChecksumSHA256: value("SHA256"),
			ChecksumCRC64NVME: value("CRC64NVME"), ChecksumType: info.ChecksumType,
		}
	}
	if _, ok := attrs[xhttp.ObjectParts]; ok {
		parts := &objectAttributesParts{MaxParts: maxParts, PartNumberMarker: marker, PartsCount: len(info.Parts)}
		for _, p := range info.Parts {
			if p.PartNumber <= marker {
				continue
			}
			if len(parts.Parts) == maxParts {
				parts.IsTruncated = true
				break
			}
			parts.NextPartNumberMarker = p.PartNumber
			parts.Parts = append(parts.Parts, &objectAttributesPart{
				PartNumber: p.PartNumber, Size: p.Size,
				ChecksumSHA1: p.ChecksumSHA1, ChecksumSHA256: p.ChecksumSHA256,
				ChecksumCRC32: p.ChecksumCRC32, ChecksumCRC32C: p.ChecksumCRC32C, ChecksumCRC64NVME: p.ChecksumCRC64NVME,
			})
		}
		out.ObjectParts = parts
	}
	writeSuccessResponseXML(w, encodeResponse(out))
}
