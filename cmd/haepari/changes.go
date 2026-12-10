package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/irootkernel/haepari/internal/managed"
)

const changesUsage = "usage: haepari changes wait [--after none|<epoch>:<generation>] [--timeout <duration up to 60s>] --json"

// changesCommand serves haepari changes wait. Usage errors exit 2 before any
// connection; a controller without controller-observation/v1 is refused after
// hello with no request.
func changesCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "wait" {
		fmt.Fprintln(stderr, changesUsage)
		return 2
	}
	flags := flag.NewFlagSet("changes wait", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	afterFlag := flags.String("after", "none", "marker from an earlier reply, or none")
	timeout := flags.Duration("timeout", managed.DefaultChangesWait, "wait bound, 0 to 60s")
	jsonFlag := flags.Bool("json", false, "JSON response")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || !*jsonFlag || *timeout < 0 || *timeout > managed.MaxChangesWait {
		fmt.Fprintln(stderr, changesUsage)
		return 2
	}
	parsed, none, err := managed.ParseChangesAfter(*afterFlag)
	if err != nil {
		fmt.Fprintln(stderr, changesUsage)
		return 2
	}
	var after *managed.ChangeMarker
	if !none {
		after = &parsed
	}
	c, code := connect(stderr)
	if code != 0 {
		return code
	}
	defer c.Close()
	if !c.Supports(managed.ControllerObservationCapability) {
		return capabilityRefusal(stderr, managed.ControllerObservationCapability)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	_, envelope, err := c.WaitChanges(ctx, after, *timeout)
	if err != nil {
		return clientFailure(stdout, stderr, envelope, err)
	}
	return emit(stdout, stderr, envelope)
}
