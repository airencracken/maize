//go:build !tui

package main

import (
	"errors"
	"io"

	"github.com/airencracken/maize/internal/review"
)

func reviewUI(review.Options, *review.Report, string, bool, string, io.Writer) error {
	return errors.New("interactive review requires make tui. Use maize review --symbol NAME or --json in this build")
}

func imageUI(string, string, bool, io.Writer) (bool, error) {
	return false, errors.New("interactive image review requires make tui. Omit --tui to use the command line")
}
