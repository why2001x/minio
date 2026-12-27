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
	"bytes"
	"errors"
	"io"
	"net/http"

	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/s3select"
)

// SelectObjectContentHandler validates the SQL and serialization settings
// before asking the object layer for the size and a seekable stream.
func (api objectAPIHandlers) SelectObjectContentHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := requestFrom(ctx)
	if r.Header.Get(xhttp.Range) != "" {
		writeRequestError(w, r, ErrUnsupportedRangeHeader)
		return
	}
	opts, err := getOpts(r)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	data, err := readDocument(r, 1<<20)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	if len(data) == 0 {
		writeRequestError(w, r, ErrEmptyRequestBody)
		return
	}
	if err := decodeXML(data, &struct{}{}); err != nil {
		writeRequestError(w, r, err)
		return
	}
	query, err := s3select.NewS3Select(bytes.NewReader(data))
	if err != nil {
		writeSelectError(w, r, err)
		return
	}
	defer query.Close()
	info, err := api.storage.GetObjectInfo(ctx, name.BucketName, name.ObjectName, opts)
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	dataSource := s3select.NewObjectReadSeekCloser(func(offset int64) (io.ReadCloser, error) {
		rs := &HTTPRangeSpec{Start: offset, End: -1}
		reader, _, err := api.storage.GetObjectNInfo(ctx, name.BucketName, name.ObjectName, rs, opts)
		return reader, err
	}, info.Size)
	if err := query.Open(dataSource); err != nil {
		dataSource.Close()
		writeSelectError(w, r, err)
		return
	}
	query.Evaluate(w)
}

func writeSelectError(w http.ResponseWriter, r *http.Request, err error) {
	var se s3select.SelectError
	if errors.As(err, &se) {
		writeErrorResponse(r.Context(), w, APIError{
			Code: se.ErrorCode(), Description: se.ErrorMessage(), HTTPStatusCode: se.HTTPStatusCode(),
		}, r.URL)
		return
	}
	writeRequestError(w, r, err)
}
