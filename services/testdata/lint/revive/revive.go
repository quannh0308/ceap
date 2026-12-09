package revive

import "errors"

func check() error {
	return errors.New("Bad input.")
}

var _ = check
