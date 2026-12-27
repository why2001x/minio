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
	"net/http/httptest"
	"testing"
	"time"

	"github.com/minio/minio-go/v7/pkg/signer"
)

const (
	testAccessKey = "s3-test-user"
	testSecretKey = "s3-test-only-secret"
	testRegion    = "eu-west-1"
)

func signingOptions() Options {
	return Options{AccessKey: testAccessKey, SecretKey: testSecretKey, Region: testRegion, Domains: []string{"s3.example.test"}}
}

// Use the Go SDK's signer, independently of the server implementation.
func TestProtocolSignatures(t *testing.T) {
	h := protocolHandler(t, signingOptions())
	for _, tc := range []struct {
		name string
		sign func(http.Request) *http.Request
	}{
		{"V2", func(r http.Request) *http.Request {
			return signer.SignV2(r, testAccessKey, testSecretKey, false)
		}},
		{"V2_presigned", func(r http.Request) *http.Request {
			return signer.PreSignV2(r, testAccessKey, testSecretKey, 60, false)
		}},
		{"V4", func(r http.Request) *http.Request {
			r.Header.Set("X-Amz-Content-Sha256", emptySHA256)
			return signer.SignV4(r, testAccessKey, testSecretKey, "", testRegion)
		}},
		{"V4_presigned", func(r http.Request) *http.Request {
			return signer.PreSignV4(r, testAccessKey, testSecretKey, "", testRegion, 60)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tamper := range []bool{false, true} {
				r := tc.sign(*httptest.NewRequest("GET", "http://s3.example.test/bucket/a%20b?versionId=123", nil))
				if tamper {
					r.URL.Path += "changed"
				}
				r.RequestURI = r.URL.RequestURI()
				if tamper {
					protocolError(t, h, r, 403, "SignatureDoesNotMatch")
				} else {
					protocolError(t, h, r, 501, "NotImplemented")
				}
			}
		})
	}
}

func TestProtocolAuthenticationErrors(t *testing.T) {
	for _, opts := range []Options{{AccessKey: testAccessKey}, {SecretKey: testSecretKey}, {AccessKey: testAccessKey, SecretKey: "short"}, {Domains: []string{"http://wrong"}}} {
		if _, err := NewHandler(opts); err == nil {
			t.Errorf("accepted invalid handler configuration")
		}
	}
	h, err := newHandler(signingOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req := func() *http.Request { return httptest.NewRequest("GET", "http://s3.example.test/bucket/key", nil) }
	protocolError(t, h, req(), 403, "AccessDenied")
	unknown := signer.PreSignV4(*req(), "unknown", testSecretKey, "", testRegion, 60)
	protocolError(t, h, unknown, 403, "InvalidAccessKeyId")
	protocolError(t, protocolHandler(t, Options{}), unknown, 403, "InvalidAccessKeyId")
	temporary := req()
	temporary.Header.Set("X-Amz-Content-Sha256", emptySHA256)
	temporary = signer.SignV4(*temporary, testAccessKey, testSecretKey, "token", testRegion)
	protocolError(t, h, temporary, 403, "InvalidTokenId")
	wrongRegion := req()
	wrongRegion.Header.Set("X-Amz-Content-Sha256", emptySHA256)
	wrongRegion = signer.SignV4(*wrongRegion, testAccessKey, testSecretKey, "", "us-east-2")
	protocolError(t, h, wrongRegion, 400, "AuthorizationHeaderMalformed")
	mixed := signer.PreSignV4(*req(), testAccessKey, testSecretKey, "", testRegion, 60)
	mixed.Header.Set("Authorization", "AWS something")
	protocolError(t, h, mixed, 400, "InvalidRequest")
	stale := req()
	stale.Header.Set("Date", time.Now().UTC().Add(-time.Hour).Format(http.TimeFormat))
	stale = signer.SignV2(*stale, testAccessKey, testSecretKey, false)
	protocolError(t, h, stale, 403, "RequestTimeTooSkewed")
}
