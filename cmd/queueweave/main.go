package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/TTKK-TK/QueueWeave/internal/api"
)

// The release build supplies its verified vMAJOR.MINOR.PATCH tag with -ldflags.
var version = "dev"

func run(ctx context.Context, argv []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(argv) > 0 && argv[0] == "--version" {
		if len(argv) != 1 {
			fmt.Fprintln(stderr, "--version does not take arguments")
			return 2
		}
		fmt.Fprintln(stdout, "queueweave", version)
		return 0
	}
	if len(argv) == 0 || argv[0] == "--help" || argv[0] == "-h" {
		fmt.Fprintln(stdout, "Usage: queueweave defaults|simulate|shifts|generate|preview|experiment|plan|import-csv|outcomes-csv [--input file] [--horizon-ms N] [--compact]\n       queueweave --version\nTimes are integer milliseconds. Input defaults to stdin. Results go to stdout.")
		return 0
	}
	flags := flag.NewFlagSet("queueweave "+argv[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("input", "", "Read the scenario from this file (default: stdin)")
	compact := flags.Bool("compact", false, "Print compact JSON")
	horizon := flags.Int64("horizon-ms", 3600000, "Observation horizon for import-csv")
	if err := flags.Parse(argv[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected positional arguments")
		return 2
	}
	if *filename != "" && *filename != "-" {
		f, err := os.Open(*filename)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		defer f.Close()
		stdin = f
	}
	readInput := argv[0] != "defaults"
	if f, ok := stdin.(*os.File); ok && *filename == "" && argv[0] != "simulate" {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			readInput = false
		}
	}
	var data []byte
	if readInput {
		var err error
		data, err = io.ReadAll(io.LimitReader(stdin, api.MaxInput+1))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	}
	op := argv[0]
	if op == "import-csv" {
		if len(data) > api.MaxInput {
			fmt.Fprintln(stderr, "input exceeds 32 MiB")
			return 2
		}
		op = "jobs-csv"
		data, _ = json.Marshal(map[string]any{"csv": string(data), "horizon_ms": *horizon})
	}
	result, err := api.Run(ctx, op, data)
	if err != nil {
		fmt.Fprintln(stderr, "queueweave:", err)
		return 2
	}
	if op == "outcomes-csv" {
		_, err := fmt.Fprint(stdout, result)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		return 0
	}
	encoder := json.NewEncoder(stdout)
	if !*compact {
		encoder.SetIndent("", "  ")
	}
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return 0
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
