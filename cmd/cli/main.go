package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/YumaFuu/s1m/internal/aws"
	"github.com/YumaFuu/s1m/internal/store"
	"github.com/YumaFuu/s1m/internal/tui"
)

var Version string

func main() {
	var v, h bool
	flag.BoolVar(&v, "v", false, "Show version")
	flag.BoolVar(&h, "h", false, "Show help")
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

	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "s1m:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()

	cfg, err := aws.Load(ctx)
	if err != nil {
		return err
	}

	stores := []store.Store{store.NewSSM(cfg)}

	_, err = tea.NewProgram(tui.New(ctx, stores, 0)).Run()
	return err
}
