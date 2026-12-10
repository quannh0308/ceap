package autofill

import (
	"math"
	"strings"
)

const (
	scoreScale = 10000
	MaxScore   = 0.9999
)

type ValueCount struct {
	Norm, Raw string
	Count     int
}

type Candidate struct {
	Subject, TopValue, TopNorm string
	TopCount, Total            int
}

func NormalizeValue(v string) string {
	return strings.ToLower(strings.Join(strings.Fields(v), " "))
}

func ScoreCandidate(c Candidate) float64 {
	if c.Total <= 0 || c.TopCount <= 0 {
		return 0
	}
	score := math.Round(float64(c.TopCount)/float64(c.Total+1)*scoreScale) / scoreScale
	return math.Min(score, MaxScore)
}

func PickTop(subject string, counts []ValueCount) Candidate {
	c := Candidate{Subject: subject}
	for _, v := range counts {
		if v.Count <= 0 {
			continue
		}
		c.Total += v.Count
		if v.Count > c.TopCount || (v.Count == c.TopCount && v.Norm < c.TopNorm) {
			c.TopCount, c.TopNorm, c.TopValue = v.Count, v.Norm, v.Raw
		}
	}
	return c
}
