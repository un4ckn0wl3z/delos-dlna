// delos-dlna: play your seedbox's films, series and music on any TV.
//
//	delos-dlna server   the slim media server (on the seedbox / NAS)
//	delos-dlna client   the DLNA server for your TVs (on a computer at home)
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/un4ckn0wl3z/delos-dlna/internal/client"
	"github.com/un4ckn0wl3z/delos-dlna/internal/server"
)

// version is set at build time: -ldflags "-X main.version=v0.1.0"
var version = "dev"

func usage() {
	fmt.Fprintf(os.Stderr, `delos-dlna %s — play your seedbox's library on any TV

Usage:
  delos-dlna server [-addr :8220] [-data DIR]         run the media server (seedbox / NAS)
  delos-dlna server useradd NAME PASSWORD [-admin]    add a user without the web page
  delos-dlna server libadd NAME FOLDER [-type auto]   add a library (auto | movies | tv | music)
  delos-dlna client [-ui 127.0.0.1:8210] [-data DIR]  run the DLNA server for your TVs (home computer)
  delos-dlna version

With no command, the client starts (double-click friendly).
`, version)
}

func defaultDir(which string) string {
	if d := os.Getenv("DELOS_DLNA_DATA"); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "delos-dlna", which)
}

func main() {
	log.SetFlags(log.LstdFlags)
	args := os.Args[1:]
	cmd := "client"
	if len(args) > 0 && (args[0] == "server" || args[0] == "client" || args[0] == "version" || args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		cmd, args = args[0], args[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "version":
		fmt.Printf("delos-dlna %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
	case "help", "-h", "--help":
		usage()
	case "server":
		fs := flag.NewFlagSet("server", flag.ExitOnError)
		addr := fs.String("addr", envOr("DELOS_ADDR", ":8220"), "address to listen on")
		data := fs.String("data", defaultDir("server"), "where settings, users and the index are kept")
		if len(args) > 0 && (args[0] == "useradd" || args[0] == "libadd") {
			ua := flag.NewFlagSet(args[0], flag.ExitOnError)
			admin := ua.Bool("admin", false, "make the user an admin")
			typ := ua.String("type", "auto", "library type: auto | movies | tv | music")
			d2 := ua.String("data", *data, "data folder")
			rest := args[1:]
			var pos []string
			for len(rest) > 0 { // flags may come before or after the names
				ua.Parse(rest)
				rest = ua.Args()
				if len(rest) > 0 {
					pos = append(pos, rest[0])
					rest = rest[1:]
				}
			}
			if len(pos) != 2 {
				usage()
				os.Exit(2)
			}
			s, err := server.New(server.Config{DataDir: *d2, Version: version})
			if err == nil && args[0] == "useradd" {
				err = s.AddUser(pos[0], pos[1], *admin)
			} else if err == nil {
				_, err = s.AddLibrary(pos[0], pos[1], *typ)
			}
			if err != nil {
				log.Fatal(err)
			}
			fmt.Printf("added %s\n", pos[0])
			return
		}
		fs.Parse(args)
		s, err := server.New(server.Config{Addr: *addr, DataDir: *data, Version: version})
		if err != nil {
			log.Fatal(err)
		}
		if err := s.Run(ctx); err != nil {
			log.Fatal(err)
		}
	case "client":
		fs := flag.NewFlagSet("client", flag.ExitOnError)
		ui := fs.String("ui", envOr("DELOS_UI", "127.0.0.1:8210"), "address of the settings page (0.0.0.0:8210 to reach it from other devices)")
		data := fs.String("data", defaultDir("client"), "where settings, downloads and TV copies are kept")
		open := fs.Bool("open", len(os.Args) == 1, "open the settings page in the browser")
		fs.Parse(args)
		c, err := client.New(client.Config{UI: *ui, DataDir: *data, Version: version, OpenBrowser: *open})
		if err != nil {
			log.Fatal(err)
		}
		if err := c.Run(ctx); err != nil {
			log.Fatal(err)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
