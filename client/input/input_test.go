package input

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeReader struct {
	fnc func(p []byte) (int, error)
}

func (f fakeReader) Read(p []byte) (int, error) {
	return f.fnc(p)
}

var _ io.Reader = fakeReader{}

func TestReadLineFromBuf(t *testing.T) {
	var fr fakeReader

	t.Run("it correctly returns the password when reader returns EOF", func(t *testing.T) {
		fr.fnc = func(p []byte) (int, error) {
			return copy(p, []byte("hello")), io.EOF
		}
		buf := bufio.NewReader(fr)

		pass, err := readLineFromBuf(buf)
		require.NoError(t, err)
		require.Equal(t, "hello", pass)
	})

	t.Run("it returns EOF if reader has been exhausted", func(t *testing.T) {
		fr.fnc = func(p []byte) (int, error) {
			return 0, io.EOF
		}
		buf := bufio.NewReader(fr)

		_, err := readLineFromBuf(buf)
		require.ErrorIs(t, err, io.EOF)
	})

	t.Run("it returns the error if it's not EOF regardles if it read something or not", func(t *testing.T) {
		expectedErr := errors.New("oh no")
		fr.fnc = func(p []byte) (int, error) {
			return copy(p, []byte("hello")), expectedErr
		}
		buf := bufio.NewReader(fr)

		_, err := readLineFromBuf(buf)
		require.ErrorIs(t, err, expectedErr)
	})
}

func TestAskPassword(t *testing.T) {
	t.Run("it prints the prompt, then a newline after the input", func(t *testing.T) {
		var out bytes.Buffer
		pass, err := askPassword(&out, "Enter passphrase:", func() ([]byte, error) {
			require.Equal(t, "Enter passphrase:", out.String(), "prompt must be shown before reading")
			return []byte("12345678"), nil
		})
		require.NoError(t, err)
		require.Equal(t, "12345678", pass)
		require.Equal(t, "Enter passphrase:\n", out.String())
	})

	t.Run("it trims surrounding whitespace like the old speakeasy reader", func(t *testing.T) {
		pass, err := askPassword(io.Discard, "", func() ([]byte, error) {
			return []byte(" \tpass word\r "), nil
		})
		require.NoError(t, err)
		require.Equal(t, "pass word", pass)
	})

	t.Run("it does not print an empty prompt", func(t *testing.T) {
		var out bytes.Buffer
		_, err := askPassword(&out, "", func() ([]byte, error) { return []byte("x"), nil })
		require.NoError(t, err)
		require.Equal(t, "\n", out.String())
	})

	t.Run("it wraps read errors and returns no password", func(t *testing.T) {
		readErr := errors.New("oh no")
		var out bytes.Buffer
		pass, err := askPassword(&out, "p:", func() ([]byte, error) { return []byte("partial"), readErr })
		require.ErrorIs(t, err, readErr)
		require.ErrorContains(t, err, "failed during password entry")
		require.Empty(t, pass)
		require.Equal(t, "p:\n", out.String())
	})
}
