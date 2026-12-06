package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/toddawhittaker/foreman/internal/auth"
)

// readPassword reads the new password, the first line of in. When in is a
// terminal it asks for it on prompt and hides what is typed (SPEC 12.12);
// piped input is read as it comes, with no prompt.
func readPassword(in io.Reader, prompt io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok {
		restore, isTerminal, err := hideInput(f)
		if err != nil {
			return "", fmt.Errorf("hide the typed password: %w", err)
		}
		if isTerminal {
			_, _ = fmt.Fprint(prompt, "New password: ")
			defer func() {
				_ = restore()
				// Enter was not shown either, so the next output starts its own line.
				_, _ = fmt.Fprintln(prompt)
			}()
		}
	}
	// One byte past the longest password, so a longer one is refused, not cut.
	line, err := bufio.NewReader(io.LimitReader(in, auth.MaxPasswordBytes+2)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the new password: %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}
