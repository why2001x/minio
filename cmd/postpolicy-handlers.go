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
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"

	xhttp "github.com/minio/minio/internal/http"
	"golang.org/x/net/http/httpguts"
)

// readPostForm reads fields preceding the file. S3 requires file to be last.
// Never call ParseMultipartForm or ReadForm, which can spool uploads to disk.
func readPostForm(r *http.Request) (http.Header, io.Reader, error) {
	parts, err := r.MultipartReader()
	if err != nil {
		return nil, nil, ErrMalformedPOSTRequest
	}
	fields := make(http.Header)
	remaining := int64(1 << 20)
	for len(fields) < 1000 {
		part, err := parts.NextRawPart()
		if err == io.EOF {
			return nil, nil, ErrPOSTFileRequired
		}
		if err != nil {
			return nil, nil, ErrMalformedPOSTRequest
		}
		name := http.CanonicalHeaderKey(part.FormName())
		if !httpguts.ValidHeaderFieldName(name) || fields[name] != nil {
			return nil, nil, ErrMalformedPOSTRequest
		}
		if name == "File" {
			key := strings.ReplaceAll(fields.Get("Key"), "${filename}", part.FileName())
			if key == "" || !IsValidObjectPrefix(key) {
				return nil, nil, ErrMalformedPOSTRequest
			}
			if len(key) > 1024 {
				return nil, nil, ErrKeyTooLongError
			}
			fields.Set("Key", key)
			bucket := requestFrom(r.Context()).BucketName
			if fields["Bucket"] != nil && fields.Get("Bucket") != bucket {
				return nil, nil, ErrAccessDenied
			}
			fields.Set("Bucket", bucket)
			return fields, part, nil
		}
		remaining -= int64(len(name))
		if remaining < 0 {
			return nil, nil, ErrMalformedPOSTRequest
		}
		value, err := io.ReadAll(io.LimitReader(part, remaining+1))
		remaining -= int64(len(value))
		if err != nil || remaining < 0 || !httpguts.ValidHeaderFieldValue(string(value)) {
			return nil, nil, ErrMalformedPOSTRequest
		}
		fields.Set(name, string(value))
	}
	return nil, nil, ErrMalformedPOSTRequest
}

// PostPolicyBucketHandler keeps browser form authentication separate from
// header and query signatures. Only the file stream reaches PutObject.
func (api objectAPIHandlers) PostPolicyBucketHandler(w http.ResponseWriter, r *http.Request) {
	form, file, err := readPostForm(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if form.Get("Policy") == "" {
		writeRequestError(w, r, ErrAccessDenied)
		return
	}
	if _, code := api.doesPolicySignatureMatch(form); code != ErrNone {
		writeRequestError(w, r, code)
		return
	}
	policyJSON, err := base64.StdEncoding.DecodeString(form.Get("Policy"))
	if err != nil {
		writeRequestError(w, r, ErrInvalidPolicyDocument)
		return
	}
	policy, err := parsePostPolicyForm(bytes.NewReader(policyJSON))
	if err != nil {
		writeRequestError(w, r, ErrPostPolicyConditionInvalidFormat)
		return
	}
	if err := checkPostPolicy(form, policy); err != nil {
		writeRequestError(w, r, ErrAccessDenied)
		return
	}
	var redirect *url.URL
	if target := form.Get("success_action_redirect"); target != "" {
		redirect, err = url.Parse(target)
		if err != nil || redirect.Host == "" || (redirect.Scheme != "https" && redirect.Scheme != "http") {
			writeRequestError(w, r, ErrMalformedPOSTRequest)
			return
		}
	}
	upload := r.Clone(r.Context())
	upload.Header, upload.Form, upload.Body = form, make(url.Values), io.NopCloser(file)
	if form.Get(xhttp.AmzTrailer) != "" {
		writeRequestError(w, r, ErrMalformedPOSTRequest)
		return
	}
	opts, err := putOpts(upload)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	data, err := payloadReader(upload, -1, true)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	data.SetExpectedMax(globalMaxObjectSize)
	if limits := policy.Conditions.ContentLengthRange; limits.Valid {
		if limits.Min < 0 || limits.Max < limits.Min {
			writeRequestError(w, r, ErrInvalidPolicyDocument)
			return
		}
		data.SetExpectedMin(limits.Min)
		data.SetExpectedMax(min(globalMaxObjectSize, limits.Max))
	}
	bucket, key := form.Get("Bucket"), form.Get("Key")
	info, err := api.storage.PutObject(r.Context(), bucket, key, data, -1, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	setPutObjHeaders(w, info, false)
	etag := `"` + info.ETag + `"`
	if redirect != nil {
		q := redirect.Query()
		q.Set("bucket", bucket)
		q.Set("key", key)
		q.Set("etag", etag)
		redirect.RawQuery = q.Encode()
		writeRedirectSeeOther(w, redirect.String())
		return
	}
	switch form.Get("success_action_status") {
	case "201":
		location := getObjectLocation(r, api.domains, bucket, key)
		writeResponse(w, http.StatusCreated, encodeResponse(PostResponse{Bucket: bucket, Key: key, ETag: etag, Location: location}), mimeXML)
	case "200":
		writeSuccessResponseHeadersOnly(w)
	default:
		writeSuccessNoContent(w)
	}
}
