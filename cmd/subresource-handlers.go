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
	"encoding/json"
	"encoding/xml"
	"net/http"

	"github.com/minio/minio-go/v7/pkg/tags"
	sse "github.com/minio/minio/internal/bucket/encryption"
	"github.com/minio/minio/internal/bucket/lifecycle"
	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/bucket/replication"
	"github.com/minio/minio/internal/bucket/versioning"
	"github.com/minio/minio/internal/event"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/pkg/v3/policy"
)

// Bucket and object configuration documents share an S3 request lifecycle.
// Validate the document here. Cross-checks against current configuration and
// persistence are left to the storage boundary.
func (api objectAPIHandlers) configHandler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		info := requestFrom(ctx)
		resource := Subresource{
			Bucket: info.BucketName, Object: info.ObjectName, Name: name,
			VersionID: r.Form.Get(xhttp.VersionID), BypassGovernance: objectlock.IsObjectLockGovernanceBypassSet(r.Header),
		}
		if name == "acl" {
			resource.CannedACL = r.Header.Get(xhttp.AmzACL)
		}
		switch r.Method {
		case http.MethodGet:
			data, err := api.storage.GetConfig(ctx, resource)
			if err != nil {
				writeRequestError(w, r, err)
				return
			}
			if name == "policy" {
				writeSuccessResponseJSON(w, data)
				return
			}
			writeSuccessResponseXML(w, data)
		case http.MethodPut:
			data, err := readDocument(r, configLimit(name))
			if err != nil {
				writeRequestError(w, r, err)
				return
			}
			if err := validateConfig(resource, r.Header, data); err != nil {
				writeRequestError(w, r, err)
				return
			}
			if err := api.storage.PutConfig(ctx, resource, data); err != nil {
				writeRequestError(w, r, err)
				return
			}
			if name == "policy" {
				writeSuccessNoContent(w)
				return
			}
			writeSuccessResponseHeadersOnly(w)
		case http.MethodDelete:
			switch name {
			case "tagging", "policy", "replication", "encryption", "lifecycle", "website", "cors":
			default:
				writeRequestError(w, r, ErrNotImplemented)
				return
			}
			if err := api.storage.DeleteConfig(ctx, resource); err != nil {
				writeRequestError(w, r, err)
				return
			}
			writeSuccessNoContent(w)
		default:
			methodNotAllowedHandler(w, r)
		}
	}
}

func configLimit(name string) int64 {
	switch name {
	case "object-lock", "legal-hold", "retention":
		return 4 << 10
	case "policy":
		return 20 << 10
	case "replication", "lifecycle":
		return 2 << 20
	}
	return 1 << 20
}

func validateConfig(resource Subresource, h http.Header, data []byte) error {
	reader := bytes.NewReader(data)
	switch resource.Name {
	case "acl":
		return validateACL(h, data)
	case "policy":
		if !json.Valid(data) {
			return ErrInvalidPolicyDocument
		}
		p, err := policy.ParseBucketPolicyConfig(reader, resource.Bucket)
		if err != nil || p.Version == "" {
			return ErrInvalidPolicyDocument
		}
		return nil
	}

	// Reject a second XML document and check the envelope before using the
	// specialized decoders, some of which accept arbitrary root names.
	var root struct{ XMLName xml.Name }
	if err := decodeXML(data, &root); err != nil {
		return err
	}
	var err error
	switch resource.Name {
	case "tagging":
		if resource.Object == "" {
			_, err = tags.ParseBucketXML(reader)
		} else {
			_, err = tags.ParseObjectXML(reader)
		}
	case "versioning":
		_, err = versioning.ParseConfig(reader)
	case "encryption":
		_, err = sse.ParseBucketSSEConfig(reader)
	case "object-lock":
		_, err = objectlock.ParseObjectLockConfig(reader)
	case "retention":
		_, err = objectlock.ParseObjectRetention(reader)
	case "legal-hold":
		_, err = objectlock.ParseObjectLegalHold(reader)
	case "notification":
		err = decodeXML(data, &event.Config{})
	case "replication":
		var config *replication.Config
		config, err = replication.ParseConfig(reader)
		if err == nil {
			err = config.Validate(resource.Bucket, false)
		}
	case "lifecycle":
		var config *lifecycle.Lifecycle
		config, err = lifecycle.ParseLifecycleConfigWithID(reader)
		if err == nil {
			err = config.Validate(objectlock.Retention{})
		}
	default:
		// These legacy calls did not have specialized document parsers.
		roots := map[string]string{
			"website": "WebsiteConfiguration", "cors": "CORSConfiguration",
			"logging": "BucketLoggingStatus", "accelerate": "AccelerateConfiguration",
			"requestPayment": "RequestPaymentConfiguration",
		}
		if root.XMLName.Local != roots[resource.Name] {
			return ErrMalformedXML
		}
	}
	if err != nil {
		if code := toAPIErrorCode(err); code != ErrInternalError {
			return code
		}
		return ErrMalformedXML
	}
	return nil
}

func (api objectAPIHandlers) GetBucketPolicyStatusHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket := requestFrom(ctx).BucketName
	document, err := api.storage.GetConfig(ctx, Subresource{Bucket: bucket, Name: "policy"})
	if err != nil {
		writeRequestError(w, r, err)
		return
	}
	p, err := policy.ParseBucketPolicyConfig(bytes.NewReader(document), bucket)
	if err != nil {
		writeRequestError(w, r, ErrInvalidPolicyDocument)
		return
	}
	readable := p.IsAllowed(policy.BucketPolicyArgs{BucketName: bucket, Action: policy.ListBucketAction})
	writable := p.IsAllowed(policy.BucketPolicyArgs{BucketName: bucket, Action: policy.PutObjectAction})
	status := PolicyStatus{IsPublic: "FALSE"}
	if readable && writable {
		status.IsPublic = "TRUE"
	}
	writeSuccessResponseXML(w, encodeResponse(status))
}
