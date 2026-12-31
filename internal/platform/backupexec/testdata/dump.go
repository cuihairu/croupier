// Native stand-in for the two CLI dump tools exercised by real-exec tests.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	switch strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") {
	case "pg_dump":
		if os.Getenv("PGPASSWORD") == "p" {
			fmt.Print("pgdump-body")
			return
		}
	case "mysqldump":
		for _, arg := range os.Args[1:] {
			if path, ok := strings.CutPrefix(arg, "--result-file="); ok && os.Getenv("MYSQL_PWD") == "pw" {
				if err := os.WriteFile(path, []byte("real-dump"), 0o600); err != nil {
					panic(err)
				}
				return
			}
		}
	}
	os.Exit(1)
}
