package gocritic

func pick(x int) string {
	if x == 1 {
		return "one"
	} else if x == 2 {
		return "two"
	} else if x == 3 {
		return "three"
	}
	return "many"
}

var _ = pick
