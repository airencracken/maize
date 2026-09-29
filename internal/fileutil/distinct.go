package fileutil

import (
	"fmt"
	"os"
	"path/filepath"
)

// RequireDistinctPaths protects an input from output replacement, including
// aliases through symlinks, hard links, and different spellings of a path.
func RequireDistinctPaths(input, output string) error {
	inputPath, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	outputPath, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	if inputPath == outputPath {
		return fmt.Errorf("output would replace the input configuration %s", input)
	}
	source, err := os.Stat(inputPath)
	if err != nil {
		return fmt.Errorf("inspect input configuration: %w", err)
	}
	target, err := os.Stat(outputPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect output configuration: %w", err)
	}
	if os.SameFile(source, target) {
		return fmt.Errorf("output aliases the input configuration %s", input)
	}
	return nil
}
