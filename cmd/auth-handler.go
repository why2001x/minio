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
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
)

type authenticator struct {
	cred    auth.Credentials
	region  string
	domains []string
}

// Verify if request has AWS Signature Version '4'.
func isRequestSignatureV4(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get(xhttp.Authorization), signV4Algorithm)
}

// Verify if request has AWS Signature Version '2'.
func isRequestSignatureV2(r *http.Request) bool {
	return (!strings.HasPrefix(r.Header.Get(xhttp.Authorization), signV4Algorithm) &&
		strings.HasPrefix(r.Header.Get(xhttp.Authorization), signV2Algorithm))
}

// Verify if request has AWS PreSign Version '4'.
func isRequestPresignedSignatureV4(r *http.Request) bool {
	_, ok := r.Form[xhttp.AmzCredential]
	return ok
}

// Verify request has AWS PreSign Version '2'.
func isRequestPresignedSignatureV2(r *http.Request) bool {
	_, ok := r.Form[xhttp.AmzAccessKeyID]
	return ok
}

// Verify if request has AWS Post policy Signature Version '4'.
func isRequestPostPolicySignatureV4(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get(xhttp.ContentType))
	if err != nil {
		return false
	}
	return mediaType == "multipart/form-data" && r.Method == http.MethodPost
}

// Verify if the request has AWS Streaming Signature Version '4'. This is only valid for 'PUT' operation.
func isRequestSignStreamingV4(r *http.Request) bool {
	return r.Header.Get(xhttp.AmzContentSha256) == streamingContentSHA256 &&
		r.Method == http.MethodPut
}

// Verify if the request has AWS Streaming Signature Version '4'. This is only valid for 'PUT' operation.
func isRequestSignStreamingTrailerV4(r *http.Request) bool {
	return r.Header.Get(xhttp.AmzContentSha256) == streamingContentSHA256Trailer &&
		r.Method == http.MethodPut
}

// Verify if the request has AWS Streaming Signature Version '4', with unsigned content and trailer.
func isRequestUnsignedTrailerV4(r *http.Request) bool {
	return r.Header.Get(xhttp.AmzContentSha256) == unsignedPayloadTrailer &&
		r.Method == http.MethodPut
}

type authType int

const (
	authTypeUnknown authType = iota
	authTypeAnonymous
	authTypePresigned
	authTypePresignedV2
	authTypePostPolicy
	authTypeStreamingSigned
	authTypeSigned
	authTypeSignedV2
	authTypeStreamingSignedTrailer
	authTypeStreamingUnsignedTrailer
)

// Get request authentication type.
func getRequestAuthType(r *http.Request) (at authType) {
	if isRequestSignatureV2(r) {
		return authTypeSignedV2
	} else if isRequestPresignedSignatureV2(r) {
		return authTypePresignedV2
	} else if isRequestSignStreamingV4(r) {
		return authTypeStreamingSigned
	} else if isRequestSignStreamingTrailerV4(r) {
		return authTypeStreamingSignedTrailer
	} else if isRequestUnsignedTrailerV4(r) {
		return authTypeStreamingUnsignedTrailer
	} else if isRequestSignatureV4(r) {
		return authTypeSigned
	} else if isRequestPresignedSignatureV4(r) {
		return authTypePresigned
	} else if isRequestPostPolicySignatureV4(r) {
		return authTypePostPolicy
	} else if _, ok := r.Header[xhttp.Authorization]; !ok {
		return authTypeAnonymous
	}
	return authTypeUnknown
}

// authenticate verifies the signature before any handler calls ObjectLayer.
// The payload itself is checked as it is read, including AWS chunk signatures.
func (a *authenticator) authenticate(r *http.Request) APIErrorCode {
	if hasMultipleAuth(r) {
		return ErrInvalidRequest
	}
	kind := getRequestAuthType(r)
	switch kind {
	case authTypeAnonymous:
		if a.cred.AccessKey != "" {
			return ErrAccessDenied
		}
		if r.Form.Has(xhttp.AmzSignature) || r.Form.Has(xhttp.AmzSignatureV2) || r.Header.Get(xhttp.AmzSecurityToken) != "" || r.Form.Has(xhttp.AmzSecurityToken) {
			return ErrInvalidQueryParams
		}
		return ErrNone
	case authTypePostPolicy:
		// The signature is carried by the form and verified in PostPolicyBucketHandler.
		return ErrNone
	case authTypePresigned:
		return a.doesPresignedSignatureMatch(getContentSha256Cksum(r, serviceS3), r, a.region, serviceS3)
	case authTypePresignedV2:
		return a.doesPresignV2SignatureMatch(r)
	case authTypeUnknown:
		return ErrSignatureVersionNotSupported
	}
	date, code := parseAmzDateHeader(r)
	if code != ErrNone {
		return code
	}
	if time.Since(date).Abs() > globalMaxSkewTime {
		return ErrRequestTimeTooSkewed
	}
	switch kind {
	case authTypeSignedV2:
		return a.doesSignV2Match(r)
	case authTypeSigned:
		return a.doesSignatureMatch(getContentSha256Cksum(r, serviceS3), r, a.region, serviceS3)
	case authTypeStreamingSigned, authTypeStreamingSignedTrailer:
		reader, code := a.newSignV4ChunkedReader(r, kind == authTypeStreamingSignedTrailer)
		if code != ErrNone {
			return code
		}
		r.Body = reader
	case authTypeStreamingUnsignedTrailer:
		reader, code := a.newUnsignedV4ChunkedReader(r, true, true)
		if code != ErrNone {
			return code
		}
		r.Body = reader
	default:
		return ErrAccessDenied
	}
	return ErrNone
}
