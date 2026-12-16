// Command map serves hopper's live map of repos and release trains, on this machine only or, with
// --lan, to devices on the local network that have the private link. hopper map builds and starts it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/map/internal/door"
	"github.com/holtonma/hopper/map/internal/follow"
	"github.com/holtonma/hopper/map/internal/hopper"
	"github.com/holtonma/hopper/map/internal/page"
	"github.com/holtonma/hopper/map/internal/reports"
	"github.com/holtonma/hopper/map/internal/server"
	"github.com/holtonma/hopper/map/internal/snapshot"
	"github.com/holtonma/hopper/map/internal/version"
)

const (
	versionNumber = "0.1.0"
	stopLimit     = 5 * time.Second
)

func main() {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// Closing the terminal window is a normal way to stop the map too, but not under nohup:
	// asking for SIGHUP would undo its ignore.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "hopper map:", err)
		stop()
		os.Exit(1)
	}
}

// run serves the map until ctx ends.
func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("hopper-map", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	command := flags.String("hopper", "", "the full path of the hopper command")
	events := flags.String("events", "", "hopper's events log, which may not exist yet")
	port := flags.Int("port", 7811, "the port to serve on, 0 for any")
	lan := flags.Bool("lan", false, "serve the local network, to devices with the private link")
	tokenFile := flags.String("token-file", "", "the file with the private link's token")
	name := flags.String("name", "", "this machine's name on the local network")
	showLink := flags.Bool("show-link", false, "with --lan, print the private link")
	onlyLink := flags.Bool("link", false, "print the private link and stop")
	showVersion := flags.Bool("version", false, "print the version")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w; start the map with hopper map", err)
	}
	if *showVersion {
		_, err := fmt.Fprintf(out, "hopper-map %s\n", versionNumber)
		return err
	}
	if (*lan || *onlyLink) && *tokenFile == "" {
		return errors.New("--lan and --link need --token-file; start it with hopper map")
	}
	if *onlyLink {
		d, err := door.Open(*tokenFile, wallClock)
		if err != nil {
			return err
		}
		return printLinks(ctx, out, d, *name, *port)
	}
	if flags.NArg() > 0 || !filepath.IsAbs(*command) || *events == "" {
		return errors.New("it needs --hopper with a full path, --events with a file, and nothing after the options; start it with hopper map")
	}

	var invited *door.Door
	at := fmt.Sprintf("127.0.0.1:%d", *port)
	if *lan {
		d, err := door.Open(*tokenFile, wallClock)
		if err != nil {
			return err
		}
		invited, at = d, fmt.Sprintf(":%d", *port)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", at)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("port %d is in use; stop what uses it, or pick another with hopper map --port N", *port)
	}
	if err != nil {
		return fmt.Errorf("couldn't listen on port %d: %w", *port, err)
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return errors.Join(errors.New("couldn't tell which port the map got"), listener.Close())
	}

	machine, err := os.Hostname()
	if err != nil {
		machine = "" // the page then says "This machine"
	}
	client := hopper.New(*command)
	cache := snapshot.New(ctx, wallClock, client.Snapshot, version.New(wallClock).Commits, machine)
	slow := reports.New(ctx, wallClock, client.Report)
	log := follow.New(*events, cache.Changed)
	go log.Run(ctx)
	handler := server.New(address.Port, page.Files, cache, slow, client, log)
	if *lan {
		handler = server.NewLAN(address.Port, invited, page.Files, cache, slow, client, log)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		// Or Go itself answers OPTIONS *, before the handler can ask for the cookie.
		DisableGeneralOptionsHandler: *lan,
	}
	if *lan {
		err = sayLAN(ctx, out, invited, *name, address.Port, *showLink)
	} else {
		_, err = fmt.Fprintf(out, "The map is at http://%s/ (Ctrl-C stops it).\n", address)
	}
	if err != nil {
		return errors.Join(err, listener.Close())
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	select {
	case err := <-failed:
		return fmt.Errorf("the server stopped: %w", err)
	case <-ctx.Done():
	}

	// ctx has ended, so running hopper commands are being killed: wait for that, also for a
	// refresh or a report whose request has gone.
	limit, cancel := context.WithTimeout(context.Background(), stopLimit)
	defer cancel()
	if err := srv.Shutdown(limit); errors.Is(err, context.DeadlineExceeded) {
		if err := srv.Close(); err != nil { // connections that never sent a request
			return err
		}
	} else if err != nil {
		return err
	}
	if err := errors.Join(cache.Wait(limit), slow.Wait(limit)); err != nil {
		return errors.New("a hopper command didn't stop in time; look for a leftover gh process")
	}
	return nil
}

// sayLAN says where the map is, with the private link only when asked: what is printed may be kept.
func sayLAN(ctx context.Context, out io.Writer, d *door.Door, name string, port int, showLink bool) error {
	_, err := fmt.Fprintf(out, "The map is on your network, port %d, for devices with the private link (Ctrl-C stops it).\n", port)
	if err != nil {
		return err
	}
	if showLink {
		return printLinks(ctx, out, d, name, port)
	}
	_, err = fmt.Fprintf(out, "To print the link: hopper map --link --port %d\n", port)
	return err
}

// printLinks prints the private links.
func printLinks(ctx context.Context, out io.Writer, d *door.Door, name string, port int) error {
	links, err := d.Links(ctx, name, port)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Open this on the other device, and keep it private:\n  %s\n", strings.Join(links, "\nor, if that name isn't found:\n  "))
	return err
}

// wallClock is the time without Go's monotonic part, which stands still while a Mac sleeps.
func wallClock() time.Time { return time.Now().Round(0) }
