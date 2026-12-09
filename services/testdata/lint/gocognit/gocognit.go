package gocognit

func score(xs []int) int {
	total := 0
	for _, x := range xs {
		switch {
		case x > 10 && x < 20 || x == 5:
			for i := 0; i < x; i++ {
				if i%2 == 0 && i%3 == 0 {
					total++
				} else if i%5 == 0 || i%7 == 0 {
					total--
				}
			}
		case x < 0:
			if x < -10 {
				for j := x; j < 0; j++ {
					if j%2 == 0 {
						total += j
					}
				}
			}
		}
	}
	return total
}

var _ = score
