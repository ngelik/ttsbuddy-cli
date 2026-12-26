package prompt

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

var errInputTooLong = errors.New("input is too long")

type Prompter struct {
	in           io.Reader
	out          io.Writer
	reader       *bufio.Reader
	readPassword func(int) ([]byte, error)
	isTerminal   func(int) bool
}

func New(in io.Reader, out io.Writer) *Prompter {
	return &Prompter{in, out, bufio.NewReader(in), term.ReadPassword, term.IsTerminal}
}

func readBoundedLine(reader *bufio.Reader, maxBytes int) (string, error) {
	var line strings.Builder
	for {
		part, err := reader.ReadSlice('\n')
		if line.Len()+len(part) > maxBytes+1 {
			return "", errInputTooLong
		}
		line.Write(part)
		if err == nil {
			return line.String(), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return line.String(), io.EOF
		}
		return "", err
	}
}

func (p *Prompter) RequiredLine(label string, limit int) (string, error) {
	return p.read(label, limit, false)
}
func (p *Prompter) Secret(label string, limit int) (string, error) {
	return p.read(label, limit, true)
}
func (p *Prompter) read(label string, limit int, secret bool) (string, error) {
	if limit <= 0 {
		return "", errors.New("invalid input limit")
	}
	_, _ = fmt.Fprint(p.out, label)
	var line string
	var err error
	if f, ok := p.in.(*os.File); secret && ok && p.isTerminal(int(f.Fd())) {
		var data []byte
		data, err = p.readPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(p.out)
		line = string(data)
	} else {
		line, err = readBoundedLine(p.reader, limit)
	}
	line = strings.TrimSpace(line)
	switch {
	case errors.Is(err, errInputTooLong):
		return "", errInputTooLong
	case err != nil && !errors.Is(err, io.EOF):
		if secret {
			return "", errors.New("unable to read secret")
		}
		return "", errors.New("unable to read input")
	case line == "":
		return "", errors.New("input is required")
	case len(line) > limit:
		return "", errInputTooLong
	}
	return line, nil
}
