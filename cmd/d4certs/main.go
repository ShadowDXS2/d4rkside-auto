// d4certs: run cargadgetd's own certificate extractor.
//   d4certs APK DIR       on an Android Auto APK you supply
//   d4certs download DIR  on the one cargadgetd fetches from GrapheneOS's app
//                         repository, its signed metadata checked first
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/cargadgetd/cargadgetd/internal/aaextract"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: d4certs APK|download DIR")
		os.Exit(2)
	}
	var dest string
	var err error
	if os.Args[1] == "download" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		dest, err = aaextract.InstallDownload(ctx, os.Args[2])
	} else {
		dest, err = aaextract.InstallAPK(os.Args[1], os.Args[2])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println("certificates written to", dest)
}
