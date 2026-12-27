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
	"encoding/base64"
	"encoding/json"
	"hash"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/signer"
)

// In production the TODO never reads object data. Only this test hook pulls
// bytes through the protocol reader so the digest and size can be checked.
type consumeUpload struct{ UnimplementedObjectLayer }

func (consumeUpload) PutObject(_ context.Context, _, _ string, data io.Reader, _ int64, _ ObjectOptions) (ObjectInfo, error) {
	_, err := io.Copy(io.Discard, data)
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{}, ErrNotImplemented
}

type unexpectedRead struct{ t *testing.T }

func (u unexpectedRead) Read([]byte) (int, error) {
	u.t.Fatal("unexpected read of the upload body")
	return 0, io.EOF
}

func TestProtocolLeavesDataUnread(t *testing.T) {
	h := protocolHandler(t, Options{})
	for _, target := range []string{"/bucket/key", "/bucket/key?uploadId=test&partNumber=1"} {
		r := httptest.NewRequest("PUT", target, unexpectedRead{t})
		r.ContentLength = 1 << 30
		protocolError(t, h, r, 501, "NotImplemented")
	}
	r := httptest.NewRequest("PUT", "/bucket/key", unexpectedRead{t})
	protocolError(t, h, r, 411, "MissingContentLength")
	r.ContentLength = globalMaxObjectSize + 1
	protocolError(t, h, r, 400, "EntityTooLarge")
}

func TestProtocolReadUpload(t *testing.T) {
	h, err := newHandler(Options{}, consumeUpload{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		size          int64
		header, value string
		status        int
		code          string
	}{
		{4, "Content-MD5", contentMD5("text"), 501, "NotImplemented"},
		{4, "Content-MD5", contentMD5("bad"), 400, "BadDigest"},
		{4, "X-Amz-Checksum-Crc32", "AAAAAA==", 400, "XAmzContentChecksumMismatch"},
		{4, "X-Amz-Content-Sha256", strings.Repeat("a", 64), 400, "XAmzContentSHA256Mismatch"},
		{3, "", "", 400, "ExcessData"},
		{5, "", "", 400, "IncompleteBody"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			req := httptest.NewRequest("PUT", "/bucket/key", strings.NewReader("text"))
			req.ContentLength = tc.size
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			protocolError(t, h, req, tc.status, tc.code)
		})
	}
}

type signingHash struct{ hash.Hash }

func (signingHash) Close() {}

func TestProtocolStreamingV4(t *testing.T) {
	h, err := newHandler(signingOptions(), consumeUpload{})
	if err != nil {
		t.Fatal(err)
	}
	const text = "some data from the client"
	for _, corrupt := range []bool{false, true} {
		r := httptest.NewRequest("PUT", "http://s3.example.test/bucket/key", strings.NewReader(text))
		r = signer.StreamingSignV4(r, testAccessKey, testSecretKey, "", testRegion, int64(len(text)), time.Now().UTC(), signingHash{sha256.New()})
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if corrupt {
			i := bytes.Index(wire, []byte(text))
			if i < 0 {
				t.Fatal("missing signed chunk")
			}
			wire[i] ^= 1
		}
		r.Body = io.NopCloser(bytes.NewReader(wire))
		r.RequestURI = r.URL.RequestURI()
		if corrupt {
			protocolError(t, h, r, 403, "SignatureDoesNotMatch")
		} else {
			protocolError(t, h, r, 501, "NotImplemented")
		}
	}
}

func formRequest(t *testing.T, v4 bool, key string, content string, readGuard bool) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	now := time.Now().UTC()
	fields := map[string]string{"key": key}
	conds := []any{map[string]string{"bucket": "bucket"}, []string{"eq", "$key", "files/name.txt"}, []any{"content-length-range", 1, 8}}
	if v4 {
		fields["x-amz-date"] = now.Format(iso8601Format)
		fields["x-amz-credential"] = signer.GetCredential(testAccessKey, testRegion, now, signer.ServiceTypeS3)
		fields["x-amz-algorithm"] = signV4Algorithm
		for _, k := range []string{"x-amz-date", "x-amz-credential", "x-amz-algorithm"} {
			conds = append(conds, map[string]string{k: fields[k]})
		}
	}
	policy, err := json.Marshal(map[string]any{"expiration": now.Add(time.Hour), "conditions": conds})
	if err != nil {
		t.Fatal(err)
	}
	fields["policy"] = base64.StdEncoding.EncodeToString(policy)
	if v4 {
		fields["x-amz-signature"] = signer.PostPresignSignatureV4(fields["policy"], now, testSecretKey, testRegion)
	} else {
		fields["AWSAccessKeyId"] = testAccessKey
		fields["signature"] = signer.PostPresignSignatureV2(fields["policy"], testSecretKey)
	}
	for k, v := range fields {
		if err := writer.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	file, err := writer.CreateFormFile("file", "name.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, content); err != nil {
		t.Fatal(err)
	}
	var body io.Reader = &buf
	if readGuard {
		// Allow multipart's small lookahead buffer. Reading the entire
		// object or using ParseMultipartForm would hit unexpectedRead.
		body = io.MultiReader(&buf, unexpectedRead{t})
	} else if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/bucket", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestProtocolBrowserPOST(t *testing.T) {
	h := protocolHandler(t, signingOptions())
	read, err := newHandler(signingOptions(), consumeUpload{})
	if err != nil {
		t.Fatal(err)
	}
	const key = "files/${filename}"
	for _, v4 := range []bool{false, true} {
		protocolError(t, h, formRequest(t, v4, key, strings.Repeat("x", 8192), true), 501, "NotImplemented")
		protocolError(t, h, formRequest(t, v4, "wrong", "file", false), 403, "AccessDenied")
		protocolError(t, read, formRequest(t, v4, key, "body", false), 501, "NotImplemented")
		protocolError(t, read, formRequest(t, v4, key, "too many bytes", false), 400, "EntityTooLarge")
	}
}

// The SDK includes a bucket form field along with the bucket in the URL.
// Both must agree. A fixed region avoids any endpoint discovery requests.
func TestProtocolSDKPostPolicy(t *testing.T) {
	client, err := minio.New("s3.example.test", &minio.Options{
		Creds:  credentials.NewStaticV4(testAccessKey, testSecretKey, ""),
		Region: testRegion, BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	policy := minio.NewPostPolicy()
	if err := policy.SetBucket("bucket"); err != nil {
		t.Fatal(err)
	}
	if err := policy.SetKey("name.txt"); err != nil {
		t.Fatal(err)
	}
	if err := policy.SetExpires(time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	endpoint, form, err := client.PresignedPostPolicy(t.Context(), policy)
	if err != nil {
		t.Fatal(err)
	}
	h := protocolHandler(t, signingOptions())
	for _, bucket := range []string{"bucket", "wrong-bucket"} {
		form["bucket"] = bucket
		var data bytes.Buffer
		mw := multipart.NewWriter(&data)
		for key, value := range form {
			if err := mw.WriteField(key, value); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := mw.CreateFormFile("file", "name.txt"); err != nil {
			t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", endpoint.String(), &data)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if bucket == "bucket" {
			protocolError(t, h, req, 501, "NotImplemented")
		} else {
			protocolError(t, h, req, 403, "AccessDenied")
		}
	}
}
