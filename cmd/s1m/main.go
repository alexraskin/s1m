package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/alexraskin/s1m/internal/aws"
	"github.com/alexraskin/s1m/internal/store"
	"github.com/alexraskin/s1m/internal/tui"
)

var Version string

func main() {
	var v, h bool
	var source string
	flag.BoolVar(&v, "v", false, "Show version")
	flag.BoolVar(&h, "h", false, "Show help")
	flag.StringVar(&source, "source", "ssm", "Backend to open first: ssm, secretsmanager (sm)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: s1m [flags]")
		fmt.Fprintln(os.Stderr, "Flags:")
		flag.PrintDefaults()
	}
	flag.Parse()

	if v {
		fmt.Println(Version)
		return
	}
	if h {
		flag.Usage()
		return
	}

	if err := run(source); err != nil {
		fmt.Fprintln(os.Stderr, "s1m:", err)
		os.Exit(1)
	}
}

func run(source string) error {
	var start int
	switch source {
	case "ssm":
		start = 0
	case "secretsmanager", "sm":
		start = 1
	default:
		return fmt.Errorf("unknown -source %q (want ssm or secretsmanager)", source)
	}

	ctx := context.Background()
	cfg, err := aws.Load(ctx)
	if err != nil {
		return err
	}

	// Switching regions reuses the loaded credentials; only the region changes.
	stores := func(region string) []store.Store {
		c := cfg.Copy()
		c.Region = region
		return []store.Store{store.NewSSM(c), store.NewSecretsManager(c)}
	}

	m := tui.New(ctx, tui.Options{
		Region:  cfg.Region,
		Profile: os.Getenv("AWS_PROFILE"),
		Stores:  stores,
		Active:  start,
	})
	_, err = tea.NewProgram(m).Run()
	return err
}
