// kep-sync-buddy compares what a KEP and the docs say with what the Kubernetes code
// does.
//
//	kep-sync-buddy align --enhancements ~/src/enhancements --kk ~/src/kubernetes \
//	  --kep 6276 --phase code-freeze --github --out out
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/helayoty/kep-sync-buddy/internal/llm"
)

const usage = `usage: kep-sync-buddy <command> [flags]

commands:
  align   compare KEP prose and docs with code logic, using a model

Run "kep-sync-buddy align -h" for flags.
`

func run(ctx context.Context, args []string, stdout, stderr io.Writer, newClient clientFactory) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "align":
		return runAlign(ctx, args[1:], stdout, stderr, newClient)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
	return exitUsage
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr, func(model string) llm.Client {
		return llm.NewAnthropic(model)
	}))
}
