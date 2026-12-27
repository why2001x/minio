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

package main // import "github.com/minio/minio"

import (
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/minio/minio/cmd"
)

func main() {
	addr := flag.String("address", "127.0.0.1:9000", "HTTP listen address")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("this S3 protocol build takes no storage paths or server commands")
	}
	opts := cmd.Options{
		AccessKey: os.Getenv("MINIO_ROOT_USER"),
		SecretKey: os.Getenv("MINIO_ROOT_PASSWORD"),
		Region:    os.Getenv("MINIO_SITE_REGION"),
	}
	if domains := os.Getenv("MINIO_DOMAIN"); domains != "" {
		opts.Domains = strings.Split(domains, ",")
	}
	handler, err := cmd.NewHandler(opts)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	log.Printf("S3 protocol only on %s. Storage calls return 501 NotImplemented.", *addr)
	log.Fatal(srv.ListenAndServe())
}
