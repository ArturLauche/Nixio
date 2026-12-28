// Command nixio-core is the headless Go core for the Rust desktop shell.
// It speaks the framed desktop-v1 protocol on stdin/stdout and never imports Gio.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/wiothemilo-lang/Nixio/internal/desktopapi"
	"github.com/wiothemilo-lang/Nixio/internal/ipc"
)

// buildSHA is set with -ldflags "-X main.buildSHA=<sha>"; "dev" is honest for local builds.
var buildSHA = "dev"

func main() {
	version := flag.Bool("version", false, "print core version and exit")
	userData := flag.String("user-data", "", "isolated profile directory")
	workerPath := flag.String("worker", "", "path to KhungThoai.Redraw C# KTR1 worker")
	disableAI := flag.Bool("disable-ai", false, "do not initialize provider transport or agent runtime")
	profileMode := flag.String("profile", "isolated", "profile mode label reported in the handshake")
	flag.Parse()

	if *version {
		fmt.Printf("nixio-core dev (protocol desktop-v1, Go %s %s/%s, sha %s)\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, buildSHA)
		return
	}

	svc := desktopapi.New(desktopapi.Options{
		UserDataDir: *userData,
		WorkerPath:  *workerPath,
		DisableAI:   *disableAI,
		BuildSHA:    buildSHA,
		ProfileMode: *profileMode,
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server := ipc.NewServer(svc)
	err := server.Serve(ctx, os.Stdin, os.Stdout)
	server.CloseWriter()
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "nixio-core: %v\n", err)
		os.Exit(1)
	}
}
