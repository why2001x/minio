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
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// These callbacks inspect requests or provide one fixed response. They share
// no objects, buckets or metadata between requests.
type boundaryProbe struct {
	document string
	UnimplementedObjectLayer
	t      *testing.T
	config Subresource
	method string
	closed bool
}

func (p *boundaryProbe) handler() http.Handler {
	p.t.Helper()
	h, err := newHandler(Options{Domains: []string{"s3.test"}}, p)
	if err != nil {
		p.t.Fatal(err)
	}
	return h
}

func (p *boundaryProbe) GetConfig(_ context.Context, res Subresource) ([]byte, error) {
	p.config, p.method = res, "GET"
	return nil, ErrNotImplemented
}
func (p *boundaryProbe) PutConfig(_ context.Context, res Subresource, doc []byte) error {
	p.document = string(doc)
	p.config, p.method = res, "PUT"
	if res.Name == "tagging" && string(doc) != tagDocument {
		p.t.Errorf("wrong document %q", doc)
	}
	return ErrNotImplemented
}
func (p *boundaryProbe) DeleteConfig(_ context.Context, res Subresource) error {
	p.config, p.method = res, "DELETE"
	return ErrNotImplemented
}

func TestProtocolConfigRouting(t *testing.T) {
	p := &boundaryProbe{t: t}
	h := p.handler()
	bucket := Subresource{Bucket: "test-bucket", Name: "tagging"}
	object := Subresource{Bucket: "test-bucket", Object: "key//part+", VersionID: "v+1", Name: "tagging"}
	for _, tc := range []struct {
		target string
		want   Subresource
	}{
		{"/test-bucket?tagging", bucket},
		{"http://test-bucket.s3.test/?tagging", bucket},
		{"/test-bucket/key//part+?tagging&versionId=v%2B1", object},
		{"http://test-bucket.s3.test/key//part+?tagging&versionId=v%2B1", object},
	} {
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			var body io.Reader
			if method == "PUT" {
				body = strings.NewReader(tagDocument)
			}
			r := httptest.NewRequest(method, tc.target, body)
			p.method = ""
			protocolError(t, h, r, 501, "NotImplemented")
			if p.method != method || p.config != tc.want {
				t.Errorf("%s %s: got %s %+v, want %+v", method, tc.target, p.method, p.config, tc.want)
			}
		}
	}
}

func (p *boundaryProbe) ListObjectsV2(_ context.Context, bucket, prefix, token, delimiter string, maxKeys int, fetchOwner bool, startAfter string) (ListObjectsV2Info, error) {
	if bucket != "list-bucket" || prefix != "dir/" || token != "abc@node:12" || delimiter != "/" || maxKeys != 2 || !fetchOwner || startAfter != "dir/0" {
		p.t.Fatalf("invalid list args %q %q %q %q %d %t %q", bucket, prefix, token, delimiter, maxKeys, fetchOwner, startAfter)
	}
	return ListObjectsV2Info{
		IsTruncated: true, NextContinuationToken: "next\x00token",
		Objects:  []ObjectInfo{{Name: "dir/a+b", ETag: "abc", Size: 3, ModTime: time.Unix(100, 0)}},
		Prefixes: []string{"dir/z/"},
	}, nil
}

func TestProtocolListResponse(t *testing.T) {
	p := &boundaryProbe{t: t}
	token := base64.StdEncoding.EncodeToString([]byte("abc@node:12"))
	r := httptest.NewRequest("GET", "/list-bucket?list-type=2&prefix=dir%2F&delimiter=%2F&encoding-type=url&max-keys=2&start-after=dir%2F0&fetch-owner=true&continuation-token="+url.QueryEscape(token), nil)
	w := httptest.NewRecorder()
	p.handler().ServeHTTP(w, r)
	var result ListObjectsV2Response
	if err := xml.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("decoding %s: %v", w.Body, err)
	}
	if w.Code != 200 || result.Name != "list-bucket" || !result.IsTruncated || result.KeyCount != 2 || result.MaxKeys != 2 ||
		result.ContinuationToken != token || result.NextContinuationToken != base64.StdEncoding.EncodeToString([]byte("next\x00token")) ||
		len(result.Contents) != 1 || result.Contents[0].Key != "dir/a%2Bb" || result.Contents[0].Owner == nil ||
		len(result.CommonPrefixes) != 1 || result.CommonPrefixes[0].Prefix != "dir/z/" {
		t.Fatalf("incorrect listing: %s", w.Body)
	}
}

type checkedBody struct {
	io.Reader
	closed *bool
}

func (b checkedBody) Close() error { *b.closed = true; return nil }

func (p *boundaryProbe) GetObjectNInfo(_ context.Context, bucket, key string, rs *HTTPRangeSpec, opts ObjectOptions) (io.ReadCloser, ObjectInfo, error) {
	if bucket != "test-bucket" || key != "file" || opts.VersionID != "v1" || rs == nil || rs.Start != 2 || rs.End != 3 {
		p.t.Fatalf("wrong range request: %q %q %+v %+v", bucket, key, rs, opts)
	}
	return checkedBody{strings.NewReader("cd"), &p.closed}, ObjectInfo{
		Size: 6, ModTime: time.Unix(100, 0), ETag: "test", VersionID: "v1", ContentType: "text/plain",
		UserDefined: map[string]string{"x-amz-meta-test": "yes", "x-minio-internal-secret": "private"},
	}, nil
}
func (p *boundaryProbe) GetObjectInfo(_ context.Context, _, key string, _ ObjectOptions) (ObjectInfo, error) {
	if key == "error" {
		return ObjectInfo{}, errors.New("private failure details")
	}
	return ObjectInfo{Size: 6, ETag: "abcd-2", ModTime: time.Unix(100, 0), Parts: []PartInfo{{PartNumber: 1, Size: 2}, {PartNumber: 2, Size: 4}}}, nil
}

func TestProtocolReadResponses(t *testing.T) {
	p := &boundaryProbe{t: t}
	h := p.handler()
	r := httptest.NewRequest("GET", "/test-bucket/file?versionId=v1&response-content-type=text%2Fcsv", nil)
	r.Header.Set("Range", "bytes=2-3")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !p.closed || w.Code != 206 || w.Body.String() != "cd" || w.Header().Get("Content-Range") != "bytes 2-3/6" ||
		w.Header().Get("Content-Type") != "text/csv" || w.Header().Get("X-Amz-Meta-Test") != "yes" ||
		w.Header().Get("X-Minio-Internal-Secret") != "" || w.Header().Get("X-Amz-Version-Id") != "v1" {
		t.Fatalf("incorrect ranged GET: %d %v %q", w.Code, w.Header(), w.Body)
	}
	r = httptest.NewRequest("HEAD", "/test-bucket/file?partNumber=2", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.Len() != 0 || w.Header().Get("Content-Range") != "bytes 2-5/6" || w.Header().Get("Content-Length") != "4" {
		t.Fatalf("incorrect HEAD: %d %v %q", w.Code, w.Header(), w.Body)
	}
	r = httptest.NewRequest("GET", "/test-bucket/file?attributes", nil)
	r.Header.Set("X-Amz-Object-Attributes", "ObjectSize,ObjectParts")
	r.Header.Set("X-Amz-Max-Parts", "1")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var attrs getObjectAttributesResponse
	if err := xml.Unmarshal(w.Body.Bytes(), &attrs); err != nil {
		t.Fatalf("decoding attributes %s: %v", w.Body, err)
	}
	if w.Code != 200 || attrs.ETag != "" || attrs.ObjectSize == nil || *attrs.ObjectSize != 6 ||
		attrs.ObjectParts == nil || !attrs.ObjectParts.IsTruncated || len(attrs.ObjectParts.Parts) != 1 || attrs.ObjectParts.NextPartNumberMarker != 1 {
		t.Fatalf("invalid attributes %s", w.Body)
	}
	r = httptest.NewRequest("GET", "/test-bucket/error?attributes", nil)
	r.Header.Set("X-Amz-Object-Attributes", "ETag")
	result := protocolError(t, h, r, 500, "InternalError")
	if strings.Contains(result.Message, "private") {
		t.Error("exposed backend failure")
	}
}

// Every settings document is checked before passing its original bytes to
// PutConfig. In particular we do not append defaults or write generated IDs.
func TestProtocolConfigDocuments(t *testing.T) {
	p := &boundaryProbe{t: t}
	h := p.handler()
	for _, tc := range []struct{ path, document string }{
		{"/bucket?policy", `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::bucket/*"}]}`},
		{"/bucket?versioning", "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>"},
		{"/bucket?object-lock", "<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled></ObjectLockConfiguration>"},
		{"/bucket?encryption", "<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>"},
		{"/bucket?lifecycle", "<LifecycleConfiguration><Rule><ID>one</ID><Status>Enabled</Status><Filter><Prefix>logs/</Prefix></Filter><Expiration><Days>30</Days></Expiration></Rule></LifecycleConfiguration>"},
		{"/bucket?notification", "<NotificationConfiguration/>"},
		{"/bucket?replication", "<ReplicationConfiguration><Role>arn:aws:iam::123456789012:role/s3</Role><Rule><ID>one</ID><Status>Enabled</Status><Priority>1</Priority><Filter><Prefix>logs/</Prefix></Filter><DeleteMarkerReplication><Status>Disabled</Status></DeleteMarkerReplication><Destination><Bucket>arn:aws:s3:::target</Bucket></Destination></Rule></ReplicationConfiguration>"},
		{"/bucket?website", "<WebsiteConfiguration><IndexDocument><Suffix>index.html</Suffix></IndexDocument></WebsiteConfiguration>"},
		{"/bucket?cors", "<CORSConfiguration><CORSRule><AllowedOrigin>*</AllowedOrigin><AllowedMethod>GET</AllowedMethod></CORSRule></CORSConfiguration>"},
		{"/bucket?logging", "<BucketLoggingStatus/>"},
		{"/bucket?accelerate", "<AccelerateConfiguration><Status>Enabled</Status></AccelerateConfiguration>"},
		{"/bucket?requestPayment", "<RequestPaymentConfiguration><Payer>Requester</Payer></RequestPaymentConfiguration>"},
		{"/bucket/key?legal-hold", "<LegalHold><Status>ON</Status></LegalHold>"},
		{"/bucket/key?retention", "<Retention><Mode>GOVERNANCE</Mode><RetainUntilDate>2099-01-01T00:00:00Z</RetainUntilDate></Retention>"},
		{"/bucket/key?acl", "<AccessControlPolicy><Owner><ID>id</ID></Owner><AccessControlList><Grant><Grantee><ID>id</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			p.method = ""
			req := httptest.NewRequest("PUT", tc.path, strings.NewReader(tc.document))
			req.Header.Set("Content-MD5", contentMD5(tc.document))
			protocolError(t, h, req, 501, "NotImplemented")
			if p.method != "PUT" || p.config.Name != req.URL.RawQuery || p.document != tc.document {
				t.Fatalf("wrong configuration handed off: %+v", p.config)
			}
			p.method = ""
			req = httptest.NewRequest("PUT", tc.path, strings.NewReader("<wrong"))
			code := "MalformedXML"
			if req.URL.RawQuery == "policy" {
				code = "InvalidPolicyDocument"
			}
			protocolError(t, h, req, 400, code)
			if p.method != "" {
				t.Fatal("invalid document reached PutConfig")
			}
		})
	}
}

func (p *boundaryProbe) CopyObjectPart(_ context.Context, src CopySource, bucket, object, uploadID string, part int, _ ObjectOptions) (PartInfo, error) {
	p.method = "CopyObjectPart"
	if bucket != "bucket" || object != "to" || uploadID != "id+1" || part != 2 ||
		src.Bucket != "source" || src.Object != "key/+dir" || src.VersionID != "v+1" ||
		src.Range == nil || src.Range.Start != 1 || src.Range.End != 3 || src.IfMatch != `"abcd-2"` {
		p.t.Fatalf("unexpected copy parameters %q %q %q %d %+v", bucket, object, uploadID, part, src)
	}
	return PartInfo{}, ErrNotImplemented
}

func (p *boundaryProbe) RestoreObject(_ context.Context, bucket, object string, request RestoreObjectRequest, opts ObjectOptions) error {
	p.method = "RestoreObject"
	if bucket != "bucket" || object != "archive" || opts.VersionID != "v1" || request.Days != 3 || request.GlacierTier != "Bulk" {
		p.t.Fatalf("unexpected restore request %q %q %q %+v", bucket, object, opts.VersionID, request)
	}
	return ErrNotImplemented
}

func TestProtocolCopyAndRestore(t *testing.T) {
	p := &boundaryProbe{t: t}
	h := p.handler()
	r := httptest.NewRequest("PUT", "/bucket/to?uploadId=id%2B1&partNumber=2", nil)
	r.Header.Set("X-Amz-Copy-Source", "/source/key%2F+dir?versionId=v%2B1")
	r.Header.Set("X-Amz-Copy-Source-Range", "bytes=1-3")
	r.Header.Set("X-Amz-Copy-Source-If-Match", `"abcd-2"`)
	protocolError(t, h, r, 501, "NotImplemented")
	if p.method != "CopyObjectPart" {
		t.Fatal("copy did not reach the part hook")
	}

	body := "<RestoreRequest><Days>3</Days><GlacierJobParameters><Tier>Bulk</Tier></GlacierJobParameters></RestoreRequest>"
	r = httptest.NewRequest("POST", "/bucket/archive?restore&versionId=v1", strings.NewReader(body))
	protocolError(t, h, r, 501, "NotImplemented")
	if p.method != "RestoreObject" {
		t.Fatal("restore request did not reach the hook")
	}

	p.method = ""
	r = httptest.NewRequest("POST", "/bucket/archive?restore", strings.NewReader(strings.Replace(body, "Bulk", "unknown", 1)))
	protocolError(t, h, r, 400, "InvalidArgument")
	if p.method != "" {
		t.Fatal("invalid tier reached storage")
	}
}
