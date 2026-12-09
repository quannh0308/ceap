package errorlint

import (
	"errors"
	"io"
)

func isEOF(err error) bool {
	return err == io.EOF
}

var _ = isEOF
var _ = errors.New
