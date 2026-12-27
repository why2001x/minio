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
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func protocolHandler(t *testing.T, opts Options) http.Handler {
	t.Helper()
	h, err := NewHandler(opts)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func protocolError(t *testing.T, h http.Handler, req *http.Request, status int, code string) APIErrorResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: got HTTP %d %s, want %d %s", req.Method, req.URL.Path, rec.Code, rec.Body, status, code)
	}
	headers := rec.Header()
	if headers.Get("X-Amz-Request-Id") == "" {
		t.Error("missing S3 request ID")
	}
	for _, k := range []string{"ETag", "Etag", "Location", "X-Amz-Version-Id", "X-Amz-Delete-Marker"} {
		if _, ok := headers[k]; ok {
			t.Errorf("unexpected success header %s on error", k)
		}
	}
	if headers.Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
		t.Errorf("wrong Content-Length for response %q", rec.Body)
	}
	var result APIErrorResponse
	if req.Method == http.MethodHead {
		if rec.Body.Len() != 0 || headers.Get("X-Minio-Error-Code") != code {
			t.Errorf("invalid HEAD error, headers %v, body %q", headers, rec.Body)
		}
		return result
	}
	if headers.Get("Content-Type") != "application/xml" {
		t.Errorf("expected XML, got %s", headers.Get("Content-Type"))
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("bad error XML %q: %v", rec.Body, err)
	}
	if result.Code != code || result.Message == "" || result.RequestID != headers.Get("X-Amz-Request-Id") {
		t.Fatalf("expected %s with message and request ID, got %s", code, rec.Body)
	}
	return result
}

func contentMD5(body string) string {
	digest := md5.Sum([]byte(body))
	return base64.StdEncoding.EncodeToString(digest[:])
}

const (
	deleteDocument   = "<Delete><Object><Key>key</Key><VersionId>v1</VersionId></Object></Delete>"
	completeDocument = "<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>&quot;abc&quot;</ETag></Part></CompleteMultipartUpload>"
	selectDocument   = "<SelectRequest><Expression>SELECT * FROM S3Object</Expression><ExpressionType>SQL</ExpressionType>" +
		"<InputSerialization><CSV/></InputSerialization><OutputSerialization><JSON/></OutputSerialization></SelectRequest>"
	tagDocument = "<Tagging><TagSet><Tag><Key>color</Key><Value>blue</Value></Tag></TagSet></Tagging>"
)

// Exercise every method of the storage boundary via the public handler. No
// successful responses, fabricated versions, or upload IDs are acceptable.
func TestProtocolStorageTODO(t *testing.T) {
	h := protocolHandler(t, Options{})
	for _, tc := range []struct{ method, path, body, header, value string }{
		{"GET", "/", "", "", ""},
		{"HEAD", "/bucket", "", "", ""},
		{"GET", "/bucket?location", "", "", ""},
		{"PUT", "/bucket", "", "", ""},
		{"PUT", "/bucket/", "<CreateBucketConfiguration><LocationConstraint>eu-west-1</LocationConstraint></CreateBucketConfiguration>", "X-Amz-Bucket-Object-Lock-Enabled", "true"},
		{"DELETE", "/bucket", "", "", ""},
		{"GET", "/bucket/", "", "", ""},
		{"GET", "/bucket?list-type=2&prefix=a%2F&delimiter=%2F&continuation-token=YWJj", "", "", ""},
		{"GET", "/bucket?versions", "", "", ""},
		{"GET", "/bucket/key?versionId=v1", "", "Range", "bytes=0-3"},
		{"HEAD", "/bucket/key", "", "", ""},
		{"GET", "/bucket/key?attributes", "", "X-Amz-Object-Attributes", "ETag,StorageClass,ObjectParts,ObjectSize,Checksum"},
		{"PUT", "/bucket/key", "payload", "Content-MD5", contentMD5("payload")},
		{"PUT", "/bucket/key?x-id=CopyObject", "", "X-Amz-Copy-Source", "/source/name%20here?versionId=v1"},
		{"DELETE", "/bucket/key?versionId=v1", "", "", ""},
		{"POST", "/bucket?delete", deleteDocument, "Content-MD5", contentMD5(deleteDocument)},
		{"POST", "/bucket/key?restore", "<RestoreRequest><Days>3</Days></RestoreRequest>", "", ""},
		{"POST", "/bucket/key?select&select-type=2", selectDocument, "", ""},
		{"GET", "/bucket?uploads", "", "", ""},
		{"POST", "/bucket/key?uploads", "", "", ""},
		{"PUT", "/bucket/key?partNumber=1&uploadId=test", "payload", "", ""},
		{"PUT", "/bucket/key?partNumber=2&uploadId=test", "", "X-Amz-Copy-Source", "/source/key"},
		{"GET", "/bucket/key?uploadId=test", "", "", ""},
		{"POST", "/bucket/key?uploadId=test", completeDocument, "", ""},
		{"DELETE", "/bucket/key?uploadId=test", "", "", ""},
		{"GET", "/bucket?policy", "", "", ""},
		{"GET", "/bucket?policyStatus", "", "", ""},
		{"PUT", "/bucket?versioning", "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>", "", ""},
		{"PUT", "/bucket?tagging", tagDocument, "", ""},
		{"DELETE", "/bucket?lifecycle", "", "", ""},
		{"GET", "/bucket/key?retention&versionId=alpha", "", "", ""},
		{"PUT", "/bucket/key?legal-hold", "<LegalHold><Status>ON</Status></LegalHold>", "", ""},
		{"PUT", "/bucket/key?acl", "", "X-Amz-Acl", "private"},
		{"PUT", "/bucket/key?tagging", tagDocument, "", ""},
		{"DELETE", "/bucket/key?tagging", "", "", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.header != "" {
				r.Header.Set(tc.header, tc.value)
			}
			result := protocolError(t, h, r, 501, "NotImplemented")
			if tc.method != "HEAD" && result.Resource != r.URL.Path {
				t.Fatalf("resource = %q, expected %q", result.Resource, r.URL.Path)
			}
		})
	}
}

// Using a nil layer also ensures malformed requests cannot call storage.
func TestProtocolValidation(t *testing.T) {
	h, err := newHandler(Options{Region: "us-east-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, body, header, value string
		status                            int
		code                              string
	}{
		{"GET", "/BAD/key", "", "", "", 400, "InvalidBucketName"},
		{"GET", "/bucket/a%00b", "", "", "", 400, "XMinioInvalidObjectName"},
		{"GET", "/bucket/" + strings.Repeat("z", 1025), "", "", "", 400, "KeyTooLongError"},
		{"GET", "/bucket?prefix=%ZZ", "", "", "", 400, "AuthorizationQueryParametersError"},
		{"GET", "/bucket?max-keys=-1", "", "", "", 400, "InvalidArgument"},
		{"GET", "/bucket?encoding-type=bad", "", "", "", 400, "InvalidArgument"},
		{"GET", "/bucket?list-type=2&continuation-token=bad", "", "", "", 400, "InvalidArgument"},
		{"GET", "/bucket?list-type=3", "", "", "", 400, "InvalidArgument"},
		{"GET", "/bucket?uploads&max-uploads=-1", "", "", "", 400, "InvalidArgument"},
		{"GET", "/bucket/key?uploadId=id&part-number-marker=-1", "", "", "", 400, "InvalidArgument"},
		{"GET", "/bucket/key?partNumber=0", "", "", "", 416, "InvalidPartNumber"},
		{"GET", "/bucket/key?partNumber=2", "", "Range", "bytes=0-1", 400, "InvalidRequest"},
		{"GET", "/bucket/key", "", "Range", "bytes=3-1", 416, "InvalidRange"},
		{"HEAD", "/bucket/key", "", "Range", "bytes=0-1,4-5", 416, "InvalidRange"},
		{"GET", "/bucket/key?attributes", "", "X-Amz-Object-Attributes", "Bad", 400, "InvalidArgument"},
		{"PUT", "/bucket", "<bad/>", "", "", 400, "MalformedXML"},
		{"PUT", "/bucket", "<CreateBucketConfiguration><LocationConstraint>eu-west-2</LocationConstraint></CreateBucketConfiguration>", "", "", 400, "InvalidRegion"},
		{"PUT", "/bucket/key", "", "X-Amz-Meta-Foo", strings.Repeat("x", 2048), 400, "MetadataTooLarge"},
		{"PUT", "/bucket/key", "", "X-Minio-Internal-Example", "x", 400, "InvalidArgument"},
		{"PUT", "/bucket/key", "", "Content-MD5", "bogus", 400, "InvalidDigest"},
		{"PUT", "/bucket/key", "", "X-Amz-Content-Sha256", "bogus", 400, "XAmzContentSHA256Mismatch"},
		{"PUT", "/bucket/key", "", "X-Amz-Checksum-Sha256", "bogus", 400, "InvalidArgument"},
		{"PUT", "/bucket/key", "", "X-Amz-Storage-Class", "bogus", 400, "InvalidStorageClass"},
		{"PUT", "/bucket/key", "", "X-Amz-Copy-Source", "/source", 400, "InvalidArgument"},
		{"PUT", "/bucket/key", "text", "X-Amz-Copy-Source", "/source/obj", 400, "InvalidArgument"},
		{"PUT", "/bucket/key", "", "X-Amz-Server-Side-Encryption-Customer-Algorithm", "AES256", 400, "InvalidRequest"},
		{"PUT", "/bucket/key?partNumber=1", "body", "", "", 400, "InvalidRequest"},
		{"PUT", "/bucket/key?uploadId=id&partNumber=0", "body", "", "", 400, "InvalidPart"},
		{"PUT", "/bucket/key?uploadId=id&partNumber=10001", "body", "", "", 400, "InvalidArgument"},
		{"DELETE", "/bucket/key?uploadId=", "", "", "", 404, "NoSuchUpload"},
		{"POST", "/bucket/key?uploadId=id", "<bad/>", "", "", 400, "MalformedXML"},
		{"POST", "/bucket/key?uploadId=id", "<CompleteMultipartUpload/>", "", "", 400, "InvalidRequest"},
		{"POST", "/bucket/key?uploadId=id", completeDocument + "<bad/>", "", "", 400, "MalformedXML"},
		{"POST", "/bucket/key?uploadId=id", strings.Replace(completeDocument, "</Part>", "</Part><Part><PartNumber>1</PartNumber><ETag>xyz</ETag></Part>", 1), "", "", 400, "InvalidPartOrder"},
		{"POST", "/bucket?delete", deleteDocument, "", "", 400, "MissingContentMD5"},
		{"POST", "/bucket?delete", deleteDocument, "Content-MD5", contentMD5("x"), 400, "BadDigest"},
		{"POST", "/bucket/key?restore", "<RestoreRequest><Days>0</Days></RestoreRequest>", "", "", 400, "InvalidArgument"},
		{"POST", "/bucket/key?select&select-type=2", "", "", "", 400, "EmptyRequestBody"},
		{"POST", "/bucket/key?select&select-type=2", selectDocument, "Range", "bytes=0-5", 400, "UnsupportedRangeHeader"},
		{"PUT", "/bucket?policy", "{", "", "", 400, "InvalidPolicyDocument"},
		{"PUT", "/bucket?tagging", tagDocument, "X-Amz-Checksum-CRC32", "AAAAAA==", 400, "XAmzContentChecksumMismatch"},
		{"PUT", "/bucket?tagging", tagDocument, "X-Amz-Content-Sha256", strings.Repeat("0", 64), 400, "XAmzContentSHA256Mismatch"},
		{"PUT", "/bucket?versioning", "<VersioningConfiguration><Status>bogus</Status></VersioningConfiguration>", "", "", 400, "MalformedXML"},
		{"PUT", "/bucket/key?acl", "", "X-Amz-Acl", "bad", 400, "InvalidArgument"},
		{"PUT", "/bucket/key?tagging", tagDocument + tagDocument, "", "", 400, "MalformedXML"},
		{"POST", "/bucket/key?uploads", "", "Content-Type", "multipart/form-data", 400, "InvalidRequest"},
	} {
		t.Run(tc.method+" "+tc.path+" "+tc.header, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			protocolError(t, h, req, tc.status, tc.code)
		})
	}
}

func TestProtocolPathPreservation(t *testing.T) {
	h := protocolHandler(t, Options{Domains: []string{"s3.example.test"}})
	for _, tc := range []struct{ target, key string }{
		{"/bucket/a+b%20c/../a//%2F%252F", "a+b c/../a///%2F"},
		{"/bucket//key/", "/key/"},
		{"/bucket/key%26%3C%3E?k=secret", "key&<>"},
		{"http://bucket.s3.example.test:9000/", ""},
		{"http://bucket.s3.example.test:9000/a%2Fb//c+d", "a/b//c+d"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.target, nil)
			got := protocolError(t, h, req, 501, "NotImplemented")
			if got.BucketName != "bucket" || got.Key != tc.key || got.Resource != req.URL.Path {
				t.Fatalf("got bucket %q, key %q, resource %q", got.BucketName, got.Key, got.Resource)
			}
		})
	}
}
