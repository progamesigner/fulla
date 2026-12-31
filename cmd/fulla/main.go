package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/progamesigner/fulla/internal"
)

var version = "dev"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := fulla.Run(os.Args[1:], version); err != nil {
		if len(os.Args) > 1 && os.Args[1] == "serve" {
			slog.Error(err.Error())
		} else {
			fmt.Fprintln(os.Stderr, "fulla:", err)
		}
		os.Exit(1)
	}
}
