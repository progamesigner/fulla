package main

import (
	"log/slog"
	"os"

	"github.com/progamesigner/fulla/internal"
)

var version = "dev"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := fulla.Run(os.Args[1:], version); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}
