package nestif

func classify(a, b, c, d bool) int {
	if a {
		if b {
			if c {
				if d {
					return 4
				}
				return 3
			}
			return 2
		}
		return 1
	}
	return 0
}

var _ = classify
