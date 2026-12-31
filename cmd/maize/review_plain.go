//go:build !tui

package main

import (
	"context"
	"errors"
	"io"

	"github.com/airencracken/maize/internal/review"
)

func reviewUI(review.Options, *review.Report, string, bool, string, io.Writer) error {
	return errors.New("interactive review requires make tui. Use maize review --symbol NAME or --json in this build")
}

func checkImageUI(io.Writer) error {
	return errors.New("interactive image review requires make tui. Omit --tui to use the command line")
}

func imageUI(_, _ string, _ bool, w io.Writer) (bool, error) {
	return false, checkImageUI(w)
}

func watchUI(context.Context, *review.Monitor, bool, io.Writer) error {
	return errors.New("interactive watch requires a TUI build. Use maize watch or maize watch --json")
}
