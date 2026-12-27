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
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/minio/minio/internal/auth"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/mux"
	"github.com/rs/cors"
)

// Options configure an independent S3 handler. An empty key pair permits
// unsigned protocol probes only. Supplying both keys requires signatures.
type Options struct {
	AccessKey      string
	SecretKey      string
	Region         string
	Domains        []string
	AllowedOrigins []string
}

type objectAPIHandlers struct {
	authenticator
	storage ObjectLayer
}

// NewHandler exposes the S3 protocol without initializing any storage.
func NewHandler(opts Options) (http.Handler, error) {
	return newHandler(opts, UnimplementedObjectLayer{})
}

func newHandler(opts Options, storage ObjectLayer) (http.Handler, error) {
	if opts.AccessKey != "" || opts.SecretKey != "" {
		if !auth.IsAccessKeyValid(opts.AccessKey) || !auth.IsSecretKeyValid(opts.SecretKey) || auth.ContainsReservedChars(opts.AccessKey) {
			return nil, errors.New("supply a valid access key and secret key together")
		}
	}
	domains := slices.Clone(opts.Domains)
	for i, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || strings.ContainsAny(d, "/:{} \t\r\n") || strings.HasPrefix(d, ".") || strings.HasSuffix(d, ".") {
			return nil, errors.New("expected a bucket domain without a scheme or port")
		}
		domains[i] = d
	}
	api := objectAPIHandlers{
		authenticator: authenticator{
			cred:    auth.Credentials{AccessKey: opts.AccessKey, SecretKey: opts.SecretKey},
			region:  opts.Region,
			domains: domains,
		},
		storage: storage,
	}
	router := mux.NewRouter().SkipClean(true).UseEncodedPath()
	router.Use(api.prepare)
	for _, domain := range api.domains {
		api.registerAPIRouter(router.Host("{bucket:.+}."+domain).Subrouter(), "")
	}
	api.registerAPIRouter(router, "/{bucket}")
	router.Methods(http.MethodGet).Path("/").HandlerFunc(api.ListBucketsHandler)
	router.Methods(http.MethodGet).Path("//").HandlerFunc(api.ListBucketsHandler)
	router.NotFoundHandler = api.prepare(http.HandlerFunc(methodNotAllowedHandler))
	router.MethodNotAllowedHandler = router.NotFoundHandler
	if len(opts.AllowedOrigins) != 0 {
		return corsHandler(router, opts.AllowedOrigins), nil
	}
	return router, nil
}

func methodNotAllowedHandler(w http.ResponseWriter, r *http.Request) {
	writeRequestError(w, r, ErrMethodNotAllowed)
}

func notImplementedHandler(w http.ResponseWriter, r *http.Request) {
	writeRequestError(w, r, ErrNotImplemented)
}

// registerAPIRouter registers both path-style and virtual-hosted requests.
// More specific subresources must match before the base object/bucket verb.
func (api objectAPIHandlers) registerAPIRouter(router *mux.Router, prefix string) {
	object := func(method string) *mux.Route { return router.Methods(method).Path(prefix + "/{object:.+}") }
	bucketPath := "/"
	if prefix != "" {
		bucketPath = prefix + "{slash:/?}"
	}
	bucket := func(method string) *mux.Route { return router.Methods(method).Path(bucketPath) }

	object(http.MethodHead).HandlerFunc(api.HeadObjectHandler)
	object(http.MethodGet).Queries("attributes", "").HandlerFunc(api.GetObjectAttributesHandler)
	object(http.MethodPost).Queries("select", "", "select-type", "2").HandlerFunc(api.SelectObjectContentHandler)
	object(http.MethodPost).Queries("restore", "").HandlerFunc(api.PostRestoreObjectHandler)

	// Multipart uploads. Even malformed copy sources must reach copy validation.
	copySource := func(r *http.Request, _ *mux.RouteMatch) bool {
		_, present := r.Header[xhttp.AmzCopySource]
		return present
	}
	object(http.MethodPut).Queries("uploadId", "").MatcherFunc(copySource).HandlerFunc(api.CopyObjectPartHandler)
	object(http.MethodPut).Queries("uploadId", "").HandlerFunc(api.PutObjectPartHandler)
	object(http.MethodGet).Queries("uploadId", "").HandlerFunc(api.ListObjectPartsHandler)
	object(http.MethodPost).Queries("uploadId", "").HandlerFunc(api.CompleteMultipartUploadHandler)
	object(http.MethodPost).Queries("uploads", "").HandlerFunc(api.NewMultipartUploadHandler)
	object(http.MethodDelete).Queries("uploadId", "").HandlerFunc(api.AbortMultipartUploadHandler)

	for _, name := range []string{"acl", "tagging", "retention", "legal-hold"} {
		object(http.MethodGet).Queries(name, "").HandlerFunc(api.configHandler(name))
		object(http.MethodPut).Queries(name, "").HandlerFunc(api.configHandler(name))
		if name != "tagging" {
			object(http.MethodDelete).Queries(name, "").HandlerFunc(notImplementedHandler)
		}
	}
	object(http.MethodDelete).Queries("tagging", "").HandlerFunc(api.configHandler("tagging"))
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		object(method).Queries("torrent", "").HandlerFunc(notImplementedHandler)
	}
	object(http.MethodGet).HandlerFunc(api.GetObjectHandler)
	object(http.MethodPut).MatcherFunc(copySource).HandlerFunc(api.CopyObjectHandler)
	object(http.MethodPut).HandlerFunc(api.PutObjectHandler)
	object(http.MethodDelete).HandlerFunc(api.DeleteObjectHandler)

	bucket(http.MethodGet).Queries("location", "").HandlerFunc(api.GetBucketLocationHandler)
	bucket(http.MethodGet).Queries("uploads", "").HandlerFunc(api.ListMultipartUploadsHandler)
	bucket(http.MethodGet).Queries("list-type", "2").HandlerFunc(api.ListObjectsV2Handler)
	bucket(http.MethodGet).Queries("versions", "").HandlerFunc(api.ListObjectVersionsHandler)
	bucket(http.MethodGet).Queries("policyStatus", "").HandlerFunc(api.GetBucketPolicyStatusHandler)
	bucket(http.MethodPost).Queries("delete", "").HandlerFunc(api.DeleteMultipleObjectsHandler)
	bucket(http.MethodPost).MatcherFunc(func(r *http.Request, _ *mux.RouteMatch) bool {
		return isRequestPostPolicySignatureV4(r)
	}).HandlerFunc(api.PostPolicyBucketHandler)

	for _, name := range []string{"acl", "tagging", "versioning", "object-lock", "policy", "lifecycle", "encryption", "replication", "notification", "cors", "website", "logging", "accelerate", "requestPayment"} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			bucket(method).Queries(name, "").HandlerFunc(api.configHandler(name))
		}
	}
	for _, name := range []string{"inventory", "metrics", "publicAccessBlock", "ownershipControls", "intelligent-tiering", "analytics"} {
		router.Path(bucketPath).Queries(name, "").HandlerFunc(notImplementedHandler)
	}
	bucket(http.MethodHead).HandlerFunc(api.HeadBucketHandler)
	bucket(http.MethodPut).HandlerFunc(api.PutBucketHandler)
	bucket(http.MethodDelete).HandlerFunc(api.DeleteBucketHandler)
	bucket(http.MethodGet).HandlerFunc(api.ListObjectsV1Handler)
}

// corsHandler handler for CORS (Cross Origin Resource Sharing)
func corsHandler(handler http.Handler, origins []string) http.Handler {
	commonS3Headers := []string{
		xhttp.Date,
		xhttp.ETag,
		xhttp.ServerInfo,
		xhttp.Connection,
		xhttp.AcceptRanges,
		xhttp.ContentRange,
		xhttp.ContentEncoding,
		xhttp.ContentLength,
		xhttp.ContentType,
		xhttp.ContentDisposition,
		xhttp.LastModified,
		xhttp.ContentLanguage,
		xhttp.CacheControl,
		xhttp.RetryAfter,
		xhttp.AmzBucketRegion,
		xhttp.Expires,
		"X-Amz*",
		"x-amz*",
		"*",
	}
	opts := cors.Options{
		AllowedOrigins: origins,
		AllowedMethods: []string{
			http.MethodGet,
			http.MethodPut,
			http.MethodHead,
			http.MethodPost,
			http.MethodDelete,
			http.MethodOptions,
			http.MethodPatch,
		},
		AllowedHeaders:   commonS3Headers,
		ExposedHeaders:   commonS3Headers,
		AllowCredentials: true,
	}
	return cors.New(opts).Handler(handler)
}
