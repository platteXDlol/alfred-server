package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/platteXDlol/alfred-server/internal/auth"
	"github.com/platteXDlol/alfred-server/internal/db"
)

// resetPassword implements `alfred-server reset-password`: it sets a new owner
// password read from in and logs out every session. In a terminal the password
// is asked twice without echo; otherwise one line is read (for scripts).
func resetPassword(ctx context.Context, getenv func(string) string, in io.Reader, out io.Writer) error {
	password, err := readNewPassword(in, out)
	if err != nil {
		return err
	}
	if utf8.RuneCountInString(password) < auth.MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", auth.MinPasswordLength)
	}
	database, err := db.Open(ctx, dataDir(getenv))
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()
	username, err := auth.New(database).ResetPassword(ctx, password)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Password reset for %q. All sessions were logged out.\n", username)
	return nil
}

func readNewPassword(in io.Reader, out io.Writer) (string, error) {
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		ask := func(prompt string) (string, error) {
			_, _ = fmt.Fprint(out, prompt)
			b, err := term.ReadPassword(int(f.Fd()))
			_, _ = fmt.Fprintln(out)
			return string(b), err
		}
		first, err := ask(fmt.Sprintf("New password (min. %d characters): ", auth.MinPasswordLength))
		if err != nil {
			return "", err
		}
		second, err := ask("Repeat new password: ")
		if err != nil {
			return "", err
		}
		if first != second {
			return "", errors.New("passwords do not match")
		}
		return first, nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
